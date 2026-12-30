# Compile errors and their fixes

`nix build .#check` prints `file:line:column: error[CODE]: message`, with notes and often a
`fix:`. A fix for names, types and effects was tried before it is offered: after it the error
is gone. It can have edits in several files, which belong together. `nix build .#check.results` gives one object
per error in `result/errors.jsonl`, with the edits in `fix.edits`. Fix the first one first: later errors may follow
from it. There are no warnings. This page is for what a message leaves open.

Contents: syntax (E01xx), names (E02xx), types (E03xx), effects (E04xx), Go
(E05xx).

## Syntax

`let`, `=>`, `export`, `->` before a result type, type variables in the brackets of a
function: E0123. Colons: E0115. Semicolons: E0110. E0100 also answers a step where an
expression has to stand: `() -> _ = f()` is `() -> { _ = f() }`.

```kelp error=E0123
Int f(Int x) {
  let y = x + 1
  y
}
```

```kelp
Int f(Int x) {
  y = x + 1
  y
}
```

E0120, a bare name or `_` as a whole arm. Write `else`:

```kelp error=E0120
Int f(Int x) {
  match x {
    0 -> 1,
    n -> n
  }
}
```

```kelp
Int f(Int x) {
  match x {
    0 -> 1,
    else n -> n
  }
}
```

E0114, `else` on its own line: write `} else {`.

```kelp error=E0114
Int f(Bool b) {
  if b {
    1
  }
  else {
    2
  }
}
```

E0107, a block ends with a binding: its value is its last expression, so nothing
could use the name. Only `_ = step` may be last, and the block then gives nothing.

```kelp error=E0107
Int double(Int x) {
  result = x * 2
}
```

```kelp
Int double(Int x) {
  x * 2
}
```

E0105: an import after a declaration; imports come first. E0123 also answers
constructs that Kelp lacks (`return`, `for`, `xs[0]`, `where`) and names what to
write instead; read its note.

## Names

E0200, unknown name. A function that is called through its module needs both the import and the prefix.

```kelp error=E0200
Array<Int> f() {
  Array.range(0, 3)
}
```

E0203, the module has no such function. Look in `nix build .#doc`. Mapping is
a method of a class, called after a dot:

```kelp error=E0203
import Std.Array

Array<Int> f(Array<Int> xs) {
  Array.map(xs, (x) -> x + 1)
}
```

```kelp
Array<Int> f(Array<Int> xs) {
  xs.map((x) -> x + 1)
}
```

A type, class or effect of another module written bare must be in the import
list:

```kelp error=E0200
import Std.Time (Clock)

Instant start() {
  Time.fromUnix(0)
}
```

```kelp
import Std.Time (Clock, Instant)

Instant start() {
  Time.fromUnix(0)
}
```

E0202, two imports under one name. `import Std.Time (Clock)` already gives
`Time.format`, so one line is enough; of two modules, one gets another name with `as`. When the import is what is missing, the note
says so:

- `Array.range(0, 3)` without the module: add `import Std.Array`. The same holds
  for `String`, `Char` and the number types. What is called after a dot needs no import.
- A type, class or effect of an imported module, written bare and not listed:
  add it to the import's list, `import Std.Chan (Chan)`,
  `import Std.Json (Json, ToJson)`.

The other notes of E0200 guess. `Lines is not a module ... import Std.Lines` for
a module of your own means `import Lines`.

E0224, an import that nothing uses: remove it, as the fix does. What is called after a dot,
`xs.length()`, needs none. A module tells of it when it has no other error.

E0411, an effect in the brackets that nothing in the function needs: take it out, as the fix does.
`Go` that comes with an alias of yours goes out of the alias, and beside it (`[Serving, Go]`) in
the functions that need it. When a handler needs the `Go`, as `Random.run` does, require its effect
instead and run the handler in `main`.

E0214, a name bound twice. Choose a new name.

`the effect Test has no operation forAll`: add `import Std.Test`.

## Types

E0300, type mismatch. An `Option` is not its value:

```kelp error=E0300
import Std.Int

Int f(String text) {
  Int.parse(text)
}
```

```kelp
import Std.Int

Int f(String text) {
  Int.parse(text).getOr(0)
}
```

E0304, no instance. `"n = " + n` is a `+` on strings: interpolate. An `Option` or a task
in a sum is not its value: `x.getOr(0)`, `task.await()`. An opaque type derives
nothing:

```kelp error=E0304
opaque type Token(String text)

Bool same(Token a, Token b) {
  a == b
}
```

```kelp
opaque type Token(String text)

// Without a body: the derived instance, chosen on purpose.
instance Eq<Token>

Bool same(Token a, Token b) {
  a == b
}
```

`expected Array<A>, found Array<Array<?a>>` at `xs.traverse`: the function
does not return an `Option` or `Result`. For one with effects or `Fail`, use
`xs.map`.

E0305, ambiguous type: nothing says which type is meant. Bind it with a type; give
a lambda's parameter one, `(BadRow bad) -> bad.line`. A number alone is no such case: it
is an `Int`, or a `Float` with a point.

```kelp error=E0305
Bool f() {
  Bounded.minimum() == Bounded.maximum()
}
```

```kelp
Bool f() {
  Int low = Bounded.minimum()
  low == Bounded.maximum()
}
```

E0306, result discarded: a step that is not last has a value. When the step acts,
use the value or write `_ = step`. When it has no effects it did nothing at all:
`ages.insert("Ann", 3)` changes nothing and returns a new map, so give that a
name, `ages2 = ...`. `channel.send` and `Task.start` return nothing.

```kelp error=E0306
Int f(Int x) {
  x + 1
  x
}
```

E0308, no such field, or nothing of that name to call: `x.f(y)` finds functions of the module of
`x`'s type and methods of classes in scope. The note says where the function is, if anywhere.
E0206 after a dot: two of them fit, so write out the one that is meant, `Cart.total(cart)`.

`no instance Show<fn()>, which the field onClick of Button needs`: a part has no
instance, so nothing is derived; write the instance. E0207 `orphan instance`: an instance lives in the module of its class or
of its type, so write `instance Arbitrary<Expr>` next to `type Expr`.

E0313 / E0309: an instance defines a method its class lacks, or misses one.

E0315, a named field given by position. In a pattern that needs no field, `User(...)`:

```kelp error=E0315
type User(String id, String name)

User f() {
  User("1", "Ann")
}
```

```kelp
type User(String id, String name)

User f() {
  User(id = "1", name = "Ann")
}
```

E0119, a parameter without a name: a function takes no patterns, `format(Money(cents))` is
`format(Money money)`. The errors that follow in other files go away with it.

E0134, a type inside a pattern: `(Int a, b) = pair` is not allowed. Bind the pair
first, or each part.

E0314: a field left out of a pattern or a value; in a pattern add `...`.

## Effects

E0400, an effect is used and not listed. The message names every function between this
one and the place that has the effect or has to handle it, `main` or a test: add it to
all of them, as the fix does, or handle it further in (`effects.md`, `failures.md`). A call into Go needs
`Go` unless the compiler proves the function pure. In the function given to
`mapError`, which is pure, nothing can be added: use `match try(...)`. In a
handler's arm, let the function it calls handle the failure instead of adding
`Fail` around the `match`.

```kelp error=E0400
effect Log {
  write(String line)
}

greet() {
  Log.write("hi")
}
```

```kelp
effect Log {
  write(String line)
}

greet[Log]() {
  Log.write("hi")
}
```

"A second one" of an effect: `effects.md`, "A handler that needs what its action needs".
E0409, two effects of one name could be meant: `failures.md`, "Two failures where one is
meant".

E0401: the handling `match` lacks an arm for an operation of the effect.
E0402: `abort` outside an operation arm. E0404: a test requires more than
`Test` and `Go`; handle the effect inside the test. E0406: a constant with
effects; make it a function.

E0450, a case is missing (named in the message). E0453, an arm nothing
reaches.

## Go

E0500: the package cannot be loaded (is `go` on `PATH`, is it in `go.mod`?
`project.md`). E0501 and after: no such member, or a member whose Go type Kelp
cannot hold (channels, for one); the message says why. `Go.update takes a
pointer`: a struct held by value is rebuilt, `P.T(...value, Field = x)`.
E0221: the construct is not supported; write it another way.
