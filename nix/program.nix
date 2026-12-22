# Builds a Kelp program: kelp.lib.<system>.buildProgram.
{ pkgs, kelp }:
{
  # The directory with go.mod and the Kelp modules.
  src,
  # The entry module, "Main" or "Tools.Report".
  main ? "Main",
  name ? pkgs.lib.toLower (pkgs.lib.last (pkgs.lib.splitString "." main)),
  # The hash of the project's Go dependencies; null when it has none or
  # carries them in vendor/.
  vendorHash ? null,
  # The C libraries that Go packages of the program use through cgo. Kelp finds
  # out by itself whether cgo is needed.
  cgoInputs ? [ ],
}:
let
  vendor =
    (pkgs.buildGoModule {
      pname = "${name}-go";
      version = "0";
      inherit src vendorHash;
    }).goModules;
in
pkgs.stdenv.mkDerivation {
  inherit name src;
  nativeBuildInputs = [
    kelp
    pkgs.go
    pkgs.pkg-config
  ];
  buildInputs = cgoInputs;
  buildPhase = ''
    runHook preBuild
    export HOME=$TMPDIR GOCACHE=$TMPDIR/go-cache GOPROXY=off
    ${pkgs.lib.optionalString (vendorHash != null) "ln -s ${vendor} vendor"}
    kelp build -o "$out/bin/${name}" ${builtins.replaceStrings [ "." ] [ "/" ] main}.kelp
    runHook postBuild
  '';
  dontInstall = true;
  meta.mainProgram = name;
}
