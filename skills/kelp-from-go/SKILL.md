---
name: kelp-from-go
description: How to rewrite a Go program or package in Kelp. Use it whenever Go code is to be ported, translated or replaced with Kelp, or when someone who thinks in Go (errors, loops, interfaces, goroutines, pointers) asks how to say something in Kelp. Load the `kelp` skill first for the language.
---

# From Go to Kelp

A transliteration is the wrong result. Rebuild around values: data types that
cannot hold nonsense, pure functions, and effects where Go had interfaces or
global state.

## Order of work

Rewrite **from `main` downwards**: Kelp can import the project's own Go packages
(`import go "example.org/app/store" as Store`), so replace one package at a time
and keep the program working.

1. Make `main` Kelp, calling the existing Go packages.
2. Port the business logic, pure parts first, with its table tests.
3. Put what stays in Go (drivers, third-party clients) behind wrapper modules
   with effects (`kelp-wrappers`).
4. `nix build .#check` and the tests after every package.
5. The flake with `kelp.lib.project` that Kelp needs from the first step on replaces the
   Makefile, the Dockerfile's build steps and the CI script (`references/project.md` of the
   `kelp` skill).

Code that must call back into your logic from Go gets a Kelp function as an
argument: a `func` parameter accepts one. When `main` has to stay in Go, make the
rewritten part a library that Go calls (`references/go.md` of the `kelp` skill).

## Dictionary

| Go | Kelp |
|---|---|
| `struct` | `type User(String id, Int age)` |
| `iota` constants | `type Color = Red \| Green` |
| `interface` with type switch | a variant type and `match` |
| `interface` of a dependency | an `effect` |
| `interface` as a generic constraint | a `class` |
| `(T, error)` | `Fail<YourError>` |
| `if err != nil { return ... }` | nothing: failure propagates; `mapError` adds context |
| sentinel errors, `errors.Is` | variants of the error type, `match` |
| `nil` pointer, `v, ok :=` | `Option` |
| `panic` | `unreachable`, only for bugs |
| `defer` | `using(acquire, release, use)` |
| `for range` | `xs.fold`, `xs.map`, `xs.filter`, recursion |
| `break` | `xs.find`, `xs.any`, or recursion that stops |
| `x.field = v` | `User(...x, field = v)`, a new value |
| a variable changed in a loop | the accumulator of `fold` |
| a mutex and a shared struct | `State<s>` |
| `go f()`, `sync.WaitGroup` | `Task.scope`, `Task.start`, `Task.all` |
| `map[K]V` | `Map<k, v>` (insertion order) or `SortedMap<k, v>` |
| `[]T` | `Array<T>`, immutable |
| `fmt.Sprintf("%d", n)` | `"${n}"` |
| `strings.X` | `String.X` |
| `math.X` | `Math.sine`, `Math.logarithm`; `x.squareRoot()`, `x.floor()` |
| `string(b)`; of bytes that may be anything | `String.fromBytes`, an `Option`; `String.fromBytesLossy` |
| `strconv.Atoi` | `Int.parse`, an `Option` |
| a loop over `select` with state | one owner task (`references/programs.md` of the `kelp` skill) |
| `context.Context` | nothing to write: tasks are cancelled, Go functions get one |
| `time.Now()`; a day | the effect `Clock`; `Date` (`Std.Time`) |
| write to a temporary file, then `os.Rename` | `File.replace` |
| `bufio.Scanner` on standard input | `Process.readLine`, needs `Async` |
| `math/rand` | the effect `Random` |
| `os.Args`, `os.Getenv` | `Process.arguments()`, `Process.variable` |
| exported / unexported | everything visible; `_name` private |
| `TestX(t *testing.T)` | `x[Test]()` |

## Errors and loops

Go:

```go
func Total(lines []string) (int, error) {
    total := 0
    for i, line := range lines {
        n, err := strconv.Atoi(line)
        if err != nil {
            return 0, fmt.Errorf("line %d: %w", i+1, err)
        }
        total += n
    }
    return total, nil
}
```

Kelp:

```kelp
import Std.Array
import Std.Int

type BadLine(Int number, String text)

Int total[Fail<BadLine>](Array<String> lines) {
  lines
    .indexed()
    .fold(0, (sum, (index, line)) ->
      sum + Int.parse(line).orFail(BadLine(number = index + 1, text = line))
    )
}

totals[Test]() {
  Test.assertEqual(Ok(3), try(() -> total(["1", "2"])))
  Test.assertEqual(Err(BadLine(number = 2, text = "x")), try(() -> total(["1", "x"])))
}
```

## Interfaces of dependencies

Go passes a `Store` interface down through constructors. In Kelp the function
states what it needs, and nothing is passed:

```kelp
type Order(String id, Int cents, Bool paid)

effect Orders {
  Option<Order> find(String id),
  save(Order order)
}

type NotFound(String id)

pay[Orders, Fail<NotFound>](String id) {
  order = Orders.find(id).orFail(NotFound(id))
  Orders.save(Order(...order, paid = True))
}

payingMarksTheOrder[Test]() {
  order = Order(id = "1", cents = 5, paid = False)
  (_, saved) = runState([order], () -> match try(() -> pay("1")) {
    Orders.find(_) -> Some(order),
    Orders.save(changed) -> State.update((all) -> all ++ [changed]),
    else result -> result
  })
  Test.assertEqual([order, Order(...order, paid = True)], saved)
}
```

## Traps

- Integer division by zero crashes, as a panic does; `Int.divide` is checked.
- Strings count and index characters, not bytes: `len(s)` is
  `Bytes.fromString(s).length()`, `len([]rune(s))` is `s.length()`.
- Iterating a Go `map` had random order; `Map` keeps insertion order.
- Goroutines become tasks: a `sync.WaitGroup` with a limit is `Task.all`, a
  channel is `Chan<a>`, `select` is `Chan.select` (the `kelp` skill,
  `references/concurrency.md`). No mutexes: shared state is `State`.
- JSON struct tags are external names, `String id as "user_id"` (`Std.Json`).
