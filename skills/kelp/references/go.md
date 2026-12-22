# Calling Go

`import go "path" as Name` gives a package's exported functions, variables,
constants and types. There are no bindings to write. A third-party package
must be required by the project's `go.mod` (`kelp deps` adds it).

Keep this in wrapper modules. Application code calls the wrapper's Kelp types
and effects.

## The rules

- A call needs `Go` in the brackets unless the compiler proves the function
  pure (`strings.ToUpper`, `strconv.Atoi`). If it does not compile without,
  add it.
- A last result of type `error` disappears and becomes `Fail<Go.Error>`.
  `Go.errorMessage` reads it.
- Several results are a tuple; none is `()`.
- A Go named type `T` of package `P` is `P.T`, `*T` is `Go.Ptr<P.T>`. Methods
  and fields are reached with `.`, without importing further packages.
- `int` and `int64` are `Int`, `int32` `Int32`, `rune` `Char`, `byte` `Byte`,
  `float64` `Float`. Inside a slice or map or behind a pointer Go's `int` is
  `Go.Int` (`Go.toInt`, `Go.fromInt`).
- `[]T` is `Go.Slice<T>`, `[]byte` `Go.Bytes`, `map[K]V` `Go.Map<K, V>`; they
  are mutable Go values. `Go.arrayToSlice`, `Go.sliceToArray`,
  `Go.arrayToMap`, `Go.mapToArray` copy; `Go.sliceGet` and `Go.mapGet` give an
  `Option`. All operations on them need `Go`. An `Array` can be passed where Go
  only reads the slice.
- A struct or interface is made like a declared type, `Http.Cookie(Name = "a")`,
  `Io.Writer(Write = (bytes) -> ...)` (one function per method). A struct that
  must not be copied (`Http.Server`) comes as a pointer.
- A struct value never changes: `Http.Cookie(...cookie, Value = "c")`. Through
  a pointer, `Go.update(server, (Addr = ":1"))`; reading a field through a
  pointer needs `Go`.
- A pointer, interface or function result is assumed not nil, and nil crashes
  naming the function. `Go.optional(call)` gives an `Option` instead, and
  `Go.nil` passes nil.
- A match arm `Type name` tests a Go value's type:
  `Go.Ptr<Url.Error> u -> ...`.
- A Kelp function can be passed where Go wants a `func`. It may require only
  `Go`, and `Fail<Go.Error>` where Go expects an `error` result: handle every
  other effect inside it. A handler installed around the caller is not visible
  in it.
- A Go value can be passed where Go wants an interface it implements.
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
  mapError(() -> Strconv.Atoi(text), (error) -> Go.errorMessage(error))
}

Array<String> fields[Go](String text) {
  Go.sliceToArray(Strings.Fields(text))
}

// A callback, over a Go slice that Go changes in place.
Array<String> byLength[Go](Array<String> words) {
  slice = Go.arrayToSlice(words)
  Sort.SliceStable(slice, (i, j) -> size(Go.sliceGet(slice, i)) < size(Go.sliceGet(slice, j)))
  Go.sliceToArray(slice)
}

Int size(Option<String> word) {
  match word {
    Some(text) -> String.length(text),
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
  Go.mapSet(table, "b", 2)
  Test.assertEqual(Some(2), Go.mapGet(table, "b"))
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

## A server, and state that callbacks share

`State` cannot reach into a callback, so what requests share lives in Go values
behind a lock. Keep such a module apart, as a wrapper, and keep the decisions
(routing, rules) in pure functions that the callback calls.

```kelp
import Std.Go
import Std.Process
import go "net/http" as Http
import go "net/http/httptest" as Httptest
import go "sync" as Sync

type Counters(Go.Ptr<Sync.Mutex> lock, Go.Map<String, Int> counts)

Counters counters[Go]() {
  Counters(lock = Sync.Mutex(), counts = Go.arrayToMap([]))
}

Int hit[Go](Counters counters, String name) {
  using(() -> counters.lock.Lock(), (_) -> counters.lock.Unlock(), (_) -> {
    next = getOr(Go.mapGet(counters.counts, name), 0) + 1
    Go.mapSet(counters.counts, name, next)
    next
  })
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

serve[Go](Counters counters, Http.ResponseWriter writer, Go.Ptr<Http.Request> request) {
  if request.Method == "POST" {
    respond(writer, 200, "${hit(counters, request.URL.Path)}")
  } else {
    respond(writer, 405, "use POST")
  }
}

Go.Ptr<Http.ServeMux> routes[Go](Counters counters) {
  mux = Http.NewServeMux()
  mux.HandleFunc("/", (writer, request) -> serve(counters, writer, request))
  mux
}

main[Go]() {
  match Http.ListenAndServe("127.0.0.1:8080", routes(counters())) {
    Fail.raise(error) -> abort Process.printError(Go.errorMessage(error)),
    else -> ()
  }
}

// `httptest` runs a server's routes without a network.
counts[Test, Go]() {
  shared = counters()
  _ = hit(shared, "/a")
  recorder = Httptest.NewRecorder()
  routes(shared).ServeHTTP(recorder, Httptest.NewRequest("POST", "/a", Go.nil))
  Test.assertEqual(200, recorder.Code)
  Test.assertEqual("2", recorder.Body.String())
}
```

A Go value passes where Go wants an interface, as `recorder` does above; a Kelp
function's parameter takes only its own type.
