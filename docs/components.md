# Components for large front ends: a design sketch

Status: built. Step 1, this page
and the answers to its design questions, step 2, the nodes and
their HTML in `std/ui`, step 3, the diff, step 4, the runtime that
runs a component in a page, step 5, components inside components,
step 6, the to-do list of examples/todo, step 7, the comparison
with Preact, step 8, the persona page's line, step 9, the patch
list that applies a frame's changes in one call, and step 10,
rendering in the turn of the event rather than at the next frame, are
done. It was written to find out what a front end of many
screens needs above `std/dom`, how components hold their state,
render and handle events in deox's ownership model, and how a page
built with them compares with one built with a JavaScript framework.

Issue: [#743](https://github.com/poolpOrg/deox/issues/743).

## Why

The persona page says it of the web developer: "Not yet: a large front
end: no components". What a page program has today is the layer below
(docs/js.md):

- `deox web` builds a `wasi/wasm32` module and the page that runs it;
- `std/js` calls the page's JavaScript and is called by it, a promise
  parks only its task, and `js.events` turns a target's events into
  something a `for` loop drives;
- `std/dom` finds, creates, edits and removes elements, and waits for
  the next animation frame;
- the scheduler's idle is the browser's event loop
  (docs/web-event-loop.md), so a fetch or a sleep returns to the page.

That is enough for examples/web, a counter of thirty lines, which
creates its five elements by hand and sets one text on each click. It
does not scale to a page of a hundred views. Each change to the state
must find, by hand, every element that shows it; a list that grows,
shrinks and reorders must be patched element by element; and nothing
says where a view's state lives or who may change it. Every framework
since React answers these the same way: a component describes what the
page should look like for its state, and a runtime makes the document
so.

## How others do it

- **React, Preact.** A component is a function of its props and state
  that returns a tree of elements (JSX). On a change the runtime calls
  it again and diffs the new tree against the last, matching children
  by `key`, and applies the difference to the DOM. Hooks keep state
  between calls.
- **Elm.** One model, one message type, `update : Msg -> Model ->
  (Model, Cmd Msg)`, and `view : Model -> Html Msg`. Events are
  messages, not callbacks; effects (a request, a timer) are commands
  that `update` returns and the runtime runs, whose result comes back
  as a message. The view is diffed as React's is, with `Html.Keyed`
  for lists.
- **Solid, Svelte.** No diff. State is a signal; a view reads signals,
  and each read subscribes the one text or attribute that used it, so
  a change updates exactly what showed it. Fast and small, built on
  closures that share mutable cells.
- **Rust in the page: Yew, Leptos, Dioxus.** Yew is React's model
  (`html!` macro, a virtual DOM, components as structs with messages);
  Leptos is Solid's (signals, `view!` macro); Dioxus is React's, with
  several renderers. All three need a macro for their markup.
- **Go in the page.** `syscall/js` and no component model in the
  standard library; Vugu and go-app are outside it and diff a virtual
  DOM.

## The idea

The choices below are the user's (see "Decided"). The package is
`std/ui`, over `std/dom`.

A component is a state, a message type, and two functions: `update`,
which changes the state for a message, and `view`, which describes the
document for the state. The runtime keeps the description it last
rendered, renders the new one after each message, and patches the
document with the difference. It is Elm's architecture. It is chosen
over signals because deox's ownership fits it: the state has one
owner, the runtime; `update` is the one place it changes; a view
borrows it; and no closure shares a mutable cell with another.

```
import "dom"
import "ui"

struct Todo {
    id: int
    title: string
    done: bool
}

struct App {
    todos: List[Todo]
    draft: string
    next: int
}

enum Msg {
    Edit(text: string)
    Add
    Toggle(id: int)
    Remove(id: int)
}

fn (a: mut App) update(m: Msg) -> ui.Cmd[Msg] {
    match m {
        Edit(text) => a.draft = text
        Add        => {
            a.todos.push(Todo{ id: a.next, title: a.draft, done: false })
            a.next += 1
            a.draft = ""
        }
        Toggle(id) => {
            for i in 0..a.todos.len() {
                if a.todos[i].id == id { a.todos[i].done = !a.todos[i].done }
            }
        }
        Remove(id) => {
            for i in 0..a.todos.len() {
                if a.todos[i].id == id { discard a.todos.remove(i); break }
            }
        }
    }
    return ui.none()
}

fn (a: App) view() -> ui.Node[Msg] {
    let mut rows = [ui.Node[Msg]][]
    for t in a.todos {
        rows.push(ui.keyed(t.id, ui.li([ui.class_if("done", t.done)], [
            ui.checkbox(t.done, Toggle(id: t.id)),
            ui.text(t.title),
            ui.button([ui.on_click(Remove(id: t.id))], [ui.text("×")]),
        ])))
    }
    return ui.div([ui.class("todos")], [
        ui.input([ui.value(a.draft), ui.on_input(fn(s) => Edit(text: s)), ui.on_enter(Add)]),
        ui.ul([], rows),
    ])
}

fn main() {
    ui.run(dom.by_id("app") or panic("no #app"), App{ todos: [], draft: "", next: 0 })
}
```

examples/todo is this list in full, with what the sketch leaves out:
editing, filters, and the list kept between visits.

### Nodes

`ui.Node[M]` is a tree: an element (a tag, its attributes, its event
handlers, its children) or a text, either of which may carry a key. It
is a value the view builds and the runtime owns; building one touches
no DOM.

- **Attributes** are values of `ui.Attr[M]`: `ui.attr(name, value)`,
  the common ones by name (`class`, `id`, `href`, `value`, `checked`),
  and a style property.
- **Handlers** are attributes too: `ui.on_click(m)` sends `m`;
  `ui.on_input(f)` sends `f(text)`; `ui.on_key(key, m)` sends `m` for
  that key; `ui.on_event(name, f)` and `ui.on_pointer_down(f)` send
  what `f` makes of a `ui.Event`, where the pointer was, the button and
  the keys held (docs/web-events.md), and for a drop or a paste the
  text, the first address and the number of files it carries (a drop
  is heard where `ui.prevent("dragover")` is set); only a page that uses them
  pays for reading the event. `ui.prevent(event)` and
  `ui.prevent_keys(keys)` stop the browser's default for an event or
  for some keys in the element, and `ui.stop_propagation(event)` keeps
  the handlers around the element from an event it handles: marks
  the page reads while the browser dispatches the event, so a view
  sets them from the state. A handler makes a message and nothing
  else: the page's
  listener only notes where the event happened, and the function that
  maps an input's text to a message runs in the loop's task, with the
  update that follows.
- **Keyed children.** `ui.keyed(k, node)` names a child in a list. The
  diff matches old and new children by key, so a row that moves keeps
  its element (its focus, its text being typed, its scroll) and a row
  removed is removed, rather than every row after it being rewritten.
  Keys among siblings are unique; two equal keys are a panic that
  names the key and the element.
- **Markup is plain functions.** No literal for HTML is added to the
  language (see "Alternatives not taken").
- **A drawing is a subtree.** `ui.svg(attrs, children)` is an svg
  element, and what it holds is named with `ui.el`: `ui.el("circle",
  [ui.attr("r", "4")], [])`. A node carries no namespace. A page makes
  an element SVG's when it is an svg or stands in one, and HTML's
  again in what a `foreignObject`, a `desc` or a `title` holds, which
  is how a browser reads HTML: so the tree a page shows and the same
  tree sent by a server as `ui.html` are the same elements. SVG's
  names keep their case (`viewBox`, `linearGradient`), in the page
  and in the HTML written. std/dom has `dom.create_in(dom.SVG, tag)`
  under it. Not there: MathML, and attributes in a namespace of their
  own (`xlink:href`, which SVG 2 writes `href`).

### The loop

`ui.run(root, state)` takes the state by `own`, renders its view into
`root`, and then loops in the task that called it, until a command
stops it; `ui.start(root, state, first)` is the same with a command to
begin with:

1. it waits for the next message, from a handler or from a command;
2. it calls `update`, which may return commands;
3. once the messages waiting are taken, it renders the view once for
   all of them, diffs it against the last tree, and applies the
   patches: in the same turn of the page's event loop when a frame
   has passed since the last render, and at the next animation frame
   otherwise, taking the messages that come meanwhile.

So a click is drawn in its own frame, and messages faster than frames
are a render a frame. Before step 10 every render waited for the next
frame, which cost a frame on every click. The loop is a task
like any other: a fetch elsewhere parks only its own task, and the
page stays responsive because the scheduler's idle is the browser's
(docs/web-event-loop.md).

### Effects

`update` is `@noblock`. It changes the state and returns, so a slow
handler cannot freeze the page. What waits is a command, `ui.Cmd[M]`,
that the runtime starts as a task, and whose result comes back as a
message:

```
Load => return ui.task(fn() => Loaded(r: web.get(url)))
```

`ui.task(f)` runs `f` as a task and sends what it returns;
`ui.after(ms, m)` sends `m` later, `ui.on_window(event, f)` sends
`f()` each time the window has an event, `ui.batch(cmds)` runs
several, `ui.focus(id)`, `ui.blur(id)` and `ui.scroll_into_view(id)` act
on the element with that id once the next patch has made it, and
`ui.stop()` ends the loop. The closure waits and `update`
does not: a closure written as the argument of a parameter that keeps
it is handed over, not called, and is not counted against the function
that wrote it (docs/effects.md, "A closure that is handed over",
#918). It takes what it needs of the state with it, by copy. A closure
bound to a name first is still counted, so it is written where it is
passed.

**The page's address** is state too, and follows the same loop.
`ui.push_url(url)` is a command that makes `url` the address with no
page loaded, the address before staying in the history;
`ui.replace_url(url)` puts it in place of the one before, for an
address that only refines it. `ui.on_address(f)` is a command that,
from then on, sends `f(address)` each time the address changes: when
the reader goes back or forward, and when the component itself went
somewhere. So there is one place where an address becomes state, and
a link followed, a button and the back button lead to the same view;
an update that goes somewhere does not also change the state. The
address given to `f` is the path, the query and the fragment. std/dom
has what is under it: `dom.path()`, `dom.push(url)`,
`dom.replace(url)` and `dom.popstates(cap)`. `ui.link(url, attrs,
children)` is the element for it: an `a` with `url` as its `href`,
which the page follows by changing its address and not by loading a
page. It stays a link for whoever reads it otherwise: a click with a
modifier key held or with another button, and a link that names a
target, are left to the browser, and `ui.html` on a server writes a
link that works before the page's program runs. Its click sends no
message; `on_address` hears where it led. Not there: a table of
routes that turns an address into a value (a `match` on the address's
parts does, in the component), and a server that answers every
address of an application with its one page, which is the server's to
set up.

### Components inside components

A large page is many components. A child is a function from its own
state to `ui.Node[ChildMsg]`, and its parent maps the messages up with
`ui.map(node, fn(m) => Row(id: id, msg: m))`, Elm's `Html.map`. Its state is
a field of the parent's. That keeps one state and one update, which is
easy to own and to test, at the price of the wiring Elm is known for.

Components that keep state the parent does not care about (a text
field's selection, a dropdown open or closed) are the one exception
frameworks make. Whether `ui` offers a local state for them is an open
question below.

### Rendering on the server

`view` builds a tree and touches no DOM, so the same tree renders to
HTML anywhere: `ui.html(node) -> string` is native as well as in the
page. A server built with std/net/http sends the first render of a
page, and the browser shows it before the module loads. The page then
takes that HTML over with `ui.hydrate(mount, state)` in place of
`ui.run`, without making the elements again (docs/hydration.md).

### Testing

Because `update` is a function of a state and a message, and `view` a
function of a state, a component is tested natively with `deox test`:
send messages, check the state, check `ui.html(view)`, and check with
`is_none()` that a message asked for no command. The diff is tested
natively too, against a model of a document. Only what touches the
page needs a browser, the patches applied and the events heard, and
CI runs those in Chromium, Firefox and WebKitGTK on every pull request
and in Safari on each push to main (cmd/deox/ui_browser_test.go).
examples/todo/todo_test.dx is such a test.

## Alternatives not taken

- **Signals** (Solid, Leptos). Each piece of state is a cell shared by
  the closures that read it, so every view holds `shared` handles to
  the state, and a cell's dependents are a graph of closures the
  language cannot check. It is faster per change than a diff. If the
  benchmark below shows the diff too slow for large lists, signals are
  the thing to try, on the same `ui.Node` API.
- **A markup literal, like JSX.** It would read better in a large
  view, but it is a second grammar inside the language, for the
  parser, the formatter, tools/frontend, tree-sitter and the editors.
  Functions come first; a literal can be added later over them.
- **Retained widgets** (examples/web's way, or GTK's). The program
  keeps every element and updates it itself. It does not scale to
  lists that reorder, which is what the issue asks for.
- **Callbacks that change the state directly.** A closure per handler
  that mutates the state needs the state in a `shared` handle that all
  of them hold. Messages keep one owner.

## How it would be built

Each step is one pull request with its tests.

1. **This page.** The design questions answered by the user, in
   "Decided" below.

   *Done.* The user took every recommendation and named the package
   `std/ui`.
2. **Nodes and HTML.** `ui.Node[M]`, `ui.Attr[M]`, the element and text
   builders, `ui.keyed`, `ui.map`, and `ui.html`, which renders a tree
   to HTML with its text and attributes escaped. Native only. Tests:
   golden HTML of trees built with every builder; escaping of `<`, `&`
   and quotes in text and attributes; a duplicate key's panic.

   *Done.* `std/ui` has `Node[M]` and `Attr[M]`, structs whose fields
   are the package's, so that the diff of step 3 is free to change
   them. `el(tag, attrs, children)` makes an element and `text` a
   text; `div`, `span`, `p`, `a`, `button`, the lists, the headings,
   the sections, `form`, `label`, `textarea`, the table's parts, `pre`,
   `code`, `strong` and `em` call `el`, and `input`, `img`, `br`, `hr`
   and `checkbox` make the elements that hold nothing. Attributes are
   `attr`, `flag`, `class`, `class_if`, `style` and the common ones by
   name; handlers are `on`, `on_click`, `on_change`, `on_submit`,
   `on_input`, `on_key` and `on_enter`. `keyed` takes any key an
   f-string can write, and `map` passes every message under a node
   through a function, which it holds once in a shared object for all
   the handlers that need it. `html` escapes `&`, `<` and `>` in a
   text and both quotes too in an attribute, joins an element's
   classes into one attribute and its style declarations into another,
   and writes neither handlers nor keys. The tests compare the HTML of
   trees built with every builder, of the example above among them,
   with what is expected; check the escaping in text and attributes;
   run handlers before and after a `map`; and check the key two
   siblings share and the message `el` panics with for it. What the
   page above left open and this step decided is listed for review in
   "Open questions".
3. **The diff.** A function from two trees to a list of patches
   (create, remove, move, set text, set or remove an attribute, add or
   remove a handler), keyed children matched by key with the fewest
   moves. Native, so it is tested without a browser. Tests: each
   patch kind; the operations of the benchmark below (append 1,000,
   swap two, remove one, reverse, clear) applied to a model of the DOM
   in the test, with the count of patches each needs checked; a fuzz
   test that applying the patches of `diff(a, b)` to `a` gives `b`.

   *Done.* `std/ui`'s `diff(old, new)` gives a list of `Patch`, both
   the package's own: the runtime of step 4 applies them, and no
   program names them. A patch
   names its node by a path, the index of each child from the root
   down, and an element's children are removed, moved and inserted
   before any of them is entered, so a path is always the node's place
   in the new tree. The patches are `Replace`, `SetText`, `SetAttr`,
   `RemoveAttr`, `AddHandler`, `RemoveHandler`, `Clear`, `Remove`,
   `Move` and `Insert`; an `Insert` or a `Replace` names the node of
   the new tree to make. Children match by key where they have one and
   in order where they have none, and only when both are texts or the
   same element. Of those that match, the longest run already in order
   stays (found in n log n) and the others move, the fewest there can
   be. A handler is a patch only when its event is new to the element
   or gone from it: what an event sends is read from the tree when it
   comes, so a view that builds a new closure each time costs nothing.
   The tests apply the patches to a model of a document and compare it
   with the new tree's, for each kind of patch, for keyed lists moved
   in every way, and for the benchmark's operations, whose patches are
   counted: 1,000 inserts to create or append 1,000 rows, one `Clear`
   to clear them, a `Clear` and 1,000 inserts to replace them, one
   `Remove` to remove one, two moves to swap two, 999 to reverse
   1,000, 100 texts to update every tenth, and one or two attributes
   to select a row. 2,000 random lists of keys and 400 pairs of random
   trees are patched into each other on every run, and a fuzz test
   does the same from its input.
4. **The page runtime.** `ui.run` in a page: the first render, the
   message loop, patches applied through std/dom at the next frame,
   handlers through `js.events` or `js.func`, and `ui.Cmd`. What
   std/dom lacks for it (insert before, set a property, remove an
   attribute, a listener's removal) is added there. Tests: a page under
   `TestWebBrowser` that sends messages through its handlers and whose
   final DOM is compared with the expected one; a moved keyed row that
   keeps an input's text; a command whose fetch answers after a click.

   *Done.* `ui.run(mount, state)` shows a component in an element of
   the page and returns its state when a command stops it. A component
   is an `ui.App`: a type with `update(mut, m: Msg) -> ui.Cmd[Msg]`,
   which is `@noblock`, and `view() -> ui.Node[Msg]`. The loop is the
   calling task: it waits for a message, hands it and every other that
   is waiting to `update`, waited for the next animation frame (until
   step 10), takes what came meanwhile, then renders the view once, diffs it against
   the last and applies the patches through `std/dom`. An `input`'s
   `value` and the flags `checked`, `disabled` and `selected` are set
   as properties as well as attributes, so that what the page shows
   follows the state.

   One listener on the mount hears each kind of event for everything
   in it, taken on the way down so that `focus` and `blur` are heard
   too. It reads where the event happened as a path from the mount
   (`dom.Element.path_to`), the target's value and the key, and queues
   them without waiting; the loop finds the handlers in the tree it
   last rendered, at that path and then in each element around it, as
   the event rises. So a handler that changes costs no listener, which
   is why the diff does not report it, and an element that starts or
   stops handling an event changes nothing of the document. A form
   whose `submit` is handled is not also sent by the browser.

   Commands are `ui.none`, `ui.task`, `ui.after`, `ui.batch` and
   `ui.stop` (and, until #918, a `ui.task_for` that ran a function by
   its name on a text, since a closure in an update was refused). A task runs as a task of the page's, as a
   promise's function does, and its message joins the queue.

   `std/dom` gained what this needed: `create_text`, `len`, `child`,
   `insert`, `clear`, `replace_with`, `remove_attr`, `property`,
   `set_property`, `Element.of` and `path_to`. A listener was already
   removed when its `js.Events` or `js.Func` is dropped.

   Tested natively by a component whose update, view and commands are
   checked without a page, and by the messages an event sends at a
   path: its handler's, then those of the elements around it, an
   input's text, a key's only for that key. Tested in a headless
   Chromium by `TestUIBrowser`, whose page (cmd/deox/testdata/uipage)
   holds a component and a task that uses it as a person would: it
   types in an input and presses Enter, clicks, reverses a keyed list
   and checks that a row that moved is the element it was, with the
   text typed in its own input, removes a row, and asks for a file
   whose answer comes back as a message, with another sent a few
   milliseconds later. The page's final document is compared with the
   expected one. Not exercised in the page: the `Clear` and `Replace`
   patches, which the native diff tests cover against a model.
5. **Child components.** `ui.map` in the runtime, and a component's
   local state if the open question on it is answered yes. Tests: a page of three nested
   components whose messages reach their own update.

   *Done.* Nothing more was needed in `std/ui`: `ui.map` rewrites a
   child's handlers when the parent's view is built, so the runtime of
   step 4 finds a mapped handler as it finds any other, and what it
   sends is already the parent's message. A child component is a
   state held in a field of its parent's, a view the parent maps, and
   an update the parent calls with the message it took out of its
   own; a child's update is a function of the program's, with any
   result it likes, and only the outermost is the `ui.App` that runs.
   A child's local state, kept where its parent does not hold it,
   stays an open question below: it was not answered, so it is not
   built.

   Tested natively by a tree of three levels, each mapped into the
   next: a click in the innermost sends its message wrapped twice,
   then each parent's own as the event rises, and an input's text is
   lifted through both. Tested in a headless Chromium by
   `TestUINestedBrowser`, whose page (cmd/deox/testdata/uinested) is a
   board of teams of counters: its task clicks counters of two teams,
   renames a team and adds a member to it, and checks after each that
   the message reached its own component and no other, and that every
   click rose to the board.
6. **TodoMVC.** examples/todo, the TodoMVC specification's behaviour
   (add, edit, toggle, toggle all, filter by the address's fragment,
   clear completed, storage in `localStorage`), with a native test of
   its update and view and a browser test of the page.

   *Done.* examples/todo is the list: it adds a todo (trimmed, nothing
   for an empty one), ticks one and all, removes one, clears the done
   ones, edits a title after a double click (Enter or leaving the
   field keeps the change, Escape drops it, an empty title removes
   the todo), shows all, the active or the completed ones by the
   address's fragment, counts what is left, and keeps the list in
   `localStorage`. `todo.dx` is the component, which touches no page;
   `page_wasi.dx` is what its commands call in one and `main`. It has
   no style sheet: TodoMVC's is another project's file, and the
   elements carry its class names for whoever adds one.

   Three things were added to `std/ui` for it. `ui.start(mount, state,
   first)` is `run` with a command to begin with. `ui.on_window(event,
   f)` is a command that sends `f()` each time the window has an
   event, which is how the list hears `hashchange`. And
   `Cmd.is_none()` tells a test that an update asked for nothing.
   Saving is a command, `ui.task(fn() => save(text))`, since it is the
   page's to do; the focus of the field being edited is one too,
   run after the render that makes the field.

   Tested natively by `todo_test.dx`, which `TestTodoExample` runs:
   each behaviour above through `update`, with the state and the HTML
   of the view checked, the list written and read back, and which
   messages ask to save. Tested in a headless Chromium by
   `TestTodoBrowser`: opened with `?arg=selftest`, a task of the page
   types, presses Enter and Escape, clicks, double-clicks, leaves a
   field and changes the address, checks the list shown, the count,
   the field that has the focus and what `localStorage` holds after
   each, and writes its verdict below the component. It is the first
   test of an event that does not rise, `blur`, which the mount's
   listener hears on its way down.
7. **The comparison.** The keyed operations of
   js-framework-benchmark (create 1,000 rows, replace them, update
   every tenth, select one, swap two, remove one, create 10,000,
   append 1,000, clear) as a page in deox and in the reference
   framework, timed in the headless browser CI has, with the size of
   each page's download. Its result goes in this page and the persona
   page; the step does not fail CI on a number, but its job keeps
   the timings as an artifact. The reference framework is a download,
   asked for when the step starts.

   *Done.* The reference is Preact, the user's choice, 10.19.3.
   `TestUIBench` (cmd/deox/ui_bench_test.go) builds
   cmd/deox/testdata/uibench, the benchmark's page written with
   `std/ui`, and serves beside it cmd/deox/testdata/uibench-preact, the
   same page written by hand against Preact's `h` and hooks, without
   JSX or a build, after the shape of js-framework-benchmark's keyed
   Preact page: one component, rows drawn in place with a key each, no
   memoisation. Preact's two minified files are kept with their
   licence under that page's `third_party/preact`, with where they
   came from and their hashes. One script, evaluated in each page over
   DevTools, clicks through the nine operations, each from the state
   it needs, and times it from the click to the animation frame after
   the document shows its result. The test fails when an operation
   never shows its result, and on no number; it logs the table, and
   writes it to the file `DEOX_UI_BENCH_OUT` names.

   The figures of one run, the median of ten of each operation, in a
   headless Chromium 153 on Linux 7.2 (an AMD Ryzen AI Max+ 395, 32
   threads, a machine that was building other things at the time):

   | Operation | std/ui, ms | Preact, ms | ratio |
   |---|---:|---:|---:|
   | create 1,000 rows | 155.6 | 48.3 | 3.2 |
   | replace 1,000 rows | 152.1 | 53.1 | 2.9 |
   | update every 10th row | 43.1 | 29.8 | 1.5 |
   | select a row | 51.6 | 34.6 | 1.5 |
   | swap two rows | 40.5 | 24.7 | 1.6 |
   | remove a row | 35.1 | 28.5 | 1.2 |
   | create 10,000 rows | 1151.2 | 474.0 | 2.4 |
   | append 1,000 rows | 143.5 | 57.4 | 2.5 |
   | clear 1,000 rows | 40.8 | 23.9 | 1.7 |

   The std/ui page was 576,837 bytes, 171,523 gzipped: the WebAssembly
   module, the host's JavaScript and the page. The Preact page is
   19,720 bytes, 8,180 gzipped. Since the module carries no debug
   information it was not built with, the std/ui page is 417,360
   bytes, 131,878 gzipped (bench/RESULTS.md, "a std/ui page: what its
   module carries").

   How to read them. A time includes the frames the script waits for,
   which is why no operation is under about 24 ms on either page, and
   std/ui renders at the next animation frame where Preact renders in
   the same turn, which is one frame of the difference on every line.
   The times moved by half between runs on that machine; the ratios
   moved less: std/ui took 2.4 to 3.2 times Preact's time where rows
   are made, and 1.2 to 1.7 times where a few change. Where rows are
   made the time was the calls: each element, attribute and text was a
   call from WebAssembly into JavaScript, one at a time, which step 9
   measured and replaced: rows are now made in 1.0 to 1.3 times
   Preact's time (step 9). The diff
   itself is not what costs: a thousand rows swapped, updated or
   cleared stay near the floor. The download was twenty times
   Preact's. It is fifteen times since: 119,815 bytes gzipped, after
   #1159 took out a `snprintf` that had linked the C library's printf
   into every page, and after #1177 made one instance of a generic
   function per type where each generic caller had its own
   (bench/RESULTS.md, "a page's size" and "a page after one instance
   per binding"; docs/web-page-size.md). It is not the runtime nor the
   standard library carried whatever the program uses, as this page
   first said: measured, the runtime and the C library are a tenth of
   the code, and nothing unreached is linked. Most of it is the
   program's and std/ui's own code, which Asyncify's instrumentation
   makes two thirds larger (bench/RESULTS.md).

   What this does not measure: it is not js-framework-benchmark's own
   harness, which times paints from a trace, so these numbers are not
   to be set beside its published tables; one browser, one machine;
   no memory figures; and the pages have no style sheet.
8. **The persona page.** `htdocs/personas.html`'s web persona gets a
   claim for components and loses "no components" from its "Not yet"
   line; this page's Status is set to built.

   *Done.* The web persona has a claim, "Components", with step 7's
   figures, and its "Not yet" says what they show: slower than a
   JavaScript framework at making rows, a download twenty times
   larger, no hydration, no local state for a child.
9. **The patch list** (#1102). The renderer writes a frame's changes
   as one list of operations in the program's memory, and one call
   into JavaScript applies it, where each element, attribute and text
   was a call of its own.

   Measured first, on `testdata/uibench` in Chromium: creating 1,000
   rows made 335,082 calls from WebAssembly into JavaScript, 335 a
   row, for about 25 DOM operations a row, most of them the
   bookkeeping of `js.Value` handles (124,023 releases, 33,002 array
   pushes, 22,001 strings). In Chrome's sampling profile the crossing
   was 55% of the time, the DOM's own work 4%, WebAssembly 9%, and
   style, layout and paint, which a JavaScript framework pays too,
   30%. Where a few rows change the crossing was 2%.

   The list (`std/ui/ui_wasi.dx` writes it, `ui_wasi.js` applies it,
   and its comment is the format): an operation's byte and its
   arguments, numbers in LEB128, strings as a length and UTF-8. A path
   is resolved when its operation is applied, against the document as
   the operations before it left it, which is diff.dx's order. A
   subtree is a stack program (open an element, an attribute, a text,
   close), whose result the next replace, insert or mount puts in
   place. Tags and attributes' names are numbered the first time they
   are written, up to 1,024 a run; past them a name is written out
   each time. Event handlers cross nothing: one listener on the mount
   for each event name, as before. A list past a megabyte is applied
   and begun again wherever it stands, a subtree's middle included:
   the applier keeps its stack for the mount between calls, and the
   operation that starts a run or a frame clears it, with the names.
   The applier makes nodes with `createElement`, `createElementNS`,
   `createTextNode` and `setAttribute` only: no HTML is parsed, so a
   text or a value holding markup stays text. It copies the list
   before it applies it, since what it does to the document may run a
   listener of the program's and grow its memory. `value`, `checked`,
   `disabled` and `selected` are set as properties with their
   attributes, as the per-call renderer did. `ui.html` shares the
   rules, not the writer: `written`, `in_svg` and `holds_svg`, and the
   order children are visited.

   *Done.* `TestUIOpsBrowser`, in the four browsers of `uiBrowsers`,
   holds the document after each frame to the HTML `ui.html` writes
   for the tree (both serialized by the browser), and the form
   properties to the tree's attributes, through a page that inserts,
   removes, moves and replaces, changes and drops attributes and
   texts, draws and drops an SVG subtree, puts markup in a text and in
   an attribute's value, and shows a frame of more than a megabyte,
   applied in parts from a subtree's middle; then a second component
   on the same mount, with other names in another order, is held to
   its own tree. The applier with attribute removal broken fails it.
   std/ui's tests also run under `-target wasi/wasm32` now: the
   per-call renderer's `set_attr` clashed with the diff tests' model.

   `TestUIBench` before (two runs) and after (three runs), seven
   repetitions each, on a machine whose load moved every figure by a
   third between runs: std/ui's time against Preact's, and std/ui's
   own median in ms.

   | Operation | ratio before | ratio after | ms before | ms after |
   |---|---:|---:|---:|---:|
   | create 1,000 rows | 2.4 to 3.9 | 1.0 to 1.8 | 283 to 344 | 69 to 92 |
   | replace 1,000 rows | 2.2 to 3.0 | 1.1 to 1.9 | 257 to 315 | 82 to 124 |
   | update every 10th row | 1.4 to 2.5 | 1.4 to 2.4 | 73 to 92 | 41 to 62 |
   | select a row | 1.4 to 1.6 | 1.5 to 2.8 | 50 to 52 | 52 |
   | swap two rows | 1.7 to 2.4 | 1.4 to 1.8 | 50 to 55 | 39 to 48 |
   | remove a row | 1.6 to 2.0 | 1.1 to 1.9 | 52 to 53 | 36 to 49 |
   | create 10,000 rows | 2.4 to 2.6 | 0.7 to 1.1 | 2,339 to 2,364 | 527 to 603 |
   | append 1,000 rows | 1.8 to 2.0 | 0.8 to 1.2 | 246 to 283 | 81 to 96 |
   | clear 1,000 rows | 1.5 to 1.6 | 1.4 to 1.6 | 43 to 46 | 41 to 42 |

   Where rows are made std/ui now takes about Preact's time, and
   making 10,000 less. Where a few change nothing moved: those
   operations are near the floor of a frame and the next, and std/ui
   renders at the next animation frame where Preact renders in the
   same turn, one frame on every line.

   Three more runs after the merge, on main, each run after the one
   before at a one-minute load under 15 (bench/RESULTS.md, "std/ui
   against Preact after the patch list"). Making rows took 1.0 to 1.3
   times Preact's time: 1.3 to create 1,000 rows, 1.0 to 1.1 to
   replace them, and 0.9 to 1.1 to create 10,000. Append was 1.1 and
   1.2, with one outlier run at 1.8. The operations that touch a row or
   two took 1.4 to 1.9 times. The page was 143,479 bytes gzipped in
   those runs, 10 KB of it a `snprintf` that #1141 had linked. Without
   it (#1159) the page was 132,768. With one instance of a generic
   function per type (#1177) it is 119,815, 14.6 times Preact's
   8,180. The applier itself made the module 4.3 KB smaller.

10. **Rendering in the turn** (#1102). After step 9, the operations
    that change a row or two still took 1.4 to 1.9 times Preact's time.
    Each was the same frame longer. The diff walking the whole list,
    the view rebuilt before it, the crossing and the applier all fit
    inside one frame, as Preact's work does. The extra frame was the
    loop's own wait: it waited for the next animation frame before
    rendering.

    Shown by taking the wait out and changing nothing else: select a
    row went from 52.0 ms to 34.9 against Preact's 34.5, and swap,
    remove and clear came within Preact's time. How `TestUIBench`
    times it explains why. The benchmark clicks and then looks for the
    result at each animation frame. Preact renders in a microtask after
    the click, so its result is there at the first frame. std/ui
    rendered in an animation-frame callback asked for after the
    benchmark's own, so it found nothing at that frame and waited for
    the next. A person's click pays the same frame: the page drew it
    one frame later than it could have.

    *Done.* The loop renders as soon as it has taken the messages
    waiting when it wakes, in the same turn of the page's event loop,
    when an animation frame has begun since its last render. When none
    has, it asks for a ring of its bell at the next frame and goes on
    taking messages, each through `update`, until the bell rings, and
    then renders once. A click is drawn in the frame Preact's would be.
    Messages from separate tasks faster than frames, a socket's, a
    timer's or a flood of the window's, are one render a frame, as
    waiting for every frame made them, and not one each.

    Rendering at once with no such check took a thousand messages
    posted to the window in 999 renders, one each. Waiting for the
    frame without taking messages meanwhile, as the loop did before,
    lost most of them: the listener drops what does not fit in the
    loop's queue of 256, and the page counted 257 or 513 of the
    thousand. `TestUIFloodBrowser` holds the flood to a render a frame
    and to every message counted. On this machine it was all thousand
    in one render and one frame.

    One case still lost messages: more than 256 events in one turn of
    the page, as a script that clicks a button in a loop dispatches
    them. Each click's listener runs before the loop can take from its
    queue, and what did not fit was dropped: a thousand clicks were
    counted as 256. A listener cannot wait, since the event has
    happened, so back-pressure has no place to go. Counting the drops
    would tell a program it lost a click without giving it back. So
    what does not fit waits beside the queue, in a list kept with the
    loop's bell that the loop takes, in order, once the queue is
    empty. Once something waits there, everything after it does too,
    so the order holds. The list holds what one turn of the page
    dispatched and no more, events that are in the page's memory
    already. Commands' tasks send and wait, and are never put aside. A
    long render drops nothing: the page's events wait in the browser's
    own queue until the program gives the page back.
    `TestUIBurstBrowser` clicks a thousand times in one turn and counts
    all of them; ten thousand were all counted too.

    That list cost the page 3.4 KB gzipped (#1209), and the listeners
    were the program's: every event entered WebAssembly only to be read
    and queued. So the listeners are now ui_wasi.js's (#1102). One does
    what must be done while the event is dispatched, exactly as the
    program's did: a followed link's and a handled form's
    `preventDefault`, the target's path from the mount, its value and
    the key. It queues a record of the event with the loop's bell, and
    rings it. The loop takes the records when it runs, merged with the
    commands' messages, which still come on the program's channel, by
    an order both take from one counter. So nothing is put aside, since
    no queue of the program's can fill, and no event enters
    WebAssembly before the loop takes it. The page is 111,149 bytes
    gzipped, from 123,514 with the list and 120,128 before it, built
    with clang 23.1.5. CI builds it with clang 20.1.2 and wasi-sdk 26's
    sysroot, and its page is 113,269 (bench/RESULTS.md, "a page's
    budget"). `TestUIOrderBrowser`
    dispatches a click, a window event, a popstate and a click in one
    turn, and holds them, and a command's message after them, to the
    order they came. `TestWebPageBudget` holds the page's size.
    `TestUIBench`, three runs each of main and of the change in turn,
    seven repetitions, at a one-minute load of 4 to 11
    (bench/RESULTS.md, "rendering in the turn"):

    | Operation | main, ratio | rendering in the turn, ratio | ms |
    |---|---:|---:|---:|
    | create 1,000 rows | 1.4 to 1.5 | 0.9 to 1.1 | 61.3 to 63.1, 42.1 to 47.3 |
    | update every 10th row | 1.1 to 1.2 | 0.6 to 0.9 | 36.3 to 38.3, 18.6 to 21.3 |
    | select a row | 1.5 | 1.0 | 51.1 to 51.8, 34.3 to 34.4 |
    | swap two rows | 1.7 to 2.0 | 1.1 to 1.2 | 44.6 to 46.6, 27.6 to 28.3 |
    | remove a row | 1.7 to 1.9 | 1.1 | 47.6 to 49.5, 28.8 to 31.2 |
    | clear 1,000 rows | 1.8 to 1.9 | 0.9 to 1.0 | 39.2 to 40.4, 21.9 to 23.1 |

    Every operation but creating 10,000 rows, where the frame is lost
    in half a second of work, is a frame shorter, 16 to 19 ms. std/ui
    now takes 0.6 to 1.2 times Preact's time on every line. What is
    left, 2 to 4 ms on swap and remove, is std/ui's own work: the view
    rebuilt and the thousand keyed rows diffed. Those runs rendered at
    once with no check of the frame. Three more of each, main and the
    loop as built, in turn, at a load that rose from 12.7 to 26.6,
    give the same ratios. Select a row was 1.0 against main's 1.5,
    swap two 0.8 to 1.3 against 1.7 to 2.0, clear 1.0 to 1.4 against
    1.5 to 1.9, and create 1,000 rows 1.0 to 1.3 against 1.1 to 2.3.
    The page is 313 bytes larger gzipped, 120,128 against 119,815
    after #1177, most of it the applier's script. examples/todo's
    module is 76 bytes larger, 141,107.

    Quiet runs of main as built, three of seven repetitions, each
    started at a one-minute load under 15 (14.7, 9.8, 6.5), put
    every operation at 0.8 to 1.2 times Preact's time: the loop as
    built keeps what the first version measured (bench/RESULTS.md,
    "std/ui against Preact, main as built").

## Decided

The user's answers to the questions this page first left open:

1. **The rendering model** is Elm's architecture with a keyed diff, as
   above, not signals or retained helpers.
2. **Markup** is plain functions of `std/ui`. A literal in the
   language, as JSX is, stays an open question.
3. **The package** is a new std package, `std/ui`, over `std/dom`.
4. **The server.** The same view renders to HTML natively, with
   `ui.html` from step 2 on. Hydration stays an open question.
5. **Effects** are commands returned by a `@noblock` update.
6. **The comparison** is TodoMVC and the keyed operations of
   js-framework-benchmark, against Preact or Leptos. The download that
   needs is asked for again when step 7 starts.

## Open questions

- **A markup literal.** Whether a large view earns a literal in the
  language over `std/ui`'s functions, at the price of a second grammar
  for the parser, the formatter, tools/frontend and the editors.
- **Hydration.** Whether the page takes over the HTML the server
  rendered, attaching its handlers to the elements already there,
  rather than rendering it again; and whether that is a step of this
  plan or a later one. docs/hydration.md sets out the choices (how the
  page gets the state, what a difference does, what the person did
  before the page took over); the user took its recommendation for
  each on 2026-12-13, and its steps are to be built.
- **The reference framework.** Preact, for the JavaScript most pages
  use, or Leptos, for another language compiled to WebAssembly.
- **Local state.** Whether a component may keep state its parent does
  not hold (a dropdown's open flag), and how, without shared mutable
  cells. docs/ui-local-state.md sets out three shapes and recommends
  a keyed store in `std/ui` that keeps the state in the parent's
  value; the choices are the user's.
- **Decided in step 2, for review.**
  - The `type` attribute's builder is `ui.input_type`, since `type` is
    a word of the language; `ui.label_for` is `for`'s.
  - `select`, `option` and `main` have no builder of their own, their
    names being the language's or a program's: `ui.el("select", ...)`.
  - A tag, an attribute's name or an event's that is not a plain name
    (a letter, then letters, digits, `-`, `_`, `:` and `.`) is a panic,
    as is a child given to an element that holds nothing, so that no
    name can carry markup into `html`.
  - `html` escapes the text of a `script` or a `style` element as any
    other, which a browser then does not run as written: a view that
    needs either gives it a `src` or an `href`.
  - A key is the text an f-string writes for it, so `keyed(7, ...)`
    and `keyed("7", ...)` are one key.
  - `on_enter(m)` is `on_key("Enter", m)`, a handler of `keydown` that
    sends only for that key.
  - A test cannot expect a panic, so the duplicate key's is tested
    through the function that finds the key and writes the message
    `el` panics with.
  - An empty list of attributes, `[]`, is inferred where the node's
    type is wanted: a `return`, an annotated `let`, an argument of
    another builder. `let n = ui.div([], [])` alone names no message
    type and is refused.
- **Decided in step 3, for review.**
  - A node of another kind (another element, or a text for an
    element) is not patched: it is removed and the new one made, and
    at the root replaced.
  - A child with a key matches only an old child with that key, and
    one without only an old child without, in order.
  - `Clear` empties an element in one patch when none of its children
    is kept, which is what clearing or replacing a table does.
  - A handler whose message or function changes for the same event is
    no patch; the runtime of step 4 finds an event's handler in the
    tree it last rendered.
  - Placing the children that move or are new searches the list of
    children for each, so a list where many move at once costs their
    number times its length: 999 moves among 1,000 rows take a
    fraction of a second natively. A tree of positions would make it
    n log n if step 7's timings ask for it.
- **Decided in step 4, for review.**
  - **A closure in an update.** The page's example was
    `ui.task(fn() => Loaded(r: web.get(url)))`, and the effects checker
    counted a closure's body as its function's, so a `@noblock` update
    could not write it. The user decided (2026-12-06) to keep `update`
    `@noblock` and to change the checker: since #918 a closure written
    as the argument of an `own fn` parameter is not counted against
    the function that wrote it, the example is accepted as written,
    and `ui.task_for`, which stood in for it, is removed.
  - `ui.stop()` ends the loop and `run` returns the state. A task that
    is still running then is left to end, and what it sends is
    dropped: the page's tasks are started as a promise's are, outside
    a scope, since a function value cannot be marked shareable for a
    task group.
  - The message type must be `shareable` and `copyable`: it crosses
    the queue, and a handler's message is sent each time its event
    comes.
  - An event that finds 256 others waiting is dropped, as `js.events`
    drops the oldest: the listener cannot wait.
  - Events are delegated to the mount, so a handler sees an event of
    anything inside its element, as a listener on it would; there is
    no way yet to stop an event from rising, or to read more of it
    than the target's value and the key.
  - `run` replaces what the mount held, and nothing else may change
    the mount's contents while it runs: a patch that does not find its
    node is a panic that says so.
- **Decided in step 7, for review.**
  - Preact's `dist/preact.min.js`, `hooks/dist/hooks.umd.js` and
    `LICENSE` are in the repository (the user's yes), so that the
    comparison runs in CI without the network.
  - The two pages draw their labels from word lists of their own, not
    js-framework-benchmark's, and I copied none of its code: the
    Preact page follows the shape of its keyed Preact page and says
    which commit.
  - What the figures point at, if the row-making times matter: fewer
    calls into the page for a subtree made whole (an element's HTML
    set once, or one call that builds a row), before any change to the
    diff. Step 9 did it with one call a frame, and no HTML.
- **Found by step 7's page, and fixed.** A page whose only task was
  `ui.run` stopped as soon as it was shown: the loop waited on a queue
  that the page's callbacks fill, and with no promise pending the
  program had nothing it could be seen to wait for. The pages of
  steps 4 to 6 each had a task of their own driving them, so their
  tests did not see it; examples/todo opened without `?arg=selftest`
  did stop. The loop now waits on a promise when its queue is empty,
  which the listeners and the commands resolve, and `TestUIBench`'s
  page, which has no other task, is the test.
- **Decided in step 6, for review.**
  - `ui.start(mount, state, first)` takes the first command; `ui.run`
    is `start` with none. An `init` method of `App` was the other
    way, and would have every component write one.
  - `ui.on_window(event, f)` hears the window for as long as the
    component runs: there is no command yet to stop hearing, and none
    for an event of the document or of an element outside the mount.
  - A message a command sends only to say it is done (`Saved`,
    `Focused`) is the price of commands that are functions returning
    a message: a command with no message would spare them.
  - examples/todo has no style sheet, and its test does not compare
    it with TodoMVC's own test suite, which is a download.
- **Desktop.** Whether the same `ui.Node` could drive deox-gtk's
  widgets, as Dioxus renders to more than the DOM.
