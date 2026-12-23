# Go's standard library as archives, with an importcfg that lists them.
{
  pkgs,
  # As in program.nix.
  erasing ? false,
}:
pkgs.runCommandLocal "kelp-go-std"
  (
    {
      nativeBuildInputs = [ pkgs.go ];
    }
    // pkgs.lib.optionalAttrs erasing { GOEXPERIMENT = "runtimesecret"; }
  )
  ''
    export HOME=$TMPDIR GOCACHE=$TMPDIR/go-cache GOENV=off GOFLAGS= CGO_ENABLED=0
    mkdir "$out"
    go list -export -deps -trimpath -buildvcs=false \
      -f '{{if .Export}}{{.ImportPath}} {{.Export}}{{end}}' std >packages
    while read -r path archive; do
      install -Dm444 "$archive" "$out/pkg/$path.a"
      echo "packagefile $path=$out/pkg/$path.a"
    done <packages | LC_ALL=C sort >importcfg
    mv importcfg "$out/importcfg"
  ''
