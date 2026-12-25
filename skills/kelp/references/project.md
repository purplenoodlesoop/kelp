# A project: starting, building, dependencies

A project is a folder with a `go.mod` and a `flake.nix`, and each `.kelp` file in it is a
module: `Shop/Cart.kelp` is `Shop.Cart`. Nix is the only way to build and check one, so a
folder of `.kelp` files without a flake needs one first. Start a new project of your own with

```sh
nix flake init -t github:purplenoodlesoop/kelp   # then name it in go.mod
git init && git add .                            # Nix sees only what git knows
```

Its `flake.nix` is one call:

```nix
outputs = { kelp, ... }: kelp.lib.project {
  src = ./.;
  main = "Main";      # or { server = "Server"; ctl = "Ctl"; }; leave it out for a package
  packages = [ ];     # other Kelp projects, taken as flake inputs
};
```

```sh
nix build -L .#check              # the errors of all modules
nix build -L .#test.CartTests     # the tests of a module
nix run . -- a b                  # the program; .#ctl when there are several
nix build --out-link jobs         # only build: jobs/bin/<name>, to run as a process of its own
nix build .#release               # through the optimiser
nix build .#cross.aarch64-darwin.jobs   # the same for another system; not with Go packages that need C
nix fmt                           # the one layout
nix run .#deps                    # after importing a new Go package, or a wrapper that needs one
nix flake check                   # every test, the types and the layout: before you finish
```

A project may have a `nix fmt` of its own that leaves Kelp alone. After it,
`nix develop -c kelp fmt --check .` lists the `.kelp` files that are not in the one layout, and
without `--check` writes them. Where the project's shell has no `kelp`, it is
`nix run github:purplenoodlesoop/kelp -- fmt --check .`.

Without `-L` Nix shows only the last 25 lines. A command that says nothing found nothing wrong. What did not change is not built or tested
again. E0012 names a Go module that a wrapper needs and `go.mod` lacks: run `nix run .#deps`.
