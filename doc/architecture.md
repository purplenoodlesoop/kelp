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
 files ──► syntax.Parse ──► *syntax.Module (with comments)
               │                    └──► syntax.Format ──► kelp fmt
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
| `internal/syntax` | parser engineer | tokens, lexer, AST (shared shape), parser, dumper, formatter |
| `internal/types` | checker engineer (behaviour); shapes and printer are shared | kinds, types, rows, schemes, descriptors, Go descriptors, unification, printer |
| `internal/check` | checker engineer | resolution, inference, classes, effects, exhaustiveness, elaboration to core |
| `internal/iface` | shared (done) | module interfaces and their serialization |
| `internal/core` | shared shape; checker produces, emitter consumes | typed core IR, dumper, Go name mangling |
| `internal/goimport` | importer engineer | Go package information as `types.Go*` values |
| `internal/emit`, `rt/` | emitter engineer | core to Go, runtime library, natives |
| `internal/driver`, `cmd/kelp` | driver engineer | module graph, orchestration, CLI (including `kelp fmt`), test runner, end-to-end tests |
| `std/` | checker engineer (Kelp code), emitter engineer (natives in `rt`) | `Std.Prelude`, `Std.Go` |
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
func KelpType(t types.GoType) (types.Type, error)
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
func Fmt(ctx context.Context, opt *Options, paths []string, check bool) (changed []string, diags []diag.Diagnostic, err error) // to add
```

The checker never receives another module's AST or core, only interfaces.
The emitter receives only core and options; everything it needs about other
modules is copied into core (`Global.Arity`, `Global.Dicts`,
`DictInst.Module`).

## Syntax conventions

These rules are shared by the parser (which must implement them), the
formatter (which must print what they read back) and the checker (which
relies on the classification they produce).

### Braces

A `{` means one of six things. The parser decides with bounded lookahead
and never backtracks over more than one bracketed group:

| Where | Rule | Node |
|---|---|---|
| top level, before a declaration | `{ ... }` followed by `class`, `instance`, or a lower-case name and `(` | `Requirements` of the following `ClassDecl`, `InstanceDecl` or `FuncDecl` (after `export` too) |
| top level, otherwise | a record type starting a constant: `{ Int x } origin = ...` | `ConstDecl` with a `RecordType` |
| type position | the matching `}` is followed by `(` | `FuncType.Reqs` |
| type position, otherwise | members are `Type name` (or empty, or `\| r`) | `RecordType` |
| type position, otherwise | members are bare names (`Users`, `Fail<String>`, `e`) | `Requirements` used as an effect row type |
| expression position | see below | `RecordLit`, `RecordUpdate` or `Block` |

In expression position:

1. `{}` is the empty record.
2. `{ ...` is a record update.
3. `{ name ,` is a record (a punned first field).
4. `{ name = expr` followed by `,` or by `}` (newlines allowed before the
   `}`) is a record; followed by a newline and another step it is a block
   whose first step is a binding.
5. Anything else is a block; `{ x }` is the block whose value is `x`.

Function, class-method, instance-method and `if`/`else` bodies are always
blocks; a match arm's or lambda's body is an expression and follows the
rule above. Member lists (records, type bodies, effect, class and instance
bodies, match arms, requirements, arguments) are comma-separated with no
trailing comma; the parser skips newlines between members. `else` must be
on the line of the `}` that precedes it.

### Declarations

- At the top level, after optional `export` and optional requirements: a
  lower-case name followed by `(` starts a `FuncDecl`; `type`, `effect`,
  `class`, `instance` start their declarations; anything else is a
  `ConstDecl` `Type name [= expr]`.
- A function or constant without a body is a native. The parser accepts it
  anywhere; the checker rejects it outside the standard library
  (`check.CodeMissingDefinition`).
- A `type` body is classified by its members: a member is a variant exactly
  when it is an upper-case identifier directly followed by `(`, `,` or `}`;
  otherwise it is a field `Type name`. All members must agree
  (`syntax.CodeMixedTypeBody`). An empty body is an empty record.
- Variant field names (`Circle(Float radius)`) are documentary: they are
  kept in `types.CtorInfo.FieldNames` and printed by tools; construction and
  patterns stay positional.
- A record type declaration is structural: `type User { String id, String
  name }` is an alias for the record type (`types.AliasInfo{Record: true}`).
  Instances cannot be declared for it (`check.CodeInstanceOnRecord`).
- Parameter names are required where there is a body
  (`syntax.CodeMissingParamName`); the result type is always required
  (`syntax.CodeMissingResult`).

### Steps and bindings

- A step is a binding exactly when it contains `=` at bracket depth 0. The
  left side is a variable, `Type name`, or an irrefutable tuple or record
  pattern (`syntax.BindStmt`).
- Binding a name that is already bound locally (a parameter, an earlier
  binding, a pattern variable or lambda parameter of an enclosing scope) is
  an error (`check.CodeRebinding`), with the earlier binding as a related
  span. `_` may be bound any number of times. A local may share its name
  with a top-level or imported name; the local wins inside its scope.
- A non-final step that is not a binding must have type `Unit`.

### Match arms

- An arm whose head is a lower-case, possibly qualified, name is an
  operation arm (`OpArm`) and must have parentheses. An arm headed by an
  upper-case name, a literal, `(` or `{` is a pattern arm. `else -> e` and
  `else name -> e` are the catch-all, at most one, last
  (`syntax.CodeElseArmNotLast`). A bare variable or `_` as a whole arm is
  `syntax.CodeBareArm`.

## Checking conventions

### Requirements

The braces before a function, class or instance, and before a function
type, hold requirements. The checker classifies each item:

1. A lower-case unqualified name without arguments is an effect row
   variable. At most one per brace list (`check.CodeBadRequirement`).
2. Any other name is resolved in the type namespace, which types, effects
   and classes share (one module cannot declare a type and an effect with
   the same name). An effect gives an effect label; a class gives a class
   constraint; anything else is `check.CodeNotEffectOrClass`.
3. On a class only classes applied to the class parameter are allowed
   (superclasses); on an instance only classes (context); on a function
   type only effects and a row variable. Violations are
   `check.CodeBadRequirement`.

A function's scheme is: its constraints, then its function type whose
effect row holds the listed effects and, as tail, the row variable (written
or implicit). No braces means no constraints and a closed empty row.

### Implicit effect polymorphism

A function type written without requirement braces is effect-polymorphic
when it is directly the type of a parameter of a top-level function, a
native, or a class method (not inside a type argument, a tuple, a record, a
result type, or the parameters of another function type; not in variant
fields, effect operations, aliases or constants). For each such
declaration:

- The checker uses one row variable for all its implicitly polymorphic
  parameters and as the tail of the declaration's own row: the row
  variable written in the declaration's requirements if there is one,
  otherwise a hidden one.
- The hidden variable is a `types.Var` of kind `KEffectRow` with
  `Implicit: true`, named `e`, or `e1`, `e2`, ... (the first name not
  already used by a type variable of the declaration). It is generalized
  with the declaration's other variables, so it appears in interfaces
  (with `"implicit": true`) and prints by name in diagnostics:
  `map: { e } (f<a>, { e } (a) -> b) -> f<b>`.
- When a function value is used (a reference to a top-level function or a
  method), the closed rows of its outermost function type are opened with
  a fresh row meta at instantiation, so that one shared variable can absorb
  several arguments with different effects.

`{} (a) -> b` states a pure parameter; `{ Users } (a) -> b` a closed row;
`{ Users, r } (a) -> b` an open one sharing `r` with the declaration if the
declaration also names `r`.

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

### Tests

- A test is a top-level function with no parameters whose requirements
  include `Test` (`types.TestEffect`). Its result must be `Unit`
  (`check.CodeBadTestBody`); its other requirements may only be `Go`
  (`check.CodeEffectfulTest`), and it may not have class constraints or a
  row variable. Its name is the function name. A function with parameters
  that requires `Test` is an ordinary helper: tests call it, the runner
  does not.
- The function is an ordinary `core.Def`; `core.Module.Tests` holds one
  `core.Test{Name, Def, Span, Effects, Pure}` per test, in source order.
  `Effects` is the row without `Test`; `Pure` is set when it is empty.
- `Test` is declared in the Prelude with operations `assert(Bool condition)
  -> Unit` (index 0) and `assertEqual(a expected, a actual) -> Unit` (index
  1). Calls are ordinary `core.Perform`s. For every `Perform` of
  `types.TestEffect` the emitter appends one extra argument, an `rt.Span`
  built from `Perform.Span` (the call site); clauses of a user-written
  handler for `Test` receive and ignore it.
- `rt.RunTests` runs each test function with a context whose root frame
  handles `Test`: `assert(False)` and a failed `assertEqual` fail the test
  with the call site as span. `assertEqual` compares structurally
  (`rt.Equal`) and shows both values with `rt.Show`, the runtime's generic
  printer for Kelp values; it does not use `Eq` or `Show` instances.
- The test binary prints one JSON object per test on stdout, in module then
  source order, with exactly the fields of `driver.TestResult`:
  `{"module", "test", "pure", "status": "pass"|"fail", "message", "span"}`;
  `span` is the failing call site, or the test function's span when it
  passed or crashed. `kelp test --json` prints diagnostics and these
  objects (distinguished by the `"test"` key) and nothing else; the human
  format prints `PASS module.name (pure)` / `FAIL module.name` with the
  message and location.

### Natives

A top-level function or constant without a body, in a standard-library
module (`check.Config.Std`), is a native: `core.Def{Native: true}`,
implemented in `rt` as `rt.<types.NativeName(q)>` with the ordinary calling
convention. Natives never take dictionaries (no class constraints in their
requirements) and take and return only built-in types, tuples, records,
functions and Go types. Their function-typed parameters are implicitly
effect-polymorphic like any other; `rt` calls them with the context it was
given.

## Shared conventions

### Spans and file names

- Every AST node has a span; every core expression and pattern has one;
  every diagnostic has a primary span. Spans are half-open byte ranges with
  1-based line and byte column (`diag.Pos`).
- `Span.File` is the name the driver passes to `syntax.Parse`: the
  slash-separated path relative to the project root for project files
  (`Main.kelp`, `Users/Store.kelp`), `$std/Std/Prelude.kelp` for embedded
  standard-library files. No absolute paths ever appear in spans.
- The checker puts a diagnostic on the smallest node that explains it and
  adds related spans for the other side.
- Core nodes carry the span of the source construct they came from;
  desugared nodes take the span of the sugar (a pipe's call has the pipe's
  span, a handling match's Handle has the match's span).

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
- The parser reports constructs of the earlier syntax (`let`, `=>`,
  `handle`, `data`, `where`, `:` annotations, `!` rows) with
  `syntax.CodeOldSyntax` or `syntax.CodeColon`, naming the current form.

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
- The default output directory is `<project>/_kelp`; generated Go is under
  `<out>/gen/`: `gen/<Module/Path>/` per module, `gen/rt/`, `gen/main/`
  (program entry) and `gen/test/` (test runner).
- `import js "path" as Name` parses (`syntax.ImportJS`) and is reported by
  the checker as unsupported in v0 (`check.CodeJSImport`).

### Canonical names

- Every top-level entity has a `types.QName{Module, Name}`. Built-in types
  belong to `Std.Prelude` (`Int Int64 Float String Bool Unit Array`) and
  `Std.Go` (`Error Ptr Bytes Slice Map Any`), are listed in
  `types.Builtins`, and are put into those modules' scopes and interfaces by
  the checker, so the normal import rules make them visible (`Go.Ptr` after
  `import Std.Go`).
- Go named types have `QName{Module: "go:" + importPath, Name}`.
- The effects `Go`, `Fail`, `State` and `Test` are `Std.Prelude.Go` etc.
  (`types.GoEffect`, `FailEffect`, `StateEffect`, `TestEffect`). `Go` is
  declared in the Prelude as `export effect Go {}`.
- Tuple instance heads are `Std.Prelude.Tuple<n>` (`types.TupleHead`).
- Variants are constructors in the internal vocabulary: `types.CtorInfo`,
  `core.Construct`, `core.PCtor`; `syntax.VariantPat` and
  `syntax.Variant` are their surface forms.

### Printing types

`types.Printer` renders types in the source syntax of SPEC.md section 5,
and is the only way types reach users (diagnostics, `kelp` tools,
golden files):

- `(String, Int) -> User` is pure; effects and the row tail go in braces
  before the parameters: `{ Users, Fail<String>, e } (String) -> User`.
- A pure function type that is itself a parameter of a function type prints
  `{} (a) -> b`, so a printed type never reads as implicitly polymorphic.
- A scheme puts its constraints first in the function's braces:
  `{ Show<a>, Users } (Array<a>) -> String`; a non-function scheme with
  constraints prints `{ Show<a> } T`.
- Records print `{ String id, String name }`, open `{ String id | r }`.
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
| variant `Some` | struct type `C_Some` |
| class `Show` | dictionary struct type `D_Show` (in the class's module) |
| instance `Show<Option<a>>` | `I_Std_Prelude_0Show_0Std_Prelude_0Option` (in the instance's module) |
| default method `show` of class `Show` | `M_Show_0show` (in the class's module) |
| local `x` with ID 3 | `x_3` |
| native `Std.Prelude.intAdd` | `rt.N_Std_Prelude_intAdd` (`types.NativeName`) |

`core.Escape` is injective, so distinct names never collide. Locals always
end in `_<id>` and start with a lower-case letter or `_`; top-level names
start with an upper-case prefix. The emitter may choose names of its own
only for temporaries, as `T_<n>`.

### Calling convention

- A function value of arity n is `func(*rt.Ctx, any, ..., any) any` with n
  value parameters. Every function takes the context.
- A top-level `Def` whose scheme type is a function type of n parameters is
  a function of arity n (`len(Params) == n`); this covers every `FuncDecl`
  (arity 0 included) and any constant whose type is a function type (the
  checker eta-expands it). Its dictionaries are extra leading parameters:
  `func V_f(ctx *rt.Ctx, d1, ..., dk, a1, ..., an any) any`. A call
  `Call{Fn: DictApp{Fn: Global f, Dicts}, Args}` is a direct Go call; a
  `DictApp` or `Global` used as a value becomes a closure of arity n.
- Any other `Def` is a constant (`Params == nil`). Constants have no
  requirements, hence no dictionaries, and must be pure
  (`check.CodeEffectfulTopLevel`), so they can be computed without a
  context; lazily initialised package state is recommended, to avoid Go
  initialisation cycles.
- `Global.Arity` and `Global.Dicts` repeat the referenced Def's shape so the
  emitter never needs another module's core.
- The defining std module's package exposes each native under its `V_`
  name, so importers treat natives like any value.
- `main` is `export { Go } main() -> Unit`: `V_main(ctx)`, called by
  `gen/main` through `rt.Main`.

### Dictionaries

- A dictionary is a Go struct value of type `D_<Class>`, passed as an
  ordinary `any` argument. Fields: the superclass dictionaries in the
  class's `Supers` order, then the methods in the class's `Methods` order.
  Each method field holds a function value, with the method's own
  constraint dictionaries as leading parameters. Class methods are always
  functions (a zero-parameter method has arity 0).
- Dictionary parameters come in the canonical constraint order of the
  scheme (`types.Scheme.Constraints`, sorted by class QName, then by printed
  type), for Defs, instances (`Instance.Context`) and methods; the order of
  the source requirement braces does not matter.
- An instance without context is a package-level dictionary `I_...`; with
  context it is a function `I_...(d1, ..., dk) D_<Class>`.
- An instance method the source omits is `MethodImpl{Default: true}`; the
  emitter fills it from the class's default Def `M_<Class>_0<method>`,
  passing the instance's own dictionary first.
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
  outer context (operation arms run where the match is written). The value
  of the clause is the value of the `Perform`.
- `Handle.ID` is unique within a module. `Abort{Handle: id}` occurs only
  lexically inside that handle's clauses; `rt.Abort` panics with the frame
  identity and `rt.Handle` recovers only its own frame's aborts.
- The checker's scoped-label rows match this lookup: a handler removes the
  innermost (first) matching label, which corresponds to the innermost
  frame.
- `Go` has no frames. `Fail` raised by a Go error result is a `Perform` of
  `Std.Prelude.Fail` op 0 with the Go error as argument, emitted by the
  `GoCall`. `State` is handled natively by `rt.N_Std_Prelude_runState`;
  `Test` by the root frame `rt.RunTests` installs.

### Go calls

The importer computes, for every parameter, result, variable, constant and
field, a `types.GoValue{Go, Kelp, Conv, Func, NilCheck}`; the emitter
writes exactly:

| `Conv` | Direction | Go code |
|---|---|---|
| `ConvNone` | either | `x` (result already a Kelp value; or `any` parameter) |
| `ConvAssert` | Kelp to Go | `x.(T)`, T the Go parameter type, interfaces included |
| `ConvIntToGo` | Kelp to Go | `int(x.(int64))` |
| `ConvIntFromGo` | Go to Kelp | `int64(r)` |
| `ConvWrapKelpFunc` | Kelp to Go | `func(p1 P1, ...) R { ... }` calling the Kelp function with the call site's context, converting parameters Go to Kelp and the result Kelp to Go per `Func` |
| `ConvWrapGoFunc` | Go to Kelp | `func(ctx *rt.Ctx, a1 any, ...) any { ... }` calling the Go func per `Func` |

- Method calls bind the receiver to a local of type `*Obj.Recv` first
  (`v := x.(T); v.M(...)`), so pointer methods on addressable values work.
- `GoFunc.Error`: if the error is non-nil, perform `fail(err)`; otherwise
  continue with the results. `NilCheck` results are checked right after the
  call (after the error check) with `rt.NilCheck`, naming `Obj.String()`.
- Several results become an `rt.Tuple`; none becomes `struct{}{}`.
- Go packages referenced only through types in conversions are imported by
  the emitter as needed, with names `G_x<n>`.
- Assignability (`Importer.AssignableTo`) is asked by the checker when the
  argument's Kelp type maps to a Go type (`goimport.GoTypeOf`) and the
  parameter is Go-typed; otherwise the checker unifies with `GoValue.Kelp`.
- A Go `func` type maps to `{ Go } (A) -> R`: a Kelp function passed there
  may perform `Go` and nothing else.

### Formatter

`syntax.Format` prints a module in one canonical layout; `kelp fmt` (driver)
rewrites files with it and `--check` lists files that would change. It is
idempotent, keeps every comment (`Module.Comments`, placed by span: a
comment on its own line stays before the next node, a trailing comment
stays at the end of its line), keeps at most one blank line where the
source had one or more between declarations or steps, and never changes the
parse tree (`Parse(Format(m))` equals `m` up to spans). Layout rules
(indentation of two spaces, one member per line once a member list does not
fit in 80 columns or contains a block, spaces inside requirement and record
braces) are the parser engineer's to fix and must be what `std/` and the
examples are written in. `nix flake check` runs `kelp fmt --check` over
`std/` and `examples/`.

### Prelude contract

`std/Std/Prelude.kelp` must declare, with these names: the effects `Go`,
`Fail<e> { fail(e error) -> a }`, `State<s> { get, put }`, `Test { assert,
assertEqual }`; `runState` (native) and `try`; the types `Option`,
`Result<e, a>` (`Err`, `Ok`) and `Ordering`; the classes `Eq` (`eq`,
`neq`), `Ord` requiring `Eq` (`compare`, `lt`, `le`, `gt`, `ge`), `Show`
(`show`), `Num` (`add`, `sub`, `mul`, `div`, `mod`, `negate`,
`fromInt(Int64) -> a`), `Append` (`append`), `Functor` (`map(value, fn)`),
`Applicative` (`pure`, `apply`), `Monad` (`bind(value, fn)`). Parameters are
data-first. Natives take and return only built-in types, tuples, records,
functions and Go types, so `rt` never has to build a value of a Kelp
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

### Testing

- Each package tests its own behaviour. Golden files live in the package's
  `testdata/` and are compared with `syntax.Dump`, `core.Dump`,
  `iface.Marshal` or emitted Go.
- `goimport.Fake` lets the checker and driver test Go imports without the go
  command.
- End-to-end tests (`tests/`) and the examples run in `nix flake check`
  offline; any Go dependency they need is vendored with a fixed-output hash
  the way `nix/go.nix` does for the compiler.
