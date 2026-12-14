# What a handler sees of the event: a design sketch

Status: built, steps 1 to 3. It answers the web persona's survey
line "Events and imperative bits" with three choices, which the user
made (A, D and F): what a handler is given of the event, where the
browser's default action is stopped, and commands for the focus and
the scroll.

Issue: [#1102](https://github.com/poolpOrg/deox/issues/1102).

## Why

A std/ui handler makes a message and nothing else:

- `ui.on(name, m)` sends `m` for any event, pointer and wheel ones
  included;
- `ui.on_input(f)` sends what `f` makes of the field's text;
- `ui.on_key(key, m)` sends `m` for one key.

None of them can say where the pointer was, which button was pressed,
which keys were held or how far a wheel turned. So a drawing, a drag,
a shift-click selection or a zoom cannot be written
(docs/chapters/web.md, "Not there yet").

Nor can a page stop the browser's own action. Ctrl+S opens the
browser's save dialog over a page that saves itself; Space scrolls a
page that uses it. The only defaults std/ui stops are a followed link's
and a handled form's (std/ui/ui_wasi.js).

And a page that needs the focus or the scroll writes its own code.
examples/todo gives the focus to the field being edited with:

- a function in page_wasi.dx that calls the element's `focus`;
- a stub of it in page_other.dx;
- a `Focused` message that its update ignores.

## What is there to build on

**How an event reaches a handler.** On main, `listen_events` in
std/ui/ui_wasi.js hears each event name at the mount, on the way down.
While the browser dispatches the event it:

- notes the target's path, its `value` and the event's `key` in a
  record;
- puts the record in the loop's queue and rings the loop's bell.

The loop, parked in a promise, resumes in a microtask after the
dispatch has returned (std/js/js_wasi.js `js_next`, and the host's
await in deox_host.js). There it walks the tree along the path and
calls each handler, then `update`, then renders in that frame (#1193).

So **no deox code runs while the browser dispatches the event.**
Whatever must be decided during the dispatch (`preventDefault`,
`stopPropagation`) is decided by the JavaScript listener, from what it
was told when the view was last rendered. Only an `@export` function
runs on the caller's stack, and std/ui calls none from a listener.

**A record of the event, already written.** The syntax lane's branch
`poolpOrg/web-events` (4f70a0dab, 2026-12-07) is local to the shared
checkout, never pushed, and not merged. It has waited on the choices
this page puts to the user. It adds:

- `ui.Event`, a plain struct: where the pointer was in the window (`x`,
  `y`) and in the element (`offset_x`, `offset_y`), `button`, `ctrl`,
  `shift`, `alt` and `meta`, `key`, the target's `value`, and a wheel's
  `dx` and `dy`;
- `ui.on_event(name, f)`, which sends `f(e)`, and
  `ui.on_pointer_down(f)`, the first by name;
- `ui.event()`, an empty one for a test to fill.

The listener copies the event's numbers in one call (`event_numbers`
in std/dom, eight numbers in one string) and only for the event names
that a handler asks it of. Those names get a listener of their own, so
`on_click`, `on_input` and `on_key` pay nothing for it.
`TestUIEventsBrowser` presses on a page as a person does. The branch
was written before the main lane moved the listeners into ui_wasi.js's
queue; its claim says how it would sit there (the numbers as fields of
the EVENT record, read by `record_num`).

## Three pages, each way

The three pages:

- **examples/todo**, which needs the focus and no event;
- **a drawing pad**, which needs the pointer's place, a held key and
  the wheel;
- **a grid of cells**, as a spreadsheet's, which needs keys with their
  modifiers and must stop the browser's Ctrl+S and the arrows'
  scrolling.

The shapes:

- **A** is the syntax lane's branch as it is.
- **B** gives each kind of event a type of its own.
- **C** hands the handler the page's event as a `js.Value`.

### The drawing pad

A, one `ui.Event` for every kind:

```
ui.el("canvas", [
    ui.on_event("pointerdown", fn(e) => Begin(x: e.offset_x, y: e.offset_y)),
    ui.on_event("pointermove", fn(e) => To(x: e.offset_x, y: e.offset_y, straight: e.shift)),
    ui.on("pointerup", End),
    ui.on_event("wheel", fn(e) => Zoom(by: e.dy)),
], [])
```

B, a type for each kind:

```
ui.el("canvas", [
    ui.on_pointer("pointerdown", fn(p: ui.Pointer) => Begin(x: p.offset_x, y: p.offset_y)),
    ui.on_pointer("pointermove", fn(p: ui.Pointer) => To(x: p.offset_x, y: p.offset_y, straight: p.keys.shift)),
    ui.on("pointerup", End),
    ui.on_wheel(fn(w: ui.Wheel) => Zoom(by: w.dy)),
], [])
```

C, the page's event:

```
ui.el("canvas", [
    ui.on_raw("pointermove", fn(ev: js.Value) => To(
        x: ev.get("offsetX").as_float() or 0.0,
        y: ev.get("offsetY").as_float() or 0.0,
        straight: ev.get("shiftKey").as_bool() or false)),
    ui.on_raw("wheel", fn(ev: js.Value) => Zoom(by: ev.get("deltaY").as_float() or 0.0)),
], [])
```

The update is the same for A and B, and plain: a test sends `To(x: 3.0,
y: 4.0, straight: true)`. In C the handler itself reads the page. A
test of the view's handlers needs a page, and reading a field after
the dispatch is a call into JavaScript each.

### The grid

The arrows move the selection, Shift with an arrow extends it, Ctrl+S
saves and Ctrl+Z undoes. The default of each must be stopped: the
arrows would scroll the page, and Ctrl+S would open the browser's save
dialog.

A:

```
ui.div([
    ui.attr("tabindex", "0"),
    ui.on_event("keydown", fn(e) => Key(name: e.key, shift: e.shift, ctrl: e.ctrl || e.meta)),
    ui.prevent_keys(["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Mod+s", "Mod+z"]),
], cells(g))
```

B:

```
ui.div([
    ui.attr("tabindex", "0"),
    ui.on_keyboard("keydown", fn(k: ui.Keyboard) => Key(name: k.key, shift: k.keys.shift, ctrl: k.keys.ctrl || k.keys.meta)),
    ui.prevent_keys(["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Mod+s", "Mod+z"]),
], cells(g))
```

C:

```
ui.div([
    ui.attr("tabindex", "0"),
    ui.on_raw("keydown", fn(ev: js.Value) => Key(
        name: ev.get("key").as_string() or "",
        shift: ev.get("shiftKey").as_bool() or false,
        ctrl: (ev.get("ctrlKey").as_bool() or false) || (ev.get("metaKey").as_bool() or false))),
    ui.prevent_keys(["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Mod+s", "Mod+z"]),
], cells(g))
```

`ui.prevent_keys` is the same line in all three: the default is
stopped by the listener, during the dispatch, whatever the shape (the
second choice, below). In C the handler could call `preventDefault` on
the event, but too late: by the time the handler runs, the browser has
acted.

### examples/todo

The list needs no event: its handlers stay `on_click`, `on_input`,
`on_enter`, `on_key("Escape", …)` and `on("blur", …)` in every shape.
What changes is the focus, with the third choice:

```
// today: todo.dx
Edit(id) => {
    t.editing = Some(id)
    return ui.task(fn() => focus(f"edit-{id}"))   // focus() is in page_wasi.dx,
}                                                 // a stub in page_other.dx,
Focused => { }                                    // and a message for nothing

// with a focus command
Edit(id) => {
    t.editing = Some(id)
    return ui.focus(f"edit-{id}")
}
```

`ui.focus` runs after the render that follows the update, so the field
it names exists. page_wasi.dx's `focus`, page_other.dx's stub and the
`Focused` message go.

## What each costs

**Page bytes.** Measured on 2026-12-08 with the deox of each commit:
`deox web`, the module gzipped with `gzip -9`.

| page | without A (4f70a0dab's parent) | with A (4f70a0dab) |
|---|---:|---:|
| examples/todo, which hears no whole event | 205,580 | 210,533 |
| the events page, with `on("pointerdown", …)` in place of `on_pointer_down` | | 171,935 |
| the events page as written, with `on_pointer_down` | | 172,142 |

- **A.** A page that uses `on_event` pays about 0.2 KB more than one
  that does not (207 bytes). But every page pays about 5 KB (4,953
  bytes, 2.4% of todo's) whether it uses it or not. The branch's
  copying and parsing is reached from the loop for every page, so the
  compiler keeps it. Merging A should make that code reached only
  through `on_event`, so that the 5 KB goes to the pages that ask.
  The handler `on_event` makes would decode the record itself, so
  that only a page that names `on_event` keeps the decoding (the main
  lane's way). These figures are of the branch's own commit. Main's pages are
  smaller since (docs/web-page-size.md), and the merge measures again.
- **B.** A's code, plus one struct, one constructor function and one
  copying path a kind (pointer, keyboard, wheel). Not measured:
  more than A by each type's struct, its constructor and its copying
  code.
- **C.** Nothing copied, but each field read is a call into JavaScript
  and a string or a number crossing back. The event must be kept alive
  in the page's table of values until the loop has taken it, and
  released after. That is a host change of its own; today a `js.Value`
  outlives nothing it is not held by.

**Time, per event.**

- **A and B:** one call into JavaScript for an event that a handler asks
  for, made while the browser dispatches it, and none for the others.
- **C:** none at dispatch, and one call a field at the handler.

A `pointermove` comes 60 to 120 times a second, so A's one call is the
cheaper of the two as soon as a handler reads two fields.

**The host's work.**

- **A:** the numbers as fields of main's EVENT record, read by a reader
  of their own (the branch's claim says how).
- **B:** A's, with the fields a kind has.
- **C:** a lifetime for the event as a `js.Value`, which nothing in the
  host has now.

## The choices for the user

1. **What a handler is given.**
   - (A) One `ui.Event` for every kind, a plain value, copied at the
     dispatch for the names that ask. Written, with a browser test, on
     the syntax lane's branch.
   - (B) A type a kind: `ui.Pointer`, `ui.Keyboard`, `ui.Wheel`, and
     `on_pointer`, `on_keyboard`, `on_wheel`.
   - (C) The page's event as a `js.Value`.

   *Recommended: A.* It is written and tested, a handler stays a
   function from a plain value to a message, a test makes one with
   `ui.event()`, and its cost falls only on the event names that ask
   for it. B's types say which fields a kind has, but the browser's
   events share most of them (a wheel event is a pointer event with
   deltas), and three types cost more code for that. C's handlers read
   the page, which is what std/ui's handlers are kept from doing, and
   its event outlives its dispatch in a table the host does not have.
   A field the record lacks (pressure, tilt, a touch's list) is added
   to the record when a page needs it.

2. **Where the default is stopped.**
   - (D) By the view, during the dispatch: an attribute such as
     `ui.prevent(name)`, and `ui.prevent_keys(keys)` for the keys
     named, so that typing is not stopped with them. It is decided at
     the last render, so it can depend on the state ("stop the form's
     submission while a field is invalid").
   - (E) By the handler, at the event. That needs deox code to run
     while the browser dispatches the event, which std/ui does not do
     (the loop resumes after the dispatch). It means calling an
     `@export` from the listener and the update with it, on the
     dispatch's stack, beside the loop's task.

   *Recommended: D,* as the main lane, std/ui's owner, recommends too.
   - It is the only one the loop's design allows without running the
     update on another stack.
   - A handler stays a function to a message.
   - The tree stays data, which the erased-handler core of
     docs/web-page-size.md wants, and the diff patches the flag as any
     other.
   - "Only when the field is invalid" needs no handler: the view is
     built again after every update, so the attribute is computed from
     the model (`if model.invalid { ui.prevent("submit") }`). The input
     events have updated the model before the submission fires.
   - The one case it misses is a decision that depends on the
     submitting event's own data. That would be the reason for E
     later, not now.

   `stopPropagation` is a question for std/ui alone: its listener is
   the mount's, and std/ui walks the tree to the target itself. So a
   "this handler only" attribute, `ui.stop(name)`, would end that walk
   at the element, with no DOM call. Listeners outside the mount (the
   page's own, `ui.on_window`'s) still hear the event.

   `ui.prevent_keys` names keys as the event's `key` does, a modifier
   before it with `+`: `Ctrl+s`, `Shift+Tab`. `Mod` is Cmd on macOS and
   Ctrl elsewhere, so `Mod+s` is the save key on each.

3. **Focus and scroll.**
   - (F) Commands, as `ui.push_url` and `ui.after` are: `ui.focus(id)`,
     `ui.blur(id)` and `ui.scroll_into_view(id)`. Their shape, as the
     main lane would have it:
     - `id` is the element's id attribute, `ui.id(...)`, looked up in
       the page as examples/todo's focus does now;
     - each runs after the turn's patch, so an element the update just
       made exists;
     - an id that is not there is ignored, not a panic, since the same
       update may have dropped it;
     - with `push_url` and `after`, they run in the order the update
       returned them, all after the patch.
   - (G) Nothing in std/ui: a page writes its own, as examples/todo
     does today.

   *Recommended: F.* examples/todo loses a function, a stub and a
   message, and every page that edits in place needs the focus.

## Merging the branch as it is

The syntax lane's branch is most of choice 1's A. What it would take to
land:

- **Main's listeners, rebuilt onto.** std/ui has moved on main since
  the branch was cut on 7 December. A dry merge of its tip onto main
  (`git merge-tree`) conflicts in std/ui/app.dx, run_wasi.dx, ui.dx and
  ui_test.dx, and in cmd/deox/ui_browser_test.go. Those are the files
  the main lane's listener rewrite touched, so the syntax lane would
  rebuild the listener part on it rather than resolve them by hand.
  A first port told `listen_events` which names were wanted whole and
  had the loop build the event from numbers of its own; every page
  paid for it, todo 1.3 to 2.1 KB gzipped. Step 1 below has the
  handler read the event instead, and `dom.event_fields` is not
  needed.
- **#608's ownership changes since.** #1169 removed `own` where it is
  inferred in std/ui, so `on_event` and `on_pointer_down` drop theirs,
  as the branch's claim notes.
- **Its tests,** run again on main:
  - `TestUIEventsBrowser`, in each browser of `uiBrowsers`;
  - std/ui's own tests;
  - the page size, measured above, with the 5 KB that every page now
    pays moved to the pages that use it.

That is a port of one listener onto main's, not a design. The branch
left out, on purpose, everything choices 2 and 3 cover:
`preventDefault`, `stopPropagation`, the focus and the scroll. It also
left out pointer capture, which a drag that leaves its element would
want next. So the
recommendation for choices 1 to 3 together is: **finish and merge A
as written, then add the defaults (choice 2) and the commands
(choice 3) on top.** The user's answer to choice 1 can be a yes to
code that exists.

## How it would be built

1. **The record, on main.** The syntax lane's branch, rebuilt onto
   main's queue of records. `ui.on_event(name, f)` is a flag of the
   element, `data-ui-on-NAME`, that holds a handler of the input's
   kind, `Text`. std/ui listens for an event by every attribute with
   a handler, so it hears the flag's name. The listener of a
   `data-ui-on-` name hears the event NAME and writes it whole as the
   record's value: a line of numbers, the key and the target's text.
   `on_event`'s function reads that back into a `ui.Event`.

   Where the pointer was in the element is measured from the box of
   the nearest element around the target that has the flag, its
   padding's corner (`getBoundingClientRect` and `clientLeft`). It is
   not the event's `offsetX` and `offsetY`, which each browser reads
   from another element: over a span inside the handler's element,
   Firefox gave 0 where Chromium gave 1 (#1412's first CI run). So the
   place is the handler's element's in every browser, whatever the
   pointer is over inside it.

   The loop, its records and `sends` are main's as they were. A page
   that asks for no event has the same app.wasm for examples/web, and
   examples/todo's is 6 bytes larger on both backends, from `events`
   matching on the handler instead of the kind. ui_wasi.js is 367
   bytes larger gzipped. The flag's name holds `-`, which an event's
   name (must_name) may too, but no event is named `data-ui-on-...`.
   Test: `TestUIEventsBrowser`, as on the branch, whose press on a
   span inside the pad reads the place in the pad.

   *Done* in #1412: `ui.on_event` and the event record, held by
   `TestUIEventsBrowser`.
2. **The defaults.** `ui.prevent(event)`, `ui.prevent_keys(keys)`
   and `ui.stop_propagation(event)`. `ui.stop` is already the command
   that ends the loop, hence the longer name. Each is a mark on the
   element, an attribute the diff patches as any other:
   `data-ui-prevent-<event>`, `data-ui-keys` and `data-ui-stop-<event>`.
   ui_wasi.js adds a listener on the mount for an event the first time
   it writes a prevent mark for it. That listener stops the default
   during the dispatch when the target, or an element around it in the
   mount, has the mark, so a form no handler hears is still not sent.
   The event's own listener finds the nearest stop mark. It puts its
   depth in the path's first index, which is the root's and always 0,
   and `sends` skips the handlers above that depth. prevent and
   prevent_keys cost the module nothing. stop_propagation cannot: the
   walk that would skip the handlers is deox's, and it is one parameter
   and one comparison. examples/web is unchanged. examples/todo's
   module grows 122 bytes (C) and 116 (LLVM), from 427,962 and 425,761.
   Gzipped that is 247 and 167 bytes, more than the bytes added, since
   the functions move. ui_wasi.js grows 659 bytes gzipped, 251 of them
   the key syntax of prevent_keys. Test:
   `TestUIDefaultsBrowser`, a page whose `Mod+s`, ArrowUp and Space are
   stopped and whose `a` and Shift+ArrowUp are not, with a mark the view
   adds and takes away, a form no handler hears, and a delete button
   inside a clickable row.

   *Done* in #1414: `ui.prevent`, `ui.prevent_keys` and
   `ui.stop_propagation`, held by `TestUIDefaultsBrowser`.
3. **Focus and scroll.** `ui.focus(id)`, `ui.blur(id)` and
   `ui.scroll_into_view(id)`. They share the command that changes the
   address: `Op.Navigate` became `Op.Page(s, act)`, so that a page that
   uses none of them pays for no variant of their own. The loop hands
   the element's to ui_wasi.js, which does them in the order given
   once the next patch is applied, and passes over an id the document
   no longer has. `scroll_into_view` scrolls the least that shows the
   element (`block` and `inline` "nearest").

   examples/todo loses its page's `focus`, its stub and the `Focused`
   message. With steps 1 to 3 its module is smaller than main's:
   426,471 bytes (C) and 424,744 (LLVM), from 427,962 and 425,761.

   A std/ui page that uses none of step 3 pays for the branch and the
   call to ui_wasi.js: cmd/deox's uibench is 442 bytes larger on C and
   1,055 on LLVM than with step 2. The call's glue is most of LLVM's
   share (791 bytes). A call through `js.global()` instead costs more,
   and packing the act into the id's string saves 13 and 77 bytes.

   Tests: TestTodoBrowser, which checks where the focus is, and
   `TestUIFocusBrowser`: a field focused by the update that makes it, a
   blur, an id not there, a batch of two focuses, and a list scrolled to
   the row just added.

   *Done* in #1415: `ui.focus`, `ui.blur` and
   `ui.scroll_into_view`, held by `TestUIFocusBrowser`.
