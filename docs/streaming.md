# Streaming HTTP bodies and server-sent events: a design sketch

Status: done. Every step of "How it would be built" is done, and
its *Done* paragraph says what was built and how it is tested. It was
written to find out what `std/net/http` needs so that a program reads a
response as it arrives, and writes one as it is made, with memory that
does not grow with the body and with cancellation that reaches a read
that waits. Issue #65.

Issue: [#65](https://github.com/poolpOrg/deox/issues/65).

## Why

Every body in `std/net/http` is a `string` held whole (the package
overview says so in its first paragraph). `read_framed` reads a
Content-Length, chunked or close-delimited body to its end under
`Limits.max_body`, 64 MiB for a client, and only then does `send`
return. That is right for a JSON answer and wrong for three things
programs now do all the time:

- **Server-sent events.** An LLM API streams its tokens as
  `text/event-stream` over a response that stays open for seconds or
  minutes. Waiting for the end shows nothing until the last token, and
  the client's timeout, which covers "the end of its last response",
  cuts the stream at 30 seconds.
- **Large downloads.** A 2 GiB file is refused by `max_body`, and
  raising the limit holds 2 GiB.
- **A server that streams.** A handler returns a `Response` whose body
  is a string, so a server cannot send progress, a log tail or its own
  event stream.

Go's `resp.Body` is an `io.ReadCloser` from the start, and its server
gives the handler a `ResponseWriter` with `Flush`. Rust's `reqwest`
has `bytes_stream()` beside `text()`; `hyper` bodies are streams of
frames. Python's `requests` has `stream=True` and `iter_lines()`.
Every one of them keeps the whole-body call as the easy path and adds
the stream beside it, and so does this sketch: `send`, `get` and
`Response` stay as they are.

## The body is a Reader

The one new type is `http.Body[R: io.Reader]`: the body of one message
over the buffered stream it came on, framed as its headers say. It is
an `io.Reader`, so `io.buffered(body)` reads it by line, `io.copy`
writes it to a file, and `io.limit` bounds it.

```
pub struct Body[R: io.Reader] {
    src: io.BufReader[R]
    framing: Framing        // Empty, Length(n), Chunked, ToClose
    left: size              // of the declared length, or of the chunk
    done: bool
    lim: Limits
}

pub fn (b: mut Body[R]) read(max: size) -> Result[string, io.Error]
pub fn (b: mut Body[R]) next(max: size) -> Result[string, Error]
pub fn (b: Body[R]) finished() -> bool
pub fn (b: own Body[R]) into_source() -> io.BufReader[R]
```

- **Framing.** A Length body ends after its `n` bytes, with
  `Malformed("body ended early")` if the stream ends first, as now. A
  chunked one reads its size lines and their CRLFs, checked exactly as
  `read_chunked` checks them (plain hex, no white space but before a
  semicolon, an extension ignored, exactly `\r\n` after the data), and
  at the zero chunk reads and drops the trailers under the limits of
  headers. A close-delimited one ends with the stream.
- **Errors.** `next` is the reader in http's terms and gives http's
  errors, so the messages of today's refusals do not change. `read`,
  the `io.Reader` method, maps them: an `Io(e)` is `e`, anything else
  is `io.Error.Data(why)` with the message, `"http: chunk size \"zz\""`.
- **Memory.** A read hands out at most `max` bytes and asks the stream
  for at most 65536, so what a body holds is the buffer of its
  `BufReader` and one size line of at most `max_line`. A chunk of a
  gigabyte is read a piece at a time. `max_body` does not apply: the
  caller reads as much as it wants and stops, and `io.limit` is the
  bound when it wants one.
- **Back-pressure** is TCP's. A body reads from the connection only
  when its caller reads, so a peer that sends faster than the caller
  reads fills the kernel's buffers and then waits.
- **One implementation.** `read_framed`, which the whole-body paths and
  the server use, becomes "read a `Body` to its end under `max_body`",
  so there is one parser of chunks and not two.

`read_response_head(r, head, lim)` reads a status line and headers and
returns the `Response` without its body and the `Body` that follows,
which owns the `BufReader`. `read_response_with` is that, then the body
read whole. A HEAD response, a 204, a 304 and a 1xx have an `Empty`
body whatever their headers say, as now.

## The client

`c.open(req)` is `send` that returns at the end of the head:

```
pub struct Incoming[S: io.Reader] {
    pub status: int
    pub reason: string
    pub headers: Headers
    pub body: Body[S]      // the call's deadline rides in it
    max_body: size         // for text
}

pub fn (c: Client) open(req: own Request) -> Result[Incoming[net.Conn], Error]
pub fn (c: Client) open_ctx(ctx: context.Context, req: own Request) -> Result[Incoming[net.Conn], Error]
pub fn (c: Client) open_until(req: own Request, stop: own chan ()) -> Result[Incoming[net.Conn], Error]
pub fn (r: Incoming[S]) ok() -> bool
pub fn (r: own Incoming[S]) into_body() -> Body[S]
pub fn (r: own Incoming[S]) text() -> Result[string, Error]   // the body whole, under max_body
```

```
let resp = http.client().open(http.request("GET", url, "")?)?
if !resp.ok() { return Err(Status(resp.status)) }
let mut lines = io.buffered(resp.into_body())
while let Some(line) = lines.read_line()? { print(line) }
```

- **Redirects** are followed as `send` follows them; the body of a
  redirect is not read, and its connection is closed (every request
  goes with `Connection: close`).
- **Time.** The client's `timeout` covers what `open` waits for: the
  connections, the redirects and the head of the last response. It
  does not cover the body, which may rightly stay open for an hour. So
  the `Deadline` gains `release()`: the clock stops counting, and the
  stop channel the connection watches stays open, closed now only by
  the caller's stop or context. The `Body` keeps the `Deadline`, and
  dropping the `Incoming`, or the `Body` once it is taken out, ends it,
  so the `relay` task that watches the caller's channel ends with the
  body and nothing is left behind.
- **Cancellation.** A read of the body that waits ends with
  `io.Error.Cancelled` when the caller's stop closes, as a read of the
  connection does today (`dx_rt_read` with the stop of `set_stop`).
  A body read inside `with s = task.scope() { s.within(d) ... }`
  ends with the scope's deadline, or a sibling's error: `open` given
  no stop takes the scope's, `task.done()` (step 7).
- **https.** `https.Client.open` is the same over a `tls.Conn` when the
  server speaks HTTP/1.1, built from what http exports:
  `read_response_head` and `Deadline.release`. Over h2 the body is a
  stream's DATA frames, a different reader (steps 5 and 6).

## The server

A handler that streams returns a response whose body a `Producer`
makes after the head, a piece at a time, as the server asks for it:

```
pub interface Producer {
    /// The next piece of the body, or None at its end.
    fn next(mut, stop: chan ()) -> Result[Option[string], Error]
}

pub fn streaming[P: Producer + shareable](status: int, content_type: string, p: own P) -> Response
```

- `serve_one` writes the head with `Transfer-Encoding: chunked` and no
  Content-Length, then asks the producer for pieces on the
  connection's task, each once the one before is written, so the
  producer goes at the speed the client reads: back-pressure with no
  queue. Each piece is one chunk; an empty one writes nothing (a zero
  chunk would end the body). At `None` the zero chunk and the
  response's trailers end the body; when `next` fails, the connection
  is closed without them, which a client reads as a body that ended
  early, and the error is logged.
- A HEAD request, a 204, a 304 and a 1xx get the head and the producer
  is not asked. An HTTP/1.0 client, which does not read chunks, gets
  the body close-delimited and the connection closed after it.
- The server's `write_timeout` is per chunk: armed before each write,
  disarmed after, so a stream may last an hour while a peer that stops
  reading is still let go. Between writes the server waits for the
  producer, which may sleep; a server's stop (`serve_ctx`, `Keeper.stop`)
  closes the connection's stop channel, which `next` is given to wait
  on, and the next write is not made.
- `check_response` keeps refusing a Transfer-Encoding that a handler
  sets: the server sets it, the handler does not.

## Server-sent events

A new package, `net/sse`, beside `websocket`, over any `io.Reader` and
any `io.Writer`, so that it is the same over http, https and a test's
string:

```
pub struct Event {
    pub event: string    // "message" when the stream names none
    pub data: string     // the data lines joined by "\n"
    pub id: Option[string]
    pub retry: Option[time.Duration]
}

pub fn reader[R: io.Reader](r: own R) -> Reader[R]
pub fn (r: mut Reader[R]) next() -> Result[Option[Event], Error]
pub fn (r: Reader[R]) last_id() -> string
pub fn format(e: Event) -> Result[string, Error]
pub fn write[W: io.Writer](w: mut W, e: Event) -> Result[(), Error]
pub fn format_comment(text: string) -> string
pub fn comment[W: io.Writer](w: mut W, text: string) -> Result[(), Error]
```

The parser is the one of the WHATWG HTML standard, §9.2.6: lines end
in CR, LF or CRLF, a leading BOM is dropped, a line that starts with a
colon is a comment, a field without a colon has an empty value, one
space after the colon is dropped, an `id` holding NUL is ignored, a
`retry` that is not digits is ignored, an empty line dispatches the
event, and an event with no data is not dispatched. A line is read with
`read_until`, so it is bounded: `Limits{ max_line, max_event }`, 64 KiB
and 1 MiB by default, past which `next` fails with `TooLarge` rather
than hold what a server chose the size of. `write` splits `data` on its
line breaks into `data:` lines and refuses an `event` or `id` with a
line break in it, so one event cannot be read as two.

```
let resp = http.client().open(req)?
let mut events = sse.reader(resp.into_body())
while let Some(e) = events.next()? {
    if e.data == "[DONE]" { break }
    out.push(json.parse(e.data)?)
}
```

## What the checker says

Nothing new. Every piece is library code in deoxlang over interfaces
and generics the checker already knows; no step adds a checker error,
and so none adds a checker test.

## Alternatives not taken

- **A `body` field that is a Reader, in `Response`.** `Response` is a
  copyable value that handlers build and tests compare; one that owns a
  connection is neither. Two types keep the easy path easy.
- **A handler that is given a writer (Go's `ResponseWriter`).** It
  changes `Handler` for everybody, and every handler would have to
  write its head in the right order. The producer is opt-in per
  response, and the head is still the server's to write.
- **A producer on its own task, with a channel of chunks.** It is what
  `take_over` does for a connection handed away. Here it would add a
  queue whose length is the memory a slow client costs, and a task per
  stream; the connection's task is already there.
- **SSE inside `http`.** It is a format over any byte stream; tests and
  other transports read it from a string.

## How it would be built

Each step stands alone, with its own test:

1. **`Body` and `read_response_head`.** The framed reader, `next` and
   `read`, `finished`, `into_source`; `read_framed` rewritten over it;
   `read_response_head`, with `read_response_with` over it. Touches
   `std/net/http/http.dx`. Test: in `std/net/http/body_test.dx`, each
   framing read whole and in pieces of one, seven and 65536 bytes;
   chunk sizes and CRLFs split across the reads of the source (a Reader
   that hands out one byte at a time); every malformed chunked body the
   whole-body tests refuse refused with the same message through
   `next`, and as `Data` through `read`; a chunked body of a gigabyte
   from a Reader that makes it up, read to its end with no read
   returning more than asked and the buffer never past 65536 bytes plus
   a line; the existing tests of http, https and websocket unchanged.

   *Done.* The state of a body's reading is a private `Cursor` (the
   framing, what is left of the length or of the chunk, whether a
   chunk's CRLF is still to read, what has been read and the most it
   may be), whose `next` reads from a `BufReader` it is lent. So
   `read_framed`, which the server calls on a reader it only borrows,
   is a cursor read to its end under `max_body`, and `Body[R]` is a
   cursor beside the `BufReader` it owns. A chunk's CRLF and the next
   size line are read at the start of the next read, not at the end of
   the chunk's data, so a read returns as soon as data has come.
   `read_response_head` and `read_response_with` share the reading of
   the head, which takes the most a Content-Length may say: `max_body`
   for the whole body, none for the stream. Tested by
   `std/net/http/body_test.dx`: each framing, and a HEAD and a 204,
   through sources that hand out one, three and 65536 bytes a read and
   in pieces of one, seven and 65536; the malformed chunked bodies of
   `chunked_bodies_are_read_strictly` with the same messages through
   `next` and as `Data` through `io.read_all`; bodies past `max_body`
   refused whole and read streamed; a chunked body read by line through
   `io.buffered`, and the response that follows it read from
   `into_source`; and 1024 chunks of a mebibyte made up as they are
   read, a gigabyte, with no read returning more than asked and the
   source never asked for more than 65536 bytes. The tests of http,
   https, http2, websocket and wss pass unchanged.
2. **`Client.open`.** `Incoming`, `open`, `open_ctx`, `open_until`,
   `text`, `Deadline.release`, the deadline ended by the drop.
   Touches `std/net/http/http.dx`. Test, end to end over a local
   listener: a server that writes chunks with pauses longer than the
   client's timeout, read line by line as they come (each line before
   the next is sent); a Length body and a close-delimited one; a
   redirect followed; a head that comes late failing with Timeout; a
   stop closed in the middle of the body ending the read with
   Cancelled; no task left once the body is dropped
   (`TestTimeoutsLeaveNothing` is the model).

   *Done.* The call's `Deadline` rides in the `Body` and not in
   `Incoming`: a field cannot be moved out of a struct (SPEC §2.9), so
   the body is taken out with `into_body()`, and what ends the call
   must go with it. It is a private `Release` with a destructor that
   finishes the deadline, so dropping the `Incoming` or its body, or
   `into_source`, ends the task that relays the caller's stop; the
   connection watches the deadline's channel throughout, so the
   caller's stop reaches a read of the body through that task.
   `release()` stops the clock with a compare-and-swap against the
   timeout's own, and is false when the timeout won, which `open`
   reports as `Timeout` though the head was in. `text()` reads what
   is left under `max_body`, refusing a Content-Length past it before
   a byte is read, as `send` does. `exchange` and `open` share the
   checks of an http:// request before the connection. Tested by
   `std/net/http/open_test.dx` over local listeners: three chunked
   lines read by line, each sent only once the one before is read and
   after a pause twice the client's timeout; a Length, a chunked and a
   close-delimited body, one cut short, and three past `max_body`,
   through `text`; a redirect of this package's server followed; a
   head two seconds late failing with Timeout within a second; a stop
   closed while a read of the body waits, with a timeout and without,
   and a context's deadline, ending it with Cancelled; and the
   deadline's channel open past the timeout while the body lives and
   closed once it is dropped. The tests of http and https pass
   unchanged.
3. **The streaming server.** `Producer`, `Chunks`, `streaming`; the
   chunked head, the per-chunk write timeout, HEAD and HTTP/1.0.
   Touches `std/net/http/http.dx`. Test: a producer streaming to
   `Client.open` and each chunk read before the next is written; a
   client that stops reading holding the producer in its write, and the
   write timeout letting it go; a failing producer leaving a body that
   ended early; `serve_ctx` ending a stream that sleeps.

   *Done.* The producer is pulled, not given a writer: `next(mut,
   stop)` returns each piece and the server writes it. A `Chunks` that
   writes to the connection would hold a borrow of the server's
   `BufReader[S]` (no struct holds one, SPEC §2.9) or be generic over
   `S`, which a method of an interface cannot be; the pull keeps the
   connection's task, back-pressure and no queue, and `stop` gives a
   producer that waits what ends it. An interface value is not
   shareable, and a `Response` crosses tasks (http2 sends it on
   channels), so the producer is held in a private `@shareable` struct,
   sound because `streaming` bounds `P: shareable`. `check_response`
   refuses a streaming response with a Content-Length, a body of its
   own or a `take_over`. Over HTTP/2 a streaming response is answered
   with 500 until step 5. Tested by
   `std/net/http/stream_test.dx`: three lines through `Client.open`,
   each made only once the test has read the one before, the server
   never more than one piece ahead; an empty piece, the trailers and a
   second request on the connection, a HEAD that asks the producer for
   nothing, and HTTP/1.0 unframed and closed; a client that stops
   reading a stream of mebibytes let go by a write timeout of 200 ms,
   with fewer than 64 made and none after; a failing producer read as
   "chunked body ended early"; a producer waiting on its stop ended by
   `serve_ctx`'s cancel, the body cut short; and the three refusals.
   `std/net/http2/core_test.dx` got its 500, which step 5 replaced. The tests of http,
   http2, https, websocket and wss pass.
4. **`net/sse`.** The reader, the writer, `Limits`. Touches
   `std/net/sse/` (new) and the package list of SPEC §8.2. Test: the
   examples of the WHATWG standard, line endings mixed, a BOM, a field
   without a colon, an event without data, `id` with NUL, `retry` not
   digits, a line past the limit, and a round trip through `write`;
   end to end, a server of step 3 streaming events to a client of step
   2.

   *Done.* The reader reads its source a chunk at a time and finds the
   line ends itself, since `read_until` knows one delimiter and a line
   may end in CR alone: a CR ends its line at once, without waiting to
   see whether an LF follows, and an LF at the start of the next read
   is then dropped. `Event.id` is the id the event set, and `last_id()`
   the one the standard keeps across events; `retry()` keeps the last
   retry likewise, since one sent in a block without data would
   otherwise be lost. The writer's errors are the package's own
   (`Invalid` for a line break in `event` or `id`, or NUL in `id`), and
   `format` and `format_comment` give the text, so that a `Producer`
   returns an event as one piece. Tested by `std/net/sse/sse_test.dx`:
   the standard's examples, each read whole and a byte at a time; CR,
   LF and CRLF mixed; a BOM at the start and not later; an event
   without data, an `id` with NUL, `retry` of digits and not; a line
   and an event past their limits; a round trip through `write` and
   `comment` of every field, data with each line break, empty data and
   a leading space; and the three refusals. `std/net/sse/http_test.dx`
   streams events from `http.streaming` to `Client.open`, each made
   once the one before is read.
5. **HTTP/2 streams.** Over h2, a body that reads one stream's DATA
   frames, its window updated as the caller reads, so that h2's flow
   control is the back-pressure; and the streaming server of step 3,
   which step 3 answered with 500 over h2, each piece asked for once
   the one before is within the window. Split from https (step 6),
   since its end-to-end tests need both ends. Touches
   `std/net/http2/`. Test: over cleartext h2, a producer streaming to
   `ClientConn.open` with each piece read before the next is made; a
   body of many windows read to its end; a reader that stops holding
   the producer at a window, and its dropped body stopping it; a
   failing producer, a HEAD and a stop.

   *Done.* `ClientConn.open(req, stop)` returns the head and an
   `http2.Body`, an `io.Reader`, as `send` returns a response: the
   head goes on the call's reply, and the connection's task then puts
   the stream's pieces into a feed the body reads, a list behind a
   lock and a channel that says something came. The core holds back
   a streamed stream's window, padding apart, until the body says it
   has read half a window (`consumed`), so what the feed holds is one
   window at most; the connection's window still comes back as
   frames arrive. The body is not held to `max_body`, and dropping it
   before its end resets the stream, as a caller that gives up on
   `send` does. On a server, a streaming response's head goes out,
   and its handler's task, which has returned, asks the producer for
   each piece only when the connection's task says the one before is
   out (`hungry`), and stops when the stream ends first (`starved`);
   a piece has the write timeout of a response, and a failing
   producer resets the stream with INTERNAL_ERROR. `http` gains
   `Response.produce(stop)`, which asks a streaming response's
   producer for its next piece, for a server over a transport of its
   own. Tested by `std/net/http2/stream_test.dx` over cleartext h2,
   with a client whose `max_body` is 1024: three lines, each made once
   the one before is read, and the trailers after; a mebibyte in 16
   KiB pieces, sixteen windows, read to its end, and the same body
   refused whole by `send`; a reader that takes one byte holding the
   producer to fewer than 100 KiB, and its dropped body stopping it;
   a failing producer read as a reset; a HEAD that asks nothing; and
   a stop that ends a read with Cancelled. `core_test.dx` checks the
   frames of a fed stream. The tests of http, http2, https, websocket,
   wss and sse pass.
6. **https.** `https.Client.open` over HTTP/1.1, and over h2 with
   step 5's body. Touches `std/net/https/https.dx`. Test: the
   end-to-end tests of steps 2 and 4 over TLS, with ALPN h2 and
   without.

   *Done.* `https.Incoming` is http's, but not generic: its `Body`
   holds http's `Body` over a `tls.Conn` or over a `net.Conn` (an
   http:// URL, which the client fetches too), or http2's, and is an
   `io.Reader` whichever it is. `open` follows redirects as `send`
   does, across schemes, each exchange up to its head made from what
   http and http2 export: `write_request`, `read_response_head`,
   `ClientConn.open`, and the client's `Deadline`, released at the
   last head and finished when the body is dropped. `text()` reads
   the rest under `max_body`, refusing a Content-Length past it before
   a byte is read. Tested by `std/net/https/open_test.dx`, each test
   with ALPN h2 and with HTTP/1.1 alone: three lines read as they
   are made after pauses longer than the client's timeout, and their
   trailers; server-sent events through a redirect, read by
   `sse.reader` to "[DONE]" with the last id; `text` whole and past
   `max_body`; and a context's deadline ending a read that waits. The
   tests of https pass.
7. **Scopes.** Once docs/scopes.md step 3 lands: a body read inside a
   scope ended by its deadline and by a sibling's error. Test only, if
   step 2 kept to passing no stop of its own.

   *Done.* Not test only: step 2 did not keep to that. `open` dials
   with the stop of its `Deadline` always, and a stop given by
   `set_stop` or `dial_until` replaces the scope's rather than joining
   it (docs/scopes.md, step 3), so neither the deadline of
   docs/scopes.md step 4 nor a sibling's error reached a read. `open`
   and `send`, in http and in https, now take `task.done()` as the
   caller's stop when they are given none: inside a scope the
   deadline's relay closes the connection's stop, or the HTTP/2
   body's, when the scope is cancelled, and outside one `task.done()`
   is a channel never closed, as before. Tested by
   `std/net/http/scope_test.dx`: two bodies that wait, ended by a
   scope's `within` of 300 ms, the scope's `wait` saying
   DeadlineExceeded, and one ended by a sibling's error, within
   seconds of a server that is quiet for ten; both fail with the old
   default. `std/net/https/open_test.dx` does the same over TLS, with
   ALPN h2 and with HTTP/1.1 alone. The tests of http, http2, https,
   websocket, wss and sse pass.

When a step is done, SPEC §8.2's paragraph on `http` (and on `https`,
and the package list for `sse`) says what it now does.

## Open questions

- **An idle timeout for the body.** After `open` returns, nothing but
  the caller ends a body whose server goes quiet. An LLM client wants
  "no byte for 60 seconds is a failure". A `Client.read_timeout`, armed
  around each read of the body, is what the server's `Watch` does for a
  connection; whether it is on by default, and at what, is undecided.
  Step 2 can ship without it.
- **The producer's spelling.** Decided at step 3: an interface
  `Producer`, as `Handler` is, pulled with `next`.
- **One `Incoming` for https over h2.** Decided at step 6: `https` has
  an `Incoming` of its own, whose `Body` is either.
- **Reconnection.** A browser's `EventSource` reconnects after `retry`
  with `Last-Event-ID`. `sse` gives `last_id()` and `retry` and leaves
  reconnecting to the caller; a `sse.follow(client, req)` that does it
  could come later.
- **Content-Encoding.** A gzip'd stream is `compress/gzip` over the
  body; whether `open` does it when asked is outside this sketch.
