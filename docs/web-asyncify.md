# Asyncify where it is needed: a design sketch

Status: a sketch. Nothing of it is built; the figures come from
`examples/todo` built by `deox web` (bench/RESULTS.md, "a std/ui page:
what its module carries"), and from Asyncify run by hand on the same
link with the lists written below.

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
each was instrumented because it calls a drop through a pointer.

## What the compiler already knows

The effects pass (docs/effects.md) proves `@noblock`, "nothing reached
parks the task", for every function of a package, and records it in
`Info.Effects` whether the function asks for it or not. It is
conservative where it cannot see: a call through a function value
keeps nothing, unless the value is a parameter checked at each call or
a type parameter whose bound promises the effect; a call through an
interface keeps what the interface method declares; a function of
another package keeps what its declaration says, not what its body
does. So `Info.Effects` is a list of functions that are proved not to
park, and that is what a remove-list needs.

## The remove-list

The compiler writes the list beside the C it emits, and
`internal/wasmbuild` passes it to Asyncify as
`--pass-arg=asyncify-removelist@@FILE`: binaryen reads a list from a
file, and the result is the same as the list written inline (measured
on the todo module).

What goes on it:

1. **Every function that keeps `@noblock`**, by its C name: a function
   of the program or of a package, each instance of a generic one, and
   each closure, whose effects the pass infers as a function's.
2. **The compiler's helpers of a type whose drop cannot park**: its
   drop (`dxh_drop_T`), its clone, its formatting, and the cleanup
   handler of a frame whose locals are all of such types. A drop can
   park: `std/task`'s `Group` waits for its tasks when the last copy
   is dropped. So a helper is listed when every drop it can run, the
   type's own `drop()` and those of what it holds, keeps `@noblock`,
   and not because it is a helper.
3. **Nothing reached through a function value or an interface whose
   effects are not known.** A function that makes such a call stays
   instrumented, which is what Asyncify does today. To list it, the
   value's type has to promise the effect (a bound
   `fn(...) + noblock`, an interface method declared `@noblock`), and
   the checker then holds every value passed for it to that promise,
   as it does for the other effects.

Asyncify needs no list of callers: a function that is not listed
but whose calls all go to listed functions, and that makes no indirect
call, is found not to reach the park, and is left alone.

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

So a wrong entry is to be caught before it is written, and the tests
are what show it was not:

- **The list is a subset of what is proved.** A test of the compiler
  builds programs and the standard library's packages for a page and
  checks each listed name against `Info.Effects`: a function listed
  that does not keep `@noblock` fails it, whatever its origin.
- **Parking where it is allowed still works.** Programs that park
  under a drop (a `Group` dropped at the end of a block), under a
  closure called through a bounded parameter, and through an
  interface method, built for a page with the list and run under node
  and wasmtime, give the output they give without it.
- **Everything else as today.** `TestWeb`, the browser tests and the
  std tests run under node, with the list.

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

It is a larger change than the list, its saving reaches only some
visitors, and the list's saving reaches all of them. The list comes
first; a second module is worth reconsidering once the list is
measured.

## Expected sizes

The todo module, gzipped:

| build | bytes |
|---|---:|
| today, after #1122 | 158,916 |
| with the compiler's helpers listed (drops, clones, cleanup handlers: 157 functions) | 143,361 |
| with every function that keeps `@noblock` listed as well | not measured: between the two rows around it |
| without Asyncify (a JSPI module) | 92,400 |

The second row lists all 157 helpers, the ones whose drops can park
included, so it is the most the helpers can give: about 15.6 KB, a
quarter of what Asyncify costs. With it, 158 functions are instrumented
where 293 were. What the program's and std/ui's own functions give
depends on how many of them the pass proves: a view that builds nodes
and calls no closure parks nowhere, and a handler that fetches does.

## How it would be built

1. **Count.** A test, or `deox web -why-async`, that prints for a
   page each function Asyncify instruments and whether `Info.Effects`
   proves it does not park. It says what the list would take before
   anything is listed.
2. **The proof of a helper.** The compiler decides, per type, whether
   its drop, clone and formatting can park, from the effects of the
   `drop()` methods they run; and per frame, whether its cleanup
   handler can.
3. **The list.** cgen writes the names of the listed C functions
   beside the C; `internal/wasmbuild` passes the file to Asyncify. The
   test that every listed name is proved, and the parking programs
   above.
4. **Measure** the todo page and the std/ui benchmark page, and their
   speed with the benchmark of docs/components.md.
5. **`@noblock` on function types and interface methods where std/ui
   and std/dom can promise it**, so that their indirect calls stop
   counting as parks: the syntax lane's packages, done with it.
6. **Reconsider a JSPI module** with the sizes of step 4.

## Open questions

- Whether a frame's cleanup handler is needed at all on a page where a
  panic ends the program: a question of the language's rules for
  panics, which would take the 65 KB of handlers' code with it.
- Whether binaryen's asserts can be told about a scheduler that is
  below the tasks on purpose, so that a test build could trap on a
  wrong entry where it is made.
