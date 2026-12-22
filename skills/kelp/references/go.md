# Calling Go

`import go "path" as Name` gives a package's exported functions, variables,
constants and types. There are no bindings to write. A third-party package
must be required by the project's `go.mod` (`kelp deps` adds it).

Keep this in wrapper modules. Application code calls the wrapper's Kelp types
and effects.

## The rules

- Every call into Go needs `Go` in the brackets, also a harmless one.
- A last result of type `error` disappears and becomes `Fail<Go.Error>`.
  `Go.errorMessage` reads it.
- Several results are a tuple; none is `()`.
- A Go named type `T` of package `P` is the opaque type `P.T`, `*T` is
  `Go.Ptr<P.T>`. Methods and fields are reached with `.`.
- `int` and `int64` are `Int`, `int32` `Int32`, `rune` `Char`, `byte` `Byte`,
  `float64` `Float`. Inside a slice or map or behind a pointer Go's `int` is
  `Go.Int` (`Go.toInt`, `Go.fromInt`).
- `[]T` is `Go.Slice<T>`, `[]byte` `Go.Bytes`; they are mutable Go values.
  `Go.arrayToSlice` and `Go.sliceToArray` copy. All operations on them need
  `Go`.
- `Go.sliceGet(slice, i)` takes an `Int` index and gives an `Option`.
- A pointer, interface or function result is assumed not nil, and nil crashes
  naming the function.
- A Kelp function can be passed where Go wants a `func`.
- A Go value can be passed where Go wants an interface it implements: an
  `*os.File` as an `io.Reader`, a `hash.Hash` as an `io.Writer`.
- There is no `nil` to pass; give an empty value instead, as
  `Go.stringToBytes("")` for a `[]byte`.
- Methods of a Go value can be called without importing their package.
- Kelp cannot build a Go struct value or implement a Go interface: use the
  package's constructor functions (`Http.NewServeMux()`).

```kelp
import Std.Go
import Std.String
import go "sort" as Sort
import go "strconv" as Strconv
import go "strings" as Strings
import go "time" as Time

// An `error` result is a failure; `try` or `mapError` handle it.
Int port[Go, Fail<String>](String text) {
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

calls[Test, Go]() {
  Test.assertEqual(Ok(80), try(() -> port("80")))
  Test.assertEqual(["a", "b"], fields(" a b "))
  Test.assertEqual(["a", "ccc"], byLength(["ccc", "a"]))
  // A method of a Go value, and arithmetic on a Go number type.
  Test.assertEqual("1m30s", (90 * Time.Second).String())
}
```
