# Shared objects: a design sketch

Status: built but for 9c-3B, the `weak` keyword, which the user
holds (2026-12-28, main at 1177e4d98). Parts 1 to 8, 9's 9a, 9c-1,
9c-2 and 9c-3A, and 10, the prose, are built; 9b was not needed; 9c-3B
waits on the user's word ("keep weak for now, remove it later",
2026-12-20), and with it SPEC's status line and the tick of step 12.
The collector's open gaps are a cycle through a closure's captures
(#1995: its layout is in, #2136, and the collection is #2140); one
through a named tuple or named function type that holds a handle,
which is not collected either (found in values' review of #2140, and
fixed with it); and one through a generic holder (#2142) (see "How it
would be built"). Part 1 is built: `shared` is a keyword,
`shared T` and `shared x` were read as `ref mut T` and `ref mut x`
until 9c-2 refused the old spelling, a kernel's group memory is written
`group [N]T`, and std's names `shared` are renamed. Part 2 is built: a shared T, and a struct made of values and
shared T handles, is copied where it is taken as a value is, and its
last use is a move. Part 3 is built: what a match or a for binds
through a handle is a copy when it is a value. Part 4 needed nothing:
the collector frees cycles of shared T handles. Part 5 is built: the
recursive trees of std/peg, std/regex, std/frame and tools/frontend
are values. The user answered questions 1 to 5 on 2026-12-13 (see
"Decisions"); question 6 was step 11's, settled there. The page says
what the step is, what main had, what a `shared T` is and is not, the
migration with its numbers, the errors, the parts in order and the
prose that moves with them.

Issue: [#608](https://github.com/poolpOrg/deox/issues/608).

This is step 12 of #608, "`shared T`. Replaces `ref`, `ref mut` and
`weak`." The tracker decided it in two sentences: "`ref T`,
`ref mut T`, `weak T` and `weak mut T` become one mutable **`shared
T`** with today's `ref mut` exclusivity check; copying the handle is
implicit, it never crosses a task, and `weak` goes since the cycle
collector covers it." And for the GPU: "a kernel parameter `tile:
shared [N]T` becomes `tile: group [N]T`, since `shared` names the
handle."

SPEC §2.1, §2.3 and §2.4 and SYNTAX §10b already describe the result.
On 2026-12-07 the compiler, std and the tutorial's chapter 10 still
had the four handles, so the step was: build what SPEC says, move what
is written with the old handles, and refuse them. What is left on
2026-12-21: the `weak` keyword (9c-3B, the user's call) and the prose
(part 10).

## What main had

As it was on 2026-12-07, before the parts below; its counts are of
then. Read from internal/types, internal/checker and the runtime, and
counted in the tree on 2026-12-07 (comments left out).

- **Four handle types, two words to make one.** `ref x` moves `x` into
  a counted box and yields a `ref T`, which nothing can change; `ref
  mut x` yields a `ref mut T`, changed through any handle; `weak h`
  yields a `weak T` or a `weak mut T`, which does not keep the object
  alive and is read with `upgrade()`. In the compiler: `types.Ref`
  with a `Mut` flag, and `types.Weak`.
- **Copying a handle is written**: `h.copy()`. A handle is copyable
  and is not a value, so step 9e's refusal of `.copy()` left it alone.
- **A `ref T` crosses a task** when `T` is shareable; its count is
  then atomic. A `ref mut T` and a `weak` never cross.
- **Exclusivity is checked for `ref mut`**: a borrow kept through one
  handle counts itself in the object, and a change through another
  handle meanwhile panics ("exclusivity violation"). The checker
  removes the count where it can see that no other handle is reached
  (`Info.XlBorrow`, `XlHeld`, `XlExcl`). A `let` of a value read
  through a handle is a copy from the start (#895), and is not such a
  borrow.
- **Cycles of `ref mut` objects are collected**, per task, by trial
  deletion (SPEC §2.4). A `ref T` cannot form one: it is immutable.
- **A value type may contain itself** since step 9f, so a tree that is
  built and then read needs no handle. Most of today's `ref` predates
  that.
- **The GPU's group memory** is still written `tile: shared [N]T`
  (five places in std/gpu and std/tensor/device), read by the parser
  as a contextual word.
- **`shared` is an ordinary name today**, and a common one: about 80
  uses in std, most of them a variable holding a shared secret in
  std/crypto and std/net/quic.

How much is written with the handles (occurrences of the word, in
`.dx` files):

| Where | `ref` | `ref mut` | `weak` | `upgrade()` | files |
|---|---|---|---|---|---|
| std, outside tests | 125 | 25 | 0 | 0 | 25 |
| std's tests | 15 | 15 | 0 | 0 | 8 |
| examples | 23 | 11 | 6 | 2 | 6 |
| tools/frontend | 154 | 2 | 5 | 0 | 4 |
| bench | 52 | 11 | 0 | 0 | 2 |
| the tutorial's and the docs' programs | 11 | 11 | 5 | 2 | 4 |
| the checker's ok programs | 47 | 99 | 7 | 3 | 43 |
| the checker's err programs | 16 | 30 | 3 | 1 | 14 |
| the driver's and refeval's fixtures | 10 | 10 | 1 | 0 | 6 |

std by package, outside tests: std/peg 45 `ref`; std/crypto 48 `ref`
(12 files); std/database 6 `ref` and 16 `ref mut`; std/regex 10
`ref`; std/frame 5; std/gpu 5 `ref mut`; std/fft 4; std/ffi 4 `ref
mut`; std/ui 3; std/task 2; std/tensor 2. std writes no `weak`.

What std's 125 `ref` are for, read one by one:

- **A recursive type's field** (about 60): std/peg's and std/regex's
  syntax trees, std/frame's expressions. `Seq(items: List[ref Expr])`,
  `Group(inner: ref Node, index: int)`. Since 9f these are values.
- **A large value shared without copying its bytes** (about 48):
  std/crypto's key schedules, `hw: ref Keys?`, where `Keys` holds
  arrays of `Secret[u32]`. In one task or across tasks.
- **Values handed to tasks** (6): std/fft's and std/tensor's `ref
  Shared[T]{ plan: p, re: copied(re), ... }`, read by every task of a
  parallel loop.
- **A value or a closure held from two places in one task** (9):
  std/frame's column buffers, std/database/sql's column names,
  std/ui's `Lift`.
- **A resource reached from several owners, across tasks** (7):
  std/task's `Group{ st: ref GroupState }`, std/crypto/tls's
  `Context{ inner: ref Shared }`. These are the hard ones (question
  1). (std/database/sqlite's `Connection{ db: ref Db }` was counted
  here; it does not cross tasks: `Db` holds a raw `*mut sqlite3` and
  is not shareable, so the handle is shared by a connection and its
  statements within one task, and is a `shared Db` in part 7.)

And the 25 `ref mut`: std/database/sql's connection state and its
cache of prepared statements (16), std/gpu's device core (5),
std/ffi's `Handle[T]` (4). Each is one object changed from several
places in one task: what `shared T` is for.

## What a shared T is

SPEC §2.3 in full; here as the rules a reader of the code needs.

- **One type and one word.** `shared x` moves `x` into a new counted
  object and yields a `shared T`. The type is written `shared T`
  wherever a type is.
- **Every copy of the handle reaches the one object.** Fields and
  methods are reached through the handle directly, and any handle may
  change the object: `m.value = 2`, `&h.count` to a `mut` parameter, a
  method whose receiver is `mut`.
- **Copying the handle is implicit**, as a value's copy is: a `let`,
  an argument that the callee keeps, a field, an element, a return, a
  capture. It costs an increment, and the last use of a handle is a
  move, which costs nothing (the machinery of step 9c:
  `Info.ValueCopies` and `ValueMoves`). `.copy()` on a handle is
  refused, as it is on a value.
- **What is counted**: the object, once for each handle. The count is
  never atomic, since a handle never leaves its task. The object is
  dropped, and its destructor run, when its last handle is.
- **When a change is seen through another handle**: always, at once.
  That is what the object is for. What is read *out* of the object is
  another matter: a `let` of a value read through a handle is a copy
  from the start, so a later change does not reach it. The bindings of
  a `match` and a `for` through a handle are question 2.
- **Exclusivity.** What is borrowed through a handle and kept, and is
  not a value (a resource in a field, a place passed by `&`, the
  receiver of a `mut` method for the call), counts itself in the
  object until it ends. A change through another handle meanwhile
  panics. The checker removes the count where no other handle can be
  reached, as it does today for `ref mut`. Nothing here is new: it is
  `ref mut`'s rule, kept.
- **`T?` of a handle is one word**: `Option[shared T]` is the handle,
  null for `None`.
- **It stays in its task.** A `shared T`, and anything that holds one,
  is not shareable: it cannot be sent on a channel, captured by a
  task or passed to one. The error names the field that holds it.
- **Cycles are collected.** A back-pointer is an ordinary `shared T`.
  The per-task collector of SPEC §2.4 frees the cycle; a type that
  cannot reach itself through handles carries no cycle bit and is
  never traced.

  *Note, 2026-12-28:* not every cycle. One through a closure that the
  program hands to C or to the JavaScript host, or through a function
  value crossing a separately built library's interface, is outside
  the collector's graph and is not collected (SPEC §2.4); the program
  breaks it by hand. One through a generic type's field of its type
  parameter, when that is bound to a handle, an interface or a function
  type (`Slot[F]{ f: Option[F] }` holding a closure that captures the
  slot), is not collected yet either (#2142).

## What it is not

- **Not a value.** It has an identity, it is not compared with `==`
  (SPEC §11.6: a program that needs to tell two objects apart compares
  a field it gives each), and a change through one handle is seen by
  all. A struct that holds a `shared T` is not a value either: it is
  copied field by field, the handle with it, and the copies reach one
  object.
- **Not a read-only handle.** There is no handle through which the
  object cannot be changed. A function that must not change what it
  is given takes a `T`: a handle passed where a `T` is borrowed lends
  the object for the call.
- **Not a way across tasks.** Today's `ref T` was; see the migration
  and question 1.
- **Not a weak pointer.** Nothing observes an object without keeping
  it alive. A cache that must not keep its entries removes them when
  their owner says so, or holds keys into a `Map` (question 4).
- **Not needed for a tree.** A recursive value needs no handle (SPEC
  §11.7).

## What becomes of each use

| Today | Becomes |
|---|---|
| `ref T` as a recursive type's field | `T`: a recursive value, no handle |
| `ref T` to share a large value in one task | the value itself where it holds buffers (a copy is a count); `shared T` or a `List` where its bytes are large and inline (question 5) |
| `ref T` of values handed to tasks | the values, captured: a copy each, by count |
| `ref T` of a resource reached across tasks | question 1 |
| `ref mut T` | `shared T` |
| `weak T`, `weak mut T`, `upgrade()` | `shared T`, read directly; `Option[shared T]` where it may be absent |
| `h.copy()` | `h` |
| `own ref mut T` on a parameter | `shared T` |
| `tile: shared [N]T` in a kernel | `tile: group [N]T` |

## Effects

What docs/effects.md says of a handle today is carried over, with
two changes, marked:

- **`@noalloc`**: `shared x` allocates the object and is refused, as
  `ref x` is. The release of a handle may free the object, and for a
  type that can form a cycle may run the collector: refused, as today.
- **`@nopanic`**: a change through a handle whose exclusivity count
  the checker could not remove may panic, and is refused; where the
  checker removed the count it is not.
- **`@realtime`** (changed): an implicit copy of a handle moves a
  count that is never atomic, so unlike a value's copy it is allowed;
  the release is refused, as for `@noalloc`.
- **`@noblock`**: nothing of a handle parks. The destructor of the
  object is counted where the last handle may be dropped, as any drop
  is.
- **`shareable`** (changed): never, whatever `T` is. This is the one
  bound that gets stricter: `ref T` satisfied it.

## Errors

- `ref`, `ref mut`, `weak` in a type or an expression, after the
  migration: "ref mut T is written shared T (SPEC §2.3)", "weak is
  gone: hold a shared T, and the collector frees the cycle (SPEC
  §2.4)", each with the fix where it is mechanical. `ref T` has no
  mechanical fix and says the three things it may have meant: the
  value itself, a `shared T`, or what question 1 decides for a task.
- `.copy()` on a handle: "a shared Node is copied where it is taken:
  drop .copy()", the message of step 9e.
- `upgrade()`: "a shared T is read directly: drop .upgrade()".
- A handle sent, captured by a task or passed to one: today's message
  for `ref mut`, reworded: "cannot send a value of type Job to
  another task: its field cache is a shared Cache, which stays in the
  task that made it (SPEC §6.3)".
- The runtime's panic: "exclusivity violation: the object is modified
  through a shared handle while a borrow through another handle is
  live".
- `tile: shared [N]T` in a kernel: "a kernel's group memory is written
  group [N]T", with the fix.
- `shared` used as a name, if question 3 makes it a keyword: the
  parser's message for a keyword used as a name.

## How it would be built

Each part is a PR. Parts 1 to 4 only accept what was refused; 5 to 8
are migrations, announced before they are pushed where they pass 50
files; 9 refuses; 10 is the prose.

1. **The word.** `shared T` as a type and `shared x` as an expression
   are read as `ref mut T` and `ref mut x` (until 9c-2, which refuses
   the old spelling): two spellings of one type
   for the length of the migration, as `float` and `f64` were. A
   kernel's group memory is read as `group [N]T` and `shared [N]T` is
   refused there, with its five uses moved. If question 3 says
   keyword, the names `shared` in std (about 80) are renamed in this
   part. Tests: an ok program written with `shared` under both
   backends; the kernel tests; the formatter's and the parser's
   goldens.

   *Done.* #1562. The kernel's `shared [N]T` is refused by the
   checker, which knows a kernel; elsewhere it is a handle to an
   array. ecdh's, x25519's and x448's `shared` is `agree`, which
   `deox fix` writes for a call.
2. **Implicit handle copy.** A `shared T` taken where ownership is
   taken is a copy of the handle, and its last use a move, through
   the path a value takes in internal/checker/valuecopy.go; the
   backends copy a handle there as they do for `.copy()`. `deox
   explain` does not list it: it is not a buffer copy (a `let` of one
   is shown as `shares` since step 15). Tests: ok programs for each way a handle
   is kept (a let, a field, an element, a return, a capture, an
   argument kept), with a destructor that prints, so that one drop
   and no leak is what the output shows; both backends; the
   sanitizer run.

   *Done.* `types.IsCopiedWhereTaken` is a value or a type made of
   values and shared T handles; `consume`, a box, a capture, a return
   and the inference of modes take it (a handle parameter is no longer
   inferred own). A struct that holds a handle is copied field by
   field, the handle with it. `deox explain` and `@realtime` leave a
   bare handle's copy out. internal/cgen/testdata/sharedcopy.dx, both
   backends and ASan/UBSan; testdata/err/sharedcopy.dx (a ref T still
   moves until part 6).
3. **What is bound through a handle**, as question 2 decides. Tests:
   an ok program whose `match` and `for` through a handle change the
   object in their bodies, an err or a panic program for what stays
   refused, and the runtime's exclusivity tests kept.

   *Done.* A `match`, an `if let` or a `while let` whose subject is a
   value read through a shared T, and a `for` over a List, a Map, a Set
   or an array read through one, work on a copy: the bindings own
   their parts of it and the loop walks it as it was, so the body may
   change the object through any handle (`copyThroughHandle`,
   `ForCopies`). A match on the handle itself copies the object
   (`Info.DerefCopies`). A resource stays a counted borrow, and a
   change through another handle while one is bound traps.
   internal/cgen/testdata/sharedbind.dx and sharedbindxl.dx, both
   backends and ASan/UBSan.
4. **The collector for back-pointers.** Nothing to build if today's
   collector takes them, which is to verify: a parent and child that
   point at each other, a ring, an observer list, each with a
   destructor that prints, dropped and collected once, and
   `runtime.collect_cycles()` at a known point. The tutorial's folder
   tree is the first of them.

   *Done.* Nothing to build: the per-task collector frees cycles of
   shared T handles. internal/cgen/testdata/sharedcycles.dx has a parent
   and child that point at each other (the tutorial's folder tree with
   `parent: Option[shared Folder]` and no `weak`), a ring of three, and
   a subject whose observers point back at it, each with a destructor
   that prints: eight boxes alive before `runtime.collect_cycles()`,
   none after, and each destructor run once, on both backends and
   under ASan/UBSan with leak checks.
5. **The recursive types** lose their handles: std/peg (45), std/regex
   (10), std/frame's expressions, their tests, tools/frontend's syntax
   tree (154), bench/lisp and bench/binarytrees where the benchmark is
   not about handles. These become values, which is a change of cost
   to measure: bench/binarytrees and the front end's own timings
   before and after, in the PR. Waits for question 5 on what is done
   with the ones whose sharing was the point.

   *Done.* #1579. std/peg's, std/regex's and std/frame's expression
   trees and tools/frontend's syntax tree are values; std/frame's
   column buffer, shared by a column's views, stays a handle, and so do
   bench/lisp and bench/binarytrees/deox, whose subject is counted
   boxes. The user accepted the front end's cost (choice A, all
   values, 2026-12-13). Cycles in user mode, `perf stat -r 5`, before
   (7325d48cc) and after (43da6c919), on a quiet machine: the front
   end parsing the tree's 2,095 files 2,257,240,151 to 2,432,393,685
   (+7.8%), parsing and formatting them 5,001,383,745 to 5,444,071,621
   (+8.9%), each within 0.3% over the repeats; bench/binarytrees at
   depth 16 within 0.7%, its instructions identical: 390,166,284 to
   389,477,742 with counted boxes (-0.2%, spread 0.7% and 0.5%) and
   1,643,888,182 to 1,655,361,649 as values (+0.7%, spread 0.5% and
   0.3%). Of the front end's cost, what remains is a value handed
   to a function that keeps it (a copy, since a value parameter is
   never own) and the allocation and count of each node; v = wrap(v)
   moves (the checker's selfAssignMove).
6. **Across tasks**, as question 1 decides: std/task's group state,
   std/crypto/tls's context, and
   the six `ref` of values in std/fft and std/tensor, which become
   captured values whatever the answer. Tests: each package's own,
   and the race tests of std/task.

   *Done.* `sync.Frozen[T]`, a value made once and read by any task
   (#1591); std/task's group state a `sync.Frozen`, and fft's and
   tensor's tasks handed values (#1606); tls's context (#1611).
7. **`ref mut` and `weak` become `shared`**, by a rewriter: std (25
   and 15 in tests), the examples, the programs of the docs and the
   test programs (about 140 in the checker's). `weak h` becomes `h`,
   `w.upgrade()` becomes `Some(w)` where the code matches on it and is
   then simplified by hand (examples 6, docs 5, tests 10). What is
   left of `ref T` after parts 5 and 6 is decided one by one.

   *Done.* #1641, `ref mut` written `shared` and lru's back links
   shared; examples/gtk's handles, with deox-gtk pinned, #1877.
8. **`.copy()` on a handle goes**, by the checker-driven rewriter of
   step 9d, which knows a handle from a `sync` handle and from a type
   parameter. std has 420 `.copy()` left today; how many are on a
   handle is its first output.

   *Done.* #1685: `.copy()` on a shared handle goes, and a variable
   that changes copies one.
9. **The refusal**, under decision 6: the immutable `ref T` stays.
   9c-1: the messages that named `ref mut` (the runtime's panic, the
   checker's, the effects') say `shared`. 9c-2: `ref mut`, `weak` and
   `upgrade()` are errors, each with the edit `deox fix` makes, and
   the programs that wrote them are rewritten by it. 9c-3:
   `types.Weak` goes, with what the runtime keeps for a weak handle,
   the two backends' paths for it, the debugger scripts' printers and
   reflection's kinds. `types.Ref` keeps its `Mut` flag, which is
   `shared T`. Tests: an err program for each refused spelling, and
   the fix's own; the whole suite.

   *Done, but for 9c-3B.* 9a, #1690: what was left of `ref T` moves to
   `sync.Frozen` or a value. 9b, #1696, the test programs' `ref` made
   `shared`, was closed unmerged on 2026-12-14 under decision 6: the
   immutable `ref T` stays, so the rewrite was not needed, and the
   test programs' `weak` and `upgrade()` sites moved in 9c-2 with the
   fix. 9c-1, #1806: the messages say `shared`. 9c-2, #1881: `ref
   mut`, `weak` and `upgrade()` refused, with `deox fix`. 9c-3 was
   split: 9c-3A, #1893, `types.Weak` and the box header's weak count
   go; 9c-3B, removing the `weak` keyword from the parser, which
   9c-2's refusal and its fix still read, is the user's call.
10. **The prose**, with part 9: see below. Tick step 12.

   *Done*, but for the tick. The tutorial's chapter 10 is rewritten
   ("Handles: ref and shared", its file name kept); the passing `ref
   mut` of the design pages and SYNTAX's keyword note are `shared`
   (#1972); htdocs/security.html, the from-* pages and the reference
   say `shared T` is built (#1974). SPEC's status line (§0, line 62)
   says what main does, and changes only when 9c-3B lands, as does the
   tick of step 12.

## The prose that moves with it

Named by the tracker:

- **The tutorial's chapter 10**, "Handles: ref, ref mut and weak",
  docs/tutorial/10-handles.md and its program code/10_handles.dx. It
  becomes "Shared objects". Its expression tree becomes a plain
  recursive enum and moves to the chapter on enums, where it shows
  that no handle is needed; the folder tree stays, with `parent:
  shared Folder?` and no `weak`; "When to reach for one" loses its
  three cases for one, and its last paragraph, "A `ref` to shareable
  data may cross tasks", becomes what question 1 decides.
  docs/tutorial/README.md's table of chapters, chapter 3's list of
  types and chapter 4's line follow.
- **SYNTAX §10b**, which already reads as the design: it gains its
  implementation status while the parts land and loses it at the
  end. SYNTAX §21 loses the question if one is listed.

And what else names today's handles: 98 lines in 32 files of prose.

- SPEC: the eight lines that say `ref`, `ref mut` or `weak` as what
  the implementation has (§9's `ffi.Handle`, "a `ref mut T` until
  #608 step 12"; §10's "Until #608 steps 10 and 12 the backend, as
  the checker, has ... the `ref`, `ref mut` and `weak` handles"), and
  §6.3 if question 1 adds anything.
- docs/reference.md (7 lines) and docs/agent-reference.md: the
  handles' section, rewritten.
- docs/from-rust.md, docs/from-go.md, docs/from-c.md: "Rc, Arc and
  Weak", "a pointer", each mapped to the three kinds.
- docs/effects.md, docs/scopes.md, docs/arenas.md, docs/gui.md,
  docs/reflection.md, docs/debugging.md and the other design pages
  that show a `ref mut` in passing: the word, and their programs.
- docs/chapters/kernels.md and docs/core-and-chapters.md: `group
  [N]T`.
- docs/borrowed-results.md: its section 5 and question 2, answered
  here by question 6.

## What it waits for, and what waits for it

- **Step 10** (inferred modes) first: `own ref mut T` on a parameter
  goes with `own`, and a handle parameter's mode is a value's, not a
  resource's.
- **Step 11** (borrowed results) beside it: a method called through a
  handle returns something that points into the object, which the
  checker follows on a path of its own (`throughMut`). Part 3 here
  and step 11's section 1 touch the same code and should not be in
  flight together.
- **Step 14** (inferred bounds): `copyable` covers a handle, so a
  bare `T` instantiated with a `shared T` is copied implicitly once
  its first part lands; part 2 here makes the handle's own copy
  agree with it.
- **Step 15** (`deox explain`): a `let` of a handle taken from
  another name is shown as `shares`, the two names reaching one
  object (built, #1638); the handle's copy itself, a count, is still
  not listed as a copy.

## Alternatives not taken

- **Keep `weak`.** The tracker decided against: the collector covers
  the cycle, and std writes none.
- **Make the handle a value**, compared by identity and sent across
  tasks with an atomic count. Then two tasks change one object, and
  every access needs a lock or a proof.

## Decisions

The user's answers, 2026-12-13, to the questions below:

1. **Across tasks**: a library type, `sync.Frozen[T]`: an immutable,
   atomically counted box, read without a lock (question 1's (b),
   under that name). Part 6 builds it and moves std/task's and
   std/crypto/tls's `ref T` to it (sqlite's does not cross tasks:
   part 7).
2. **Bindings through a handle copy**, as a `let` does (a): part 3.
3. **`shared` is a keyword** (a). std's names `shared` are renamed in
   part 1; the method and function `shared` of std/crypto/ecdh,
   std/crypto/x25519 and std/crypto/x448 is renamed `agree`, which
   `deox fix` writes for a call.
4. **Nothing is said for `weak`** besides the collector (a).
5. **std/crypto's key schedules are plain values** (a), wiped where
   they move as #1509 wipes a moved secret. Their PR is its own, with
   the timings and the sanitizer runs.

The user's decision of 2026-12-14 (scope.md), on what part 9 refuses:

6. **The immutable `ref T` stays** beside `shared T`: an immutable,
   counted handle, never part of a cycle, with no exclusivity to keep
   and shareable when its `T` is. It had been listed under the
   alternatives not taken. Only `ref mut`, the mutable handle's old
   spelling, and `weak` are refused (part 9c-2), each with the edit
   `deox fix` makes: `ref mut T` and `ref mut x` become `shared T` and
   `shared x`; `weak mut T` becomes `shared T` and `weak T` becomes
   `ref T`; `weak x` becomes `x` (`x.copy()` for a `ref`); and
   `w.upgrade()` becomes `Some(w)`, where a branch for `None` no
   longer runs.

   *Note, 2026-12-21:* "never part of a cycle" holds only for a `ref
   T` whose `T` holds no `shared` handle. One whose `T` holds one can
   be on a cycle closed by that handle (`shared Node` a, `ref Holder{
   node: a }` h, `a.back = Some(h)`), which the collector did not see
   and leaked until #1978's fix; it now collects it. SPEC §2.3 and
   SYNTAX §10b say it exactly. A cycle whose boxes are all tuples was
   not collected either until #1981's fix, nor one closed by moving
   an object's last handle into it until #1992's, nor one through a
   closure's captures until #1995's.
7. **A former weak link keeps its object alive.** The cycle it closes
   is freed by the collector, when its candidates pass the threshold,
   at `runtime.collect_cycles()`, or when the task ends; the `drop` of
   an object in it runs then, not when its last outside handle goes
   (testdata/backlinkdrop.dx shows both). Where a `drop` lets go of
   something at a time that matters, a file or a lock, the program
   breaks the cycle by hand, setting the back link to `None`, or calls
   `runtime.collect_cycles()` there. In the tree when the refusal
   landed, no program in std or the examples wrote `weak`; the checker
   fixtures and the tutorial that did were rewritten by the fix.

## Open questions

For the user, as one list. Each has a recommendation. Answered: see
"Decisions" above.

1. **What replaces a `ref T` that crosses tasks and is not a value?**
   Seven uses in std: `task.Group`'s state, sqlite's `Db` behind a
   `Connection`, TLS's `Context`. Each is a resource, or holds
   `sync` handles, reached from several owners in several tasks and
   never changed after it is made. `shared T` stays in its task.
   (a, recommended) Nothing new in the language: a struct made only
   of `sync` handles and values is passed as it is (`task.Group`), and
   a resource reached from several tasks goes in a `sync.Mutex[T]`,
   which crosses already; a read pays a lock that is never contended.
   To measure on sqlite and TLS before deciding it is too slow.
   (b) A library type for it, `sync.Shared[T]`: an immutable,
   atomically counted box, read without a lock. One more type in
   std, none in the language.
   (c) Keep `ref T` for this alone.
2. **Do the bindings of a `match` and a `for` through a handle copy,
   as a `let` does?** The tracker lists it as open. (a, recommended)
   Yes for values: `match n.state { Open(name) => ... }` binds `name`
   as a copy and `for x in n.items` walks the list as it was when the
   loop began, which is the rule both already have away from a handle
   (9c, 9c2). The body may then change `n` through any handle, and
   nothing traps. What stays counted is what is not a value. (b) They
   stay counted borrows, as today: cheaper by an increment, and a
   change in the body through another handle panics.
3. **Is `shared` a keyword?** (a, recommended) Yes, as `ref` is: the
   expression `shared x` then reads one way, and about 80 names in
   std, most of them a shared secret, are renamed (`secret`, `agreed`)
   in part 1. (b) A contextual word, as `from` and `borrow` are: no
   rename, and `shared (x)`, `shared [1, 2]` and `shared -x` each read
   two ways, which the parser would settle by a rule nobody guesses.
4. **Is anything said for what `weak` did besides breaking cycles**,
   an observer that must not keep its subject alive? (a, recommended)
   No: the tracker removed `weak`, std has none, and the examples'
   six are back-pointers. The tutorial says how such a cache is
   written (remove on close, or a `Map` of keys). (b) A library type
   later, if a program needs it.
5. **A large value shared to save its bytes**, std/crypto's key
   schedules (48 `ref`): a struct of fixed arrays is copied as bits,
   a few hundred bytes for an AES key schedule. (a, recommended) Let
   them be values and measure: a cipher is made once and its methods
   borrow it, so the copy is paid where a cipher is copied, which is
   rare. If a benchmark of std/crypto/tls says otherwise, the
   schedule goes in a `List`, whose buffer is counted. (b) The
   compiler keeps a large struct in a counted buffer by itself, as it
   does a recursive field (9f): no source change, and a rule for
   "large" to choose and document.
6. **Step 11's question 2, lending a resource a function holds**
   (`tar.Writer[W].sink()`, about fifteen in std). With `shared T` in
   the language: (a, recommended) a plain resource is not lent as a
   result: the accessor lends it to a function for a call
   (`with_sink(f)`) or gives it up (`into_sink()`); a resource that
   must be reached from two places is held as a `shared T`, and the
   accessor returns the handle, which is a copy. That is step 11's
   (a) with (c). (b) Inferred lending, step 11's (b), which needs no
   handle and keeps a borrow in a result.
