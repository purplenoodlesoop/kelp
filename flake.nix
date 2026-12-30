{
  description = "Kelp: a pure, strict, typed functional language compiling to Go";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs =
    { self, nixpkgs }:
    let
      inherit (nixpkgs) lib;
      each = lib.genAttrs [
        "aarch64-darwin"
        "aarch64-linux"
        "x86_64-linux"
      ] (system: import ./nix/outputs.nix { inherit nixpkgs system; });
      output = name: lib.mapAttrs (_: outputs: outputs.${name}) each;
    in
    {
      packages = output "packages";
      checks = output "checks";
      apps = output "apps";
      devShells = output "devShells";
      ciParts = output "ciParts";
      ciKeeps = output "ciKeeps";
      ciKeys = output "ciKeys";
      ciPaths = output "ciPaths";
      lib.project = import ./nix/project.nix { inherit self nixpkgs; };
      templates.default = {
        description = "A Kelp program with a test and CI";
        path = ./template;
      };
    };
}
