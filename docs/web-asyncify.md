# Asyncify where it is needed: a design sketch

Status: a sketch, not built, and not to be built as first written:
the proof it counted on does not hold (see "What the compiler already
knows"). The figures come from `examples/todo` built by `deox web`
(bench/RESULTS.md, "a std/ui page: what its module carries"), and from
Asyncify run by hand on the same link with the lists written below.

## Why

A page's module is two fifths Asyncify. `examples/todo` is 158,916
bytes gzipped (after #1122); the same link without Asyncify, optimised
the same way, is 92,400. Asyncify is what lets a task park in a page
(docs/web-event-loop.md): a task that parks unwinds its frames back to
the scheduler, saving each frame's locals, and is rewound when it runs
again. Every function that can be on the stack when a task parks must
be instrumented to save and restore itself; one that cannot be there
needs none of it, and pays for it today all the same.

## What Asyncify instruments today

`internal/wasmbuild` runs `wasm-opt --asyncify` with one import that
unwinds, `dx.park`, and a remove-list of the scheduler and the
entry points (`dx_wasm_schedule`, `dx_web_start`, `dx_web_resume`,
`dx_web_settle`, `main`, `_start`): they are below the tasks and never
unwound through. binaryen then instruments every function that can
reach the park, and it counts as one that can every function that
makes an indirect call, since it cannot know the target. In deox an
indirect call is everywhere: a closure, a method through an interface,
the drop or the clone of a value behind a method table, and the
cleanup handler a frame registers by address for a panic's unwinding.

Counted in the todo module after Asyncify (a function is instrumented
when it reads Asyncify's state):

| origin | instrumented | of |
|---|---:|---:|
| the program | 39 | 41 |
| std/ui | 34 | 34 |
| std/dom, other std | 27 | 27 |
| drops, clones, formatting (`dxh_`) | 35 | 40 |
| cleanup handlers (`dxfu_`) | 100 | 117 |
| the runtime | 42 | 65 |
| the C library | 16 | 94 |
| in all | 293 | 418 |

A drop that frees a string, a clone that copies a list, the cleanup
handler that drops a frame's locals: almost none of them park, and
each was instrumented because it reaches a call through a pointer.

## What the compiler already knows

Less than this sketch first said. The effects pass (docs/effects.md)
infers `@noblock`, "nothing reached parks the task", for every function
of a package, and records it in `Info.Effects`. It was taken here for
a proof that a function cannot park. It is not one:

- **It does not see a drop behind an interface value or in a
  closure's environment.** It follows the drops of a type's fields,
  variants, handles, arrays, tuples and channels (`dropsOf`, in
  `internal/checker/effects.go`), but not the value an interface holds
  nor what a closure captured; dropping one of those counts against
  `@noalloc` and `@realtime`, not `@noblock`. A function declared
  `@noblock` that drops an interface value, or lets a closure go, whose
  concrete drop waits (a `task.Group` inside, or a drop that sleeps)
  is accepted, and parks. Three small programs show it, with what they
  print: `noblock-drop-iface.dx`, `noblock-drop-closure.dx` and the
  control `noblock-drop-control.dx`, kept with the agents' repros and
  given to the effects pass's owners as a fault of its own.
- **The compiler's helpers make their indirect calls exactly there.**
  A generated drop calls the drops of what it holds directly, and goes
  through a pointer only for an interface value's method table and a
  closure's environment. std/ui's nodes hold their event handlers as
  closures, so most helpers of a page reach such a call.

So `Info.Effects` cannot be the list's proof for the functions that
matter, and the helpers' proof cannot come from it either.

## A proof on the linked module

A proof that does not depend on the effects pass is possible on the
linked module: an indirect call can only reach a function in the
module's table whose type is the call's, the table is not exported,
and nothing writes it while the program runs. A function can then park
when it calls the park, calls a function that can, or makes an
indirect call of a type some parking function in the table has.
`bench/wasmparks.py` computes it from the module's text form
(`wasm-dis`).

On the todo link it lists nothing: 299 functions can park by that
proof, against the 294 Asyncify instruments by its own. Every common
type of indirect call has a parking function in the table; the
drop's, one pointer and no result, has the drop of a task group's
state, which waits for its tasks. The proof is sound, and too coarse
to give anything.

## What a sound list would need

A proof per indirect call site, made by the compiler: for each call
through a method table, a closure or a closure's environment, the set
of functions the program can reach there (the method tables of that
interface emitted for the program, the closures of that function type,
the drops of those environments), and a function listed only when
every site's set is proved not to park. It is a design of its own, and
its risk is the completeness of the sets: a target the compiler did
not enumerate is a wrong entry, and a wrong entry is silent (below).
For about 15 KB of the todo module, it is not worth owning now.

The list's mechanics stay as measured: binaryen reads it from a file
(`--pass-arg=asyncify-removelist@@FILE`), with the same result as the
list written inline.

## What a wrong entry does

A listed function that a task parks under is not saved when the task
unwinds and is not restored when it is rewound. Built by hand on a
program whose `main` sleeps, with `main` wrongly listed, the program
did not print its result: it panicked later, in `dx_sb_reserve`, on
memory the rewind had left wrong. A wrong entry is a corruption that
shows up elsewhere, if at all.

binaryen's `asyncify-asserts` traps at the listed function instead
(the same program trapped in `dxe_main_f_main`), but it traps on a
correct list too: deox's scheduler is listed on purpose, below the
tasks, and the asserts take it for a function unwound through. It
cannot be turned on as it is.

Any list would need tests that fail closed: one that recomputes the
proof and finds every listed name in it, and programs that park under
a drop, under a closure and through an interface method, built with
the list, giving the output they give without it.

## Or a second module, with JSPI

Where a browser has JavaScript Promise Integration, a module needs no
Asyncify at all: a task's park is a suspension the engine makes, and
the module is the 92,400 bytes gzipped measured above. What it costs:

- **Two builds and two modules.** `deox web` links twice, with and
  without Asyncify, and the page fetches the one its browser runs:
  the build takes longer, and the site serves both.
- **A second way to wait in the host.** docs/web-event-loop.md chose
  one way, the page's event loop, for every browser, and
  `TestWeb` checks that `deox_host.js` names neither
  `WebAssembly.Suspending` nor `WebAssembly.promising`. A JSPI module
  brings that path back, with the scheduler's idle in it, and every
  test of a page then runs twice.
- **The browsers.** docs/web-event-loop.md notes that Safari, and with
  it every browser on iOS, has been without JSPI. Which browsers ship
  it is to be checked when this is built, not taken from this page.

It is a design of its own too, whose saving reaches only the visitors
whose browser has JSPI.

## Sizes

The todo module, gzipped:

| build | bytes |
|---|---:|
| today, after #1122 | 158,916 |
| with the sound proof on the linked module | 158,916: it lists nothing |
| with all 157 helpers listed, unsafely | 143,361 |
| without Asyncify (a JSPI module) | 92,400 |

The third row lists every helper, the ones whose drops can park
included: it is an upper bound on what helpers could give, not a
build anyone could ship.

## How it would be built

Not built. The steps first written here (count, prove each helper from
`Info.Effects`, write the list, measure) rested on the proof the
section above takes back. What is left of proposal 1 is one of two
designs, each its own: a per-site target analysis in the compiler
("What a sound list would need"), or a second module with JSPI. The
second is #1810 (`deox web` writes `app.jspi.wasm` beside `app.wasm`);
the first is not started. `@noblock` on std/ui's and std/dom's function types and
interface methods would help either; it is the syntax lane's to weigh.

## Open questions

- Whether a frame's cleanup handler is needed at all on a page where a
  panic ends the program: a question of the language's rules for
  panics, which would take the 65 KB of handlers' code with it.
- Whether binaryen's asserts can be told about a scheduler that is
  below the tasks on purpose, so that a test build could trap on a
  wrong entry where it is made.
