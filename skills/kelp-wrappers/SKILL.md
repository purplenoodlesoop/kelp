---
name: kelp-wrappers
description: How to design and write a Kelp wrapper library over a Go library - an interface of Kelp's own, typed and made of data, that shows nothing of the Go library. Use it whenever Kelp code needs something the standard library lacks (a database, HTTP, regular expressions, hashing, a cloud or chat API), whenever `import go` is about to appear next to application logic, and whenever a module under Lib is written or changed. Load the `kelp` skill first for the language.
---

# Wrapper libraries

The standard library is small on purpose. Everything else comes from Go, and
application code never sees Go: it uses a wrapper with Kelp types and effects.

1. **Wrap an existing Go library.** Never write your own database driver,
   parser, protocol or cryptography, and never use raw Go calls in application
   code.
2. **Propose the library first.** Before writing anything, tell the person you
   work for: two or three candidates (Go's standard library first), what each
   costs as a dependency, how well it is maintained, and your recommendation.
3. **Show the interface**, as calls in an application, then write the wrapper, with tests.
4. **Send it to the Kelp repository** (`github.com/purplenoodlesoop/kelp`), so
   that nobody writes it again. Ask before opening a pull request: it publishes
   the code.

These exist and ship with the compiler, imported as `Lib.Name` and documented by
`kelp doc Lib.Name`:

- Text and bytes: `Lib.Hex`, `Lib.Base64`.
- Other programs: `Lib.Command`. The program's own command line: `Lib.Flags`,
  and whoever types at it: `Lib.Terminal`, which also runs a program for that person to watch.
- Users, the modes and owners of files, and who may connect to a socket: `Lib.Unix`.
- QR codes: `Lib.Qr`.
- A database in a file: `Lib.Sqlite`.
- The web: `Lib.Http` (messages and a client), `Lib.Http.Server` (routes and a server), both with
  TLS, Unix sockets and bodies in parts; `Lib.Url` (addresses), `Lib.Query` (a type as the query
  of an address or the body of a form).
- Remote calls: `Lib.Rpc.Server` (gRPC, gRPC-Web and Connect), `Lib.Rpc.Client` (gRPC, or
  Connect for a server without HTTP/2) and `Lib.Rpc`, the methods and errors of both, with the
  messages of `Lib.Protobuf`. `protoc-gen-kelp` writes the types from a `.proto`; a
  file of types beside it gives fields types of Kelp's, `island.v1.Peer.address =
  Lib.Ip.Ip`, or `Option<...>` for one that may be missing. A number that is 0 counts as
  missing unless the field is `optional` in the `.proto`.
- Addresses: `Lib.Ip` (IP addresses, networks, endpoints).
- A Linux machine's network: `Lib.Network` (interfaces, addresses, routes and their
  changes), `Lib.WireGuard`, `Lib.Firewall`, all by `Lib.InterfaceName`. The rules of the
  last are `Lib.PacketRules`, which decides about a packet on any system.
- Other programs of the machine: `Lib.DBus` (the system bus of Linux: a service is a type
  whose fields are its methods and signals),
  `Lib.LocalSocket` (bytes over a Unix socket, with who calls),
  `Lib.Udp` (a question and its answer in datagrams).
- Cryptography: `Lib.Hash` (SHA-256), `Lib.Key` (shared keys, HMAC, HKDF),
  `Lib.Sealing` (encrypting under a key), `Lib.X25519`, `Lib.Ed25519`,
  `Lib.MlKem`, `Lib.MlDsa`, `Lib.Ssh` (keys and certificates), `Lib.Certificate`
  (TLS certificates that sign themselves), `Lib.Bip39` (keys as words).

`Lib.Ip`, `Lib.Key` and `Lib.X25519` are good to learn from.

## The interface comes first, and it is Kelp's

A wrapper does not translate a Go library. It answers: **what would this look like
if it had been invented in Kelp?** Write the calls you want to read in an
application, then the types they need, and only then open the Go package's
documentation. Its functions, options, names and order of calls are details of the
private part, and must not be guessable from the visible one.

1. **No language inside a text.** SQL, regular expressions, `"/users/{id}"`, selectors,
   format strings, object paths, header lines: each is data that was flattened. Give
   the data a type and write the text in a private function. A caller never
   concatenates, escapes or parses to use a wrapper, and an injection cannot be
   written.
2. **No name twice.** What a type already names (a column, an option, a field, a
   parameter) is taken from the type, by derivation or with `Each`. A text that has to
   agree with a field somewhere else is a mistake waiting for a typo.
3. **What cannot be is not a value.** Two fields that can contradict each other are one
   variant too few. Nothing is documented as "must" or "only when"; no function
   crashes on an argument that its type lets through; no operation answers with a
   variant that does not belong to the question.
4. **A meaning has a type.** Not `Int` for a port, a mode or a status, `String` for an
   address, a unit or a mode of use, `Bool` for one of two ways, `Bytes` for a
   certificate. Types that exist are used: `Lib.Ip`, `Duration`, `Secret`, `Textual`.
5. **One way, with few words.** Small parts that combine, instead of an option or a
   function for each case. What two functions share is a function. What a caller writes
   the same way every time belongs in the wrapper.
6. **No way around it.** There is no `raw`, `unsafe` or `other(String)` that takes what the
   types do not say. When something is missing, the wrapper grows; ask when it would
   take much.
7. **Errors say what to do.** A variant for each thing a caller can act on, with what it
   is about in typed fields, and one for the rest with the message.

Show the person you work for the interface, as calls in an application, before
you write the inside.

**The mistakes are tests.** For each kind of mistake that the interface rules out
(a wrong type, a misspelled name, a missing part), add a program that must not
compile, `tests/err_lib_<name>/`, and look at the message: it has to name what the
caller wrote, not the machinery of the library.

Signs that the Go library shows through: a `String` parameter whose format the
comment explains; a comment that lists valid values; an options record in which most
fields are left out; names like `Handle`, `Client`, `Config`, `Exec`; two calls that must
come in an order; `unreachable` behind an argument; the same text in two places.

## Shape of a wrapper

- One module, named for what it does, not for the Go package.
- No Go type in any visible signature. Hold Go values in `opaque type`s.
- Its own error type. Turn `Go.Error` into it at the boundary with `mapError`, and keep
  the Go message.
- Private helpers start with `_`.
- An opaque type derives nothing. Give callers what they need: `instance Eq<Key>`
  without a body is the derived one, `instance Show<Ip> { show(ip) { format(ip) } }`
  your own. A secret gets no `Show`.
- A type that is written as a text, such as an address, has `parse` and `format`, and
  an instance of `Textual` made of them: `instance Textual<Ip> { parse(text) {
  parse(text) }, format(ip) { format(ip) } }`. JSON, `Lib.Sqlite` and options take it
  from there. A secret has none.
- Reading text is `parse` and gives an `Option`, or `Fail` when the reason
  matters; writing it is `format`.
- Reading or changing the outside world (network, disk, a database) is an
  **effect**, with a handler `run` that does it for real, so that applications
  test their logic with a fake. An operation for each question, with the answer to
  that question. Pure work on values is plain functions.
- Every function and type has a `///` comment: `kelp doc` is the manual.

## A language becomes data

Go's `regexp` takes a text in a language of its own, which can be malformed, and in
which `.` in a name matches anything. Written as data, a pattern cannot be malformed,
so there is no error to handle, and a text in it is only that text.

```kelp pattern/Pattern.kelp
/// Finding text by its form, over Go's `regexp`.

import Std.Array
import Std.Go
import Std.String
import go "regexp" as Regexp

/// The form of a piece of text.
type Pattern =
  /// Exactly this text.
  | Text(String)
  | Digit
  | Letter
  /// One after another.
  | Sequence(Array<Pattern>)
  /// The first of these that fits.
  | Either(Array<Pattern>)
  /// As often as it fits, at least once.
  | Many(Pattern)

/// Every piece of the text that has the form, from left to right.
Array<String> findAll[Go](Pattern pattern, String text) {
  // A Go slice is mutable: copy it into an Array before it leaves.
  Go.sliceToArray(Regexp.MustCompile(_written(pattern)).FindAllString(text, -1))
}

String _written(Pattern pattern) {
  match pattern {
    Text(text) -> Regexp.QuoteMeta(text),
    Digit -> "[0-9]",
    Letter -> "\\p{L}",
    Sequence(parts) -> String.join(Functor.map(parts, _written), ""),
    Either(parts) -> "(?:${String.join(Functor.map(parts, _written), "|")})",
    Many(part) -> "(?:${_written(part)})+"
  }
}
```

```kelp pattern/Main.kelp
import Pattern (Pattern)

findsVersions[Test, Go]() {
  number = Many(Digit)
  version = Sequence([number, Text("."), number])
  Test.assertEqual(["1.12", "2.0"], Pattern.findAll(version, "from 1.12 to 2.0, not 3x4"))
}
```

## Names come from types

`Each<Column, Device>` is the record `Device` with every field in a `Column`:
`(Column<String> name, Column<Int> since)`. With an instance that derives the names, a
caller writes `device.since`, and the compiler knows that it exists and that it is a
number. The library writes `Each<Column, row>` with its own type variable, so that the caller
names the row and nothing else.

```kelp names/Table.kelp
/// The columns of a type, by its fields.

import Std.Json

/// A column that holds an `a`.
opaque type Column<a>(String name)

/// A table with a row for each `row`.
opaque type Table<row>(String name, Each<Column, row> columns)

/// `Table<Device> devices = Table.of("devices")`
Table<row> of[Columns<Each<Column, row>>](String name) {
  Table(name, columns = Columns.columns())
}

/// Which rows are meant.
opaque type Condition(String text)

/// The column holds this value.
Condition is[Show<a>](Column<a> column, a value) {
  Condition(text = "${column.name} = ${value}")
}

/// What finds these rows, for a person to read.
String explain(Table<row> table, Condition fn(Each<Column, row>) condition) {
  "${table.name} where ${condition(table.columns).text}"
}

/// Records of columns, by derivation.
class Columns<a> {
  a columns()
}

instance Columns<Record<label, fields>>[_Fields<fields>] {
  columns() { Record(fields = _Fields.all()) }
}

class _Fields<a> {
  a all()
}

instance _Fields<NoFields> {
  all() { NoFields }
}

instance _Fields<Field<label, column, rest>>[Known<label>, _Named<column>, _Fields<rest>] {
  all() {
    Label<label> label = Known.label()
    Field(
      value = _Named.named(getOr(label.external, Json.snakeCase(label.name))),
      rest = _Fields.all()
    )
  }
}

class _Named<a> {
  a named(String name)
}

instance _Named<Column<a>> {
  named(name) { Column(name) }
}
```

```kelp names/Main.kelp
import Table (Column, Table)

type Device(String name, Int since, Bool isLost)

Table<Device> devices = Table.of("devices")

namesTheColumnByItsField[Test]() {
  lost = Table.explain(devices, (device) -> Table.is(device.isLost, True))
  Test.assertEqual("devices where is_lost = True", lost)
}
```

`device.isLots` is then the error "has no field isLots, did you mean isLost?", and
`Table.is(device.since, "monday")` "expected Int, found String".

## A service

An operation cannot require `Fail`, so it returns a `Result`, and a function of
the module turns that into a failure for callers, with `orRaise`.

```kelp web/Web.kelp
/// Fetching pages over HTTP, with Go's `net/http`.

import Std.Go
import Std.String
import go "io" as Io
import go "net/http" as Http
import go "net/url" as Url

/// What a server answered.
type Page(Int status, String body)

/// The request did not get an answer.
type WebError(String message)

/// A page on a host: `Address(host = "example.org", path = ["news", "today"])`.
type Address(String host, Array<String> path)

/// The network. `run` handles it for real.
effect Web {
  Result<WebError, Page> fetch(Address address)
}

/// The page at the address, whatever its status.
Page get[Web, Fail<WebError>](Address address) {
  orRaise(Web.fetch(address))
}

/// Handles `Web` with real requests.
a run[Go, r](a fn[Web, r]() action) {
  match action() {
    Web.fetch(address) -> try(() -> _request(_url(address)))
  }
}

String _url(Address address) {
  String.join(["https://${address.host}"] ++ Functor.map(address.path, Url.PathEscape), "/")
}

Page _request[Go, Fail<WebError>](String url) {
  mapError(
    (error) -> WebError(message = Go.errorMessage(error)),
    () -> {
      response = Http.Get(url)
      using(
        () -> response.Body,
        (body) -> _close(body),
        (body) -> {
          text = Go.bytesToString(Io.ReadAll(body))
          Page(status = response.StatusCode, body = text)
        }
      )
    }
  )
}

_close[Go](Io.ReadCloser body) {
  // Nothing can be done when closing a body that was read fails.
  match body.Close() {
    Fail.raise(_) -> abort (),
    else done -> done
  }
}
```

The application's logic requires `Web`, and its test supplies the pages:

```kelp web/Main.kelp
import Web (Address, Web, Page, WebError)

Bool isUp[Web, Fail<WebError>](String host) {
  page = Web.get(Address(host, path = []))
  page.status == 200
}

main[Go]() {
  _ = try(() -> Web.run(() -> isUp("example.org")))
}

upWhenAnswering200[Test]() {
  result = match try(() -> isUp("example.org")) {
    Web.fetch(_) -> Ok(Page(status = 200, body = "")),
    else up -> up
  }
  Test.assertEqual(Ok(True), result)
}
```

## Things that bite

- A Go call needs `Go` unless proved pure, and a `(T, error)` function
  `Fail<Go.Error>`.
- A type that keeps functions of the caller's takes their effects as a parameter,
  `opaque type Route<r>(String path, String fn[r](String) answer)`. A caller writes
  `Route<[Orders, Go]>`, and `Route<[]>` when there are none.
- A nil pointer, interface or function result crashes with the Go function's
  name.
- Configure a library by making its structs, `Http.Client(Timeout = 0)`, and
  plug Kelp functions into its interfaces (`references/go.md` of the `kelp`
  skill).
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
  deadline that is over (`Lib.LocalSocket`, `Lib.Udp`). Test it against a silent peer
  under `Task.timeout`.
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
    mac = Hmac.New(() -> Sha256.New(), Go.fromBytes(expose(key.bytes)))
    _ = Go.sure("a hash takes every byte", () -> mac.Write(Go.fromBytes(message)))
    Go.toBytes(mac.Sum(Go.nil))
  })
}
```

- In a project, a library that is pure by nature may still ask for `Go`. Call it once,
  at the edge, into a type of your own; the rules after that are pure.
- The reason is checked by people: `kelp doc --trusted` lists them all. Say why no
  one can see a change and nothing but the arguments counts. A false one gives
  wrong results, since pure calls are shared and reordered, and pure tests not repeated.
- The action may perform only `Go` and `Fail`, and returns Kelp values: copy with
  `Go.toBytes` or `Go.sliceToArray` before it ends.
- Never declare what reads a clock, a file, the network or random numbers.
- It exists only in `Lib`.

## Where it goes

While it is being written, the wrapper is a module of your project. In the Kelp
repository it is `lib/Lib/<Name>.kelp`, imported as `Lib.<Name>`, and ships with
the compiler. A third-party Go module it needs is stated beside it in
`lib/Lib/<Name>.go.mod` as `require` lines, for instance
`require github.com/google/uuid v1.6.0`. A project that imports the wrapper is
told when its `go.mod` lacks one (E0012), and `nix run .#deps` adds it, as it does
for a Go package that your own wrapper imports. A visible Go
type in a `Lib` module is an error (E0013).

Before sending it: read "The interface comes first" once more against `kelp doc
Lib.<Name>`, `kelp fmt`, tests as an end-to-end case under
`tests/lib_<name>/`, `nix flake check`. See the `kelp-contributing` skill.
