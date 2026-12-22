# Wrapper libraries

The source root of the `Lib.*` modules (SPEC.md section 17), shipped inside the
compiler next to the standard library. Module `Lib.Sqlite` is the file
`lib/Lib/Sqlite.kelp`; the Go modules it needs are in `lib/Lib/Sqlite.go.mod`,
a file of `require` lines in `go.mod` syntax. A file `<Name>.api.kelp` here is the API a wrapper is being built to: signatures and
documentation only. It goes away when the module is there.
