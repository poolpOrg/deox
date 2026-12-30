# A page's size: a design sketch

Status: a measurement; built from it: `deox web -jspi`, the folding of
functions alike, and a page without its name section. It starts from what is
already known: #1122, docs/web-asyncify.md with #1124 and its
correction #1126, and bench/RESULTS.md's entries of 2026-12-07. It says
where it agrees with them or differs. The options are ranked at the
end, and each would be a step of its own.

Issue: [#1102](https://github.com/poolpOrg/deox/issues/1102).

## What a page weighs now

On main at ad1382c6, after #1159. Each page was built with `deox web`,
and each of its files gzipped one by one, as `TestUIBench` counts
them:

| page | bytes | gzipped | its `app.wasm`, `gzip -9` |
|---|---:|---:|---:|
| cmd/deox/testdata/uibench (the benchmark's page) | 413,816 | 132,768 | 117,916 |
| examples/todo | 545,746 | 171,449 | 155,783 |
| Preact's benchmark page | 19,720 | 8,180 | |

The module is 89% of the uibench page. The rest is the host's script
(9,578 gzipped), std's scripts under `js/` (3,502: `ui_wasi.js`,
the applier, is 2,376 of them) and the page (834).

### Why it grew, and why it no longer has

From 134,165 at #1122 to 143,479 by #1148, the whole growth was one
`snprintf` that #1141 wrote into the wasm scheduler. It linked
wasi-libc's printf into every page: 20.6 KB of code and 10 KB
gzipped. #1159 took it out, and `TestWasmPageNoPrintf` fails when a
page links the C library's formatted I/O again. Of the other changes
of that span:
- the applier (#1135) made the module 4.3 KB smaller gzipped;
- the shared TextDecoder (#1129) made the host's script smaller;
- std/web's WebSocket and client (#1116, #1148) are not linked into a
  page that does not import them: no merge after #1141 changed the
  module.

bench/RESULTS.md, "a page's size", has the build at each merge.

## What the module is made of

The uibench module's code by origin, each function its own, read from
the name section (`bench/wasmsize.py`). The first pair of columns is
the module as shipped; the second is the same link optimised the same
way without Asyncify, which cannot run but is the ceiling of any
change to Asyncify.

| origin | functions | code bytes | without Asyncify |
|---|---:|---:|---:|
| std/ui, instantiated for the page's messages | 28 | 121,060 | 72,904 |
| the page's program, its closures included | 21 | 82,316 | 52,075 |
| cleanup handlers a frame registers for a panic (`dxfu_`) | 71 | 49,680 | 25,969 |
| the C library | 86 | 29,979 | 21,104 |
| drops, clones and hashes of each type (`dxh_`) | 38 | 28,910 | 18,409 |
| the runtime (`dx_`) | 60 | 21,173 | 12,480 |
| std/dom | 5 | 7,398 | 4,549 |
| std/js | 8 | 4,187 | 2,332 |
| other std (List) | 2 | 2,264 | 1,159 |
| in all | 319 | 346,967 | 210,981 |

This agrees with #1122's table of examples/todo. The program's and
std/ui's own code is most of it. The runtime and the C library are a
sixth, and nothing unreached is linked. Some of the largest functions:
- the page's `Bench.view`, 44,429 bytes, with std/ui's builders
  inlined into it;
- std/ui's `start`, instantiated for the page, 34,329;
- `diff_children`, 16,078;
- `launch`, 6,965, which is there twice, for `Msg` and for
  `Msg, Msg`.

### Asyncify

| uibench `app.wasm` | bytes | gzipped |
|---|---:|---:|
| as shipped | 370,498 | 117,916 |
| Asyncify, counting no indirect call as one that parks (unsound) | 242,062 | 73,169 |
| no Asyncify (cannot run) | 234,503 | 69,549 |

Asyncify is 48.4 KB of the module gzipped, 41%. #1122 found 66.5 KB
of todo's 158.9 KB; todo now gives 65.1 of 155.8. Of the 48.4 KB,
44.7 KB is there because binaryen counts every indirect call as one
that can park. That is what #1124's remove-list was for. #1126 found
that a sound list, proved on the linked module, lists nothing: a
drop's type has a parking function in the table (a task group's
state). Nothing measured here changes that finding: the gain is in
the indirect calls, and no sound list reaches them without a per-site
analysis.

### What helps: folding functions alike

The last pass, but under -g, also folds the functions whose code is
the same (binaryen's `--duplicate-function-elimination`, wasmbuild's
`finish`): a generic function's instances whose types do not change
its code, and the list helpers of types laid out alike. The uibench
page is about 1.1 KB smaller gzipped and examples/todo's module about
1.4 KB (bench/RESULTS.md); it costs about 50 ms of a 4-second build.
Optimising again after the fold was tried and gave more, 1.6 and
2.8 KB, but its inlining took the program's main into the runtime's
task, and a trace no longer named the program's functions.

What it does to a trace: one name is kept for the functions folded, so
a panic in a function whose code is another's is traced under either
name (TestWasmTraceFolded). Nothing else of a program can tell them
apart, since a function value cannot be compared, hashed or formatted.
A build with -g folds nothing, and its trace names the function that
ran. A wasm-opt without the pass builds the page unfolded.

### What does not help

- **`wasm-opt -Oz` in place of `-O2`** for the last pass: 117,546
  bytes gzipped, 370 bytes less. #1122's 10.7 KB was clang's `-Oz` for
  the C, a different change, whose speed cost is still unmeasured.
- **The names:** 6.0 KB gzipped (111,921 without them), up from
  #1122's 4.9. They were kept for wasmtime's traces (TestWasmTraceNames).
  *Built, as the user chose (2026-12-13):* a page `deox web` builds has
  no name section, and keeps it under `-names` or `-g`. The section is
  cut from the finished module (wasmbuild's `StripNames`), so the code
  is the code that had the names. Building without binaryen's `-g`
  instead changes its inlining, and on the LLVM backend the modules
  came out 1 to 3 KB larger. Measured on #1538's head, cutting the
  section alone, gzipped:

  | page | C | LLVM |
  |---|---:|---:|
  | uibench | 108,994 to 105,712 (-3,282) | 108,376 to 104,029 (-4,347) |
  | examples/todo's module | 131,972 to 127,690 (-4,282) | 125,353 to 119,696 (-5,657) |
  | uinested's module | 122,383 to 118,507 (-3,876) | 119,714 to 114,433 (-5,281) |

  What a page's author loses is a trace's names. On a page the runtime
  prints only the panic's message, no trace of its own; the names were
  for the engine's traces, a browser's developer tools and profiler, and
  wasmtime's. Without them a trace names each function by its index,
  `wasm-function[42]`. `deox web -names` keeps them in a page built as
  any other, and `deox web -g` keeps them with the rest of a debug
  build. A page of tests (`-test`) keeps them always. The tests that read
  a page's functions by name (TestWasmPageNoPrintf,
  TestUIChildTypeBudget, TestWasmTraceFolded) build with `-names`, and
  TestWasmTraceNames holds both kinds of page.
- **What is left of the C library's stdio:** `fwrite` and its write
  path are 3,917 bytes of code. `strtoull` is 3,754 bytes, which parses
  `DEOX_HASH_SEED` and `DEOX_SCHED`, which a page never has.
  `qsort` is 5,932 bytes, for a select's channel locks. Those are
  2 to 3 KB gzipped in all. *Done, and more than that:* two
  `fprintf(stderr, ...)` of a constant, which a compiler makes
  `fwrite`, linked the C library's streams and their exit into every
  page, and a panic's `fflush(stdout)` kept them. The runtime writes
  those messages through `dx_host_write`, flushes stdout through a weak
  `fflush`, which only the program's own C brings in, and sorts a
  select's channels by insertion (`dx_sort_chans`): about 5 KB gzipped
  off every page (bench/RESULTS.md). `TestWasmPageNoPrintf` fails when
  a page links the streams or `qsort` again.

## JSPI: a page without Asyncify

JavaScript Promise Integration lets a WebAssembly call wait on a
promise with no instrumentation: an import wrapped in
`WebAssembly.Suspending` suspends the module's stack, and an export
wrapped in `WebAssembly.promising` returns a promise. A page built for
it would be the "no Asyncify" row above, 48 KB lighter gzipped (the
module 41% smaller, the page about 36% smaller). The host's script
and the scheduler's park would change, and binaryen's `--jspi` pass
or the host's own wrappers would replace `--asyncify`.

Which browsers have it, from release notes and MDN's compatibility
data, checked on 2026-12-07, and the browsers of this machine run on
2026-12-09 (#1498): `TestWebJSPIBrowser` asks each WebDriver browser
whether it has `WebAssembly.Suspending` and `WebAssembly.promising`,
and holds it to running the -jspi pages if it does and refusing them if
not, saying which in its log.

| browser | JSPI |
|---|---|
| Chrome, Edge (Chromium) | since 137, May 2025. The headless Chromium 158 of this machine runs the -jspi pages; node 26 has it too. |
| Safari | 27.0. No 26.x has it. Not run here. |
| Firefox | Behind a preference before 153; on by default from 153, as Mozilla's plans and wasm-bindgen's guide say. Firefox 161.0.1, headless, runs the -jspi pages of examples/web and examples/todo here. |
| WebKitGTK | 2.54.4 runs them here. CI installs Ubuntu's `webkit2gtk-driver`, older, which the test finds without it and holds to the refusal. |

**So a page built only for JSPI would lose:**
- Safari before 27, which is every Safari released before this
  autumn's;
- Firefox before 153;
- an older WebKitGTK, CI's among them (2.54.4 has it).

`TestUIBrowser` and the others would then fail in two of the four
browsers they run (`uiBrowsers`). A size-first build that is JSPI-only
is possible today for Chromium alone.

**Two modules**, Asyncify's for the others and JSPI's where
`WebAssembly.Suspending` exists, picked by the host's script, is what
#1124 described. It costs two links and two waits in the host, which
docs/web-event-loop.md chose against. The JSPI module could not run
in two of CI's four browsers, so they would keep testing the
Asyncify module.

**Built: `deox web -jspi` (2026-12-09).** The second choice, a
JSPI-only flag, is built; the default stays Asyncify, so every page
keeps the reach it had. With the flag the build skips `--asyncify` and
the park's merge, and keeps `dx.park` as an import, which is how the
host's script knows the module (deox_host.js); the scheduler's tasks
are each a call of `dx_jspi_run` that the page makes through
`WebAssembly.promising`, and the page drives the scheduler through
`dx_jspi_pick` as it drives `dx_web_resume` (deox_tasks.c). A task's
stack is 256 KiB of linear memory, as before, with no Asyncify buffer
beside it. Measured on main at a2af88179, `app.wasm` with `gzip -9`:

| page | backend | Asyncify | -jspi |
|---|---|---|---|
| examples/web | c | 51,577 | 35,537 (-31%) |
| examples/web | llvm | 55,011 | 36,248 (-34%) |
| examples/todo | c | 137,387 | 82,288 (-40%) |
| examples/todo | llvm | 133,047 | 73,007 (-45%) |

A recursion too deep on a task ends as it does with Asyncify: in a
page, under node's stack, on the LLVM backend the prologue's check
panics with "stack overflow" (under wasmtime's smaller default both
backends reach the engine's limit first, SPEC §6.1); on the
C backend, whose recursion there keeps its frames in WebAssembly's
locals, the engine's own stack runs out first, and the host ends the
page as the same panic, with no cleanup (#1431, docs/chapters/web.md),
with or without the flag. `TestWebJSPI` runs pages both ways under
node. `TestWebPageBudget` holds the -jspi builds to budgets of their
own: the uibench page to 76,900 bytes gzipped and examples/todo's
module to 85,200 (76,057 and 83,694 in CI when set).

## What could go, largest first

1. **Asyncify, through JSPI: 48 KB gzipped of the module.** It is
   either two modules (the reach of every browser stays) or a
   JSPI-only flag for a page that can drop Safari before 27 and Firefox
   before 153. The choice is the user's, since it changes which
   browsers a page runs in. The work is the host's wait and the
   park, the build's second pass, and running the tests in each mode.
2. **std/ui's code and its instantiation: 121 KB of code, 35%.**
   *Measured and cut.* Most of the duplication was the compiler's,
   not std/ui's. A call made in a generic body was recorded with the
   caller's own type parameters beside the callee's, and both went
   into the instance's key. So every generic caller had an instance
   of its own:
   - `el` once for each element function (`div`, `td`, `a`, up to 14
     in examples/todo), each with its cleanup handler;
   - `launch` twice;
   - `start` keyed on its parameter twice.

   The instance now keys on the callee's own parameters alone
   (`TestInstanceOncePerBinding`). On the uibench module (gzipped):
   std/ui's code went from 121,060 bytes to 107,227 and the view's
   from 82,316 to 68,885, and the module from 117,916 bytes to 106,896.
   What std/ui's 107 KB is now, by role:
   - the run loop (`start`, `launch`, the listeners): 65 KB;
   - building (`el`, the element functions, the attributes and the
     key checks): 28 KB;
   - the diff: 28 KB;
   - the applier's encoder: 11 KB.

   `ui.html`'s renderer is not linked into a page.

   *What is left is not the run loop.* This item first said that
   writing `start` or the diff over a message's index, rather than
   generic in `M`, would save one copy per message type. Measured on
   a page with child components, there is no such copy. `ui.map`
   makes a child's tree one of its parent's before the run loop sees
   it, so `start`, `launch` and the diff are made once, for the page's
   own messages, however many components the page has. See "A child
   component's message type" below for what a component does cost.

3. **The cleanup handlers: 49.7 KB of code, 14%,** 26 KB of it
   without Asyncify. #1122 left it as a question of the panic rules:
   on a page a panic ends the program unless a task's scope catches
   it.

   *Measured and declined (2026-12-13), so that it is not measured
   again.* A build with no handler, every frame built as one that
   cannot panic is, was, gzipped, on #1538's head:

   | page | C | LLVM |
   |---|---:|---:|
   | uibench | -9,636 | -6,366 |
   | examples/todo's module | -13,750 | -8,389 |
   | uinested's module | -17,865 | -12,589 |

   TestUIBench, two rounds of five at a load of 27 to 40, could tell
   no difference in speed from the noise. The user chose to keep the
   handlers, by default and with no flag, for what they do at a panic:
   - No task's scope catches a panic, there or anywhere (SPEC §7.6),
     so no program that survives a panic today would stop surviving
     it. A scope cancels its children and waits for them while the
     panic passes; without handlers, it would not.
   - `onexit` statements and drops would no longer run at a panic.
     Whatever they do that outlives the module would be lost: a log
     line, a write to `localStorage`, a change to the document, a call
     into JavaScript. The message and the status would be the same.
   - A secret a drop or an `onexit` wipes would stay in the module's
     memory once the panic has ended it, which the page's JavaScript
     can still read while it holds the instance. Today that wipe runs
     on the LLVM backend, and on the C backend except at a stack
     overflow (#1431). A secret local is not wiped by a panic on either
     backend, with or without handlers (docs/secrets.md, "A panic on a
     page").

   `-DDX_PANIC_NO_CLEANUP` already skips running the handlers on a
   freestanding build, a page's included, but keeps their code: it
   saves nothing in size.
4. **The small things:** `strtoull` and the environment on a page, about
   1.5 KB gzipped. *Done for `strtoull`*: the runtime parses the two
   seeds by hand, as wasi-libc's `strtoull` did, and
   `TestWasmPageNoPrintf` fails when `__intscan` is linked again. The
   module went from 106,896 bytes gzipped to 105,263.
5. **The host's WASI functions.** *Done.* `deox_host.js` defines 38
   WASI functions, most of them the in-memory file system's, and a
   page's modules import 9: the arguments, the environment, the clock,
   `fd_write`, `proc_exit`, `random_get` and, for the Asyncify module,
   `poll_oneoff`. `deox web` now writes the host with only the functions
   its modules import (`cgen.WebHostOnly`, from each function's
   `// wasi NAME` mark), and refuses to write a page whose cut host
   lost one a module imports. What a page builds and how it runs do not
   change: the eight WASI functions the host has none of,
   `fd_allocate`, `fd_fdstat_set_rights`, `fd_renumber`, `proc_raise`,
   `sock_accept`, `sock_recv`, `sock_send` and `sock_shutdown`, are
   ENOSYS (52) at their call, with the cut host as with the whole one
   (`TestWebHostOnlyENOSYS`). `-g` and `-test` write the whole
   host. The uibench page went from 109,258 bytes gzipped to
   107,630 with `app.wasm`, and from 70,923 to 69,295 with
   `app.jspi.wasm`: 1,628 bytes less with either module, all of it the
   host's (CI, 2026-12-21: main's run 50731540044 at aad8198b3 against
   #1932's dispatched run 50734444808).
6. **std/ui's builders out of line.** *Measured and nothing to save
   (2026-12-21), so that it is not measured again.* An earlier estimate
   of about 1 KB gzipped assumed `el` was copied into each element
   function. On main at 53d4155cf it is not: a module built with
   `-names` has `el` as one function, which `div`, `td`, `a` and
   `span`, each a function of its own, call, and `el`'s checks are
   inlined into it once. The same pages built again (uibench and
   examples/todo, both module kinds, both backends, the worktree's
   std, a fresh cache) gave:
   - `@noinline` on `el`: modules identical to main's, byte for byte;
   - `el`, `attrs_refused`, `key_error` and `script_with_text`
     `@noinline`: from 67 bytes smaller to 264 larger, gzipped, as
     the helpers out of `el` only add calls.

   The breakdowns above dated 2026-12-07, whose page view had std/ui's
   builders inlined into it, describe the module as it was then.

After items 2 and 4, the uibench page is 119,815 bytes gzipped,
14.6 times Preact's (bench/RESULTS.md, "one instance per binding").
JSPI is now the largest item, and the only one that waits on a
decision. The benchmark has no child component. On a page that has
some, each component's message type adds about 10 to 15 KB gzipped,
as the next section measures.

## A child component's message type

On main at 4410780f9, cmd/deox/testdata/uinested: a board of teams,
each team a list of counters, each component with its own message
type, mapped into its parent's with `ui.map`. Its module is 396,095
bytes, 126,162 gzipped, with 372,205 bytes of code in 348 functions.
A function counts for a type when its name carries the type among its
type arguments:

| message type | functions | code bytes |
|---|---:|---:|
| `Msg`, the page's own (the run loop, the diff, the applier's encoder) | 58 | 135,527 |
| `TeamMsg`, a child | 30 | 47,400 |
| `CounterMsg`, a grandchild | 19 | 31,744 |

`TeamMsg` and `CounterMsg` both count the map from one to the other.
At the module's ratio, about a third, each child type is 10 to 15 KB
gzipped: more than Preact's whole page. A `CounterMsg` is made of:
- `map_node`, the walk that rebuilds the child's tree with its
  handlers lifted to the parent's messages, 9,428 bytes, plus its
  cleanup handler (2,541) and `map_attr`'s (1,218);
- `el`, 7,360, and each element function the child uses, 1,230 with
  a 744-byte handler;
- `List`'s clone, drop and iteration of `Node[CounterMsg]` and
  `Attr[CounterMsg]`, about 5 KB.

The tag, the attributes' names and values, the keys and the children
are the same for every message type. Only the handlers, which make
an `M` from an event, depend on it. A core of std/ui that is not
generic, with the handlers alone generic in `M`, and a `ui.map` that
composes the handlers rather than copying the tree, would leave a
child type its handlers and little else. `ui.map` would also stop
walking the child's whole tree at every render. That is the next
step (#1102). `TestUIChildTypeBudget` holds each child type's code to
its budget, so the step's gain is measured and a regression is seen.
The figures above are a recent clang's. CI's clang 20 and wasi-sdk 26
build them about three percent larger, 32,597 bytes for `CounterMsg`
and 48,475 for `TeamMsg`, and the budgets are CI's plus about one
percent: 32,900 and 49,000.

**A core with the handlers erased needs a language feature.** The
diff never reads a message: a handler is read from the tree by its
path when its event comes. So a tree whose handlers are boxed values
would serve every message type with one copy of std/ui. The run loop
would then recover the page's message from the box, a downcast from
an interface value, which `x as? T` now is (SPEC §3.1, #1360); std/ui
does not use it yet. With it, a child type would cost its handler constructors and
one lift, about 2 to 4 KB of code instead of 32 to 48. `ui.map` would
also be a node holding its function, not a walk of the child's tree
at every render. That is a decision of the language's.

**A trim without it was tried and not taken.** `el`'s checks (the
names, the void elements, a script's text, `attrs_refused` and the
keys) were made one non-generic function, reading the attributes and
children through two accessor closures, with `refused` still the one
function every attribute passes. On uinested each child type lost 8
to 11% of its code, counting the closures, and the module 1.8 KB
gzipped. But a page with no child type pays for the shared function
and the closures and saves nothing: uibench's module grew from
100,975 bytes gzipped to 102,419, and examples/todo's from 137,524 to
138,752. The rest of the trim (`map_node`'s lists) costs the same
closures for less.

What `TestUIChildTypeBudget` cannot see by name is code in closures. A
closure is named by its number, not by the instance it was written
in, so the test also holds the uinested module's whole code to a
budget. Its figure grew to 360,267 bytes with #2358 (#2396), which
measures a page's frames and splits one over half the stack's margin
into a checking wrapper and a body; the budget is 363,900
(bench/RESULTS.md, 2026-12-30).
