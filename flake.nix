{
  description = "Kelp: a pure, strict, typed functional language compiling to Go";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
    core-flake = {
      url = "github:purplenoodlesoop/core-flake";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
      core-flake,
    }:
    with core-flake;
    lib.evalFlake {
      perSystem.imports = with nixosModules; [
        tasks
        ./nix/go.nix
        ./nix/tasks.nix
      ];
      topLevel = {
        lib = {
          project = import ./nix/project.nix { inherit self nixpkgs; };
        }
        // builtins.mapAttrs (_: packages: packages.kelp.lib) self.packages;
        templates.default = {
          description = "A Kelp program with a test and CI";
          path = ./template;
        };
      };
    };
}
