{
  pkgs,
  lib,
  nixpkgs,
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
    version = "0.3.0";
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
    # Kelp compiles with the Go that it is built with, and brings it.
    allowGoReference = true;
    ldflags = [ "-X main.goDir=${pkgs.go}/bin" ];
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
  protoc-gen-kelp = generator.packages.${system}.default;
  generator-tests = pkgs.linkFarm "generator-tests" generator.checks.${system};

  # Lib.Protobuf, Lib.Rpc and Lib.Sqlite against Go's own implementations. Their
  # tests also hold every Go.pure in the wrappers to its promise (rt/promise.go).
  wrappers = pkgs.linkFarm "wrappers" (
    lib.mapAttrs (_: check: derivation (check.drvAttrs // { KELP_CHECK_PROMISES = "1"; }))
      (project {
        src = ../tests/wrappers;
        testTimeout = "3m";
        testFiles = lib.genAttrs [ "sleep" "stty" "cat" ] (lib.getExe' pkgs.coreutils);
      }).checks.${system}
  );

  # Lib.WireGuard, Lib.Network and Lib.Firewall on a kernel.
  netlibs-vm = import ./netlibs-vm-test.nix { inherit pkgs kelp; };

  # What the compiler says of programs that use the libraries wrongly. They need
  # the Go modules of the project, which the cases in tests/ cannot have.
  refused =
    name: project: wrong: env:
    let
      inherit
        (import ./program.nix { inherit pkgs kelp; } {
          src = project;
          inherit name;
          mains = { };
        })
        goModules
        ;
    in
    pkgs.runCommandLocal "${name}-refused"
      (
        env
        // {
          nativeBuildInputs = [
            kelp
            pkgs.go
          ];
        }
      )
      ''
        export HOME=$TMPDIR GOPROXY=off CGO_ENABLED=0 KELP_IMPORT_CACHE=$TMPDIR/imports
        # Each program is a project of its own.
        for program in ${wrong}/*.kelp; do
          name=$(basename "$program" .kelp)
          mkdir "$name"
          cp ${project}/go.{mod,sum} "$program" "$name"
          ln -s ${goModules} "$name/vendor"
          sh ${./sources.sh} "$name" >sources
          ! kelp compile-module check --source sources --project "$name" --out checked >said 2>&1
          diff -u "${wrong}/$name.txt" said
        done
        touch "$out"
      '';
  netlibs-refused = refused "netlibs" ../tests/netlibs ../tests/netlibs-refused { GOOS = "linux"; };
  wrappers-refused = refused "wrappers" ../tests/wrappers ../tests/wrappers-refused { };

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
        mkdir -p new lib
        sh ${../tests/wrappers}/generate.sh "$PWD/new" "$PWD/lib"
        same() {
          diff -u "$1" "$2" || {
            echo "run: nix run .#wrappers-generate"
            exit 1
          }
        }
        find new -name '*.kelp' | while read -r file; do
          same "${../tests/wrappers}/''${file#new/}" "$file"
        done
        find lib -name '*.kelp' | while read -r file; do
          same "${../lib}/''${file#lib/}" "$file"
        done
        touch "$out"
      '';

  # The documentation of the modules that ship with Kelp, without a project.
  doc = pkgs.runCommandLocal "kelp-doc" { } ''
    touch none
    ${lib.getExe kelp} compile-module doc --source none --out "$out"
  '';

  # What every project needs and none changes, for the binary cache that CI
  # publishes to (.github/workflows/publish.yml). The rest of what they need,
  # Go and the C toolchain, is in the cache of nixpkgs.
  prebuilt =
    let
      inherit
        (import ./program.nix { inherit pkgs kelp; } {
          src = ../template;
          name = "template";
          mains = { };
        })
        shared
        ;
    in
    pkgs.writeTextDir "paths" (
      lib.concatLines (
        map toString (
          [
            kelp
            protoc-gen-kelp
          ]
          ++ shared
        )
      )
    );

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
            ../tests/netlibs-refused
            ../tests/wrappers-refused
            (fileset.fileFilter (file: file.hasExt "kelp") ../tests/wrappers)
            (fileset.fileFilter (file: file.hasExt "kelp") ../tools)
          ];
        };
      }
      ''
        cd "$src"
        ${lib.getExe kelp} fmt --check std lib examples template tests/netlibs tests/netlibs-refused tests/wrappers tests/wrappers-refused tools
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
  # Whose word CI takes for what has passed already.
  ci-plan = pkgs.runCommandLocal "ci-plan" { nativeBuildInputs = [ pkgs.jq ]; } ''
    bash ${./ci-test.sh} ${./ci.sh}
    touch "$out"
  '';
  # Another Go on the PATH, and none at all, change nothing: kelp has its own. The
  # benchmarks that it runs still find what the user has.
  own-go = pkgs.runCommandLocal "own-go" { } ''
    export HOME=$TMPDIR GOROOT=/nowhere
    mkdir bin project
    printf '#!/bin/sh\necho "a stranger was asked" >&2\nexit 1\n' >bin/go
    chmod +x bin/go
    cd project
    printf 'module example.org/own\n\ngo ${lib.versions.majorMinor pkgs.go.version}\n' >go.mod
    cat >Main.kelp <<'END'
    import go "strings" as Strings
    import Std.Process

    where[Bench, Go]() {
      where = (name) -> Process.variable(name).getOr("")
      Process.print("''${Strings.ToUpper("own")} ''${where("PATH")} ''${where("GOROOT")}")
      Bench.measure(() -> 1)
    }
    END
    sh ${./sources.sh} . >sources
    for path in "$TMPDIR/bin:$PATH" "$PATH"; do
      PATH=$path ${lib.getExe kelp} compile-module bench --source sources --project . --main Main --out made
      PATH=$path ${lib.getExe kelp} compile-module run-bench --tests made --benchtime 1x 2>said
      echo "OWN $path /nowhere" | diff - said
      rm -r made
    done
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
        own-go
        website-samples
        wrappers
        netlibs-refused
        wrappers-refused
        wrappers-generated
        generator-tests
        kelp-fmt-check
        fmt-check
        workflow-check
        # Not a check, but kept with them by CI, and as slow to make.
        shipped
        ci-plan
        ;
    }
    # CI's ARM machines cannot run a virtual machine.
    // lib.optionalAttrs (pkgs.stdenv.hostPlatform.system == "x86_64-linux") { inherit netlibs-vm; };

  # What CI runs on one machine each (nix/ci.sh), in parts that take about as
  # long: the longest sets the time of a run. nix/outputs.nix adds "rest".
  # A cache is found by how its name begins, so no part may be called as another one
  # with a dash and more.
  # GitHub gives five macOS machines at a time, and ARM's have the same parts.
  ciParts =
    let
      packages = [
        "test-base"
        "test-check"
        "test-goimport"
        "test-highlight"
        "test-rt"
        # nix/website.nix. Cloudflare builds the site from main and keeps the old
        # one when that fails, so a page that shows code nobody compiles is found here.
        "website"
      ];
      driver = [
        "case-sources"
        "test-driver"
      ];
      wrappers = [
        "generator-tests"
        "wrappers"
        "wrappers-generated"
        "wrappers-refused"
      ];
      others = [
        "bench-allocations"
        "test-gocache"
      ];
    in
    {
      # Before "rest", which is not begun when one of these fails.
      format = [
        "fmt-check"
        "kelp-fmt-check"
        "workflow-check"
      ];
    }
    // (
      if system == "x86_64-linux" then
        {
          compiler = packages ++ driver;
          emitter = [ "test-emit" ] ++ others;
          conformance = [ "test-emit-corpus" ];
          programs = [
            "e2e"
            "e2e-more"
          ];
          steps = [
            "per-module-edits"
            "library"
            "skills"
          ];
          inherit wrappers;
          corpus = [
            "corpus-import"
            "corpus-use"
            "netlibs-vm"
          ];
        }
      else
        {
          compiler =
            packages
            ++ wrappers
            ++ [
              "netlibs-refused"
              "own-go"
              "website-samples"
            ];
          conformance = [
            "test-emit-corpus"
            "skills"
          ]
          ++ driver
          ++ others;
          programs = [
            "e2e"
            "test-emit"
          ];
          steps = [
            "per-module-edits"
            "e2e-more"
            "library"
          ];
        }
        # macOS does not have these (nix/tests.nix).
        // lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
          corpus = [
            "corpus-import"
            "corpus-use"
          ];
        }
    );

  # What CI keeps between runs besides the checks (nix/ci.sh).
  ciKeeps = {
    inherit (goCache) cache;
    inherit corpusModules corpusCache;
    inherit (kelp) goModules;
    goStd = import ./go-std.nix { inherit pkgs; };
    goStdCache = import ./go-std-cache.nix { inherit pkgs; };
  };
in
{
  inherit checks;
  packages = {
    inherit
      kelp
      prebuilt
      protoc-gen-kelp
      doc
      ;
    default = kelp;
  };
  shell = [
    pkgs.go
    pkgs.gopls
    pkgs.nixfmt
  ];
  inherit ciParts ciKeeps;
}
