# Compile errors and their fixes

`kelp check` prints `file:line:column: error[CODE]: message`, often with a note
and a fix; `--json` gives one object per error. Fix the first one first: later
errors may follow from it. There are no warnings.

Contents: syntax (E01xx), names (E02xx), types (E03xx), effects (E04xx), Go
(E05xx).

## Syntax

`let`, `=>`, `export`, `->` before a result type: E0123. Colons: E0115.
Semicolons: E0110.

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

E0200, unknown name. A module's function needs both the import and the prefix.

```kelp error=E0200
Int f(Array<Int> xs) {
  Array.length(xs)
}
```

E0203, the module has no such function. Run `kelp doc`. Mapping is
`Functor.map`, folding `Foldable.fold`:

```kelp error=E0203
import Std.Array

Array<Int> f(Array<Int> xs) {
  Array.map(xs, (x) -> x + 1)
}
```

```kelp
Array<Int> f(Array<Int> xs) {
  Functor.map(xs, (x) -> x + 1)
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
`Time.format`, so one line is enough:

```kelp error=E0202
import Std.Time (Clock)
import Std.Time

Int one = 1
```

When the import is what is missing, the note says so, and `--json` carries the
edit:

- `Array.length(xs)` without the module: add `import Std.Array`. The same holds
  for `String`, `Char` and the number types.
- A type, class or effect of an imported module, written bare and not listed:
  add it to the import's list, `import Std.Chan (Chan)`,
  `import Std.Json (Json, ToJson)`.

The other notes of E0200 guess. `Lines is not a module ... import Std.Lines` for
a module of your own means `import Lines`.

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
  getOr(Int.parse(text), 0)
}
```

E0304, no instance. `"n = " + n` is a `+` on strings: interpolate. An opaque
type derives nothing:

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

`expected Array<A>, found Array<Array<?a>>` at `Traversable.traverse`: the function
does not return an `Option` or `Result`. For one with effects or `Fail`, use
`Functor.map`.

E0305, ambiguous type: nothing says which type is meant. Bind it with a type; give
a lambda's parameter one, `(BadRow bad) -> bad.line`.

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
`Map.insert(ages, "Ann", 3)` changes nothing and returns a new map, so give that a
name, `ages2 = ...`. `Chan.send` and `Task.start` return nothing.

```kelp error=E0306
Int f(Int x) {
  x + 1
  x
}
```

E0308, no such field. There are no methods on Kelp values: `xs.length` is
`Array.length(xs)`.

`no instance Show<fn()>, which the field onClick of Button needs`: a part has no
instance, so nothing is derived; write the instance. E0207 `orphan instance`: an instance lives in the module of its class or
of its type, so write `instance Arbitrary<Expr>` next to `type Expr`.

E0313 / E0309: an instance defines a method its class lacks, or misses one.

E0315, a named field given by position:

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

E0400, an effect is used and not listed. Add it to the brackets of the
function and of its callers, or handle it with a `match`. A call into Go needs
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

"The Log of the function given to `run` is a second one": `run` requires `Log` itself
and gives its action a row variable that hides the action's `Log`, so there are two,
and each wants a handler. A handler that needs what its action needs names it on both
sides, in its own brackets and in those of the parameter:

```kelp
effect Log {
  write(String line)
}

effect Store {
  String read(String path)
}

// Without the Log in fn[Store, Log, r], an action that writes would bring its own.
a run[Log, r](a fn[Store, Log, r]() action) {
  match action() {
    Store.read(path) -> {
      Log.write("reads ${path}")
      "text"
    }
  }
}

String opened[Log]() {
  run(() -> {
    Log.write("opens")
    Store.read("a")
  })
}
```

`Go` and `Async` are there once however often they are named. A function in a field is
the same, `fn[Log, r](a fn[Store, Log, r]()) handle`, and the type it is in then leaves
`Log` out of `r`: `Handler<[]>`.

E0409: two effects of one name could be meant, as when `try` gets a function that
fails in two ways. State the type of the result; the other failure goes on.

```kelp error=E0409
import Std.Int

Int parsed[Fail<String>, Fail<Int>](String text) {
  if text == "" { fail(0) }
  orFail(Int.parse(text), "not a number")
}

Bool isGood[Fail<String>, Fail<Int>](String text) {
  match try(() -> parsed(text)) {
    Ok(_) -> True,
    Err(_) -> False
  }
}
```

```kelp
import Std.Int

Int parsed[Fail<String>, Fail<Int>](String text) {
  if text == "" { fail(0) }
  orFail(Int.parse(text), "not a number")
}

Bool isGood[Fail<Int>](String text) {
  Result<String, Int> result = try(() -> parsed(text))
  match result {
    Ok(_) -> True,
    Err(_) -> False
  }
}
```

E0401: the handling `match` lacks an arm for an operation of the effect.
E0402: `abort` outside an operation arm. E0404: a test requires more than
`Test` and `Go`; handle the effect inside the test. E0406: a constant with
effects; make it a function.

E0450, a case is missing (named in the message). E0453, an arm nothing
reaches.

## Go

E0500: the package cannot be loaded (is `go` on `PATH`, is it in `go.mod`? Run
`nix run .#deps`). E0501 and after: no such member, or a member whose Go type Kelp
cannot hold (channels, for one); the message says why. `Go.update takes a
pointer`: a struct held by value is rebuilt, `P.T(...value, Field = x)`.
E0221: the construct is not supported; write it another way.
