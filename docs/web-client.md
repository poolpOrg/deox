# A page's HTTP client: a design sketch

Status: step 1 is built: `std/web` sends any method with headers and a
body, gives the status, headers and URL of the response, and ends a
request with a timeout, a context or a stop channel, shaped as
std/net/http's client is; step 4 is built too: `web.dial` opens a
WebSocket in a page, shaped as std/net/websocket's. One client on both
sides and a body read as it arrives are later steps.

Issue: [#1102](https://github.com/poolpOrg/deox/issues/1102).

## Why

The web persona's survey (#1102) found `std/web` to be GET and POST
only: no other method, no request header, no response header, the
body read whole, and no way to give up on a request. A page that talks
to an API needs every one of these: a `PUT` or a `DELETE`, an
`Authorization` header, a `Location` or an `ETag` read back, and a
request abandoned when the user moves on.

The second gap the survey names is one client on both sides: code that
calls an HTTP API compiled once for a server (std/net/http) and once
for a page (std/web). What this step chooses decides how far apart the
two stay, so it keeps every name and type it can as std/net/http's
client has them, and the differences are written down below.

## The idea

`std/web` sends std/net/http's messages, `http.Request` and
`http.Response`, as std/net/https does (docs/http-one-client.md, step
2). It has a `Client` and an `Error` of its own, the functions `get`,
`post`, `get_ctx`, and the methods `send`, `send_ctx`, `send_until`,
`get`, `get_ctx`, `head`, `post` and `post_ctx`, with the same meaning
as http's:

```
let mut req = http.request("PUT", "/items/7", body)?
req.headers.set("Content-Type", "application/json")
req.headers.set("Authorization", f"Bearer {token}")
let resp = web.client().send_ctx(ctx, req)?
if !resp.ok() { return Err(...) }
let tag = resp.headers.get("etag") or ""
```

- **A request parks its task alone**, as a fetch did: the program's
  other tasks run and the page goes on.
- **It ends three ways.** The client's `timeout` (30 seconds by
  default, as std/net/http's) fails it with `Timeout`; a context
  (`send_ctx`) or a stop channel (`send_until`) fails it with `Io` of
  `Cancelled`, which `is_cancelled` tells; inside a task scope, `send`
  ends with the scope, by `task.done()`. Each aborts the page's fetch,
  so the browser stops the request too.
- **What a page cannot send is refused before it is asked**: what
  `http.check_request` refuses, as http's clients do, once a relative URL
  is made absolute against the page's address; a body on a `GET` or a
  `HEAD`; and a header that fetch rejects. Each is `Malformed`.
- **It is deox over `extern "js"`.** std/web/web_wasi.js, beside the
  package, starts the fetch with an `AbortController`, and the program
  waits on its promise with std/js's `Promise.wait`. A second task of
  the call waits on the stop channel and aborts. Nothing in the
  compiler, the runtime or the host changes.

## Where std/web and std/net/http differ

| | std/net/http | std/web | Why |
| --- | --- | --- | --- |
| `Request.url` | a `url.Url`, absolute | the same `url.Url`, which may be relative: the client resolves it against the page's address | fetch would resolve it the same way |
| Redirects | `max_redirects`, counted, 10 | `follow_redirects: bool`; the browser follows up to 20 | a page cannot count them: fetch follows, or refuses with `redirect: "error"` |
| `Response.url` | where the redirects ended (http's and https's clients set it; `""` on a server) | the same, as fetch says it | one field of `http.Response` |
| `Response.reason` | the server's phrase | fetch's `statusText`: the same over HTTP/1.1, `""` over HTTP/2 | |
| Response headers | every field, in order, repeats apart | those the origin exposes (CORS); names in lower case; a repeated field joined by `, ` into one | fetch's `Headers` give them so |
| Request headers | all sent as given; `Host` and `Content-Length` added | the browser drops those a page may not set (`Host`, `Cookie`, `Content-Length` …) and adds its own | the Fetch standard's forbidden names |
| `user_agent`, `limits` | the client's | none | the browser sets the User-Agent and reads what it reads |
| Error | `http.Error`: `Io`, `Url`, `Malformed`, `Unsupported`, `TooManyRedirects`, `HeadersTooLarge`, `UriTooLong`, `BodyTooLarge`, `Timeout` | `web.Error`: `Io`, `Malformed`, `Timeout` | a page is told no more than that a fetch failed: a refused connection, CORS and a refused redirect are one `Io` error |
| A body as it arrives | `open`, `Incoming`, `Body` | none yet | step 3 |
| A body as it is sent | `streaming_request` | none | fetch's streamed upload is not in every browser |

`is_cancelled` and `is_timeout` are the same functions, and an error
message starts with `web: ` where std/net/http's starts with `http: `.

## What changes for a program that used std/web

`get` and `post` keep their names, their arguments and their
`Response`, which has three more fields. Their error is now a
`web.Error`, as std/net/http's is an `http.Error`, where it was an
`io.Error`: a program that returned `Result[T, io.Error]` and used `?`
on a fetch writes `Result[T, Error]`, or matches. `request` no longer
sends: it builds a `Request`, which `client().send` sends. A program
that never set a timeout now has one of 30 seconds.

## A WebSocket

`web.dial` opens the browser's WebSocket, shaped as std/net/websocket's
client, so that code over one is code over the other but for the
package's name:

```
let mut conn = web.dial("wss://example.com/chat", web.options())?
conn.write_text("hello")?
match conn.read()? {
    Text(s)   => println(s)
    Binary(b) => println(f"{b.len()} bytes")
}
conn.close(web.normal, "")?
```

- `dial`, `dial_ctx`, `Options` with `subprotocols`, `handshake_timeout`
  and `close_timeout`, `Conn` with `read`, `read_ctx`, `read_until`,
  `write_text`, `write_binary`, `write`, `close`, `subprotocol`,
  `is_compressed` and `sender`, a `Sender` with the writes and `close`,
  `Message` with `Text` and `Binary`, and the close codes, are
  std/net/websocket's names with its meaning.
- **A read parks its task alone**, as a fetch does, with JSPI or
  without. A read given up by its context or stop channel loses
  nothing: the message that arrives meanwhile waits for the next read.
- **Errors are `web.Error`**: `Closed(code, reason)` once the
  connection is closed, `Closing` for a write after this side's close,
  `Timeout` for the handshake or the peer's close, `Io` of `Cancelled`
  for a context, `Malformed` for a URL or a close the browser refuses,
  and `Io` for a handshake that failed, of which a page is told no more.

Where it differs from std/net/websocket's, each because the browser
does not let a page do it:

| | std/net/websocket | std/web |
| --- | --- | --- |
| Handshake headers | `Options.headers` | none: the browser sends its own, its cookies among them |
| A failed handshake | `Handshake(status, what)` | `Io`: the page is not told the status |
| Compression | `compression` and its settings | the browser's choice with the server; `is_compressed` says what it was |
| Limits | `max_message`, `max_frame`, `frame_size` | the browser's |
| Ping and pong | `ping`, `pong`, `pongs` | none: the browser answers pings and sends none |
| A message in parts | `text_writer`, `binary_writer` | none |
| `write_timeout` | the peer's taking of a write | none: a write is queued by the browser at once |
| Close codes | any a peer may send | 1000 and 3000 to 4999, as the browser allows a page |
| A broken protocol | `Protocol`, `InvalidUtf8`, `TooLarge` | `Closed` with the code the browser gives, 1006 most often |
| The server side | `accept`, `upgrade` | none: a page is a client |

## How it would be built

1. **Methods, headers, the status and a cancel.** As above.
   *Done.* std/web/web.dx holds the types, the client and the checks;
   web_wasi.dx sends through web_wasi.js; web_other.dx is the error
   outside a page. Tested by cmd/deox's TestWeb under node, with JSPI
   and without, on both backends: a `PUT` with a header and a body, a
   `201` and its headers back, a `HEAD`, a redirect followed and one
   refused, a `GET` with a body refused, and a request to a server
   that does not answer ended by the client's timeout, by a context's
   and by a stop channel. TestWebBrowser's page shows the
   `Content-Type` it read and refuses a request on a context already
   cancelled, in Chromium, WebKitGTK and Safari.
2. **One client on both sides.** `Headers`, the client's methods and
   the two predicates in one place, so that code over an HTTP API
   builds for a server and for a page: either std/net/http's types
   move to a package std/web can import (std/net/http does not build
   for wasi), or both packages implement one interface. docs/http-one-client.md
   weighs the ways.
3. **A body read as it arrives**, as `Client.open` gives one: fetch's
   `ReadableStream`, read by a task.
4. **A WebSocket in a page**, as above.
   *Done.* std/web/websocket.dx holds the names; websocket_wasi.dx
   opens and reads the browser's WebSocket through websocket_wasi.js;
   websocket_other.dx is the error outside a page. Tested by
   cmd/deox's TestWebSocket under node, with JSPI and without, on both
   backends, and TestWebSocketBrowser in Chromium, Firefox, WebKitGTK
   and Safari, against an echo server: a subprotocol, text and binary
   echoed, a read cancelled by a context that loses nothing, a write
   from another task, a refused close code, this side's close and the
   server's, a handshake that times out and a port that refuses.

## Open questions

1. **Where the shared types live** (step 2): a package of HTTP's
   messages both clients import, or an interface each implements.
2. **The old fetch path.** *Settled:* `deox_web.fetch` and
   `deox_web.take`, the runtime's `dx_rt_web_fetch`, the host's
   `web.fetch` and the compiler's builtin for the old `web.request`
   are removed, and docs/web-event-loop.md and docs/js.md say so.
