# Web pages

A chapter of the reference (docs/reference.md): a program built for a
browser, the document it changes, the JavaScript it calls, and a
component. Why these are built this way is in their design sketches:
docs/js.md, docs/components.md, docs/web-client.md and
docs/web-event-loop.md.

## What `deox web` builds

`deox web -o site PATH` builds the program for `wasi/wasm32` and writes
a directory any static server can serve:

- `app.wasm`, the program;
- `deox_host.js`, which runs it in a page;
- `index.html`, a page that does, shows what the program prints, and
  passes `?arg=X` as its arguments;
- `js/`, the JavaScript the program calls, the standard library's and
  its own.

Serve it, `python3 -m http.server -d site`, and open the address: a
page cannot load a module from a `file://` address. A wait (a sleep, an
event, a fetch) parks its task and returns to the browser's event loop,
so the page goes on meanwhile.

**What a page weighs.** The page of std/ui's benchmark is 120,118
bytes gzipped, against 8,180 for the same page in Preact (CI's run of
main on 2026-12-08, after #1249's checks of URLs and handlers), and
each child component's message type adds about 10 to 15 KB gzipped
(docs/web-page-size.md).
Measured before the patch list and #1177, it was code, not the runtime
(25 KB): the program and std/ui's generic functions made for its
messages, about 157 KB each, and the cleanup handlers of a panic's
unwinding, 67 KB; Asyncify, which lets a task park in a page, made all
of that code 65% larger ("a std/ui page: what its module carries").

**`-jspi`, a lighter page for Chromium.** `deox web -jspi` builds the
program without Asyncify: a task parks through the browser's
JavaScript Promise Integration (`WebAssembly.Suspending` and
`WebAssembly.promising`), which keeps a parked task's frames itself.
The module is 30 to 45% smaller gzipped (examples/todo's, 137 KB to
82 KB on the C backend). Only a browser with JSPI runs it: Chromium
137 or later, and node 26. In any other, the page stops with a message
saying so rather than hang. Without the flag, a page runs in every
browser, as before. A page of tests (`-test`) is built without it.

**A recursion too deep.** It ends a page as a panic does, with
`panic: stack overflow` and status 134, on both backends. On the LLVM
backend the program's own check catches it, and a panic's cleanup
runs: drops, `onexit`, guards released, and the secrets a drop or an
`onexit` wipes; a secret local is not wiped by a panic on any backend
(docs/secrets.md). On the C
backend the browser's call stack runs out first (a RangeError in
Chromium and Safari, an InternalError in Firefox, which the host takes
alike; only Chromium's and node's are tested here), since clang keeps
such frames in WebAssembly's locals and not on the stack the check
reads. The host then ends the page with the same panic, but nothing of
the program ran after the engine threw its frames away: no drop, no
`onexit`, no guard released and no secret wiped, as where a native
program dies of a signal (#1431).

A file built for a page alone has the `_wasi` suffix, `page_wasi.dx`, or
starts with `@build(os == "wasi")`. `deox check -target wasi/wasm32 PATH`
checks it without building.

The programs of this chapter are checked by the test suite, for a page
and for this machine, and what the component prints is compared with
what is shown below; no test loads these pages in a browser. They were
tried in one by hand. examples/web and examples/todo are the pages CI
loads in browsers (cmd/deox's browser tests).

## A page with `std/dom`

`std/dom` finds, makes and changes the document's elements, with no
JavaScript of the program's own:

```dx file=code/web_page_wasi.dx
import "dom"

// In web_page_wasi.js, beside this file.
extern "js" fn page_title() -> string

fn main() {
    let title = dom.create("h1")
    unsafe { title.set_text(page_title()) }
    let count = dom.create("p")
    count.set_attr("id", "count")
    count.set_text("0")
    let more = dom.create("button")
    more.set_text("more")
    let body = dom.body()
    body.append(title)
    body.append(count)
    body.append(more)

    let shown = dom.by_id("count") or panic("no #count")
    let mut n = 0
    for _ in more.events("click", 16) {
        n += 1
        shown.set_text(f"{n}")
    }
}
```

- `dom.by_id(id)` and `dom.query(selector)` find an element, or `None`.
  `dom.create(tag)` makes one, `append`, `insert` and `remove` place it,
  and `text`, `set_text`, `attr`, `set_attr` and `remove_attr` read and
  change it.
- `e.events(name, cap)` is the element's events, received by a `for`
  loop: the task waits for each, and the page is not frozen. Up to
  `cap` wait to be received; beyond that the oldest is dropped.
- `main` does not return while it listens, which is what a page wants.
- `dom.storage()` is the page's `localStorage`, `dom.path()` its
  address, and `e.property(name)` anything else of an element, as a
  `js.Value` of `std/js`.

## Calling JavaScript

An `extern "js"` function is implemented in the JavaScript module
beside the file that declares it, of the same name with `.js` for
`.dx`:

```js file=code/web_page_wasi.js
export function page_title() { return document.title; }
```

- Numbers, `bool`, `string`, `[]u8`, `js.Value` and `js.Promise[T]`
  cross. A 64-bit integer is a `bigint`, and a string is copied.
- A throw is a panic, or the error of a `Result[T, js.Error]`.
- `p.wait()` on a `js.Promise[T]` parks the task until it settles.
- The call is foreign: it stands in `unsafe`, as a C call does, and the
  program is charged `ffi`.
- The declaration is for `wasi/wasm32` alone. `deox web` copies the
  module under `js/`, and the page refuses to start without it.

## A component with `std/ui`

A component is a state, the messages that change it, an `update` and a
`view`:

```dx file=code/web_counter/counter.dx
import "ui"

struct Counter {
    n: int
    // The page's address, which chooses what is shown.
    at: string
}

enum Msg {
    More
    Later
    Open(path: string)
    Went(to: string)
}

@noblock
fn (c: mut Counter) update(m: Msg) -> ui.Cmd[Msg] {
    match m {
        More       => c.n += 1
        Later      => return ui.after(1000, More)
        Open(path) => return ui.push_url(path)
        Went(to)   => c.at = to
    }
    return ui.none()
}

fn (c: Counter) view() -> ui.Node[Msg] {
    if c.at == "/about" {
        return ui.button([ui.on_click(Open(path: "/"))], [ui.text("back")])
    }
    return ui.div([ui.id("counter")], [
        ui.p([], [ui.text(f"clicks: {c.n}")]),
        ui.svg([ui.attr("viewBox", "0 0 100 4")], [
            ui.el("rect", [ui.attr("width", f"{c.n}"), ui.attr("height", "4")], []),
        ]),
        ui.button([ui.on_click(More)], [ui.text("more")]),
        ui.button([ui.on_click(Later)], [ui.text("more, in a second")]),
        ui.button([ui.on_click(Open(path: "/about"))], [ui.text("about")]),
    ])
}
```

- **The view is a value.** `ui.div(attrs, children)` and its like make
  a tree and touch no document; `ui.el(tag, ...)` makes any element and
  `ui.attr(name, value)` any attribute. A handler names the message its
  event sends: `on_click`, `on_change`, `on_submit`, `on_input(fn(s) =>
  ...)` with the field's text, `on_key(key, m)`, and `on(event, m)` for
  any other event.
- **`update` is the one place the state changes**, and it is
  `@noblock`: a message never freezes the page. What must wait is a
  command it returns: `ui.after(ms, m)`, `ui.task(fn() => ...)`, which
  runs a function as a task and sends the message it returns,
  `ui.batch`, `ui.stop()`, or `ui.none()`.
- **A list's rows are `ui.keyed(key, node)`**, so that a row that moves
  keeps its element.
- **A drawing is a subtree**: what stands in an `svg` element
  (`ui.svg`) is made as SVG's, by where it stands, except what a
  `foreignObject`, a `desc` or a `title` holds, which is HTML again.
- **The address is state.** `ui.push_url(url)` and `ui.replace_url(url)`
  change it with no page loaded, and `ui.on_address(f)` sends `f` of
  the address each time it changes: by those two, and by the back and
  forward buttons. It does not send the address the page starts at,
  which the page reads itself, with `dom.path()`, below.

## In a page, and on a server

In a page, `ui.run(mount, state)` shows the component in an element
and keeps the document as its view says, patching what changed.
`ui.start` takes a first command as well:

```dx file=code/web_counter/page_wasi.dx
import "dom"
import "ui"

fn main() {
    let mount = dom.create("div")
    dom.body().append(mount)
    let c = Counter{ n: 0, at: dom.path() }
    let heard: ui.Cmd[Msg] = ui.on_address(fn(a) => Went(to: a))
    discard ui.start(mount, c, heard)
}
```

Nothing in the component touches a page, so every target builds it.
`deox test` tests its `update` and its `view`:

```dx file=code/web_counter/counter_test.dx
@test fn a_click_counts_and_starts_nothing() {
    let mut c = Counter{ n: 0, at: "/" }
    assert(c.update(More).is_none(), "a click starts nothing")
    assert(!c.update(Later).is_none(), "later is a command")
    assert(c.n == 1, f"{c.n}")
}
```

```text test=code/web_counter
ok   a_click_counts_and_starts_nothing (2ms)
ok: 1 passed
```

And a server renders the same view with `ui.html`, its text and
attributes escaped:

```dx file=code/web_counter/page_other.dx
@build(os != "wasi")

import "ui"

fn main() {
    let mut c = Counter{ n: 0, at: "/" }
    discard c.update(More)
    discard c.update(More)
    println(ui.html(c.view()))
}
```

```text output=code/web_counter
<div id="counter"><p>clicks: 2</p><svg viewBox="0 0 100 4"><rect width="2" height="4"></rect></svg><button>more</button><button>more, in a second</button><button>about</button></div>
```

## Fetching with `std/web`

`std/web` is the page's `fetch`, a client of std/net/http's messages,
as std/net/https is: it sends an `http.Request` and returns an
`http.Response`.

```dx file=code/web_fetch_wasi.dx
import "dom"
import "net/http"
import "time"
import "web"

// Sends a note, and says what the server answered.
fn send(note: string) -> string {
    let mut req = http.request("PUT", "/notes/today", note) or return "not a request"
    req.headers.set("Content-Type", "text/plain")
    let mut c = web.client()
    c.timeout = 5 * time.second
    return match c.send(req) {
        Ok(r) if r.ok() => f"kept: {r.status} {r.reason}"
        Ok(r)           => f"refused: {r.status} {r.reason}"
        Err(e)          => e.message()
    }
}

fn main() {
    let p = dom.create("p")
    dom.body().append(p)
    match web.get("greeting.txt") {
        Ok(r)  => p.set_text(r.body)
        Err(e) => p.set_text(e.message())
    }
    let out = dom.create("p")
    dom.body().append(out)
    out.set_text(send("milk"))
}
```

- `web.get(url)` and `web.post(url, type, body)` send with the default
  client; `http.request(method, url, body)` makes any request, whose
  `headers` are set before `client.send(req)`. A URL may be relative to
  the page's: the client makes it absolute against the page's address,
  and holds the request to `http.check_request`, as http's clients do.
- A response is read whole: `status`, `reason`, `headers`, `body`, and
  `url`, where the page's redirects ended.
  A 404 is an `Ok` response whose `ok()` is false. An error is `Io`,
  a request that got no answer; `Timeout`; or `Malformed`, one refused
  before it is sent, a body on a GET or a header `fetch` rejects.
- `web.client()` waits 30 seconds; its `timeout` and
  `follow_redirects` are fields. `get_ctx` and `send_ctx` give up
  when a context is done, and `web.is_cancelled(e)` tells that apart.
- The request parks its task and the page goes on. The page's rules
  apply: another origin answers only as its CORS allows, and only the
  headers it exposes are seen.
- Built for another hosted target, a request is an error that says
  there is no page, and `std/net/http` is the client there; a
  freestanding target has no `std/web`.

`web.dial(url, web.options())` opens the browser's WebSocket, shaped as
std/net/websocket's client: `read` parks its task alone, `write_text`,
`write_binary` and `close` send, and a `Sender` writes from another
task. docs/web-client.md says where it differs, each a browser's
limit.

## Not there yet

- A handler gets a field's text or a key, not the event: `on(name, m)`
  hears any event, pointer and wheel ones included, but not its
  coordinates or its modifiers.
- A child component is a function from its part of the state, its
  messages wrapped by `ui.map`: it has no state of its own.
- A page cannot take over the HTML a server rendered (hydration): it
  renders again.
- A response's body is read whole, not streamed.
- A page is about fifteen times Preact's download (CI's run of main
  on 2026-12-08).

[#1102](https://github.com/poolpOrg/deox/issues/1102) lists these and
the rest; examples/todo is a whole page to read.
