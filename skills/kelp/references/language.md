# Types, functions and modules

For the exact form of a declaration, a pattern, a lambda, a literal or an import. Effects are in
`effects.md`, classes in `classes.md`.

## Declaring and building types

```kelp
// One variant: the type and its constructor share a name.
type User(String id, Int age)

type Email(String)

// Several variants. A variant without fields has no parentheses.
type Shape = Circle(Float radius) | Rect(Float width, Float height) | Dot

type Tree<a> = Leaf | Node(Tree<a> left, a value, Tree<a> right)

// An alias is the same type under another name.
type Point = (Int x, Int y)

Int limit = 10

// Lower-case type names are type variables; they are not declared.
Int depth(Tree<a> tree) {
  match tree {
    Leaf -> 0,
    Node(left, right, ...) -> 1 + left.depth().max(right.depth())
  }
}

building[Test]() {
  user = User(id = "1", age = 30)
  // `...user` supplies the fields not given; a bare name means `age = age`.
  age = user.age + 1
  older = User(...user, age)
  User(id, ...) = older
  Test.assertEqual("1", id)

  // Unnamed fields go by position, named ones by name, never by position.
  Email(text) = Email("a@b.c")
  Test.assertEqual("a@b.c", text)

  // Tuples and anonymous records need no declaration.
  (number, word) = (1, "one")
  Point origin = (x = 0, y = 0)
  moved = (...origin, x = number)
  Test.assertEqual((1, 3), (moved.x, word.length()))
  Test.assertEqual(1, Node(left = Leaf, value = 1, right = Leaf).depth())
}
```

Rules that bite:

- A product has named fields or one unnamed field. `type Pair(Int, Int)` is an
  error; name them.
- A bare name stands for a field only after a type's name, whose declaration says which fields there
  are: `User(id, age)`. `(id, age)` is a tuple, and the record `(id = id, age = age)`. The order in
  which a record's fields are written means nothing: shown and in JSON they come by name.
- `User("1", 30)` is an error: `User(id = "1", age = 30)`. This holds for one
  named field too: `type Money(Int cents)` is built `Money(cents = 5)`, while
  `type Email(String)` is built `Email("a@b.c")`.
- A field's bare name is the binding: `User(id, ...)` binds `id`. If `id` is
  already bound, rename: `User(id = other, ...)`.
- A constructor with one unnamed field is a function (`xs.map(Some)`);
  one with named fields is not: `(id) -> User(id, age = 0)`.
- Leaving a field out of a pattern needs `...`; `Circle(...)` ignores them all,
  also when there is one: `Circle(_)` is an error for a named field.

## Functions, blocks, `match`

```kelp
import Std.Array
import Std.Int
import Std.String

// Parameter and result types are always written on top-level functions.
Int total(Array<Int> numbers) {
  numbers.fold(0, (sum, n) -> sum + n)
}

// A function type is the declaration with `fn` for the name.
Array<Int> twice(Array<Int> numbers, Int fn(Int) change) {
  numbers.map((n) -> change(change(n)))
}

String size(Array<String> items) {
  match items {
    [] -> "none",
    [only] if only != "" -> "just ${only}",
    [first, ...rest] -> "${first} and ${rest.length()} more"
  }
}

// The one `...` may stand anywhere: `[first, ..., last]`.
String list(Array<String> items) {
  match items {
    [...before, last] if before != [] -> "${String.join(before, ", ")} and ${last}",
    else -> String.join(items, "")
  }
}

String weekend(Int day) {
  match day {
    6 | 7 -> "yes",
    else -> "no"
  }
}

// Recursion replaces loops. A tail call to a known function never grows the stack.
Int digits(Int n, Int count) {
  if n < 10 && n > -10 { count + 1 } else { digits(n / 10, count + 1) }
}

tour[Test]() {
  add = (Int a, Int b) -> a + b
  // A block of steps: each binding, then the value.
  result = {
    base = add(1, 2)
    base * 10
  }
  Test.assertEqual(30, result)
  Test.assertEqual([3, 4], twice([1, 2], (n) -> n + 1))
  Test.assertEqual(6, total(Array.range(1, 4)))
  Test.assertEqual("just a", size(["a"]))
  Test.assertEqual(3, digits(512, 0))
  // Chains of `Option` or `Result` go through `option.flatMap`.
  Test.assertEqual(Some(3), Int.parse("6").flatMap((n) -> n.divide(2)))
  Test.assertEqual(Some([1, 2]), ["1", "2"].traverse(Int.parse))
}
```

- A step that is not last and is not a binding must return nothing. Discard a
  value with `_ = f()`, also as the last step: the block then gives nothing.
- Literals: `'a'` is a `Char`; strings escape `\n \t \r \" \\ \$ \0 \u{1F600}`.
  The text between `"""` and `"""` starts on the line after the first and ends on
  the line before the second, whose indentation is taken off every line.
- `"${value}"` uses `Show`, except that a `String` goes in as it is. A `Char`
  therefore appears in quotes; `String.fromArray([c])` is its text.
- `if` without `else` only when it returns nothing. There is no `return`: two steps end a block
  early, `with require(holds, () -> other)` and `with value = option.orEnd(() -> other)` (`style.md`).
- The last arm is `else -> ...`, or `else name -> ...` to use the value. `_` and
  `else _` are errors, in a handler too.
- `match` must cover every case. Guards (`if`) work on pattern arms; they are
  pure, and do not count towards coverage.
- No partial application or composition: write a lambda. After its `->`, and after that of an
  arm, stands one expression; steps need braces, `(x) -> { ... }`.
- The parameters of a lambda have types all or none: `(Int a, Int b) -> a + b` where it gets
  a name, `(a, b) -> a + b` where a function takes it.
- What you pass to `xs.map`, `xs.filter`, `xs.fold` and the like may
  have effects and fail; it runs on the items in order, and the first failure ends
  it: `rows.map(parseRow)` where `parseRow` requires `Fail<BadRow>`.
  `xs.traverse` is only for a function that returns an `Option` or
  `Result`.
- A lambda may take its parameter apart as a binding does: a tuple,
  `((name, count)) -> "${name}: ${count}"`, in a fold `(sum, (index, line)) -> ...`,
  or a type with one variant, `(User(id, ...)) -> id`. `(a, b) -> ...` is a
  function of two arguments. A parameter with a type is one name, `((Int, Int) pair) ->`,
  taken apart in the body.
- A top-level function takes names only: `String format(Money money)`, never
  `String format(Money(cents))`.
- A parameter that is not used is `_`, as often as needed: `Int first(Int n, Int _)`,
  `toJson(value, _)` in an instance.
- A lambda whose parameter's fields are read before anything says its type states
  it: `(BadRow bad) -> "line ${bad.line}"`.
- `Int` is 64-bit and wraps. `/` and `%` by zero crash; `Int.divide` returns an
  `Option`. Numbers never convert by themselves: `Float.fromInt(n)`.
- A literal takes the type expected of it: `Int32 small = 5`, `Float x = 2`. Where nothing says
  one, `5` is an `Int` and `1.5` a `Float`. `1_000_000` is easier to read.

## Modules

A file is a module; `Shop/Cart.kelp` is `Shop.Cart`. Imports come first.
Functions and constants are always written with their module
(`Cart.total`); a list in parentheses brings only types, classes and effects
into scope, and each one you name bare must be in it: `Instant` in a signature
needs `import Std.Time (Clock, Instant)`, and `instance ToJson<Id>` needs
`import Std.Json (ToJson)`. A listed type brings its variants, so matching on
`Paid` needs its type in the list; otherwise write `Shop.Cart`,
`Lending.UnknownBook(...)`. A long list may go on over several lines. `Std.Prelude` alone is
imported for you.

```kelp shop/Shop/Cart.kelp
/// A shopping cart.

/// Only this module can build or open an opaque type.
opaque type Cart(Array<Int> prices)

Cart empty = Cart(prices = [])

Cart add(Cart cart, Int price) {
  Cart(prices = cart.prices ++ [price])
}

Int total(Cart cart) {
  cart.prices.sum()
}
```

```kelp shop/Main.kelp
import Shop.Cart (Cart)
import Std.Process as P

Cart filled() {
  Cart.empty.add(2).add(3)
}

main[Go]() {
  P.print("${filled().total()}")
}

adds[Test]() {
  Test.assertEqual(5, filled().total())
}
```

`main` is in the module you run and is `main[Go]()`: no parameters, no result.
`Process.arguments()` and `Process.exit(code)` give arguments and status.
