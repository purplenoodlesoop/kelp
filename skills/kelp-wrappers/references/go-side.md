# The Go side of a wrapper

How Go is called at all is in `references/go.md` of the `kelp` skill.

## Things that bite

- A Go call needs `Go` unless proved pure, and a `(T, error)` function
  `Fail<Go.Error>`.
- A type that keeps functions of the caller's takes their effects as a parameter,
  `opaque type Route<r>(String path, String fn[r](String) answer)`. A caller writes
  `Route<[Orders, Go]>`, and `Route<[]>` when there are none.
- A nil pointer, interface or function result crashes with the Go function's
  name.
- Configure a library by making its structs, `Http.Client(Timeout = 0)`, and
  plug Kelp functions into its interfaces.
- A list of Go values of several types that implement one interface is written
  with the interface's type: `Array<Expr.Any> load = [Go.ptr(payload), Go.ptr(mask)]`.
- An `error` that Go gives a callback is an `Option<Go.Error>`. An `error` in a field of a
  struct is not: read it with `Go.optional` where Go leaves it nil.
- A function that runs an action takes it last, with one parameter or none, a tuple or a type
  for several values: callers then write `with connection = Pool.lent(pool)`.
- Release with `using`, never with a last line that a failure skips.
- A Go call that waits for somebody else and takes no context does not end when its task is
  cancelled, and then neither does the scope. End it from beside: `Task.race` with
  `finally(end, () -> Task.forever())`, where `end` closes what it waits on or sets a
  deadline that is over (`Lib.Internal.Stream`, `Lib.Udp`). Test it against a silent peer
  under `Task.timeout`, and cancel it at random moments with `Leaving.nothingStays` of
  `tests/wrappers`, which counts the goroutines and connections that are left.
- Who asks decides how long something lasts: a caller may be under `Task.uncancelled` while all
  around it stops. A task that a wrapper starts beside its caller's action, or in the arm of a
  handler, would be cancelled by itself and leave the caller waiting. `Lib.Internal.Helping` has
  tasks that end with what they help.
- Secrets that pass through take and keep `Secret<String>`, and `expose` them
  only in the call that needs the text.
- Configuration is a value of a Kelp type given to `run`, not environment
  variables read inside.

## Pure code that Go cannot show to be pure

Leave `Go` out first: the compiler proves much by itself (`Lib.Hex` and
`Lib.Ip` need nothing). What it cannot see through is code that is pure only as a
whole, such as an object that is made, written to and read. In a module of `Lib`,
`Go.pure(reason, action)` declares that. From `Lib.Key`:

```kelp from=lib/Lib/Key.kelp
/// The HMAC-SHA256 of the message.
Bytes authenticate(Key key, Bytes message) {
  Go.pure("an HMAC of copies of its arguments, in an object made here", () -> {
    mac = Hmac.New(() -> Sha256.New(), Go.fromBytes(key.bytes.expose()))
    _ = Go.sure("a hash takes every byte", () -> mac.Write(Go.fromBytes(message)))
    mac.Sum(Go.nil).toBytes()
  })
}
```

- In a project, a library that is pure by nature may still ask for `Go`. Call it once,
  at the edge, into a type of your own; the rules after that are pure.
- The reason is checked by people: `trusted.txt` of `nix build .#doc` lists them all. Say why no
  one can see a change and nothing but the arguments counts. A false one gives
  wrong results, since pure calls are shared and reordered, and pure tests not repeated.
- The action may perform only `Go` and `Fail`, and returns Kelp values: copy with
  `Go.toBytes` or `Go.sliceToArray` before it ends.
- Never declare what reads a clock, a file, the network or random numbers.
- It exists only in `Lib`.
