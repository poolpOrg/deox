# One HTTP client on a server and in a page: a design sketch

Status: built: way A, steps 1 to 3 of "How it would be built" are
done. It answers the second gap the web persona's survey names, code
that calls an HTTP API built once for a server and once for a page,
with three ways to get there and a choice for the user, who chose A.

Issue: [#1102](https://github.com/poolpOrg/deox/issues/1102).

## Why

A program that talks to an HTTP API today writes it twice. On a server
it uses std/net/http, or std/net/https for TLS, whose messages are
`http.Request` and `http.Response`. In a page it uses std/web (#1116),
whose messages are `web.Request` and `web.Response`, shaped like
http's but distinct types. A library that wraps an API, a typed client
for a service, cannot be one source for both: its functions return one
family of types or the other.

docs/web-client.md lists where the two clients differ. Most of the
differences are the page's and stay whatever is chosen here (CORS, the
headers a page may not send or see, no counting of redirects). What
this sketch decides is whether the two keep two families of types.

## What std has to build on

- **std/net/https is the precedent.** It has a `Client` of its own and
  sends and returns `http.Request` and `http.Response`: one family of
  messages, two transports. A program written against http's messages
  works with either client.
- **http's messages need no network.** In std/net/http/http.dx the
  sections Headers, Messages, Reading messages and Writing messages use
  `io`, `strings` and `net/url`, never `net`; only Client and Server
  connect. `net` does not build for a page, so http does not either,
  today, but only because those two sections are in the same file.
- **`http.Request.url` is a `url.Url`**, and `url.parse` keeps a
  relative URL as one, `/items/7?x=1` back as `/items/7?x=1`. A page's
  relative URLs fit http's request as it is.
- **deox has no type alias across packages**: `type Request =
  http.Request` declares a new type. Two packages share a type only by
  both naming the one package's.

## Three ways

### A. http's messages in a page, std/web sending them (https's way)

std/net/http's client and server sections move to files built where
`net` is; its messages build everywhere, the page included. std/web's
`Client` sends an `http.Request` and returns an `http.Response`, as
https's does, and web's own `Request`, `Response` and `Headers` go.

- A library takes an `http.Request` and returns an `http.Response`
  everywhere; only the client it is given differs. An interface in
  http, `Sender` with `fn send(req: own Request) -> Response!`, which
  `http.Client`, `https.Client` and `web.Client` all have, lets it take
  any.
- **Cost.** http.dx splits in two or three files: the move, not a
  rewrite. Every program that uses std/web changes its type names
  (`web.Response` becomes `http.Response`); in the tree that is
  TestWeb's programs, examples/web, the UI test pages and the docs'
  fetch chapter. `Response.url`, which only a page has, becomes a field
  of http's response, empty on a server, or goes.

### B. http's client fetches in a page (Go's way)

A, and then std/net/http's own `client()` builds in a page too, its
`send` going through the page's fetch: `http.get(url)` is the same
call on a server and in a page. std/web keeps what is the page's alone,
or becomes that client's page half.

- Nothing to choose for the common case: a library calls `http.get`.
- **Cost.** A's, plus a client whose fields mean different things by
  target. `max_redirects` cannot be counted in a page, and `limits` and
  `user_agent` are the browser's. And a server still needs std/net/https
  for TLS while a page does not, so the one call is `https.get` on a
  server that fetches over TLS: B gives one client for plain HTTP only,
  unless https builds in a page as well.

### C. std/web everywhere (a facade)

std/web's file for every target but the page, today the "no page"
error, sends through std/net/https instead. `web.get(url)` works on a
server, over plain HTTP or TLS, and in a page, with web's own types,
converted from http's on a server.

- One import for a library that only calls APIs, and no change to any
  existing program.
- **Cost.** Two families of types stay: a program that also serves
  HTTP converts between web's and http's. Streaming bodies stay http's
  alone. On a server a response is copied once into web's types.

## How it would be built

For A, the one recommended below:

1. **http's messages build in a page.** std/net/http's Client and
   Server sections move to files under `@build(os != "wasi")`, the
   messages stay in http.dx, and none/* keeps refusing the package as
   a whole. Test: `deox check -target wasi/wasm32 std/net/http`, and
   every existing http test unchanged.

   *Done.* std/net/http/client.dx and server.dx hold the Client, the
   Server and the connections taken over, moved unchanged and built
   where http.dx was; http.dx builds wherever os is not none.
   - Two changes came with the move, neither changing behaviour: a
     Body reports its reads through a `Reads` interface, not the
     client's deadline, and `read_response` reads under
     `client_limits()`.
   - TestStdSortsForNone holds net/http to checking for wasi/wasm32.
   - Its tests that need no connection, messages_test.dx and
     body_test.dx, run there too: 11 of its tests, with both backends.
     The rest are built where the client and the server are.
2. **std/web sends http's messages.** `web.Client.send` takes an
   `http.Request` and returns an `http.Response`; web's own types go,
   and its callers in the tree follow. Test: TestWeb, TestWebBrowser
   and the UI tests, with their programs on http's types.

   *Done.* std/web has no Request, Response or Headers of its own:
   `send` and `send_ctx` take an `http.Request` and return an
   `http.Response`, and `web.get` and the other shortcuts build http's.
   - A request is held to `http.check_request`, as http's and https's
     clients hold it, and to what fetch refuses besides (a body on a
     GET or a HEAD).
   - A URL relative to the page's is resolved against
     `document.baseURI`, so `http.request` takes it as a whole URL.
   - The response is built with `http.response`, its headers read
     into `http.Headers`.
   - `Response.url` is a field of http's response (choice 2 below):
     where the page's redirects ended, and on a server where
     http's and https's clients' redirects did; empty for a response
     a server builds.
   - Its callers in the tree follow: TestWeb's programs, the
     webfetch audit fixture, the book's web chapter and its example,
     and docs/web-client.md.
3. **`http.Sender`.** The interface, held by `http.Client`,
   `https.Client` and `web.Client`. Test: one function over a `Sender`
   that runs against an httptest server under each, and in a page under
   node.

   *Done.* `http.Sender` is an interface with an associated type, the
   client's own error:

       pub interface Sender {
           type Failure
           fn send(req: own Request) -> Result[Response, Failure]
       }

   - http.Client, https.Client and web.Client hold it as they are, with
     http.Error, https.Error and web.Error as Failure: no client
     changed, and no error lost its type.
   - A library writes `[S: http.Sender, E: Error] ... where S.Failure
     == E` to box the failure with `?`. An associated type takes no
     bound today (neither `type Failure: Error` nor `where S.Failure:
     Error`), so the error type is a second type parameter that Error
     bounds.
   - A caller that knows the client still matches its error through a
     generic function that returns `S.Failure` as it is:
     `Err(http.Error.Io(_))`, `Err(https.Error.Http(http.Error.Io(_)))`,
     `Err(web.Error.Io(_))`.
   - A Sender is a bound, not a value. The checker refuses `let s:
     http.Sender = c` (#1440): "http.Sender is a bound and not a
     value's type: take a type parameter bound by it, fn f[S:
     http.Sender](s: S), or the concrete type". So there is no list of
     mixed clients: a program that holds several takes each through a
     generic function.
   - Test: TestHTTPSender runs testdata/sender, one generic function,
     with http.Client and https.Client against Go test servers on the
     host and with web.Client in a page under node, and matches each
     client's own error at a closed port.

## Choices for the user

1. **Which way: A, B or C?** Recommended: **A**. It is https's
   pattern, so std keeps one family of HTTP messages, and a library is
   one source over them. It costs a file split and a rename in the
   programs that use std/web, which are few and all in this tree. B is
   A plus a convenience that is only half true while TLS is https's
   (later, if wanted). C changes nothing but leaves two families, which
   is the gap itself for any program that both serves and calls.
2. **`Response.url`** (where a page's redirects ended): a field of
   http's response, empty on a server, or dropped? Recommended: **a
   field**, which a server's client can fill as well with the last URL
   it followed.
3. **The interface's name and home**: `http.Sender` with `send`, or
   none, a library taking a function instead? Recommended:
   **`http.Sender`**, since https and web already have `send` with
   that signature, and an interface is what deox's generics take as a
   bound.

   Built as recommended, with the error as an associated type (step 3).
   Two shapes were ruled out:
   - **A boxed error**, `send` returning `Result[Response, Error]`. No
     client has that signature, so each would need a second method or
     a changed `send`, and every caller would lose the typed error: a
     match on `Timeout` or `Io`, and `is_cancelled`.
   - **An adapter per package**, a function in http, https and web
     turning its client into one shared type. That is three more
     public functions for what the associated type gives with none.
