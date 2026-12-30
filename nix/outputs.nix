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

  devShells.default = pkgs.mkShell {
    name = "default";
    packages = go.shell ++ lib.attrValues tasks;
  };

  checks =
    go.checks
    // website.packages
    // {
      # That the shell can be entered. Its result is empty, so that CI fetches what
      # is in the shell, a whole GHC, only when that changes.
      shell = pkgs.runCommandLocal "shell" { shell = devShells.default; } ''touch "$out"'';
    };

  # What CI runs on one machine each (nix/ci.sh): every check is in one of them.
  ciParts = go.ciParts // {
    rest = lib.subtractLists (lib.concatLists (lib.attrValues go.ciParts)) (lib.attrNames checks);
    tools = lib.attrNames go.ciKeeps;
  };
  # "format" is run by "rest", and "tools" is no check.
  ciBuilds =
    lib.mapAttrs (_: map (name: checks.${name})) (
      removeAttrs ciParts [ "format" ] // { rest = ciParts.format ++ ciParts.rest; }
    )
    // {
      tools = lib.attrValues go.ciKeeps;
    };
  ciPaths = lib.mapAttrs (_: lib.concatMapStrings (build: "${build.outPath}\n")) ciBuilds;
in
{
  packages = go.packages // website.packages;
  inherit
    checks
    devShells
    ciParts
    ciPaths
    ;
  inherit (go) ciKeeps;

  # The key of a part changes when one of its derivations does, and only then. The
  # path of a result says that, and unlike the derivation's own it leaves out how
  # something with a fixed hash was fetched.
  ciKeys = lib.mapAttrs (
    _: paths:
    builtins.substring 0 32 (builtins.hashString "sha256" (builtins.unsafeDiscardStringContext paths))
  ) ciPaths;

  apps = lib.mapAttrs (_: task: {
    type = "app";
    program = lib.getExe task;
    meta = { inherit (task.meta) description; };
  }) tasks;
}
