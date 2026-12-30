---
title: Your project
section: Look it up
order: 9
---

# Your project

A project is a folder with a `flake.nix`, and everything you do with it goes through Nix. These commands work in every project:

| Command                          | What it does                                                                                                |
| -------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| `nix run . -- a b`               | runs the program with the arguments `a` and `b`                                                             |
| `nix build`                      | builds the program into `result/bin`                                                                        |
| `nix build .#check`              | shows every error in the project                                                                            |
| `nix build .#test.Shop`          | runs the tests in the module `Shop`                                                                         |
| `nix build .#test.Shop.sellsTea` | runs a single test                                                                                          |
| `nix build .#test`               | runs the tests in all modules                                                                               |
| `nix build .#check.results`      | writes the errors as JSON lines to `result/errors.jsonl`, for programs; `.#test.results.Shop` does the same |
| `nix run .#bench.Speed`          | runs the benchmarks in the module `Speed`                                                                   |
| `nix build .#doc`                | writes out what each module offers, such as `result/Shop.txt`; Kelp’s own modules are there too             |
| `nix fmt`                        | formats the code                                                                                            |
| `nix run .#deps`                 | updates `go.mod` after you import a new Go package                                                          |
| `nix flake check`                | runs all the checks                                                                                         |

Nix builds for the kind of machine it runs on. You can also build a program for another kind, such as `nix build .#cross.aarch64-darwin.shop` for a Mac with an Apple processor, unless one of its Go packages needs C. Tests and everything else need a machine of that kind.

Nix sees only the files that git knows about, so run `git add` on any new file.

When something goes wrong, Nix shows the last 25 lines of output, while `nix build -L` shows all of it. If a build prints nothing, nothing is wrong. Anything that hasn’t changed since the last run isn’t built or tested again.

## When the flake is more than Kelp

`kelp.lib.project` returns a complete flake, so if yours has other things in it, pass the project’s parts on.

With [flake-parts](https://flake.parts), one line does it:

```nix
outputs =
  inputs:
  let
    project = inputs.kelp.lib.project {
      src = ./.;
      main = "Main";
    };
  in
  inputs.flake-parts.lib.mkFlake { inherit inputs; } {
    systems = builtins.attrNames project.packages;
    flake = project;
    perSystem = { pkgs, ... }: {
      # What is yours, such as packages.other = ...;
    };
  };
```

Without flake-parts, list the parts for each system. Here it is with [flake-utils](https://github.com/numtide/flake-utils):

```nix
flake-utils.lib.eachSystem (builtins.attrNames project.packages) (system: {
  packages = project.packages.${system};
  checks = project.checks.${system};
  devShells = project.devShells.${system};
  formatter = project.formatter.${system};
  apps = project.apps.${system};
  legacyPackages = project.legacyPackages.${system};
});
```

The last line is easy to forget: `.#check`, `.#test`, `.#doc` and `.#bench` are in `legacyPackages`, since they’re made only when you ask for them.

If other projects use yours as a package, add `// { inherit (project) lib; }` after the closing bracket. With flake-parts, it’s already there.
