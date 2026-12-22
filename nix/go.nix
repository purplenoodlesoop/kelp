{
  pkgs,
  lib,
  nixpkgs,
  ...
}:
let
  inherit (lib) fileset;

  # What the compiler is built from; its tests are checks of their own.
  goSource = fileset.difference (fileset.unions [
    ../go.mod
    ../go.sum
    ../embed.go
    ../cmd
    ../internal
    ../rt
    ../std
    ../lib
  ]) (fileset.fileFilter (file: lib.hasSuffix "_test.go" file.name) ../.);

  vendorHash = "sha256-/EMOJw54/i6fSfxTPheLarhDo7CK3YkSPENg8Wf7jtw=";

  kelp = pkgs.buildGoModule {
    pname = "kelp";
    version = "0.1.0";
    src = fileset.toSource {
      root = ../.;
      fileset = goSource;
    };
    inherit vendorHash;
    subPackages = [ "cmd/kelp" ];
    preBuild = ''
      cp -f ${shipped} internal/goimport/stdcache/std.zip
      ${goCache.use}
    '';
    # Not in the step that fetches the modules.
    overrideModAttrs = _: { preBuild = ""; };
    env.CGO_ENABLED = "0";
    # The tests are checks of their own (nix/tests.nix), which run while what
    # needs the compiler is built.
    doCheck = false;
    meta.mainProgram = "kelp";
    # kelp.lib.buildProgram, for whoever holds the package.
    passthru.lib = { inherit buildProgram; };
  };

  buildProgram = import ./build-program.nix { inherit pkgs kelp; };

  projects = import ./project-check.nix { inherit pkgs nixpkgs kelp; };

  per-module = import ./program-check.nix { inherit pkgs kelp; };

  # What the compiler carries about Go's standard library, made with the Go
  # that Kelp is pinned to.
  shipped =
    pkgs.runCommand "kelp-std.zip"
      {
        nativeBuildInputs = [ pkgs.go ];
        src = fileset.toSource {
          root = ../.;
          fileset = fileset.difference (fileset.unions [
            ../go.mod
            ../go.sum
            ../internal/goimport
            ../internal/types
            ../internal/diag
          ]) (fileset.fileFilter (file: lib.hasSuffix "_test.go" file.name) ../.);
        };
      }
      ''
        export HOME=$TMPDIR GOPROXY=off GOCACHE=$TMPDIR/go-cache CGO_ENABLED=0
        ${goCache.use}
        cp -R "$src" project
        chmod -R u+w project
        cd project
        ln -s ${kelp.goModules} vendor
        go run ./internal/goimport/stdgen
        mv internal/goimport/stdcache/std.zip "$out"
      '';

  caches = import ./go-cache.nix {
    inherit pkgs;
    inherit (kelp) goModules;
  };
  inherit (caches) goCache corpusModules corpusCache;

  goTests = import ./tests.nix {
    inherit
      pkgs
      goCache
      shipped
      corpusModules
      corpusCache
      ;
    inherit (kelp) goModules;
  };

  # A program whose Go package uses a C library from cgoInputs.
  cgo-program =
    let
      program = buildProgram {
        src = ../tests/nix_cgo;
        cgoInputs = [ pkgs.zlib ];
      };
    in
    pkgs.runCommandLocal "cgo-program" { } ''
      [ "$(${lib.getExe program})" = 300286872 ]
      touch "$out"
    '';

  kelp-fmt-check =
    pkgs.runCommandLocal "kelp-fmt-check"
      {
        src = fileset.toSource {
          root = ../.;
          fileset = fileset.unions [
            ../std
            ../lib
            (fileset.fileFilter (file: file.hasExt "kelp") ../examples)
            (fileset.fileFilter (file: file.hasExt "kelp") ../template)
          ];
        };
      }
      ''
        cd "$src"
        ${lib.getExe kelp} fmt --check std lib examples template
        touch "$out"
      '';

  fmt-check =
    pkgs.runCommandLocal "fmt-check"
      {
        nativeBuildInputs = [
          pkgs.go
          pkgs.nixfmt
        ];
        src = fileset.toSource {
          root = ../.;
          fileset = fileset.unions [
            (fileset.fileFilter (
              file:
              lib.any file.hasExt [
                "go"
                "nix"
              ]
            ) ../.)
          ];
        };
      }
      ''
        cd "$src"
        nixfmt --check flake.nix nix/*.nix template/flake.nix examples/*/flake.nix
        # Vendored third-party code is checked in as its authors wrote it.
        unformatted=$(find . -name '*.go' -not -path '*/vendor/*' -print0 | xargs -0 gofmt -l)
        if [ -n "$unformatted" ]; then
          echo "gofmt needed: $unformatted"
          exit 1
        fi
        touch "$out"
      '';
  # GitHub refuses an invalid workflow without saying where the mistake is.
  workflow-check =
    pkgs.runCommandLocal "workflow-check" { nativeBuildInputs = [ pkgs.actionlint ]; }
      ''
        actionlint ${../.github/workflows/check.yml}
        touch "$out"
      '';
  checks = goTests // {
    inherit
      kelp
      per-module
      projects
      cgo-program
      kelp-fmt-check
      fmt-check
      workflow-check
      # Not a check, but kept with them by CI, and as slow to make.
      shipped
      ;
  };

  # What CI runs on one machine each where it has several (nix/ci.sh).
  ciParts = {
    compiler = [
      "test-base"
      "test-check"
      "test-emit"
      "test-goimport"
      "test-rt"
    ];
    programs = [
      "case-sources"
      "e2e"
      "test-driver"
    ];
  };
in
{
  flake = {
    packages = {
      inherit kelp;
      default = kelp;
    };
    shell = [
      pkgs.go
      pkgs.gopls
      pkgs.nixfmt
    ];
    output.checks = checks;
    output.ciParts = ciParts // {
      rest = lib.subtractLists (lib.concatLists (lib.attrValues ciParts)) (lib.attrNames checks);
    };
    # What CI keeps between runs besides the checks (nix/ci.sh).
    output.ciKeeps = {
      inherit (goCache) cache;
      inherit corpusModules corpusCache;
      inherit (kelp) goModules;
      goStd = import ./go-std.nix { inherit pkgs; };
    };
  };
}
