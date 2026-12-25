---
name: kelp
description: How to write, test and fix Kelp, the pure functional language with effects in signatures that compiles to Go. Use it whenever a task involves a .kelp file, the `kelp` command, a Kelp compile error (E0xxx), or writing anything "in Kelp", even a tiny program. Kelp is new and looks like Go, Rust and Haskell but is none of them, so do not write it from memory.
---

# Kelp

Pure, strict, statically typed, compiled to Go. No mutation, no loop, no `return`, no `null`,
no exception. Brackets after a function's name list everything it may do; without them it is
pure.

This page is enough for most tasks. The table at its end says which question each
reference answers; open one when you have its question.

## Working

A project is a flake, and Nix does everything (`project.md` starts one). It sees only what
git knows: `git add` a new file first.

```sh
nix build -L .#check                 # the errors of the whole project: do this after every change
nix build -L .#test.CartTests        # the tests of a module; .#test.CartTests.one runs one
nix run . -- a b                     # builds and runs
nix build .#doc                      # then read result/Std.String.txt: a module's signatures
```

A project's own check script, if there is one, is what has to pass. An error names the cause;
**a `fix:` has been tried and works, so make that edit**, in every file it names, and do all
that a note asks for before you check again. Fix the first error first. `nix fmt` writes the
one layout, where the project's check asks for it (`project.md`).

**Code that compiles is half of it.** Before you begin with more than a function, read
`style.md`, and a module of the project that does something alike. The last step, when all is
green: **make it shorter**. Read it as its reviewer: what is plumbing, what is said twice, what
only passes on? And when the input can be large, **measure** (`testing.md`); `costs.md` has
what is quadratic.

## A whole program

```kelp
/// Books seats: `seats Ann 3`.

import Std.Int
import Std.Process

type Booking(String name, Int seats)

type Refused = NoNumber(String text) | TooMany(Int free)

/// What the logic needs from others: operations without a body.
effect Hall {
  Int free(),
  add(Booking booking)
}

Booking book[Hall, Fail<Refused>](String name, String count) {
  seats = Int.parse(count).orFail(NoNumber(text = count))
  free = Hall.free()
  if seats > free { fail(TooMany(free)) }
  booking = Booking(name, seats)
  Hall.add(booking)
  booking
}

String explain(Refused refused) {
  match refused {
    NoNumber(text) -> "${text} is not a number",
    TooMany(free) -> "only ${free} seats are left"
  }
}

/// A handler is a `match` with an arm for each operation. `r` is whatever else the action needs.
a inMemory[r](Int size, a fn[Hall, r]() action) {
  (result, _) = runState(size, () -> match action() {
    Hall.free() -> State.get(),
    Hall.add(booking) -> State.update((free) -> free - booking.seats)
  })
  result
}

main[Go]() {
  match Process.arguments() {
    [name, count] -> match inMemory(10, () -> book(name, count)) {
      Fail.raise(refused) -> abort Process.printError(refused.explain()),
      else booking -> Process.print("${booking.name} has ${booking.seats} seats")
    },
    else -> Process.printError("usage: seats <name> <count>")
  }
}

bookings[Test]() {
  (first, second) = inMemory(4, () -> (try(() -> book("Ann", "3")), try(() -> book("Bo", "2"))))
  Test.assertEqual(Ok(Booking(name = "Ann", seats = 3)), first)
  Test.assertEqual(Err(TooMany(free = 1)), second)
}
```

## Not as elsewhere

| Elsewhere | Kelp |
|---|---|
| `x: Int`, `fn f() -> Int`, `f(): void` | `Int x`, `Int f()`, `f()`: the type first, none for nothing |
| `let y = 1`, `x = x + 1` | `y = 1`; a name is bound once |
| `return`, early exit | the last expression is the value; `fail`, `with require()` |
| `for`, `while` | `xs.fold`, `xs.map`, `xs.filter`, or recursion |
| `xs.length`, `xs[0]`, `xs.reduce(f, 0)` | `xs.length()`, `xs.get(0)`, `xs.fold(0, f)`; without parentheses `.` reads a field |
| `null`, `try`/`catch` | `Option`: `Some(x)`, `None`; `Fail<YourError>` |
| `x => e`, `\x -> e` | `(x) -> e`; no partial application |
| `xs.push(x)`, `[...xs, x]` | `xs ++ [x]`, a new array; a text likewise, `a ++ b` |
| `"a" + "b"`, `str(n)`, `true`, `not a` | `"a" ++ "b"`, `"n is ${n}"`, `True`, `!a` |
| `n -> ...`, `_ -> ...` as the last arm | `else n -> ...`, `else -> ...` |
| `;`, `else` on a new line | no semicolons; `} else {` |
| `export`, `deriving`, type parameters | nothing: a name with `_` in front is private; `Eq`, `Ord`, `Show`, `Hash` and JSON come by themselves; a lower-case type is a variable |
| `defer`, `with f() as x:` | `with x = f()` gives `f` the rest of the block |

## Rules that bite

- **Fields.** `User(id = "1", age = 30)`: named fields go by name, also a single one. There
  a bare `id` means `id = id`, in patterns too; `(id, age)`, with no type, is a tuple.
  `User(...old, age = 31)` copies. In a pattern, `User(id, ...)` skips the others and
  `Circle(...)` all, never `Circle(_)`. A field declared without a name goes by position: `type Email(String)`, `Email("a@b.c")`.
- **`x.f(y)`** is `f(x, y)`, where `f` is of the module that declares `x`'s type, or a method of a
  class: `users.filter(isNew).map((user) -> user.name)`. No import is needed for it. What takes the
  value elsewhere, or is of another module, is called with its module: `String.join(parts, ", ")`.
  Where the compiler finds two, or does not know the type of `x`, it says so.
- **Blocks.** A step that is not last returns nothing or is bound; `_ = f()` drops a
  result. After `->` stands one expression; several steps need `{ ... }`.
- **`match`** covers every case, with commas between arms. An `if` after a pattern is a pure guard.
- **Effects** go into the brackets of every function on the way up, until one handles them.
  `main` and tests may have only `Go` (the outside world) and `Async` (waiting,
  tasks), and a test `Test`.
- **Failures.** `try(() -> f())` gives `Ok(value)` or `Err(error)`; `option.orFail(error)`
  and `result.orRaise()` fail; `option.getOr(other)` does not. In a handler's arm `abort` leaves the
  `match`. A function may list several `Fail<...>`; the `match` in `main` then has an arm
  `Fail.raise(error) -> abort f(error)` for each, told apart by the type that `f` takes.
- **Imports** come first. `import Std.Time (Clock, Date)` brings the module and the types,
  effects and classes in the list; what is not called after a dot keeps its module, `Time.seconds(3)`. A file
  `Shop/Cart.kelp` is the module `Shop.Cart`, used as `Cart.add`.

Used all the time: `xs.map(f)`, `xs.fold(0, (sum, x) -> sum + x)`, `xs.forEach(f)`,
`xs.filterMap(toOption)`, `xs.sort(key)`, `xs.indexed()`, `map.get(key)` (an `Option`),
`map.insert(key, value)`, `option.getOr(other)`, `text.split(",")`, `x.show()`.
Functions given to these may have effects and fail. Do not guess others: `.#doc` has
them, and there is no `take`, `drop`, `flatten`, `toString` or `print`.

## Which question, which page

| Question | `references/` |
|---|---|
| How is this type, pattern, lambda, literal or module written? | `language.md` |
| How do I write an effect or a handler, or use `with`? | `effects.md` |
| How do failures pass through layers, and who cleans up? | `failures.md` |
| Which module has a function for this? | `library.md` |
| How do I write a class or an instance? | `classes.md` |
| ... a class that every type gets by itself? | `derivation.md` |
| How do I fake time, test a property, measure? | `testing.md` |
| What is slow, or copies? How do I read a large file? | `costs.md` |
| How do I run things at once, wait, repeat or time out? | `concurrency.md` |
| How is a server, daemon or bot built? | `programs.md` |
| JSON, stored values, logs? | `json-and-log.md` |
| Is what I wrote good Kelp? | `style.md`, after a few lines |
| The message does not help. | `errors.md`, by code |
| How do I start or build a project, with Nix or without? | `project.md` |
| How is Go called? | `go.md`, and the skill `kelp-wrappers` first: application code never calls Go itself |
