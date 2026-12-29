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
  vendorHash = "sha256-5Lwg7JdOimyYdp15yTZ7zgmWHT8Af1r0JWMt9oiou0o=";
  nativeBuildInputs = [ tailwindcss_4 ];
  preBuild = ''
    tailwindcss --input ./input.css --output ./static/tailwind.css
  '';
  meta.mainProgram = "hvor";
}
