# Architecture

This is the map of the compiler and the rules every package follows. SPEC.md
is the language contract; this file is the contract between packages. Where
SPEC.md is silent and two packages must agree, the answer is here; smaller
choices are listed in `decisions.md`.

## Pipeline

```
            driver: find project root, source roots (project dir, embedded std and lib)
               │
 files ──► syntax.ParseImports ──► module graph (missing modules, cycles)
               │
               ├──► goimport.Importer.Load (all "import go" paths, once)
               │
 files ──► syntax.Parse ──► *syntax.Module (with comments)
               │                    └──► syntax.Format ──► kelp fmt
               │
               │   in dependency order
               ├──► check.Interface(cfg, ast) ──► *iface.Interface ──► (iface.Encode, later per process)
               │
               │   all modules in parallel, each with its transitive deps' interfaces
               ├──► check.Check(cfg, ast) ──► *core.Module + diagnostics
               │
               ├──► opt.Publish ──► what the modules above take of a module's code
               │
               ├──► opt.Module, each with what those below it publish ──► *core.Module that runs faster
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
| `internal/syntax` | parser engineer | tokens, lexer, AST (shared shape), parser, dumper, formatter |
| `internal/highlight` | shared | what every part of a file is, for colours (`doc/highlighting.md`) |
| `internal/types` | checker engineer (behaviour); shapes and printer are shared | kinds, types, rows, schemes, descriptors, Go descriptors, unification, printer |
| `internal/check` | checker engineer | resolution, inference, classes, effects, exhaustiveness, elaboration to core |
| `internal/iface` | shared (done) | module interfaces and their serialization |
| `internal/core` | shared shape; checker produces, emitter consumes | typed core IR, dumper, Go name mangling |
| `internal/goimport` | importer engineer | Go package information as `types.Go*` values |
| `internal/derive` | checker engineer | derived instances written out, core to core |
| `internal/opt` | emitter engineer | the optimizer, core to core, one module at a time |
| `internal/emit`, `rt/` | emitter engineer | core to Go, runtime library, natives |
| `internal/driver`, `cmd/kelp` | driver engineer | module graph, orchestration, CLI (including `kelp fmt`), test runner, end-to-end tests |
| `std/` | checker engineer (Kelp code), emitter engineer (natives in `rt`) | the modules of `doc/std-api/` |
| `embed.go` (package `kelp`) | shared (done) | `RuntimeFS`, `StdFS` |

The data shapes in `syntax/ast.go`, `syntax/token.go`, `types/*.go` (except
the bodies in `unify.go`), `core/*.go`, `iface/iface.go` and the
`goimport.Importer` interface change only by agreement: whoever needs a
change proposes it to the producer and the consumers of that shape first.
Adding an optional field that nobody has to read is fine without asking;
renaming, removing or changing the meaning of one is not.

## Boundary signatures

```go
// syntax
func Parse(filename string, src []byte) (*Module, []diag.Diagnostic) // Module.Comments filled
func ParseImports(filename string, src []byte) ([]Import, []diag.Diagnostic)
func Lex(filename string, src []byte) ([]Token, []diag.Diagnostic)   // no comment tokens
func Dump(w io.Writer, n Node) error
func Format(w io.Writer, m *Module) error // canonical layout, comments kept

// check
type Config struct {
	Module string
	Std    bool
	Deps   *iface.Reader // the interfaces of all it depends on; notes what is asked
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
func KelpType(t types.GoType) (types.Type, error)
func GoTypeOf(t types.Type) (types.GoType, bool)

// opt
func Publish(m *core.Module) *core.Module
func Encode(m *core.Module) ([]byte, error) // a file of what Publish returned
func Decode(data []byte) (*core.Module, error)
func Module(m *core.Module, below []*core.Module, cfg Config) (*core.Module, error)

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
func Fmt(ctx context.Context, opt *Options, paths []string, check bool) (changed []string, diags []diag.Diagnostic, err error) // to add
```

The checker never receives another module's AST or core, only interfaces.
The optimizer is given the published core of the modules below, whole or only that of
the modules whose code is mentioned: with less it does less, and what comes of it does the
same. The emitter receives only core and options; everything it needs about other
modules is copied into core (`Global.Arity`, `Global.Dicts`,
`DictInst.Module`).

## Syntax conventions

These rules are shared by the parser (which must implement them), the
formatter (which must print what they read back) and the checker (which
relies on the classification they produce). The nodes are documented in
`internal/syntax/ast.go`; `doc/decisions-syntax.md` lists what the parser
leaves to the checker.

### Brackets

| Bracket | Holds | Node |
|---|---|---|
| `{ }` in expression position | always a block | `Block` |
| `{ }` after `match e`, `effect`, `class`, `instance` | arms or members, separated by commas | `Match.Arms`, `Ops`, `Methods` |
| `[ ]` in an expression or a pattern | an array | `Array`, `ArrayPat` |
| `[ ]` after a declared name, after `fn`, or as `type App = [...]` | requirements, never empty | `Requirements` |
| `( )` after a declared name or `fn` | parameters | `Param`, `FuncType.Params` |
| `( )` elsewhere | a product, grouping, or a lambda's parameters | below |

`(...)` without a name in front is, by its contents: `()` the unit value,
type or pattern; one unnamed item, grouping (`Paren`, `ParenType`,
`ParenPat`); several unnamed items, a tuple; any named item, an anonymous
record (`RecordLit`, `RecordType`, `RecordPat`), whose items must then all be
named. In an expression, a group followed by `->` is a lambda, except where
that `->` ends the guard of a match arm.

`C(...)` after an upper-case name is a `Call` in an expression and a
`VariantPat` in a pattern. The parser does not know whether `C` has named
fields, so an unnamed bare name in it stays neutral (`Arg.BareName`,
`FieldPat.BareName`).

A comma-separated list accepts a trailing comma, which the formatter removes.

### Declarations

- A top-level line that begins with no keyword is a function when, after an
  optional type, a lower-case name is followed by `[` or `(`; otherwise it is
  a `ConstDecl` `Type name [= expr]`.
- A missing result type is a nil `Result` and means `()`, in `FuncDecl` and in
  `FuncType`. A written `()` there is an error.
- A function or constant without a body is a native. The parser accepts it
  anywhere; the checker rejects it outside the standard library
  (`check.CodeMissingDefinition`).
- After `type T =`, a `[` begins a requirement alias; a `|`, or an upper-case
  name followed by `(` or `|`, begins variants; anything else is an alias.
  Without `=` the type has one variant with its own name.
- Fields are all named or all unnamed, and a variant has at most one unnamed
  field; the parser enforces both.
- Parameter names are required where there is a body
  (`syntax.CodeMissingParamName`).
- Names beginning with `_` are ordinary names to the parser
  (`syntax.IsPrivateName`); visibility is the checker's.

### Steps and bindings

- A step is a binding exactly when it contains `=` at bracket depth 0. The
  left side is `Type name` when it is longer than one token and ends in a
  lower-case name or `_` that does not follow `as`; otherwise it is a pattern
  (`syntax.BindStmt`).
- Binding a name that is already bound locally (a parameter, an earlier
  binding, a pattern variable or lambda parameter of an enclosing scope) is
  an error (`check.CodeRebinding`), with the earlier binding as a related
  span. `_` may be bound any number of times. A local may share its name
  with a top-level or imported name; the local wins inside its scope.
- A non-final step that is not a binding must have type `()`.

- A step `with x = f(y)` is written out by the parser as the call `f(y, (x) -> { rest })`,
  the result of its block (`Lambda.With`, `syntax.WithStep`). The call, the argument and
  the lambda have the span of the step's own line, so that messages are about that
  line; the body, a `Block` of the steps below, lies outside it. The checker knows of it
  for its messages only (`check/with.go`).

### Match arms

- An arm that begins `Effect.op(` or `Module.Effect.op(` is an operation arm
  (`OpArm`). A type followed by a lower-case name is a type test, a
  `PatternArm` whose pattern is a `TypePat`. `else -> e` and `else name -> e`
  are the catch-all, at most one, last (`syntax.CodeElseArmNotLast`).
  Everything else is a pattern arm. A bare variable or `_` as a whole arm is
  `syntax.CodeBareArm`.
- Only a pattern arm has a guard (`PatternArm.Guard`).

## Checking conventions

### Requirements

The brackets of a function, class or instance, of a function type and of a
requirement alias hold requirements. The checker classifies each item:

1. A lower-case unqualified name without arguments is an effect row
   variable. At most one per list (`check.CodeBadRequirement`).
2. Any other name is resolved in the type namespace, which types, effects
   and classes share (one module cannot declare a type and an effect with
   the same name). An effect gives an effect label; a class gives a class
   constraint; a requirement alias gives its effects; anything else is
   `check.CodeNotEffectOrClass`. An effect listed twice in one list, directly
   or through an alias, counts once.
3. On a class only classes applied to the class parameter are allowed
   (superclasses); on an instance only classes (context); on a function type
   only effects and a row variable; in an alias only effects. Violations are
   `check.CodeBadRequirement`.

A function's scheme is: its constraints, then its function type whose
effect row holds the listed effects and, as tail, the row variable. No
brackets means no constraints and a closed empty row, for a declaration and
for a function type wherever it stands.

### Names

- `check.scope` has two namespaces: types (declared types, aliases, effects,
  classes) and values (functions, constants, variants). Operations and
  methods are in neither: they are found through their effect or class
  (`typeEnt.member`).
- `X.name` with a lower-case name is an operation of the effect `X`, a method
  of the class `X`, or a function of the module `X`; when the module and the
  effect both have it, it is ambiguous. A module that declares both under its
  own name is an error where it is declared. `M.X.name` goes through a module.
- A bare lower-case name is a local, a function of this module or one of the
  prelude. An import list brings types with their variants, classes and
  effects.
- A re-exported name is an entry of `iface.Interface.Reexports` naming the
  module that declares it, so it is the same entity on every way.
- A module's interface leaves out private names, except the types and effects
  that the fields of an opaque type lead to, which importers need for layouts,
  and the classes that instances require. Importers cannot name them
  (`iface.Hidden`).

### Products

- A declared type is a `types.DataInfo`; one variant is not a special case,
  but only a type with one variant and named fields (`DataInfo.Single`) has
  field access and may follow `...`. An anonymous record is a
  `types.Record`, structural and closed.
- Building and matching put the fields into declaration order.
  `User(...user, name)` is a `core.Update` when the type stays the same;
  otherwise the missing fields are `core.Select`s of the value.
- What needs a type that is not known yet (a selection, `...value`, `...` in a
  tuple or record pattern) waits until the body is checked
  (`body.whenKnown`). A type that stays unknown is an error, E0305.

### `Each` of a type that is not known

`Each<f, a>` is a `types.Each` while `a` is a type variable or not solved yet, and
otherwise the record. Nobody has to turn the one into the other: `types.Resolve`
gives the record as soon as `a` is known, so code that looks at types through
it sees an `Each` only where the fields cannot be told, and treats it like a type
variable. What tells the fields is `Each.In`, one `types.Fields` per check; each
declaration read from an interface gets that of the module being checked
(`checker.here`), and `core.Module.KnowFields` sets it for the phases after the check.
A phase that substitutes across modules uses `types.SubstIn`.

Two `Each` that wait for an unknown type, or one and a record, cannot be unified yet:
the pair is kept in the `types.Supply` and unified when the type is solved.
`Record.Hidden` marks the record of a type that is opaque in the module being checked.

In Go, a value whose type is an unreduced `Each` is an `any` that holds the record's
struct, converted where the type is known, like `f<a>` for a variable `f`. An effect's
runtime identity has the record's text there too, so the key of such an `a` carries
the texts of its fields (`rt.FieldsKey`).

### Functions with fewer requirements

A function type is accepted where one with more requirements is expected,
covariantly in results and contravariantly in parameters (`check.subtype`).
The value is wrapped in a `core.Lambda` of the expected type
(`check.convertFunc`), so the type of a function value in core is always the
type it is called at. References to top-level functions and methods, whose
rows are opened with a fresh variable when they are instantiated, need no
wrapper.

### Handling match

A `match` with at least one operation arm handles effects. It elaborates to
the existing core nodes, never to new ones:

```
core.Handle{
	Body:    <scrutinee>,                 // evaluated under the handler
	Effects: one Handler per effect, one Clause per operation arm,
	Return:  nil                          // when there are no pattern or else arms
	         | ReturnClause{Param: x, Body: core.Match{Scrutinee: Local x, Arms: <pattern arms, else arm as a final PVar/PWild arm>}},
}
```

`abort e` inside an operation arm is `core.Abort{Handle: <that Handle.ID>}`.
The handled computation's type is the scrutinee's; the match's type is the
result arms' type, or the computation's type when there are none. A `match`
without operation arms is an ordinary `core.Match`; its else arm becomes a
final arm with a `PVar` (`else name ->`) or `PWild` (`else ->`).

An effect with type parameters may be handled more than once in one match,
`Fail<String>` and `Fail<Go.Error>`: `Handle.Effects` then has several
`Handler`s of one effect with different `TypeArgs`. Which effect an arm
handles is decided from how the arm uses its parameters and from the effects
of the matched expression: an effect that another arm handles, or whose
handling would leave an effect the context does not allow, does not fit.
More than one that fits is E0409.

The arm of an operation whose result is a type variable of its own
(`a raise(e error)`) must end in `abort` on every way through it (E0410).

### Patterns

Core has a pattern for each form of the source: `PWild`, `PVar`, `PLit`,
`PCtor`, `PTuple`, `PRecord`, `PArray` (with an optional rest), `PAs`, `POr`
and `PGoType`; `core.SubPatterns`, `core.BoundVar` and `core.EachPattern` walk
them. `Arm.Guard` is a pure condition. The alternatives of a `POr` bind the
same `*core.Var` values. Exhaustiveness is decided in `check/exhaust.go`, and
`emit/match.go` compiles the arms to a decision tree.

### Tests

- A test is a top-level function with no parameters whose requirements
  include `Test` (`types.TestEffect`). It returns nothing
  (`check.CodeBadTestBody`); its other requirements may only be `Go` and
  `Async` (`check.CodeEffectfulTest`), and it may not have class constraints or a
  row variable. Its name is the function name. A function with parameters
  that requires `Test` is an ordinary helper: tests call it, the runner
  does not.
- The function is an ordinary `core.Def`; `core.Module.Tests` holds one
  `core.Test{Name, Def, Span, Effects, Pure}` per test, in source order.
  `Effects` is the row without `Test`; `Pure` is set when it is empty.
- `Test` is declared in the Prelude with operations `assert(Bool condition)`
  (index 0) and `assertEqual(a expected, a actual)` (index 1). Calls are ordinary `core.Perform`s. For every `Perform` of
  `types.TestEffect` the emitter appends one extra argument, an `rt.Span`
  built from `Perform.Span` (the call site); clauses of a user-written
  handler for `Test` receive and ignore it.
- `rt.RunTests` gives each test function a handler of `Test`: `assert(False)`
  and a failed `assertEqual` fail the test with the call site as span.
  `assertEqual` compares structurally (`rt.Equal`) and shows both values with
  `rt.Show`, the runtime's generic printer for Kelp values; it does not use
  `Eq` or `Show` instances.
- The test steps run the test binary with `KELP_TEST_PLAN` naming a JSON file
  `{"results", "timeout", "run": [[module, test]], "parent"}` (the last is the
  file descriptor of a pipe that closes when the step ends, and the binary ends
  with it). The binary runs the
  listed tests, pure ones in parallel and the others one at a time, and
  appends to the results file one line when a test starts and one with
  exactly the fields of `driver.TestResult` when it ends: `{"module", "test",
  "pure", "status": "pass"|"fail", "message", "span"}`, plus `"timeout": true`
  for a test that took too long; `span` is the failing call site, or the test
  function's span when it passed, crashed or timed out. It exits with status
  3 after a test with effects timed out, and the driver runs it again for the
  tests that remain. What tests print goes to the binary's stdout and stderr,
  which the driver forwards to stderr. Without the variable the binary runs
  every test in order and prints the results on stdout.
- A step writes the results to `results.jsonl`, and in its log `PASS module.name (pure)`
  or `FAIL module.name` with the message and location.

### Natives

A top-level function or constant without a body, in a standard-library
module (`check.Config.Std`), is a native: `core.Def{Native: true}`,
implemented in `rt` as `rt.<types.NativeName(q)>` with the ordinary calling
convention (`unreachable` also takes the location of the call, first). Natives never take dictionaries (no class constraints in their
requirements) and take and return only built-in types, tuples, records,
functions and Go types. A function-typed parameter with a row variable is
called by `rt` with the context it was given. The Go type parameters of a
native are the type variables of its signature in the order they first occur in
the parameters. The natives of `Std.Name` are in `rt/name.go`, those of the
prelude for arrays in `rt/array.go`.

## Shared conventions

### Spans and file names

- Every AST node has a span; every core expression and pattern has one;
  every diagnostic has a primary span. Spans are half-open byte ranges with
  1-based line and byte column (`diag.Pos`).
- `Span.File` is the name the driver passes to `syntax.Parse`: the
  slash-separated path relative to the project root for project files
  (`Main.kelp`, `Users/Store.kelp`), `$std/Std/Prelude.kelp` for embedded
  standard-library files, `$lib/Lib/Sqlite.kelp` for the wrapper libraries. No
  absolute paths ever appear in spans.
- The checker puts a diagnostic on the smallest node that explains it and
  adds related spans for the other side.
- Core nodes carry the span of the source construct they came from;
  desugared nodes take the span of the sugar (a call with a dot has that of the
  whole call, a handling match's Handle has the match's span).

### Diagnostics

- Codes are `E` plus four digits for every severity, assigned per package:

  | Range | Package |
  |---|---|
  | E0001-E0099 | driver |
  | E0100-E0199 | syntax |
  | E0200-E0299 | check: names, modules, declarations, requirements, instances |
  | E0300-E0399 | check: types, kinds, classes |
  | E0400-E0449 | check: effects, handlers, tests |
  | E0450-E0499 | check: patterns, exhaustiveness |
  | E0500-E0599 | goimport (reported by check with spans) |
  | E0600-E0699 | iface files (reported by driver) |
  | E0700-E0799 | emit (internal errors, reported by driver) |
  | E0800-E0999 | reserved |

  Each package lists its codes in its own `codes.go`. Codes are never
  renumbered or reused; a code whose construct no longer exists is marked
  retired and stays reserved.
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
- An effect that a function lacks is told once, for its whole way: the driver gives all
  checked modules to `check.Way`, which lists the effect where it is missing, checks what
  depends on that again, in memory, and goes on with the errors that this brings, up to
  a function that has the effect or has to handle it. It runs only when a check has
  failed. An error that is gone with the first one mended was a consequence, and
  is not reported.
- A fix has been tried: `check.Way` applies it, and does not offer it when the error stays
  or when what it wrote is wrong. The fix for a missing effect has to leave nothing
  behind in any module; where a place has to handle the effect, there is no fix, and the
  message names the place. No fix edits a module of a library or a package.
- The edits of one fix can be in several files, each named by its `span.file`, in any
  number for each. They belong together: a tool applies all or none. The spans are
  those of the files as they were checked, and no two overlap, so within a file the last
  edit goes first.
- The parser reports constructs of the earlier syntax and of other languages
  (`let`, `=>`, `return`, `for`, `where`, `:` annotations) with
  `syntax.CodeOldSyntax` or `syntax.CodeColon`, naming Kelp's form
  (`syntax/habits.go`); the checker does the same for names, methods on values
  and mismatched types (`check/habits.go`).
- `internal/check/testdata/catalogue` holds a small wrong program for every
  code and habit, and what it prints. Its test demands one error per mistake
  and a checking program after the fixes.

### Modules and source roots

- The project root is the nearest ancestor of the working directory holding
  `go.mod`. Source roots: the project root, then the embedded `std/`
  (`kelp.StdFS`).
- A module's name is its path under its root with `/` replaced by `.` and
  `.kelp` removed. Every component must be an upper-case identifier,
  otherwise E0004. `Std.*` always resolves to the embedded library; a
  project file under `Std/` is E0004.
- Each example under `examples/` is its own project with its own `go.mod`.
  End-to-end tests under `tests/` are copied into a temporary project by the
  test harness.
- The Go code of a program that is made as a whole goes to `_kelp/gen/` in the
  project: `gen/<Module/Path>/` per module, `gen/rt/`, `gen/_main/` (program
  entry) and `gen/_test/` (test runner). The steps of Nix work in a copy of the
  project, so only Kelp's own tests see it there.
- `import js "path" as Name` parses (`syntax.ImportJS`) and is reported by
  the checker as unsupported in v0 (`check.CodeJSImport`).

### Canonical names

- Every top-level entity has a `types.QName{Module, Name}`. Built-in types
  belong to `Std.Prelude` (`Int Int8 Int16 Int32 UInt8 UInt16
  UInt32 UInt64 Float Float32 Char String Bool () Never Array`) and
  `Std.Go` (`Error Ptr Bytes Slice Map Any Int UInt`), are listed in
  `types.Builtins`, and are put into those modules' scopes and interfaces by
  the checker, so the normal import rules make them visible (`Go.Ptr` after
  `import Std.Go`).
- Go named types have `QName{Module: "go:" + importPath, Name}`.
- The effects `Go`, `Async`, `Fail`, `State` and `Test` are `Std.Prelude.Go`
  etc. (`types.GoEffect`, `AsyncEffect`, `FailEffect`, `StateEffect`,
  `TestEffect`). `Go` and `Async` are declared in the Prelude without
  operations.
- Tuple instance heads are `Std.Prelude.Tuple<n>` (`types.TupleHead`).
- Variants are constructors in the internal vocabulary: `types.CtorInfo`,
  `core.Construct`, `core.PCtor`; `syntax.VariantPat` and
  `syntax.Variant` are their surface forms.

### Printing types

`types.Printer` renders types in the source syntax of SPEC.md section 5,
and is the only way types reach users (diagnostics, `kelp` tools,
golden files):

- `User fn(String, Int)` is pure; effects and the row variable go in brackets
  before the parameters, `User fn[Users, Fail<String>, r](String)`; a
  function that returns nothing prints `fn(User)`.
- A scheme puts its constraints first in the function's brackets:
  `String fn[Show<a>, Users](Array<a>)`; a non-function scheme with
  constraints prints `[Show<a>] T`.
- Anonymous records print `(String id, String name)`, in order of name.
- Unsolved metas print `?N`; the checker passes a `Qualify` that uses the
  aliases in scope (`Map.Map<K, V>`, `Http.Request`).

### Names in Go

All emitted names come from `internal/core/mangle.go`:

| Kelp | Go |
|---|---|
| module `Std.Map` | directory `gen/Std/Map`, import path `<genImportPath>/Std/Map`, package name `LStd_Map` |
| runtime | `<genImportPath>/rt`, package `rt` |
| Go import `import go "net/http" as Http` | imported as `G_Http` |
| top-level function or constant `rename` | `V_rename` |
| type `Option` | `A_Option`, with a field `Some_0` or `F_<name>`; `C_<Variant>` is a static value of a variant without fields |
| class `Show` | dictionary struct type `D_Show` (in the class's module) |
| effect `Users` | handler struct type `H_Users`, with a field `O_<operation>` |
| instance `Show<Option<a>>` | `I_Std_Prelude_0Show_0Std_Prelude_0Option` (in the instance's module) |
| method `show` of that instance | `I_Std_Prelude_0Show_0Std_Prelude_0Option_0show` |
| converters of a type or a class's dictionaries | `B_Option`, `DC_Show` |
| function behind one whose type variables Go cannot express | `E_<identifier>` |
| default method `show` of class `Show` | `M_Show_0show` (in the class's module) |
| local `x` with ID 3 | `x_3` |
| native `Std.Prelude._intAdd` | `rt.N_Std_Prelude__intAdd` (`types.NativeName`) |

`core.Escape` is injective, so distinct names never collide. Locals always
end in `_<id>` and start with a lower-case letter or `_`; top-level names
start with an upper-case prefix. The emitter may choose names of its own
only for temporaries, as `T_<n>`.

In per-module builds `nix/steps.nix` says what each step of a module is given,
from the sources alone and without building anything: `nix/reduce.nix` cuts out the
bodies that no importer needs and then the imports that only those bodies use. The
steps check that this was right. An impl step compares the reduced source with the
whole one and looks for names of left-out imports in it, and every step fails when
the checker asked for a module, an instance or a Go package that was not given
(`lacking` in `internal/driver/compilemodule.go`). An interface still brings along
the interfaces that it mentions, as a whole and transitively: in a codebase whose
signatures use the types of a few modules at the bottom, an edit of the interface of one
of those reaches most of it.

In per-module builds a second Go package gives a module's functions their
bodies through `go:linkname`. This has a trap. Go names the closures of an
inlined function after the function, and drops the package when the function is
linknamed, so two modules that both have a `retry` both define
`_.X_V_retry.func1`. Go allows such a symbol more than once and the linker keeps
one, silently: one module then runs the other's code. Whatever is linknamed must
therefore have a name that is unique in the program, not only in its package
(`implPrefix` in `internal/driver/gosplit.go`).

Functions with type parameters cannot be given a body that way. They are a third
Go package, `<module>/generic`, and code that uses one is made to import it from
there (`withGenerics`).

### Calling convention

The representation of values is in `typed-representation.md` and, where the
emitter differs from it, `decisions-emit.md`.

- A top-level `Def` whose scheme type is a function type of n parameters is
  a function of arity n (`len(Params) == n`); this covers every `FuncDecl`
  (arity 0 included) and any constant whose type is a function type (the
  checker eta-expands it). Any other `Def` is a constant (`Params == nil`).
  Constants have no requirements, hence no dictionaries, and must be pure
  (`check.CodeEffectfulTopLevel`); they are computed on first use.
- Its Go function has a type parameter for each type variable of kind `*`,
  and parameters in this order: a pointer to a handler for each effect of its
  row, in row order, leaving out `Go`; a `*rt.Ctx` if the row has
  a variable; its dictionaries; a string for each type variable whose identity
  effects need (`decisions-emit.md`, "Representation"); its Kelp parameters. The signature follows
  from the scheme alone, so importers need nothing else.
- A function value is a Go function of its Kelp parameters, with a `*rt.Ctx`
  first when its type has an effect with a handler or a row variable.
- `Global.Arity`, `Global.Dicts` and `Global.Scheme` repeat the referenced
  Def's shape so the emitter never needs another module's core.
- The defining std module's package exposes each native under its `V_`
  name, so importers treat natives like any value.
- `main` is `main[Go, Async]()`, or requires less: `V_main()`, called by
  `gen/main` through `rt.Main`.

### Dictionaries

- A dictionary is a pointer to a Go struct `D_<Class>[A]`, not generic when
  the class parameter has a higher kind. Fields: the superclass dictionaries
  in the class's `Supers` order, then the methods in the class's `Methods`
  order. Each method field holds a function that takes a `*rt.Ctx` if its row
  needs one, then the method's own dictionaries, then its parameters. The
  method's own type variables are `any` there. Class methods are always
  functions (a zero-parameter method has arity 0).
- Dictionary parameters come in the canonical constraint order of the
  scheme (`types.Scheme.Constraints`, sorted by class QName, then by printed
  type), for Defs, instances (`Instance.Context`) and methods; the order of
  the source requirements does not matter.
- Every instance method is also a top-level Go function, with the instance's
  type variables and context before the method's own. A method of a known
  instance (`Method` on a `DictInst`) is a direct call of it.
- An instance without type variables of kind `*` and without context is a
  package-level dictionary `I_...`; any other is a function
  `I_...[A...](d1, ..., dk) *D_<Class>[...]`.
- An instance method the source omits is `MethodImpl{Default: true}`; its
  function calls the class's default Def `M_<Class>_0<method>`, passing the
  instance's own dictionary first.
- A derived instance leaves the checker with `Derived` set and no methods;
  `internal/derive` writes them. For one that it cannot write, the field in the
  dictionary is that of `Derived.Dict`, the class's dictionary at the type's
  view, converted with `To` and `From`. `DictKnown{Type, Label}` is `Known` for a label.
- Superclass access is `DictSuper{Of, Class, Index}`; method selection is
  `Method{Dict, Class, Name, Index}`.
- Operators are methods (`types.Operators`): `+ - * /` and unary minus to
  `Num.add sub mul div negate`, `%` to `Integral.mod`, `== !=` to `Eq.eq neq`, `< <= > >=` to
  `Ord.lt le gt ge`, `++` to `Append.append`. An integer literal at a type
  variable with `Num` becomes `Num.fromInt` applied to an `Int` literal, a
  float literal `Fractional.fromFloat` applied to a `Float` one;
  at a known type it is a `core.Lit`. `&& || !` are `core.BoolOp`.

### Effects at runtime

- A handler of an effect is a pointer to a struct `H_<Effect>[args]` with one
  function per operation. `core.Handle` builds one per `Handler`;
  `core.Perform` calls the operation's field of the innermost handler in scope
  whose effect and type arguments equal its own. Operation arms run where the
  match is written, and the value of the arm is the value of the `Perform`.
- `rt.Ctx` is an immutable linked list of handlers, for function values and
  row variables. A handler is found there by `core.EffectKey(QName)`, the
  effect's canonical QName string (`"Main.Users"`), and the text of its type
  arguments, which is equal exactly for equal Kelp types.
- `Handle.ID` is unique within a module. `Abort{Handle: id}` occurs only
  lexically inside that handle's clauses; `rt.Abort` panics with the match's
  `rt.Frame` and `rt.Handle` recovers only its own frame's aborts.
- `Go` has no handler; that of `Async` is `*rt.H_Async`, made by the runtime. `Fail` raised by a Go error result is an
  operation `Fail.raise` with the Go error as argument, emitted by the
  `GoCall`. `State` is handled natively by `rt.N_Std_Prelude_runState`;
  `Test` by the handler `rt.RunTests` passes.

### Go calls

The importer computes, for every parameter, result, variable, constant and
field, a `types.GoValue`: its Go and Kelp types, the conversion between them
(`Conv`, with `Func`, `Fields` or `Elem` for the parts), and what may be nil
(`NilCheck`, `Nullable`). The emitter writes exactly:

| `Conv` | Direction | Go code |
|---|---|---|
| `ConvNone`, `ConvAssert` | either | `x`: the value has the Go type already |
| `ConvIntToGo` | Kelp to Go | `int(x)` |
| `ConvIntFromGo` | Go to Kelp | `int64(r)` |
| `ConvUIntToGo`, `ConvUIntFromGo` | each way | `uint(x)`, `uint64(r)` |
| `ConvCharToGo` | Kelp to Go | `int32(x)` |
| `ConvCharFromGo` | Go to Kelp | `rt.ToChar(r, name)`, which crashes when the rune is no character |
| `ConvWrapKelpFunc` | Kelp to Go | `x` when both function types are the same Go type and nothing needs checking; otherwise `func(p1 P1, ...) R { ... }`, converting parameters Go to Kelp and the result Kelp to Go per `Func` |
| `ConvWrapGoFunc` | Go to Kelp | the same the other way |
| `ConvArrayToGo` | Kelp to Go | `[n]T(rt.Sized(x, n))`, which stops the program when the size differs |
| `ConvArrayFromGo` | Go to Kelp | `rt.Fixed[T](x[:])` of a copy |
| `ConvStructToGo`, `ConvStructFromGo` | either | a new struct, field by field per `Fields` |

A slice parameter given a Kelp array (`Elem`) gets a copy, item by item; the
checker allows it only when the parameter is `ReadOnly`. A `Nullable` value is
an `Option`.

- Method calls bind the receiver to a local first (`v := x; v.M(...)`), so
  pointer methods on addressable values work.
- `GoFunc.Error`: if the error is non-nil, perform `Fail.raise(err)`; otherwise
  continue with the results. `NilCheck` results are checked right after the
  call (after the error check) and crash through `rt.NilResult`, naming
  `Obj.String()`.
- Several results become a tuple; none becomes `struct{}{}`.
- Go packages referenced only through types in conversions are imported by
  the emitter as needed, with names `G_x<n>`.
- Assignability (`Importer.AssignableTo`) is asked by the checker when the
  argument's Kelp type maps to a Go type (`goimport.GoTypeOf`) and the
  parameter is Go-typed; otherwise the checker unifies with `GoValue.Kelp`.
- A Go `func` type maps to `R fn[Go](A)`, with `Fail<Go.Error>` when its last
  result is an error: a Kelp function passed there may perform those and
  nothing else.
- Inside a Go container, and as a type argument, Kelp holds the Go value
  itself. Where the Kelp type of a value says too little about its Go type (a
  function, a fixed-size array, an unnamed struct), the container's type has an
  exact constructor instead (`internal/types/goexact.go`). `check/goconv.go`
  converts between the two forms with `core.GoBuild`.
- `core.GoBuild` also makes structs and interfaces, updates through a pointer,
  and is Go's nil.
- A Go type that cannot be named (`GoType.Hidden`: unexported, or of an
  internal package) is an `any` in generated code, together with every Go type
  made from it, and is used through reflection (`rt/goval.go`).
- A call's type arguments are in `GoObject.TypeArgs`; the plans of a generic
  object mention its parameters as type variables, which `GoObject.MapKelp`
  replaces.

### Formatter

`syntax.Format` prints a module in one canonical layout; `kelp fmt` (driver)
rewrites files with it and `--check` lists files that would change. It is
idempotent, keeps every comment (`Module.Comments`, placed by span: a
comment on its own line stays before the next node, a trailing comment
stays at the end of its line), keeps at most one blank line where the
source had one or more between declarations or steps, and never changes the
parse tree (`Parse(Format(m))` equals `m` up to spans and to the braces of a
single expression after `->` or `=`, which it removes). The layout rules are
in `doc/decisions-syntax.md`, "Formatter", and are what `std/` and the
examples are written in. `nix flake check` runs `kelp fmt --check` over
`std/` and `examples/`.

### Prelude contract

`std/Std/Prelude.kelp` must declare what the compiler knows by name: the
effects `Go`, `Async`, `Fail<e> { a raise(e error) }`, `State<s> { get,
update, modify }` and `Test { assert, assertEqual, assertNotEqual }`;
`runState` and `unreachable`; the classes with operators or literals, `Eq`
(`eq`, `neq`), `Ord` (`lt`, `le`, `gt`, `ge`), `Num` (`add`, `sub`, `mul`,
`div`, `negate`, `fromInt`), `Integral` (`mod`), `Fractional` (`fromFloat`), `Append`
(`append`) and `Show`; `_joinStrings`, which string interpolation calls; and `Secret`, which `rt.Show` does not print. The order of the
operations of `Test` and `State` is fixed in `internal/types/builtin.go`.

Everything else follows `doc/std-api/`, which a test compares with `std/`
(`TestStdFollowsItsAPI`). Natives take and return only built-in types, tuples,
records, functions and Go types, so `rt` never has to build a value of a Kelp
variant type.

### Determinism and parallelism

- Output never depends on map iteration, pointer values, goroutine
  scheduling or the machine: sort before printing, number metas with one
  `types.Supply` per module check, keep declaration order where it is
  significant.
- `check.Check` runs concurrently for independent modules. Interfaces,
  `types.Builtins` and other shared values are read-only after creation.
  `goimport.Importer` and `diag.List` are safe for concurrent use.
- Emitted Go is gofmt-formatted (`go/format`) and deterministic.

### Property testing

`Std.Test` is Kelp over the natives of `rt/test.go`. A `Generator` is a pure
function of a seed and a size. Every random number is computed from the seed
with splitmix64, so a seed gives the same values everywhere; `rt` picks a
random one below 2^32 unless the test plan states it, as Nix's steps do (`testSeed`). Case `i` uses
a seed made of the run's seed and `i`, and a size from 0 to 100. A case fails
when an assertion in it panics or it crashes; the input is shrunk and the
property is run once more on the smallest one, whose failure is reported with
`property: {"input", "seed", "cases", "shrinks"}`. `map`, `flatMap` and
`apply` of generators keep the handlers in scope where they were called, since
a generator itself is pure.

Declared types, records and tuples have `Arbitrary` through derivation
(`Record`, `Field`, `Variants`, `Case`). What a declared type holds is made at
half the size, and below size 0 the variants take turns (0; 0, 1; 0, 1, 2) and
`Option` is `None`, so that recursive types end. A derived shrink offers the
other variants whose fields are written shorter, then simpler fields.

### Testing

- Each package tests its own behaviour. Golden files live in the package's
  `testdata/` and are compared with `syntax.Dump`, `core.Dump`,
  `iface.Marshal` or emitted Go.
- `goimport.Fake` lets the checker and driver test Go imports without the go
  command.
- The library's tests are Kelp programs, one end-to-end case per module,
  `tests/std_<module>/`, so that work on two modules touches no common file. A
  promise that something crashes is a `run` case of its own,
  `tests/std_<module>_crash/`. `go test ./tests -update` fills in `case.json`:
  read it afterwards, since it also records a failing test. The laws of the
  prelude's classes are in `tests/std_prelude/Laws.kelp`.
- The test loaders of `internal/check` and `internal/emit` find the library's
  modules by themselves (`internal/stdlist`).
- End-to-end tests (`tests/`) and the examples run in `nix flake check`
  offline; any Go dependency they need is vendored with a fixed-output hash
  the way `nix/go.nix` does for the compiler.
