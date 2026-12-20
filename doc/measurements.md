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

## Typed representation prototype (milestone 2)

This section belongs to the typed-representation work; the section above
belongs to the driver. Produced by
`nix develop -c go -C bench test -p 1 -run '^$' -bench . -benchmem -count 5 ./...`
(the list package with `-count 10`); medians. Machine: an arm64 laptop, 10
logical CPUs, Go 1.27. Design and rules: `doc/typed-representation.md`.

"Boxed" is the milestone-1 emitter, measured earlier on the same machine
where a number exists. "Dev" and "release" are the Go that the typed emitter
would generate in each build mode, written by hand by the stated rules.
"Go" is idiomatic hand-written Go. Times are per operation; the ratio is
against Go.

| Benchmark | Boxed | Typed dev | Typed release | Go | Release / Go |
|---|---|---|---|---|---|
| List: build and fold 1e6 Int (vs Go linked list) | 54 ms, 3.0M allocs | 17.8 ms, 1.0M allocs | 17.4 ms, 1.0M allocs | 18.6 ms, 1.0M allocs | 0.93 |
| List: same, vs a Go slice | | | | 0.95 ms, 1 alloc | 18.2 (miss) |
| Option/Result pipeline, 1e4 strings | | 712 µs, 33000 allocs | 110 µs, 2000 allocs | 108 µs, 2000 allocs | 1.02 |
| Records: map/filter/fold, 1e4 | | 48 µs (open row: 75 µs), 2 allocs | 6.4 µs fused, 0 allocs | 6.4 µs, 0 allocs | 1.00 |
| Records: 10 updates of 1e4 | | 282 µs, 2.7 MB | 268 µs copying; 96 µs in place | 98 µs | 0.98 in place |
| Binary tree: 1e5 inserts + 1e5 lookups | | 69.6 ms | 60.5 ms | 60.1 ms | 1.01 |
| `sum` over `Num`, 1e4 Int | | 20.4 µs (as Go type parameter: 20.6) | 3.2 µs | 3.3 µs | 0.99 |
| `sum` over `Num`, 1e4 Float | | 21.5 µs | 9.5 µs | 9.5 µs | 1.01 |
| `map` over `Functor`, Array of 1e4 | | 187 µs, 19494 allocs (boxed: higher kind) | 6.5 µs, 1 alloc | 6.4 µs, 1 alloc | 1.01 |
| `map` over `Functor`, Option | | 30.8 ns, 2 allocs | 0.5 ns | | |
| Effect op x 1e7, handler depth 1 | 204 ms | 20.7 ms | 3.20 ms | 3.19 ms | 1.00 |
| Effect op x 1e7, handler depth 5 | 262 ms | 20.4 ms | 3.16 ms | 3.19 ms | 0.99 |
| Effect op x 1e7, handler depth 20 | 496 ms | 20.9 ms | 3.20 ms | 3.18 ms | 1.01 |
| Abort: 1e5 `try`, 1 in 8 failing | | 7.1 ms, 412500 allocs | 56 µs, 0 allocs | 79 µs (error returns) | 0.71 |
| Service: decode 1000 lines, look up, respond | | 153 µs, 4477 allocs | 79 µs, 578 allocs | 71 µs, 577 allocs | 1.11 |

Variant layouts (`bench/layout`, ns per construct + consume across a call):

| Shape | Small int | Interface (m1) | Tagged struct by value | Pointer to tagged struct |
|---|---|---|---|---|
| Enum of 3 | 2.1 | 2.5 | | 2.3 |
| Shape (3 variants, 32 B) | | 7.1 | 3.4 | 7.8 |
| Shape, fill + scan 1024 | | 9.1 µs, 683 allocs | 5.4 µs, 0 allocs | 10.0 µs, 683 allocs |

| Payload size | Value | Pointer | Value, relayed 8 calls | Pointer, relayed 8 calls |
|---|---|---|---|---|
| 16 B | 2.0 | 7.5 | 10.5 | 15.9 |
| 32 B | 4.2 | 9.4 | 15.1 | 16.7 |
| 64 B | 7.3 | 14.4 | 21.7 | 19.5 |
| 128 B | 12.3 | 25.1 | 37.3 | 32.5 |
| 256 B | 23.7 | 42.6 | 68.6 | 50.9 |
| 512 B | 44.4 | 80.6 | 129.0 | 86.1 |

Recursive type with one variant without fields: `nil` traverses 1e6 cells
in 1.03 ms, a tagged static sentinel in 1.22 ms. `Option` of a pointer:
2.1 ns for a nil-able pointer, a tagged struct or an interface.

Misses against the release target (within 1.5x of Go):

- The list program against a Go slice (18x). It is a different data
  structure: against the same algorithm in Go it is at 0.93x. See
  `doc/typed-representation.md` section 13 for the recommended benchmark
  change.
