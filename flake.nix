{
  description = "hvor - where am I webpage";

  # Inputs are tack pins (.tack/pins.toml); `tack update` moves them.
  outputs =
    { self, ... }@args:
    let
      inputs = (import ./.tack) { overrides = args.tackOverrides or { }; };
      inherit (inputs) nixpkgs flake-utils kranix;
      hvorVersion = if (self ? shortRev) then self.shortRev else "dev";
      vendorHash = "sha256-mMSOULeVth8K5sv+eXsaXP+lrDz60chf8HMFSCM6eqE=";
    in
    {
      overlays.default =
        _: prev:
        let
          pkgs = nixpkgs.legacyPackages.${prev.stdenv.hostPlatform.system};
        in
        {
          hvor = pkgs.callPackage (
            { buildGoLatestModule }:
            buildGoLatestModule {
              pname = "hvor";
              version = hvorVersion;
              src = pkgs.nix-gitignore.gitignoreSource [ ] ./.;

              patchPhase = ''
                ${pkgs.tailwindcss_4}/bin/tailwindcss --input ./input.css --output ./static/tailwind.css
              '';

              inherit vendorHash;
            }
          ) { };

          # gofumpt and goimports (gotools) ship wrapped with the `go` they were
          # built against. That `go` must be at least the go.mod directive, or
          # GOTOOLCHAIN=auto tries to fetch a toolchain from inside the
          # network-less treefmt sandbox. golangci-lint and gopls already track
          # the latest Go upstream, so they need no override.
          gofumpt = prev.gofumpt.override { buildGoModule = pkgs.buildGoLatestModule; };
          gotools = prev.gotools.override {
            buildGoModule = pkgs.buildGoLatestModule;
            go = pkgs.go_latest;
          };
        };
    }
    # eachDefaultSystem still lists x86_64-darwin, which nixpkgs 26.11 dropped:
    # evaluating any output for it throws.
    // flake-utils.lib.eachSystem [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ] (
      system:
      let
        pkgs = import nixpkgs {
          overlays = [ self.overlays.default ];
          inherit system;
        };
        kn = kranix.lib;
        common = {
          inherit pkgs;
          root = ./.;
          pname = "hvor";
          version = hvorVersion;
          inherit vendorHash;
          goPkg = pkgs.go_latest;
          embedDirs = [ (./. + "/static") ];
        };
        buildDeps = with pkgs; [
          git
          go_latest
        ];
        devDeps =
          with pkgs;
          buildDeps
          ++ [
            golangci-lint
            gofumpt
            gopls
            prek
            entr
            tailwindcss_4
          ];
      in
      {
        # `nix develop`
        devShells.default = pkgs.mkShell {
          buildInputs =
            with pkgs;
            [
              (writeShellScriptBin "hvorrun" ''
                tailwindcss --input ./input.css --output ./static/tailwind.css
                go run . --from-tokens "dev" --verbose
              '')
              (writeShellScriptBin "hvordev" ''
                ls *.go | entr -r hvorrun
              '')
            ]
            ++ devDeps;
        };

        # `nix build`
        packages = with pkgs; {
          inherit hvor;
          default = hvor;
        };

        formatter = kn.formatter common;

        checks = {
          build = kn.goBuild common;
          gotest = kn.goTest common;
          golangci-lint = kn.goLint common;
          formatting = kn.goFormat common;
        };

        # `nix run`
        apps =
          let
            # mkApp drops meta, and `nix flake check` warns on apps without it.
            hvor = flake-utils.lib.mkApp { drv = pkgs.hvor; } // {
              meta.description = "Run the hvor web server";
            };
          in
          {
            inherit hvor;
            default = hvor;
          };
      }
    )
    // {
      nixosModules.default =
        {
          pkgs,
          lib,
          config,
          ...
        }:
        let
          cfg = config.services.hvor;
        in
        {
          options = with lib; {
            services.hvor = {
              enable = mkEnableOption "Enable hvor";

              package = mkOption {
                type = types.package;
                description = ''
                  hvor package to use
                '';
                default = pkgs.hvor;
              };

              user = mkOption {
                type = types.str;
                default = "hvor";
                description = "User account under which hvor runs.";
              };

              group = mkOption {
                type = types.str;
                default = "hvor";
                description = "Group account under which hvor runs.";
              };

              dataDir = mkOption {
                type = types.path;
                default = "/var/lib/hvor";
                description = "Path to data dir";
              };

              tailscaleKeyPath = mkOption {
                type = types.path;
              };

              verbose = mkOption {
                type = types.bool;
                default = false;
              };

              localhostPort = mkOption {
                type = types.port;
                default = 56664;
              };

              environmentFile = mkOption {
                type = types.nullOr types.path;
                default = null;
                example = "/var/lib/secrets/hvorSecrets";
              };
            };
          };
          config = lib.mkIf cfg.enable {
            systemd.services.hvor = {
              enable = true;
              script =
                let
                  args = [
                    "--ts-key-path ${cfg.tailscaleKeyPath}"
                    "--listen-addr localhost:${toString cfg.localhostPort}"
                  ]
                  ++ lib.optionals cfg.verbose [ "--verbose" ];
                in
                ''
                  ${cfg.package}/bin/hvor ${lib.concatStringsSep " " args}
                '';
              wantedBy = [ "multi-user.target" ];
              after = [ "network-online.target" ];
              wants = [ "network-online.target" ];
              serviceConfig = {
                User = cfg.user;
                Group = cfg.group;
                Restart = "always";
                RestartSec = "15";
                WorkingDirectory = cfg.dataDir;
                EnvironmentFile = lib.optional (cfg.environmentFile != null) cfg.environmentFile;
              };
              path = [ cfg.package ];
            };
          };
        };
    };
}
