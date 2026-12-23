# A service: an effect with a real handler and a fake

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
