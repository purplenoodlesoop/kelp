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

These exist and ship with the compiler, imported as `Lib.Name`; `nix build .#doc` writes
`result/Lib.Name.txt`:

- Text and bytes: `Lib.Hex`, `Lib.Base64`.
- Other programs: `Lib.Command`, or `Lib.Program` to talk with one that runs, over pipes or a terminal.
  Own command line: `Lib.Flags`, and who types there: `Lib.Terminal`.
- Users, the modes and owners of files, links and pipes, and who may connect to a socket:
  `Lib.Unix`. A folder that no path leads out of: `Lib.Folder`.
- QR codes: `Lib.Qr`.
- A database in a file: `Lib.Sqlite`.
- The web: `Lib.Http` (messages and a client), `Lib.Http.Server` (routes and a server, also one that
  hands requests on), both with TLS, Unix sockets and bodies in parts; `Lib.Http.Testing` (a server
  for a test); `Lib.Url` (addresses), `Lib.Query` (a type as the query
  of an address or the body of a form).
- Remote calls: `Lib.Rpc.Server` (gRPC, gRPC-Web and Connect), `Lib.Rpc.Client` (gRPC, or
  Connect for a server without HTTP/2) and `Lib.Rpc`, the methods and errors of both, with the
  messages of `Lib.Protobuf`. `protoc-gen-kelp` writes the types from a `.proto`; a
  file of types beside it gives fields types of Kelp's, `island.v1.Peer.address =
  Lib.Ip.Ip`, or `Option<...>` for one that may be missing. A number that is 0 counts as
  missing unless the field is `optional` in the `.proto`. Google's messages are
  `Lib.Protobuf.Timestamp` and so on, and a `Timestamp` can be a `Std.Time.Instant`.
- Addresses: `Lib.Ip` (IP addresses, networks, endpoints), `Lib.Dns` (those of a host).
- Bytes both ways: `Lib.Tcp`, `Lib.Tls` over it, and `Lib.LocalSocket` over a Unix socket, with
  who calls. `Lib.Connection` is what all three give. `Lib.Udp`: a question and its answer.
- A Linux machine's network: `Lib.Network` (interfaces, addresses, routes and their
  changes), `Lib.WireGuard`, `Lib.Firewall`, all by `Lib.InterfaceName`. The rules of the
  last are `Lib.PacketRules`, which decides about a packet on any system.
- Other programs of the machine: `Lib.DBus` (the system bus of Linux: a service is a type
  whose fields are its methods and signals).
- Cryptography: `Lib.Hash` (SHA-256), `Lib.Key` (shared keys, HMAC, HKDF),
  `Lib.Sealing` (encrypting under a key), `Lib.X25519`, `Lib.Ed25519`,
  `Lib.MlKem`, `Lib.MlDsa`, `Lib.Ssh` (keys and certificates), `Lib.Certificate`
  (TLS certificates that sign themselves, and an authority of one's own), `Lib.Bip39` (keys as words).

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

## Pages for the inside

| Question | `references/` |
|---|---|
| The Go library takes a language in a text (regular expressions, SQL). | `language-as-data.md` |
| Something in the interface repeats the name of a field. | `names-from-types.md` |
| It talks to the network, a disk or a database. | `service.md` |
| How does the private part hold Go values, wait, release, stay pure? | `go-side.md` |
| Where does the file go, what about `go.mod`, what before sending it? | `publishing.md` |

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
- Every function and type has a `///` comment, which is the manual.
