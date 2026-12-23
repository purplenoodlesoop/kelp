# Testing

A test is a top-level function with no parameters that requires `Test`, in the
module or in `CartTests.kelp` beside it. It may also require `Go` and `Async`; every
other effect is handled inside it. `kelp test --filter part` picks by
`Module.name`, and `--seed n` replays a failing property. A test that needs neither `Go`
nor `Async` is pure, and `nix flake check` repeats it only when something it uses changed.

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

## Fakes

Time and randomness are effects, so a test decides them. Your own effects work
the same way (`effects.md`).

```kelp
import Std.Random (Random)
import Std.Time (Clock)

Int roll[Random]() {
  Random.between(1, 7)
}

String stamp[Clock]() {
  Time.format(Clock.now())
}

controlled[Test]() {
  // The same seed gives the same numbers.
  rolled = Random.runSeeded(1, () -> roll())
  Test.assert(rolled >= 1 && rolled <= 6)
  Test.assertEqual("1970-01-01T12:00:00Z", Time.runClockFrom(Time.fromUnix(43200), stamp))
}
```

A function that waits with `Clock.sleep` takes no time in a test: `concurrency.md`, "Waiting and
trying again". Rules about deadlines are best kept in pure functions that take the time as
an argument (`programs.md`).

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
