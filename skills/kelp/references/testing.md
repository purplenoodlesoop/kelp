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
  Test.assertEqual([1, 2], [2, 1].reverse())
  // A property: tried on 100 generated values, a failing one is shrunk.
  Test.forAll((Array<Int> items) -> Test.assertEqual(items, items.reverse().reverse()))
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
  Clock.now().format()
}

controlled[Test]() {
  // The same seed gives the same numbers.
  rolled = Random.runSeeded(1, () -> roll())
  Test.assert(rolled >= 1 && rolled <= 6)
  Test.assertEqual("1970-01-01T12:00:00Z", Time.fromUnix(43200).runClockFrom(stamp))
}
```

A function that waits with `Clock.sleep` takes no time in a test: `concurrency.md`, "Waiting and
trying again". Rules about deadlines are best kept in pure functions that take the time as
an argument (`programs.md`).

## Properties

`Test.forAll` needs `Arbitrary` for the value's type. Built-in types,
containers, functions and your own declared types have it by themselves. Write
an instance, in the module of the type, to generate only valid values.
Generators combine with `generator.map`, `generator.flatMap` and `Applicative.pure`;
`Test.between(start, end)`, `Test.oneOf(first, others)` and
`item.arrayOf()` are the starting points. `shrink` returns simpler values to
try when one fails.

```kelp
import Std.Array
import Std.Test (Arbitrary, Generator)

type Tree = Leaf(Int value) | Node(Tree left, Tree right)

// A recursive type needs a bound on the depth, or generation never ends.
Generator<Tree> trees(Int depth) {
  leaf = Test.between(0, 100).map((value) -> Leaf(value))
  if depth == 0 {
    leaf
  } else {
    node = trees(depth - 1).flatMap((left) -> trees(depth - 1).map((right) -> Node(left, right)))
    Test.between(0, 2).flatMap((choice) -> if choice == 0 { leaf } else { node })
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
    Node(left, right) -> left.sum() + right.sum()
  }
}

Tree mirror(Tree tree) {
  match tree {
    Leaf(...) -> tree,
    Node(left, right) -> Node(left = right.mirror(), right = left.mirror())
  }
}

mirroringKeepsTheSum[Test]() {
  Test.forAll((Tree tree) -> Test.assertEqual(tree.sum(), tree.mirror().sum()))
  Test.forAllWith(500, (Tree tree) -> Test.assertEqual(tree, tree.mirror().mirror()))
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
