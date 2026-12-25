---
title: Your project
section: Look it up
order: 9
---

# Your project

A project is a folder with a `flake.nix`, and everything you do with it goes through Nix. These work in every project:

| Command                          | What it does                                                                                                |
| -------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| `nix run . -- a b`               | runs the program with the arguments `a` and `b`                                                             |
| `nix build`                      | builds it into `result/bin`                                                                                 |
| `nix build .#release`            | the same, for others: it takes longer to build and runs faster                                              |
| `nix build .#check`              | shows every error of the project                                                                            |
| `nix build .#test.Shop`          | runs the tests of the module `Shop`                                                                         |
| `nix build .#test.Shop.sellsTea` | runs one of them                                                                                            |
| `nix build .#test`               | runs the tests of all modules                                                                               |
| `nix build .#check.results`      | writes the errors as JSON lines into `result/errors.jsonl`, for programs; `.#test.results.Shop` does so too |
| `nix run .#bench.Speed`          | measures the benchmarks of the module `Speed`                                                               |
| `nix build .#doc`                | writes down what each module offers, `result/Shop.txt`; Kelp’s own modules are there too                    |
| `nix fmt`                        | lays the code out                                                                                           |
| `nix run .#deps`                 | brings `go.mod` up to date after you import a new Go package                                                |
| `nix flake check`                | runs all the checks                                                                                         |

Nix builds for the kind of machine it runs on. A release can also be made for another, `nix build .#cross.aarch64-darwin.shop` for a Mac with an Apple processor, unless one of its Go packages needs C. Tests and all else need a machine of that kind.

Nix sees only the files that git knows, so run `git add` on a new one.

When something is wrong, Nix shows the last 25 lines of what was said, and with `nix build -L` all of them. Where a build says nothing, nothing is wrong. What has not changed since the last time isn’t built or tested again.

## Tests of the release

The checks run your tests in a development build, which behaves the same as a release. If you want to see it for yourself, `nix build .#test.release` runs them all in a release build, and `.#test.release.Shop` those of the module `Shop`. To have them among the checks, add them to the project’s:

```nix
project
// {
  checks = builtins.mapAttrs (
    system: checks:
    checks // { release-tests = project.legacyPackages.${system}.test.release; }
  ) project.checks;
};
```

`project` is what `kelp.lib.project` gives.

## When the flake is more than Kelp

`kelp.lib.project` gives a whole flake. If yours has other things in it, hand the project’s parts on.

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

Anywhere else, name the parts for each system. This is [flake-utils](https://github.com/numtide/flake-utils):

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

If other projects use yours as a package, add `// { inherit (project) lib; }` after the closing bracket. With flake-parts it’s there already.
