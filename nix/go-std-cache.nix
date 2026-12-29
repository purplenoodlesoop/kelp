# Go's standard library in the go command's own cache, for what that
# command makes: programs for another system, libraries and benchmarks. It changes only with the pinned Go.
{
  pkgs,
  # As in program.nix.
  erasing ? false,
  # The GOOS and GOARCH of another platform that programs are built for, which has
  # no C compiler here.
  target ? null,
}:
pkgs.runCommandCC "kelp-go-std-cache"
  (
    {
      nativeBuildInputs = [ pkgs.go ];
    }
    // pkgs.lib.optionalAttrs erasing { GOEXPERIMENT = "runtimesecret"; }
    // pkgs.lib.optionalAttrs (target != null) target
  )
  ''
    export HOME=$TMPDIR GOPROXY=off GOENV=off GOFLAGS= GOCACHE=$TMPDIR/cache
    CGO_ENABLED=0 go build -trimpath std
    ${pkgs.lib.optionalString (target == null) "CGO_ENABLED=1 go build -trimpath std"}
    rm -f "$GOCACHE/trim.txt" "$GOCACHE/testexpire.txt"
    mv "$GOCACHE" "$out"
  ''
