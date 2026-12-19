# Architecture

This is the map of the compiler and the rules every package follows. SPEC.md
is the language contract; this file is the contract between packages. Where
SPEC.md is silent and two packages must agree, the answer is here; smaller
choices are listed in `decisions.md`.

## Pipeline

```
            driver: find project root, source roots (project dir, embedded std)
               │
 files ──► syntax.ParseImports ──► module graph (missing modules, cycles)
               │
               ├──► goimport.Importer.Load (all "import go" paths, once)
               │
 files ──► syntax.Parse ──► *syntax.Module
               │
               │   in dependency order
               ├──► check.Interface(cfg, ast) ──► *iface.Interface ──► (iface.Encode, later per process)
               │
               │   all modules in parallel, each with its transitive deps' interfaces
               ├──► check.Check(cfg, ast) ──► *core.Module + diagnostics
               │
               ├──► emit.Module / emit.Runtime / emit.Main / emit.TestMain ──► <out>/gen/**.go
               │
               └──► go build (project go.mod) ──► binary / test binary ──► JSON test results
```

Diagnostics from every phase are collected, sorted with `diag.Sort`, and
printed once by the driver in the human or `--json` format.

## Ownership

| Package | Owner | Contents |
|---|---|---|
| `internal/diag` | shared (done) | spans, diagnostics, renderers, collector |
| `internal/syntax` | parser engineer | tokens, lexer, AST (shared shape), parser, dumper |
| `internal/types` | checker engineer (behaviour); shapes are shared | kinds, types, rows, schemes, descriptors, Go descriptors, unification, printer |
| `internal/check` | checker engineer | resolution, inference, classes, effects, exhaustiveness, elaboration to core |
| `internal/iface` | shared (done) | module interfaces and their serialization |
| `internal/core` | shared shape; checker produces, emitter consumes | typed core IR, dumper, Go name mangling |
| `internal/goimport` | importer engineer | Go package information as `types.Go*` values |
| `internal/emit`, `rt/` | emitter engineer | core to Go, runtime library, natives |
| `internal/driver`, `cmd/line` | driver engineer | module graph, orchestration, CLI, test runner, e2e tests |
| `std/` | checker engineer (Line code), emitter engineer (natives in `rt`) | `Std.Prelude`, `Std.Go` |
| `embed.go` (package `line`) | shared (done) | `RuntimeFS`, `StdFS` |

The data shapes in `syntax/ast.go`, `syntax/token.go`, `types/*.go`,
`core/*.go`, `iface/iface.go` and the `goimport.Importer` interface change
only by agreement: whoever needs a change proposes it to the producer and the
consumers of that shape first. Adding an optional field that nobody has to
read is fine without asking; renaming, removing or changing the meaning of
one is not.

## Boundary signatures

```go
// syntax
func Parse(filename string, src []byte) (*Module, []diag.Diagnostic)
func ParseImports(filename string, src []byte) ([]Import, []diag.Diagnostic)
func Lex(filename string, src []byte) ([]Token, []diag.Diagnostic)
func Dump(w io.Writer, n Node) error

// check
type Config struct {
	Module string
	Std    bool
	Deps   map[string]*iface.Interface // transitive closure, keyed by module path
	Go     goimport.Importer
}
func Interface(cfg *Config, m *syntax.Module) (*iface.Interface, []diag.Diagnostic)
func Check(cfg *Config, m *syntax.Module) (*Result, []diag.Diagnostic) // Result{Interface, Core}

// iface
func Encode(w io.Writer, i *Interface) error
func Marshal(i *Interface) ([]byte, error)
func Decode(r io.Reader) (*Interface, error)
func Fingerprint(i *Interface) (string, error)

// goimport
type Importer interface {
	Load(paths []string) map[string]error
	Package(path string) (*Package, error)
	Member(pkgPath, name string) (*types.GoObject, error)
	Selector(recv types.GoType, name string) (*types.GoObject, error)
	AssignableTo(value, target types.GoType) bool
}
func New(cfg Config) Importer
func LineType(t types.GoType) (types.Type, error)
func GoTypeOf(t types.Type) (types.GoType, bool)

// emit
func Module(m *core.Module, opt Options) ([]File, error)
func Runtime() []File
func Main(entryModule string, opt Options) (File, error)
func TestMain(modules []*core.Module, opt Options) (File, error)

// core
func Dump(w io.Writer, m *Module, opt DumpOptions) error

// driver
func Main(args []string, stdout, stderr io.Writer) int
func Check(ctx context.Context, opt *Options, paths []string) ([]diag.Diagnostic, error)
func Emit(ctx context.Context, opt *Options, mainFile string) ([]diag.Diagnostic, error)
func Build(ctx context.Context, opt *Options, mainFile, output string) ([]diag.Diagnostic, error)
func Run(ctx context.Context, opt *Options, mainFile string, args []string) (int, []diag.Diagnostic, error)
func Test(ctx context.Context, opt *Options, paths []string) ([]TestResult, []diag.Diagnostic, error)
```

The checker never receives another module's AST or core, only interfaces.
The emitter receives only core and options; everything it needs about other
modules is copied into core (`Global.Arity`, `Global.Dicts`,
`DictInst.Module`).

## Conventions

### Spans and file names

- Every AST node has a span; every core expression and pattern has one;
  every diagnostic has a primary span. Spans are half-open byte ranges with
  1-based line and byte column (`diag.Pos`).
- `Span.File` is the name the driver passes to `syntax.Parse`: the
  slash-separated path relative to the project root for project files
  (`Main.ln`, `Users/Store.ln`), `$std/Std/Prelude.ln` for embedded
  standard-library files. No absolute paths ever appear in spans, so output
  is the same on every machine.
- The checker puts a diagnostic on the smallest node that explains it (the
  argument that mismatches, not the whole call) and adds related spans for
  the other side (the signature, the earlier definition).
- Core nodes carry the span of the source construct they came from;
  desugared nodes take the span of the sugar (a pipe's call has the pipe's
  span).

### Diagnostics

- Codes are `E` plus four digits for every severity, assigned per package:

  | Range | Package |
  |---|---|
  | E0001-E0099 | driver |
  | E0100-E0199 | syntax |
  | E0200-E0299 | check: names, modules, declarations, instances |
  | E0300-E0399 | check: types, kinds, classes |
  | E0400-E0449 | check: effects, handlers, tests |
  | E0450-E0499 | check: patterns, exhaustiveness |
  | E0500-E0599 | goimport (reported by check with spans) |
  | E0600-E0699 | iface files (reported by driver) |
  | E0700-E0799 | emit (internal errors, reported by driver) |
  | E0800-E0999 | reserved |

  Each package lists its codes in its own `codes.go`. Codes are never
  renumbered or reused.
- `--json`: one `diag.Diagnostic` JSON object per line on stdout and nothing
  else (`diag.WriteJSON`). Field order: `code, severity, message, span,
  notes, related, fix`; a span is `{"file", "start", "end"}` and a position
  `{"offset", "line", "col"}`.
- Human: `file:line:col: error[E0300]: message`, then the quoted source line
  with an underline, related spans as `file:line:col: note: ...`, notes and
  fix indented (`diag.WriteHuman`), on stderr.
- Phases never stop at the first error. The checker continues after a
  failed unification with the offending type replaced by a fresh meta, and
  suppresses diagnostics that mention a type already reported as erroneous.

### Modules and source roots

- The project root is the nearest ancestor of the working directory holding
  `go.mod`. Source roots: the project root, then the embedded `std/`
  (`line.StdFS`).
- A module's name is its path under its root with `/` replaced by `.` and
  `.ln` removed. Every component must be an upper-case identifier, otherwise
  E0004. `Std.*` always resolves to the embedded library; a project file
  under `Std/` is E0004.
- Each example under `examples/` is its own project with its own `go.mod`
  (the http example needs `github.com/google/uuid`, which must not enter the
  compiler's `go.mod`). End-to-end tests under `tests/` are copied into a
  temporary project by the test harness.
- The default output directory is `<project>/_line`; generated Go is under
  `<out>/gen/`: `gen/<Module/Path>/` per module, `gen/rt/`, `gen/main/`
  (program entry) and `gen/test/` (test runner). Module directories start
  with an upper-case letter, so they cannot collide with the lower-case
  `rt`, `main` and `test`.

### Canonical names

- Every top-level entity has a `types.QName{Module, Name}`. Built-in types
  belong to `Std.Prelude` (`Int Int64 Float String Bool Unit Array`) and
  `Std.Go` (`Error Ptr Bytes Slice Map Any`), are listed in
  `types.Builtins`, and are put into those modules' scopes and interfaces by
  the checker, so the normal import rules make them visible (`Go.Ptr` after
  `import Std.Go`).
- Go named types have `QName{Module: "go:" + importPath, Name}`.
- The effects `Go`, `Fail` and `State` are `Std.Prelude.Go`,
  `Std.Prelude.Fail`, `Std.Prelude.State` (`types.GoEffect` etc.). `Go` is
  declared in the Prelude as `export effect Go {}`.
- Tuple instance heads are `Std.Prelude.Tuple<n>` (`types.TupleHead`).
- Types are printed with `types.Printer`; the checker passes a `Qualify`
  that uses the aliases in scope, so users see `Map.Map<K, V>` or
  `Http.Request` rather than canonical names.

### Names in Go

All emitted names come from `internal/core/mangle.go`:

| Line | Go |
|---|---|
| module `Std.Map` | directory `gen/Std/Map`, import path `<genImportPath>/Std/Map`, package name `LStd_Map` |
| runtime | `<genImportPath>/rt`, package `rt` |
| Go import `import go "net/http" as Http` | imported as `G_Http` |
| top-level value `rename` | `V_rename` |
| constructor `Some` | struct type `C_Some` |
| class `Show` | dictionary struct type `D_Show` (in the class's module) |
| instance `Show<Option<a>>` | `I_Std_Prelude_0Show_0Std_Prelude_0Option` (in the instance's module) |
| default method `show` of class `Show` | `M_Show_0show` (in the class's module) |
| local `x` with ID 3 | `x_3` |
| native `Std.Prelude.intAdd` | `rt.N_Std_Prelude_intAdd` (`types.NativeName`) |

`core.Escape` is injective, so distinct Line names never collide. Locals
always end in `_<id>` and start with a lower-case letter or `_`; top-level
names start with an upper-case prefix. The emitter may choose names of its
own only for temporaries, as `T_<n>`.

### Calling convention

- A Line function value of arity n is `func(*rt.Ctx, any, ..., any) any`
  with n value parameters. Every function takes the context.
- A top-level `Def` whose scheme type is a function type of n parameters is
  a function of arity n (`len(Params) == n`, the checker eta-expands
  `f = g`). Its dictionaries are extra leading parameters:
  `func V_f(ctx *rt.Ctx, d1, ..., dk, a1, ..., an any) any`. A call
  `Call{Fn: DictApp{Fn: Global f, Dicts}, Args}` is a direct Go call; a
  `DictApp` or `Global` used as a value becomes a closure of arity n.
- A `Def` whose scheme type is not a function is a value (`Params == nil`).
  With dictionaries it is a function of the dictionaries only. Top-level
  values have empty effect rows (E0406), so they can be computed without a
  context; the emitter decides how (lazily initialised package state is
  recommended, to avoid Go initialisation cycles).
- `Global.Arity` and `Global.Dicts` repeat the referenced Def's shape so the
  emitter never needs another module's core.
- Natives follow the same convention and never take dictionaries. The
  defining std module's package exposes each native under its `V_` name, so
  importers treat natives like any value.
- `main` is `export main: () -> Unit ! {Go}`: `V_main(ctx)`, called by
  `gen/main` through `rt.Main`.

### Dictionaries

- A dictionary is a Go struct value of type `D_<Class>`, passed as an
  ordinary `any` argument. Fields: the superclass dictionaries in the
  class's `Supers` order, then the methods in the class's `Methods` order.
  Each method field holds a Line function value (or, for a non-function
  method, the value), with the method's own constraint dictionaries as
  leading parameters.
- Dictionary parameters come in the canonical constraint order of the
  scheme (`types.Scheme.Constraints`, sorted by class QName, then by printed
  type), for Defs, instances (`Instance.Context`) and methods.
- An instance without context is a package-level dictionary `I_...`; with
  context it is a function `I_...(d1, ..., dk) D_<Class>`.
- An instance method the source omits is `MethodImpl{Default: true}`; the
  emitter fills it from the class's default Def `M_<Class>_0<method>`,
  passing the instance's own dictionary first. The resulting self-reference
  is the emitter's to tie (for example, build the struct, then set fields).
- Superclass access is `DictSuper{Of, Class, Index}`; method selection is
  `Method{Dict, Class, Name, Index}`.
- Operators are methods (`types.Operators`): `+ - * / %` and unary minus to
  `Num.add sub mul div mod negate`, `== !=` to `Eq.eq neq`, `< <= > >=` to
  `Ord.lt le gt ge`, `++` to `Append.append`. An integer literal at a type
  variable with `Num` becomes `Num.fromInt` applied to an `Int64` literal;
  at a known type it is a `core.Lit`. `&& || !` are `core.BoolOp`.

### Effects at runtime

- An effect is identified at runtime by `core.EffectKey(QName)`, its
  canonical QName string (`"Main.Users"`, `"Std.Prelude.Fail"`); an
  operation by its index in the effect declaration.
- `rt.Ctx` is an immutable linked list of frames. `core.Handle` pushes one
  frame handling every effect in `Handle.Effects`; `core.Perform` finds the
  innermost frame for its effect and calls clause `Index` with the frame's
  outer context (clauses run where the handle is written). The value of the
  clause is the value of the `Perform`.
- `Handle.ID` is unique within a module. `Abort{Handle: id}` occurs only
  lexically inside that handle's clauses; the emitter binds the runtime
  frame to a local so the abort can name it; `rt.Abort` panics with the
  frame identity and `rt.Handle` recovers only its own frame's aborts.
- The scoped-label row discipline of the checker matches this lookup: the
  first matching label in a row corresponds to the innermost frame.
- `Go` has no frames. `Fail` raised by a Go error result is a `Perform` of
  `Std.Prelude.Fail` op 0 with the Go error as argument, emitted by the
  `GoCall`. `State` is handled natively by `rt.N_Std_Prelude_runState`.

### Go calls

The importer computes, for every parameter, result, variable, constant and
field, a `types.GoValue{Go, Line, Conv, Func, NilCheck}`; the emitter writes
exactly:

| `Conv` | Direction | Go code |
|---|---|---|
| `ConvNone` | either | `x` (result already a Line value; or `any` parameter) |
| `ConvAssert` | Line to Go | `x.(T)`, T the Go parameter type, interfaces included |
| `ConvIntToGo` | Line to Go | `int(x.(int64))` |
| `ConvIntFromGo` | Go to Line | `int64(r)` |
| `ConvWrapLineFunc` | Line to Go | `func(p1 P1, ...) R { ... }` calling the Line function with the call site's context, converting parameters Go to Line and the result Line to Go per `Func` |
| `ConvWrapGoFunc` | Go to Line | `func(ctx *rt.Ctx, a1 any, ...) any { ... }` calling the Go func per `Func` |

- Method calls bind the receiver to a local of type `*Obj.Recv` first
  (`v := x.(T); v.M(...)`), so pointer methods on addressable values work.
- `GoFunc.Error`: if the error is non-nil, perform `fail(err)`; otherwise
  continue with the results. `NilCheck` results are checked right after the
  call (after the error check) with `rt.NilCheck`, naming `Obj.String()`.
- Several results become an `rt.Tuple`; none becomes `struct{}{}`.
- Go packages referenced only through types in conversions (a method
  returning `*os.File` in a module that imported only `net/http`) are
  imported by the emitter as needed, with names `G_x<n>` that cannot clash
  with `GoImportName`.
- Assignability (`Importer.AssignableTo`) is asked by the checker when the
  argument's Line type maps to a Go type (`goimport.GoTypeOf`) and the
  parameter is Go-typed; otherwise the checker unifies with `GoValue.Line`.

### Tests

- A test whose inferred row is empty is pure (`core.Test.Pure`); a test may
  perform `Go` only (E0404). Purity is reported by `line test` in both
  formats.
- `assert e` is a statement valid only in test bodies (E0405). For
  `assert a == b` core carries both operands, the `Eq` dictionary and, if an
  instance exists, the `Show` dictionary.
- The test binary prints one JSON object per test on stdout, in module then
  source order, with exactly the fields of `driver.TestResult`:
  `{"module", "test", "pure", "status": "pass"|"fail", "message", "span"}`.
  `line test --json` prints diagnostics and these objects (distinguished by
  the `"test"` key) and nothing else; the human format prints
  `PASS module "name" (pure)` / `FAIL ...` with the message.

### Prelude contract

`std/Std/Prelude.ln` must declare, with these names: the effects `Go`,
`Fail<e> { fail: (e) -> a }`, `State<s> { get, put }`; `runState` (native)
and `try`; the data types `Option`, `Result<e, a>` (`Err`, `Ok`) and
`Ordering`; the classes `Eq` (`eq`, `neq`), `Ord: Eq` (`compare`, `lt`,
`le`, `gt`, `ge`), `Show` (`show`), `Num` (`add`, `sub`, `mul`, `div`,
`mod`, `negate`, `fromInt: (Int64) -> a`), `Append` (`append`), `Functor`,
`Applicative`, `Monad`. Natives take and return only built-in types,
tuples, records, functions and Go types, so `rt` never has to build a value
of a Line data type.

### Determinism and parallelism

- Output never depends on map iteration, pointer values, goroutine
  scheduling or the machine: sort before printing, number metas with one
  `types.Supply` per module check, keep declaration order where it is
  significant.
- `check.Check` runs concurrently for independent modules. Interfaces,
  `types.Builtins` and other shared values are read-only after creation;
  checkers never mutate a dependency's interface. `goimport.Importer` and
  `diag.List` are safe for concurrent use.
- Emitted Go is gofmt-formatted (`go/format`) and deterministic.

### Testing

- Each package tests its own behaviour. Golden files live in the package's
  `testdata/` and are compared with `syntax.Dump`, `core.Dump`,
  `iface.Marshal` or emitted Go.
- `goimport.Fake` lets the checker and driver test Go imports without the go
  command.
- End-to-end tests (`tests/`) and the examples run in `nix flake check`
  offline; any Go dependency they need is vendored with a fixed-output hash
  the way `nix/go.nix` does for the compiler.
