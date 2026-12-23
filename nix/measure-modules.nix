# The program that nix/measure-modules.sh builds: kelp.lib.project with a
# compiler that says how long each step took, so that what Nix needs to start
# thousands of steps can be told from the steps themselves.
{
  repo,
  src,
  main ? "Main",
  # Of the library and the compiler that are measured: the checkout's, or those
  # of a commit.
  revision ? "",
}:
let
  flake = builtins.getFlake "git+file://${repo}${if revision == "" then "" else "?rev=${revision}"}";
  system = builtins.currentSystem;
  pkgs = flake.inputs.nixpkgs.legacyPackages.${system};
  timed = pkgs.writeShellScriptBin "kelp" ''
    start=''${EPOCHREALTIME/./}
    ${flake.packages.${system}.kelp}/bin/kelp "$@" || exit
    echo "step $2 $((''${EPOCHREALTIME/./} - start))" >&2
  '';
  project = import (flake + "/nix/project.nix") {
    self.packages.${system}.kelp = timed;
    inherit (flake.inputs) nixpkgs;
  };
in
(project {
  inherit src main;
}).packages.${system}.default
