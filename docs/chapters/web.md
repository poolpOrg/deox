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

A file built for a page alone has the `_wasi` suffix, `page_wasi.dx`, or
starts with `@build(os == "wasi")`. `deox check -target wasi/wasm32 PATH`
checks it without building.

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
- **A drawing is a subtree**: what stands in a `ui.svg` is made as
  SVG's elements, by name.
- **The address is state.** `ui.push_url(url)` and `ui.replace_url(url)`
  change it with no page loaded, and `ui.on_address(f)` sends `f` of
  the address each time it changes, the back button included.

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

`std/web` is the page's `fetch`, shaped as std/net/http's client:

```dx file=code/web_fetch_wasi.dx
import "dom"
import "time"
import "web"

// Sends a note, and says what the server answered.
fn send(note: string) -> string {
    let mut req = web.request("PUT", "/notes/today", note)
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
  client; `web.request(method, url, body)` makes any request, whose
  `headers` are set before `client.send(req)`.
- A response is read whole: `status`, `reason`, `headers` and `body`.
  A 404 is an `Ok` response whose `ok()` is false; an error is the
  request that did not get an answer, `Io`, `Malformed` or `Timeout`.
- `web.client()` waits 30 seconds; its `timeout` and
  `follow_redirects` are fields. `get_ctx` and `send_ctx` give up
  when a context is done, and `web.is_cancelled(e)` tells that apart.
- The request parks its task and the page goes on. The page's rules
  apply: another origin answers only as its CORS allows, and only the
  headers it exposes are seen.
- Built for anything but `wasi`, a request is an error that says there
  is no page; `std/net/http` is the client there.

## Not there yet

- A handler gets a field's text or a key, not the event: no
  coordinates, no modifiers, no drag, wheel or pointer events.
- A child component is a function from its part of the state, its
  messages wrapped by `ui.map`: it has no state of its own.
- A page cannot take over the HTML a server rendered (hydration): it
  renders again.
- No WebSocket in a page, and a response's body is read whole, not
  streamed.
- `std/ui` makes rows slower than a JavaScript framework, and the
  module is larger than one.

[#1102](https://github.com/poolpOrg/deox/issues/1102) lists these and
the rest; examples/todo is a whole page to read.
