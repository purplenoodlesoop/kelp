# Dictionary from Haskell to Kelp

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
| `forM_` | `xs.forEach(f)` |
| `foldl'` | `xs.fold(start, f)` |
| `mapAccumL`, a loop with several accumulators | a `fold` with a tuple |
| `fmap`, `<$>` | `x.map(f)` |
| `concatMap`, `mapMaybe`, `[f x \| x <- xs, p x]` | `xs.flatMap(f)`, `xs.filterMap(f)`, `xs.filter(p).map(f)` |
| `maybe d f m`, `either f g e` | a `match`; `fromMaybe d m` is `m.getOr(d)` |
| `<>`, `mempty` | `++`, `Empty.empty()` |
| `f . g`, partial application, sections | a lambda: `(x) -> f(g(x))` |
| `x & f y`, `f y x` | `x.f(y)`, when `f` takes `x` first |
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
