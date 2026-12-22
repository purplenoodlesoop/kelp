{
  pkgs,
  lib,
  nixpkgs,
  ...
}:
let
  inherit (lib) fileset;

  goSource = fileset.unions [
    ../go.mod
    ../go.sum
    ../embed.go
    ../cmd
    ../internal
    ../rt
    ../std
    ../lib
  ];

  # Example projects and end-to-end cases are Kelp sources plus the files a
  # Go module needs; generated output (_kelp, binaries) never enters the
  # store.
  kelpProjects =
    let
      # The corpus test has a check of its own.
      cases = fileset.fileFilter (
        file:
        lib.any file.hasExt [
          "kelp"
          "json"
          "mod"
          "sum"
          "go"
          "facts"
        ]
      ) ../tests;
    in
    fileset.unions [
      (fileset.difference cases ../tests/corpus)
      (fileset.fileFilter (
        file:
        lib.any file.hasExt [
          "kelp"
          "mod"
          "sum"
          "go"
        ]
      ) ../examples)
      ../examples/http/vendor
    ];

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
    # What the compiler carries about Go's standard library, made with the Go
    # that Kelp is pinned to.
    preBuild = ''
      go run ./internal/goimport/stdgen
    '';
    # Not in the step that fetches the modules, which would run it as well.
    overrideModAttrs = _: { preBuild = ""; };
    env.CGO_ENABLED = "0";
    env.KELP_SHIPPED = "required";
    # The gate vets and tests every package, not only the subPackages that
    # buildGoModule builds.
    checkPhase = ''
      runHook preCheck
      go vet ./...
      # Concurrent programs run under Go's race detector too, which must work
      # here instead of being skipped.
      KELP_REQUIRE_RACE=1 go test ./...
      CGO_ENABLED=1 go test -race ./rt
      runHook postCheck
    '';
    meta.mainProgram = "kelp";
    # kelp.lib.buildProgram, for whoever holds the package.
    passthru.lib = { inherit buildProgram; };
  };

  buildProgram = import ./build-program.nix { inherit pkgs kelp; };

  projects = import ./project-check.nix { inherit pkgs nixpkgs kelp; };

  per-module = import ./program-check.nix { inherit pkgs kelp; };

  # The protoc plugin that writes modules for Lib.Protobuf and Lib.Rpc.
  protoc-gen-kelp = buildProgram {
    src = ../tools/protoc-gen-kelp;
    name = "protoc-gen-kelp";
    release = true;
  };

  # Lib.Protobuf, Lib.Rpc and Lib.Sqlite against Go's own implementations.
  wrappers =
    let
      project = buildProgram {
        src = ../tests/wrappers;
        main = null;
        testTimeout = "3m";
      };
    in
    pkgs.linkFarm "wrappers" project.checks;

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

  netlibs-vm = import ./netlibs-vm-test.nix { inherit pkgs kelp; };

  # The end-to-end harness drives the compiler in-process, so it is a Go
  # test of this module; kept apart from the package so that editing an
  # example or a case does not rebuild the compiler. The examples carry
  # their own Go dependencies in vendor/, so it runs offline.
  e2e = pkgs.buildGoModule {
    pname = "kelp-e2e";
    version = "0.1.0";
    src = fileset.toSource {
      root = ../.;
      fileset = fileset.unions [
        goSource
        kelpProjects
        # The library's approved API, which a test compares std/ with.
        ../doc/std-api
        # The skills, whose samples a test compiles.
        ../skills
      ];
    };
    inherit vendorHash;
    env.CGO_ENABLED = "0";
    # The case of a Go package that needs C must not be skipped here.
    env.KELP_E2E_CC = "required";
    buildPhase = ''
      runHook preBuild
      runHook postBuild
    '';
    checkPhase = ''
      runHook preCheck
      go vet ./tests
      go test ./tests
      # The tests of compiler packages that read the cases and examples, which
      # the package above is built without.
      go test ./internal/check -run TestCaseSources
      go test ./internal/driver -run TestModulesCompileAsInABuild
      runHook postCheck
    '';
    installPhase = ''
      touch "$out"
    '';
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

  # Imports the standard library and widely used modules into Kelp and
  # reports what is unavailable.
  corpus = pkgs.buildGoModule {
    pname = "kelp-corpus-test";
    version = "0.1.0";
    src = fileset.toSource {
      root = ../.;
      fileset = fileset.unions [
        goSource
        (fileset.fileFilter (
          file:
          lib.any file.hasExt [
            "go"
            "mod"
            "sum"
            "kelp"
          ]
        ) ../tests/corpus)
      ];
    };
    inherit vendorHash;
    env.KELP_CORPUS = "required";
    buildPhase = ''
      runHook preBuild
      runHook postBuild
    '';
    checkPhase = ''
      runHook preCheck
      ln -s ${corpusModules} tests/corpus/modules/vendor
      go test ./tests/corpus -v -timeout 40m
      runHook postCheck
    '';
    installPhase = ''
      touch "$out"
    '';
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
            goSource
            kelpProjects
            ../flake.nix
            ../nix
            ../template/flake.nix
            (fileset.fileFilter (file: file.name == "flake.nix") ../examples)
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
in
{
  flake = {
    packages = {
      inherit kelp protoc-gen-kelp;
      default = kelp;
    };
    shell = [
      pkgs.go
      pkgs.gopls
      pkgs.nixfmt
    ];
    output.checks = {
      inherit
        kelp
        per-module
        projects
        e2e
        cgo-program
        wrappers
        wrappers-generated
        kelp-fmt-check
        fmt-check
        ;
    }
    # It is about Go packages and not the platform, and takes longer than its
    # time limit on CI's macOS machines.
    // lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux { inherit corpus; }
    # CI's ARM machines cannot run a virtual machine.
    // lib.optionalAttrs (pkgs.stdenv.hostPlatform.system == "x86_64-linux") { inherit netlibs-vm; };
  };
}
