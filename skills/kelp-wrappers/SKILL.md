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

Look first in `lib/Lib/` of the Kelp repository: a module there is imported as
`Lib.Name` and documented by `kelp doc Lib.Name`.

## Shape of a wrapper

- One module, named for what it does, not for the Go package.
- No Go type in any visible signature. Hold Go values in `opaque type`s.
- Its own error type, with variants a caller can act on. Turn `Go.Error` into
  it at the boundary with `mapError`, and keep the Go message.
- Expose what the application needs, not what the Go package offers. Fewer
  functions, typed more tightly.
- Private helpers start with `_`.
- An opaque type derives nothing: write the `Eq`, `Show` and so on that callers
  need.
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
    () -> Regexp.Compile(expression),
    (error) -> PatternError(message = Go.errorMessage(error))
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
    },
    (error) -> WebError(message = Go.errorMessage(error))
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

- In a `Lib` module, a pure call the compiler cannot prove may be declared with
  `Go.pure("why it is", () -> ...)`, which removes `Go`. State a true reason: a
  wrong one gives wrong results from caches.
- A Go call needs `Go` unless proved pure, and a `(T, error)` function
  `Fail<Go.Error>`.
- A nil pointer, interface or function result crashes with the Go function's
  name.
- Configure a library by making its structs, `Http.Client(Timeout = 0)`, and
  plug Kelp functions into its interfaces (`references/go.md` of the `kelp`
  skill).
- Release with `using`, never with a last line that a failure skips.
- Secrets that pass through take and keep `Secret<String>`, and `expose` them
  only in the call that needs the text.
- Configuration is a value of a Kelp type given to `run`, not environment
  variables read inside.

## Where it goes

While it is being written, the wrapper is a module of your project. In the Kelp
repository it is `lib/Lib/<Name>.kelp`, imported as `Lib.<Name>`, and ships with
the compiler. A third-party Go module it needs is stated beside it in
`lib/Lib/<Name>.go.mod` as `require` lines, for instance
`require github.com/google/uuid v1.6.0`. A project that imports the wrapper is
told when its `go.mod` lacks one (E0012), and `nix run .#deps` adds it. A visible Go
type in a `Lib` module is an error (E0013).

Before sending it: `kelp fmt`, tests as an end-to-end case under
`tests/lib_<name>/`, `nix flake check`. See the `kelp-contributing` skill.
