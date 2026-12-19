# Decisions: Go import (internal/goimport)

Choices made by the importer that SPEC.md section 9, doc/architecture.md and
doc/decisions.md did not dictate, one line each with the reason, then the
load-mode and cache measurements. Add to the end of a section; do not
rewrite history.

## Loading

- Types are loaded from source (`NeedTypes|NeedImports|NeedDeps`, no `NeedSyntax` kept), not from export data: `golang.org/x/tools v0.36.0` (pinned for the Go 1.23 floor) cannot read the export data of current toolchains ("export data version 5 is greater than maximum supported version 2" with Go 1.27), and source loading also avoids compiling dependencies into GOCACHE.
- Function bodies are replaced by `for {}` while parsing (`Config.ParseFile`): only declarations shape the Kelp-facing API, a terminating statement avoids "missing return", and type-checking gets about a third faster (net/http 330 ms to 215 ms).
- Soft type errors (unused imports and variables, which body stripping produces) are ignored; every other list, parse or type error of the package or of a dependency makes the path fail with E0506. Errors inside function bodies are therefore not reported by the importer; `go build` reports them.
- One `packages.Load` per `Load` call, for all paths not in memory or in the cache; paths that look like patterns, files or relative paths (`...`, `all`, `std`, `./x`, `C`) are rejected with E0500 before the go command sees them.
- The go command runs with `GOPROXY=off` and `GOTOOLCHAIN=local` added when the environment does not set those variables, so the importer never downloads modules or toolchains on its own initiative; an explicit setting in the environment is respected. (A `go env -w GOPROXY=...` setting is overridden, since it lives in the go env file, not the environment.)
- A `main` package, an internal package of another module and a `vendor/` path of the standard library fail with E0506: generated code could not import them.
- Packages not loaded beforehand are loaded on first use (`Member`, `Package`, and `Selector` or `AssignableTo` on a named type nobody loaded), with the same cache.

- The Go toolchain is pinned by Nix together with the compiler; using the compiler's go/types on another toolchain's standard library is unsupported, so source loading's coupling of the two is by policy, not a risk.

## Type mapping

- `types.GoType` is kept exact for everything it can express (all basic types, named types, pointers, slices, maps, func types, any); constructs it cannot express become `GoUnsupportedType` whose `Why` contains the full type in canonical syntax (`uint8`, not `byte`), so `GoType.String()` stays an identity key for assignability.
- Whether a member is available is decided by planning the Go types (`Planner`), not when extracting them, so the real importer, the cache and Fake tables built with the exported constructors cannot disagree.
- `int` inside a pointer, slice or map is unsupported: `int` and `int64` both map to `Int64`, but Kelp holds a Go `[]int` as the Go value itself, and the emitter's `x.([]int64)` would panic on it. Top-level `int` parameters and results are converted and fine. `sort.Ints` is therefore unavailable.
- Func types inside a pointer, slice or map are unsupported for the same reason (their Kelp types also merge `int` and `int64`).
- A variadic func type used as a callback is unsupported (a Kelp function has no variadic form).
- `any` maps to "any Kelp value" (`GoValue.Kelp == nil`) only for direct parameters and variadic elements of a called function or method; elsewhere (results, callback parameters and results, inside containers) it is `Go.Any`.
- A named type is opaque whatever its underlying type, unless it cannot be named by generated code: unexported, local to a function, declared in another module's internal package, or a generic type or instance. Those are unavailable with the reason.
- A type alias member denotes its target: `os.PathError` is `io/fs.PathError`, an alias of `[]string` is `Go.Slice<String>`. Go types are canonical, so a selector on `os.PathError` does not exist; values have type `io/fs.PathError`.
- Untyped constants take their default type; an untyped integer constant that does not fit `int64` (`1 << 70`), a float constant that overflows `float64`, and complex constants are unavailable. `GoObject.Const` is go/constant's exact string, except that floats print as the `float64` Kelp reads (`3.14159`, not `314159/100000`).
- Builtins of package `unsafe` are listed as unavailable members.
- `GoObject.Unsupported` is the reason without the object's name (`parameter 1 ([]int): ...`), because the checker's diagnostic names the object.

- Superseding the `int` entry above: Go's `int` inside a pointer, slice or map is the opaque built-in `Go.Int` (`[]int` is `Go.Slice<Go.Int>`, `sort.Ints` is available), added to `types.Builtins` next to the other `Std.Go` types; a direct `int` parameter or result stays `Int64`, converted at the boundary, and `[]int64` stays `Go.Slice<Int64>`. `KelpType` and `GoTypeOf` round-trip it. Func types inside containers remain unsupported.
- Error constructors are data, `ErrorValueFuncs` in plan.go: every function of package `errors`, and `fmt.Errorf`. For them the trailing-error rule does not apply and the error is a plain `Go.Error` result. Only package-level functions are listed (methods never are); `Planner.ErrorValues` (with `ErrorValueList.With`) is where a per-package override file will extend the list.

## Conversions and nil checks

- Values of type `error` are never nil-checked: nil is Go's "no error", and error values that survive the trailing-error rule (callback parameters such as `WalkDir`'s `err`, struct fields such as `NumError.Err`) are legitimately nil. Added to the `GoValue.NilCheck` comment.
- Every other Go-to-Kelp position of pointer, interface (any included), slice, map or func type, and of a named type with such an underlying type, is nil-checked as SPEC.md says, including callback parameters inside a `ConvWrapKelpFunc` plan (the values arriving from Go there).
- A parameter of a named func type (`http.HandlerFunc`) is `ConvAssert` to the opaque type, and its `GoValue.Func` carries the plan of the underlying signature, so the emitter can wrap a Kelp function the checker accepted there (Go assigns an unnamed func value to a named func type). Added to the `GoValue.Func` comment.
- Plans of a wrapped Go func (`ConvWrapGoFunc`) convert their parameters Kelp to Go and results Go to Kelp, like a call; plans of a wrapped Kelp function (`ConvWrapKelpFunc`) the other way round.

- Superseding the nil-check entry above (SPEC.md now says so): slices and maps, named or not, are not nil-checked, because nil is their valid empty value; pointers, interfaces (any included, error excluded) and funcs, named or not, still are. The `GoValue.NilCheck` comment says so.

## Selectors and assignability

- Selectors are computed with `go/types.LookupFieldOrMethod` on an addressable value, for every exported name in the method set of `*T` (of `T` for interfaces) and every exported field at any embedding depth, so promotion, depth and ambiguity follow Go exactly; a selector on `*T` gives the same set unless `T` is an interface or a pointer type, which have none.
- Every package description includes every named type reachable from the package's exported API (fields, method signatures, underlying types), so selectors and assignability work for `*url.URL` obtained through `net/http` without loading `net/url`.
- `AssignableTo` implements Go's rules over recorded exact identities: identical types; interface targets by method-set inclusion (pointer receivers counted only for `*T`, unexported methods qualified by package); identical underlying types when one side is unnamed (basic types count as named); any target.
- A Go func type as the value stands for a Kelp function (every Kelp value of function type is one): it is assignable to an unnamed or named func type exactly when both have the same Kelp function type (so a Kelp `(Int64, Int64) -> Bool` fits `func(int, int) bool`), and never to an interface, `any` included, since a Kelp function has no Go type there. Fake does the same for `any`.
- `GoTypeOf` maps a function type whose row is empty, `{ Go }`, or ends in an unsolved meta (a closed row the checker opened at instantiation) to a func type, so pure Kelp functions are accepted where `{ Go }` ones are; a row with other labels or a rigid row variable maps to nothing.
- Types containing an unsupported part are never assignable (their identity is not known exactly enough), not even to `any`.

## Cache

- The cache stores one JSON entry per (project fingerprint, import path) holding the translated package description: Go types only, from which Kelp types and plans are recomputed, so entries never encode Kelp types.
- The fingerprint hashes: the cache schema version; the running compiler binary's path, size and modification time; the go binary found on the go command's PATH (resolved path, size, modification time) and `GOROOT/VERSION`; every `GO*` variable and `CGO_ENABLED` of the go command's environment; the go env file; the build flags; the project directory; `go.mod`, `go.sum`, `vendor/modules.txt`; the `go.work` in effect and its `go.work.sum`.
- Standard-library packages and versioned modules from the module cache are valid as long as the fingerprint is, because GOROOT (a Nix store path here) and the checksummed module cache are immutable and go.mod/go.sum fix the versions.
- Packages whose source can change under an unchanged fingerprint (the main module, workspace modules, directory replacements, anything inside the project directory such as vendored copies) are recorded as validators: directory plus a hash of its `.go` files and `go.mod`, checked on every hit for the package and all its transitive dependencies. Edits, added and removed files all invalidate.
- Not cached: packages that use cgo outside the standard library (or depend on one), whose types can depend on C headers anywhere; everything under `GO111MODULE=off`, with `-overlay` or `-modfile` in `GOFLAGS` or the build flags, or when no go binary is on PATH; failed loads.
- Entries are written to a temporary file and renamed, so concurrent compilers never read partial entries; unreadable or corrupt entries count as misses and are rewritten.
- Location: `Config.CacheDir`, else `$KELP_GOIMPORT_CACHE`, else `<user cache dir>/kelp/goimport`; `off` or `Config.NoCache` disables it. There is no eviction in v0: entries of old fingerprints stay until the directory is deleted.

## Environment variables

`PATH` (finds the go binary), `GOPROXY` and `GOTOOLCHAIN` (defaulted to `off` and `local` when unset), `GOFLAGS`, `GOWORK`, `GOOS`, `GOARCH`, `CGO_ENABLED`, `GOPATH`, `GOMODCACHE`, `GOROOT`, `GOENV`, `GOEXPERIMENT` and every other `GO*` variable are passed to the go command and are part of the cache key; `GO111MODULE=off` disables the cache; `KELP_GOIMPORT_CACHE` chooses or disables the cache.

## Measurements

darwin/arm64, Go 1.27.4 from the flake's dev shell, warm GOCACHE unless stated, `go test ./internal/goimport -run TestTimings -timings -v` and the `describe` command.

Load modes, one `packages.Load` (net/http has 187 packages in its closure):

| Mode | fmt | net/http | database/sql |
|---|---|---|---|
| `NeedTypes` from export data | fails: export data version 5 unsupported by x/tools v0.36.0 (and 2.0 s for net/http with a cold GOCACHE, which compiles the dependencies) | | |
| source, function bodies type-checked | 180 ms | 330 ms | 205 ms |
| source, bodies skipped (chosen) | 110 ms | 215 ms | 130 ms |

Before and after the cache (whole `Load` including translation and Kelp plans):

| Packages | no cache (go list + types) | cold (load + store) | warm (cache hit, no go command) | entry size |
|---|---|---|---|---|
| fmt | 131 ms | 119 ms | 0.4 ms | 19 KiB |
| net/http | 237 ms | 246 ms | 2.9 ms | 344 KiB |
| database/sql | 153 ms | 136 ms | 1.3 ms | 141 KiB |
| all three, one call | 232 ms | 243 ms | 3.9 ms | 505 KiB |

With an empty GOCACHE, the first source load of net/http takes 0.77 s (go list runs cgo for the standard library); a whole `describe` process for the three packages takes 11 ms when served from the cache.
