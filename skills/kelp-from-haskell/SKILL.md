---
name: kelp-from-haskell
description: How to rewrite a Haskell program or module in Kelp. Use it whenever Haskell code is to be ported, translated or replaced with Kelp, or when someone who thinks in Haskell (monads, transformers, type classes, records) asks how to say something in Kelp. Load the `kelp` skill first for the language.
---

# From Haskell to Kelp

Kelp keeps Haskell's model (pure, typed, algebraic data types, classes with
higher kinds) and changes four things: it is strict, functions are not curried,
effects replace monads, and there is no `deriving` clause.

Port what the program means, not how it is put together. Pure rules carry over
almost line by line. What surrounds them in Haskell (transformers, capability
records, `TVar`s, lenses, a module per layer) answers questions that Kelp does not
ask, and translating it gives code that is long and strange.

## Order of work

1. Read the whole program. Write down what it promises (its tests, its protocol),
   its effects (database, network, time, random, logging) and its libraries.
2. Propose a wrapper for each library (`kelp-wrappers`) before writing.
3. Design the Kelp modules from the promises: one idea each. Do not go file by
   file.
4. Write the pure rules with their tests first, then the logic over effects with
   fakes, then the handlers and `main`.
5. `kelp check` and `kelp test` after every module.

Keep behaviour, and name in your report everything that behaves differently.

Pages to open when you have their question:

- What is this function, type or idiom called in Kelp? `references/dictionary.md`
- `TVar`, `STM`, `retry`, a pool, a lock: `references/shared-state.md`

## What not to translate

| Haskell | Why it is there | Kelp |
|---|---|---|
| a record of functions, `HasClock env`, `ReaderT Env` | to pass capabilities and swap them in tests | an `effect`, named for the domain; nothing is passed |
| `AppM`, `ExceptT` over `StateT` over `IO`, `lift` | to combine effects | each function's brackets list just what it needs |
| `TVar`s changed together in `atomically` | to change several cells at once | one `State` of one record, changed by a pure rule through `State.modify` |
| `retry`, `check`, `orElse`, a `changed` flag | to wait for a condition | receive from a channel; for a program that reacts, one owner task (`references/programs.md` of the `kelp` skill) |
| `TChan` with `dupTChan` | to tell every listener | a channel per listener, which joins by sending it to the owner; the owner sends to each, and drops one whose `Chan.offer` is `False` |
| `MVar ()` as a lock around `IO` | to keep steps together | a channel with one permit, taken with `using`: the pool of `references/shared-state.md` with one thing in it. In a program with an owner task, that task |
| lenses, `&`, `.~`, `%~` | nested records | `...` and a named step per level |
| `Foo.Types`, `Foo.Internal`, re-exports, an export list | compile times, cycles, hiding | one module per idea; `opaque type` and `_names` hide |
| `throwIO`, `SomeException`, `try @IOException` | failure in `IO` | `Fail<YourError>`; a crash is a bug, and `Task.attempt` contains it |
| `Text` for keys, ids and addresses | a `newtype` is one more thing to derive | a type for each, `type UserId(String)`: it derives by itself |

### Nested updates

`order & #address . #city .~ city` becomes a step per level. When that is long, the
inner type lacks a function of its own.

```kelp
type Address(String street, String city)

type Order(String id, Address address)

Order moved(Order order, String city) {
  address = Address(...order.address, city)
  Order(...order, address)
}
```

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

A handler is where the instance for the production monad went:
`a run[Go, r](a fn[Accounts, r]() action)`. A record of functions passed around, or
`ReaderT` over it, becomes an effect in the same way.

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

Do not port a class with one instance: it is a function. Classes take one
parameter; instead of `class Convert a b`, write a function or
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
