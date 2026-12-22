{ pkgs, lib, ... }:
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
  kelpProjects = fileset.unions [
    (fileset.fileFilter (
      file:
      lib.any file.hasExt [
        "kelp"
        "json"
        "mod"
        "sum"
        "go"
      ]
    ) ../tests)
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
    env.CGO_ENABLED = "0";
    # The gate vets and tests every package, not only the subPackages that
    # buildGoModule builds.
    checkPhase = ''
      runHook preCheck
      go vet ./...
      go test ./...
      runHook postCheck
    '';
    meta.mainProgram = "kelp";
    # kelp.lib.buildProgram, for whoever holds the package.
    passthru.lib = { inherit buildProgram; };
  };

  buildProgram = import ./program.nix { inherit pkgs kelp; };

  per-module = import ./program-check.nix { inherit pkgs kelp; };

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
      ];
    };
    inherit vendorHash;
    env.CGO_ENABLED = "0";
    buildPhase = ''
      runHook preBuild
      runHook postBuild
    '';
    checkPhase = ''
      runHook preCheck
      go vet ./tests/...
      go test ./tests/...
      # The one test of a compiler package that reads the cases, which the
      # package above is built without.
      go test ./internal/check -run TestCaseSources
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
          ];
        };
      }
      ''
        cd "$src"
        ${lib.getExe kelp} fmt --check std lib examples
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
          ];
        };
      }
      ''
        cd "$src"
        nixfmt --check flake.nix nix/*.nix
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
      inherit kelp;
      default = kelp;
    };
    shell = [
      pkgs.go
      pkgs.gopls
      pkgs.nixfmt
    ];
    output.lib = { inherit buildProgram; };
    output.checks = {
      inherit
        kelp
        per-module
        e2e
        kelp-fmt-check
        fmt-check
        ;
    };
  };
}
