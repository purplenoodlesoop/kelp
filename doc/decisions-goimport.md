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

- `any` maps to "any Kelp value" (`GoValue.Kelp == nil`) only for direct parameters and variadic elements of a called function or method; elsewhere (results, callback parameters and results, inside containers) it is `Go.Any`.
- A type alias member denotes its target: `os.PathError` is `io/fs.PathError`, an alias of `[]string` is `Go.Slice<String>`. Go types are canonical, so a selector on `os.PathError` does not exist; values have type `io/fs.PathError`.
- Untyped constants take their default type; an untyped integer constant that does not fit `int64` (`1 << 70`), a float constant that overflows `float64`, and complex constants are unavailable. `GoObject.Const` is go/constant's exact string, except that floats print as the `float64` Kelp reads (`3.14159`, not `314159/100000`).
- `GoObject.Unsupported` is the reason without the object's name (`parameter 1 ([]int): ...`), because the checker's diagnostic names the object.

- Go's `int` inside a pointer, slice or map is the opaque built-in `Go.Int` (`[]int` is `Go.Slice<Go.Int>`, `sort.Ints` is available), added to `types.Builtins` next to the other `Std.Go` types; a direct `int` parameter or result is `Int`, converted at the boundary, and `[]int64` is `Go.Slice<Int>`. `KelpType` and `GoTypeOf` round-trip it.
- `types.GoType.Rune` marks an `int32` that the Go source writes as `rune` (go/types keeps the two names apart, also in export data): it maps to `Char`, a plain `int32` to `Int32`. They stay one type for assignability.
- `uint` is `UInt64` as a parameter or result and `Go.UInt` inside a container or behind a pointer, as `int` is `Int` and `Go.Int`. `uintptr` is `UInt64`, and `complex64` is `Go.Complex` like `complex128`; inside a container both keep an exact type of their own.
- `Importer.Number` gives the underlying basic type of a named number type, from which the checker derives its arithmetic, and the type's descriptor carries the conversion `Type(value)`.
- Untyped integer and float constants keep every digit (`GoObject.Untyped`), so that they can take any number type. An integer constant is available when it fits in 64 bits, signed or unsigned.

## Conversions and nil checks

- Values of type `error` are never nil-checked: nil is Go's "no error", and error values that survive the trailing-error rule (callback parameters such as `WalkDir`'s `err`, struct fields such as `NumError.Err`) are legitimately nil. Added to the `GoValue.NilCheck` comment.
- Every other Go-to-Kelp position of pointer, interface (any included), slice, map or func type, and of a named type with such an underlying type, is nil-checked as SPEC.md says, including callback parameters inside a `ConvWrapKelpFunc` plan (the values arriving from Go there).
- Plans of a wrapped Go func (`ConvWrapGoFunc`) convert their parameters Kelp to Go and results Go to Kelp, like a call; plans of a wrapped Kelp function (`ConvWrapKelpFunc`) the other way round.

- Superseding the nil-check entry above (SPEC.md now says so): slices and maps, named or not, are not nil-checked, because nil is their valid empty value; pointers, interfaces (any included, error excluded) and funcs, named or not, still are. The `GoValue.NilCheck` comment says so.

- Superseding the first entry for callbacks: an `error` that Go gives a Kelp function is planned as nullable (`funcPlan`, `wrapKelp`), so it is an `Option<Go.Error>` like a parameter that the facts call nullable. Errors in fields and elsewhere are as before.

## Selectors and assignability

- `types.GoType` is exact for every Go type, unexported and generic ones included, and its String is the type's identity. Only a constraint interface is none (`GoUnsupportedType`), since Go has no values of one.
- Whether a member is available is decided by planning its types (`Planner`), not when extracting them.
- A type that generated code cannot name is `Hidden`: its QName begins with a dot.
- The functions built into package `unsafe` get the signatures they behave as. `unsafe.Offsetof` takes a selector, not a value, and stays unavailable.

- Selectors are computed with `go/types.LookupFieldOrMethod` on an addressable value, for every exported name in the method set of `*T` (of `T` for interfaces) and every exported field at any embedding depth, so promotion, depth and ambiguity follow Go exactly; a selector on `*T` gives the same set unless `T` is an interface or a pointer type, which have none.
- Every package description includes every named type reachable from the package's exported API (fields, method signatures, underlying types), so selectors and assignability work for `*url.URL` obtained through `net/http` without loading `net/url`.
- `AssignableTo` implements Go's rules over recorded exact identities: identical types; interface targets by method-set inclusion (pointer receivers counted only for `*T`, unexported methods qualified by package); identical underlying types when one side is unnamed (basic types count as named); any target.

## Cache

- The cache stores one JSON entry per (project fingerprint, import path) holding the translated package description: Go types only, from which Kelp types and plans are recomputed, so entries never encode Kelp types.
- The fingerprint hashes: the cache schema version; the running compiler binary's path, size and modification time; the root of the Go toolchain; every `GO*` variable and `CGO_ENABLED` of the go command's environment; the go env file; the build flags; the project directory; `go.mod`, `go.sum`, `vendor/modules.txt`; the `go.work` in effect and its `go.work.sum`.
- Standard-library packages and versioned modules from the module cache are valid as long as the fingerprint is, because GOROOT (a Nix store path here) and the checksummed module cache are immutable and go.mod/go.sum fix the versions.
- Packages whose source can change under an unchanged fingerprint (the main module, workspace modules, directory replacements, anything inside the project directory such as vendored copies) are recorded as validators: directory plus a hash of its `.go` files and `go.mod`, checked on every hit for the package and all its transitive dependencies. Edits, added and removed files all invalidate.
- Not cached: packages that use cgo outside the standard library (or depend on one), whose types can depend on C headers anywhere; everything under `GO111MODULE=off`, with `-overlay` or `-modfile` in `GOFLAGS` or the build flags, or when no go binary is on PATH; failed loads.
- Entries are written to a temporary file and renamed, so concurrent compilers never read partial entries; unreadable or corrupt entries count as misses and are rewritten.
- Location: `Config.CacheDir`; without one nothing is kept. The go-packages step of Nix makes one for the steps of the modules (decisions-driver.md), and Kelp's tests share one that `KELP_IMPORT_CACHE` names.

## Environment variables

`PATH` (finds the go binary), `GOPROXY` and `GOTOOLCHAIN` (defaulted to `off` and `local` when unset), `GOFLAGS`, `GOWORK`, `GOOS`, `GOARCH`, `CGO_ENABLED`, `GOPATH`, `GOMODCACHE`, `GOROOT`, `GOENV`, `GOEXPERIMENT` and every other `GO*` variable are passed to the go command and are part of the cache key; `GO111MODULE=off` disables the cache.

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

The rule is SPEC.md section 9, "Purity". The analysis is in `purity.go` (summaries), `follow.go` (what takes more than one function) and `puritytable.go` (verdicts, cache).

- Immutable value: a basic type other than `unsafe.Pointer`, and arrays and structs whose elements and fields are immutable, named or not (`time.Duration`, `[4]int`, `struct{X, Y int}`). Arrays and value structs qualify because Go copies them: the callee gets an independent copy and nothing else can change it. Pointers, slices, maps, channels, funcs, interfaces (so `error` and `any`) and type parameters do not. `time.Time` does not (it holds a `*Location`).
- A function is pure for Kelp when its receiver, parameters and results are immutable values and its body is free of effects. A variadic `...T` counts as `T`, because Kelp passes a slice it allocates for the call and never shares; writes into it are invisible. This assumes the emitter never passes an existing `Go.Slice` as a variadic argument.
- A method selected on a value of type `T` is pure when the declared method is pure and `T` is immutable; selected on `*T` it never is. Interface methods are never pure (dynamic dispatch). Generic functions are never pure for Kelp (type parameters are not immutable values), but generic bodies are analysed when non-generic code calls them.
- Allowed locally: allocating memory, writing it, aliasing it, and calling functions that write only such memory or their own parameters' memory; closures that capture and mutate locals; recursion and mutual recursion; reading package variables that are never written after initialization; panicking. Forbidden: writing or reading a mutable package variable; writing memory reachable from outside the call; input or output; clocks and randomness (both reach assembly or linkname); goroutines and channels; ranging over a map; `recover`; `print`; `unsafe` (except `Sizeof`, `Alignof`, `Offsetof`); functions without a Go body (assembly, linkname, cgo); calls of interface methods, of method values and of function values the analysis cannot resolve.
- A pure function can still panic or not terminate. Kelp must therefore not drop an unused pure call or move it out of a branch onto a path where it was not evaluated; it may reorder and deduplicate pure calls that are evaluated anyway. This is an open question for the owner, not a decision.
- Memory model: per function, a flow-insensitive union-find over variables and allocations, in which a class is "a value and everything reachable from it", so storing a pointer merges classes. A write marks its class. At the end, a written class holding a parameter adds that parameter to the summary's writes; one holding a package variable or memory of unknown origin is an effect. Reading through unknown memory is an effect. A package variable that shares a class with a parameter, a result or unknown memory escapes, and is from then on mutable.
- Summaries: whether the body has an effect, and its first reason; which parameters' memory it may write; which parameters and results may alias each other or unknown memory; which func-typed parameters it calls. Callers apply them. A function passed to a parameter the callee calls must be a function literal (its body is part of the caller's analysis, with its own parameters treated as unknown memory), a pure function with an immutable signature, or the caller's own func parameter, which the caller then reports as called.
- Packages are analysed bottom-up over the whole import closure (go/packages with function bodies, `PurityMode`). Inside a package the summaries are iterated to a least fixpoint starting from "no effect". This is sound for recursion because effects only grow. Exported package variables start mutable (any importer may assign them), unless listed. Initializers and `init` functions are analysed for aliasing only: their writes are not effects, but a variable reachable from a mutable one is mutable. So is one whose initializer, or the `init` function that assigns it, has an effect (`findOut`): its value differs from run to run. Any write after initialization, or any escape, makes a variable mutable; then the package is iterated again.
- Default deny: every statement and expression form is handled explicitly, and anything else makes the function effectful with the reason "unanalysed ...". A package with type errors makes all its functions effectful, as does a function the analysis never saw.
- Laziness and cost: `Load` stays types-only. The first `Member`, `ListMembers` or method `Selector` on a package computes purity for every loaded package still lacking it, in one go/packages run with bodies. `Config.NoPurity` turns the analysis off.
- The importer is told the packages of the whole program (`Config.Program`) and loads them all at the first question, whoever asks. Before, a run whose modules missed the cache for another reason than their source (a new compiler, another GOOS, a changed `go.mod` or Go file) loaded them one module at a time. A verdict could then come before the package that assigns the variable was known, so a function was called pure and was not; and a verdict that another load had just dropped was missing, so a pure one was refused. `ensurePurity` returns the table it made for the same reason: nobody reads one that a load can drop.
- Cache: one entry per (project fingerprint, purity list contents, import path), holding the verdicts of the package's exported functions and of the methods of every type in its description. Validators are the same as for the type description, covering local packages of the whole closure. The shipped list is covered by the compiler binary's identity in the fingerprint; `kelp.facts` by the list hash. Editing `kelp.facts` invalidates purity entries but not type entries.
- Soundness testing has four parts. First, an adversarial fixture with a pure and an impure variant for every rule, among them mutation through an alias, a global written through a helper, interface calls, mutating closures, method values, recursion, generics, goroutines, `sync`, `recover`, reflection, cgo and assembly. Second, a dynamic check that generates a program calling every proved-pure function of strings, strconv, math, unicode, path, unicode/utf8, time, net/url and the fixture twice, in two orders, and requires identical results or panics (948 calls). Third, the default-deny walker. Fourth, the list validation test.

- Promises (`Go.pure`) are tested as well: a test binary run with `KELP_CHECK_PROMISES` runs the code of each twice, the second time with another environment and time zone, and fails when the results differ (`rt/promise.go`). The checks of the wrappers and of the crypto programs run so. This found that `Lib.Protobuf.fromJson` read the keys of a map in a random order. What two builds of a program do differently does not show this way.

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

### What the analysis adds for complete interop

- A trailing `error` result does not prevent purity: Kelp turns it into a failure.
- A summary says of each parameter whether its memory may be written or kept, also for a function with an effect. Any construct whose parts are not looked at makes all of them count as written. This proves slice parameters read-only.
- A slice parameter of unchanging items does not prevent purity when the call copies an array for it, and neither do type parameters (`GoFunc.PureCopied`); writing such a copy is invisible.
- A slice result of unchanging items does not prevent purity when no memory outside the call's own arguments shares it (`GoFunc.PureFresh`) and the checker sees it read at once (`internal/check/goslices.go`).
- `unique.Handle` counts as an immutable value, since nobody can reach the copy it points to, and `unique.Make` is a fact. With that `netip.ParseAddr` and the methods of `netip.Addr` are proved.
- The fresh slice of one call may be the copy that another needs, `Sign(NewKeyFromSeed(seed), message)`. A result that shares memory with a parameter that is no copy, such as a pointer, is not fresh. `GoFunc.Slices` names the parameters that must be copies; a parameter of a named slice type is one of them.
- That nobody writes a `base64.Encoding` once it is made cannot be proved: it would take an argument about every pointer to one in the program, `reflect` included. It is a fact, `encoding/base64.Encoding type struct{...}: read-only`. A pointer to such a type is an immutable value. The fact is refused for a struct with an exported field, it names every field so that a changed struct needs another look, and the analysis still reports a function that writes through a parameter of the type.
- Reading an exported variable is pure (`GoObject.Constant`) when the analysis finds it constant and it holds an immutable value or an error made by `errors.New`. A variable that is read as a pointer to it (one holding a lock) never is.
- The facts about `crypto/ed25519` are there because each says one thing about one function. HMAC, HKDF, ML-KEM and the ciphers go through objects that are made, written and read, so their wrappers keep `Go.pure`.
- All Go packages of a program are analysed together. An exported variable is constant when it holds an immutable value, or an error made by `errors.New`, and no package assigns it or takes its address. Other exported variables need a fact, because Kelp code can reach and change what they point to.
- A call through a local variable, or an unexported package variable nobody writes, is followed when every value assigned to it is a declared function. A call through an interface variable is followed when every value assigned to it has a known concrete type. What a caller passes in is not followed.

## What the compiler carries

- `stdcache/std.zip` holds, for every importable package of the standard library, its description and purity verdicts, and for every package behind them the summaries that the analysis of other packages needs. `stdgen` writes it in the Nix build of the compiler; it is not in git.
- It is used only when the toolchain's version, the platform, cgo and the shipped facts are those it was made with, and no Go flag or experiment is set. Otherwise everything is found out as before.
- Its verdicts are those of a program that imports the whole standard library, so they can only be more cautious than a program's own. When code outside the library assigns a variable they take to be constant, or `kelp.facts` speaks of the library, the program is analysed in full.
- Bodies are left unread only in packages whose summaries are there. A package with neither would look as if it did nothing.

## Facts

- `kelp.facts` and the shipped `std.facts` share one format: `<member> <signature>: <fact>, ...  # why` (`facts.go` has the grammar). Fields are `path.(Struct).Field var T`, func types `path.Name type func(...)`.
- The name of a read-only parameter must be the library's own, unless the library leaves it unnamed: a renamed parameter is the sign that the fact needs another look.
- `nullable` makes the results that Go can give as nil Options, without `Go.optional`. On a func type it names a parameter that Go may pass as nil: the `d` of `fs.WalkDirFunc`.
- An entry that contradicts the loaded package is reported (E0508 to E0510) and not used.

## Approved limits

Both are in SPEC.md section 14. No wrapper library, example or module of island
has met either so far.

- A type of another package that cannot be named works in local bindings, calls, fields and Std.Go's reading functions. It cannot be a type argument of a generic Go function, nor of the functions of Std.Go that make a container or write to one (E0513). Nor can such a container be given to a generic Kelp function (E0516).
- An unnamed struct with tags cannot be written as a Kelp type. It works where it is inferred. Its fields would need their tags in the type: `(String Name "json:\"name\"")`, the place of an external name.
