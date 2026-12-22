# Evaluates the flakes of the examples and of the template as their users do,
# with this compiler as the input kelp, and builds what they give.
{
  pkgs,
  nixpkgs,
  kelp,
}:
let
  inherit (pkgs) lib;
  inherit (pkgs.stdenv.hostPlatform) system;
  input.lib.project = import ./project.nix {
    self.packages.${system} = { inherit kelp; };
    inherit nixpkgs;
  };
  flake = dir: inputs: (import (dir + "/flake.nix")).outputs ({ kelp = input; } // inputs);

  todo = flake ../examples/todo { };
  greeting = flake ../examples/greeting { };
  greeter = flake ../examples/greeter { inherit greeting; };
  template = flake ../template { };

  # A module name taken twice is an error while evaluating.
  clash = builtins.tryEval (
    (input.lib.project {
      src = ../examples/greeting;
      main = "Greeting";
      packages = [ greeting ];
    }).packages.${system}.default.drvPath
  );

  shell = greeter.devShells.${system}.default;
in
assert !clash.success;
pkgs.runCommand "projects"
  {
    nativeBuildInputs = shell.nativeBuildInputs;
    inherit (shell) KELP_PACKAGES KELP_TEST_FILES;
    checks = lib.concatMap (p: lib.attrValues p.checks.${system}) [
      todo
      greeting
      greeter
      template
    ];
  }
  ''
    equal() { [ "$1" = "$2" ] || { echo "expected: $2"; echo "actual:   $1"; exit 1; }; }
    equal "$(${lib.getExe greeter.packages.${system}.greet} Ann)" "Hello, Ann."
    equal "$(printf 'Ann\nBob\n' | ${
      greeter.packages.${system}.default
    }/bin/greet-all)" $'Hello, Ann.\nHello, Bob.'
    equal "$(${lib.getExe template.packages.${system}.default})" "Hello!"
    TODO_FILE=$PWD/tasks ${lib.getExe todo.packages.${system}.default} add "buy milk"
    grep -q "buy milk" tasks

    # The edit loop, as in the project's shell.
    export HOME=$PWD
    cp -R ${../examples/greeter} greeter
    chmod -R u+w greeter
    cd greeter
    kelp test .
    equal "$(kelp run Greet.kelp Bob)" "Hello, Bob."
    ${lib.getExe greeter.formatter.${system}} --check
    touch "$out"
  ''
