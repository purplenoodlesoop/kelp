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

  kelp = pkgs.buildGoModule {
    pname = "kelp";
    version = "0.1.0";
    src = fileset.toSource {
      root = ../.;
      fileset = goSource;
    };
    vendorHash = "sha256-/EMOJw54/i6fSfxTPheLarhDo7CK3YkSPENg8Wf7jtw=";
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
      inherit kelp;
      default = kelp;
    };
    shell = [
      pkgs.go
      pkgs.gopls
      pkgs.nixfmt
    ];
    output.checks = {
      inherit kelp fmt-check;
    };
  };
}
