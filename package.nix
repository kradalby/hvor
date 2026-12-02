# callPackage-style, so `.override { buildGoModule = …; }` swaps the Go.
{
  lib,
  buildGoModule,
  tailwindcss_4,
}:
buildGoModule {
  pname = "hvor";
  version = "0-unstable-2026-12-01";
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./go.mod
      ./go.sum
      (lib.fileset.fileFilter (f: f.hasExt "go") ./.)
      ./static
      ./input.css
      ./testdata
    ];
  };
  vendorHash = "sha256-Djhk0B34ircW0Rs81nUQH7nF7YvVgAgRKOKFFpR58kE=";
  nativeBuildInputs = [ tailwindcss_4 ];
  preBuild = ''
    tailwindcss --input ./input.css --output ./static/tailwind.css
  '';
  meta.mainProgram = "hvor";
}
