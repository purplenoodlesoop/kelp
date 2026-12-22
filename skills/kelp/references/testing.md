# Testing

`kelp test` runs every test of the project; `--filter part` picks by
`Module.name`, `--seed n` replays a failing property.

## Fakes

Time and randomness are effects, so a test decides them. Your own effects work
the same way (SKILL.md, "Effects and handlers").

```kelp
import Std.Random (Random)
import Std.Time (Clock, Instant)

Int roll[Random]() {
  Random.between(1, 7)
}

String stamp[Clock]() {
  Time.format(Clock.now())
}

String at[r](Instant now, String fn[Clock, r]() action) {
  match action() {
    Clock.now() -> now
  }
}

controlled[Test]() {
  // The same seed gives the same numbers.
  rolled = Random.runSeeded(1, () -> roll())
  Test.assert(rolled >= 1 && rolled <= 6)
  Test.assertEqual("1970-01-01T12:00:00Z", at(Time.fromUnix(43200), () -> stamp()))
}
```

Only what an effect does can be decided by a test. `Task.sleep` really sleeps, so
keep rules about time in pure functions that take the time as an argument
(`programs.md`), and leave the sleeping to the task around them.

## Properties

`Test.forAll` needs `Arbitrary` for the value's type. Built-in types,
containers, functions and your own declared types have it by themselves. Write
an instance, in the module of the type, to generate only valid values.
Generators combine with `Functor.map`, `Monad.flatMap` and `Applicative.pure`;
`Test.between(start, end)`, `Test.oneOf(first, others)` and
`Test.arrayOf(item)` are the starting points. `shrink` returns simpler values to
try when one fails.

```kelp
import Std.Array
import Std.Test (Arbitrary, Generator)

type Tree = Leaf(Int value) | Node(Tree left, Tree right)

// A recursive type needs a bound on the depth, or generation never ends.
Generator<Tree> trees(Int depth) {
  leaf = Functor.map(Test.between(0, 100), (value) -> Leaf(value))
  if depth == 0 {
    leaf
  } else {
    node = Monad.flatMap(trees(depth - 1), (left) ->
      Functor.map(trees(depth - 1), (right) -> Node(left, right))
    )
    Monad.flatMap(Test.between(0, 2), (choice) -> if choice == 0 { leaf } else { node })
  }
}

instance Arbitrary<Tree> {
  generator() { trees(4) },
  shrink(value) {
    match value {
      Leaf(...) -> [],
      Node(left, right) -> [left, right]
    }
  }
}

Int sum(Tree tree) {
  match tree {
    Leaf(value) -> value,
    Node(left, right) -> sum(left) + sum(right)
  }
}

Tree mirror(Tree tree) {
  match tree {
    Leaf(...) -> tree,
    Node(left, right) -> Node(left = mirror(right), right = mirror(left))
  }
}

mirroringKeepsTheSum[Test]() {
  Test.forAll((Tree tree) -> Test.assertEqual(sum(tree), sum(mirror(tree))))
  Test.forAllWith(500, (Tree tree) -> Test.assertEqual(tree, mirror(mirror(tree))))
}
```

## Benchmarks

A function with no parameters that requires `Bench`; run with `kelp bench`.

```kelp
import Std.Array

building[Bench]() {
  Bench.measure(() -> Array.range(0, 1000))
}
```
