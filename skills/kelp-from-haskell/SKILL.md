---
name: kelp-from-haskell
description: How to rewrite a Haskell program or module in Kelp. Use it whenever Haskell code is to be ported, translated or replaced with Kelp, or when someone who thinks in Haskell (monads, transformers, type classes, records) asks how to say something in Kelp. Load the `kelp` skill first for the language.
---

# From Haskell to Kelp

Kelp keeps Haskell's model (pure, typed, algebraic data types, classes with
higher kinds) and changes four things: it is strict, functions are not curried,
effects replace monads, and there is no `deriving` clause.

## Order of work

1. Read the whole program; list its effects (database, network, time, random,
   logging) and its third-party libraries.
2. Propose a Go library for each dependency (`kelp-wrappers`) before writing.
3. Port the pure core first, module by module, with its tests.
4. Give each dependency an effect; port the logic over it, test with fakes.
5. Write the handlers and `main`.
6. `kelp check`, `kelp test`, `kelp fmt` after every module.

Keep behaviour: port the tests first, and name in your report everything that
behaves differently.

## Dictionary

| Haskell | Kelp |
|---|---|
| `data T = A Int \| B` | `type T = A(Int) \| B` |
| `data R = R { f :: Int, g :: Text }` | `type R(Int f, String g)` |
| `newtype Id = Id Text` | `type Id(String)`; `opaque type` to hide it |
| `type S = Text` | `type S = String` |
| `Maybe`, `Just`, `Nothing` | `Option`, `Some`, `None` |
| `Either e a`, `ExceptT e` | `Fail<e>` for control flow, `Result<e, a>` as a value |
| `ReaderT env`, `mtl` classes, `MonadDb m =>` | an `effect` in the brackets |
| `StateT s`, `IORef` | the effect `State<s>` with `runState` |
| `IO` | `Go` (calls into Go), and effects of your own |
| `do`, `x <- m`, `let y = e` | a block, `x = m`, `y = e` |
| `>>=` on `Maybe` or `Either` | `Monad.flatMap` |
| `mapM`, `traverse` | `Traversable.traverse` |
| `forM_` | `Foldable.forEach` |
| `foldl'` | `Foldable.fold` |
| `fmap`, `<$>` | `Functor.map` |
| `f . g`, partial application, sections | a lambda: `(x) -> f(g(x))` |
| `x & f y` | `x \|> f(y)` |
| `[a]` | `Array<a>`; no cons, so build with `++` or `fold` |
| `Text`, `String` | `String` |
| `Data.Map`, `Data.Set` | `SortedMap`, `SortedSet`; `Map`, `Set` keep insertion order |
| `where` | bindings above the use, or private `_helper` functions |
| `case` with guards | `match` with `if` guards, `else` for the rest |
| `error`, `undefined` | `unreachable("why")`, only for bugs |
| `bracket`, `finally` | `using` |
| `async`, `mapConcurrently`, `STM`, `MVar` | `Task`, `Task.all`, `State`, `Chan` |
| `aeson` | `Std.Json`, derived by itself |
| `deriving (Eq, Ord, Show, Hashable)` | nothing: derived by itself |
| QuickCheck `property` | `Test.forAll`, `instance Arbitrary` |
| `import qualified A.B as C` | `import A.B as C` |

## Typed errors and capabilities

Haskell:

```haskell
class Monad m => Accounts m where
  lookupAccount :: Text -> m (Maybe Account)
  saveAccount :: Account -> m ()

withdraw :: (Accounts m, MonadError Refusal m) => Text -> Int -> m Account
withdraw owner cents = do
  account <- lookupAccount owner >>= maybe (throwError Unknown) pure
  when (cents > balance account) $ throwError Insufficient
  let updated = account { balance = balance account - cents }
  saveAccount updated
  pure updated
```

Kelp:

```kelp
type Account(String owner, Int balance)

type Refusal = Unknown | Insufficient

effect Accounts {
  Option<Account> lookup(String owner),
  save(Account account)
}

Account withdraw[Accounts, Fail<Refusal>](String owner, Int cents) {
  account = orFail(Accounts.lookup(owner), Unknown)
  // An `if` without `else` returns nothing, as `when` does.
  if cents > account.balance { fail(Insufficient) }
  updated = Account(...account, balance = account.balance - cents)
  Accounts.save(updated)
  updated
}

withdraws[Test]() {
  ann = Account(owner = "Ann", balance = 10)
  result = match try(() -> withdraw("Ann", 3)) {
    Accounts.lookup(_) -> Some(ann),
    Accounts.save(_) -> (),
    else result -> result
  }
  Test.assertEqual(Ok(Account(...ann, balance = 7)), result)
}
```

A record of functions passed around, or `ReaderT` over it, is also an effect. A
handler is where the instance for your production monad went.

## What laziness did for you

Kelp is strict. Look for these and rewrite them:

- `where` bindings used in only one branch: move them into the branch, or they
  are computed always (and may crash or loop).
- Infinite lists, `zip [0..]`: use `Array.indexed`, `Array.range`, recursion.
- `take n . filter p`: filter then `Array.slice`, or recurse to stop early.
- A value that really must be delayed: `lazy(() -> expensive())`, `force`.

Recursion: a tail call to a known function is a loop; other recursion uses the
stack, so rewrite a deep `foldr` as `Foldable.fold`.

```kelp
import Std.Array

// `sum . map price . filter active`, as one pipeline.
type Item(Int price, Bool active)

Int total(Array<Item> items) {
  items |> Array.filter((item) -> item.active) |> Functor.map((item) -> item.price) |> Foldable.sum
}

// `span`-like recursion: stop at the first that fails.
Int leading(Array<Int> numbers, Int from) {
  match Array.get(numbers, from) {
    Some(n) if n > 0 -> leading(numbers, from + 1),
    else -> from
  }
}

totals[Test]() {
  Test.assertEqual(5, total([Item(price = 5, active = True), Item(price = 9, active = False)]))
  Test.assertEqual(2, leading([1, 2, -1, 3], 0))
}
```

## Classes

Classes take one parameter. Instead of `class Convert a b`, write a function or
pass one. No existentials: a list of different things sharing behaviour is an
array of records of functions, or a variant type.

```kelp
type Box<a>(a item)

instance Functor<Box> {
  map(box, change) { Box(item = change(box.item)) }
}

instance Show<Box<a>>[Show<a>] {
  show(box) { "Box ${box.item}" }
}

mapsTheItem[Test]() {
  Test.assertEqual("Box 2", "${Functor.map(Box(item = 1), (n) -> n + 1)}")
}
```

`Int` is 64-bit and wraps: replace `Integer` arithmetic that can exceed it with
a wrapper over Go's `math/big`. There are no GADTs, type families or rank-n
types: say so and propose a plainer model rather than imitating them.
