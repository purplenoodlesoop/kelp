{
  pkgs,
  lib,
  ...
}:
let
  # The tree is not always a git checkout, so the root is found by walking up
  # to flake.nix instead of asking git.
  toRoot = ''
    root=$PWD
    while [ ! -e "$root/flake.nix" ]; do
      [ "$root" = / ] && { echo "flake.nix not found above $PWD" >&2; exit 1; }
      root=$(dirname "$root")
    done
    cd "$root"
  '';
  go = "${pkgs.go}/bin/go";
  # The go command the compiler runs must be the flake's, not the machine's.
  goPath = "export PATH=${lib.makeBinPath [ pkgs.go ]}:$PATH";
  haskell = pkgs.haskellPackages.ghcWithPackages (p: [
    p.aeson
    p.unordered-containers
    p.vector
    p.vector-algorithms
  ]);
in
{
  tasks = {
    fmt = {
      description = "Format Nix, Go and Kelp sources";
      body = ''
        set -euo pipefail
        ${toRoot}
        ${pkgs.nixfmt}/bin/nixfmt flake.nix nix/*.nix template/flake.nix examples/*/flake.nix
        ${pkgs.findutils}/bin/find . -name '*.go' -not -path '*/vendor/*' -print0 \
          | ${pkgs.findutils}/bin/xargs -0 ${pkgs.go}/bin/gofmt -w
        ${go} run ./cmd/kelp fmt std lib examples template tests/netlibs tests/netlibs-refused tests/wrappers tests/wrappers-refused tools
      '';
    };

    test = {
      description = "Vet and test every Go package, end-to-end cases included";
      body = ''
        set -euo pipefail
        ${toRoot}
        ${goPath}
        ${go} vet ./...
        ${go} test ./...
      '';
    };

    e2e-update = {
      description = "Rewrite the expectations of the end-to-end cases from the actual output";
      body = ''
        set -euo pipefail
        ${toRoot}
        ${goPath}
        ${go} test ./tests/... -update
      '';
    };

    wrappers-generate = {
      description = "Write the code of tests/wrappers/proto and the messages in lib/Lib/Protobuf again";
      body = ''
        set -euo pipefail
        ${toRoot}
        export PATH=${
          lib.makeBinPath [
            pkgs.go
            pkgs.protobuf
            pkgs.protoc-gen-go
            pkgs.protoc-gen-go-grpc
          ]
        }:$PATH
        bin=$(mktemp -d)
        trap 'rm -rf "$bin"' EXIT
        go build -o "$bin/kelp" ./cmd/kelp
        export PATH="$bin:$PATH"
        (cd tools/protoc-gen-kelp && kelp build -o "$bin/protoc-gen-kelp" Main.kelp)
        sh tests/wrappers/generate.sh
      '';
    };

    measure = {
      description = "Time a cold build and a one-line-edit rebuild of examples/users into doc/measurements.md";
      body = ''
        set -euo pipefail
        ${toRoot}
        ${goPath}
        exec ${pkgs.bash}/bin/bash ${./measure.sh}
      '';
    };

    bench = {
      description = "Run the benchmark programs as release builds next to Go and Haskell; KELP_BENCH selects some";
      body = ''
        set -euo pipefail
        ${toRoot}
        ${goPath}
        out=$(mktemp -d)
        trap 'rm -rf "$out"' EXIT
        ${haskell}/bin/ghc -O2 -v0 -outputdir "$out" -o "$out/bench" bench/haskell/Main.hs
        KELP_BENCH_HASKELL="$out/bench" ${go} test ./internal/emit \
          -run TestEmittedBenchmarks -emitbench -v -timeout 60m
      '';
    };

    measure-modules = {
      description = "Time per-module Nix builds of a synthetic codebase: evaluation, cold, one-line edit";
      body = ''
        set -euo pipefail
        ${toRoot}
        export PATH=${
          lib.makeBinPath [
            pkgs.go
            pkgs.coreutils
            pkgs.gawk
          ]
        }:$PATH
        # Built here and not taken from the flake's package: the dev shell
        # holds every task, and would build and test the compiler first.
        bin=$(mktemp -d)
        trap 'rm -rf "$bin"' EXIT
        go build -o "$bin/kelp" ./cmd/kelp
        export PATH="$bin:$PATH"
        ${pkgs.bash}/bin/bash ${./measure-modules.sh} "$@"
      '';
    };

    ci = {
      description = "Run the checks, taking what is unchanged from a directory and leaving it there";
      body = ''
        set -euo pipefail
        ${toRoot}
        exec ${pkgs.bash}/bin/bash ${./ci.sh} "$@"
      '';
    };
  };
}
