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
5. `kelp check`, `kelp test`, `kelp fmt` after every module.

Keep behaviour, and name in your report everything that behaves differently.

## What not to translate

| Haskell | Why it is there | Kelp |
|---|---|---|
| a record of functions, `HasClock env`, `ReaderT Env` | to pass capabilities and swap them in tests | an `effect`, named for the domain; nothing is passed |
| `AppM`, `ExceptT` over `StateT` over `IO`, `lift` | to combine effects | each function's brackets list just what it needs |
| `TVar`s changed together in `atomically` | to change several cells at once | one `State` of one record, changed by a pure rule through `State.modify` |
| `retry`, `check`, `orElse`, a `changed` flag | to wait for a condition | receive from a channel; for a program that reacts, one owner task (`references/programs.md` of the `kelp` skill) |
| `TChan` with `dupTChan` | to tell every listener | a channel per listener, which joins by sending it to the owner; the owner sends to each, and drops one whose `Chan.send` is `False` |
| `MVar ()` as a lock around `IO` | to keep steps together | a channel with one permit, taken with `using`: the pool below with one thing in it. In a program with an owner task, that task |
| lenses, `&`, `.~`, `%~` | nested records | `...` and a named step per level |
| `Foo.Types`, `Foo.Internal`, re-exports, an export list | compile times, cycles, hiding | one module per idea; `opaque type` and `_names` hide |
| `throwIO`, `SomeException`, `try @IOException` | failure in `IO` | `Fail<YourError>`; a crash is a bug, and `Task.attempt` contains it |
| `Text` for keys, ids and addresses | a `newtype` is one more thing to derive | a type for each, `type UserId(String)`: it derives by itself |

### Shared state and waiting

A pool of connections, with `retry` until one is free:

```haskell
withConnection pool use = bracket take give use
 where
  take = atomically $ readTVar pool >>= \case
    [] -> retry
    free : rest -> free <$ writeTVar pool rest
  give c = atomically $ modifyTVar' pool (c :)
```

Waiting for a value is what a channel does, so the channel is the pool:

```kelp
import Std.Array
import Std.Chan (Chan)
import Std.Task

type Connection(Int number)

Chan<Connection> pool[Async](Array<Connection> connections) {
  free = Chan.make(Array.length(connections))
  Foldable.forEach(connections, (connection) -> give(free, connection))
  free
}

a withConnection[Async, r](Chan<Connection> free, a fn[r](Connection) use) {
  using(() -> take(free), (connection) -> give(free, connection), use)
}

Connection take[Async](Chan<Connection> free) {
  match Chan.receive(free) {
    Some(connection) -> connection,
    None -> unreachable("the pool is never closed")
  }
}

give[Async](Chan<Connection> free, Connection connection) {
  _ = Chan.send(free, connection)
  ()
}

moreWorkThanConnections[Test, Async]() {
  free = pool([Connection(number = 1), Connection(number = 2)])
  done = Task.all([1, 2, 3, 4], 4, (n) -> withConnection(free, (_) -> n * 10))
  Test.assertEqual([10, 20, 30, 40], done)
}
```

Several `TVar`s that `atomically` keeps in step are one value. The transaction
is a pure function that needs no tasks to be tested:

```kelp
import Std.Map (Map)

type Seats(Int free, Map<String, Int> byGuest)

/// The seat number, `None` when all are taken. A guest who has a seat keeps it.
(Option<Int>, Seats) take(Seats seats, String guest) {
  match Map.get(seats.byGuest, guest) {
    Some(seat) -> (Some(seat), seats),
    None if seats.free == 0 -> (None, seats),
    None -> {
      seat = seats.free
      (Some(seat), Seats(free = seat - 1, byGuest = Map.insert(seats.byGuest, guest, seat)))
    }
  }
}

// In a program with tasks: atomic, without `atomically`.
Option<Int> reserve[State<Seats>](String guest) {
  State.modify((seats) -> take(seats, guest))
}

aGuestKeepsTheSeat[Test]() {
  one = Seats(free = 1, byGuest = Empty.empty())
  ((first, again, other), _) = runState(one, () -> (reserve("Ann"), reserve("Ann"), reserve("Bo")))
  Test.assertEqual((Some(1), Some(1), None), (first, again, other))
}
```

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

## Dictionary

| Haskell | Kelp |
|---|---|
| `data T = A Int \| B` | `type T = A(Int) \| B` |
| `data R = R { f :: Int, g :: Text }` | `type R(Int f, String g)` |
| `newtype Id = Id Text` | `type Id(String)`; `opaque type` to hide it (then derive with `instance Eq<Id>`) |
| `type S = Text` | `type S = String` |
| `Maybe`, `Just`, `Nothing` | `Option`, `Some`, `None` |
| `Either e a`, `ExceptT e` | `Fail<e>` for control flow, `Result<e, a>` as a value |
| `mtl` classes, `MonadDb m =>` | an `effect` in the brackets |
| `StateT s`, `IORef` | the effect `State<s>` with `runState` |
| `IO` | `Go` (calls into Go), and effects of your own |
| `do`, `x <- m`, `let y = e` | a block, `x = m`, `y = e` |
| `>>=` on `Maybe` or `Either` | `Monad.flatMap` |
| `mapM`, `traverse` in `IO` or `ExceptT` | `Functor.map`: its function may have effects |
| `traverse` in `Maybe` | `Traversable.traverse` |
| `forM_` | `Foldable.forEach` |
| `foldl'` | `Foldable.fold` |
| `mapAccumL`, a loop with several accumulators | `Foldable.fold` with a tuple |
| `fmap`, `<$>` | `Functor.map` |
| `concatMap`, `mapMaybe`, `[f x \| x <- xs, p x]` | `Monad.flatMap`, `Array.filterMap`, `Array.filter` then `Functor.map` |
| `maybe d f m`, `either f g e` | a `match`; `fromMaybe d m` is `getOr(m, d)` |
| `<>`, `mempty` | `++`, `Empty.empty()` |
| `f . g`, partial application, sections | a lambda: `(x) -> f(g(x))` |
| `x & f y` | `x \|> f(y)` |
| `[a]` | `Array<a>`; no cons, so build with `++` or `fold` |
| `Text`, `String`; `ByteString` | `String`; `Bytes` |
| `UTCTime`, `NominalDiffTime`, `Day` | `Instant`, `Duration`, `Date` (`Std.Time`) |
| `Data.Map`, `Data.Set` | `SortedMap`, `SortedSet`; `Map`, `Set` keep insertion order |
| `where` | bindings above the use, or private `_helper` functions |
| `case` with guards | `match` with `if` guards, `else` for the rest |
| `error`, `undefined` | `unreachable("why")`, only for bugs |
| `bracket`, `finally` | `using` |
| `withAsync`, `mapConcurrently n`, `race` | `Task.scope` with `Task.spawn`, `Task.all(items, n, work)`, `Task.race` |
| `writeFile` to `x.new`, then `renameFile` | `File.replace` |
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
