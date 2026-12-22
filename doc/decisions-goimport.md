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
- `int` inside a pointer, slice or map is unsupported: `int` and `int64` both map to `Int`, but Kelp holds a Go `[]int` as the Go value itself, and the emitter's `x.([]int64)` would panic on it. Top-level `int` parameters and results are converted and fine. `sort.Ints` is therefore unavailable.
- Func types inside a pointer, slice or map are unsupported for the same reason (their Kelp types also merge `int` and `int64`).
- A variadic func type used as a callback is unsupported (a Kelp function has no variadic form).
- `any` maps to "any Kelp value" (`GoValue.Kelp == nil`) only for direct parameters and variadic elements of a called function or method; elsewhere (results, callback parameters and results, inside containers) it is `Go.Any`.
- A named type is opaque whatever its underlying type, unless it cannot be named by generated code: unexported, local to a function, declared in another module's internal package, or a generic type or instance. Those are unavailable with the reason.
- A type alias member denotes its target: `os.PathError` is `io/fs.PathError`, an alias of `[]string` is `Go.Slice<String>`. Go types are canonical, so a selector on `os.PathError` does not exist; values have type `io/fs.PathError`.
- Untyped constants take their default type; an untyped integer constant that does not fit `int64` (`1 << 70`), a float constant that overflows `float64`, and complex constants are unavailable. `GoObject.Const` is go/constant's exact string, except that floats print as the `float64` Kelp reads (`3.14159`, not `314159/100000`).
- Builtins of package `unsafe` are listed as unavailable members.
- `GoObject.Unsupported` is the reason without the object's name (`parameter 1 ([]int): ...`), because the checker's diagnostic names the object.

- Superseding the `int` entry above: Go's `int` inside a pointer, slice or map is the opaque built-in `Go.Int` (`[]int` is `Go.Slice<Go.Int>`, `sort.Ints` is available), added to `types.Builtins` next to the other `Std.Go` types; a direct `int` parameter or result is `Int`, converted at the boundary, and `[]int64` is `Go.Slice<Int>`. `KelpType` and `GoTypeOf` round-trip it. Func types inside containers remain unsupported.
- `types.GoType.Rune` marks an `int32` that the Go source writes as `rune` (go/types keeps the two names apart, also in export data): it maps to `Char`, a plain `int32` to `Int32`. They stay one type for assignability.
- `uint` is `UInt64` as a parameter or result and `Go.UInt` inside a container or behind a pointer, as `int` is `Int` and `Go.Int`. `uintptr` has no Kelp type; members that use it are unavailable.
- `Importer.Number` gives the underlying basic type of a named number type, from which the checker derives its arithmetic, and the type's descriptor carries the conversion `Type(value)`.
- Untyped integer and float constants keep every digit (`GoObject.Untyped`), so that they can take any number type. An integer constant is available when it fits in 64 bits, signed or unsigned.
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
- A Go func type as the value stands for a Kelp function (every Kelp value of function type is one): it is assignable to an unnamed or named func type exactly when both have the same Kelp function type (so a Kelp `Bool fn(Int, Int)` fits `func(int, int) bool`), and never to an interface, `any` included, since a Kelp function has no Go type there. Fake does the same for `any`.
- `GoTypeOf` maps a function type whose row is empty, `[Go]`, or ends in an unsolved meta (a closed row the checker opened at instantiation) to a func type, so pure Kelp functions are accepted where `[Go]` ones are; a row with other labels or a rigid row variable maps to nothing.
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

## Purity

The rule is SPEC.md section 9, "Purity". The analysis is in `purity.go` (summaries), `puritytable.go` (verdicts, cache, kelp.pure checking), `purelist.go` (list format) and `stdpure.go` (the shipped list).

- Immutable value: a basic type other than `unsafe.Pointer`, and arrays and structs whose elements and fields are immutable, named or not (`time.Duration`, `[4]int`, `struct{X, Y int}`). Arrays and value structs qualify because Go copies them: the callee gets an independent copy and nothing else can change it. Pointers, slices, maps, channels, funcs, interfaces (so `error` and `any`) and type parameters do not. `time.Time` does not (it holds a `*Location`).
- A function is pure for Kelp when its receiver, parameters and results are immutable values and its body is free of effects. A variadic `...T` counts as `T`, because Kelp passes a slice it allocates for the call and never shares; writes into it are invisible. This assumes the emitter never passes an existing `Go.Slice` as a variadic argument.
- A method selected on a value of type `T` is pure when the declared method is pure and `T` is immutable; selected on `*T` it never is. Interface methods are never pure (dynamic dispatch). Generic functions are never pure for Kelp (type parameters are not immutable values), but generic bodies are analysed when non-generic code calls them.
- Allowed locally: allocating memory, writing it, aliasing it, and calling functions that write only such memory or their own parameters' memory; closures that capture and mutate locals; recursion and mutual recursion; reading package variables that are never written after initialization; panicking. Forbidden: writing or reading a mutable package variable; writing memory reachable from outside the call; input or output; clocks and randomness (both reach assembly or linkname); goroutines and channels; ranging over a map; `recover`; `print`; `unsafe` (except `Sizeof`, `Alignof`, `Offsetof`); functions without a Go body (assembly, linkname, cgo); calls of interface methods, of method values and of function values the analysis cannot resolve.
- A pure function can still panic or not terminate. Kelp must therefore not drop an unused pure call or move it out of a branch onto a path where it was not evaluated; it may reorder and deduplicate pure calls that are evaluated anyway. This is an open question for the owner, not a decision.
- Memory model: per function, a flow-insensitive union-find over variables and allocations, in which a class is "a value and everything reachable from it", so storing a pointer merges classes. A write marks its class. At the end, a written class holding a parameter adds that parameter to the summary's writes; one holding a package variable or memory of unknown origin is an effect. Reading through unknown memory is an effect. A package variable that shares a class with a parameter, a result or unknown memory escapes, and is from then on mutable.
- Summaries: whether the body has an effect, and its first reason; which parameters' memory it may write; which parameters and results may alias each other or unknown memory; which func-typed parameters it calls. Callers apply them. A function passed to a parameter the callee calls must be a function literal (its body is part of the caller's analysis, with its own parameters treated as unknown memory), a pure function with an immutable signature, or the caller's own func parameter, which the caller then reports as called.
- Packages are analysed bottom-up over the whole import closure (go/packages with function bodies, `PurityMode`). Inside a package the summaries are iterated to a least fixpoint starting from "no effect". This is sound for recursion because effects only grow. Exported package variables start mutable (any importer may assign them), unless listed. Initializers and `init` functions are analysed for aliasing only: their writes are not effects, but a variable reachable from a mutable one is mutable. Any write after initialization, or any escape, makes a variable mutable; then the package is iterated again.
- Default deny: every statement and expression form is handled explicitly, and anything else makes the function effectful with the reason "unanalysed ...". A package with type errors makes all its functions effectful, as does a function the analysis never saw.
- The purity list (`stdPureList` and the project's `kelp.pure`) declares functions the analysis cannot prove, and package variables never written after initialization. A listed function is summarized as writing only through its own pointer-like parameters, which may alias each other and its results. Its Kelp-facing purity still needs an immutable signature, so helpers such as `(*strings.Builder).WriteString` can be listed for their callers' sake without becoming pure themselves. A listed variable is trusted not to be written by others, so escaping alone does not make it mutable; a write the analysis sees still does. An entry whose name exists in a loaded package with a different signature is ignored. The shipped list is checked against the pinned toolchain by `TestStdPureList`.
- `kelp.pure`: one entry per line, `<path>.<Func> <signature>`, `<path>.(<Recv>).<Method> <signature>` or `<path>.<Var> var <type>`, then a required `# justification`. Signatures are Go func types without parameter names and with full import paths; `byte`, `rune` and `interface{}` may be written for `uint8`, `int32` and `any`. Methods must be named by their declaring type, not a promoted one. `Real.CheckPureFile` reports syntax errors (E0508), unknown names (E0509) and signature mismatches (E0510) with spans in the file.
- Laziness and cost: `Load` stays types-only. The first `Member`, `ListMembers` or method `Selector` on a package computes purity for every loaded package still lacking it, in one go/packages run with bodies. `Config.NoPurity` turns the analysis off.
- Cache: one entry per (project fingerprint, purity list contents, import path), holding the verdicts of the package's exported functions and of the methods of every type in its description. Validators are the same as for the type description, covering local packages of the whole closure. The shipped list is covered by the compiler binary's identity in the fingerprint; `kelp.pure` by the list hash. Editing `kelp.pure` invalidates purity entries but not type entries.
- Soundness testing has four parts. First, an adversarial fixture with a pure and an impure variant for every rule, among them mutation through an alias, a global written through a helper, interface calls, mutating closures, method values, recursion, generics, goroutines, `sync`, `recover`, reflection, cgo and assembly. Second, a dynamic check that generates a program calling every proved-pure function of strings, strconv, math, unicode, path, unicode/utf8, time, net/url and the fixture twice, in two orders, and requires identical results or panics (948 calls). Third, the default-deny walker. Fourth, the list validation test.

### Purity measurements

darwin/arm64, Go 1.27.4, warm GOCACHE, `go test ./internal/goimport -run TestPurityTimings -timings -v`. The times are for the purity step alone; the types-only `Load` is unchanged, for example net/http 233 ms uncached and 2.6 ms warm.

| Package | purity, no cache | cold (analyse and store) | warm (cache hit) |
|---|---|---|---|
| strings | 380 ms | 365 ms | 0.2 ms |
| strconv | 368 ms | 348 ms | 0.2 ms |
| math | 49 ms | 54 ms | 0.2 ms |
| unicode | 61 ms | 62 ms | 0.2 ms |
| path | 346 ms | 343 ms | 0.1 ms |
| bytes | 366 ms | 356 ms | 0.2 ms |
| sort | 352 ms | 346 ms | 0.1 ms |
| net/http | 873 ms | 971 ms | 0.5 ms |
| all eight, one call | 926 ms | 980 ms | 0.9 ms |

## Contexts, channels and callbacks

- A leading `context.Context` parameter of a function, a method or a function value from Go is removed and sets `GoFunc.Context`; the call then has the effect `Async`. In a function that Go calls it stays, so that it can be passed on, and the scope of the call is tied to it. A context elsewhere in a signature is an ordinary value.
- A trailing `error` result of a function that Go calls is removed as in a call: the Kelp function has `Fail<Go.Error>`, and its failure is the error Go gets.
- Channels map to the three types of `Std.Chan` with their elements mapped as in a container (`chan int` is `Chan<Go.Int>`), and `struct{}` is `()`.
- A nil channel is not checked: Go returns one on purpose, as the `Done` of a context that is never cancelled, and it never has a value.
