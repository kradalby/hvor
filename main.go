package main

import (
	"bytes"
	"context"
	"embed"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	ics "github.com/arran4/golang-ical"
	"github.com/chasefleming/elem-go"
	"github.com/kradalby/kra/assets"
	"github.com/kradalby/kra/htmxjs"
	"github.com/kradalby/kra/render"
	"github.com/kradalby/kra/web"
	"tailscale.com/client/local"
	"tailscale.com/types/logger"
)

const (
	defaultHostname = "hvor"
	refreshPeriod   = 30 * time.Minute
)

var (
	reUnitedStates = regexp.MustCompile(`(\w.+), ([A-Z]{2})n(United States)`)
	reSandefjord   = regexp.MustCompile(`(Sandefjord)n(Sandefjord Municipality), (Norway)`)
)

var (
	calendarURL = flag.String(
		"calendar-url",
		getEnv(
			"HVOR_CALENDAR_URL",
			"",
		),
		"URL to a shared Calendar in iCal format",
	)

	tailscaleKeyPath = flag.String(
		"ts-key-path",
		getEnv("HVOR_TS_KEY_PATH", ""),
		"Path to tailscale auth key",
	)

	hostname = flag.String("ts-hostname", getEnv("HVOR_TS_HOSTNAME", defaultHostname), "")

	controlURL = flag.String(
		"ts-controlurl",
		getEnv("HVOR_TS_CONTROL_SERVER", ""),
		"Tailscale Control server, if empty, upstream",
	)

	verbose = flag.Bool("verbose", getEnvBool("HVOR_VERBOSE", false), "be verbose")

	localAddr = flag.String(
		"listen-addr",
		getEnv("HVOR_LISTEN_ADDR", "localhost:56663"),
		"Local address to listen to",
	)

	monthsFuture = flag.Int(
		"months-future",
		getEnvInt("HVOR_MONTHS_FUTURE", 3),
		"Months to include in future",
	)

	monthsPast = flag.Int(
		"months-past",
		getEnvInt("HVOR_MONTHS_PAST", 6),
		"Months to include from the past",
	)

	fromTokensStr = flag.String(
		"from-tokens",
		getEnv("HVOR_FROM_TOKENS", ""),
		"Comma separated list for access and tracking",
	)

	mapboxToken = flag.String(
		"mapbox-token",
		getEnv("HVOR_MAPBOX_TOKEN", ""),
		"Token for Mapbox API access",
	)

	dev = flag.Bool(
		"dev",
		getEnvBool("HVOR_DEV", false),
		"disable tailscale",
	)
)

var httpClient = &http.Client{Timeout: 30 * time.Second}

func fetchCalendar(url string) (*ics.Calendar, error) {
	var body []byte
	var err error

	if *dev {
		body, err = os.ReadFile("./cal.dump")
		if err != nil {
			return nil, fmt.Errorf("failed to read cal from disk: %w", err)
		}
	} else {
		resp, err := httpClient.Get(url)
		if err != nil {
			return nil, fmt.Errorf("failed to get calendar: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("calendar fetch returned status %d", resp.StatusCode)
		}

		body, err = io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("failed to read response body: %w", err)
		}
	}

	cal, err := ics.ParseCalendar(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to parse calendar: %w", err)
	}

	return cal, nil
}

type pageEvents []pageEvent

type pageEvent struct {
	From        time.Time
	To          time.Time
	Location    *appleLocation
	Summary     string
	Description []string
}

type page struct {
	Current *pageEvent
	Past    pageEvents
	Future  pageEvents
}

type appleLocation struct {
	Title        string
	Radius       float64
	Latitude     string
	Longitude    string
	MapkitHandle string
}

func getAppleLocation(event *ics.VEvent) *appleLocation {
	ret := appleLocation{}

	comp := event.GetProperty(
		ics.ComponentProperty("X-APPLE-STRUCTURED-LOCATION"),
	)
	if comp == nil {
		return nil
	}

	if titles, ok := comp.ICalParameters["X-TITLE"]; ok && len(titles) > 0 {
		ret.Title = sanitiseLocationTitle(titles[0])
	}

	if radiusParams, ok := comp.ICalParameters["X-APPLE-RADIUS"]; ok && len(radiusParams) > 0 {
		if radius, err := strconv.ParseFloat(radiusParams[0], 64); err == nil {
			ret.Radius = radius
		}
	}

	if handles, ok := comp.ICalParameters["X-APPLE-MAPKIT-HANDLE"]; ok && len(handles) > 0 {
		ret.MapkitHandle = handles[0]
	}

	if coordString, found := strings.CutPrefix(comp.Value, "geo:"); found {
		coord := strings.Split(coordString, ",")
		if len(coord) == 2 {
			if _, err := strconv.ParseFloat(coord[0], 64); err == nil {
				ret.Latitude = coord[0]
			}

			if _, err := strconv.ParseFloat(coord[1], 64); err == nil {
				ret.Longitude = coord[1]
			}
		}
	}

	return &ret
}

func sanitiseLocationTitle(title string) string {
	usMatch := reUnitedStates.FindStringSubmatch(title)

	if len(usMatch) > 2 {
		// Replace state two-letter code with
		// full name.
		if stateName, ok := usc[usMatch[2]]; ok {
			usMatch[2] = stateName
		}

		return strings.Join(usMatch[1:], ", ")
	}

	sfMatch := reSandefjord.FindStringSubmatch(title)

	if len(sfMatch) > 0 {
		return strings.Join(sfMatch[1:], ", ")
	}

	return strings.ReplaceAll(title, "\\n", ", ")
}

func sanitiseCalText(str string) string {
	return strings.ReplaceAll(str, "\\,", ",")
}

func sanitiseDescription(desc string) []string {
	return strings.Split(desc, "\\n")
}

func createPage(cal *ics.Calendar, logf logger.Logf) (*page, error) {
	now := time.Now()
	pastCutoff := now.AddDate(0, -*monthsPast, 0)
	futureCutoff := now.AddDate(0, *monthsFuture, 0)

	p := page{
		Past:   make(pageEvents, 0),
		Future: make(pageEvents, 0),
	}

	for _, event := range cal.Events() {
		from, err := event.GetAllDayStartAt()
		if err != nil {
			logf("skipping event (bad start date): %s", err)

			continue
		}

		to, err := event.GetAllDayEndAt()
		if err != nil {
			logf("skipping event (bad end date): %s", err)

			continue
		}

		summary := event.GetProperty(ics.ComponentPropertySummary)
		desc := event.GetProperty(ics.ComponentPropertyDescription)

		var summaryText string
		if summary != nil {
			summaryText = sanitiseCalText(summary.Value)
		}

		pe := pageEvent{
			From:        from,
			To:          to,
			Location:    getAppleLocation(event),
			Summary:     summaryText,
			Description: []string{},
		}

		if desc != nil {
			pe.Description = sanitiseDescription(sanitiseCalText(desc.Value))
		}

		if to.Before(now) {
			if to.After(pastCutoff) {
				p.Past = append(p.Past, pe)
			}

			continue
		}

		if from.After(now) {
			if from.Before(futureCutoff) {
				p.Future = append(p.Future, pe)
			}

			continue
		}

		p.Current = &pe
	}

	// Past reads most-recent-first, Future soonest-first.
	slices.SortFunc(p.Past, func(a, b pageEvent) int { return b.To.Compare(a.To) })
	slices.SortFunc(p.Future, func(a, b pageEvent) int { return a.To.Compare(b.To) })

	return &p, nil
}

type tokens struct {
	ts []string
}

func parseTokens(str string) tokens {
	if str == "" {
		return tokens{}
	}

	list := strings.Split(str, ",")

	return tokens{
		ts: list,
	}
}

func (t *tokens) isValid(token string) bool {
	return slices.Contains(t.ts, token)
}

// snapshot bundles the calendar page and fetch time for atomic swapping.
type snapshot struct {
	calPage   *page
	lastFetch time.Time
}

type hvor struct {
	url         string
	tokens      tokens
	snap        atomic.Pointer[snapshot]
	mapboxToken string
	tsLocal     *local.Client
	static      *assets.Set
	pages       *render.Store
	logf        logger.Logf
}

func (h *hvor) updater(ctx context.Context) {
	ticker := time.NewTicker(refreshPeriod)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := h.updateCalendar(); err != nil {
				h.logf("failed to update calendar data: %s", err)
			}
		}
	}
}

func (h *hvor) updateCalendar() error {
	cal, err := fetchCalendar(h.url)
	if err != nil {
		return err
	}

	p, err := createPage(cal, h.logf)
	if err != nil {
		return err
	}

	h.snap.Store(&snapshot{calPage: p, lastFetch: time.Now()})
	h.pages.Invalidate()

	return nil
}

func (h *hvor) isViaTailscale(r *http.Request) bool {
	if h.tsLocal == nil {
		h.logf("no tailscale client is available, connection not coming from tailscale")

		return false
	}

	who, err := h.tsLocal.WhoIs(r.Context(), r.RemoteAddr)
	if err != nil {
		h.logf("failed to find out who connected with tailscale: %s", err)

		return false
	}

	displayName := "Unknown User"
	if who.UserProfile != nil {
		displayName = who.UserProfile.DisplayName
	}
	h.logf("tailscale who: %s", displayName)

	return true
}

func (h *hvor) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from := r.URL.Query().Get("from")
		if !h.isViaTailscale(r) && !h.tokens.isValid(from) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("Unauthorised, you probably do not have a direct link"))

			return
		}

		// TODO(kradalby): use from for metrics

		pg, err := h.pages.Get(r.Context(), "/", func(context.Context) (*elem.Element, error) {
			s := h.snap.Load()

			return hvorPage(h.static, s.calPage, h.mapboxToken, s.lastFetch), nil
		})
		if err != nil {
			h.logf("rendering page: %s", err)
			http.Error(w, "rendering page failed", http.StatusInternalServerError)

			return
		}

		pg.ServeHTTP(w, r)
	})
}

func pager(w http.ResponseWriter, r *http.Request) (int, int, error) {
	fromStr := r.URL.Query().Get("from")

	from, err := strconv.Atoi(fromStr)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("invalid from"))

		return 0, 0, fmt.Errorf("invalid from: %w", err)
	}

	toStr := r.URL.Query().Get("to")

	to, err := strconv.Atoi(toStr)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("invalid to"))

		return 0, 0, fmt.Errorf("invalid to: %w", err)
	}

	return from, to, nil
}

func (h *hvor) future() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, to, err := pager(w, r)
		if err != nil {
			return
		}

		s := h.snap.Load()
		evs := events(s.calPage.Future, "future", from, to)

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(renderNodeList(evs)))
	})
}

func (h *hvor) past() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, to, err := pager(w, r)
		if err != nil {
			return
		}

		s := h.snap.Load()
		evs := events(s.calPage.Past, "past", from, to)

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(renderNodeList(evs)))
	})
}

//go:embed all:static
var staticFS embed.FS

func main() {
	flag.Parse()

	toks := parseTokens(*fromTokensStr)

	logger := log.New(os.Stdout, "hvor: ", log.LstdFlags)

	k, err := web.NewServer(
		web.ServerConfig{
			Hostname:        *hostname,
			LocalAddr:       *localAddr,
			AuthKeyPath:     *tailscaleKeyPath,
			EnableTailscale: !*dev,
		},
		web.WithControlURL(*controlURL),
		web.WithVerbose(*verbose),
		web.WithStdLogger(logger),
		// Any tailnet user may read the page, so a rebound DNS name in their
		// browser must not.
		web.WithTailnetHostCheck(),
	)
	if err != nil {
		log.Fatalf("kraweb: %s", err)
	}

	static, err := assets.New(staticFS, assets.Config{
		Prefix:   "/static/",
		Roots:    []string{"static"},
		Required: []string{"tailwind.css"},
		Missing:  "run: tailwindcss --input ./input.css --output ./static/tailwind.css",
	})
	if err != nil {
		log.Fatalf("assets: %s", err)
	}

	h := hvor{
		url:         *calendarURL,
		static:      static,
		pages:       render.New(nil),
		tokens:      toks,
		mapboxToken: *mapboxToken,
		logf:        logger.Printf,
	}

	if err := h.updateCalendar(); err != nil {
		log.Fatalf("Failed to get initial calendar: %s", err)
	}

	if localClient := k.TailscaleLocalClient(); localClient != nil {
		h.tsLocal = localClient
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger.Printf("starting background updater of calendar data, running every %s", refreshPeriod)

	go h.updater(ctx)

	k.Handle("/static/", static.Handler())
	k.Handle("GET "+htmxjs.Prefix, htmxjs.Handler())

	k.Handle("/", h.handler())
	k.Handle("/future", h.future())
	k.Handle("/past", h.past())

	log.Fatalf("Failed to serve %s", k.ListenAndServe(ctx))
}
