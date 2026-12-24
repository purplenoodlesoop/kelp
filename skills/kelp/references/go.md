# Calling Go

`import go "path" as Name` gives a package's exported functions, variables,
constants and types. There are no bindings to write. A third-party package
must be required by the project's `go.mod` (`project.md`).

Keep this in wrapper modules. Application code calls the wrapper's Kelp types
and effects.

## The rules

- A call needs `Go` in the brackets unless the compiler proves the function
  pure (`strings.ToUpper`, `strconv.Atoi`). Leave it
  out and see: no list says which are pure.
- A last result of type `error` disappears and becomes `Fail<Go.Error>`.
  `Go.errorMessage` reads it. For one that never comes, `Go.sure(reason, action)`
  gives the result.
- A leading `context.Context` parameter is not written: the call gets the context
  of the task it runs in, and needs `Async`. So `Exec.CommandContext("ls")` inside
  `Task.timeout` is killed when the time is up.
- Extra arguments of a variadic function are listed, `Filepath.Join("a", "b")`.
  For ones known only at run time, name the function first; it then takes a slice:
  `join = Filepath.Join`, `join(Go.arrayToSlice(parts))`.
- Several results are a tuple; none is `()`.
- A Go named type `T` of package `P` is `P.T`, `*T` is `Go.Ptr<P.T>`. Methods
  and fields are reached with `.`, without importing further packages.
- `int` and `int64` are `Int`, `int32` `Int32`, `rune` `Char`, `byte` `Byte`,
  `float64` `Float`. Inside a slice or map or behind a pointer Go's `int` is
  `Go.Int` (`Go.toInt`, `Go.fromInt`). `uint32` is `UInt32` and so on.
  `Go.underlying(value)` is the plain value of a Go named type (`fs.FileMode`).
- `[]T` is `Go.Slice<T>`, `[]byte` `Go.Bytes`, `map[K]V` `Go.Map<K, V>`; they
  are mutable Go values. `Go.arrayToSlice`, `Go.sliceToArray`,
  `Go.arrayToMap`, `Go.mapToArray` copy; `Go.sliceGet` and `Go.mapGet` give an
  `Option`. All operations on them need `Go`. An `Array` can be passed where Go
  only reads the slice.
- A struct or interface is made like a declared type, `Http.Cookie(Name = "a")`,
  `Io.Writer(Write = (bytes) -> ...)` (one function per method). A struct that
  must not be copied (`Http.Server`) comes as a pointer. `Go.ptr(Strings.Builder())`
  is a pointer to a new zero value.
- A struct value never changes: `Http.Cookie(...cookie, Value = "c")`. Through
  a pointer, `Go.update(server, (Addr = ":1"))`; reading a field through a
  pointer needs `Go`.
- A pointer, interface or function result is assumed not nil, and nil crashes
  naming the function. `Go.optional(call)` gives an `Option` instead, and
  `Go.nil` passes nil. What is well known to be nil at times is an `Option`
  already (`cmd.Process`, the entry `Filepath.WalkDir` passes). An `error` that Go
  passes to a callback is a plain `Go.Error` and may be nil:
  `if !Errors.Is(problem, Go.nil) { fail(problem) }`.
- `Go.deref(pointer)` is the value behind a pointer. `GoTime.Duration(n)` makes a Go
  number type from an `Int`.
- A match arm `Type name` tests a Go value's type:
  `Go.Ptr<Url.Error> u -> ...`. For a particular error, `import go "errors"` and
  `Errors.Is(error, Io.EOF)`. Both read Go memory and need `Go`, which the
  function given to `mapError` may not have: write `match try(() -> ...)`.
- A Kelp function can be passed where Go wants a `func`. It may require
  effects: the function that hands it over then requires them too, so a request
  handler uses the handlers installed around the server. Where Go expects an
  `error` result it may require `Fail<Go.Error>`.
- A Go function given to Go stays as it is, nil results included:
  `Http.Transport(Proxy = Http.ProxyFromEnvironment)`.
- A Go value stands wherever a Go interface is expected that it implements:
  `Io.Reader reader = Strings.NewReader("a")`, also as a field, a result or an item of
  an array. Say the interface's type in a binding when nothing else does.
- An `error` that Go gives your function is an `Option<Go.Error>`:
  `(path, entry, error) -> match error { Some(why) -> ..., None -> ... }`.
- Go's time from an `Instant`, with `import go "time" as GoTime`:
  `GoTime.Parse(GoTime.RFC3339Nano, instant.format())`.
- Text from Go that is not UTF-8 has the bad bytes replaced with U+FFFD.

```kelp
import Std.Go
import Std.String
import go "net/http" as Http
import go "net/url" as Url
import go "sort" as Sort
import go "strconv" as Strconv
import go "strings" as Strings
import go "time" as Time

// An `error` result is a failure; `try` or `mapError` handle it.
Int port[Fail<String>](String text) {
  mapError((error) -> error.errorMessage(), () -> Strconv.Atoi(text))
}

Array<String> fields[Go](String text) {
  Strings.Fields(text).sliceToArray()
}

// A callback, over a Go slice that Go changes in place.
Array<String> byLength[Go](Array<String> words) {
  slice = Go.arrayToSlice(words)
  Sort.SliceStable(slice, (i, j) -> size(slice.sliceGet(i)) < size(slice.sliceGet(j)))
  slice.sliceToArray()
}

Int size(Option<String> word) {
  match word {
    Some(text) -> text.length(),
    None -> 0
  }
}

structs[Test, Go]() {
  cookie = Http.Cookie(Name = "session", Value = "a")
  Test.assertEqual("b", Http.Cookie(...cookie, Value = "b").Value)
  server = Http.Server(Addr = ":1")
  Go.update(server, (Addr = ":2"))
  Test.assertEqual(":2", server.Addr)
  table = Go.arrayToMap([("a", 1)])
  table.mapSet("b", 2)
  Test.assertEqual(Some(2), table.mapGet("b"))
}

// Reading a field through a pointer is a Go effect.
String operation[Go](Go.Error error) {
  match error {
    Go.Ptr<Url.Error> url -> url.Op,
    else -> "other"
  }
}

calls[Test, Go]() {
  Test.assertEqual(Ok(80), try(() -> port("80")))
  Test.assertEqual(["a", "b"], fields(" a b "))
  Test.assertEqual(["a", "ccc"], byLength(["ccc", "a"]))
  // A method of a Go value, and arithmetic on a Go number type.
  Test.assertEqual("1m30s", (90 * Time.Second).String())
}
```

## A server

An application serves and fetches with the wrapper `Lib.Http` (`result/Lib.Http.txt` of
`nix build .#doc`; `examples/uptime` in the Kelp repository is a whole service). What
follows shows how such a wrapper hands Kelp functions to Go.

A callback's effects become requirements of whoever hands it over, so the logic
stays behind effects and one handler around the server serves every request.
Go may call from several goroutines; `State` is safe for that.

```kelp
import Std.Go
import go "net/http" as Http
import go "net/http/httptest" as Httptest

effect Hits {
  Int hit(String path)
}

respond[Go](Http.ResponseWriter writer, Int status, String body) {
  writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
  writer.WriteHeader(status)
  match writer.Write(Go.stringToBytes(body)) {
    // Nothing to do when the client has gone away.
    Fail.raise(_) -> abort (),
    else -> ()
  }
}

serve[Go, Hits](Http.ResponseWriter writer, Go.Ptr<Http.Request> request) {
  if request.Method == "POST" {
    respond(writer, 200, "${Hits.hit(request.URL.Path)}")
  } else {
    respond(writer, 405, "use POST")
  }
}

Go.Ptr<Http.ServeMux> routes[Go, Hits]() {
  mux = Http.NewServeMux()
  mux.HandleFunc("/", serve)
  mux
}

// Counts live in one `State` around everything that serves.
(a, Int) counting[Go, r](a fn[Go, Hits, r]() action) {
  runState(0, () -> match action() {
    Hits.hit(_) -> State.modify((n) -> (n + 1, n + 1))
  })
}

main[Go]() {
  _ = counting(() -> match Http.ListenAndServe("127.0.0.1:8080", routes()) {
    Fail.raise(_) -> abort (),
    else -> ()
  })
}

// `httptest` runs a server's routes without a network.
serves[Test, Go]() {
  recorder = Httptest.NewRecorder()
  _ = counting(() -> {
    mux = routes()
    mux.ServeHTTP(Httptest.NewRecorder(), Httptest.NewRequest("POST", "/a", Go.nil))
    mux.ServeHTTP(recorder, Httptest.NewRequest("POST", "/a", Go.nil))
  })
  Test.assertEqual(200, recorder.Code)
  Test.assertEqual("2", recorder.Body.String())
}
```

A Go value passes where a Go interface is expected, as `recorder` does above.

## A library for Go and C

When Go, Swift or Kotlin has the `main`, Kelp is a library: `library` handles an
effect, and its operations are what the others call.

```kelp
import Std.Go
import Std.String
import go "errors" as Errors

effect Names {
  /// The number of names so far.
  Int count(),
  /// `(Int, error)` in Go.
  Result<Go.Error, Int> add(String name)
}

a library[Go, Async, r](a fn[Names, Go, Async, r]() serve) {
  (result, _) = runState(0, () -> match serve() {
    Names.count() -> State.get(),
    Names.add(name) -> if name.isEmpty() {
      Err(Errors.New("a name has a letter"))
    } else {
      Ok(State.modify((n) -> (n + 1, n + 1)))
    }
  })
  result
}

// A test is the caller.
counting[Test, Go, Async]() {
  library(() -> {
    match Names.add("Ann") {
      Ok(count) -> Test.assertEqual(1, count),
      Err(error) -> unreachable(error.errorMessage())
    }
    Test.assertEqual(1, Names.count())
  })
}
```

The project's `flake.nix` names the library:

```nix
libraries.names = {
  module = "Names";
  c = "nm";          # also nmCount and nmAdd for C, in names/names.h; leave it out without C
};
```

```sh
nix build .#names-release --out-link names   # the Go package example.org/app/names, in its place
```

- The import path is the library's name in the module of the project's `go.mod`. For
  another Go module say `path = "example.org/other/names"`, and link it there.

- Go gets `names.Count() int64` and `names.Add(string) (int64, error)`. The first
  call starts `library`; it lives as long as the process, and with it the handlers
  around `serve`.
- Go may call from many goroutines at once. Shared data goes in one `State`.
- Parameters and results are text, numbers, `Bool` and Go types, no Kelp types of
  your own. C gets the operations on text, numbers and `Bool`.
- A crash in an operation is its error, or a panic where it returns none. A crash
  of `library` itself, or of a task it started, ends it for good.
- A call under way when the library ends is cut short. An operation without a result
  then returns silently, so give one whose caller must know a `Bool` or a
  `Result<Go.Error, ()>`.
- Before it calls `serve`, `library` must not run Go code that calls the package.
- Build it again after a change; commit the Kelp, not the package: git ignores `/names`.
- On a hot path read Go's buffers in place (`Go.bytesGet`, `Go.sliceSet`): this
  allocates nothing.
