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
derivation, 9 Go import, 10 compiler, 11 stage 0 acceptance, 12 plan, 13 later,
14 limitations, 15 concurrency, 16 standard library, 17 tooling.

## 1. Settled design

| Area | Decision |
|---|---|
| Evaluation | Strict. Laziness only through an explicit `Lazy<a>` type |
| Purity | All side effects appear in a function's effect row |
| Effects | Algebraic effects with effect rows. Handlers are tail-resumptive or abort; no captured continuations |
| Types | Hindley-Milner inference, algebraic data types, type classes, higher-kinded types; a declared type is distinct, an anonymous record type is structural and row-polymorphic |
| Data | One form for every product: a list of fields in parentheses, named or unnamed, with or without a type name in front (section 4, "Products") |
| Syntax | C-family surface: braces, commas between members, newline-separated steps, type before name, result type first, data in parentheses, requirements in brackets before the parameters, no semicolons or colons |
| Type classes | Dictionary passing in development builds; automatic whole-program specialization in release builds |
| Modules | One file is one module. Every top-level function states its types. A name that begins with `_` is private to its module; every other top-level name is visible |
| Numbers | `Int` is 64-bit, `Int32` is 32-bit, `Float` is 64-bit |
| Strings | `String` is an abstract Unicode string, represented as the backend's native string |
| Go import | Automatic from Go type information, trusting (values assumed non-nil, checked at the call boundary) |
| Foreign data | Go named types are opaque; conversions between Kelp and Go collections copy |
| Concurrency | Structured concurrency as a built-in effect |
| Compiler | Written in Go first, self-hosted later |
| Build | Nix-native, one derivation per module; no import-from-derivation |
| Tooling | Machine-readable diagnostics, property testing, cached pure tests |

## 2. Lexical structure

- Source is UTF-8. Comments: `// to end of line`.
- Documentation comments: `///` lines directly before a declaration or member
  belong to it and are available to tooling. They are allowed on every
  declaration and member, are written in Markdown, and have no blank line
  before the item; at the top of a file they document the module.
- Lower-case identifiers (`_*[a-z][A-Za-z0-9_]*`) name values, fields, type
  variables and effect operations. Upper-case identifiers
  (`_*[A-Z][A-Za-z0-9_]*`) name types, variants, classes, effects and modules.
  A name may begin with underscores, which make a top-level name private
  (section 3); the first letter after the underscores decides whether it is a
  lower-case or an upper-case name, so `_helper` is a value and `_Row` a type.
  A name needs a letter: `_1` and `__` are not names. `_` on its own is not a
  name either: it is the wildcard of patterns, of partial application and of
  a discarding binding. Record labels may start with a
  letter of either case, so Go's exported field names can be written; a label
  is recognised by its position.
- Reserved keywords (12): `import as export opaque type effect class instance
  match if else abort`. `export` appears only in the re-export form
  `export import M (names)` (section 3). `go` and `js` are keywords only
  directly after `import`.
- There is no `let`, `where`, `handle`, `return`, `test`, `assert`, `data` or
  `deriving` keyword, no semicolon and no colon.
- Operators, lowest to highest precedence: `|>` (left), `||`, `&&`,
  `== != < <= > >=` (non-associative), `++` (right), `+ -`, `* / %`, unary
  `- !`, then calls and field access.
- Nesting deeper than 1,000 levels is an error.

### Literals

- Integers: `42`, `1_000_000`, `0xFF`, `0b1010`, typed by `Num` with the
  defaulting of section 6. Underscores only between digits; `0x`, `0b` and
  `0o` in lower case.
- Floats: `1.5`, `1.5e9`; exponents as `1e9` and `1.5e-9`; `.5` and `5.` are
  not numbers.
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
  without quotes.
- Multi-line strings: `"""..."""`. A multi-line string strips indentation
  relative to its closing `"""`.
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
  `.`, `|>` or `|`. A line ending in `>` does not continue. A line that begins
  with `(`, `[` or `-` starts a new step, unless the line before it ends in a
  way that continues: the previous line's ending takes precedence, so `x =`
  followed by `(a, b)` is one step.
- A top-level line that is not an import or a keyword declaration (`type`,
  `opaque type`, `effect`, `class`, `instance`) begins a function or a
  constant, and so begins with a type (the result type, or a constant's type)
  or with the function's name. After the name, `[` begins requirements, `(`
  the parameters and `=` a constant's value. A function-type result is
  written in parentheses, `((Int) -> Int) adder(Int n)`; and writing `()` as
  a result type is an error, since a function that returns nothing omits it.
- A parameter's name is on the same line as its type. An import does not
  wrap onto a second line. `else` is on the same line as the closing brace
  before it.
- Braces hold code and members only: a block, the arms of a `match`, or the
  members of an `effect`, `class` or `instance`. In expression position
  braces are a block, except after `match e`, and a block must end with an
  expression.
- Brackets hold an array, in an expression or a pattern, or a list of
  requirements: in a declaration after the name, in a function type before
  its parameters, and as the right side of a requirement alias. There is no
  index syntax, so the two never meet.

## 3. Modules

A module is one file. Its name is its path under a source root with `/`
replaced by `.` and `.kelp` removed: `Std/Map.kelp` is `Std.Map`. Source roots
are the project directory (found by looking upward for `go.mod`), the
embedded standard library, and the official wrapper libraries of `lib/`,
which ship with the compiler as a source root next to the standard library
(section 17).

The file begins with zero or more imports, one per line, before any other
declaration. Nothing else can introduce a dependency. This form is rigid so
that a build system can find a module's imports with a line-based scan:

```
import Std.Map
import Std.Map as M
import Std.Map (Map, insert, get)
import Std.Map as M (Map, insert)
import go "net/http" as Http
import js "preact" as Preact
```

`import A.B.C` makes the module available qualified by its last component
(`C.name`) or by the alias. A parenthesized list also brings those names into
scope unqualified; importing a type brings its variants. There is no way to
import everything or to hide names. `export import M (names)` re-exports
imported names. `import go "path" as Name` imports a Go package (section 9);
`import js` is reserved for the JavaScript backend.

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
itself. This is the only implicit import and it never varies.

A program's entry point is `main` in the module given to the compiler:
`main[Go, Async]()`. It takes no parameters, returns nothing (its type is
`() -> ()`), and may require `Go`, `Async`, both or neither. The
entry-point signature is checked only for the entry module. `Process.arguments()` and `Process.exit(code)` give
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
trailing `-> Type`; `->` belongs to lambdas, match arms and function types.

```
// A type with one product: named fields, or a single unnamed one
type User(String id, String name)
type Email(String)

// A type with several variants, each a product
type Option<a> = Some(a) | None

type Shape =
  | Circle(Float radius)
  | Rect(Float width, Float height)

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
  user = match find(id) {
    Some(u) -> u,
    None -> fail("not found")
  }
  updated = User(...user, name)
  save(updated)
  updated
}

// Pure function, generic over `a`
Option<a> first(Array<a> items) {
  Array.get(items, 0)
}

// Class and instance
class Functor<f> {
  f<b> map(f<a> value, (a) -> b fn)
}

class Ord<a>[Eq<a>] {
  Ordering compare(a left, a right)
}

instance Functor<Option> {
  map(value, fn) {
    match value {
      Some(x) -> Some(fn(x)),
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
  in that layout.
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
- An effect operation may have its own type variables.
- A class method may have a body, which is its default. Instance methods are
  written without types, with a block body.
- A function or constant declared without a body is a native, allowed only
  in the standard library.
- Data comes first: a function's primary subject is its first parameter, so
  that `x |> f(y)` reads naturally.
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
  named fields are written in. Row polymorphism works over anonymous record
  types.
- A product always has the type it is written with: `User(...)` is a `User`
  and `(...)` is anonymous. No product takes its type from what is expected
  of it.
- Named fields go by name and unnamed fields by position. Building and
  matching are described in section 6 ("Building, updating and matching").
- A function's parameter list has the same look but is not a value: `f(a, b)`
  passes two arguments and `f((a, b))` passes one tuple.

Declared and anonymous types meet in these ways:

- A value of a type with one variant whose fields are named may be passed
  where an anonymous record type with those fields (or an open one,
  `(String name | r)`) is expected; the result is then of the anonymous
  type, not the declared one. To go back, build the declared type from it:
  `User(...plain)`. A type error caused by an anonymous record where a
  declared type is expected offers that form as a fix, or the constructor
  form when the record is written out.
- A function that takes an anonymous record type may be used where a function
  on a declared type with those fields is expected, and the compiler inserts
  the conversion; a local lambda such as `(u) -> u.name` takes its parameter
  type from its use.

Further rules:

- A declared type may refer to itself wherever a finite value is possible,
  through an `Array`, an `Option` or any type with a variant that ends the
  recursion; a type whose only variant directly holds the type itself is an
  error. An anonymous type cannot refer to itself.
- A declared type prints, compares and derives in the order its fields are
  declared; an anonymous record in order of field name.
- External names: a named field may state an external name, `type User(String
  id as "user_id", String name)`, which derived instances use (section 8).
  The external name is part of an anonymous record type, so two that differ
  only in external names are different types; an anonymous record value takes
  its external names from the anonymous record type expected of it. A field
  cannot be named like a keyword; name it otherwise and give its external
  name, `String kind as "type"`.

### Opaque types and aliases

- `opaque type Email(String)` makes the type visible without its variants and
  fields, so only the declaring module can build it, match it or read its
  fields. `opaque` is written only as `opaque type`, before either form of
  declaration, `opaque type Token = Session(String) | Key(String)`. `opaque` may be combined with a private name, `opaque type
  _Email(String)`; the combination is redundant, since a private type is not
  visible at all.
- An alias may name a set of requirements, `type App = [UsersRepository,
  Fail<String>, Go]`, and be used inside requirement brackets:
  `[App, Show<a>]`. A requirement alias holds effects only and may take type parameters.

## 5. Types

```
Type   ::= Name                       // Int, String, User
         | Name<Type, ...>            // Option<Int>
         | var                        // a
         | var<Type, ...>             // f<a>
         | ()                         // the empty product, the unit type
         | (Type, Type, ...)          // tuple, two or more
         | (Type name, ...)           // closed record, one or more
         | (Type name, ... | var)     // open record
         | (Type)                     // grouping, as for a function-type result
         | (Type, ...) -> Type        // function
         | [Req, ...] (Type, ...) -> Type     // function with stated requirements
Req    ::= Name | Name<Type, ...> | var
```

- Built-in types: `Int` (64-bit), `Int32`, `Float`, `String`, `Bool`, `()`,
  `Array<a>`, tuples, functions, records. `()` is both the unit type and its
  only value; there is no name `Unit`. Where a type must be written it is
  `()`: `Array<()>`, `(a) -> ()`; a declaration that returns nothing omits it
  (section 4). `Never` is a built-in type with no
  values.
- Numeric and character types: `Int8`, `Int16`, `UInt8` (also `Byte`),
  `UInt16`, `UInt32`, `UInt64`, `Float32` and `Char`, alongside `Int`,
  `Int32` and `Float`, with no implicit conversions between them.
- Functions take an argument list and are not curried. A function type's
  parameters have no names, so a function on one anonymous record is written
  with the record's own parentheses: `((Int x, Int y)) -> Int`.
- Effects of a function type: in a parameter position, a function type
  written without requirements is effect-polymorphic, and the enclosing
  function performs whatever the argument performs. Everywhere else, a
  function type without requirements is pure. `[] (a) -> b` states a pure
  function parameter; `[UsersRepository] (a) -> b` restricts it to that
  effect; a lower-case name in the brackets is an effect row variable. A function type's
  brackets list effects and a row variable, not class constraints.
- Record rows have no duplicate labels. Effect rows use scoped labels:
  duplicates are allowed and a handler removes the innermost matching one
  (section 7, "Several effects of one name").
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
user = find(id)                          // binding
User admin = User(id = "1", name = "Ann")  // binding with a stated type
(left, right) = pair                     // binding with an irrefutable pattern
User(id, name) = user                    // matching a declared type; Email(text) = email
if c { a } else { b }                    // else is required unless the type is ()
match e { Some(x) -> x, None -> 0 }      // pattern matching, section 7 for effects
User(id = "1", name)                     // building: named fields by name; `name` is short for `name = name`
User(...user, name = "Anna")             // updating: the rest comes from `user`
Some(42)   Email("a@b.c")                // unnamed fields by position
(id = "1", name = "Ann")                 // anonymous record
user.name                                // field access
(a, b)   [1, 2, 3]                       // tuple, array
x |> f(y)                                // same as f(x, y); x |> f is f(x)
```

### Bindings, blocks and functions

- There is no mutation. `name = e` introduces a new name; binding a name that
  is already bound locally is an error. A local may shadow a top-level or
  imported name.
- A block's value is its last expression. A step that is not last and is not
  a binding must have type `()`; anything else is the error "result
  discarded" (bind it to `_` to discard on purpose).
- Local bindings are not generalized.
- Lambda parameters are all typed or all untyped, and a lambda has no result
  annotation. Typed lambda parameters, `(Int x) -> x + 1`, and typed
  bindings, `User admin = ...`, write the type first. A lambda's body extends as far right as possible.
- A local function may call itself by name: only a lambda bound to a name may
  call itself.
- Anything of function type may follow `|>`, including a lambda.
- Partial application: `_` as a call argument makes a function of the
  missing arguments, so `add(_, 1)` is `(x) -> add(x, 1)`. There is no
  composition operator and there are no operator sections.
- `if` chains with `else if`.
- Evaluation is left to right: arguments, operands, the fields of a
  product as written, and array elements.
- Tail calls, to the function itself or among mutually recursive functions,
  never grow the stack. Other recursion is bounded by Go's stack.
- `unreachable(message)` crashes (section 15) and has any type.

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
  `User(id, ...)`, `Circle(...)`. Leaving out a field without `...` is an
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
  when the value's fields are fully known. Fields cannot be removed.

Further rules:

- An anonymous record pattern matches anonymous records only; a declared type
  is matched with its name.
- A constructor with an unnamed field is also a function, `Array.map(items,
  Some)`. One with named fields is not, because its fields go by name; write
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
- An integer literal whose type is otherwise unconstrained defaults to `Int`,
  and only when its constraints are all among `Num`, `Eq`, `Ord` and `Show`;
  otherwise a type must be stated. A float literal whose type is otherwise
  unconstrained is `Float`.
- A literal too large for its type is a compile error when the type is
  known, and crashes (section 15) when the type is only known at run time.
  The same holds for an explicit `fromInt`; the conversions that return
  `Option` are the safe way to narrow.
- Numeric conversions are explicit functions named for the target type:
  `Int.fromInt32(x)`, `Float.fromInt(x)`. Widening always succeeds; narrowing
  and `Float.truncate(x)` return an `Option`.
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
- Further patterns: `pattern as name` binds the whole value; `[]`, `[a, b]`
  and `[first, ...rest]` match arrays. Strings match only as literals. Float
  literals are not allowed in patterns.
- Match arms are `pattern -> expression`. The catch-all arm is written with
  `else`: `else -> e`, or `else name -> e` to name the value. A bare variable
  or `_` is not allowed as a whole arm. `match` must be exhaustive;
  non-exhaustive is an error that names a missing case. An unreachable match
  arm is an error.
- A match arm may have a guard, `Some(x) if x > 0 -> e`, and may list
  alternatives that bind the same names, `Circle(...) | Rect(...) -> e`. A
  guarded arm does not count towards exhaustiveness. Guards are allowed on
  pattern arms only and must be pure. Alternatives may be nested, as in
  `Some(1 | 2)`, appear in match arms only, and each must bind the same names
  at the same types.
- Arms that test a Go value's dynamic type are described in section 9.

### Laziness

`lazy(() -> e)` makes a `Lazy<a>` and `force(x)` evaluates it, at most once.
The delayed function must be pure. No keyword. `Lazy` is safe across tasks;
forcing a value from inside its own computation crashes (section 15).

## 7. Effects and handlers

Calling an effect operation is an ordinary call: `find(id)`. It adds the
effect to the caller's requirements. Effect operations are in scope like
functions of the module that declares the effect.

Effects are handled with `match`. An arm that names an operation handles it;
pattern arms and the `else` arm receive the final result:

```
result = match rename("1", "Anna") {
  find(id) -> Map.get(users, id),   // the arm's value is returned to the caller of find
  save(user) -> (),
  fail(message) -> abort Err(message),  // abandon the computation; the match evaluates to Err(message)
  else value -> Ok(value)
}
```

- An arm that begins with a lower-case name is an operation arm and always
  has parentheses, as the operation's declaration and calls do: `now() -> t`.
  An operation arm may qualify its operation with a module name.
- A `match` with operation arms must have an arm for every operation of each
  effect it handles, and handles exactly the effects whose operations appear.
  The matched expression is evaluated under the handler.
- An operation arm's body runs in the scope and effect context where the
  `match` is written, not where the operation was called.
- `abort e` is only valid inside an operation arm. The type of `e` is the
  type of the whole `match`. The value of `abort` extends as far right as
  possible. `abort` may not appear inside a lambda.
- An arm for an operation whose result is any type, such as `fail`, must
  `abort`.
- With no result arms, the match evaluates to the computation's own result.
- There are no resumptions as values. A handler that needs state uses the
  `State<s>` effect, whose handler `runState` is implemented by the runtime.

### Several effects of one name

A row may hold several effects of the same name with different type
arguments, such as `Fail<String>` and `Fail<Go.Error>`. An operation reaches
the effect whose name and type arguments match the call, and a handler
removes the one it names.

### Built-in effects

| Effect | Meaning | Handler |
|---|---|---|
| `Go` | Any call into Go code | None; any function may require it, and a test that does is not cached |
| `Fail<e>` | Typed failure, declared in `Std.Prelude` | `Result<e, a> try[r]([Fail<e>, r] () -> a action)`, written in Kelp |
| `State<s>` | `s get()`, `put(s)` | `(a, s) runState[r](s initial, [State<s>, r] () -> a action)`, native |
| `Test` | `assert(Bool)`, `assertEqual(a, a)` (structural comparison) | The test runner |
| `Async` | Starting and awaiting tasks (section 15) | The runtime only; a program cannot handle it itself. Any function may require it. The requirement can end only at `main`, at a test, or at a function passed to Go, each of which the runtime runs inside a scope |

The `Async` and `Transaction` effects are described in section 15.

### Handlers and tasks

Section 15 ("Scopes and tasks") says which handlers a task inherits.

Shared `State` is protected by a lock that belongs to the state, not to a
handler:

- each `runState` has one lock;
- an arm that uses that state holds its lock from start to finish, so
  reading and then writing inside one arm is safe, also when two different
  handlers sit on the same state;
- a `get` or `put` outside an arm takes the same lock for that operation;
- an arm that uses no state takes no lock and runs at the same time as any
  other, so a handler that talks to a database stays concurrent;
- the lock is released when the arm finishes, aborts or crashes.

Which arms use `State` is already in their effects, so this needs no syntax.
When a handler is installed, each arm's set of states is worked out once:
the states it uses directly and those used by the arms of any handlers it
calls. An arm takes all of those locks at entry, outermost first, so two
arms cannot block each other. One hazard remains: an arm that calls a
function passed in from outside, whose effects are not known where the
handler is written, may take further locks out of order. And one deadlock is
the author's to avoid: an arm that holds a state's lock and waits for a task
that needs the same state hangs forever.

No lock is taken when nothing can run in parallel. Tasks are spawned only by
code that requires `Async`, so when the function given to `runState` does not
require it, the compiler uses no lock at all. Where that is not known at
compile time, the state starts unlocked and switches to locked the first time
a `scope` is entered inside it.

An arm that uses `State` and also does slow work makes every other user of
that state wait; `Atom` or a transaction is the tool for that.

An `abort` reached from inside a task cancels the scope the task belongs to;
the scope waits for its tasks, and the abort then continues from the scope
outward to its `match`.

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
- `Std.Prelude` declares at least `Eq`, `Ord`, `Show`, `Num`, `Append`,
  `Functor`, `Applicative`, `Monad`, with instances for the built-in types,
  `Option`, `Result` and `Array` where they make sense. `Eq`, `Ord` and
  `Show` exist for every built-in type, for tuples of any size, and for
  `Option`, `Result` and `Array`.

### Derivation

Derivation works from type structure, with no macros and no keyword. The
compiler can view any type as a list of its parts, and a class author writes
instances for those parts once. The views describe types, not declaration
syntax:

- a product is viewed as `Record<fields>`, with fields built from
  `Field<label, t, rest>` and `NoFields`: an anonymous record, a tuple, and a
  type with one variant (`type User(...)`);
- a type with several variants is viewed as `Variants<cases>`, with cases built
  from `Case<label, fields, rest>` and `NoCases`;
- a named field appears with its label, and an unnamed one is labelled by
  position, `"0"`, `"1"` and so on;
- `Known<label>` gives a field's or case's name as a string.

When no instance is written for a type, instance resolution uses the
instance for its view, so every fitting type has the instance automatically;
a written instance, for a declared type, takes precedence. A part with no
instance is a compile error naming the field or case. `Eq`, `Ord` and `Show`
are ordinary standard-library instances written this way, and the same
mechanism must suffice for JSON encoders and decoders and for database rows
and schemas. Release builds specialize derived instances into straight-line
code per type.

Labels are string literals in types, `Field<"id", String, rest>`. Fields
come in the order given in section 4 ("Products"): declaration order for a
declared type and name order for an anonymous record. Recursive types work. A
variant encodes to JSON as `{"Circle": {"radius": 1.0}}`, and an
unnamed field as its value alone: `Some(1)` is `{"Some": 1}` and
`Email("a@b.c")` is `"a@b.c"`. A tuple encodes as an array. Another encoding
can be chosen per call.

Names in derived instances: a derived encoder or schema takes a naming policy
per call (snake case, for instance), and a field's external name (section 4)
covers the exceptions.

Opting out: `opaque` types are never derived automatically; they have only
the instances their module writes. The standard library provides `Secret<a>`,
an opaque type whose `Show` prints `***` and which has no encoder, so
serializing a record that holds a secret is a compile error until it is
handled deliberately.

### `Each`

`Each<f, record>` is a built-in type operator giving the record type with the
same fields, each field's type wrapped in `f`, so that `Each<Column, User>` is
`(Column<String> id, Column<String> name)`. It exists for typed database
columns and is not a general type-level language. It applies to closed
records and to types with one variant whose fields are named, one level deep,
and sees through aliases.

## 9. Go import

`import go "path" as Name` makes the package's exported functions, variables,
constants and types available as `Name.Member`. The compiler reads the
package's type information with `golang.org/x/tools/go/packages`; there are no
hand-written bindings.

```
server = Http.Server(Addr = ":8080", Handler = mux)        // create a Go struct
writer = Io.Writer(Write = (bytes) -> Bytes.length(bytes))  // implement a Go interface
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
| `int`, `int64` | `Int`; inside a slice or map, Go's `int` is the distinct type `Go.Int` |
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
| `func(A) R` | `[Go, Async, r] (A) -> R`: a Kelp function passed here is wrapped and may require further effects, which become requirements of the function that passes it (see "Functions passed to Go") |
| `any` / `interface{}` | a parameter accepts any Kelp value of a primitive or Go type; a result is the opaque `Go.Any` |
| `unsafe.Pointer` | an opaque value with no operations |

- Numbers map by width: `byte` is `Byte`, `rune` is `Char`, `uint` is
  `UInt64`, `float32` is `Float32`, and so on; `Go.Int` and `Go.UInt` stand
  for `int` and `uint` inside containers.
- An untyped Go constant adapts like a Kelp literal.
- A Go named type whose underlying type is a number has arithmetic,
  comparison and literals, so `5 * Time.Second` works; `Time.Duration(5)`
  converts.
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
  `[Go, Fail<Go.Error>] (String) -> Go.Ptr<Os.File>`.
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
  Handler = mux)`, `Io.Writer(Write = (bytes) -> Bytes.length(bytes))`. For a
  struct the named fields are set (the rest are zero); for an interface one
  function is given per method.
- `Go.update(pointer, (Field = x))` writes fields through a pointer, and only
  through a pointer; the record is checked against the struct. There is no
  assignment in Kelp.
- A match arm of the form `Type name` tests a Go value's dynamic type: a
  type-assertion arm is a type followed by a lower-case name, and several in
  one `match` make a type switch.
- A Kelp function implementing a Go interface method or callback that
  returns `error` has `Fail<Go.Error>`: finishing normally returns nil and
  failing returns the error. A variadic callback receives its extra
  arguments as a `Go.Slice`.
- Functions passed to Go. A Kelp function handed to Go, as a callback or as
  an interface method, may require any effect except `State` directly: `Go`,
  `Async`, and effects such as `UsersRepository` whose handlers are in scope. Whatever
  it requires beyond `Go` and `Async` becomes a requirement of the function
  that hands it over, so a request handler may use the database handler
  installed around the server. `State` is excluded directly because several
  goroutines would share it; it stays reachable through a handler built on
  it, and a `State` in scope switches to locked at the point the function is
  passed, since Go may call it from several goroutines.
- A call from Go opens a scope only when the function requires `Async`, so a
  comparison function passed to a sort costs nothing extra. The scope ends
  when the function returns; if an argument is a Go context the scope is
  tied to it, and `Task.withContext(context, () -> ...)` ties a scope to a
  context obtained otherwise, such as `request.Context()`.
- A library may keep such a function and call it after the `match` that
  handled its effects has finished. Performing an operation whose handler
  has finished is a crash naming the effect; this covers a write to a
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
  array, because the conversion copies.
- The compiler works out from Go source which functions are pure. What it
  cannot see through (interface calls, assembly, `unsafe`) is effectful
  unless listed in `kelp.facts`; a project can declare purity for its own
  dependencies there.
- Purity analysis also proves exported package variables read-only by
  checking the whole program, follows function values, and resolves
  interface calls where the concrete type is known.
- The optimizer may reorder and deduplicate pure Go calls but never drops one
  or moves it to where it would not have run.

### Facts

Declared facts about Go members live in `kelp.facts`, one line per member:
its signature, a fact (pure, error-value, nullable, or read-only for a named
parameter the function does not write to) and a required
justification, validated against the real package. Kelp ships such a list for
Go's standard library, validated on every platform the checks run on.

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

### Toolchain and import cache

- The Go toolchain is pinned by Nix together with the compiler. Using Kelp
  with a different toolchain than the one it was built with is unsupported.
- The import cache has a size cap and evicts the least recently used
  entries.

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
internal/driver/     module graph, orchestration, build cache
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
declaration states its types. It serializes to a deterministic file so that a later
per-module build (`kelp compile-module`) can pass interfaces between
processes. Modules with no dependency between them are checked in parallel.

### Core IR

Elaboration produces a typed core where type class dictionaries are explicit
arguments, pattern matches are checked for exhaustiveness, operators are
resolved to method calls, and every call is marked as a Kelp call, an effect
operation, or a Go call (with the Go object it refers to).

### Emitted Go (stage 0 representation)

Stage 0 favours a simple, obviously correct mapping. It is isolated in
`internal/emit` and `rt` so that it can be replaced by a typed, unboxed
representation once benchmarks exist.

- One Go package per module, under `<out>/gen/<Module/Path>/`. The runtime is
  written to `<out>/gen/rt/`. The output lives inside the project's own Go
  module, so the project's `go.mod` supplies third-party packages.
- Uniform representation: a Kelp value is a Go `any`. `Int` is
  `int64`, `Int32` is `int32`, `Float` is `float64`, `String` is `string`, `Bool` is
  `bool`, `()` is `struct{}{}`, `Array<a>` is `[]any` treated as immutable.
- A data type is one Go struct type per constructor; `match` is a type
  switch. Records and tuples use runtime types from `rt`.
- A function of arity n is `func(ctx *rt.Ctx, a1, ..., an any) any`. Every
  function takes the context.
- Effects: `rt.Ctx` is an immutable linked list of handler frames. A handling `match`
  calls the action with a context extended by one frame; an operation call
  looks up its effect's frame and calls the clause. `abort` unwinds to its
  handler frame with a Go panic carrying that frame's identity, recovered
  there.
- A dictionary is a Go struct value passed as an ordinary argument.
- Go calls convert arguments from and results to the uniform representation
  at the call site, including wrapping Kelp functions as Go functions.
- This representation is temporary; see "Performance requirements".
- Emitted code is deterministic, passes `gofmt`, and carries `//line`
  directives pointing back at the `.kelp` source.

### CLI

```
kelp check [--json] <file-or-dir>...             type-check only
kelp build [--release] [-o binary] <Main.kelp>   emit Go and run `go build`
kelp run <Main.kelp> [-- args]                   build and run
kelp test [--json] [--filter name] [--seed n] <file-or-dir>...   run tests
kelp bench <file-or-dir>...                      run benchmarks
kelp emit --out <dir> <Main.kelp>                emit Go only
kelp fmt [--check] <file-or-dir>...              rewrite files in canonical form
kelp doc <Module>                                print a module's visible API
kelp deps                                        add missing Go modules to go.mod
kelp compile-module ...                          compile one module

Every command accepts -C <dir>, --timings and --no-cache.
```

### Formatter

`kelp fmt` rewrites source into one canonical layout, 100 columns wide, so that layout is never
a decision for the author and diffs contain only real changes. It is
idempotent, preserves comments, never changes the parse tree, and has no
options. `--check` exits non-zero and lists the files that would change;
`nix flake check` runs it over the standard library and the examples.

### Dependencies

There is no package registry. Go packages come from the project's `go.mod`
and JavaScript packages from `package.json`. Packages written in Kelp are
pinned by git revision and content hash in a small manifest, in the manner of
flake inputs (section 13). Wrapper libraries declare their Go modules as
described in section 17.

### Diagnostics

Every diagnostic has a stable code (`E0001`...), a severity, a primary span
(file, start and end line and column), a message, optional notes and related
spans, and where possible a fix as text edits. `--json` prints one JSON
object per diagnostic per line, and nothing else, on stdout. The human format
is `file:line:col: error[E0001]: message`. The compiler reports all errors it
can find in one run rather than stopping at the first. There are no warnings:
every diagnostic is an error.

### Tests

A test is a top-level function with no parameters whose requirements include
`Test`; its name is the test's name. `kelp test` runs every test of the given
modules. Tests run in source order; pure ones in parallel, ones with the `Go`
effect one at a time. `kelp test --filter` selects by name.

A test may require `Test`, `Go` and `Async`. One that requires `Async` is
not cached, because task scheduling is not deterministic.

A test with no requirement other than `Test` is pure; its result may be
cached (the cache can come after stage 0, but purity must already be computed
and reported). The pure-test cache lives in the project's output directory, is
keyed on the test's module, its imports, the standard library and the Go
dependencies, and is bypassed with `--no-cache`.

A failed `assert` fails the test and reports the location of the call;
`assertEqual` also shows both values. `assertNotEqual` exists, and each test
has a timeout. There are no setup hooks, no expected-failure marker and no
assertion messages. `kelp bench` runs benchmarks.

Property testing:

```
reverseTwiceIsIdentity[Test]() {
  forAll((Array<Int> items) -> assertEqual(Array.reverse(Array.reverse(items)), items))
}
```

Generators come from the type through a derived `Arbitrary` class, including
for functions; Go types need a written generator. A property runs 100 cases
by default, with sizes growing from small to large, and the count can be set
per call. Failing inputs are shrunk, the seed is reported, and
`kelp test --seed` replays it.

### Build modes

`kelp build` and `kelp test` make a development build; `kelp build --release`
makes a release build. The two have identical behaviour, which strictness and
purity guarantee; they differ only in how the program is compiled. That they
agree is the compiler's responsibility and is tested in this repository. A
project runs its tests once, in a development build.

| | Development | Release |
|---|---|---|
| Goal | Sub-second incremental builds | Run-time speed |
| Unit | One module at a time, against interfaces | The whole program |
| Type classes | Dictionaries | Specialized away |
| Polymorphism | Go generics where they can express it, boxed values where they cannot (higher kinds, open rows) | One copy per concrete type |
| Effects | Handler passed as a typed hidden argument | Calls to a statically known handler are direct calls; the rest as in development |
| Optimizations | Tail calls to loops, for a function calling itself and for functions calling each other | Inlining, specialization, fusion of pure array pipelines, match of known variant, in-place update of values proved unique |

### Performance requirements

The design in `doc/typed-representation.md` is approved, including that the
nil-able pointer layout of `Option` applies to release builds only and that
`abort` and higher-kinded code are slower in development builds.

The uniform boxed representation of stage 0 is a stepping stone; section 12
says which stage replaces it.

- Typed representation in both modes: `Int` is `int64`, `Float` is `float64`
  and so on with no boxing; `Array<Int>` is `[]int64`; closed records are Go
  structs with typed fields passed by value; tuples are structs; functions
  have typed parameters and results; pure functions take no hidden context.
  Monomorphic Kelp must compile to the Go a careful programmer would write.
- Variants, since Go has no compact tagged union:
  - all variants without fields: a small integer;
  - `Option` of a pointer-like type: a nil-able pointer, in release builds
    only;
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
- Benchmarks are part of the repository and of `nix flake check`. For each, a
  hand-written idiomatic Go version and a Haskell version (GHC `-O2`) are
  kept alongside. Targets for release builds: within 1.5x of the Go version
  on every benchmark, and no slower than the Haskell version on at least the
  service-shaped ones (parsing, JSON, maps, request handling). A benchmark
  that misses its target is a defect to be explained in
  `doc/measurements.md`, not accepted silently.

## 11. Stage 0 acceptance: the vertical slice

1. `examples/hello/Main.kelp` prints a line using a Go package.
2. `examples/users/` contains the `Users` effect example: `rename` and
   `create` as in the design discussion, an in-memory handler built on
   `State`, and tests that pass under `kelp test`, including a failing-path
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
   `kelp build` and for a rebuild after a one-line edit of the `users`
   example, split into Kelp's own time and `go build`'s time.

## 12. Plan

Projects are rewritten in Kelp only after stage 8; the one exception is the
small tool of stage 3. Every stage includes its
own tests and fuzzing and ends with `nix flake check` green and no known
bugs; nothing is left to a final hardening pass.

| # | Stage | Done when |
|---|---|---|
| 0 | Vertical slice (section 11) | Done |
| 1 | Typed foundation: 64-bit `Int` with `Int32`; distinct declared types with their conversions and recursion; trailing commas accepted; the syntax revision (result type first, `()` for `Unit`, requirements in brackets after the name, one form for products, in parentheses, with `...` for the rest, variants separated by `|`, `_` for private names in place of `export`); then typed, unboxed code in development builds, and the boxed emitter is deleted | All tests pass on typed code only |
| 2 | Language completeness: numeric types and `Char`, derivation with `Each`, automatic `Eq`/`Ord`/`Show`, `Lazy`, the approved checker rules | Every construct in this document has conformance tests |
| 3 | Standard library, including decoder depth limits, `Debug.log`, and `finally` and `using` for abort, failure and crash | Tested, and used by the examples, including one small real tool written in Kelp and kept in `examples/`, whose purpose is to change the language where use shows it is wrong |
| 4 | Complete Go interop: the coverage list of section 9, purity, cgo | A corpus of widely used Go modules imports with no member unavailable |
| 5 | Concurrency: structured concurrency, channels, goroutines; cancellation and `abort` from inside a task; crashes failing the task and `Task.attempt`; the `State` lock and its elision; `Atom`, transactions, `retry()` and failing transactions; `finally` and `using` completed for cancellation | Concurrent examples pass under Go's race detector |
| 6 | Release builds: specialization, inlining, fusion, direct handler calls, in-place update including maps | The benchmark targets of section 10 hold in `nix flake check`; this repository's own conformance programs are built in both modes and give identical results |
| 7 | Tooling: pure-test cache, property testing, the `lib/` mechanism, per-module Nix derivations, `kelp doc`, `kelp deps`, `kelp bench` | Green on Linux and macOS; incremental build time measured on a large synthetic codebase |
| 8 | Skills | The skills describe the finished language and are its reference |

Kelp is written by agents, so the skills are the language's documentation;
there is no separate reference manual and no reference application. `lib/`
starts empty and is populated by the rewrites that need each wrapper.

Requirements of stages 1 to 7, and where each is specified:

- Performance: the typed representation, the variant layouts, release builds
  with whole-program specialization, and the benchmark suite with its Go and
  Haskell counterparts (section 10, "Build modes" and "Performance
  requirements"). Stage 1 replaces the uniform boxed representation of stage
  0 with the typed one, and is measured.
- Complete Go coverage, purity and cgo (section 9).
- Structured concurrency (section 15).
- The pure-test cache and property-based testing (section 10, "Tests").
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

## 13. Later

The manifest for third-party Kelp packages, the JavaScript backend,
self-hosting.

## 14. Limitations

No limitation, deferral or unsupported case is written into this document,
the code or an engineer's brief until the owner has approved it. Anything
that cannot be supported is reported as an open question with what it would
take. Every known limitation is listed here.

Approved for now:

- Stage order: stages 1 to 8 of section 12 and the items of section 13 are not
  built yet.
- Type classes take one parameter. Associated types or more parameters
  remain possible if a need shows up.
- Local bindings are not generalized.
- Top-level constants must be pure.
- Functions are not curried.
- Instances cannot be declared for anonymous record types; declare the type.
- Handlers have no state of their own; they use the `State` effect.
- `assertEqual` compares and prints structurally.
- Hand-written Go cannot call Kelp code; Kelp calls Go, not the reverse.
- A type parameter that is used nowhere cannot have a higher kind.
- Local functions cannot be mutually recursive.
- No index syntax (`Array.get` returns an `Option`), no tuple field access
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
- `kelp` never downloads Go modules; Nix or `go mod download` provides them.
- No language server, REPL or debugger; agents use `kelp check --json` and
  `kelp doc`.
- Go workspaces are not supported.
- Cycle detection between constants is cautious: a function that mentions a
  constant inside a lambda it never calls still counts as depending on it.
- Two crashes cannot be contained and end the process: a stack overflow,
  and a panic in a goroutine that a Go library started itself. Go offers no
  way to recover from either.
- No sequencing sugar for `Monad`; chains use `flatMap` and pipes, and
  effects cover most sequencing.
- No user-defined operators; the operator set is fixed.
- One `Go` effect covers every impure Go call; wrappers define precise
  effects of their own.
- The syntax is frozen once the first real project has been rewritten in
  Kelp, not before; use is allowed to change it until then.
- An instance head must be a constructor applied to distinct variables.
- A local binding's type annotation cannot introduce new type variables.
- A match on numbers or strings always needs an `else` arm.

Awaiting the owner's decision:

- None.

## 15. Concurrency

```
(User, User) both[Async, UsersRepository]() {
  scope(() -> {
    a = spawn(() -> load("1"))
    b = spawn(() -> load("2"))
    (await(a), await(b))
  })
}
```

### Scopes and tasks

A scope waits for all its tasks; if one fails, its siblings are cancelled.
Helpers: `Task.all`, `Task.race`, `Task.timeout`. A task inherits the
handlers in scope where it was spawned, except `State`, which cannot cross
tasks; section 7 ("Handlers and tasks") describes the lock on shared `State`
and an `abort` reached from inside a task. `await` re-raises a task's failure.

### Cancellation

Go cannot interrupt a running goroutine, so the compiler makes cancellation
cooperative without the author writing anything. The scope's context travels
with the `Async` handler as a hidden argument. It is supplied automatically to
any Go function whose first parameter is a `context.Context`, which therefore
does not appear in the Kelp signature. A task checks for cancellation at every
effect operation, every Go call, and every loop iteration in code that
requires `Async`.

### Crashes

Crashes fail the task, not the process: a crash fails the current task,
exactly as a Go panic does. A crash carries a message and its location. A
crash happens only on integer division by zero, a failed nil check at the Go
boundary, a literal or explicit `fromInt` out of range at run time,
`unreachable`, forcing a lazy value from inside itself, `retry()` in a
transaction that has read nothing, a Go panic inside a Go call, a stack
overflow, a panic in a goroutine that a Go library started itself, or a
compiler bug. The stack overflow and the library goroutine's panic cannot be
contained and end the process (section 14).

`Task.attempt(() -> ...)` runs a function as a task and returns
`Result<Crash, a>`, so a server can isolate each request. A crash that reaches
`main` prints its message and location to standard error and exits with
status 1.

### Cleanup

`finally(action, cleanup)` and `using(acquire, release, use)` run the cleanup
whether the action finishes, aborts, fails, crashes or is cancelled. Cleanup
runs with cancellation switched off: its effect operations do not check for
it, and Go calls inside it receive a context that is not cancelled.
`Task.timeout` still works inside cleanup, so cleanup can bound itself.

### Channels

Channels: `Chan.make`, `send`, `receive` (returns `None` when closed),
`close`, `select`. `select` is a function taking a list of cases. Go
channels map to `Chan<a>` (section 9).

### Shared state

`Atom<a>` for a single value, updated atomically with a function, and
transactions for anything larger. `Transaction` is an effect whose operations
read and write transactional references; `atomically(() -> ...)` runs a
function that may require only `Transaction` and `Fail<e>`. A failure
discards every write the transaction made and comes out of `atomically` as an
ordinary failure. A crash or a cancellation discards them too: nothing
commits unless the transaction finishes normally. Nothing else is allowed
inside, so re-running it on conflict is always safe, as the types guarantee.

`retry()` is an operation of `Transaction`: it abandons the attempt and
blocks until something the transaction read has changed, then runs it again,
so a queue can wait for an item without polling. A `retry()` in a transaction
that has read nothing is a crash, since it could never wake.

## 16. Standard library

A real standard library written in Kelp: persistent `Map` and `Set`,
`String`, `Array`, `Option` and `Result` helpers, and JSON, calling Go
underneath where the Go function is pure.

- Functions are named briefly and qualified by module (`Array.map`,
  `Map.insert`, `String.split`); the prelude's `arrayLength` and similar
  names are renamed to match. Lookups that can miss return `Option`
  (`Array.get`). The ways a program can crash are listed in section 15.
- Modules: `Prelude`, `Array`, `Map`, `Set`, `String`, `Char`, `Bytes`,
  `Json`, `Lazy`, `Task`, `Test`, `Go`, `Bits`, `Debug`, `Process`, and one
  per numeric type (`Int`, `Int32`, `Float` and the rest).
- Classes: `Eq`, `Ord`, `Show`, `Hash`, `Num`, `Append`, `Empty`, `Functor`,
  `Applicative`, `Monad`, `Foldable`, `Traversable`.
- `Map` and `Set` are hashed and iterate in insertion order, so results are
  deterministic; `SortedMap` and `SortedSet` are ordered by key. `Map` and
  `Set` are written in Kelp on one native array primitive; natives never take
  class dictionaries. There are no map or set literals;
  `Map.fromArray([("a", 1)])`.
- `Json.decode` and `Json.encode` work on any type through derivation and
  fail with `Fail<JsonError>`. Every recursive decoder, JSON first, has a
  depth limit with a default and a way to set it, because a stack overflow
  cannot be contained.
- Strings: length and indexing count characters, ordering is by character,
  and there is no normalization. Invalid bytes arriving from Go are replaced
  with U+FFFD at the boundary.
- `Debug.log(value)` prints a value and returns it. It is a compile error in
  a release build.
- Integer division helpers are in section 6 ("Numbers"), `finally` and
  `using` in section 15 ("Cleanup"), `Process` in section 3, `Secret<a>` in
  section 8, `Std.Go` in section 9.

## 17. Tooling

- `kelp doc` prints the signatures and documentation comments of a module's
  visible names.
- Cross-compilation passes the target through to Go.
- The file that keeps Go dependencies of generated code visible to Go's tools
  is generated, not written by hand.

### Wrapper libraries

Official wrapper libraries live in `lib/` in this repository, as modules
under `Lib.*` (`Lib.Sqlite`, `Lib.Telegram`), and ship with the compiler as a
source root next to the standard library, so a project needs no manifest to
use them. `Lib.*` is reserved like `Std.*`, and wrappers are versioned with
the compiler. Each wrapper declares the Go modules and versions it needs in a
`go.mod` fragment beside its source; `kelp` checks the project's `go.mod`
against them, and `kelp deps` adds missing ones to the project's `go.mod`. A
wrapper exposes only Kelp types and effects; no Go type appears in its public
API.

### Per-module Nix

`kelp.lib.buildProgram { src = ./.; main = "Main"; }`. Nix reads each file's
import header and makes one derivation per module, which outputs the
interface, the Go source and the compiled Go archive; a final derivation
links. Each pure test is its own check. Go dependencies are vendored and
compiled once. The inner edit loop stays `kelp build`.

### Skills

Five skill directories in this repository: general, wrapper writing,
rewriting from Haskell, rewriting from Go, and contributing. Every code sample
in them is compiled by `nix flake check`. The general skill warns against
doing slow work in an arm that uses `State`.
