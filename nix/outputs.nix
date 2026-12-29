# What the flake has for one system.
{ nixpkgs, system }:
let
  inherit (nixpkgs) lib;
  pkgs = nixpkgs.legacyPackages.${system};
  go = import ./go.nix { inherit pkgs lib nixpkgs; };
  website = import ./website.nix { inherit pkgs lib; };

  tasks = lib.mapAttrs (
    name: task:
    pkgs.writeShellApplication {
      inherit name;
      text = task.body;
      meta = { inherit (task) description; };
    }
  ) (import ./tasks.nix { inherit pkgs lib; } // website.tasks);
in
{
  packages = go.packages // website.packages;
  checks = go.checks // website.packages;
  inherit (go) ciParts ciKeeps;

  apps = lib.mapAttrs (_: task: {
    type = "app";
    program = lib.getExe task;
    meta = { inherit (task.meta) description; };
  }) tasks;

  devShells.default = pkgs.mkShell {
    name = "default";
    packages = go.shell ++ lib.attrValues tasks;
  };
}
