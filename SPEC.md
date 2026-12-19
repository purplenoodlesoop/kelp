# Line: language and compiler specification (v0)

Line is a pure, strict, statically typed functional language that compiles to Go
source. "Line" and the `.ln` extension are working names. This document is the
contract for the first milestone, a vertical slice: parse, type-check, emit Go,
import a real Go package, run a small HTTP service.

Where this document is silent, `doc/architecture.md` and `doc/decisions.md`
decide; they also resolve the ambiguities found in this document so far.

## 1. Settled design

| Area | Decision |
|---|---|
| Evaluation | Strict. Laziness only through an explicit `Lazy<a>` type (not in v0) |
| Purity | All side effects appear in a function's effect row |
| Effects | Algebraic effects with effect rows. Handlers are tail-resumptive or abort; no captured continuations |
| Types | Hindley-Milner inference, algebraic data types, type classes, higher-kinded types, row-polymorphic records |
| Syntax | Braces and commas, newline-terminated steps, no semicolons |
| Type classes | Dictionary passing; specialization is opt-in and not in v0 |
| Modules | One file is one module. Exported values must have a type signature |
| Numbers | `Int` is 32-bit, `Int64` is 64-bit, `Float` is 64-bit |
| Strings | `String` is an abstract Unicode string, represented as the backend's native string |
| Go import | Automatic from Go type information, trusting (values assumed non-nil, checked at the call boundary) |
| Foreign data | Go values stay opaque; conversion is explicit |
| Concurrency | Structured concurrency as a built-in effect (after v0) |
| Compiler | Written in Go first, self-hosted later |
| Build | Nix-native, one derivation per module (after v0); no import-from-derivation |
| Tooling | Machine-readable diagnostics, property testing, cached pure tests |

## 2. Lexical structure

- Source is UTF-8. Comments: `// to end of line`.
- Lower-case identifiers (`[a-z_][A-Za-z0-9_]*`) name values, fields, type
  variables and effect operations. Upper-case identifiers
  (`[A-Z][A-Za-z0-9_]*`) name types, constructors, classes, effects and modules.
- Keywords: `import go as export type data effect class instance where let if
  else match handle abort return test assert
  deriving`.
- Literals: integers (`42`, typed by `Num` defaulting to `Int`), floats
  (`1.5`), strings (`"..."` with `\n \t \" \\ \u{...}` escapes), `True`,
  `False`, unit `()`.
- Operators, lowest to highest precedence: `|>` (left), `||`, `&&`,
  `== != < <= > >=` (non-associative), `++` (right), `+ -`, `* / %`, unary
  `- !`, then application, field access and calls.

### Newlines

A newline ends the current step or declaration unless:

- it is inside `(...)` or `[...]`;
- the line ends with a binary operator, `,`, `=`, `=>`, `->`, `!` or an
  opening bracket;
- the next line begins with `.` or `|>`.

A line that begins with `(`, `[` or `-` always starts a new step. Inside
`{...}` used as a record, match, handler or declaration body, items are
separated by commas and a trailing comma is allowed; newlines there are
insignificant.

## 3. Modules

A module is one file. Its name is its path under a source root with `/`
replaced by `.` and `.ln` removed: `Std/Map.ln` is `Std.Map`.

The file begins with zero or more imports, one per line, before any other
declaration. Nothing else can introduce a dependency. This form is rigid so
that a build system can find a module's imports with a line-based scan:

```
import Std.Map
import Std.Map as M
import Std.Option (Option, Some, None, map)
import go "net/http" as Http
```

`import A.B.C` makes the module available qualified by its last component
(`C.name`) or by the alias. A parenthesized list also brings those names into
scope unqualified. `import go "path" as Name` imports a Go package (section 9).

Only declarations marked `export` are visible to other modules. Exported
values need a signature; unexported ones may omit it and are inferred. A type,
data, effect or class is exported with `export` in front of its declaration;
exporting a data type exports its constructors. Instances are always exported.

`Std.Prelude` is imported implicitly, unqualified, by every module except
itself. This is the only implicit import and it never varies.

## 4. Declarations

```
// Type alias
type User = { id: String, name: String }
type Pair<a, b> = (a, b)

// Algebraic data type
data Option<a> { Some(a), None }

// Effect
effect Users {
  find: (String) -> Option<User>,
  save: (User) -> Unit,
}
effect Fail<e> { fail: (e) -> a }

// Type class, with an optional superclass list
class Functor<f> { map: ((a) -> b ! e, f<a>) -> f<b> ! e }
class Ord<a>: Eq<a> { compare: (a, a) -> Ordering }

// Instance, with an optional context
instance Functor<Option> {
  map(f, o) = match o { Some(x) => Some(f(x)), None => None }
}
instance Show<Option<a>> where Show<a> { show(o) = ... }

// Value: optional signature, then definition
export rename: (String, String) -> User ! {Users, Fail<String>}
rename(id, name) = { ... }

answer: Int
answer = 42

// Test
test "name" { ... }
```

Type variables in a signature are implicitly universally quantified (rank 1).
Class constraints follow the type after `where`:
`showAll: (Array<a>) -> String where Show<a>`.

Definitions in a module may refer to each other in any order and may be
mutually recursive.

## 5. Types

```
Type   ::= Name                       // Int, String, User
         | Name<Type, ...>            // Option<Int>
         | var                        // a
         | var<Type, ...>             // f<a>
         | (Type, Type, ...)          // tuple, two or more
         | ()                         // Unit, also written Unit
         | (Type, ...) -> Type        // pure function
         | (Type, ...) -> Type ! Row  // function with effects
         | { field: Type, ... }       // closed record
         | { field: Type, ... | var } // open record
Row    ::= { Effect, ... }            // closed row
         | { Effect, ... | var }      // open row
         | var                        // row variable alone
Effect ::= Name | Name<Type, ...>
```

- Built-in types: `Int`, `Int64`, `Float`, `String`, `Bool`, `Unit`,
  `Array<a>`, tuples, functions, records.
- Functions take an argument list and are not curried. `(a, b) -> c` and
  `(a) -> (b) -> c` are different types.
- A function type without `!` is pure: its effect row is empty and closed.
- Record rows have no duplicate labels. Effect rows use scoped labels:
  duplicates are allowed and `handle` removes the outermost matching one.
- Kinds are inferred. Type class parameters may have higher kinds.

## 6. Expressions

```
42   1.5   "text"   True   ()            // literals
x    Map.insert    Some                  // names, qualified names, constructors
f(a, b)                                  // call
(x, y) => x + y                          // lambda
{ let a = f(x)                           // block: steps, then a final expression
  g(a)
  a }
let (a, b) = pair                        // let with an irrefutable pattern
if c { a } else { b }                    // an expression; else is required unless the type is Unit
match e { Some(x) => x, None => 0 }      // pattern matching
{ id: "1", name }                        // record literal; `name` is short for `name: name`
{ ...user, name: "Ann" }                 // record update
user.name                                // field access
(a, b)   [1, 2, 3]                       // tuple, array
x |> f(y)                                // same as f(x, y)
handle action() { ... }                  // effect handler, section 7
```

- A block's value is its last expression. A step that is not last must have
  type `Unit`; anything else is the error "result discarded" (use
  `let _ = e` to discard on purpose).
- Patterns: `_`, variable, literal, constructor `C(p, ...)`, tuple, record
  `{ field: p, other }`. `match` must be exhaustive; non-exhaustive is an
  error that names a missing case.
- `{}` in expression position is the empty record; an empty block is not
  allowed.
- Operators are class methods: `+ - * / %` and unary `-` from `Num`,
  `== !=` from `Eq`, `< <= > >=` from `Ord`, `++` from `Append`. `&&`, `||`
  and `!` work on `Bool` only and `&&`/`||` short-circuit.
- An unannotated integer literal whose type is otherwise unconstrained
  defaults to `Int`; a float literal is always `Float`.
- Local `let` bindings are not generalized.

## 7. Effects and handlers

Calling an effect operation is an ordinary call: `find(id)`. It adds the
effect to the caller's row. Effect operations are in scope like functions of
the module that declares the effect.

```
handle action() {
  find(id) => Map.get(users, id),   // the clause's value is returned to the caller of find
  save(u)  => (),
  fail(e)  => abort Err(e),         // abandon the handled computation; handle evaluates to Err(e)
  return(x) => Ok(x),               // optional: transforms the normal result
}
```

- A `handle` must provide a clause for every operation of each effect it
  handles, and handles exactly the effects whose operations appear in it.
- A clause body runs in the scope and effect context where the `handle`
  expression is written, not where the operation was called.
- `abort e` is only valid inside a handler clause. The type of `e` is the
  type of the whole `handle` expression (after `return`, if present).
- Typing: if `action()` has type `a ! {E | r}` then the `handle` has type
  `b ! r` plus whatever the clause bodies perform, where `b` is `a` or the
  result type of `return`.
- There are no resumptions as values. A handler that needs state uses the
  `State<s>` effect, whose handler `runState` is implemented by the runtime.

Built-in effects:

| Effect | Meaning | Handler |
|---|---|---|
| `Go` | Any call into Go code | None; allowed in `main` and in tests (which then are not cached) |
| `Fail<e>` | Typed failure, declared in `Std.Prelude` | `try: (() -> a ! {Fail<e> \| r}) -> Result<e, a> ! r`, written in Line |
| `State<s>` | `get: () -> s`, `put: (s) -> Unit` | `runState: (s, () -> a ! {State<s> \| r}) -> (a, s) ! r`, native |

A program's entry point is `export main: () -> Unit ! {Go}` in the module
given to the compiler.

## 8. Type classes

- Single-parameter classes; the parameter may be higher-kinded.
- Superclasses, instance contexts, and default method definitions.
- Coherence: at most one instance per class and type constructor, and an
  instance must be declared in the module of its class or of its type's
  head constructor (no orphans).
- `Std.Prelude` declares at least `Eq`, `Ord`, `Show`, `Num`, `Append`,
  `Functor`, `Applicative`, `Monad`, with instances for the built-in types,
  `Option`, `Result` and `Array` where they make sense.
- `data T { ... } deriving (Eq, Show)` is desirable but may be left for
  after v0.

## 9. Go import

`import go "path" as Name` makes the package's exported functions, variables,
constants and types available as `Name.Member`. The compiler reads the
package's type information with `golang.org/x/tools/go/packages`; there are no
hand-written bindings.

Type mapping:

| Go | Line |
|---|---|
| `string`, `bool`, `float64` | `String`, `Bool`, `Float` |
| `int32`, `rune` | `Int` |
| `int`, `int64` | `Int64` |
| `error` | `Go.Error` (opaque) |
| named type `T` of package `P` | opaque type `P.T` |
| `*T` | `Go.Ptr<T>` |
| `[]byte` | `Go.Bytes` |
| `[]T`, `map[K]V` | `Go.Slice<T>`, `Go.Map<K, V>` (opaque) |
| `func(A) R` | `(A) -> R ! {Go}`; a Line function passed here is wrapped |
| `any` / `interface{}` | accepts any Line value of a primitive or Go type |
| other numeric types, channels, generics | unsupported in v0: the member is unavailable, with a diagnostic when used |

Rules:

- Every call into Go has the `Go` effect.
- A trailing `error` result is removed and the call gains `Fail<Go.Error>`:
  `func Open(name string) (*File, error)` becomes
  `(String) -> Go.Ptr<Os.File> ! {Go, Fail<Go.Error>}`.
- Several results become a tuple; no result becomes `Unit`.
- Variadic parameters accept zero or more extra arguments.
- Methods and struct fields are reached with `.`: `db.Ping()`, `req.Method`.
  They are resolved from the receiver's Go type. Reading a field has the `Go`
  effect.
- Whether a Go value may be passed where another Go type is expected (an
  interface, for instance) is decided by Go's own assignability rules.
- Trusting nil: a result of pointer, interface, slice, map or function type
  is assumed non-nil. The emitted code checks it immediately after the call
  (on the success path when there is an `error` result) and stops the program
  with a message naming the Go function if it is nil.
- `Std.Go` provides explicit conversions (`Go.sliceToArray`,
  `Go.arrayToSlice`, `Go.errorMessage`, `Go.bytesToString`, ...) as needed by
  the examples.

## 10. Compiler

Go module `line`, Go 1.23 or newer, standard library plus
`golang.org/x/tools`. No cgo.

```
cmd/line/            the CLI
internal/syntax/     tokens, lexer, AST, parser
internal/types/      type, kind, row and scheme representations; unification
internal/check/      name resolution, inference, classes, effects, exhaustiveness
internal/iface/      module interfaces: what a module exports, serializable
internal/core/       typed core IR after elaboration (dictionaries explicit)
internal/goimport/   Go package type information to Line types
internal/emit/       core IR to Go source
internal/diag/       diagnostics
internal/driver/     module graph, orchestration, build cache
rt/                  Go runtime support library, embedded and written next to emitted code
std/                 the Line standard library (Std/*.ln)
examples/            example programs
tests/               end-to-end tests: .ln inputs with expected output or diagnostics
```

### Separate compilation

A module is checked against the interfaces of its imports, never against
their source or ASTs. An interface (`internal/iface`) holds the exported
types, data constructors, effects, classes, instances and value signatures,
and is derived from the module's parse tree alone for everything with a
written signature. It serializes to a deterministic file so that a later
per-module build (`line compile-module`) can pass interfaces between
processes. Modules with no dependency between them are checked in parallel.

### Core IR

Elaboration produces a typed core where type class dictionaries are explicit
arguments, pattern matches are checked for exhaustiveness, operators are
resolved to method calls, and every call is marked as a Line call, an effect
operation, or a Go call (with the Go object it refers to).

### Emitted Go (v0 representation)

v0 favours a simple, obviously correct mapping. It is isolated in
`internal/emit` and `rt` so that it can be replaced by a typed, unboxed
representation once benchmarks exist.

- One Go package per module, under `<out>/gen/<Module/Path>/`. The runtime is
  written to `<out>/gen/rt/`. The output lives inside the project's own Go
  module, so the project's `go.mod` supplies third-party packages.
- Uniform representation: a Line value is a Go `any`. `Int` is `int32`,
  `Int64` is `int64`, `Float` is `float64`, `String` is `string`, `Bool` is
  `bool`, `Unit` is `struct{}{}`, `Array<a>` is `[]any` treated as immutable.
- A data type is one Go struct type per constructor; `match` is a type
  switch. Records and tuples use runtime types from `rt`.
- A function of arity n is `func(ctx *rt.Ctx, a1, ..., an any) any`. Every
  function takes the context.
- Effects: `rt.Ctx` is an immutable linked list of handler frames. `handle`
  calls the action with a context extended by one frame; an operation call
  looks up its effect's frame and calls the clause. `abort` unwinds to its
  `handle` frame with a Go panic carrying that frame's identity, recovered
  there.
- A dictionary is a Go struct value passed as an ordinary argument.
- Go calls convert arguments from and results to the uniform representation
  at the call site, including wrapping Line functions as Go functions.
- Emitted code is deterministic, passes `gofmt`, and carries `//line`
  directives pointing back at the `.ln` source.

### CLI

```
line check [--json] <file-or-dir>...     type-check only
line build [-o binary] <Main.ln>         emit Go and run `go build`
line run <Main.ln> [-- args]             build and run
line test [--json] <file-or-dir>...      run `test` blocks
line emit --out <dir> <Main.ln>          emit Go only
```

Source roots are the project directory (found by looking upward for
`go.mod`) and the embedded standard library.

### Diagnostics

Every diagnostic has a stable code (`E0001`...), a severity, a primary span
(file, start and end line and column), a message, optional notes and related
spans, and where possible a fix as text edits. `--json` prints one JSON
object per diagnostic per line, and nothing else, on stdout. The human format
is `file:line:col: error[E0001]: message`. The compiler reports all errors it
can find in one run rather than stopping at the first.

### Tests

`line test` compiles the tests of the given modules and runs them. A test
whose effect row is empty is pure; its result may be cached by the hash of
its module and transitive imports (the cache can come after v0, but purity
must already be computed and reported). `assert e` fails the test with the
source text and location of `e` when `e` is `False`; `assert a == b` also
shows both values when a `Show` instance exists.

## 11. Milestone 1: acceptance

1. `examples/hello/Main.ln` prints a line using a Go package.
2. `examples/users/` contains the `Users` effect example: `rename` and
   `create` as in the design discussion, an in-memory handler built on
   `State`, and tests that pass under `line test`, including a failing-path
   test through `try`.
3. `examples/http/Main.ln` serves HTTP with Go's `net/http`: a Line function
   registered as a handler, a JSON or plain-text response, and a third-party
   Go package (`github.com/google/uuid`) imported from the project's
   `go.mod`.
4. A type class with a higher-kinded parameter (`Functor`) is used at two
   instances in a test.
5. Type errors, an effect not handled, a non-exhaustive match and an unknown
   Go member each produce a diagnostic with a correct span, in both formats.
6. `nix flake check` builds the compiler and runs all Go tests and all
   end-to-end tests offline.
7. A measurement, written to `doc/measurements.md`: time for a cold
   `line build` and for a rebuild after a one-line edit of the `users`
   example, split into Line's own time and `go build`'s time.

## 12. After milestone 1

Per-module Nix derivations (imports read by Nix from the rigid header,
`line compile-module`, raw `derivation` calls with the compiler as builder),
structured concurrency, a typed unboxed representation, opt-in
specialization, the pure-test cache, property testing, the JavaScript
backend, self-hosting.
