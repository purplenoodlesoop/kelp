# Where a wrapper lives, and sending it

While it is being written, the wrapper is a module of your project. In the Kelp
repository it is `lib/Lib/<Name>.kelp`, imported as `Lib.<Name>`, and ships with
the compiler. A third-party Go module it needs is stated beside it in
`lib/Lib/<Name>.go.mod` as `require` lines, for instance
`require github.com/google/uuid v1.6.0`. A project that imports the wrapper is
told when its `go.mod` lacks one (E0012), and with Nix `nix run .#deps` adds it, as it
does for a Go package that your own wrapper imports. A visible Go
type in a `Lib` module is an error (E0013).

Before sending it: read "The interface comes first" of its skill once more against `Lib.<Name>.txt`
of `nix build .#doc`, `kelp fmt`, tests as an end-to-end case under
`tests/lib_<name>/`, `nix flake check`. See the `kelp-contributing` skill.
