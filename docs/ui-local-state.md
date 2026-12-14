# A child component's local state: a design sketch

Status: a sketch, with nothing built. It answers docs/components.md's
open question on local state with three shapes and a recommendation;
the choices at the end are the user's.

Issue: [#743](https://github.com/poolpOrg/deox/issues/743).

## Why

A `std/ui` page has one state: the outermost `ui.App`. A child
component's state is a field of its parent's, and its messages are
mapped into the parent's with `ui.map` (docs/components.md, step 5).
That is Elm's shape, and it is easy to own and to test. But some state
is the child's business alone, and the parent still has to hold it,
name a message for it and route that message:

- **examples/todo.** Editing a title is the row's business, yet `App`
  holds `editing: Option[int]` and `text: string`, and `Msg` has
  `Edit`, `EditText`, `Commit` and `Cancel` for it. A second inline
  editor on the page would need a second pair of fields.
- **A realistic nested page.** Take a table of 200 orders, each row
  with a status dropdown (open or closed), an expandable detail and a
  note being typed. Lifted, the page's state carries 600 fields that
  only their rows read. Each row's messages travel through two
  `ui.map`s and three `update`s. When a row is removed, the parent has
  to remember to drop its fields.

### What the document already keeps

Some local state needs no design, because the browser keeps it in the
element and `std/ui` keeps the element:

- the text being typed into an input, until the view gives the input
  another `value`;
- the focus, the selection, and the scroll position;
- an open `<details>`.

The diff keeps a keyed child's element when the child moves, so these
follow a keyed row on reorder. They go with the element when it is
removed. The view never sees them, so a program cannot test them or
restore them. That is fine for focus and scroll, and wrong for state
the program acts on.

## Three shapes

### A. Lifted, as today

The child's state is a field of the parent's; its view is mapped; the
parent's `update` calls the child's.

- **Code.** No change to `std/ui`.
- **The diff and the applier.** Unchanged.
- **Size.** Nothing added.
- **Keyed lists.** A row's state lives in the parent's collection
  under the row's id, so it follows the row through any reorder, and
  through a filter that hides the row. On removal it stays until the
  parent removes it: a forgotten `remove` is a leak, and a reused id
  inherits the old state.
- **Cost.** The wiring: a field, a message variant and an `update` arm
  for each kind of child, in every parent on the way down.

### A+. Lifted, with a keyed store from `std/ui`

The same shape. `std/ui` writes the wiring once, as a library: a type
`ui.Children[K, S, CM]` holds a child state for each key, beside a
view and an update for the child. `ui.each(children, keys, fn(k, s)
=> view)` renders the children for the keys given and maps their
messages into one parent message, `Child(key, msg)`. One parent
`update` arm hands that message to `children.update(key, msg)`, which
updates that child's state and returns its commands, mapped. The
store adds a child's state the first time its key is shown, from an
`init` it was given, and `children.keep(keys)` drops the states of
keys no longer in the parent's collection.

- **Code.** A generic type and three functions in `std/ui`, written in
  deox; nothing in the runtime.
- **The diff and the applier.** Unchanged. The tree is the same tree
  `ui.map` makes.
- **Size.** About 1 to 2 KB gzipped for each child type a page uses,
  the store's functions instantiated for it; nothing for a page with
  no store.
- **Keyed lists.** As in A: state follows the key through reorder and
  filtering. On removal it is dropped by `keep`, which the parent
  calls with its collection's keys, so it is never kept by forgetting.
  A row the filter hides keeps its state, since its key is still in
  the collection. That is what todo's editor needs.
- **Testing.** The child's state is still in the program's value, so
  `deox test` sees it, and the page's state can still be written to
  `localStorage` whole.
- **Cost.** A parent still names one message, `Child(key, msg)`, and
  one `update` arm for each store. The child's state is part of the
  parent's value, as in Elm.

### B. Owned by the runtime

A node kind, `ui.component(key, init, update, view)`, whose state the
runtime keeps. The parent's view describes the child, and the runtime
creates its state the first time the key appears at that place, keeps
it while it stays, and drops it when it leaves. The child's messages
go to its own `update` and never reach the parent, unless a function
passed in maps some of them up. This is React's `useState`, and the
shape of Elm's rejected "components".

- **Code.** The runtime keeps a table from (place, key) to the child's
  state, held by `own`, with an `update` called through `mut`. This
  needs no shared cells, but it does need a child whose types differ
  from the parent's to sit in a `Node[M]`. The child's state type and
  message type have to be hidden behind an interface value the
  runtime calls through, and its commands' messages routed back to
  that instance.
- **The diff.** A component node is a boundary. When its key and
  place match, it keeps its instance, and its subtree is re-rendered
  only when its own state changed or its inputs differ. That is also
  the memo shortcut a large list would want. A component node that
  did not match is created, one that is gone is dropped (its drop
  runs), and a moved keyed one moves with its state.
- **The applier.** Unchanged: it applies patches whatever made them.
- **Size.** The table, the boundary in the diff and the routing are
  estimated at 4 to 8 KB gzipped in every page that uses one,
  before each child type's own code.
- **Keyed lists.** State follows a keyed child through a reorder.
  Removing a child drops its state at once, and so does a filter that
  hides it: a todo being edited and filtered out of view loses its
  edit, as in React. An unkeyed stateful child is placed by position,
  so removing the second of three gives the second's state to the
  third, React's known trap, unless an unkeyed stateful child is
  refused.
- **Commands.** A command a child started may answer after the child
  was removed. Its message has to be dropped, which the runtime does
  by the instance's identity.
- **Testing.** The child's state is not in the program's value. A
  test has to run the runtime, or test the child alone, and the
  page's state can no longer be saved whole.

## Recommendation

**A+.** It answers the cost that A is known for, the wiring and the
forgotten removal. It leaves the model, the diff, the applier and the
runtime as they are, and every page that does not use it pays
nothing. It also keeps the one thing that makes `std/ui` easy to own
and to test: the whole state is one value the program holds. The
store would rewrite examples/todo's editor as the row's state. That is
the first test of it, together with a nested page of many stateful
rows (`TestUINestedBrowser`'s board, given a dropdown a row).

B is worth building only if a page shows that a child's state must not
be part of its parent's value. A third-party widget the parent should
not see into would be one such page. A subtree too large to re-render
on every message would be another, but that wants a memo node, which
is smaller than B and can be designed on its own. Neither has been
seen yet. The document's own state (focus, scroll, typing) needs
neither shape, and the chapter could say so.

## The choices

1. **The shape:** A+ (recommended), B, or A alone with the chapter
   showing the wiring.
2. **For A+, the state of a hidden child:** kept while its key is in
   the parent's collection, whether shown or not (recommended), or
   dropped when it leaves the view.
3. **For A+, the store's place:** in `std/ui` (recommended), or an
   example's code that a program copies.
4. **If B is ever built:** an unkeyed stateful child refused
   (recommended) or placed by position; and a removed child's late
   command messages dropped (recommended) or delivered to the parent.
