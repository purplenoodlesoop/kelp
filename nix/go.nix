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
  ];

  line = pkgs.buildGoModule {
    pname = "line";
    version = "0.1.0";
    src = fileset.toSource {
      root = ../.;
      fileset = goSource;
    };
    vendorHash = "sha256-IbYALklkLjf1pUOwte3CMkzfAhIvwNgi/0MCR3rY/No=";
    subPackages = [ "cmd/line" ];
    env.CGO_ENABLED = "0";
    # The gate vets and tests every package, not only the subPackages that
    # buildGoModule builds.
    checkPhase = ''
      runHook preCheck
      go vet ./...
      go test ./...
      runHook postCheck
    '';
    meta.mainProgram = "line";
  };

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
            ../flake.nix
            ../nix
          ];
        };
      }
      ''
        cd "$src"
        nixfmt --check flake.nix nix/*.nix
        unformatted=$(gofmt -l .)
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
      inherit line;
      default = line;
    };
    shell = [
      pkgs.go
      pkgs.gopls
      pkgs.nixfmt
    ];
    output.checks = {
      inherit line fmt-check;
    };
  };
}
