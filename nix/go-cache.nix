# What the checks need of Go that changes with the pinned Go and with go.mod,
# and not with the compiler. CI keeps it by the hash of this file and those.
{ pkgs, goModules }:
let
  inherit (pkgs.lib) fileset;

  # Go's standard library and the modules the compiler uses, compiled once for
  # every step that runs the go command. It changes with Go and with go.mod.
  goCache =
    let
      cache =
        pkgs.runCommandCC "kelp-go-cache"
          {
            nativeBuildInputs = [ pkgs.go ];
            src = fileset.toSource {
              root = ../.;
              fileset = fileset.unions [
                ../go.mod
                ../go.sum
              ];
            };
          }
          ''
            export HOME=$TMPDIR GOPROXY=off GOCACHE=$TMPDIR/cache
            cp -R "$src" project
            chmod -R u+w project
            cd project
            ln -s ${goModules} vendor
            CGO_ENABLED=0 go build std golang.org/x/...
            CGO_ENABLED=0 go build -trimpath golang.org/x/...
            CGO_ENABLED=1 go build std
            CGO_ENABLED=1 go build -race std
            CGO_ENABLED=0 go vet golang.org/x/mod/modfile || true
            rm -f "$GOCACHE/trim.txt" "$GOCACHE/testexpire.txt"
            mv "$GOCACHE" "$out"
          '';
    in
    {
      inherit cache;
      # Go wants to write to its cache, and removes what looks old from it.
      use = ''
        mkdir -p "$GOCACHE"
        cp -R ${cache}/. "$GOCACHE"
        chmod -R u+w "$GOCACHE"
        date +%s >"$GOCACHE/trim.txt"
      '';
    };

  # The modules of the corpus, fetched once by hash.
  corpusModules =
    (pkgs.buildGoModule {
      pname = "kelp-corpus";
      version = "0.1.0";
      src = fileset.toSource {
        root = ../tests/corpus/modules;
        fileset = fileset.unions [
          ../tests/corpus/modules/go.mod
          ../tests/corpus/modules/go.sum
          ../tests/corpus/modules/corpus.go
        ];
      };
      vendorHash = "sha256-pMvwo6cX+GQ3RSjcpSE29Gg3uCGw7DRtx2U3h1UQQHA=";
    }).goModules;

  # The modules' C code: SQLite takes minutes to compile, and to look at a
  # package that uses C the go command runs cgo. Go knows a package by its
  # directory, so this is done where the tests of the corpus do it.
  corpusCache =
    pkgs.runCommandCC "kelp-corpus-cache"
      {
        nativeBuildInputs = [ pkgs.go ];
        modules = fileset.toSource {
          root = ../tests/corpus/modules;
          fileset = ../tests/corpus/modules/corpus.go;
        };
        goMod = ../tests/corpus/modules/go.mod;
        goSum = ../tests/corpus/modules/go.sum;
      }
      ''
        export HOME=$TMPDIR GOPROXY=off GOCACHE=$TMPDIR/cache CGO_ENABLED=1
        project() {
          mkdir -p "$1"
          cd "$1"
          cp "$goMod" go.mod
          cp "$goSum" go.sum
          ln -s ${corpusModules} vendor
        }
        project "$NIX_BUILD_TOP/programs/notes"
        go build std github.com/mattn/go-sqlite3
        project "$NIX_BUILD_TOP/source/tests/corpus/modules"
        cp "$modules/corpus.go" .
        go list -compiled -deps std . >/dev/null
        rm -f "$GOCACHE/trim.txt"
        mv "$GOCACHE" "$out"
      '';
in
{
  inherit goCache corpusModules corpusCache;
}
