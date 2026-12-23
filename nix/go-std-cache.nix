# Go's standard library in the go command's own cache, for release builds,
# which that command makes. It changes only with the pinned Go.
{
  pkgs,
  # As in program.nix.
  erasing ? false,
}:
pkgs.runCommandCC "kelp-go-std-cache"
  (
    {
      nativeBuildInputs = [ pkgs.go ];
    }
    // pkgs.lib.optionalAttrs erasing { GOEXPERIMENT = "runtimesecret"; }
  )
  ''
    export HOME=$TMPDIR GOPROXY=off GOENV=off GOFLAGS= GOCACHE=$TMPDIR/cache
    CGO_ENABLED=0 go build -trimpath std
    CGO_ENABLED=1 go build -trimpath std
    rm -f "$GOCACHE/trim.txt" "$GOCACHE/testexpire.txt"
    mv "$GOCACHE" "$out"
  ''
