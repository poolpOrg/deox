# A page that takes over the server's HTML (hydration): a design sketch

Status: built: steps 1 to 3 are done; step 4 waits for a page that needs it. It answers docs/components.md's
open question on hydration with three choices. The user took the
recommendation of each on 2026-12-13: A, C and F.

Issue: [#1102](https://github.com/poolpOrg/deox/issues/1102).

## Why

A `std/ui` view touches no DOM, so `ui.html(view)` renders it anywhere:
a server built with std/net/http can send a page's first render, and
the browser shows it before the module has loaded. Today the page then
throws that HTML away. `ui.run` builds the view's elements anew and
puts them in place of what the mount held (the applier's `MOUNT`,
`mount.replaceChildren`). That costs three things:

- **The work again.** Every element is made a second time: on the
  uibench page, 10,000 rows take about 0.8 seconds to make
  (TestUIBench, on a loaded machine), and the person sees the same
  rows the whole time. *Measured once built (step 3), indicatively:*
  taking the rows over was no faster than making them, since the view
  and its list are made either way and the walk costs about what the
  making does; the two costs below are what hydration saves. That bench
  times the page from the module's start; it leaves out what the
  person sees before: the server's HTML is shown before the module has
  loaded at all (time to first content), which a page drawn by `ui.run`
  shows only after. The browser tests could time that with what the
  page already has: the Paint Timing entry `first-contentful-paint`
  (`performance.getEntriesByName`), read by the same script that reads
  the page's report, in Chromium and Firefox, for a page served with its
  first render against the same page served empty. It is not built.
- **What the person did meanwhile.** Text typed in a field, a ticked
  box, the focus, the scroll inside a box: they belong to the elements
  thrown away. On a slow connection the module comes seconds after
  the HTML, and a person has started to type.
- **What the elements had loaded.** An image made again is fetched
  again from the cache and laid out again; a playing video starts over.

Taking the HTML over, attaching the page's behaviour to the elements
already there, is called hydration.

## What there is to build on

**Handlers need nothing per element.** std/ui hears each event once, on
the mount (`hear_events`, one listener per event name the view uses).
The listener notes the path from the mount to the target, and deox
finds the handlers by walking its own tree along that path (`sends`).
So taking over the HTML is not a matter of attaching handlers. The
listeners go on the mount as they do now. The work is making the
document the shape the applier expects.

**The applier addresses nodes by path.** A patch names its node by the
index of each child from the mount's first node (`apply_ops`'s
`node()`). So the adopted document must have exactly the tree's nodes,
text nodes included, or the first patch lands on the wrong one.

**`ui.html` and the applier already agree on elements.** The browser
tests compare the document the applier made with `ui.html` of the
same view (`differs` in testdata/uiops), and they agree: the same
elements, the same attributes and the same values. A server's render
differs from the page's only where the browser's HTML parser reads
text differently from the tree:

1. **Two texts side by side are one text node,** and an empty text is
   no node. `ui.html` writes `ui.text("a")`, `ui.text("")`,
   `ui.text("b")` as `ab`, which the parser makes one node where the
   tree has three.
2. **The parser rewrites some structures and some text.** A `tr`
   straight under a `table` gets a `tbody` made for it, a `div` inside
   a `p` closes the `p`, and an `a` inside an `a` closes the first. A
   newline right after `<pre>` or `<textarea>` is dropped, and a `\r\n`
   in a text becomes `\n`. A tree can hold all of these; the parsed
   document does not, so a view that has one always falls back
   (choice 2).
3. **What the server writes around the render.** A newline or an
   indent between the mount's tag and the render is a text node the
   tree does not have.
4. **Live values.** The server writes a field's `value` and a box's
   `checked` as attributes. What the person types or ticks before the
   page takes over is in the element's properties, and the model does
   not know it.

**The state.** The tree is the view of a state. The page has to have
the state the server rendered, or its first patch is computed against
a document that shows another one.

## The choices

### 1. How the page gets the state the server rendered

- **(A) The page makes it again, from what the server made it from:**
  the address, the page's storage, a request to the same API. Nothing
  more is sent. A page whose state comes from a request makes the
  request, and takes the HTML over once it has the answer: until then
  the person sees the server's render, which is the point.
- **(B) The server writes the state into the page.** It goes in as
  JSON, std/encoding/json's typed `encode`, in a
  `<script type="application/json">` beside the mount, and the page
  decodes it with `from_value`. The model must then be made of what
  json can encode (fields of its types, or types with `Encode` and
  `Decode`), and every page that uses it links the decoder.

*Recommended, and chosen by the user on 2026-12-13: A,* in the first step. It costs no bytes, puts no
constraint on the model's type, and choice 2's check catches a state
made differently (the data changed between the server's render and
the page's request). B is a later step for a page whose state the
page cannot make again, a form's half-filled draft kept on the server
say. Its cost in bytes is measured then, on a page that needs it.

### 2. What the page does when the document is not the view

- **(C) Check while adopting, and render again at the first
  difference.** The page compares each element's tag, namespace and
  the attributes the tree names, and each text, with the tree as it
  walks the document.
  At the first difference it gives up, builds the view anew in place
  of the mount's content, as `ui.run` does today, and says once on the
  console where the difference was.
- **(D) Trust the document.** The page adopts without comparing, as
  React does with an attribute that differs: a difference shows later
  as a patch on the wrong node.
- **(E) Panic** at a difference.

*Recommended, and chosen by the user on 2026-12-13: C.* The comparison is the walk the adoption makes
anyway, plus one string comparison per attribute. Its fallback is
what every page does today, so a difference costs the work that
hydration would have saved and nothing worse. The console line tells
the page's author, who can fix the view or the server. D's failures
are wrong pages that are hard to trace. E ends a page over something
that can be repaired, which no other difference in std/ui does.

### 3. What the person did before the page took over

- **(F) Keep it, and tell the model.** Adoption leaves the elements as
  the person left them: the focus, the scroll, a field's text, a box
  ticked. For each field whose value now differs from what the tree
  says, and that has an `on_input` handler, the page sends that
  handler the field's text, as if the person had typed it; likewise a
  box's `on_change`. The model then knows what the document shows.
- **(G) Keep it, and tell nothing.** The document keeps the text; the
  model does not know it until the person types again. A submit in
  between sends the model's empty draft.
- **(H) Put the server's back.** Adoption sets each field to the
  tree's value: what the person typed is lost, as it is today.

*Recommended, and chosen by the user on 2026-12-13: F.* It keeps what the person did, and the page then
behaves as if the module had been there all along. The replay goes
through the handlers the view already has, so it needs no new kind
of message. A field without a handler keeps its text, as any field
does today (docs/ui-local-state.md, "What the document already
keeps").

## What hydration does not cover

- **Islands, streaming and resumability.** The whole view is taken
  over at once, after the module has loaded and the state is made.
  Hydrating parts of a page separately, sending the HTML in pieces,
  or resuming without running the view again are other designs.
- **The time before the module.** Until the page takes over, the
  document is plain HTML. A link goes where its `href` says, and a
  form whose submission a handler would have stopped is sent to the
  server. `ui.prevent`'s marks are attributes the server wrote, but
  nothing reads them yet. A server that renders a form should answer
  its submission, or the view should give the form no `action` to
  go to.

## How it would be built

1. **The applier adopts.** `ui.hydrate(mount, state)` and
   `ui.hydrate_start(mount, state, first)`, beside `ui.run` and
   `ui.start`, write the first render's operations as `ui.start` does,
   after a new operation, `ADOPT`, in place of the final `MOUNT`. In
   that mode `apply_ops` walks the mount's existing nodes alongside
   the operations instead of making new ones:
   - `OPEN` takes the next node, which must be an element of the
     tag and namespace given;
   - `ATTR` checks the element has the attribute with that value, and
     sets up what the page reads from it, `ui.prevent`'s guards and
     `ui.prevent_keys`' keys. It writes no property: where `setAttr`
     sets a field's `value` or a box's `checked` to the tree's, adoption
     leaves what the person typed or ticked, which step 2 replays
     (choice 3's F). The check still passes after typing, since typing
     changes a field's `value` property and not its attribute;
   - an attribute the tree does not name is left alone, not a
     difference. Browser extensions add their own to fields and to the
     body (`data-gr-*`, `data-lt-*`), and a check that counted them
     would make every page fall back for those readers. The document
     keeps carrying them, and no later patch touches them, since a
     patch removes only an attribute the tree wrote (decided on
     2026-12-13);
   - `TEXT` takes the next node, which must be a text node that starts
     with the text. A longer one is split after it (`splitText`), so
     merged texts come apart. An empty text gets an empty node of its
     own;
   - `CLOSE` checks no node is left in the element;
   - whitespace around the root, between the mount's tag and the
     render, is removed, since the server's page is free to have it.

   At a difference the walk stops, and the view is built anew in
   place of the mount's content (choice 2's C). Since the walk splits
   texts as it goes, a fallback first puts back nothing: it replaces
   everything.

   The module's share is one operation and one entry point, paid only
   by a page that calls `hydrate`. The walk was estimated at 0.5 to 0.8
   KB gzipped in ui_wasi.js, which every `std/ui` page loads; as built
   (below) it is a module only a hydrating page loads.

   Tests:
   - std/ui's native tests write a first render's operations in adopt
     mode;
   - a browser test, `TestUIHydrateBrowser`, serves a page whose mount
     holds `ui.html` of its view, with merged texts, an empty text and
     whitespace around the root, and an attribute of its own on an
     element, as an extension adds. Its task checks that the elements
     are the server's (a property set on one before the module loads
     is still there), that a click and a patch work, that the
     extension's attribute is still there, and that a view made to
     differ falls back with one console line.

   *Done.* `ui.hydrate(mount, state)` and `ui.hydrate_start` beside
   `ui.run` and `ui.start`. The walk is not a mode of the applier but a
   module of its own, std/ui's hydrate_wasi.js, called once with the
   whole first render (`adopt_ops`), so that a page that does not
   hydrate pays nothing for it:
   - `begin`, the run of all four, takes the choice as a value known at
     the build (`begin[A, 1]` for hydrate's), so a page that only runs
     links no call of the walk, and its module imports none of
     hydrate_wasi.js;
   - the host loads a JavaScript module when the program imports a
     function of it, and `deox web` now writes a page only those
     modules and those they import (`pageJS`), where it wrote every
     module of every package checked. `TestWebPageLoadsItsJS` holds
     that a page that does not hydrate has no hydrate_wasi.js and one
     that does has it.
   - At the first difference the walk writes one line, `ui.hydrate: the
     document is not the view at [path], what`, and answers false; the
     program shows the view anew.
   - What it costs, on main after #1560 and measured locally
     (TestWebPageBudget, gzipped): a page that does not hydrate, 64
     bytes more on the uibench page and 45 on examples/todo's module,
     for the flag that
     keeps the first render's list whole. A page that hydrates loads
     hydrate_wasi.js besides, 1,097 bytes. The walk was first a mode of
     ui_wasi.js, 590 bytes on every std/ui page, and the choice a flag
     at run time, which linked it into every page; passing the first
     render as a function cost todo's module 99 bytes, and having
     hydrate adopt before the loop and pass its list in cost 417.
   - The native test of the operations was not written: Ops writes to
     the page (ui_wasi.dx is the page's alone), and the browser test
     reads the walk's result instead.
   - `TestUIHydrateBrowser` passes in Chromium and Firefox here; it
     fails, on the property, the typed text and the box, when the walk
     is made to answer false.

2. **What the person did, replayed** (choice 3's F). After the
   adoption, the page sends each field's `on_input` handler its text
   where it differs from the tree's value, and each box's `on_change`
   its state. The browser test types into a field and unticks a box
   the server ticked before the module starts, and checks that the
   field still shows the typed text and the box is still unticked, and
   that the model has both.

   *Done.* After a walk that took the nodes over, hydrate_wasi.js notes
   each field whose state is not what the server's HTML gave it: an
   input's or a text area's `value` against its `defaultValue`, a box's
   `checked` against its `defaultChecked`, a select's options against
   their `defaultSelected`. Once the component's listeners are in place,
   the hydrate instance of `begin` calls `replay_adopted`, which sends,
   in the document's order, the events a browser sent when the person
   did it: `input` on a field whose text changed; `change` on a box
   whose tick changed, and on the radio a group's choice moved to, not
   on the one it left; `input` then `change` on a select whose choice
   changed. The component hears them as any other: the view's
   `on_input` is given the text and its `on_change` the change.
   - A field the view gives no handler keeps its text, and the model
     does not learn it, as for any field today.
   - A text field's `on_change`, which a browser sends when the field
     is left, is not sent: the person has not left it.
   - Nothing is replayed after a fallback, where the view is built
     anew.
   - `TestUIHydrateBrowser` checks the model has the typed text, the
     untick, a radio group's new choice (the server's is the last, so a
     change sent to the radio left would end on it) and a select's
     change heard by `on_change`; with the replay taken out, it fails
     on each.
   - What it costs (gzipped, local): a page that hydrates loads
     hydrate_wasi.js at 1,380 bytes, from 1,097; a page that does not is
     14 bytes larger on uibench and 15 on examples/todo's module, the
     call being in the hydrate instance of `begin` alone.
3. **examples/todo, served with its first render.** A small server
   with std/net/http sends examples/todo's page with the list already
   rendered into the mount, from the same state the page makes again
   (choice 1's A, the list in the page's storage being, on the
   server, a file). `TestTodoBrowser` runs it both ways. TestUIBench
   gains a row: 10,000 rows server-rendered and adopted, against the
   same rows built, to measure what hydration saves in time.

   *Done.* examples/todo built for a system is its page's server
   (page_other.dx): `deox run examples/todo -- serve SITE [ADDR]`
   serves a site `deox web` built, and the page with the list's first
   render in `<div id="todo-mount">`, the first thing in its body. The
   page (page_wasi.dx) calls `ui.hydrate_start` either way: on the
   server's mount when it is there, on an empty one of its own when it
   is not, which hydrate draws as `ui.start` would, with nothing said.
   One call, so the page links one run loop: calling `ui.start` or
   `ui.hydrate_start` by the case linked both instances of `begin`, and
   examples/todo's module grew by 4.5 KB gzipped in CI. As built it is
   918 bytes larger than before, locally, the walk and the replay.
   - The server renders the list a page makes with nothing saved, an
     empty one, at every filter: the fragment that chooses one is the
     page's alone and never reaches a server. A page that has a list
     saved makes another state, and is built anew with the one console
     line (choice C). Keeping the list in a file the server reads was
     the note's idea; it would have been a second list beside the
     page's storage, so the example does not.
   - On a freestanding target, which has no HTTP server, the example
     keeps its old stub (page_none.dx).
   - `TestUITodoServedBrowser` builds the site and the server, checks the
     page the server sends holds the first render, and runs the
     selftest of `TestTodoBrowser` on it, which also checks that the
     server's root element was kept; with `ui.start` in place of
     `ui.hydrate_start` it fails on that.
   - The row is a test of its own, `TestUIHydrateBench`
     (testdata/uihydratebench), not TestUIBench, whose rows are against
     Preact: 10,000 keyed rows, from the call to the first frame after
     the render, the page's mount filled with the server's HTML before
     the clock starts. Indicative only, taken while timing runs are
     held, in a headless Chromium on a loaded machine (load 19 to 36),
     the median of nine runs each: built, 65.7 ms; taken over, 65.0 ms,
     0.99 times; two runs of three gave 0.82 and 1.03. A quiet machine's
     run replaces it. The test asserts no time: it fails only on a run
     that reports none.
     So taking the rows over is no faster than building them: both
     still make the view and write its list of operations, and the walk
     of 10,000 rows costs about what making their elements does. What
     hydration gives is the rest of this note: the server's elements
     kept, with what the person typed or ticked, the focus and the
     scroll, rather than time.
4. **Later, if a page needs it:** the state as JSON (choice 1's B),
   with its cost measured on that page.

`ui.html` does not change. A server that renders a page writes the
mount's element with `ui.html(view)` as its only content, and the page
finds that element with `dom.by_id` rather than making one.
