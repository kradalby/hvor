{
  description = "hvor - where am I webpage";

  # Inputs are tack pins (.tack/pins.toml); `tack update` moves them.
  # Placeholders so plain flakes can `follows` them (manic-systems/tack#260).
  inputs = {
    empty = {
      url = "file+https://raw.githubusercontent.com/NixOS/nixpkgs/619c39f6eac5d1ed6b8f073a9414baf7034b2356/nixos/tests/empty-file";
      flake = false;
    };
    nixpkgs.follows = "empty";
    go.follows = "empty";
    flake-utils.follows = "empty";
  };

  outputs =
    args:
    let
      inputs = (import ./.tack) {
        overrides = args.tackOverrides or { };
        flakeInputs = args;
      };
      inherit (inputs) nixpkgs flake-utils kranix;
      kn = kranix.lib;
      callApp = pkgs: kn.callGoApp pkgs inputs.go ./package.nix { };
      common = pkgs: {
        inherit pkgs;
        root = ./.;
        pname = "hvor";
        inherit (callApp pkgs) vendorHash;
        goSource = inputs.go;
        embedDirs = [ ./static ];
        extraSrc = [ ./input.css ];
        package = callApp pkgs;
      };
    in
    {
      overlays.default = final: _: { hvor = callApp final; };
    }
    # eachDefaultSystem still lists x86_64-darwin, which nixpkgs 26.11 dropped:
    # evaluating any output for it throws.
    // flake-utils.lib.eachSystem [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ] (
      system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
        c = common pkgs;
        hvor = callApp pkgs;
        dev = kn.goDevTools c;
        buildDeps = [
          pkgs.git
          dev.go
        ];
        devDeps = buildDeps ++ [
          dev.golangci-lint
          dev.gofumpt
          dev.gopls
          pkgs.prek
          pkgs.entr
          pkgs.tailwindcss_4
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
        packages = {
          inherit hvor;
          default = hvor;
        };

        formatter = kn.formatter c;

        checks = {
          build = hvor;
          golangci-lint = kn.goLint c;
          formatting = kn.goFormat c;
        };

        # `nix run`
        apps =
          let
            # mkApp drops meta, and `nix flake check` warns on apps without it.
            app = flake-utils.lib.mkApp { drv = hvor; } // {
              meta.description = "Run the hvor web server";
            };
          in
          {
            hvor = app;
            default = app;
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
                default = callApp pkgs;
                defaultText = literalExpression "hvor built with the flake's pinned Go on this system's pkgs";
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

              listenHost = mkOption {
                type = types.str;
                default = "localhost";
                description = "Address the public site listens on, for a reverse proxy on another host.";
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
                    "--listen-addr ${cfg.listenHost}:${toString cfg.localhostPort}"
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
