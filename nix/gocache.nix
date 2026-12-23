# Finished caches of the go command, read where they are in the store. `use` is
# shell code for a build that runs the go command: what is new goes to $GOCACHE.
{ pkgs }:
let
  gocache = pkgs.runCommandLocal "kelp-gocache" { nativeBuildInputs = [ pkgs.go ]; } ''
    export HOME=$TMPDIR GOPROXY=off GOENV=off GOFLAGS= GOCACHE=$TMPDIR/cache CGO_ENABLED=0
    cp ${./gocache/main.go} main.go
    mkdir -p "$out/bin"
    go build -trimpath -ldflags="-s -w" -o "$out/bin/gocache" main.go
  '';
in
{
  program = gocache;
  use = finished: ''
    export GOCACHE="''${GOCACHE:-$TMPDIR/go-cache}"
    mkdir -p "$GOCACHE"
    export GOCACHEPROG="${gocache}/bin/gocache $GOCACHE ${pkgs.lib.concatStringsSep " " (map toString finished)}"
  '';
}
