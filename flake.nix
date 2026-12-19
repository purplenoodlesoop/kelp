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
    { core-flake, ... }:
    with core-flake;
    lib.evalFlake {
      perSystem.imports = with nixosModules; [
        tasks
        ./nix/go.nix
        ./nix/tasks.nix
      ];
    };
}
