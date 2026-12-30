# Kelp: language and compiler specification (v0)

Kelp is a pure, strict, statically typed functional language that compiles to Go
source. Source files end in `.kelp`. This document is the contract for the
language and its compiler. Section 12 is the plan that builds it in stages;
stage 0, the vertical slice (parse, type-check, emit Go, import a real Go
package, run a small HTTP service), is done, and section 11 is its acceptance.

Where this document is silent, `doc/architecture.md` and `doc/decisions.md`
decide; they also resolve the ambiguities found in this document so far.

Sections: 1 settled design, 2 lexical structure, 3 modules, 4 declarations,
5 types, 6 expressions and patterns, 7 effects and handlers, 8 type classes and
derivation, 9 Go import, 10 compiler, 11 stage 0 acceptance, 12 plan, 13 planned after stage 8,
14 limitations, 15 concurrency, 16 standard library, 17 tooling.

## 1. Settled design

| Area | Decision |
|---|---|
| Evaluation | Strict. Laziness only through an explicit `Lazy<a>` type |
| Purity | All side effects appear in a function's effect row |
| Effects | Algebraic effects with effect rows. Handlers are tail-resumptive or abort; no captured continuations |
| Types | Hindley-Milner inference, algebraic data types, type classes, higher-kinded types; a declared type is distinct, an anonymous record type is structural |
| Data | One form for every product: a list of fields in parentheses, named or unnamed, with or without a type name in front (section 4, "Products") |
| Syntax | C-family surface: braces, commas between members, newline-separated steps, type before name, result type first, data in parentheses, requirements in brackets before the parameters, no semicolons or colons |
| Type classes | Specialized to the types that code is used with, also those of other modules; dictionaries where a type is not known when compiling |
| Modules | One file is one module. Every top-level function states its types. A name that begins with `_` is private to its module; every other top-level name is visible |
| Numbers | `Int` is 64-bit, `Int32` is 32-bit, `Float` is 64-bit |
| Strings | `String` is an abstract Unicode string, represented as the backend's native string |
| Go import | Automatic from Go type information, trusting (values assumed non-nil, checked at the call boundary) |
| Foreign data | Go named types are opaque; conversions between Kelp and Go collections copy |
| Concurrency | Green threads in scopes, immutable data, one atomic `State`, channels; no locks |
| One way | A thing is written in one way. A value's own functions and the methods of its classes are called after a dot, `users.map(f)`. Any other function is called through its module, a method through its class, an operation through its effect |
| Compiler | Written in Go first, self-hosted later |
| Build | Nix-native, one derivation per module; no import-from-derivation |
| Tooling | Machine-readable diagnostics, property testing, a Nix check for each pure test |

## 2. Lexical structure

- Source is UTF-8. Comments: `// to end of line`.
- Documentation comments: `///` lines directly before a declaration or member
  belong to it and are available to tooling. They are allowed on every
  declaration and member, are written in Markdown, and have no blank line
  before the item; at the top of a file they document the module. Variants,
  fields and parameters count as members. A `///` that documents nothing is an
  error.
- Lower-case identifiers (`_*[a-z][A-Za-z0-9_]*`) name values, fields, type
  variables and effect operations. Upper-case identifiers
  (`_*[A-Z][A-Za-z0-9_]*`) name types, variants, classes, effects and modules.
  A name may begin with underscores, which make a top-level name private
  (section 3); the first letter after the underscores decides whether it is a
  lower-case or an upper-case name, so `_helper` is a value and `_Row` a type.
  A name needs a letter: `_1` and `__` are not names. `_` on its own is not a
  name either: it is the wildcard of patterns and of a discarding
  binding. Record labels may start with a
  letter of either case, so Go's exported field names can be written; a label
  is recognised by its position.
- Reserved keywords (13): `import as export opaque type effect class instance
  fn match if else abort`. `export` appears only in the re-export form
  `export import M (names)` (section 3). `go` and `js` are keywords only
  directly after `import`.
- `with` is no keyword: it has a meaning only at the beginning of a step (section 6,
  "`with`").
- There is no `let`, `where`, `handle`, `return`, `test`, `assert`, `data` or
  `deriving` keyword, no semicolon and no colon.
- Operators, lowest to highest precedence: `||`, `&&`,
  `== != < <= > >=` (non-associative), `++` (right), `+ -`, `* / %`, unary
  `- !`, then calls and field access.
- Nesting deeper than 1,000 levels is an error.

### Literals

- Integers: `42`, `1_000_000`, `0xFF`, `0b1010`, typed by `Num`, and `Int`
  where nothing says the type (section 6). Underscores only between digits;
  `0x`, `0b` and `0o` in lower case. A decimal number has no leading zero, nor
  has an exponent: `007` and `1e09` are errors.
- Floats: `1.5`, `1.5e9`; exponents as `1e9` and `1.5e-9`, not `1E9` or
  `1e+9`; `.5` and `5.` are not numbers.
- `-5` is one literal, in expressions and in patterns.
- There are no suffixes: a literal takes the type expected of it, so
  `Float32 x = 1.5`. A literal too large for its type is an error (section 6,
  "Numbers").
- Characters: `'a'`. A character is one Unicode scalar value; `'ab'` is an
  error.
- Escapes in strings and characters: `\n \t \r \0 \" \' \\ \$ \u{...}`.
- Strings: `"..."`, with interpolation `"hello ${name}"`, which uses `Show`.
  Interpolation takes any expression inside `${...}`, has no format
  specifiers, is not allowed in patterns, and inserts a `String` as it is,
  without quotes, also where its type is worked out only from later code. A
  value whose type is a type variable always goes through
  `Show`, so a `String` passed to a generic function appears in quotes.
- Multi-line strings: `"""..."""`. The text starts on the line after the
  opening quotes, and the closing quotes are on a line of their own. The line
  breaks after the opening quotes and before the closing ones are not part of
  the string, and indentation is stripped relative to the closing quotes.
- `True`, `False`, unit `()`.

### Braces, commas and newlines

- Members are separated by commas: fields,
  effect operations, class methods, instance methods, match arms,
  requirements, arguments. Newlines between members are insignificant. A
  trailing comma is accepted and removed by `kelp fmt`, whose canonical form
  has none.
- Steps of a block are separated by newlines. A newline ends a step unless it
  is inside `(...)` or `[...]`, the line ends with `(`, `[` or `{`, the line
  ends with a binary operator, `,`, `=` or `->`, or the next line begins with
  `.` or `|`. A line ending in `>` does not continue. A line that begins
  with `(`, `[` or `-` starts a new step, unless the line before it ends in a
  way that continues: the previous line's ending takes precedence, so `x =`
  followed by `(a, b)` is one step.
- A top-level line that is not an import or a keyword declaration (`type`,
  `opaque type`, `effect`, `class`, `instance`) begins a function or a
  constant, and so begins with a type (the result type, or a constant's type)
  or with the function's name. After the name, `[` begins requirements, `(`
  the parameters and `=` a constant's value. Writing `()` as
  a result type is an error, since a function that returns nothing omits it.
- A parameter's name is on the same line as its type. `_` stands for the name of
  one that is not used, any number of times: `answer(Call _, Request request)`,
  and `toJson(value, _)` in an instance. An import does not
  wrap onto a second line. `else` is on the same line as the closing brace
  before it.
- Braces hold code and members only: a block, the arms of a `match`, or the
  members of an `effect`, `class` or `instance`. In expression position
  braces are a block, except after `match e`, and a block must end with an
  expression.
- Brackets hold an array, in an expression or a pattern, or a list of
  requirements: in a declaration after the name, in a function type before
  its parameters, as the right side of a requirement alias, and as a type
  argument that stands for effects (section 5). An empty
  list of requirements is an error; leave the brackets out. Only as a type
  argument is it written, `Route<[]>`, where it says "no effects". There is no
  index syntax, so the two never meet.

## 3. Modules

A module is one file. Its name is its path under a source root with `/`
replaced by `.` and `.kelp` removed: `Std/Map.kelp` is `Std.Map`. Source roots
are the project directory (found by looking upward for `go.mod`), the
embedded standard library, and the official wrapper libraries of `lib/`,
which ship with the compiler as a source root next to the standard library
(section 17).

The file begins with zero or more imports, each beginning a line, before any other
declaration. Nothing else can introduce a dependency. This form is rigid so
that a build system can find a module's imports with a line-based scan:

```
import Std.Map
import Std.Map as M
import Std.Map (Map)
import Std.Map as M (Map)
import go "net/http" as Http
import js "preact" as Preact
```

The list of names, and nothing else of an import, may go on over further lines, which are
indented; `kelp fmt` writes one name per line where the list does not fit on one.

`import A.B.C` makes the module available qualified by its last component
(`C.name`) or by the alias. A parenthesized list also brings types, classes
and effects into scope by their own names; a type brings its variants, a
class its methods and an effect its operations. Functions and constants
cannot be listed: they are called after a dot, or written with their module, `Map.fromArray`.
The functions of the prelude and of the module itself are the only ones
written bare. There is no way to import everything or to hide names. `export
import M (names)` re-exports any visible names of `M`, functions included,
and cannot rename the module. An empty list is an error, and so is an import of a Kelp module
that the file makes no use of. What a list brings counts as use, a variant of a listed type or a
method of a listed class after a dot, and so does being what brings an instance for a Go type. A
Go package may be imported only for what it does by that.
`import go "path" as Name` imports a Go package (section 9);
`import js` is reserved for the JavaScript backend.

A module may share its name with a type, class or effect it declares, so
`UsersRepository.find` may be an operation of the effect or a function of the
module; declaring both under one name is an error.

Name lookup: this module, then explicitly imported names, then the prelude. A
hidden prelude name is reachable as `Prelude.name`.

A top-level name that begins with `_` is private to its module; every other
top-level name is visible to other modules. Declarations carry no `export`;
the keyword appears only in the re-export form above. A visible type makes
its variants and fields visible, except for an opaque type (section 4). The underscore
applies to top-level names only: a leading `_` on a field, variant, effect
operation or method does not make it private. Instances are always visible;
an instance for a private type is usable only where the type is. A visible
declaration (function, constant, type, effect or class) that mentions a
private type, effect or class is an error.

`Std.Prelude` is imported implicitly, unqualified, by every module except
itself. This is the only implicit import and it never varies. The modules of the built-in types,
such as `Std.String` and `Std.Array`, belong to what every module outside the standard library
depends on, since a value has the functions of its type without an import, and so does `Std.Go`
to a module that imports a Go package; their names are in scope only when they are imported.

A program's entry point is `main` in the module given to the compiler:
`main[Go, Async]()`. It takes no parameters, returns nothing (its type is
`fn()`), and may require `Go`, `Async`, both or neither. The
entry-point signature is checked only for the entry module. A library that Go
calls begins at `library` instead (section 9, "Kelp called from Go"). `Process.arguments()` and `Process.exit(code)` give
the program's arguments and exit status.

## 4. Declarations

Names are declared type first: `Type name`. A parameter is `Type` or
`Type name`; the name is required where there is a body and optional where
there is none (variants, effect operations, class methods).

A function declaration is, in order: an optional result type, the name,
optional requirements in brackets, the parameters, the body. A function that
returns nothing (its result is `()`) has no result type written. The same
order applies to effect operations, class methods and natives. Instance
methods stay untyped. Constants are `Type name = value`. A declaration has no
trailing `-> Type`; `->` belongs to lambdas and match arms only.

```
// A type with one product: named fields, or a single unnamed one
type User(String id, String name)
type Email(String)

// A type with several variants, each a product
type Option<a> = None | Some(a)

type Shape =
  | Circle(Float radius)
  | Rect(Float width, Float height)
  | Polygon(Array<(Float x, Float y)> corners, Bool closed)

// Aliases: another name for the same type
type UserId = String
type Point = (Int x, Int y)

// Constant
Int answer = 42

// Effect
effect UsersRepository {
  Option<User> find(String id),
  save(User)
}

// Function: result, name, requirements, parameters, body
User rename[UsersRepository, Fail<String>](String id, String name) {
  user = match UsersRepository.find(id) {
    Some(u) -> u,
    None -> fail("not found")
  }
  updated = User(...user, name)
  UsersRepository.save(updated)
  updated
}

// Pure function, generic over `a`
Option<a> first(Array<a> items) {
  items.get(0)
}

// Class and instance
class Functor<f> {
  f<b> map[r](f<a> value, b fn[r](a) change)
}

class Ord<a>[Eq<a>] {
  Ordering compare(a left, a right)
}

instance Functor<Option> {
  map(value, change) {
    match value {
      Some(x) -> Some(change(x)),
      None -> None
    }
  }
}

instance Show<Option<a>>[Show<a>] {
  show(value) { ... }
}
```

- A type is declared from products and has no braces. With one variant, the
  variant has the type's name and its fields follow directly: `type
  User(String id, String name)`, `type Email(String)`. With several, they
  follow `=` and are separated by `|`: `type Plan = Free | Paid(Int seats)`.
- A variant without fields is written without parentheses, `None`; a type
  with one variant and no fields is its name alone, `type Stop`, whose only
  value is `Stop`.
- `|` is what makes `=` declare variants. Without it, `type UserId = String`
  is an alias, another name for the same type. A single variant after `=`,
  `type Token = Raw(String)`, is an error whose fix is `type Token(String)`.
- When the variants do not fit on one line, each goes on its own line and
  begins with `|`, the first included. `kelp fmt` writes the leading `|` only
  in that layout, and joins variants that fit on one line.
- Two types in one module cannot share a variant name, and the name of a type
  with one variant counts as one.
- Requirements: the brackets after the name of a function, class or instance
  list what it needs from its context, effects and class constraints
  together, in any order: `[UsersRepository, Show<a>]`. In a function they
  come right before the parameters, as in a function type (section 5). No
  brackets means none: the function is pure and unconstrained. The compiler
  knows which names are effects and which are classes. On a class,
  requirements are its superclasses, `class Ord<a>[Eq<a>]`; on an instance,
  its context, `instance Show<Option<a>>[Show<a>]`. The brackets never declare
  type parameters: type variables are not declared at all.
- Every top-level function states its parameter types and its result type,
  which is not written when the function returns nothing; they are not
  inferred. With a class constraint: `String describe[Show<a>](a value)`.
  Lower-case type names are type variables, implicitly universally
  quantified (rank 1).
- An effect operation may have its own type variables. It has no requirements
  of its own.
- A class method is called after a dot, `items.map(change)`, or through its class,
  `Functor.map(items, change)` (section 6, "Calls with a dot"). An operator is the only
  other way to reach one. A module does not define a second copy of a method its
  type has through an instance, so there is no `Array.map`.
- A class method may have a body, which is its default. Instance methods are
  written without types, with a block body.
- A function or constant declared without a body is a native, allowed only
  in the standard library.
- Data comes first: a function's primary subject is its first parameter, so
  that `x.f(y)` reads naturally.
- Top-level declarations may refer to each other in any order and may be
  mutually recursive. Constants may not depend on each other in a cycle.
  Constants are evaluated once, on first use.

### Products

A product is a list of fields in parentheses. There is one form for all of
them, used to write the type, to build a value and to match one:

| | Without a type name | With a type name |
|---|---|---|
| Unnamed fields | `("1", 42)` | `Email("a@b.c")` |
| Named fields | `(id = "1", age = 42)` | `User(id = "1", age = 42)` |

- The fields of a product are all named or all unnamed; mixing is an error.
- A declared type or variant may leave its field unnamed only when it has
  exactly one: `type Email(String)`, `Some(a)`. With two or more, every field
  is named, `Cons(a head, List<a> tail)`, so values of a declared type cannot
  be swapped by position. Only a tuple has several unnamed fields.
- Without a type name a product is anonymous: with unnamed fields it is a
  tuple, with named fields an anonymous record, and `()` is the empty
  product. One unnamed field in parentheses is grouping, not a product;
  `(id = "1")` is a record with one field.
- With a name in front it is a value of the declared type. Declared types are
  distinct: `User` and `Project` are different types even with the same
  fields, and each may have its own instances. Anonymous types are
  structural: two with the same fields are the same type, whatever order
  named fields are written in. There are no open record types: a record type
  always lists all its fields.
- A product always has the type it is written with: `User(...)` is a `User`
  and `(...)` is anonymous. No product takes its type from what is expected
  of it.
- Named fields go by name and unnamed fields by position. Building and
  matching are described in section 6 ("Building, updating and matching").
- A function's parameter list has the same look but is not a value: `f(a, b)`
  passes two arguments and `f((a, b))` passes one tuple.

Nothing converts on its own. A declared type and an anonymous one with the
same fields are different types, and `...` turns one into the other:
`User(...plain)` and `(...user)`. A type error caused by a missing conversion
offers it as a fix, or the constructor form when a record is written out.

Further rules:

- A declared type may refer to itself wherever a finite value is possible,
  through an `Array`, an `Option` or any type with a variant that ends the
  recursion; a type whose only variant directly holds the type itself is an
  error. An anonymous type cannot refer to itself.
- A declared type prints, compares and derives in the order its fields are
  declared; an anonymous record in order of field name.
- External names: a named field may state an external name, `type User(String
  id as "user_id", String name)`, and so may each of several variants, `type Risk =
  Low as "low" | High as "high"`, after its fields if it has any. Derived instances
  use them (section 8).
  Only a declared type may state external names; the only variant of a type has none,
  since its name does not appear outside. Within one product, two
  fields may not have the same external name, nor may an external name equal
  the own name of another field that has none; the same holds for the variants of a type. A field cannot be named like
  a keyword; name it otherwise and give its external name, `String kind as
  "type"`.

### Opaque types and aliases

- `opaque type Email(String)` makes the type visible without its variants and
  fields, so only the declaring module can build it, match it or read its
  fields. `opaque` is written only as `opaque type`, before either form of
  declaration, `opaque type Token = Session(String) | Key(String)`. `opaque` may be combined with a private name, `opaque type
  _Email(String)`; the combination is redundant, since a private type is not
  visible at all. Nothing is derived for an opaque type unless its module asks
  for it, `instance Eq<Email>` (section 8, "Opting out"). The fields of an opaque
  type may mention a private type,
  `opaque type Token(_Secret value)`, since they are not visible either.
- An alias may name a set of requirements, `type App = [UsersRepository,
  Fail<String>]`, and be used inside requirement brackets:
  `[App, Show<a>]`. A requirement alias holds effects only and may take type parameters.

## 5. Types

```
Type   ::= Name                       // Int, String, User
         | Name<Arg, ...>             // Option<Int>, Route<[Go]>
         | var                        // a
         | var<Arg, ...>              // f<a>
         | ()                         // the empty product, the unit type
         | (Type, Type, ...)          // tuple, two or more
         | (Type name, ...)           // anonymous record, one or more
         | (Type)                     // grouping
         | Type fn(Type, ...)         // function
         | Type fn[Req, ...](Type, ...)       // function with requirements
         | fn(Type, ...)   | fn[Req, ...](Type, ...)   // returning nothing
Arg    ::= Type | [Req, ...] | []     // the brackets where a parameter stands for effects
Req    ::= Name | Name<Arg, ...> | var
```

- Built-in types: `Int` (64-bit), `Int32`, `Float`, `String`, `Bool`, `()`,
  `Array<a>`, tuples, functions, records. `()` is both the unit type and its
  only value; there is no name `Unit`. Where a type must be written it is
  `()`: `Array<()>`; a declaration or function type that returns nothing omits
  it (section 4). `Never` is a built-in type with no
  values.
- Numeric and character types: `Int8`, `Int16`, `UInt8` (also `Byte`),
  `UInt16`, `UInt32`, `UInt64`, `Float32` and `Char`, alongside `Int`,
  `Int32` and `Float`, with no implicit conversions between them.
- A function type is the function's declaration with `fn` in place of the
  name: `User rename[UsersRepository](String id)` has the type `User
  fn[UsersRepository](String)`, and a function that returns nothing `fn(User)`.
  As a parameter it is a type like any other, followed by a name: `b fn[r](a)
  change`. A function that returns a function reads the same way, `Int fn(Int)
  adder(Int n)`.
- Functions take an argument list and are not curried. A function type's
  parameters have no names, so a function on one anonymous record is written
  with the record's own parentheses: `Int fn((Int x, Int y))`.
- Effects of a function type: without requirements it is pure, wherever it is
  written, as for a declaration. `b fn[UsersRepository](a)` may perform that
  effect. A lower-case name in the brackets is an effect row variable: a
  function that performs whatever its argument performs names one in both
  places, `f<b> map[r](f<a> value, b fn[r](a) change)`. A function may be
  given where one with more requirements is expected, so a pure one fits
  everywhere and `fn[Go]` fits `fn[Go, Async]`; this holds for function types
  nested in parameters and results too. In an array, and as the branches of an
  `if` or a `match`, functions that need different effects stand together in any
  order, and the type has the effects of all. A function type's brackets
  list effects and a row variable, not class constraints. What a row variable
  stands for belongs to the caller, whatever the effects are called (section 7,
  "Handlers and row variables").
- A type parameter may stand for effects, as `r` does in `type Route<r>(String
  path, String fn[Go, r](String) answer)`. Its argument is a list of
  requirements, `Route<[UsersRepository, Fail<String>]>`, a requirement alias,
  `Route<App>`, a row variable, `Route<r>`, or `Route<[]>` for none. The list
  holds effects and a row variable, not class constraints. A type where effects
  are expected, `Route<Int>`, and effects where a type is, `Option<[Go]>`, are
  errors.
- A record has no duplicate labels. Effect rows use scoped labels: duplicates are allowed and a handler removes the innermost matching one
  (section 7, "Several effects of one name"). `Go` and `Async` are the
  exception: no program handles them, so needing one twice is needing it once.
  `a withLogging[Go, r](a fn[r]() action)` therefore accepts an action that
  itself requires `Go`, and its caller requires `Go` once.
- A handler such as `try` removes an effect, so it states its rows in full:
  the parameter's row names the handled effect and a row variable, and the
  function requires only that variable.
- Kinds are inferred. Class parameters may have higher kinds.

## 6. Expressions and patterns

```
42   1.5   "text"   True   ()            // literals
x    Map.insert    Some                  // names, qualified names, variants
f(a, b)                                  // call
(x, y) -> x + y                          // lambda; parameter types are optional: (Int x) -> x + 1
{ a = f(x)                               // block: steps, then a final expression
  g(a)
  a }
user = UsersRepository.find(id)          // binding; an effect operation
User admin = User(id = "1", name = "Ann")  // binding with a stated type
(left, right) = pair                     // binding with an irrefutable pattern
((left, right)) -> left + right          // the same in a lambda, which gets one tuple here
User(id, name) = user                    // matching a declared type; Email(text) = email
if c { a } else { b }                    // else is required unless the type is ()
match e { Some(x) -> x, None -> 0 }      // pattern matching, section 7 for effects
User(id = "1", name)                     // building: named fields by name; `name` is short for `name = name`
User(...user, name = "Anna")             // updating: the rest comes from `user`
Some(42)   Email("a@b.c")                // unnamed fields by position
(id = "1", name = "Ann")                 // anonymous record
user.name                                // field access
users.map(f)                             // same as Functor.map(users, f): "Calls with a dot"
(a, b)   [1, 2, 3]                       // tuple, array
```

### Bindings, blocks and functions

- There is no mutation. `name = e` introduces a new name; binding a name that
  is already bound locally is an error. A local may shadow a top-level or
  imported name.
- A block's value is its last expression. A step that is not last and is not
  a binding must have type `()`; anything else is the error "result
  discarded". `_ = e` discards a value on purpose. A block may end with it and
  then gives nothing: `(stream) -> { _ = try(() -> stream.Close()) }`. It may not
  end with any other binding, since nothing could use the name.
- A function that acts and also returns something that most callers do not need
  has a form that returns nothing: `channel.send` beside `channel.offer`, `Task.start`
  beside `Task.spawn`. What a call without effects returns is all that it does, so
  dropping that is an error, with `_ =` too. `Debug.log` is the one exception.
- Local bindings are not generalized.
- Lambda parameters are all typed or all untyped, and a lambda has no result
  annotation. Typed lambda parameters, `(Int x) -> x + 1`, and typed
  bindings, `User admin = ...`, write the type first. A lambda's body extends as far right as possible.
- A lambda has an arrow and is not written `(x) { ... }`, since a brace after parentheses means
  something else already: `f(x) { ... }` defines a function, and in `match (a, b) { ... }` and
  `if (a) { ... }` the parentheses hold a value. The arrow says at once that names are bound, the body
  needs no braces, and it reads as in `match`, where what is on the left becomes what is on the right.
- A lambda's parameter may be a pattern that always matches, as in a binding:
  `((name, count)) -> ...` takes a tuple apart, `(User(id, ...)) -> ...` a type
  with one variant. `(a, b) -> ...` has two parameters, `((a, b)) -> ...` one.
  A typed parameter is a name: `((String, Int) entry) -> ...`. Functions with a
  name of their own take names only.
- A local function may call itself by name: only a lambda bound to a name may
  call itself.
- There is no partial application, no composition operator and no operator
  sections; a lambda does all three, `(x) -> add(x, 1)`.
- `if` chains with `else if`.
- Evaluation is left to right: arguments, operands, the fields of a
  product as written, and array elements.
- Tail calls, to the function itself or among mutually recursive functions,
  never grow the stack when the function called is known at compile time.
  Other recursion, tail calls through a function value or a class constraint
  included, is bounded by Go's stack.
- `unreachable(message)` crashes (section 15) and has any type.

### Calls with a dot

`x.f(y)` calls `x`'s `f` and means `f(x, y)`. It is checked and compiled as that call: with
the same types and effects, trailing `with` and cost. `x` is evaluated first, then the arguments.

```
users.filter(isActive).map((user) -> user.email.toLower())
Functor.map(Array.filter(users, isActive), (user) -> String.toLower(user.email))   // the same
```

`f` is one of these:

- a function of the module that declares the type of `x`, which takes `x` first. Its first
  parameter has that type, or is a type variable whose classes the type has. The functions of a
  built-in type are those of the module with its name, `Std.String` for `String`;
- a method that takes a value of its class's type first, when the type of `x` has an instance. The
  class is one that can be written here without a module (of the prelude, of this module, or in
  the list of an import), or one of the module that declares the type;
- a field of `x` that holds a function.

Rules:

- When more than one fits, it is an error that names them. Nothing is preferred. The call is
  then written out, `Shop.price(item)`, `Priced.price(item)`, or `(item.price)()` for a field.
- Without parentheses after it, `x.f` is a field, and so it is in `(x.f)(y)`.
- The type of `x` has to be known where the call stands. It may be found out later in the
  function, as for the method of a Go value. Of a type that is not known at all, the error says
  where to write it.
- No import is needed for it: whoever has the value can call its functions. A private function
  can be called in its own module only. Within the standard library, a module imports those of
  the built-in types that it uses.
- When the type of `x` is a type variable, `f` is a method of a class that its constraints name,
  or of a superclass.
- An alias has the functions of the type that it stands for. A tuple, an anonymous record and a
  function are declared by no module: they have the methods of classes, and a record its fields.
- `x` may be a literal, `"a b".split(" ")`, `5.abs()`. A name with a capital before a dot is a module,
  an effect or a class, so a variant without fields has parentheses, `(None).getOr(1)`. So has a
  negative number, since `-5.abs()` could be `(-5).abs()` or `-(5.abs())`; without them it is an error.
- A function that takes the value elsewhere than first, or that belongs to another module than the
  type, is called as ever: `String.join(parts, ", ")`, `Map.fromArray(pairs)`.

### `with`

A function that sets something up, runs an action and cleans up or handles its
effects takes the action last. A step `with f(x)` gives it the rest of the block:

```
with Log.run(LogInfo)
with folder = File.temporary()
File.write("${folder}/notes.md", text)
```

is

```
Log.run(LogInfo, () -> File.temporary((folder) -> { File.write("${folder}/notes.md", text) }))
```

- The parser writes it out. Types, effects, cancellation and speed are those of the
  nested form, and the value of the block is what `f` returns.
- `with name = f(x)` binds what `f` gives its action. A type may stand before the name,
  a pattern that always matches in its place, and `_` for a value that is not
  needed. An action with two parameters or more is written as a lambda.
- After `with` or its `=` stands a call. `with File.temporary()` keeps its parentheses,
  also without other arguments.
- `with` is a step, so a lambda, an arm or a branch that begins with it has braces:
  `(request) -> {`, and the `with` on the next line.
- Something has to follow it in the block.
- What follows is inside the function, so `abort` cannot stand there, as in any lambda.
- Two functions of the prelude end a block early, as `return` does elsewhere: `with require(holds, ()
  -> other)` goes on when the condition holds, and `with value = option.orEnd(() -> other)` when there
  is a value; otherwise the block has the other value. They end the block that they stand in and
  no other. They are compiled as the nested `if` and `match` they stand for, so a function that calls
  itself below such a step is a loop.
- `with` is no keyword. It is read so only where a step begins and a name, a pattern or a
  type follows it on the line; a function `with(x)` and a value `with` stay possible. Only a
  typed binding cannot begin with a type variable called `with`.

It is for what lasts to the end of the block. An action that ends before, one that is run
for each item or again and again, and a short one on the same line stay lambdas. `kelp
fmt` keeps either form as it is written.

### Building, updating and matching

One form is used in both directions, and the type's declaration decides how
fields are given:

- **Unnamed fields** go by position: `Some(42)` builds, `Some(x)` matches,
  and so do tuples.
- **Named fields** go by name, in any order: `Rect(width = 2.0, height =
  1.0)` builds, `Rect(width = w, height = h)` matches. A bare name stands for
  the field of that name, so `User(id, name)` means `User(id = id, name =
  name)` when building and when matching. Any other expression or pattern
  without a name is an error, so `Rect(height, width)` cannot swap two values
  and `Circle(r)` is an error naming the field `radius`.
- An anonymous product has no declaration to look at, so there a field is
  named only when its name is written: `(id, name)` is a tuple, and the record
  is `(id = id, name = name)`.
- **`...` stands for the rest.** When building, `...value` comes first and
  supplies every field not given: `User(...user, name = "Anna")`. When
  matching, a plain `...` comes last and skips every field not mentioned:
  `User(id, ...)`, `Circle(...)`, and in a tuple `(first, ...)`. Leaving out a field without `...` is an
  error in both directions.

Rules for `...value` when building:

- The value is an anonymous record, or of a type with one variant whose
  fields are named. Its fields are taken by name. A Go struct held by value
  is updated the same way, `P.T(...value, Field = x)` (section 9).
- Building a declared type, every field of the value must be a field of that
  type, and the fields it lacks must be given. So `User(...plain)` turns an
  anonymous record into a `User`, and `Admin(...user, level = 3)` builds one
  type from another.
- Building an anonymous record, fields may be added, `(...user, age = 30)`,
  and fields cannot be removed.

Further rules:

- An anonymous record pattern matches anonymous records only; a declared type
  is matched with its name.
- A constructor with an unnamed field is also a function, `items.map(Some)`. One with named fields is not, because its fields go by name; write
  `(id, name) -> User(id, name)`.
- Ordinary functions have no named arguments; naming is for the fields of a
  product only.
- `value.field` reads a named field of an anonymous record or of a type with
  one variant.

### Operators

- Operators are class methods: `+ - * /` and unary `-` from `Num`, `%` from
  `Integral`, `== !=` from `Eq`, `< <= > >=` from `Ord`, `++` from `Append`.
  `&&`, `||` and `!` work on `Bool` only and `&&`/`||` short-circuit.
- Bitwise operations are functions in `Bits` (`Bits.and`, `Bits.shiftLeft`),
  not operators.

### Numbers

- Numeric classes: `Num` has `+ - * /`, negation, literals, `abs` and
  `sign`; `Integral` adds `%`; `Fractional` holds what only floats have;
  `Bounded` gives a type's minimum and maximum.
- An integer literal whose type nothing says is an `Int`, and a float literal a
  `Float`, whatever classes the type needs. Where `Int` has no instance of one
  of them, that is the error.
- A literal too large for its type is a compile error when the type is
  known, and crashes (section 15) when the type is only known at run time.
  The same holds for an explicit `fromInt`; the conversions that return
  `Option` are the safe way to narrow.
- Numeric conversions are explicit functions named for the target type:
  `Int.fromInt32(x)`, `Float.fromInt(x)`. Widening always succeeds, and
  every type has it for each smaller type that always fits, `UInt32.fromUInt16(x)`;
  narrowing and `x.truncate()` return an `Option`.
- Integer arithmetic wraps on overflow. Integer division truncates toward
  zero and its corner cases wrap, as in Go. Division by zero with `/` or `%`
  crashes (section 15) with a message and location. `Int.divide` and
  `Int.remainder` return an `Option`, which is `None` only for a zero
  divisor; every integer type has both.
- Float arithmetic follows IEEE 754: dividing by zero gives an infinity or
  NaN, `==` and `<` are false for NaN, and `compare` sorts NaN last. `Float`
  has no `Hash` instance.
- `show` on a float gives the shortest text that reads back as the same
  number, or `NaN` or `Infinity`; `Float.nan` and `Float.infinity` are
  constants.

### Patterns and match

- Patterns: `_`, variable, literal, variant `C(p, ...)`, tuple `(p, q)`,
  anonymous record `(field = p)`.
- Fields are matched as they are built: named ones by name, unnamed ones by
  position, and `...` for the rest ("Building, updating and matching" above).
- Further patterns: `pattern as name` binds the whole value, and alternatives
  under it need parentheses, `(A | B) as x`; `[]`, `[a, b]`,
  `[first, ...rest]` and `[first, ...]` match arrays, and the one `...` may stand anywhere:
  `[...rest, last]`, `[first, ..., last]`; any array is `_`, not
  `[...]`. Strings match only as literals. Float
  literals are not allowed in patterns.
- Match arms are `pattern -> expression`. The catch-all arm is written with
  `else`: `else -> e`, or `else name -> e` to name the value. A bare variable
  or `_` is not allowed as a whole arm. `match` must be exhaustive;
  non-exhaustive is an error that names a missing case. A case that would need
  a value of `Never` cannot happen and needs no arm, so a `Result<Never, a>`
  is matched by `Ok(value)` alone. That is also what `try` gives when nothing in
  its action can fail and nothing else says the type of the error. An unreachable match
  arm is an error.
- A match arm may have a guard, `Some(x) if x > 0 -> e`, and may list
  alternatives that bind the same names, `Circle(...) | Rect(...) -> e`. A
  guarded arm does not count towards exhaustiveness. Guards are allowed on
  pattern arms only and must be pure; a bare name is not a pattern arm, so
  test it inside `else n -> if n > 0 { ... } else { ... }`. Alternatives may be nested, as in
  `Some(1 | 2)`, appear in match arms only, and each must bind the same names
  at the same types. The first alternative that matches decides what the names
  are: if the guard is then false the arm is skipped, and no other alternative
  is tried. An alternative nothing can reach, as in `1 | 2 | 1`, is an error
  like an unreachable arm.
- Arms that test a Go value's dynamic type are described in section 9.

### Laziness

`lazy(() -> e)` makes a `Lazy<a>` and `x.force()` evaluates it, at most once.
The delayed function must be pure. No keyword. `Lazy` is safe across tasks;
forcing a value from inside its own computation crashes (section 15).

## 7. Effects and handlers

An effect operation is called through its effect: `UsersRepository.find(id)`.
The effect's name is always written, also in the module that declares it, so
two effects may have operations of the same name. The call adds the effect to
the caller's requirements.

Effects are handled with `match`. An arm that names an operation handles it;
pattern arms and the `else` arm receive the final result:

```
result = match rename("1", "Anna") {
  UsersRepository.find(id) -> users.get(id),  // returned to the caller of find
  UsersRepository.save(user) -> (),
  Fail.raise(message) -> abort Err(message),  // abandon the computation; the match evaluates to Err(message)
  else value -> Ok(value)
}
```

- An operation arm is written as the operation is called, `Clock.now() -> t`:
  the effect, a dot, the operation, and parentheses. A pattern never has that
  shape, so an arm shows at once whether it handles an effect or matches the
  result.
- A `match` with operation arms must have an arm for every operation of each
  effect it handles, and handles exactly the effects whose operations appear.
  The matched expression is evaluated under the handler.
- An operation arm's body runs in the scope and effect context where the
  `match` is written, not where the operation was called.
- `abort e` is only valid inside an operation arm. The type of `e` is the
  type of the whole `match`. The value of `abort` extends as far right as
  possible. `abort` may not appear inside a lambda. The computation is abandoned
  first, with its cleanup and its tasks, and then `e` is evaluated, so a time
  limit or a `Task.attempt` inside the match does not reach it.
- An arm for an operation whose result is any type, such as `Fail.raise`, must
  `abort`: every way through the arm is written as `abort`. To fail again,
  write `abort fail(wrap(error))`. Where a parameter mentions that type, as in
  `a pick(a left, a right)`, the arm has a value to return and may.
- With no result arms, the match evaluates to the computation's own result.
- There are no resumptions as values. A handler that needs state uses the
  `State<s>` effect, whose handler `runState` is implemented by the runtime.

### Several effects of one name

A row may hold several effects of the same name with different type
arguments, such as `Fail<String>` and `Fail<Go.Error>`. An operation reaches
the effect whose name and type arguments match the call. A handler's arm
`Fail.raise(error)` handles the one its types fit, worked out from how the arm
uses `error` and from the row; if more than one fits, that is an error. So it
is for a function that takes one effect out of another function's, as `try` and
`mapError` do. Which of two failures `try` takes is decided by a type that is
stated or expected, `Result<Go.Error, File> opened = try(...)`, by a pattern on
the result, or by the context, when it lets only one of the two go on. Where
nothing decides, it is an error that names both. An operation that finds an
effect of exactly its type further out does not make a number literal nearer by
take that type. Two different Kelp types are two
effects even when they become the same Go type, as `Array<String>` and
`Go.Slice<String>` do.

So errors pass through the layers of a program unwrapped: `run[Go,
Fail<UsageError>, Fail<StoreError>](...)` names those of the layers below, and
whoever can act on them has an arm for each. `mapError(change, action)` turns the
error of one call into another where the caller could do nothing with the first.

### Handlers and row variables

A handler takes only the effects that the type of what it runs names. The
effects that a row variable stands for go to whoever called the function, past
every handler in between, also when they have the same name and types:

```
Int counted[r](Int fn[r]() action) {
  (value, count) = runState(100, () -> {
    State.update((n) -> n + 1)
    given = action()
    given + State.get()
  })
  value + count
}

runState(1, () -> counted(() -> {   // (207, 5)
  State.update((n) -> n * 5)
  State.get()
}))
```

The action has its caller's `State<Int>`, and that of `counted` stays 101. So a
function may use any effect inside without its callers noticing. To handle an
effect of the action, name it: `a fn[State<Int>, r]() action`.

- Where a function names an effect and the row variable has the same one, the
  named one is served by the nearest handler and the other by the next one
  further out: `Int both[Ask, r](Int fn[r]() action)` called with an action that
  asks needs two handlers of `Ask`.
- This holds wherever the function goes: in a record or a `State`, in a task, in
  an operation, through a class method. A function given to Go fails into Go only
  with a `Fail<Go.Error>` that its type names; one of a row variable goes past Go
  and is a crash there, since it cannot unwind through Go's stack.

### Built-in effects

| Effect | Meaning | Handler |
|---|---|---|
| `Go` | Any call into Go code | None; any function may require it, and a test that does is not pure |
| `Fail<e>` | `a raise(e error)`, typed failure, declared in `Std.Prelude`. The prelude function `fail(error)` calls it | `Result<e, a> try[r](a fn[Fail<e>, r]() action)`, written in Kelp |
| `State<s>` | `s get()`, `update(s fn(s) change)`, `b modify((b, s) fn(s) change)` (section 15, "State") | `(a, s) runState[r](s initial, a fn[State<s>, r]() action)`, native |
| `Test` | `assert(Bool)`, `assertEqual(a, a)` (structural comparison) | The test runner |
| `Async` | Starting and awaiting tasks (section 15) | The runtime only; a program cannot handle it itself. Any function may require it. The requirement can end only at `main`, at `library`, at a test, or at a function passed to Go, each of which the runtime runs inside a scope |

`Async` has no operations of its own: the functions of `Task` and `Chan`
require it (section 15).

### Effects that are not needed

A function's brackets list what it needs. An entry that nothing in the body
needs is an error (E0411), whose fix takes it out:

```
Int count[Go, Fail<String>](Array<User> users) {   // needs neither
  users.length()
}
```

- The body needs an effect when it performs it, calls a function that requires
  it, or gives an action that performs it to a function that runs the action,
  outside every match that handles it. Whether that part of the body is ever reached
  does not matter. Making a lambda or naming a function needs nothing: what a value
  may do is in its own type.
- What a function requires only to call itself, or others that require
  it only to call this one, is not needed.
- This holds for a row variable and for each `Fail<e>`, for a visible function
  as for a private one, and for a test.
- A requirement alias is one entry. It may name more than the function needs, and is
  not needed when the function needs none of it. Only `Go`, with which a
  function may do anything, is not brought along: where an alias has it and the
  function does not need it, that is an error, too.
- Some entries mean something by being there and are never an error: `Test` of a
  test and `Bench` of a benchmark; `Async`, with which a function checks for
  cancellation (section 15); an effect without operations; `Go` where the
  function uses a Go package itself, since what is pure there may differ
  between systems and versions; and what `main` and `library` list.
- Brackets that others are bound to, or that no body stands behind, are not looked at:
  those of a class method, a function type, a type argument, and a
  native. An instance's method and a lambda have none.
- Nothing is said of it while the project has another error, since mending
  that one may give the function what it lists.

A function with fewer requirements fits wherever it is used (section 5), so no use
of it has to change. A `try` or a match around it may have nothing to handle any more.

### Handlers and tasks

A task inherits every handler in scope where it was spawned. Arms of one
handler may run at the same time in several tasks, and no arm ever takes a
lock. `State` is safe to share because each of its operations is atomic
(section 15, "State").

An `abort` reached from inside a task cancels the scope the task belongs to;
the scope waits for its tasks, and the abort then continues from the scope
outward to its `match`. An abort to a `match` inside the scope of the task is a
crash, and so is an operation whose handler has finished.

## 8. Type classes and derivation

- Single-parameter classes; the parameter may be higher-kinded.
- Superclasses and instance contexts are written as requirements. Default
  method definitions are allowed. A class method may have its own
  requirements.
- Coherence: at most one instance per class and type constructor, and an
  instance must be declared in the module of its class or of its type's
  head constructor (no orphans). Instances cannot be declared for anonymous
  record types. An instance for a Go type may be declared in any module; a
  program may contain at most one per class and type, checked when it is
  built.
- An instance declared for an alias is an instance for the type it names.
- A pure function type has one head per number of parameters, so an instance
  can be written for `b fn(a)`: its parameters and result are distinct type
  variables. Like one for tuples, it is declared with its class. A function
  with effects has no instance.
- `Std.Prelude` declares at least `Eq`, `Ord`, `Show`, `Num`, `Append`,
  `Functor`, `Applicative`, `Monad`, with instances for the built-in types,
  `Option`, `Result` and `Array` where they make sense. `Eq`, `Ord` and
  `Show` exist for every built-in type, for tuples of any size, and for
  `Option`, `Result` and `Array`.

### Derivation

Derivation works from type structure, with no macros and no keyword. The
compiler can view any type as a value built from its parts, whose types are
ordinary types of the prelude:

```
type Record<label, fields>(fields fields)              // a product
type Field<label, t, rest>(t value, rest rest)         // a field, then the others
type NoFields

type Variants<label, cases>(cases cases)               // a type with several variants
type Case<label, fields, rest> = IsCase(fields) | OtherCase(rest)
type NoCases(Never)
```

A class author writes instances for these, once, and every fitting type has
the class. The view describes the type, not how it was declared:

- an anonymous record, a tuple, `()` and a type with one variant are a
  `Record`, and a type with several variants is `Variants`; `Never` is
  `Variants` without cases;
- the view of `type Shape = Circle(Float radius) | Dot` is
  `Variants<Shape, Case<Circle, Field<radius, Float, NoFields>, Case<Dot,
  NoFields, NoCases>>>`, where the names are labels, and `Dot` is the value
  `Variants(OtherCase(IsCase(NoFields)))`;
- fields come in the order given in section 4 ("Products"): declaration order
  for a declared type and name order for an anonymous record.

Equality needs nothing but the parts:

```
instance Eq<Record<label, fields>>[Eq<fields>] {
  eq(left, right) { left.fields == right.fields }
}

instance Eq<Field<label, t, rest>>[Eq<t>, Eq<rest>] {
  eq(left, right) { left.value == right.value && left.rest == right.rest }
}

instance Eq<NoFields> {
  eq(left, right) { True }
}

instance Eq<Variants<label, cases>>[Eq<cases>] {
  eq(left, right) { left.cases == right.cases }
}

instance Eq<Case<label, fields, rest>>[Eq<fields>, Eq<rest>] {
  eq(left, right) {
    match (left, right) {
      (IsCase(x), IsCase(y)) -> x == y,
      (OtherCase(x), OtherCase(y)) -> x == y,
      else -> False
    }
  }
}

instance Eq<NoCases> {
  eq(left, right) { True }
}
```

`Ord` compares fields in order, and a variant declared earlier is less than a
later one: `Low < High` for `type Level = Low | High`, and `None` is less than
every `Some`.

**Labels.** A label is a type that stands for the name of a type, a variant or
a field. The class `Known` has an instance for every label and gives its text
without a value, so a decoder can use it before there is one:
`Label<label> label = Known.label()`.

```
class Known<label> {
  Label<label> label()
}

type Label<label>(String name, Option<String> external, Form form)

type Form = Bare | Single | Unnamed | Named
```

`name` is the name as written; a field without a name has its position,
`"0"`, `"1"` and so on, and a tuple and an anonymous record have the empty
name. `external` is the external name written for a field or variant (section 4). `form`
says how the fields of the type or variant are written: none (`Stop`), one
without a name (`Email(String)`), several without names (a tuple), or with
names. In source, a label of a field is a string literal in a type,
`Field<"id", String, rest>`.

Printing needs the names, and a class of its own for the fields, which are not
a value to print. Such a helper class can be private:

```
instance Show<Record<label, fields>>[Known<label>, _ShowFields<fields>] {
  show(value) {
    Label<label> label = Known.label()
    label.name ++ "(" ++ value.fields.all("") ++ ")"
  }
}

class _ShowFields<a> {
  String all(a fields, String before)
}

instance _ShowFields<Field<label, t, rest>>[Known<label>, Show<t>, _ShowFields<rest>] {
  all(fields, before) {
    Label<label> label = Known.label()
    name = if label.form == Named { label.name ++ " = " } else { "" }
    before ++ name ++ fields.value.show() ++ fields.rest.all(", ")
  }
}

instance _ShowFields<NoFields> {
  all(fields, before) { "" }
}
```

A JSON encoder is the same with external names, and with a variant as the only
key of an object:

```
instance ToJson<Record<label, fields>>[_ToFields<fields>] {
  toJson(value) { "{" ++ value.fields.all("") ++ "}" }
}

instance ToJson<Variants<label, cases>>[ToJson<cases>] {
  toJson(value) { value.cases.toJson() }
}

instance ToJson<Case<label, fields, rest>>[Known<label>, _ToFields<fields>, ToJson<rest>] {
  toJson(value) {
    Label<label> label = Known.label()
    name = label.name.show()
    match value {
      IsCase(_) if label.form == Bare -> name,
      IsCase(fields) -> "{" ++ name ++ ": {" ++ fields.all("") ++ "}}",
      OtherCase(rest) -> rest.toJson()
    }
  }
}

instance _ToFields<Field<label, t, rest>>[Known<label>, ToJson<t>, _ToFields<rest>] {
  all(fields, before) {
    Label<label> label = Known.label()
    name = label.external.getOr(label.name)
    before ++ name.show() ++ ": " ++ fields.value.toJson() ++ fields.rest.all(", ")
  }
}
```

(The instances for `NoCases` and `NoFields` give the empty text. A decoder
builds the view instead of taking it apart: `Record(fields = ...)`.)

**Resolution.** When no instance is written for a type, instance resolution
uses the instance for its view, so every fitting type has the instance
automatically; a written instance, for a declared type, takes precedence, also
where the type is a part of another. A derived instance requires of the type's
parameters what its parts require. Recursive types work, also through each
other, unless the parts lead to ever further types, as `T<G<f>, a>` inside `T<f, a>`
does. A class with an instance for `Record` alone is derived for products
only, and one for `Variants` alone for types with several variants only. A
part with no instance is a compile error naming the field or variant:
"no instance Show<fn()>, which the field onClick of Button needs". `Eq`, `Ord`,
`Hash` and `Show` are ordinary instances of the prelude written this way, and
the same mechanism must suffice for JSON encoders and decoders, for random
values in property tests, and for database rows and schemas.

**Types that are a text.** An address, a day or a public key is more than its
parts: it is written as a text. The class `Textual` of the prelude says how, in
one place, and `parse(toText(value)) == Some(value)`:

```
class Textual<a> {
  Option<a> parse(String text),
  String toText(a value)
}

type AsText<label, a>(a value)      // the view of a type that has an instance of it
```

A class takes all such types with one instance:

```
instance Column<AsText<label, a>>[Textual<a>] {
  toSql(value) { SqlText(Textual.toText(value.value)) },
  ...
}
```

A type with several variants, none of which has fields, has `Textual` without writing it:
its text is the external name of the variant, or else its own, `Low as "low"`.
An instance written by hand comes first, as everywhere.

For a type without a written instance, resolution takes the class's instance for
`AsText` when it has one and the type has a written instance of `Textual`, and otherwise the
one for the type's structure. Where the class has none for `Variants`, a type with a derived
`Textual` is `AsText` too. Where it has one, as JSON does, that says more: which names there
are, and what a naming policy makes of them. So a written instance always wins, no two overlap, and
an opaque type needs no line of its own. An instance of `Textual` stands in the
module of its type, so every module sees the same. `Eq`, `Ord`, `Show` and `Hash` have
none for `AsText`. A secret has no instance of `Textual`.

A type keeps its own functions, `Ip.parse(text)`, `Int.parse(text)`: ordinary code
calls those, since they say what they read. `Textual` is for libraries and for code
that works with any such type. The one is made of the other.

**Speed.** The compiler writes a derived instance out: what runs compares,
prints or encodes the fields one after another, as if it had been written by
hand. A method for which it cannot goes through the
view at run time, with the same result. That is one that gives a view, or a part
of one with further fields or variants, to code outside the class's module,
such as `Functor.map` or `try`. A class author who wants speed therefore hands
only the fields' own values to such functions.

**JSON.** A variant encodes as `{"Circle": {"radius": 1.0}}`, and an
unnamed field as its value alone: `Text("hi")` of a type with several variants
is `{"Text": "hi"}` and `Email("a@b.c")` is `"a@b.c"`. `Option` is the
exception: `Some(x)` is `x`, `None` is `null`, and a missing field decodes to
`None`. A tuple has no JSON form, since what stands in a JSON text has names: a
record is written with them, and a list of different things that a service wants
is built as a `Json` value. A `Map` is an object, and its keys have a `Textual`. Another encoding
can be chosen per call.

Names in derived instances: a derived encoder or schema takes a naming policy
per call (snake case, for instance), and the external name of a field or variant (section 4)
covers the exceptions.

Opting out: `opaque` types are never derived automatically; they have only
the instances their module states. When the derived one is right, the module
says so with an instance without a body:

```
opaque type Pin(Int)

instance Eq<Pin>

opaque type Box<a>(a value, String label)

instance Eq<Box<a>>[Eq<a>]
```

It is the instance that the type would have if it were not opaque, with the
requirements that are written. Only the module that declares the type can state
it, and it is an error for a type that is not opaque, which has the instance
already, and for a class that is not derived.

The standard library provides `Secret<a>`,
an opaque type whose `Show` prints `***` and which has no encoder, so
serializing a record that holds a secret is a compile error until it is
handled deliberately.

### `Each`

`Each<f, record>` is a built-in type operator giving the record type with the
same fields, each field's type wrapped in `f`, so that `Each<Column, User>` is
`(Column<String> id, Column<String> name)`. It exists for typed database
columns and is not a general type-level language. It applies to closed
records and to types with one variant whose fields are named, one level deep,
and sees through aliases. The result carries each field's external name over.

The record may be a type variable. `Each<f, a>` is then the record of whatever `a`
is where the type or function is used, so a library says once what belongs
together:

```
type Table<key, row> = Rows<key, row, Each<Column, row>>

Table<key, row> table[Columns<Each<Column, row>>](String name, Column<key> fn(Each<Column, row>) key)

Table<String, Device> devices = Table.table("devices", (device) -> device.digest)
```

- As long as `a` is a variable, `Each<f, a>` has no fields that could be read, built or
  matched. It equals `Each<g, b>` when `f` equals `g` and `a` equals `b`, and nothing else.
- As soon as `a` is known it is the record, with all that a record has: its fields, and
  the instances derived for it. A requirement may name it, `Columns<Each<Column, row>>`, and is
  met where `row` is known.
- `a` has to be said by something else than the `Each`, since many types have the same
  fields: another parameter, or the type written at a binding. Otherwise it is an error.
- An `a` that turns out to be no record type is an error where that is said.
- `Each<f, T>` cannot be written for an opaque type `T` of another module, whose fields it
  would show. A type with an `Each` inside can be made for it, `Table<String, Token>`: it can be
  held and passed on, and only `T`'s module sees the fields.

## 9. Go import

`import go "path" as Name` makes the package's exported functions, variables,
constants and types available as `Name.Member`. The compiler reads the
package's type information with `golang.org/x/tools/go/packages`; there are no
hand-written bindings.

```
server = Http.Server(Addr = ":8080", Handler = mux)        // create a Go struct
writer = Io.Writer(Write = (bytes) -> bytes.length())  // implement a Go interface
Go.update(server, (Addr = ":9090"))                        // server is a pointer: changed in place
message = match err {                                      // type assertion
  Go.Ptr<Os.PathError> pathError -> pathError.Path,
  else -> "other"
}
pointer = Go.ptr(value)
copy = Go.deref(pointer)
Go.Slice<String> names = Slices.Clone(input)               // Go generics
```

### Type mapping

| Go | Kelp |
|---|---|
| `string`, `bool`, `float64` | `String`, `Bool`, `Float` |
| `int`, `int64` | `Int`; inside a slice or map or behind a pointer, Go's `int` is the distinct type `Go.Int` |
| `int32` | `Int32` |
| other numeric types | by width (below) |
| complex numbers | `Go.Complex` (opaque) |
| `error` | `Go.Error` (opaque) |
| named type `T` of package `P` | opaque type `P.T` |
| `*T` | `Go.Ptr<T>` |
| `[]byte` | `Go.Bytes` |
| `[]T`, `map[K]V` | `Go.Slice<T>`, `Go.Map<K, V>` (opaque) |
| fixed-size arrays | `Go.Array<T>` (opaque) |
| anonymous structs | anonymous records |
| channels | `Chan<a>`; one-directional channels are `Chan.Receive<a>` and `Chan.Send<a>` |
| `func(A) R` | `R fn[Go, Async, r](A)`: a Kelp function passed here is wrapped and may require further effects, which become requirements of the function that passes it (see "Functions passed to Go") |
| `any` / `interface{}` | a parameter accepts any Kelp value of a primitive or Go type; a result is the opaque `Go.Any` |
| `unsafe.Pointer` | an opaque value with no operations |

- Numbers map by width: `byte` is `Byte`, `rune` is `Char`, `uint` is
  `UInt64`, `float32` is `Float32`, and so on; `Go.Int` and `Go.UInt` stand
  for `int` and `uint` inside containers and behind pointers.
- An untyped Go constant adapts like a Kelp literal.
- A Go named type whose underlying type is a number has arithmetic,
  comparison and literals, so `5 * Time.Second` works; `Time.Duration(5)`
  converts. It has no `Show`, since the bare number would mislead: call its own
  method, `d.String()`.
- Type arguments of generic Go functions are inferred, or fixed by a typed
  binding. There is no explicit type-argument syntax.
- Until coverage is complete, a member whose signature uses a Go type Kelp
  cannot yet represent stays listed but unavailable: using it is a compile
  error that names the member and the reason. The rest of the package is
  unaffected.

### Calls

- A call into Go has the `Go` effect unless the function is known to be
  pure (below). Until the purity analysis is built, every call has the
  effect.
- A trailing `error` result is removed and the call gains `Fail<Go.Error>`:
  `func Open(name string) (*File, error)` becomes
  `Go.Ptr<Os.File> fn[Go, Fail<Go.Error>](String)`.
- Exception: functions that build or transform errors return a plain
  `Go.Error` value instead of failing. A signature cannot tell these apart
  from an action such as `db.Ping()`, so they are listed: everything in
  package `errors`, and `fmt.Errorf`. The list is data in `kelp.facts` (the
  error-value fact), which a project can extend.
- Several results become a tuple; no result becomes `()`.
- Variadic parameters accept zero or more extra arguments. A variadic Go
  function used as a value takes its fixed parameters and a `Go.Slice` for
  the rest.
- A Go function whose first parameter is a `context.Context` receives the
  scope's context automatically (section 15, "Cancellation").
- Whether a Go value may be passed where another Go type is expected (an
  interface, for instance) is decided by Go's own assignability rules.
- A Go value stands wherever a Go interface is expected that its type
  implements, also outside a call of Go: a typed binding, an argument or result of a
  Kelp function, a field, an item of an array or tuple. `[Go.ptr(payload), Go.ptr(mask)]` is
  an `Array<Expr.Any>` where one is expected. It keeps its own type inside, which a match
  finds. A container of the one is not a container of the other, and for `Go.Any`
  there is `Go.any`.
- A Go method call works when the receiver's type is solved later in the
  function.
- A Go panic inside a Go call fails the task that made the call, like any
  other failure in a scope; it does not stop the process (section 15,
  "Crashes").

### Nil

- Trusting nil: a result of pointer, interface or function type is assumed
  non-nil. The emitted code checks it immediately after the call (on the
  success path when there is an `error` result) and crashes with a message
  naming the Go function if it is nil. Slices and maps are not checked,
  because nil is their valid empty value in Go, and neither are `error`
  values.
- A `rune` from Go that is not a character (-1, a surrogate) crashes naming the
  Go function, like an unexpected nil. Characters inside a slice are not checked.
- `Go.nil` passes nil to a Go parameter that accepts it. `Go.optional(call)`
  receives a result as an `Option` instead of checking it for nil.

### Structs, methods and interfaces

- Methods and struct fields are reached with `.`: `db.Ping()`, `req.Method`.
  They are resolved from the receiver's Go type. A method named without a
  call is a function value.
- A struct held by value is an immutable snapshot: reading a field is pure
  and an update builds a new value like any other,
  `P.T(...value, Field = x)`. Through a pointer, reading a field
  has the `Go` effect, and `Go.update` changes the struct in place, has the
  `Go` effect and returns `()`. A struct that must not be copied, such as
  one containing a lock (`http.Server`), can be held only by pointer, and
  creating one with `Type(Field = value, ...)` gives a `Go.Ptr<Type>`;
  creating a struct that may be copied gives a value. The compiler decides which by the rule
  Go's own vet tool uses for copied locks.
- A Go struct or interface is created the way a declared type is, by
  naming its fields after the type's name: `Http.Server(Addr = ":8080",
  Handler = mux)`, `Io.Writer(Write = (bytes) -> bytes.length())`. For a
  struct the named fields are set (the rest are zero); for an interface one
  function is given per method.
- `Go.update(pointer, (Field = x))` writes fields through a pointer, and only
  through a pointer; the record is checked against the struct. There is no
  assignment in Kelp.
- A match arm of the form `Type name` tests a Go value's dynamic type: a
  type-assertion arm is a type followed by a lower-case name or `_`, and several in
  one `match` make a type switch. On a `Go.Any`, `Int n` matches Go's `int64`
  and `Go.Int n` its `int`, as in slices and maps.
- A Kelp function implementing a Go interface method or callback that
  returns `error` has `Fail<Go.Error>`: finishing normally returns nil and
  failing returns the error. A variadic callback receives its extra
  arguments as a `Go.Slice`. An `error` that Go gives such a function is an
  `Option<Go.Error>`, since nil says that there is none.
- A Go function that is only handed on to Go stays the Go function: nothing between
  the two is converted or checked for nil, so `Http.Transport(Proxy =
  Http.ProxyFromEnvironment)` works although a nil result means "no proxy". This holds
  for a function of a package, also under a local name, and for a method, a field
  and the result of a call written where Go takes it.
- Functions passed to Go. A Kelp function handed to Go, as a callback or as
  an interface method, may require any effect: `Go`,
  `Async`, and effects such as `UsersRepository` whose handlers are in scope. Whatever
  it requires beyond `Go` and `Async` becomes a requirement of the function
  that hands it over, so a request handler may use the database handler
  installed around the server. Go may call it from several goroutines, which is
  safe for `State` as it is for tasks.
- A call from Go opens a scope only when the function requires `Async`, so a
  comparison function passed to a sort costs nothing extra. The scope ends
  when the function returns; if an argument is a Go context, or has one that its method `Context()` gives, as
  `*http.Request` does, the scope is
  tied to it, and `Task.withContext(context, () -> ...)` ties a scope to a
  context obtained otherwise. It is not tied to
  the scope that passed the function, so requests in flight finish when that
  one is cancelled. A function may leave out a context that Go passes first.
  When the scope is cancelled, the function returns the context's error; where
  it returns none it returns, or panics if it has another result.
- A library may keep such a function and call it after the `match` that
  handled its effects has finished. Performing an operation whose handler
  has finished is a crash naming the effect; this covers `State` after a
  finished `runState` as well as any other handler.
- A crash inside such a function is caught where Go called it. Where the Go
  function type returns an `error`, the crash is returned as one. Where it
  does not, the crash is re-raised as a Go panic in the calling goroutine,
  which hands the decision to the library: `net/http` recovers and drops
  that request, and a library with no recovery ends the process. To decide
  otherwise, wrap the body in `Task.attempt`. An `abort` that would leave
  the function is a crash at that boundary, because it cannot unwind through
  Go's stack.
- Instances for Go types are covered in section 8.

### Kelp called from Go

A library is the handler of an effect, and what Go calls are the operations of
that effect. The entry module of a library declares

```
effect Edge {
  Tun.Device guard(Tun.Device device),
  Bool setNetwork(String network)
}

a library[Go, Async, r](a fn[Edge, Go, Async, r]() serve) {
  (result, _) = runState(home, () -> match serve() {
    Edge.guard(device) -> guarded(device),
    Edge.setNetwork(text) -> ...
  })
  result
}
```

A project names its libraries, `libraries.edge = { module = "Edge"; };` (section 17,
"Projects"), and `nix build .#edge` makes the Go package `edge` with the
functions `Guard` and `SetNetwork`. `serve` is supplied by the runtime. It lasts as
long as the process, so the handlers around it do too, and all calls share their
`State`. A test runs a library with a `serve` of its own, a function that performs
the operations.

- **Shape.** `library` has one parameter, `serve`, and returns what that returns. It
  handles one effect, and may require `Go` and `Async`. Its effect rows and result
  may also be written without variables, `library[Go, Async](fn[Edge, Go,
  Async]() serve)`.
- **Types.** Parameters and results are those of "Type mapping"; a value of another
  type is taken apart first, and an operation that uses one is an error where it
  is declared. `Int` is Go's `int64`. A tuple is several results. An operation whose result is
  `Result<Go.Error, a>` returns `(a, error)` in Go.
- **Start.** The first call of any function starts `library`, once. It and all
  calls that come before `serve` is called wait. When Go code that `library` itself calls
  before `serve` calls the package, it would wait for itself, so that call fails and
  says so. This is known only of the goroutine that runs `library`: a call from another
  one waits, and if `library` waits for that one in turn, neither goes on.
- **Several goroutines** may call at once, and the arms run at once. `State` is atomic, as
  for tasks. A call opens no scope of its own: tasks that an arm starts belong to the scope
  where the match is written.
- **Crash or abort in an operation.** The rules of functions passed to Go hold: the
  crash is the error of an operation that returns one, and otherwise a panic in
  the calling goroutine. An `abort` to the match around `serve` is such a crash,
  since it cannot unwind through Go. The library runs on.
- **End.** When `library` crashes, before `serve` or later in a task of its own, it is
  over: cleanup runs, and every call from then on fails with "the library Edge is
  not running" and why, as an error or a panic. So it is when `library` returns,
  with or without having called `serve`. It is not started again. A call that is under way
  while the library ends is cancelled like any function passed to Go: an operation
  that returns an error returns that of the context, one with another result
  panics, and **one without a result returns as if it had done its work**. Give an
  operation whose caller must know a result.
- **Once.** `serve` serves once: a second call of it is a crash of the library.
- **The package** holds all its generated code, in its directory `internal`. Its
  import path is its name in the project's Go module, `example.org/app/edge`, or what
  `path` says, and it is for the Go module with that path, which must require the Go
  modules that the library uses. The `go` line of that module may name an older
  version of the language; the Go that builds it must be 1.23 or newer. The last
  part of the path names the package. `nix build .#edge --out-link edge` puts it in
  its place in a working tree, and a build by Nix copies it there.
- **C.** With `c = "wg"` the package also exports C functions, `wgSetNetwork`, for the
  operations on text, numbers and `Bool`, and holds their header, `edge.h`, which
  names the others too. A text is UTF-8 and ends with a zero byte; one that is returned
  belongs to the caller, who frees it with `free`. An error is a text too,
  given to a last parameter `char **error`. `NULL` for a text is a crash.
  The package goes into a C archive or a shared library as any Go package does.

### Collections and conversions

- Converting between a Kelp collection and a Go one copies, unless the
  compiler proves the value is not shared, so Go code can never mutate a Kelp
  value.
- `Std.Go` provides explicit conversions (`Go.sliceToArray`,
  `Go.arrayToSlice`, `Go.errorMessage`, `Go.bytesToString`, ...) as needed by
  the examples. `Go.arrayToSlice` and `Go.sliceToArray` are generic.
- `Std.Go` has operations on Go slices, maps and arrays: length, get
  (returning `Option`), set, append, iteration and keys, all with the `Go`
  effect.

### Purity

Purity means no side effects and the same result for the same arguments, so
`time.Now` and random numbers are not pure. A Go function is pure when its
parameters and results are immutable values (strings, numbers, booleans, and
structs and arrays of those); it writes no package-level variable and nothing
reachable from outside itself; it does no input or output, reads no clock and
uses no randomness; it starts no goroutine and touches no channel; it does
not depend on map iteration order; and everything it calls is pure.

- An `error` result that Kelp turns into `Fail` counts as an ordinary result,
  so `strconv.Atoi` is pure.
- A Kelp array may be passed directly where Go expects a slice only when
  the purity analysis proves the Go function does not write to that
  parameter; it is then converted by copying. Where the function writes to
  it, or the analysis cannot tell (an interface method such as `Read`),
  passing a Kelp array is a compile error, because the function would change
  a copy that is thrown away (`Sort.Strings(names)`). The error says to make
  the slice with `Go.arrayToSlice`, keep it, and read it back afterwards.
- A slice parameter does not prevent purity when the call passes a Kelp
  array, because the conversion copies. A slice made in the argument itself,
  `Hex.EncodeToString(Go.fromBytes(bytes))`, counts as such a copy, and so does
  the new slice that another pure function returns there.
- A slice result does not prevent purity when the function is proved to make it
  and a function of `Std.Go` reads it at once: `Go.toBytes(Hex.DecodeString(text))`
  needs no `Go`. A slice that gets a name can change, and needs it.
- The compiler works out from Go source which functions are pure. What it
  cannot see through (interface calls, assembly, `unsafe`) is effectful
  unless listed in `kelp.facts`; a project can declare purity for its own
  dependencies there.
- Reading a Go variable needs no `Go` when nothing in the program changes it or
  what it holds: `Io.EOF`, `Base64.StdEncoding`. A variable whose value is found
  out when the program starts, from the environment, the clock or a file, needs it.
- Purity analysis also proves exported package variables read-only by
  checking the whole program, follows function values, and resolves
  interface calls where the concrete type is known.
- A verdict holds for the set of Go packages it was made with, and so does
  everything the compiler keeps of it: when a Go package, `go.mod`, the
  platform or the toolchain changes, a module is checked again if one of the
  answers it got about Go is another.
- What the analysis cannot prove, a wrapper may declare with
  `Go.pure(reason, action)`; see "Facts".
- The optimizer may reorder and deduplicate pure Go calls but never drops one
  or moves it to where it would not have run.

### Facts

Declared facts about Go members live in `kelp.facts`, one line per member:
its signature, a fact (pure, error-value, nullable, read-only for a struct type
that nobody writes once it is made, whose pointers then count as immutable
values, or read-only for a named
parameter the function does not write to) and a required
justification, validated against the real package. Kelp ships such a list for
Go's standard library, validated on every platform the checks run on.

A fact is about one Go member. For code that is pure only as a whole, such as an
HMAC, where a hash object is made, written to and read, a wrapper uses
`a Go.pure[r](String reason, a fn[Go, r]() action)`:

```
String hmac(String key, String message) {
  Go.pure("the hash object is made and used up here", () -> _hmac(key, message))
}
```

It is a promise that the result depends only on what the code is given and that
nothing outside changes, and the compiler treats the call as any pure call. The
compiler holds it to what can be checked:

- Only modules of `Std` and `Lib` may use it, so application code relies on a
  wrapper and never on a promise of its own.
- The reason is a string literal and not empty. The documentation shows it with
  every function that rests on it, and lists all uses in `trusted.txt`.
- The code may perform `Go` and `Fail`, and nothing else.
- The result, and what it fails with, holds no Go value and no function, because Go
  code could change it later. `Go.Error` is allowed as the error of `Fail`.
- It is called where it is written; it is not a value.
- A crash inside is an ordinary crash.

### Secrets

`a Go.erasing[Go, r](a fn[Go, r]() action)` runs an action so that what it leaves in
memory is erased: registers and stack when it ends, and what it allocated when a
garbage collection finds it unused. Like `Go.pure` it is for the modules of
`Std` and `Lib`. It is Go's `runtime/secret`, which works on Linux on x86-64 and
ARM; a build turns the experiment on when the program uses `Go.erasing`
there, and elsewhere the action just runs.

- It requires `Go`, so a random key is never taken for a pure value. Where the
  code is pure, `Go.pure` around it says so.
- A key leaves in a Go value that an opaque type holds, and is erased after its
  last use. A `String` that is the whole result is copied outside and is not
  erased.

### Complete coverage

Inheriting the Go ecosystem means every exported Go API is usable from Kelp.
Required:

- channels, including send, receive and `select`, tied to structured
  concurrency;
- generic functions and types, with type arguments inferred or stated;
- every Go numeric type, including `byte`, the unsigned and small integers,
  `float32` and complex numbers;
- fixed-size arrays, anonymous structs and anonymous interfaces with methods;
- function types inside slices and maps, and variadic callbacks;
- APIs that expose unexported or internal types, as far as Go itself lets a
  caller use them;
- creating a Go struct value and writing to its fields;
- implementing a Go interface with a Kelp type;
- type assertions and type switches on Go values;
- pointer dereference and address-of;
- starting goroutines, through structured concurrency.

Items whose design is not in this section are proposed to the owner before
they are built.

### cgo

Go packages that use cgo are supported. cgo is detected from the packages
imported: `kelp` builds with cgo enabled when a package the program imports
needs it, and without it otherwise, so programs that do not need C stay
static binaries. Under Nix the C toolchain and libraries are pinned inputs
like everything else, and C libraries are given to the Nix build as
`cgoInputs`.

### Toolchain

- The Go toolchain is pinned by Nix together with the compiler. Using Kelp
  with a different toolchain than the one it was built with is unsupported.
- What the importer finds out about the Go packages of a project is the output of one
  step of the build by Nix, which the others read.

## 10. Compiler

Go module `kelp`, Go 1.23 or newer, standard library plus
`golang.org/x/tools`. The compiler itself uses no cgo.

```
cmd/kelp/            the CLI
internal/syntax/     tokens, lexer, AST, parser
internal/types/      type, kind, row and scheme representations; unification
internal/check/      name resolution, inference, classes, effects, exhaustiveness
internal/iface/      module interfaces: what a module makes visible, serializable
internal/core/       typed core IR after elaboration (dictionaries explicit)
internal/goimport/   Go package type information to Kelp types
internal/emit/       core IR to Go source
internal/diag/       diagnostics
internal/driver/     module graph, orchestration, the steps of a build
rt/                  Go runtime support library, embedded and written next to emitted code
std/                 the Kelp standard library (Std/*.kelp)
examples/            example programs
tests/               end-to-end tests: .kelp inputs with expected output or diagnostics
```

### Separate compilation

A module is checked against the interfaces of its imports, never against
their source or ASTs. An interface (`internal/iface`) holds the visible
types, data constructors, effects, classes, instances and value signatures,
and is derived from the module's parse tree alone, since every top-level
declaration states its types. It serializes to a deterministic file, so that the steps
of a build by Nix (`kelp compile-module`) pass interfaces to each other.

After an edit the steps run again whose inputs changed, and no others (section 17,
"Per-module Nix"). The result is that of a build from nothing.

Generated code depends on the bodies of another module in one case: a derived
instance is written out from the instances that the class's module has for the
view types and the functions these call. Any change in the class's module rebuilds
the modules that derive the class.

### Core IR

Elaboration produces a typed core where type class dictionaries are explicit
arguments, pattern matches are checked for exhaustiveness, operators are
resolved to method calls, and every call is marked as a Kelp call, an effect
operation, or a Go call (with the Go object it refers to).

### Emitted Go

Only `internal/emit` and `rt` know how Kelp values are represented. "Build
modes" and "Performance requirements" below say what the representation must
achieve, and `doc/typed-representation.md` how.

- One Go package per module, and one for the runtime. The project's `go.mod` supplies
  third-party packages.
- Emitted code is deterministic, passes `gofmt`, and carries `//line`
  directives pointing back at the `.kelp` source.

### CLI

Building, running and testing is what Nix does (section 17). `kelp` itself has

```
kelp fmt [--check] <file-or-dir>...              rewrite files in canonical form
kelp highlight [--json] <file>                   print a file coloured
kelp compile-module <step> ...                   one step of a build, for Nix
kelp version
kelp help
```

`fmt` and `highlight` accept `-C <dir>`, need no project and are what an editor asks for.

### Formatter

`kelp fmt` rewrites source into one canonical layout, 100 columns wide, so that layout is never
a decision for the author and diffs contain only real changes. It is
idempotent, preserves comments, never changes what the code means, and has no
options. It changes the parse tree in one way only: braces around a single
expression after `->` or `=` are removed. In a text or a character it
writes what would not be seen, such as a space that does not break, as an escape. `--check` exits non-zero and lists the files that would change;
`nix flake check` runs it over the standard library and the examples.
A chain of calls with a dot that does not fit on one line has each call on its own, beginning
with the dot.

### Dependencies

Kelp fetches nothing and has no command for dependencies. A project is a flake,
and `nix run .#deps` brings `go.mod`, `go.sum` and `vendor.hash` up to date with
the imports (section 17, "Projects"). The compiler says which Go module is missing or
older than a wrapper library needs, and names that command.

There is no package registry. Go packages come from the project's `go.mod`
and JavaScript packages from `package.json`. A package written in
Kelp is a flake input, pinned by `flake.lock` like any other: Kelp has no
manifest, lock file or resolver of its own (section 17, "Projects"). Wrapper libraries declare their Go modules as
described in section 17.

### Diagnostics

Every diagnostic has a stable code (`E0001`...), a severity, a primary span
(file, start and end line and column), a message, optional notes and related
spans, and where possible a fix as text edits. `errors.jsonl` of
`nix build .#check.results` has one JSON
object per diagnostic per line, and nothing else. The human format
is `file:line:col: error[E0001]: message`. The compiler reports all errors it
can find in one run rather than stopping at the first. There are no warnings:
every diagnostic is an error.

People and programs learn Kelp from its errors. One mistake gives one error. A
construct or name of another language that Kelp writes differently (`return`,
`for`, `xs[0]`, `null`, `x: Int`) is answered with Kelp's way of doing it, not
with what the parser stumbled over. None of these words is reserved, but a step
does not begin with `let name =`, and a function's result is not a type variable called `void`, `async`, `func`,
`function`, `fun` or `def` that no parameter mentions.

### Tests

A test is a top-level function with no parameters whose requirements include
`Test`; its name is the test's name. `nix build .#test.<Module>` runs the tests of a
module and `.#test.<Module>.<test>` one of them. Tests run in source order; pure ones in
parallel, ones with the `Go` effect one at a time.

A test may require `Test`, `Go` and `Async`. A test with no requirement other
than `Test` is pure, and the results say so. Nix keeps the results: a project's flake has
a check for each pure test, and the tests of a module run again only when something the
module depends on changed (section 17).

A failed `Test.assert` fails the test and reports the location of the call;
`Test.assertEqual` also shows both values. `Test.assertNotEqual` exists, and each test
has a timeout, 30 seconds unless `testTimeout` of the project says otherwise. A pure test that
times out cannot be stopped, since Go cannot, and runs on until the run ends. There are no setup hooks, no expected-failure marker and no
assertion messages. A benchmark is a top-level function with no parameters
whose requirements include `Bench`, and `nix run .#bench.<Module>` runs those of a module.

Property testing:

```
reverseTwiceIsIdentity[Test]() {
  Test.forAll((Array<Int> items) -> Test.assertEqual(items.reverse().reverse(), items))
}
```

Generators come from the type through a derived `Arbitrary` class, including
for functions; Go types need a written generator. A property runs 100 cases
by default, with sizes growing from small to large, and the count can be set
per call. Failing inputs are shrunk. The seed is `testSeed` of the project, so a failure
comes back until the program or the seed changes.

### Builds

There is one kind of build. Every module is compiled by itself, against the interfaces of
the modules below it, and optimized with the code that those publish. No step has the
whole program.

A module publishes the bodies of its functions that

- have type variables or class constraints, or take a function or a handler: whoever
  calls one makes a version for what it gives, and so on into the functions that this one
  calls, through any number of modules;
- are small, or only look at values and work with numbers, so that a call takes as long
  as they do;
- can return what they are given in a changed form, so that it is changed in place where
  nobody uses the old value.

What a module takes of these becomes its own code. All else it calls in the package of
the other module. The optimizer specializes classes and polymorphism to the types that
code is used with, turns the calls of a statically known handler into direct ones,
inlines, fuses pipelines of pure arrays, resolves the match of a known variant, and
updates in place what is proved unique. Tail calls become loops, for a function calling
itself and for functions calling each other. What stays polymorphic is Go generics where
they can express it, and boxed values where they cannot (higher kinds); a handler that is
not known is passed as a typed hidden argument. The work on one module is limited by the
size of its code and of what it takes, so a module that holds a large program many times,
as tests may, is followed less far and called more.

The optimizer never changes what a program does, which strictness and purity guarantee.
That is the compiler's responsibility and is tested in this repository, whose programs
run with it and without.

### Performance requirements

The design in `doc/typed-representation.md` is approved, including that `abort`
and higher-kinded code are slower where the optimizer cannot follow them.

The uniform boxed representation of stage 0 is a stepping stone; section 12
says which stage replaces it.

- Typed representation: `Int` is `int64`, `Float` is `float64`
  and so on with no boxing; `Array<Int>` is `[]int64`; closed records are Go
  structs with typed fields passed by value; tuples are structs; functions
  have typed parameters and results; pure functions take no hidden context.
  Monomorphic Kelp must compile to the Go a careful programmer would write.
- Variants, since Go has no compact tagged union:
  - all variants without fields: a small integer;
  - small and not recursive: a struct holding a tag and the fields, passed by
    value, with no heap allocation;
  - recursive or large: a pointer to such a struct, one allocation per value,
    with variants that have no fields shared as static values.
- Allocation, since Go's collector is not generational: values rather than
  pointers wherever the type allows, so that Go's escape analysis keeps them
  on the stack; unboxed arrays; fused pipelines that build no intermediate
  arrays; in-place update where the compiler proves a value is not shared.
- Optimizer, since Go's is conservative: Kelp does its own inlining,
  specialization and simplification before emitting, using the licence that
  purity and tracked effects give it, and leaves only low-level work to Go.
- Maps and sets built by repeated insertion must not allocate per insert
  when the compiler can prove the collection is not shared: the standard
  `Map` and `Set` update in place in that case and are persistent otherwise,
  with identical results. Building a map in a loop or a fold must be within
  the 1.5x target of Go's built-in map.
- Benchmarks are part of the repository. For each, a hand-written idiomatic Go
  version and a Haskell version (GHC `-O2`) are kept alongside. `nix flake
  check` compares their results and counts allocations, which do not depend on
  the machine; `nix run .#bench` measures time. Targets: within 1.5x of the Go version
  on every benchmark, and no slower than the Haskell version on at least the
  service-shaped ones (parsing, JSON, maps, request handling). A benchmark
  that misses its target is a defect to be explained in
  `doc/measurements.md`, not accepted silently.

## 11. Stage 0 acceptance: the vertical slice

1. `examples/hello/Main.kelp` prints a line using a Go package.
2. `examples/users/` contains the `Users` effect example: `rename` and
   `create` as in the design discussion, an in-memory handler built on
   `State`, and tests that pass, including a failing-path
   test through `try`.
3. `examples/http/Main.kelp` serves HTTP with Go's `net/http`: a Kelp function
   registered as a handler, a JSON or plain-text response, and a third-party
   Go package (`github.com/google/uuid`) imported from the project's
   `go.mod`.
4. A type class with a higher-kinded parameter (`Functor`) is used at two
   instances in a test.
5. Type errors, an effect not handled, a non-exhaustive match and an unknown
   Go member each produce a diagnostic with a correct span, in both formats.
6. `nix flake check` builds the compiler and runs all Go tests and all
   end-to-end tests offline.
7. `kelp fmt --check` passes on `std/` and `examples/`, and formatting is
   idempotent on every end-to-end test input.
8. A measurement, written to `doc/measurements.md`: time for a cold
   build and for a rebuild after a one-line edit of the `users`
   example.

## 12. Plan

Projects are rewritten in Kelp only after stage 8; the one exception is the
small tool of stage 3. Every stage includes its
own tests and fuzzing and ends with `nix flake check` green and no known
bugs; nothing is left to a final hardening pass.

| # | Stage | Done when |
|---|---|---|
| 0 | Vertical slice (section 11) | Done |
| 1 | Typed foundation: 64-bit `Int` with `Int32`; distinct declared types with their conversions and recursion; `unreachable`; trailing commas accepted; the syntax revision (result type first, `()` for `Unit`, requirements in brackets after the name, function types with `fn`, operations and methods called through their effect or class, one form for products, in parentheses, with `...` for the rest, variants separated by `|`, `_` for private names in place of `export`); then typed, unboxed code, and the boxed emitter is deleted | All tests pass on typed code only |
| 2 | Language completeness: numeric types and `Char`, derivation with `Each`, automatic `Eq`/`Ord`/`Show`, `Lazy`, the approved checker rules | Every construct in this document has conformance tests |
| 3 | Standard library, including decoder depth limits, `Debug.log`, and `using` for abort, failure and crash | Tested, and used by the examples, including one small real tool written in Kelp and kept in `examples/`, whose purpose is to change the language where use shows it is wrong |
| 4 | Complete Go interop: the coverage list of section 9, purity, cgo | A corpus of widely used Go modules imports with no member unavailable |
| 5 | Concurrency: structured concurrency, channels, goroutines; cancellation and `abort` from inside a task; crashes failing the task and `Task.attempt`; atomic `State`; `using` completed for cancellation | Concurrent examples pass under Go's race detector |
| 6 | The optimizer: specialization, inlining, fusion, direct handler calls, in-place update including maps | The benchmark targets of section 10 hold or are explained, and `nix flake check` holds the allocations; this repository's own conformance programs are built with and without it and give identical results |
| 7 | Tooling: a Nix check for each pure test, property testing, the `lib/` mechanism, per-module Nix derivations, documentation, `nix run .#deps`, benchmarks | Green on Linux and macOS; incremental build time measured on a large synthetic codebase |
| 8 | Skills | The skills describe the finished language and are its reference |

Kelp is written by agents, so the skills are the language's documentation;
there is no separate reference manual and no reference application. `lib/`
starts empty and is populated by the rewrites that need each wrapper.

Requirements of stages 1 to 7, and where each is specified:

- Performance: the typed representation, the variant layouts, the optimizer, and the
  benchmark suite with its Go and Haskell counterparts (section 10, "Builds" and
  "Performance requirements"). Stage 1 replaces the uniform boxed representation of stage
  0 with the typed one, and is measured.
- Complete Go coverage, purity and cgo (section 9).
- Structured concurrency (section 15).
- Property-based testing (section 10, "Tests") and a check for each pure test
  (section 17).
- Opt-in laziness, `Lazy<a>` (section 6, "Laziness").
- Derivation from type structure, names in derived instances, opting out,
  and `Each` (section 8).
- Numeric and character types (section 5).
- The approved checker rules: a Go method call works when the receiver's type
  is solved later in the function (section 9); a visible declaration that
  mentions a private type, effect or class is an error (section 3); the entry-point
  signature is checked only for the entry module (section 3).
- Official wrapper libraries in `lib/` (section 17).
- Per-module Nix derivations (section 17) and `kelp compile-module`
  (section 10), in stage 7.
- A real standard library written in Kelp (section 16). The API of each
  module is drafted as a file of Kelp signatures with documentation comments
  and approved by the owner before stage 3 is built.

## 13. Planned after stage 8

What is planned, and what is under discussion, is in the
[issues](https://github.com/purplenoodlesoop/kelp/issues), and only there:
[`planned`](https://github.com/purplenoodlesoop/kelp/issues?q=is%3Aissue+label%3Aplanned) is decided and will be built,
[`proposal`](https://github.com/purplenoodlesoop/kelp/issues?q=is%3Aissue+label%3Aproposal) is not decided.
The order is the [roadmap](https://github.com/purplenoodlesoop/kelp/milestones): Now, Next and Later. This document
says what Kelp is; a feature moves here when it is built.

Each planned item gets its own stages and design, approved by the owner, before
it is built. Nothing built earlier may close the way to them: among them are a
[JavaScript backend](https://github.com/purplenoodlesoop/kelp/issues/1) and [the compiler in Kelp](https://github.com/purplenoodlesoop/kelp/issues/2).

## 14. Limitations

No limitation, deferral or unsupported case is written into this document,
the code or an engineer's brief until the owner has approved it. Anything
that cannot be supported is reported as an open question with what it would
take. Every known limitation is listed here.

Approved for now:

- What section 13 points to is not built yet.
- Type classes take one parameter. Associated types or more parameters
  remain possible if a need shows up.
- Local bindings are not generalized.
- Top-level constants must be pure.
- Functions are not curried.
- No open record types: a function cannot take "any record with a `name`".
  Pass the field, or use a class or an effect.
- No atomic update across several `State`s, and no transactions; data that
  changes together goes in one `State`.
- Instances cannot be declared for anonymous record types; declare the type.
- Handlers have no state of their own; they use the `State` effect.
- `Test.assertEqual` compares and prints structurally.
- A type parameter that is used nowhere cannot have a higher kind.
- Local functions cannot be mutually recursive.
- A tail call through a function value or a class constraint uses the stack.
- No index syntax (`xs.get` returns an `Option`), no tuple field access
  (`pair.0`), no range syntax (`Array.range(1, 10)`).
- No named or default arguments and no variadic Kelp functions.
- Parameters of top-level functions are names, not patterns.
- No existential types; a list of mixed values sharing a class is a list of
  records of functions.
- No GADTs, type families or higher-rank types.
- No type holes and no type annotation on an expression; a typed binding
  does that.
- No local mutable variables or mutable arrays; the compiler's in-place
  update covers performance.
- An unexported Go type can be used in local bindings and through its
  methods, but cannot appear in a top-level signature.
- A type that another Go package keeps unnamed works in local bindings, calls and
  fields, but cannot be a type argument: of a generic Go function, of the
  functions of `Std.Go` that make a container or write to one, or, inside such a
  container, of a generic Kelp function.
- An unnamed Go struct whose fields have tags works where its type is inferred,
  but the type cannot be written in Kelp.
- `kelp` never downloads Go modules; Nix provides them.
- No language server: agents ask the compiler, `nix build .#check.results`, which answers in
  about a second, and read `nix build .#doc`. No REPL or debugger.
- Building, running and testing goes through Nix alone. So a new file has to be known to
  git; only programs that the project names can be run; `.#check` is of the whole project
  and not of one module; tests run in Nix's sandbox, without the network or the files of
  the machine; and nothing tells how long the phases of the compiler took in a project.
- Go workspaces are not supported.
- Cycle detection between constants is cautious: a function that mentions a
  constant inside a lambda it never calls still counts as depending on it.
- Two crashes cannot be contained and end the process: a stack overflow,
  and a panic in a goroutine that a Go library started itself. Go offers no
  way to recover from either.
- No sequencing sugar for `Monad`; chains use `flatMap` after a dot, and
  effects cover most sequencing.
- No user-defined operators; the operator set is fixed.
- One `Go` effect covers every impure Go call; wrappers define precise
  effects of their own.
- The syntax is frozen once the first real project has been rewritten in
  Kelp, not before; use is allowed to change it until then.
- An instance head must be a constructor applied to distinct variables.
- A local binding's type annotation cannot introduce new type variables.
- A match on numbers or strings always needs an `else` arm.
- A class is not derived when an effect of one of its methods mentions the class
  parameter, as in `a check[Fail<a>](a value)`. The instance for the view would
  raise a view where the caller handles the type.

Awaiting the owner's decision:

- None.

## 15. Concurrency

```
(User, User) both[Async, UsersRepository]() {
  Task.scope(() -> {
    a = Task.spawn(() -> load("1"))
    b = Task.spawn(() -> load("2"))
    (a.await(), b.await())
  })
}
```

The model has three parts: tasks, which are green threads (goroutines) inside
a scope; `State`, the one shared cell; and channels, for messages and waiting.
Data is immutable, so tasks share any value without copying it and without
locks, and Kelp values have no data races. What Go code does through a Go
pointer is Go's business.

### Scopes and tasks

A scope waits for all its tasks; if one fails, its siblings are cancelled.
Helpers: `Task.all`, which always states how many tasks run at once,
`Task.all(urls, 8, (url) -> fetch(url))`, `Task.race`, `Task.timeout`. A task inherits the
handlers in scope where it was spawned; section 7 ("Handlers and tasks") says
what that means for a handler, and describes an `abort` reached from inside a
task. `Task.start(() -> ...)` starts a task whose result nobody needs, and returns
nothing. `Task.spawn` gives a `Task<a>` for `task.await`, which re-raises the task's
failure. In both cases a failure or crash cancels the others in the scope.
A task that is cancelled before its first step does nothing, not even its cleanup, which
it has not reached: cleanup that must happen belongs around the scope.

### Cancellation

Go cannot interrupt a running goroutine, so the compiler makes cancellation
cooperative without the author writing anything. The scope's context travels
with the `Async` handler as a hidden argument. It is supplied automatically to
any Go function whose first parameter is a `context.Context`, which therefore
does not appear in the Kelp signature. A task checks for cancellation at every
effect operation, every Go call, and every loop iteration in code that
requires `Async`, local functions called where they are written included. Pure
code is not interrupted.

A function that can wait for something, such as a channel, the clock or
standard input, requires `Async`, so that it can be cancelled. A Go function
that waits and takes no context cannot be interrupted: the task ends when that
function returns, and its scope waits until then.

The cancellation is that of the task that runs the code. So a handler's arm
runs under the cancellation of the task that performs the operation, and
`Task.timeout` reaches the work of a handler installed outside it; a task the
arm spawns belongs to the scope where the match is written. When a Go context
given to `Task.withContext` ends, the cancellation goes on outward like a
failure, which `Task.attempt` does not catch.

### Stopping a program

When `main` requires `Async`, the first SIGINT or SIGTERM cancels its scope, so
cleanup runs; a second one ends the process at once. Either way the process then
dies by the signal, as if it had not handled it: a shell shows 128 plus the
signal's number, and a service manager sees a program that was stopped and did
not fail. Where the signal does not end the process, as for process 1 of a
container, it exits with that status.

### Crashes

Crashes fail the task, not the process: a crash fails the current task,
exactly as a Go panic does. A crash carries a message and its location. A
crash happens only on integer division by zero, a failed check of a nil or a `rune` at the Go
boundary, a literal or explicit `fromInt` out of range at run time,
`unreachable`, forcing a lazy value from inside itself, a Go panic inside a Go call, a stack
overflow, a panic in a goroutine that a Go library started itself, or a
compiler bug. The stack overflow and the library goroutine's panic cannot be
contained and end the process (section 14).

`Task.attempt(() -> ...)` runs a function as a task and returns
`Result<Crash, a>`, so a server can isolate each request. A crash that reaches
`main` prints its message and location to standard error and exits with
status 1.

### Cleanup

`using(acquire, release, use)`, or `with x = using(acquire, release)`, runs the release
whether the use finishes, aborts, fails, crashes or is cancelled. When both the
use and the release fail, the first failure goes on, unless it was only a
cancellation. Cleanup
runs with cancellation switched off: its effect operations do not check for
it, and Go calls inside it receive a context that is not cancelled.
`Task.timeout` still works inside cleanup, so cleanup can bound itself.
`finally(cleanup, action)` is the same without a resource.

`Task.uncancelled(action)` switches cancellation off for an action in the same
way, and the task notices it afterwards. A service uses it for the task that has
to answer what has arrived while the program stops. `Task.forever()` waits until
it is cancelled.

### Channels

Channels: `Chan.make`, `channel.send`, `channel.receive` (returns `None` when
closed), `channel.close`, `Chan.select`. `channel.send` does nothing on a closed
channel. `channel.offer` sends in the same way, waiting too, and returns whether the
value was sent. `Chan.select` is a function taking a list of cases:
`channel.onReceive`, `channel.onSend`, and `Chan.onTimeout(duration, result)` for a
task that waits for a message or for the next thing it has to do. A timeout
around `channel.receive` could lose a value it had just taken. Go
channels map to `Chan<a>` (section 9).

### State

`State<s>` is the only shared mutable cell. `runState(initial, action)` makes
one and returns the action's result with the final value. It has three
operations, each atomic on its own:

- `State.get()` reads the value;
- `State.update((users) -> insert(users, user))` replaces it with the
  function's result;
- `State.modify((n) -> (n, n + 1))` does the same and returns the first part
  of the pair, for taking an item or a number out.

There is no operation that writes a value outright: a change is a function of
the current value, so two tasks changing it at once do not lose each other's
work. Using a value read earlier with `get` inside `update` gives that up. The
function given to `update` or
`modify` is pure, as its type says; when two tasks collide, the runtime runs
one of the functions again on the new value. Nothing locks, so nothing can
deadlock on a `State`. Data that must change together goes in one `State`.
Where no tasks can run, the compiler uses a plain variable.

To wait for something, receive from a channel.

## 16. Standard library

A real standard library written in Kelp: persistent `Map` and `Set`,
`String`, `Array`, `Option` and `Result` helpers, and JSON, calling Go
underneath where the Go function is pure.

- Functions are named briefly and qualified by module (`Array.reverse`,
  `Map.insert`, `String.split`); the prelude's `arrayLength` and similar
  names are renamed to match. Lookups that can miss return `Option`
  (`xs.get`). The ways a program can crash are listed in section 15.
- The API of every module is in `doc/std-api/`, approved by the owner.
- Modules: `Prelude`, `Array`, `Map`, `Set`, `SortedMap`, `SortedSet`,
  `String`, `Char`, `Bytes`, `Json`, `Task`, `Chan`, `Test`, `Go`, `Bits`,
  `Debug`, `Process`, `Time`, `File`, `Random`, `Log`, `Math`, and one
  per numeric type (`Int`, `Int32`, `Float` and the rest).
- Classes: `Eq`, `Ord`, `Show`, `Hash`, `Num`, `Append`, `Empty`, `Functor`,
  `Applicative`, `Monad`, `Foldable`, `Traversable`.
- `Map` and `Set` are hashed and iterate in insertion order, so results are
  deterministic. `value.hash(seed)` takes the seed as an argument, so it
  is pure; collections pass one chosen when the process starts, which protects
  them against crafted keys and cannot be observed; `SortedMap` and `SortedSet` are ordered by key. `Map` and
  `Set` are written in Kelp on one native array primitive; natives never take
  class dictionaries. There are no map or set literals;
  `Map.fromArray([("a", 1)])`.
- `Time` has durations, instants, RFC 3339 text, calendar days (`Date`) with
  days of the week and zones of the IANA database, and an effect `Clock` that tells the time and
  waits. One handler is the system's clock; the other is for tests, where a
  sleep moves the time on and nobody waits. `Time.timeout` is a limit that goes by the clock that
  is handled, where `Task.timeout` goes by the time outside. `Random` is an effect
  for numbers and bytes that nobody can guess, which keys, tokens and nonces are made of
  (`Lib.Key.random`). A program gets them from `Random.run`, the system's secure
  source, and there is no weaker one to fall back to. `Random.runSeeded` gives the same ones
  for the same seed; it requires `Test`, which nothing but a test has, so no program
  can use it by accident. `Log` is an effect with
  levels and named values, usually handled by writing JSON lines to standard
  error; `File` reads, writes, lists and removes files and fails with a
  `FileError`, and `File.writePrivate` and `File.createPrivateFolder` make what
  only its owner can read. Regular expressions are a wrapper library, `Lib.Regex`, and not part of `Std`.
- Ranges leave out their end: `Array.range(1, 10)` stops at 9. Sorting always
  takes a key, and `Descending(key)` turns the order of one around. Parsing returns an `Option`, or requires `Fail` when the reason
  matters; `option.orFail(error)` turns the first into the second. `result.orRaise()`
  turns a `Result` back into a failure, as `try` turns a failure into one, and
  `result.toOption()` forgets the error.
- Loops go through the class `Foldable`, `items.fold(0, ...)`, and an empty
  collection is `Empty.empty()`.
- `Bytes` is immutable and `Go.Bytes` mutable; converting between them copies.
  A slice, a line, `String.fromBytes` and `Bytes.fromString` share the bytes and copy nothing,
  so a small part keeps the whole in memory. `copy`, of `Bytes`, `String` and `Array`, gives a part
  memory of its own; none of these does so by itself. What a decoder builds, of JSON or Protocol Buffers,
  shares nothing with what it was read from. A library that reads in parts gives what was read, and
  not a slice of the room for it.
- `Json.decode` and `Json.encode` work on any type through derivation.
  Decoding fails with `Fail<JsonError>`; encoding is pure and writes NaN and
  the infinities as `null`. A field that is `None` is `null`, or with the option `nones = LeftOut` not
  written, in records declared or anonymous and in variants, however deep; `null` stays for an item of an array,
  a value of a `Map` and what a field without a name holds. Derived instances read and write the text directly: decoding to a type with a few
  fields checks the whole text and builds only those. Every recursive decoder, JSON first, has a
  depth limit with a default and a way to set it, because a stack overflow
  cannot be contained.
- Strings: length and indexing count characters, ordering is by character,
  and there is no normalization. Invalid bytes arriving from Go are replaced
  with U+FFFD at the boundary.
- `Debug.log(value)` prints a value and returns it. A program that uses it builds,
  runs and is tested, and the project's checks refuse it (section 17), so that it
  stays out of what is finished although no type shows it.
- Integer division helpers are in section 6 ("Numbers"), `using`
  in section 15 ("Cleanup"), `Process` in section 3, `Secret<a>` in
  section 8, `Std.Go` in section 9.

## 17. Tooling

- `nix build .#doc` writes the signatures and documentation comments of the visible
  names of every module.
- `kelp highlight` says of every character of a file what it is, from the
  compiler's own tokens and syntax tree, names resolved as far as one file
  allows. It prints HTML with the recommended colours, or with `--json` one
  object per piece. A file that does not parse is coloured too.
  `doc/highlighting.md` lists the kinds; every other highlighter for Kelp is
  held to what this command says.
- A program can be built for another system than that of the machine,
  `nix build .#cross.<system>.<program>`, since Go compiles for any. Not when one of its
  Go packages needs C (E0018): that takes a machine of the system, as tests and checks
  do.
- Go's tools do not read Kelp. `nix run .#deps` tells them what Kelp code
  imports, without a file in the project.

### Wrapper libraries

Official wrapper libraries live in `lib/` in this repository, as modules
under `Lib.*` (`Lib.Sqlite`, `Lib.Telegram`), and ship with the compiler as a
source root next to the standard library, so a project needs no manifest to
use them. `Lib.*` is reserved like `Std.*`, and wrappers are versioned with
the compiler. Each wrapper declares the Go modules and versions it needs in a
`go.mod` fragment beside its source; `kelp` checks the project's `go.mod`
against them, and `nix run .#deps` adds missing ones to the project's
`go.mod`. A
wrapper exposes only Kelp types and effects; no Go type appears in its public
API.

What several wrappers share and no program should use is in `Lib.Internal`, such as
the HTTP server under `Lib.Http` and `Lib.Rpc`. Only modules of `Lib` import from
there, and Go types may be visible in it.

`Lib.Protobuf` and `Lib.Rpc` start from a `.proto` file, which stays the one
definition. `protoc-gen-kelp`, a package of this flake, writes a Kelp module from
it: each message is a declared type whose fields have their numbers as external
names, `String host as "1"`, and derivation does the rest. The module is
committed, and a check of the project writes it again and compares. The files of
`google/protobuf` are the exception: they come with Kelp, `timestamp.proto` as the
module `Lib.Protobuf.Timestamp`, and nobody generates them.

A field can have a type of Kelp's instead of the one of Protocol Buffers. A file
beside the `.proto`, which stays as it is, says so, one line for each field, and
the generator takes it with `--kelp_opt=types=island.types`:

```
island.v1.Peer.address = Lib.Ip.Ip
island.v1.Peer.endpoint = Option<Lib.Ip.Endpoint>
island.v1.Peer.port = UInt16
island.v1.Peer.joined = Std.Time.Instant
island.v1.Peer.seen = Option<Std.Time.Instant>
```

- A `string` has any type with an instance of `Textual`, `bytes` any with one of
  `Binary` (`Std.Bytes`); `uint32` can be `UInt16` or `UInt8`, and `int64`
  seconds since 1970, `Std.Time.Instant`, but not `uint64`, which has no time before
  1970. A `google.protobuf.Timestamp` can be a `Std.Time.Instant` too, and a
  `google.protobuf.Duration` a `Std.Time.Duration`, both to the nanosecond. The type of
  a repeated field is that of its items, and a map has two, `Network.peers.key` and
  `Network.peers.value`.
- Protocol Buffers do not tell a missing field from one with its default, so the file
  says which it is: a field with a bare type must be there, and one in `Option` is
  `None` for the default. So 0 counts as a missing number, unless the field is marked
  `optional` in the `.proto`. A message, a `Timestamp` for instance, is there or not
  whatever it holds.
- Decoding fails for a required field that is missing and for content that is not of
  the type, and names the field: `Peer.address is not valid`. For a `Timestamp` that is
  a time outside the years 1 to 9999, and for a `Duration` one of more than about 292
  years. A server of `Lib.Rpc.Server`
  answers `InvalidArgument` with that text; `Server.refusing` gives a route its own answer
  where every refusal has to be the same.
- What is on the wire stays the same, so the other side need not know.

### Projects

A Kelp project is a flake, and Nix is the only supported way to get and to use
Kelp. Kelp relies on Nix for what Nix already does: pinning, fetching, building,
running, caching results, development shells and C libraries. It has no
second mechanism for any of them. A
project is a flake with one call:

```
{
  inputs.kelp.url = "github:purplenoodlesoop/kelp";
  inputs.telegram.url = "github:someone/kelp-telegram";

  outputs = { kelp, telegram, ... }: kelp.lib.project {
    src = ./.;
    main = "Main";
    packages = [ telegram ];
  };
}
```

It gives the flake's outputs for every supported system: the program as the
default package and app; a check for each test, for the types and for the formatting;
and a development shell with Kelp and the C libraries. Kelp brings the Go that it
was built with and uses no other, whatever the PATH and GOROOT say. A project
without `main` can be a Kelp package: another one names it in `packages`, which makes its modules
a source root. `nix flake init -t github:purplenoodlesoop/kelp` starts a
project. The compiler and Go's standard library come
from a binary cache, which the template's flake names. `go.mod` stays, since Go's
own tools need it, and Nix fetches what it names.

- `main` may name several programs, `main = { server = "Server"; ctl = "Ctl";
  }`. Each is a package, and `default` holds all of them.
- The result is an ordinary set, so a flake built some other way can take
  its parts from it, `.packages.<system>` and the others. The commands for work on the
  project ("Per-module Nix" below) stand in `.legacyPackages.<system>`.
- `libraries` names Go packages made of Kelp modules (section 9, "Kelp called from
  Go"), `libraries.edge = { module = "Edge"; path = "example.org/app/edge"; c = "wg"; }`,
  where `path` and `c` may be left out. Each is a package of the flake, and has a check
  that it compiles.
- A package is named by the module path of its `go.mod`. A program and its
  packages share one set of module names, and a name taken twice is an error
  that names both. A package does not see the project's modules. The Go modules
  it requires must be in the project's `go.mod`, and `deps` adds them; its C
  libraries come along by themselves.
- `nix run .#deps` is what to run after importing a new Go package, or a wrapper
  library or package that needs one. It is `go mod tidy`, given the imports of
  the Kelp code and the versions that wrapper libraries and packages state, both
  read by Nix from the sources. Of a new module it takes the newest version. It
  also writes `vendor.hash`, the hash Nix needs to fetch the modules, which
  cannot be computed from `go.sum`; in a project with a `vendor` directory it
  brings that up to date instead. Nix sees only files that git knows, so a new
  Kelp file is added with `git add` first.
- `testFiles = { "vectors.json" = ...; }` gives tests files from outside the
  project, in the directory that the variable `KELP_TEST_FILES` names. The checks run tests that have effects in a
  copy of the project without the sources of its modules, so that a change of a
  module runs only the tests that use it. A test that reads such a source names
  it in `testFiles` too.
- `cgoInputs`, and `testFiles` too, may be functions of nixpkgs, `pkgs: [
  pkgs.zlib ]`.

### Per-module Nix

`kelp.lib.project` reads the project's files while evaluating and makes up to four
derivations per module: its interface, which is what importers depend on; its
generic functions, if it has any; the code that other modules take of it (section 10,
"Builds"), if any does; and its implementation. A final derivation links. An edit of a
function's body rebuilds that module's implementation and links again. An edit of a body
that others take also rebuilds the implementations of the modules that take code of the
module, which are those that mention a function it publishes, themselves or through code
that they take. So does an edit that moves such a body to another line, since a crash in
it names the line. An edit of a class's default, or of an instance for a type with
variables, rebuilds all importers: such bodies are compiled into those.
A module's interface is built from the modules that its declarations mention: its
types, signatures, classes and instances.
Its implementation is built from the interfaces of the modules it imports. What
their interfaces mention comes with them, and so do instances for Go types from
anywhere below, which are visible without being mentioned. So a change of a
module's interface rebuilds the implementations of its importers, and reaches the
modules above them only through interfaces that mention the changed module. This
follows modules and not declarations: an importer
that does not use what changed is rebuilt too. A step that lacks something it asks
about fails and says what.
The result's `checks` has a name for each pure test, `Module.test`, and one for the
other tests of each module, `Module-other`. Those of a module are one derivation, which
links its tests, runs them all and keeps the results: they share the program they are
in, so whatever reaches one of them reaches all. A test that fails fails every check of
its module, and the log names it. `debug` fails while a module of the project imports
`Std.Debug`, and says where it is used. When a file of the project changes that is no module,
the modules that have tests with effects run all of theirs again. Go dependencies are vendored and compiled once,
`cgoInputs` gives the C libraries. A library that Go calls, the benchmarks of a module
and a program for another system are one derivation each. There is no import-from-derivation and no generated
file to commit.

These are for work on the project, beside the programs (`nix run . -- a b`) and checks:

| | |
|---|---|
| `nix build .#check` | the errors of all modules at once |
| `nix build .#test.<Module>` | the tests of one module; `.#test.<Module>.<test>` runs one |
| `nix build .#test` | the tests of all modules |
| `nix build .#check.results`, `.#test.results`, which also takes a module after it | the same as JSON lines in `errors.jsonl` and `results.jsonl`, without failing |
| `nix build .#doc` | the documentation of every module, those of the packages and of Kelp too, `<Module>.txt` and `<Module>.jsonl`, and the uses of `Go.pure` in `trusted.txt` |
| `nix build .#cross.<system>.<program>` | a program for another of the project's systems |
| `nix run .#bench.<Module>` | runs the benchmarks of a module; takes `--json`, `--filter` and `--benchtime` |

`check` is one derivation, which checks the whole project from nothing each time. It
gets all modules in one file, and does not wait for the interfaces and
implementations above, which also compile Go.

Without a project, `nix build github:purplenoodlesoop/kelp#doc` has the documentation of
Kelp's own modules.

Of a build that fails Nix shows the last 25 lines, and all of them with `-L`.

Properties are tried with the seed `testSeed` of `kelp.lib.project`, 0 unless it is
given, so a check that failed fails again until the program changes.

### Skills

Five skill directories in this repository: general, wrapper writing,
rewriting from Haskell, rewriting from Go, and contributing. Every code sample
in them is compiled by `nix flake check`. The general one names every
module of the standard library, and the one on wrappers every wrapper library.
