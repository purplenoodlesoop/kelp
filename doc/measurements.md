# Measurements

Produced by `nix run .#measure` (nix/measure.sh): `kelp build --timings` of
`examples/users` in a temporary copy. Wall-clock times of one run each;
"kelp" is the compiler's own time (discover, parse, interface, check, emit,
write), "go build" is the go command compiling and linking the generated code.

Machine: Darwin arm64, 10 logical CPUs, go1.27.4.

| Build | Kelp | go build | Total |
|---|---|---|---|
| Cold: no _kelp, empty Go cache | 302.7ms | 2474.7ms | 2777.5ms |
| No _kelp, warm Go cache | 15.6ms | 67.5ms | 83.0ms |
| Rebuild, nothing changed | 2.8ms | 62.6ms | 65.4ms |
| Rebuild after a one-line body edit of Users.kelp | 3.9ms | 166.6ms | 170.5ms |

Modules per build (checked = recompiled, cached = taken from the incremental cache):

- cold: 4, checked 4, cached 0
- no _kelp, warm Go cache: 4, checked 4, cached 0
- nothing changed: 4, checked 0, cached 4
- one-line edit: 4, checked 1, cached 3

Phase times of the cold build (its "discover" includes hashing the compiler
executable once for the cache key; "go import" is go/packages loading the
type information of the Go packages the example imports):

```
timings (wall clock):
  discover       8.2ms
  parse          0.4ms
  go import    285.3ms
  interface      1.4ms
  check          1.5ms
  emit           2.7ms
  write          3.2ms
  go build    2474.7ms
  total       2777.5ms  (kelp 302.7ms, go 2474.7ms)
```

Phase times of the one-line-edit rebuild:

```
timings (wall clock):
  discover       1.1ms
  parse          0.1ms
  go import      0.4ms
  interface      0.9ms
  check          0.1ms
  emit           0.2ms
  write          1.1ms
  go build     166.6ms
  total        170.5ms  (kelp 3.9ms, go 166.6ms)
```
