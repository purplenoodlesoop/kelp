# Testing

`kelp test` runs every test of the project; `--filter part` picks by
`Module.name`, `--seed n` replays a failing property.

## Fakes

Time and randomness are effects, so a test decides them. Your own effects work
the same way (SKILL.md, "Effects and handlers").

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

What waits says `Clock.sleep(duration)`. Under `Time.runClockFrom(start, action)` nobody
waits: each sleep moves the clock on and returns at once.

```kelp
import Std.Time (Clock, Duration)

/// Asks until there is an answer, after 1 s, 2 s, 4 s and so on.
a answer[Clock, r](Duration pause, Option<a> fn[r]() ask) {
  match ask() {
    Some(found) -> found,
    None -> {
      Clock.sleep(pause)
      answer(Time.milliseconds(Time.toMilliseconds(pause) * 2), ask)
    }
  }
}

theThirdAnswerComesAfterThreeSeconds[Test]() {
  after = Time.runClockFrom(Time.fromUnix(0), () -> {
    ask = () ->
      State.modify((Int asked) -> (if asked == 2 { Some("yes") } else { None }, asked + 1))
    _ = runState(0, () -> answer(Time.seconds(1), ask))
    Clock.now()
  })
  Test.assertEqual(Time.fromUnix(3), after)
}
```

Tasks share that clock, so each sleep moves it on for all of them, and a loop that sleeps
for ever must be raced against what the test waits for. `Task.sleep`, `Task.timeout` and
`Chan.onTimeout` go by the real time in a test too. Rules about deadlines are best kept
in pure functions that take the time as an argument (`programs.md`).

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
