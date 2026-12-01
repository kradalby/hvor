package main

import (
	"fmt"
	"time"

	. "github.com/chasefleming/elem-go" //nolint
	a "github.com/chasefleming/elem-go/attrs"
	"github.com/kradalby/kra/assets"
	"github.com/kradalby/kra/htmx"
	"github.com/kradalby/kra/seo"
)

var (
	dateFormat     string = "Monday 02. January 2006"
	dateTimeFormat string = "Monday 02. January 2006 15:04"
)

// A token link works from anywhere; noindex keeps a leaked one out of
// search results. Tags fails only on JSON-LD, which this has none of.
var headTags, _ = seo.Tags("", seo.Meta{SiteName: "hvor", NoIndex: true})

func BasePage(st *assets.Set, props a.Props, children ...Node) *Element {
	content := Html(
		a.Props{
			a.Lang: "en",
		},
		Head(
			nil,
			Meta(a.Props{
				a.Charset: "utf-8",
			}),
			Meta(a.Props{
				a.Name:    "viewport",
				a.Content: "initial-scale=1,maximum-scale=1,user-scalable=no",
			}),
			Meta(a.Props{
				a.Name:    "referrer",
				a.Content: "no-referrer",
			}),
			Fragment(headTags...),
			Link(a.Props{
				a.Rel:  "stylesheet",
				a.Href: st.URL("tailwind.css"),
			}),
			Link(a.Props{
				a.Rel:  "stylesheet",
				a.Href: "https://api.mapbox.com/mapbox-gl-js/v3.31.0/mapbox-gl.css",
			}),
			Script(a.Props{
				a.Src: "https://api.mapbox.com/mapbox-gl-js/v3.31.0/mapbox-gl.js",
			}),
			Script(a.Props{
				a.Src: "https://unpkg.com/@turf/turf@7/turf.min.js",
			}),
			Script(a.Props{
				a.Src:             "https://umami.kradalby.no/script.js",
				a.Async:           "true",
				"data-website-id": "0de65a1e-5275-4e39-a78e-364e704c0867",
			}),
			Script(a.Props{a.Src: "https://unpkg.com/htmx.org@4.0.2/dist/htmx.min.js"}),
		),
		Body(
			props,
			children...,
		),
	)

	return content
}

func hvorPage(st *assets.Set, p *page, mapboxToken string, lastFetch time.Time) *Element {
	var mapElement *Element

	// A nil *Element child panics in Render; None renders nothing.
	var mapScript Node = None()

	if p.Current != nil && p.Current.Location != nil {
		mapElement = Div(a.Props{
			a.ID:    "map",
			a.Class: "mt-4 h-72",
		})

		mapScript = Script(nil, Text(fmt.Sprintf(
			`
mapboxgl.accessToken = '%s';

let center = [%s, %s]
const map = new mapboxgl.Map({
  container: 'map',
  style: 'mapbox://styles/mapbox/streets-v12',
  center: center,
  scrollZoom: false,
  zoom: 9,
  minZoom: 9,
});

map.on('load', function() {
  let radius = %f;
  let options = {steps: 4, units: 'kilometers', properties: {}};
  let circle = turf.circle(center, radius, options);
  console.log(circle.geometry.coordinates);

  map.fitBounds(new mapboxgl.LngLatBounds(circle.geometry.coordinates[0][0], circle.geometry.coordinates[0][2]), {padding: 50});
})
`,
			mapboxToken,
			p.Current.Location.Longitude,
			p.Current.Location.Latitude,
			p.Current.Location.Radius/1000,
		)))
	} else {
		mapElement = Div(
			a.Props{
				a.Class: "mt-4 h-72 bg-gray-100 rounded-lg flex items-center justify-center",
			},
			P(
				a.Props{
					a.Class: "text-gray-500 text-lg",
				},
				Text("Unknown whereabouts"),
			),
		)
	}

	return BasePage(
		st,
		nil,
		Div(
			a.Props{
				a.Class: "w-full md:w-2/3 lg:w-1/2 mx-auto",
			},
			Nav(
				a.Props{},
				A(
					a.Props{
						a.Href: "/",
					},
					Span(
						a.Props{
							a.Class: "p-4 flex items-center",
						},
						Img(
							a.Props{
								a.Class: "h-12 md:h-16 mr-4",
								a.Src:   st.URL("location.svg"),
							},
						),
						H1(
							a.Props{
								a.Class: "text-3xl md:text-4xl text-gray-700 uppercase",
							}, Text("Hvor"),
						),
					),
				),
			),
			Main(
				a.Props{
					a.Class: "px-4 py-6",
				},
				mapElement,
				currentEvent(p.Current),
				Div(
					nil,
					H2(
						a.Props{
							a.Class: "text-2xl md:text-3xl text-gray-600 mt-12",
						}, Text("Next"),
					),
					Div(nil,
						events(p.Future, "future", 0, 5)...),
				),
				Div(
					nil,
					H2(
						a.Props{
							a.Class: "text-2xl md:text-3xl text-gray-600 mt-12",
						}, Text("Past"),
					),
					Div(nil, events(p.Past, "past", 0, 5)...),
				),
			),
			Footer(
				a.Props{
					a.Class: "px-4 py-6 text-sm text-gray-400",
				},
				Text(fmt.Sprintf("Last updated: %s", lastFetch.Format(dateTimeFormat))),
			),
			mapScript,
		),
	)
}

func currentEvent(pe *pageEvent) Node {
	if pe == nil {
		return None()
	}

	return event(*pe)
}

func event(pe pageEvent) *Element {
	return Div(
		a.Props{
			a.Class: "mt-5",
		},
		P(
			a.Props{
				a.Class: "font-bold text-xl",
			},
			Text(pe.Summary),
		),
		Div(
			a.Props{a.Class: "text-gray-700 mt-1"},
			TransformEach(pe.Description, func(s string) Node {
				return P(nil, Text(s))
			})...,
		),
		Div(
			a.Props{
				a.Class: "flex justify-end flex-col md:flex-row mt-4 text-gray-600 text-right",
			},
			P(a.Props{a.Class: "text-sm"}, Text(pe.From.Format(dateFormat))),
			P(a.Props{a.Class: "text-sm md:mx-1"}, Text("to")),
			P(a.Props{a.Class: "text-sm"}, Text(pe.To.Format(dateFormat))),
		),
	)
}

func events(es pageEvents, typ string, from, to int) []Node {
	// Both bounds arrive straight from user-supplied query parameters, so
	// clamp into [0, len(es)] before slicing: a negative `to` used to slip
	// past the checks and panic on es[from:to].
	to = min(max(to, 0), len(es))
	from = min(max(from, 0), to)

	events := TransformEach(es[from:to], func(pe pageEvent) Node {
		return event(pe)
	})

	more := If[Node](to != len(es), Div(htmx.HX{
		Get:    fmt.Sprintf("/%s?from=%d&to=%d", typ, to, to+5),
		Target: fmt.Sprintf("#replaceMe%s", typ),
		Swap:   "outerHTML",
	}.Apply(a.Props{
		a.ID:    fmt.Sprintf("replaceMe%s", typ),
		a.Class: "italic text-blue-400 underline",
	}), Text("load more...")), None())

	return append(events, more)
}
