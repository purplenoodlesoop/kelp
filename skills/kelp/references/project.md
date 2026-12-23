# A project: starting, building, dependencies

A project is a folder with a `go.mod`, and each `.kelp` file in it is a module:
`Shop/Cart.kelp` is `Shop.Cart`. With `kelp` and `go` on the `PATH`, `kelp check`, `kelp test`,
`kelp run` and `kelp build` need nothing else. `_kelp/` holds caches; git ignores it.

```sh
kelp build -o jobs Main.kelp              # only build, to run it as a process of its own
kelp build --release -o jobs Main.kelp    # through the optimiser
```

A Go package or a wrapper library that needs a third-party module wants it in `go.mod`:
E0012 names the module and its version.

## With Nix

If there is a `flake.nix`, Nix builds and checks the project, everywhere alike. If there
is none in a project that you were given, leave Nix out. Start a new project of your own with

```sh
nix flake init -t github:purplenoodlesoop/kelp   # then name it in go.mod
git init && git add .                            # a flake sees only tracked files
nix develop                                      # a shell with kelp and go
```

Its `flake.nix` is one call, and with Nix there is no other way to set up or build:

```nix
outputs = { kelp, ... }: kelp.lib.project {
  src = ./.;
  main = "Main";      # or { server = "Server"; ctl = "Ctl"; }; a library has none
  packages = [ ];     # other Kelp projects, taken as flake inputs
};
```

In the shell, `kelp` is the edit loop. Nix does the rest: `nix build` the program (`.#release`
for a release), `nix flake check` every test, the types and the layout (so run `kelp fmt .`
before you finish), `nix run .#deps` after importing a new Go package or a wrapper library
that needs one.
