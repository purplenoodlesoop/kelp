---
name: kelp
description: How to write, test and fix Kelp, the pure functional language with effects in signatures that compiles to Go. Use it whenever a task involves a .kelp file, the `kelp` command, a Kelp compile error (E0xxx), or writing anything "in Kelp", even a tiny program. Kelp is new and looks like Go, Rust and Haskell but is none of them, so do not write it from memory.
---

# Kelp

A pure, strict, statically typed language that compiles to Go. There is no
mutation, no loop, no `return`, no `null` and no exception. A function lists
everything it may do in brackets; no brackets means it is pure.

Also read, when you need them:

- `references/library.md`: every standard module and what is in it. Read it
  before you write any code.
- `references/programs.md`: the shape of a program that keeps state and reacts to
  events (a server, a daemon, a bot). Read it before designing one.
- `references/testing.md`: properties, generators, fakes, benchmarks.
- `references/concurrency.md`: tasks, channels, shared state.
- `references/json-and-log.md`: JSON and logging.
- `references/errors.md`: compile errors, their causes and fixes.
- `references/derivation.md`: writing a class that every type gets by itself.
- `references/go.md`: calling Go packages, for wrapper modules.

Every Kelp sample in this skill is compiled and tested.

## Working

A project is a Nix flake; each `.kelp` file in it is a module. Start one with

```sh
nix flake init -t github:purplenoodlesoop/kelp   # then name it in go.mod
git init && git add .                            # a flake sees only tracked files
nix develop                                      # a shell with kelp and go
```

Its `flake.nix` is one call, and there is no other way to set up or build:

```nix
outputs = { kelp, ... }: kelp.lib.project {
  src = ./.;
  main = "Main";      # or { server = "Server"; ctl = "Ctl"; }; a library has none
  packages = [ ];     # other Kelp projects, taken as flake inputs
};
```

In the shell, `kelp` is the edit loop. Write, `kelp check`, fix the first error,
repeat:

```sh
kelp check                  # type-check the project; --json for one object per error
kelp test                   # run every test; --filter Name
kelp run Main.kelp -- a b   # build and run
kelp build -o jobs Main.kelp   # only build, to run it as a process of its own
kelp fmt .                  # the one layout; run it before you finish
kelp doc Std.String         # signatures and documentation of a module (or your own)
```

Nix does the rest: `nix build` the program (`.#release` for a release),
`nix flake check` every test, the types and the layout, `nix run .#deps` after
importing a new Go package or a wrapper library that needs one. `_kelp/` holds caches; git ignores it.

## A whole program

```kelp
import Std.Array
import Std.Int
import Std.Process
import Std.String

type Account(String owner, Int cents)

type Withdrawal = Done(Account account) | Short(Int missing)

Withdrawal withdraw(Account account, Int cents) {
  if cents > account.cents {
    Short(missing = cents - account.cents)
  } else {
    Done(account = Account(...account, cents = account.cents - cents))
  }
}

String describe(Withdrawal outcome) {
  match outcome {
    Done(account) -> "${account.owner} has ${account.cents}",
    Short(missing) -> "short by ${missing}"
  }
}

main[Go]() {
  amounts = Array.filterMap(Process.arguments(), Int.parse)
  account = Account(owner = "Ann", cents = 100)
  Foldable.forEach(amounts, (amount) -> Process.print(describe(withdraw(account, amount))))
}

overdraftIsRefused[Test]() {
  account = Account(owner = "Ann", cents = 100)
  Test.assertEqual(Short(missing = 1), withdraw(account, 101))
  Test.assertEqual("Ann has 60", describe(withdraw(account, 40)))
}
```

## Where habits from other languages fail

| You may write | Kelp |
|---|---|
| `x: Int`, `fn f() -> Int` | `Int x`, `Int f()`: type first, no colons |
| `let y = 1`, `x = x + 1` | `y = 1`; a name is bound once |
| `return`, early exit | the last expression is the value; nest `if`/`match`, or `fail` |
| `for`, `while` | `Foldable.fold`, `Functor.map`, `Array.filter`, or recursion |
| `xs.map(f)`, `xs.length` | `Functor.map(xs, f)`, `Array.length(xs)`; `.` reads record fields and calls methods on Go values only |
| `xs[0]` | `Array.get(xs, 0)`, an `Option` |
| `f(): ()` | a function returning nothing has no result type: `log(String line)` |
| `null`, `nil` | `Option`: `Some(x)` or `None` |
| `x => e`, `\x -> e` | `(x) -> e` |
| `;`, `else` on a new line | no semicolons; `} else {` on one line |
| `"a" + "b"`, `str(n)` | `"a" ++ "b"`, `"n is ${n}"` |
| `n -> ...` as last arm, `_ -> ...` | `else n -> ...`, `else -> ...` |
| `export`, `pub` | everything is visible; a leading `_` makes a top-level name private |
| `deriving` | no clause: `Eq`, `Ord`, `Show`, `Hash` are there by themselves |

## Types and products

```kelp
import Std.String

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
    Node(left, right, ...) -> 1 + Ord.max(depth(left), depth(right))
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
  Test.assertEqual((1, 3), (moved.x, String.length(word)))
  Test.assertEqual(1, depth(Node(left = Leaf, value = 1, right = Leaf)))
}
```

Rules that bite:

- A product has named fields or one unnamed field. `type Pair(Int, Int)` is an
  error; name them.
- `User("1", 30)` is an error: `User(id = "1", age = 30)`. This holds for one
  named field too: `type Money(Int cents)` is built `Money(cents = 5)`, while
  `type Email(String)` is built `Email("a@b.c")`.
- A field's bare name is the binding: `User(id, ...)` binds `id`. If `id` is
  already bound, rename: `User(id = other, ...)`.
- A constructor with one unnamed field is a function (`Functor.map(xs, Some)`);
  one with named fields is not: `(id) -> User(id, age = 0)`.
- Leaving a field out of a pattern needs `...`; `Circle(...)` ignores them all,
  also when there is one: `Circle(_)` is an error for a named field.

## Blocks, functions, `match`

```kelp
import Std.Array
import Std.Int

// Parameter and result types are always written on top-level functions.
Int total(Array<Int> numbers) {
  Foldable.fold(numbers, 0, (sum, n) -> sum + n)
}

// A function type is the declaration with `fn` for the name.
Array<Int> twice(Array<Int> numbers, Int fn(Int) change) {
  numbers |> Functor.map((n) -> change(change(n)))
}

String size(Array<String> items) {
  match items {
    [] -> "none",
    [only] if only != "" -> "just ${only}",
    [first, ...rest] -> "${first} and ${Array.length(rest)} more"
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
  // Chains of `Option` or `Result` go through `Monad.flatMap`.
  Test.assertEqual(Some(3), Int.parse("6") |> Monad.flatMap((n) -> Int.divide(n, 2)))
  Test.assertEqual(Some([1, 2]), Traversable.traverse(["1", "2"], Int.parse))
}
```

- A step that is not last and is not a binding must return nothing. Discard a
  value with `_ = f()`. A block ends with an expression, so when the discarding
  binding would be last, write `()` after it.
- Literals: `'a'` is a `Char`; strings escape `\n \t \r \" \\ \$ \0 \u{1F600}`.
  The text between `"""` and `"""` starts on the line after the first and ends on
  the line before the second, whose indentation is taken off every line.
- `"${value}"` uses `Show`, except that a `String` goes in as it is. A `Char`
  therefore appears in quotes; `String.fromArray([c])` is its text.
- `if` without `else` only when it returns nothing.
- The last arm is `else -> ...`, or `else name -> ...` to use the value. `_` and
  `else _` are errors, in a handler too.
- `match` must cover every case. Guards (`if`) work on pattern arms; they are
  pure, and do not count towards coverage.
- No partial application or composition: write a lambda.
- What you pass to `Functor.map`, `Array.filter`, `Foldable.fold` and the like may
  have effects and fail; it runs on the items in order, and the first failure ends
  it: `Functor.map(rows, parseRow)` where `parseRow` requires `Fail<BadRow>`.
  `Traversable.traverse` is only for a function that returns an `Option` or
  `Result`.
- A lambda may take its parameter apart as a binding does: a tuple,
  `((name, count)) -> "${name}: ${count}"`, in a fold `(sum, (index, line)) -> ...`,
  or a type with one variant, `(User(id, ...)) -> id`. `(a, b) -> ...` is a
  function of two arguments. A top-level function takes names only.
- A parameter that is not used is `_`, as often as needed: `Int first(Int n, Int _)`,
  `toJson(value, _)` in an instance.
- A lambda whose parameter's fields are read before anything says its type states
  it: `(BadRow bad) -> "line ${bad.line}"`.
- `Int` is 64-bit and wraps. `/` and `%` by zero crash; `Int.divide` returns an
  `Option`. Numbers never convert by themselves: `Float.fromInt(n)`.
- A literal takes the type expected of it: `Int32 small = 5`, `Float x = 2`.
  `1_000_000` is easier to read.

## Effects and handlers

An effect is a set of operations a function needs from its caller. It is the
way to talk to a database, a clock or a service: the logic stays pure and
testable, and only the handler touches the world.

```kelp
type User(String id, String name)

effect Users {
  Option<User> find(String id),
  save(User user)
}

type Missing(String id)

// Everything needed is in the brackets: effects and class constraints.
User rename[Users, Fail<Missing>](String id, String name) {
  user = match Users.find(id) {
    Some(found) -> found,
    None -> fail(Missing(id))
  }
  renamed = User(...user, name)
  Users.save(renamed)
  renamed
}

// A handler is a `match` with an arm per operation, `Effect.operation(args)`.
// An arm's value is what the operation returns to its caller. `abort` leaves
// the whole match instead. `else name` receives the normal result.
Result<Missing, User> renameIn(User only, String id, String name) {
  match rename(id, name) {
    Users.find(wanted) -> if wanted == only.id { Some(only) } else { None },
    Users.save(_) -> (),
    Fail.raise(error) -> abort Err(error),
    else renamed -> Ok(renamed)
  }
}

// A handler that keeps state uses `State`, run by `runState`.
(a, Array<User>) inMemory[r](Array<User> users, a fn[Users, r]() action) {
  runState(users, () -> match action() {
    Users.find(id) -> Foldable.find(State.get(), (user) -> user.id == id),
    Users.save(user) -> State.update((all) -> Foldable.fold(all, [user], (kept, other) ->
      if other.id == user.id { kept } else { kept ++ [other] }
    ))
  })
}

renaming[Test]() {
  ann = User(id = "1", name = "Ann")
  Test.assertEqual(Ok(User(...ann, name = "Anna")), renameIn(ann, "1", "Anna"))
  Test.assertEqual(Err(Missing(id = "2")), renameIn(ann, "2", "Bo"))
  (result, users) = inMemory([ann], () -> try(() -> rename("1", "Anna")))
  Test.assertEqual(Ok(User(...ann, name = "Anna")), result)
  Test.assertEqual([User(...ann, name = "Anna")], users)
}
```

- `r` in brackets is a row variable: "whatever else the action needs". A
  function that runs an action names it in both places, as `inMemory` does.
- An effect operation is always written with its effect: `Users.find(id)`. One that
  can fail returns a `Result`: an operation has no brackets of its own.
- A `match` that handles an effect needs an arm for each of its operations.
- `abort` is only valid in an operation arm, never inside a lambda.
- An arm runs outside the `match` it is in: when it fails itself, the `Fail.raise`
  arm beside it does not see that. Give the arm a function that handles its own
  failures.
- `State.get()`, `State.update(change)`, `State.modify((s) -> (result, new))`
  are all there is. There is no `State.set`.
- Built in: `Go` (impure calls into Go) and `Async` (tasks), which have no
  handler; `Fail<e>`, `State<s>`, `Test`, `Bench`. From the library: `Clock` (`Time.runClock`), `Random`
  (`Random.run`, `Random.runSeeded`).
- `type Storage = [Users, Fail<Missing>]` names a set of effects for brackets.
  A type can take such a set as an argument: `Route<[Users, Go]>`, `Route<[]>`.

## Failure

Expected failures are `Fail<YourError>`. A missing value is `Option`. A crash
(`unreachable("why")`, division by zero) is only for bugs.

```kelp
import Std.Int

type Invalid = NotANumber(String text) | Negative(Int value)

Int amount[Fail<Invalid>](String text) {
  // `orFail` turns an Option into a failure.
  number = orFail(Int.parse(text), NotANumber(text))
  if number < 0 { fail(Negative(value = number)) } else { number }
}

type Refused(String reason)

// `mapError` turns one layer's errors into the next layer's, with a pure function.
Int order[Fail<Refused>](String text) {
  mapError(
    (error) -> match error {
      NotANumber(text = bad) -> Refused(reason = "${bad} is not a number"),
      Negative(value) -> Refused(reason = "${value} is below zero")
    },
    () -> amount(text)
  )
}

failing[Test]() {
  // `try` turns failure into a Result: `Ok` or `Err`. Of two failures it takes the one that the
  // type of the result says, `Result<Invalid, Int> read = try(...)`; the other goes on.
  Test.assertEqual(Ok(5), try(() -> amount("5")))
  Test.assertEqual(Err(Negative(value = -1)), try(() -> amount("-1")))
  Test.assertEqual(Err(Refused(reason = "x is not a number")), try(() -> order("x")))
  Test.assertEqual(0, getOr(Int.parse("x"), 0))
}
```

Errors pass through layers as they are: a function names those of the layers below
in its brackets, and `main`, or whoever can act on them, has an arm for each.
`mapError` goes around one call, never around another `mapError`.

To release something whatever happens, also on failure:
`using(() -> open(), (handle) -> close(handle), (handle) -> work(handle))`, and
without a resource `finally(() -> cleanup(), () -> work())`.

## Classes

A method is always called through its class: `Show.show(x)`,
`Functor.map(xs, f)`. Operators are methods too (`==` is `Eq`, `<` is `Ord`,
`+` is `Num`, `++` is `Append`).

**`Eq`, `Ord`, `Show` and `Hash` are derived** for every declared type, tuple and
record whose parts have them: nothing to write. `Ord` follows the order of the
variants and fields, and `Show` prints a value as it is written. Not derived:
opaque types, a type holding a function, and `Hash` of a type holding a
`Float`. An instance you write takes precedence. For an opaque type whose derived
instance is right, state it without a body: `instance Eq<Token>`.

```kelp
// `==` and `<` are derived; `Show` is written here to print it differently.
type Money(Int cents)

instance Show<Money> {
  show(value) { "${value.cents} cents" }
}

class Priced<a> {
  Money price(a item),
  // A method with a body is a default.
  Bool isFree(a item) {
    Priced.price(item) == Money(cents = 0)
  }
}

type Book(Int pages)

instance Priced<Book> {
  price(item) { Money(cents = item.pages * 2) }
}

// A constraint goes in the same brackets as effects.
Money dearest[Priced<a>](Array<a> items) {
  Foldable.fold(items, Money(cents = 0), (most, item) -> Ord.max(most, Priced.price(item)))
}

pricing[Test]() {
  Test.assertEqual("20 cents", "${dearest([Book(pages = 10), Book(pages = 3)])}")
  Test.assert(!Priced.isFree(Book(pages = 1)))
  Test.assert(Money(cents = 1) < Money(cents = 2))
}
```

- Instance methods have no types and a block body, and commas between them.
  Superclasses and instance
  contexts are requirements: `class Ord<a>[Eq<a>]`,
  `instance Show<Box<a>>[Show<a>]`.
- One instance per class and type, in the module of the class or of the type.
- `references/library.md` lists the classes of the prelude and their methods.

Maps and sets are `Std.Map`, `Std.Set`, `Std.SortedMap` and `Std.SortedSet`
(`references/library.md`). Writing a class that is derived too:
`references/derivation.md`.

## Modules

A file is a module; `Shop/Cart.kelp` is `Shop.Cart`. Imports come first.
Functions and constants are always written with their module
(`Cart.total`); a list in parentheses brings only types, classes and effects
into scope, and each one you name bare must be in it: `Instant` in a signature
needs `import Std.Time (Clock, Instant)`, and `instance ToJson<Id>` needs
`import Std.Json (ToJson)`. A listed type brings its variants, so matching on
`Paid` needs its type in the list; otherwise write `Shop.Cart`,
`Lending.UnknownBook(...)`. `Std.Prelude` alone is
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
  Foldable.sum(cart.prices)
}
```

```kelp shop/Main.kelp
import Shop.Cart (Cart)
import Std.Process as P

Cart filled() {
  Cart.add(Cart.add(Cart.empty, 2), 3)
}

main[Go]() {
  P.print("${Cart.total(filled())}")
}

adds[Test]() {
  Test.assertEqual(5, Cart.total(filled()))
}
```

`main` is in the module you run and is `main[Go]()`: no parameters, no result.
`Process.arguments()` and `Process.exit(code)` give arguments and status.

## Tests

A test is a top-level function with no parameters that requires `Test`, in the
module or in `CartTests.kelp` beside it. It may also require `Go` and `Async`; every
other effect is handled inside it. One that needs neither is pure, and `nix flake
check` repeats it only when something it uses changed. `references/testing.md` has
more.

```kelp
import Std.Array
import Std.Test

reversingTwice[Test]() {
  Test.assertEqual([1, 2], Array.reverse([2, 1]))
  // A property: tried on 100 generated values, a failing one is shrunk.
  Test.forAll((Array<Int> items) -> Test.assertEqual(items, Array.reverse(Array.reverse(items))))
}
```

`Test.assert`, `Test.assertEqual` and `Test.assertNotEqual` are operations of the
effect and need no import. `Test.forAll` and the generators are functions of the
module: they need `import Std.Test` in the module that calls them.

## How to write it well

1. **A module is one idea**, and its first lines say it in the words of the
   domain. Then come its types, what can be done with them, and its private
   `_helpers`. A type with rules of its own has its own module.
2. **Meaning has a type.** A key, an address or an amount is never a bare
   `String` or `Int`. A value that breaks a rule cannot be made: `opaque type`
   with a `parse` that may refuse, and variants instead of flags.
3. **Names follow the library.** What reads text and may refuse is `parse`; a
   plain conversion says what it gives, `tokenOf(code)`. The module's name is part
   of the name: `Cart.add`, not `Cart.addToCart`. The subject is the first
   parameter, so that `cart |> Cart.add(5)` reads well.
4. **A secret has no `Show`**, so printing it does not compile.
5. **A failure says what the caller can act on**, and no more. When there is only
   one thing to say, return an `Option`; never a sentinel like `-1`.
6. **A rule is a pure function** from the old state to the new, `(result, next)`,
   the shape `State.modify` takes. Time and randomness come in as arguments.
7. **An effect is small and named for the domain** (`Orders`, `Mailer`), with one
   handler for the real thing and one in tests. The handler is the only place that
   touches the world. Do not add `Go` to logic to silence an error.
8. **Say it plainly.** A `match` on an `Option` rather than an idiom to decode.
   Values that belong together are a record.
9. **No layer that only passes on**, and no option nobody uses.
10. **Tests are the rules, one each**, named as sentences,
    `aCodeAdmitsOneDevice`, through the public functions. A property
    (`Test.forAll`) where a rule covers many values.

And do not invent: only what this skill and its references list exists. There is
no `Array.map`, `Array.fold`, `take`, `drop`, `flatten`, `Option.map`,
`toString`, or `print` in the prelude. Go libraries are called from a wrapper module,
never from application code (the `kelp-wrappers` skill). You are done when
`kelp check`, `kelp test` and `kelp fmt` are.
