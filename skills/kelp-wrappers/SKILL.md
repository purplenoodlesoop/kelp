---
name: kelp-wrappers
description: How to write a Kelp wrapper library over a Go library. Use it whenever Kelp code needs something the standard library lacks (a database, HTTP, regular expressions, hashing, a cloud or chat API), whenever `import go` is about to appear next to application logic, and whenever a module under Lib is written or changed. Load the `kelp` skill first for the language.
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
3. **Write the wrapper**, with tests.
4. **Send it to the Kelp repository** (`github.com/purplenoodlesoop/kelp`), so
   that nobody writes it again. Ask before opening a pull request: it publishes
   the code.

These exist and ship with the compiler, imported as `Lib.Name` and documented by
`kelp doc Lib.Name`:

- Text and bytes: `Lib.Hex`, `Lib.Base64`, `Lib.Query` (the query of a URL).
- Other programs: `Lib.Command`. The program's own command line: `Lib.Flags`,
  and whoever types at it: `Lib.Terminal`.
- Users, and the modes and owners of files: `Lib.Unix`.
- QR codes: `Lib.Qr`.
- A database in a file: `Lib.Sqlite`.
- An HTTP server and client: `Lib.Http` (TLS, Unix sockets, bodies in parts).
- Remote calls: `Lib.Rpc.Server` (gRPC, gRPC-Web and Connect), `Lib.Rpc.Client` and
  `Lib.Rpc`, the methods and errors of both, with the
  messages of `Lib.Protobuf`. `protoc-gen-kelp` writes the types from a `.proto`; a
  file of types beside it gives fields types of Kelp's, `island.v1.Peer.address =
  Lib.Ip.Ip`, or `Option<...>` for one that may be missing. A number that is 0 counts as
  missing unless the field is `optional` in the `.proto`.
- Addresses: `Lib.Ip` (IP addresses, networks, endpoints).
- A Linux machine's network: `Lib.Network` (interfaces, addresses, routes and their
  changes), `Lib.WireGuard`, `Lib.Firewall`. The rules of the last are
  `Lib.PacketRules`, which decides about a packet on any system.
- Other programs of the machine: `Lib.DBus` (the system bus of Linux),
  `Lib.LocalSocket` (bytes over a Unix socket, with who calls),
  `Lib.Udp` (a question and its answer in datagrams).
- Cryptography: `Lib.Hash` (SHA-256), `Lib.Key` (shared keys, HMAC, HKDF),
  `Lib.Sealing` (encrypting under a key), `Lib.X25519`, `Lib.Ed25519`,
  `Lib.MlKem`, `Lib.MlDsa`, `Lib.Ssh` (keys and certificates), `Lib.Certificate`
  (TLS certificates that sign themselves), `Lib.Bip39` (keys as words).

They are also the best wrappers to learn from: `lib/Lib/` of the Kelp repository.

## Shape of a wrapper

- One module, named for what it does, not for the Go package.
- No Go type in any visible signature. Hold Go values in `opaque type`s.
- Its own error type, with variants a caller can act on. Turn `Go.Error` into
  it at the boundary with `mapError`, and keep the Go message.
- Expose what the application needs, not what the Go package offers. Fewer
  functions, typed more tightly.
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
  test their logic with a fake. Pure work on values is plain functions.
- Every function and type has a `///` comment: `kelp doc` is the manual.

## A library of values

```kelp regex/Regex.kelp
/// Regular expressions, over Go's `regexp` (RE2 syntax).

import Std.Go
import go "regexp" as Regexp

/// A compiled expression.
opaque type Pattern(Go.Ptr<Regexp.Regexp> handle)

/// The expression is malformed.
type PatternError(String message)

/// Compiles an expression once, to be used many times.
Pattern compile[Go, Fail<PatternError>](String expression) {
  handle = mapError(
    (error) -> PatternError(message = Go.errorMessage(error)),
    () -> Regexp.Compile(expression)
  )
  Pattern(handle)
}

/// Whether the expression matches somewhere in the text.
Bool matches[Go](Pattern pattern, String text) {
  Pattern(handle) = pattern
  handle.MatchString(text)
}

/// Every match, from left to right.
Array<String> findAll[Go](Pattern pattern, String text) {
  Pattern(handle) = pattern
  // A Go slice is mutable: copy it into an Array before it leaves.
  Go.sliceToArray(handle.FindAllString(text, -1))
}
```

```kelp regex/Main.kelp
import Regex

finds[Test, Go]() {
  found = try(() -> Regex.findAll(Regex.compile("[0-9]+"), "a1 b22"))
  Test.assertEqual(Ok(["1", "22"]), found)
}

rejects[Test, Go]() {
  match Regex.compile("(") {
    Fail.raise(_) -> abort (),
    else -> Test.assert(False)
  }
}
```

## A service

An operation cannot require `Fail`, so it returns a `Result`, and a function of
the module turns that into a failure for callers.

```kelp web/Web.kelp
/// Fetching pages over HTTP, with Go's `net/http`.

import Std.Go
import go "io" as Io
import go "net/http" as Http

/// What a server answered.
type Page(Int status, String body)

/// The request did not get an answer.
type WebError(String message)

/// The network. `run` handles it for real.
effect Web {
  Result<WebError, Page> fetch(String url)
}

/// The page at the address, whatever its status.
Page get[Web, Fail<WebError>](String url) {
  match Web.fetch(url) {
    Ok(page) -> page,
    Err(error) -> fail(error)
  }
}

/// Handles `Web` with real requests.
a run[Go, r](a fn[Web, r]() action) {
  match action() {
    Web.fetch(url) -> try(() -> _request(url))
  }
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
import Web (Web, Page, WebError)

Bool isUp[Web, Fail<WebError>](String url) {
  page = Web.get(url)
  page.status == 200
}

main[Go]() {
  _ = try(() -> Web.run(() -> isUp("https://example.org")))
  ()
}

upWhenAnswering200[Test]() {
  result = match try(() -> isUp("x")) {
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
    _ = _sure("a hash takes every byte", () -> mac.Write(Go.fromBytes(message)))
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

Before sending it: `kelp fmt`, tests as an end-to-end case under
`tests/lib_<name>/`, `nix flake check`. See the `kelp-contributing` skill.
