{
  pkgs,
  lib,
  nixpkgs,
  ...
}:
let
  inherit (lib) fileset;
  inherit (pkgs.stdenv.hostPlatform) system;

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
  };

  # kelp.lib.project of the flake, for this system.
  project = import ./project.nix {
    self.packages.${system} = { inherit kelp; };
    inherit nixpkgs;
  };

  projects = import ./project-check.nix { inherit pkgs kelp project; };

  # Every sample that the website shows, compiled and tested.
  website-samples =
    let
      checks = (project { src = ../website/samples; }).checks.${system};
    in
    pkgs.linkFarm "website-samples" checks;

  per-module = import ./program-check.nix { inherit pkgs kelp; };

  # The protoc plugin that writes modules for Lib.Protobuf and Lib.Rpc.
  generator = project {
    src = ../tools/protoc-gen-kelp;
    main = "Main";
  };
  protoc-gen-kelp = generator.packages.${system}.release;
  generator-tests = pkgs.linkFarm "generator-tests" generator.checks.${system};

  # Lib.Protobuf, Lib.Rpc and Lib.Sqlite against Go's own implementations. Their
  # tests also hold every Go.pure in the wrappers to its promise (rt/promise.go).
  wrappers = pkgs.linkFarm "wrappers" (
    lib.mapAttrs (_: check: derivation (check.drvAttrs // { KELP_CHECK_PROMISES = "1"; }))
      (project {
        src = ../tests/wrappers;
        testTimeout = "3m";
      }).checks.${system}
  );

  # Lib.WireGuard, Lib.Network and Lib.Firewall on a kernel.
  netlibs-vm = import ./netlibs-vm-test.nix { inherit pkgs kelp; };

  # The modules committed there are what the generator writes now.
  wrappers-generated =
    pkgs.runCommandLocal "wrappers-generated"
      {
        nativeBuildInputs = [
          kelp
          protoc-gen-kelp
          pkgs.protobuf
          pkgs.protoc-gen-go
          pkgs.protoc-gen-go-grpc
        ];
      }
      ''
        mkdir new
        sh ${../tests/wrappers}/generate.sh "$PWD/new"
        find new -name '*.kelp' | while read -r file; do
          diff -u "${../tests/wrappers}/''${file#new/}" "$file" || {
            echo "run: nix run .#wrappers-generate"
            exit 1
          }
        done
        touch "$out"
      '';

  # What every project needs and none changes, for the binary cache that CI
  # publishes to (.github/workflows/publish.yml). The rest of what they need,
  # Go and the C toolchain, is in the cache of nixpkgs.
  prebuilt =
    let
      sharedBy =
        erasing:
        (import ./program.nix { inherit pkgs kelp erasing; } {
          src = ../template;
          name = "template";
          mains = { };
        }).shared;
      paths = [
        kelp
        protoc-gen-kelp
      ]
      ++ sharedBy false
      ++ lib.optionals pkgs.stdenv.hostPlatform.isLinux (sharedBy true);
    in
    pkgs.writeTextDir "paths" (lib.concatLines (lib.unique (map toString paths)));

  # An installed program must not bring along what it was made with, Go's 220 MB
  # above all.
  installed-programs = import ./installed-check.nix { inherit pkgs kelp project; };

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
            (fileset.fileFilter (file: file.hasExt "kelp") ../tests/netlibs)
            (fileset.fileFilter (file: file.hasExt "kelp") ../tests/wrappers)
            (fileset.fileFilter (file: file.hasExt "kelp") ../tools)
          ];
        };
      }
      ''
        cd "$src"
        ${lib.getExe kelp} fmt --check std lib examples template tests/netlibs tests/wrappers tools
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
        actionlint ${../.github/workflows}/*.yml
        touch "$out"
      '';
  checks =
    goTests
    // {
      inherit
        kelp
        per-module
        projects
        installed-programs
        website-samples
        wrappers
        wrappers-generated
        generator-tests
        kelp-fmt-check
        fmt-check
        workflow-check
        # Not a check, but kept with them by CI, and as slow to make.
        shipped
        ;
    }
    # CI's ARM machines cannot run a virtual machine.
    // lib.optionalAttrs (pkgs.stdenv.hostPlatform.system == "x86_64-linux") { inherit netlibs-vm; };

  # What CI runs on one machine each (nix/ci.sh).
  ciParts = {
    compiler = [
      "test-base"
      "test-check"
      "test-goimport"
      "test-rt"
    ];
    # As long by itself as each of the others.
    emitter = [ "test-emit" ];
    programs = [
      "case-sources"
      "e2e"
      "library"
      "per-module-edits"
      "test-driver"
    ];
    # Before "rest", which is not begun when one of these fails.
    format = [
      "fmt-check"
      "kelp-fmt-check"
      "workflow-check"
    ];
  };
in
{
  flake = {
    packages = {
      inherit kelp prebuilt protoc-gen-kelp;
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
      goStdCache = import ./go-std-cache.nix { inherit pkgs; };
    };
  };
}
