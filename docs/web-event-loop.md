# WebAssembly without JSPI: a design sketch

Status: built (issue #83): steps 1 to 4 are done; since #467 CI loads
the page in WebKitGTK and Safari too (docs/js.md). It finds out whether a deox program can
run in a page that has no JavaScript Promise Integration (JSPI),
sleeping and fetching without freezing it, and what that costs.

Issue: [#83](https://github.com/poolpOrg/deox/issues/83).

## Why

`deox web` (docs/freestanding.md, WebAssembly step 4) writes a module,
`deox_host.js` and a page. Two things there wait on the page: a sleep
with nothing else to run, which is WASI's `poll_oneoff`, and a fetch,
`std/web`'s import `deox_web.fetch`. Both are imports that JSPI
suspends: `WebAssembly.Suspending` on the import, `_start` wrapped in
`WebAssembly.promising`. Where JSPI is missing a sleep spins in a loop,
holding the page for as long as it sleeps, and a fetch returns ENOTSUP.

The browsers that lack JSPI are not a corner. Safari has been the one
without it, and every browser on iOS is Safari's engine, so a deox
page on an iPhone cannot fetch; nor can older releases of the others, or the
web views that embed an older engine. The persona page says so: "Not
yet a fit if you need ... a browser without JSPI."

What is already true narrows the work. Tasks do not switch through
JSPI. They switch through binaryen's Asyncify (step 3 there): a task
that parks unwinds its frames back to the scheduler, `dx_wasm_schedule`
in `runtime/deox_tasks.c`, and is rewound when it runs again. The
scheduler is the only code below the tasks; it is not instrumented and
keeps its state (the run queue, the sleepers) in globals. JSPI is used
for exactly two waits, and in both the module waits as a whole.

## How others do it

- **Emscripten** offers both. `-sASYNCIFY` instruments the program and
  unwinds the whole stack to JavaScript when an async import is
  called, rewinding it when the promise settles; `-sJSPI` (once
  `ASYNCIFY=2`) uses the engine's stack switching instead. The program
  picks one when it is built, and Emscripten documents Asyncify's cost
  as up to half again in code size and some speed.
- **Go** (`GOOS=js GOARCH=wasm`) switches goroutines with its own
  unwinding, much as Asyncify does. When every goroutine is blocked,
  `run` returns to JavaScript; a timer or a promise that settles calls
  the module's `resume` export, which runs the scheduler again
  (`wasm_exec.js`). The event loop is the page's, and the module is a
  callback of it. No JSPI, in any browser.
- **Rust** (wasm-bindgen-futures) needs no stack switching: an `async`
  function is a state machine, and awaiting a `JsFuture` returns to
  the executor, which the promise wakes. That depends on async in the
  language; deox's tasks have stacks of their own, so it does not
  carry over.
- **Pyodide** uses JSPI where it is for calling async JavaScript from
  synchronous Python, and where it is not, that call is refused.
- **A Web Worker** can block where a page cannot: `Atomics.wait` sleeps
  it, and the page answers a fetch through shared memory. That needs
  `SharedArrayBuffer`, which a page has only when it is served
  cross-origin isolated (COOP and COEP headers), a demand on whoever
  hosts it.

Go's is the shape that fits: deox already has a scheduler that
everything parks to, so it can hand the waiting to the page, as Go's
does, without unwinding anything more than it does now.

## The idea

**The page's event loop is the program's idle.** In a page the
scheduler never sleeps. When nothing is ready to run, it returns to
the host, saying how long until the first sleeper's deadline, or that
it waits on the page alone. The host sets a timer for the deadline, or
waits for the fetch that is in flight, and calls the module again; the
scheduler wakes what is due and runs on. Between two calls the module
is not on the stack at all, so the page is free: it draws, takes
clicks, and settles promises.

Nothing has to be saved to return. Everything above the scheduler is a
task, parked with its frames in its own Asyncify buffer; everything
below it is the entry that called it. So a page enters the module
through two exports the runtime adds, beside `_start`:

- `dx_web_start()` does what `_start` does (the constructors, the
  arguments, `main`'s set-up of the hash keys and the main task) with
  the scheduler told it is in a page, and returns from the scheduler's
  first idle.
- `dx_web_resume()` runs the scheduler again from where it returned.

Each returns the same: the program has ended, with its status; or it
waits until a deadline; or it waits for the page. The status ends the
run as `proc_exit` does now. Under wasmtime nothing changes: `_start`
runs `main`, the scheduler is not told it is in a page, and it sleeps
in `poll_oneoff` as today. The same module runs in both, as now.

**A fetch parks the task, not the module.** The import
`deox_web.fetch` starts the request and returns at once with a number
for it. The task parks on that number. When the promise settles the
host keeps the status and the body, calls the export
`dx_web_settle(number, length)`, which readies the task, and resumes
the scheduler; the task then copies the body out with `deox_web.take`,
as it does now. Two tasks may each have a fetch in flight; today the
module waits whole on the first.

**Every program that waits is a program with a scheduler.** A program
with no tasks links today without the scheduler and without Asyncify,
and its sleep is a plain `poll_oneoff`. For a page, that sleep has
nothing to return to. `deox web` links the first module plain, as the
build does now; if that module imports `poll_oneoff` or anything of
`deox_web`, it links the scheduler and Asyncify instead, and the
program's `main` is a task like any other. A program that neither
sleeps nor fetches stays as small as it is. `deox build -target
wasi/wasm32` does not change: wasmtime blocks in `poll_oneoff`, which
is right there.

**JSPI is no longer used.** With the scheduler returning to the page,
JSPI would carry nothing the event loop does not: tasks already switch
through Asyncify, and the waits become the scheduler's. One host path
for every browser is one path to test. The cost moves to the programs
that wait and have no tasks: they gain Asyncify, half again in code
size (`pipe`'s figure, docs/freestanding.md), where JSPI gave them the
wait for nothing. That cost was wanted (Decided, below), and measured
in step 3 it is an eighth.

## What stays the same

- A computation that does not park still holds the page while it runs,
  with or without JSPI: nothing preempts a task. A program that
  computes for long in a page wants a Worker, which is the open question
  below.
- A deadlock is still a panic. In a page the scheduler returns to wait
  for the page only when a fetch is in flight; when every task waits on
  another and there is neither a sleeper nor a fetch, nothing can wake
  one, as now. Since #2064 a way in from JavaScript counts as one too,
  as an export does for C (SPEC §11.16): while a `js.Func` is live or
  the program exports a function to JavaScript, the page waits for a
  call that may wake a task. A real deadlock in such a page shows
  nothing and waits for good, as a hosted program with a way in for C
  does. A panic whose cleanup waits is still reported, with the panic's
  message.
- `std/web`'s API does not change: `get`, `post`, `request`, a status
  and a whole body. (It has since become an HTTP client shaped as
  std/net/http's, with any method, headers and a cancel:
  docs/web-client.md.)

## Errors

None new. This is the runtime and the host; the checker sees nothing
different. A host of its own that calls `_start`, as `deox_host.js`
does today, still runs the program, its scheduler sleeping in
`poll_oneoff` as under wasmtime; but no fetch can settle there, so the
runtime refuses one with ENOTSUP unless the module was entered through
`dx_web_start`, the error `std/web` reports today without JSPI.

*Since step 3* the host has one error of its own: a module that asks it
to sleep (`poll_oneoff` with a time to wait), which a module built by
`deox build` without tasks does, stops with "the program sleeps, and a
page cannot block: build it with deox web, which links the scheduler,
whose waits are the page's". A wait of no time is answered.

## Alternatives not taken

- **Asyncify to the bottom**, as Emscripten does: unwind the scheduler
  and `main` to JavaScript too. The scheduler would have to be
  instrumented while it is also what a task's unwind ends in, and the
  two unwinds would share Asyncify's one state. Returning from the
  scheduler does the same with nothing to unwind.
- **Keep JSPI where it is, the event loop elsewhere.** Two ways to
  wait in the same host, each tested only in the browsers that pick it.
  It saves Asyncify for the programs that wait and have no tasks; it
  was decided against (Decided, below).
- **A restricted mode with no waiting**: refuse sleep and fetch when
  building for a page. That is what a page without JSPI has today, in
  effect, and it leaves out the one thing `std/web` is for.
- **A Worker by default.** It needs cross-origin isolation for a
  blocking sleep and fetch, so it would move the demand from the
  browser to the server, and it gives the program no access to the page
  (the DOM is the main thread's). It may be an option later, not the
  default.

## Interplay with the JS FFI (#67)

#67 sketches imports, exports and promises between a module and the
page's JavaScript. This sketch gives it one mechanism to build on: an
import that returns a promise is a park, like the fetch here (start
it, park the task on its number, settle it from the host), with no
JSPI. And since in a page the module is off the stack between two
calls, a JavaScript callback may call an export of the program while
the program waits, which a module suspended by JSPI cannot take safely.
What such a call may do (run to the end, or spawn a task) is #67's to
decide. The two are coordinated on the issues, not by editing each
other's sketch.

## How it would be built

Each step is one pull request, and each runs the web tests under node
twice: as now, and with `WebAssembly.Suspending` and
`WebAssembly.promising` deleted before the host is imported, which is
a page without JSPI as far as the host can tell.

1. **The scheduler returns to the page.** `dx_web_start` and
   `dx_web_resume` in `deox_wasi.c` and `deox_tasks.c` (exported, with
   `__wasm_call_ctors`), the scheduler's idle returned when it is in a
   page, and `deox_host.js` driving it from timers instead of awaiting
   `_start`. Fetch is untouched. Test: `TestWeb`'s program that sleeps
   in tasks prints the same under node with and without JSPI, and a
   page timer ticks while it sleeps (the page is free); `TestWasmTasks`
   is unchanged under wasmtime.

   *Done.* `dx_wasm_schedule` returns -1 when the main task ends and,
   in a page, the nanoseconds to its first sleeper's deadline where it
   would have slept. `deox_wasi.c` exports `dx_web_start`, which reads
   the arguments through WASI, does what `main` does before the
   program and runs the scheduler, and `dx_web_resume`, which runs it
   again; both exit through `exit` when the program ends, so a page
   sees the status as `proc_exit` gives it, and both are on Asyncify's
   list of what it leaves alone. Neither needs `__wasm_call_ctors`:
   the link has no constructors, so wasm-ld wraps no export. The host
   enters a module that exports `dx_web_start` through it and drives
   it with `setTimeout`; with JSPI the two calls are still wrapped in
   `promising`, so that a fetch suspends them as before. The module
   still runs from `_start` under wasmtime. `TestWeb/nojspi` runs a
   program whose tasks sleep under node as is and with
   `WebAssembly.Suspending` and `promising` deleted, and fails if the
   page's 5 ms timer never ticked. Building it found that the
   freestanding header lacked task scopes' `dx_task_closure`, which
   the scheduler's host defines and every wasi build compiles, so no
   program built for wasi since task scopes came; that header has it
   now.
2. **A fetch parks its task.** `deox_web.fetch` returns a number, and
   `dx_web_settle` readies the task; a program that fetches links the
   scheduler. Test: `TestWeb`'s program that fetches, without JSPI; two
   tasks that fetch from a server that answers only once both requests
   have arrived both finish, which a module waiting whole cannot do.

   *Done.* `deox_web.fetch` starts the request and returns a number for
   it at once, under JSPI or not; the task parks on that number, on a
   list the scheduler counts as waiting on the page. The host keeps the
   response's status and body under the number and queues its
   settling; between two runs of the scheduler, off the module's stack,
   it calls `dx_web_settle(number, length)` (a negative errno for what
   the page refused), which readies the task, and resumes. The task
   then copies the body out with `deox_web.take(number, buffer)`, which
   gives the status. With nothing ready and no sleeper, but a fetch in
   flight, `dx_web_resume` returns -1, to wait on the page alone, where
   it was a deadlock; the host waits for a settling or the deadline,
   whichever comes first. Only the host built with the scheduler defines
   the fetch, so a program that fetches fails the plain link and is
   linked with the scheduler and Asyncify, and is entered through
   `dx_web_start`; entered through `_start`, a fetch is ENOTSUP, as
   the Errors section says. `TestWeb/page` now runs with and without
   JSPI, and `TestWeb/parks` runs two tasks whose fetches the server
   answers only once both are in, both ways.

   *Since #1116* the fetch is no longer an import of its own: std/web
   calls the page's `fetch` through `extern "js"` and waits on its
   promise as std/js waits on any (docs/web-client.md), numbered and
   settled through `dx_web_settle` as above. `deox_web.fetch`,
   `deox_web.take` and the runtime's `dx_rt_web_fetch` are gone, and a
   program that fetches fails the plain link because the host built
   without the scheduler does not define std/js's wait.
3. **Programs that wait and have no tasks.** `deox web` links the
   scheduler when the plain module imports `poll_oneoff` or
   `deox_web`; the JSPI path and the spinning sleep leave the host, and
   `run`'s result loses `jspi`. Test: a program with no tasks that
   sleeps and fetches, without JSPI, and the module's size with and
   without the scheduler written down here. (Depends on open
   question 1.)

   *Done.* JSPI is gone from the host: no `Suspending`, no `promising`,
   no spinning sleep, and `run`'s result has no `jspi`; the page
   `deox web` writes no longer says what a browser without it cannot
   do. For a page (`wasmbuild.Options.Page`, set by `deox web` alone)
   a plain module that imports `poll_oneoff` is linked again with the
   scheduler and Asyncify, and its `main` is the main task; one that
   fetches already was, since step 2. `deox build -target wasi/wasm32`
   links as before, and wasmtime still blocks in `poll_oneoff`. The
   host refuses a sleep it would have to block for (Errors, above).
   `TestWeb/plain` runs a program with no tasks that sleeps and then
   fetches, with and without JSPI, and the same program that only
   sleeps, built by `deox build`, which the host refuses. A program
   that only sleeps is 27,797 bytes with the scheduler and 24,753
   without (`-O2`, wasi-libc of the Homebrew wasi-sysroot), an eighth
   more rather than the half again `pipe`'s figure suggested: a small
   program's Asyncify instruments little beyond the path to the park.
4. **A browser without JSPI.** The page `deox web` writes, run in a
   browser that has none, by a test that skips and says so where that
   browser is missing. Test: the programs of steps 1 to 3 print in that
   browser what they print under node. (Depends on open question 2.)

   *Done.* The browser is node with JSPI hidden (Decided, below).
   Every program `TestWeb` runs, `diff`'s selftest and the two that call
   the page's JavaScript included, now runs both with JSPI and with
   `WebAssembly.Suspending` and `promising` deleted before the host is
   imported, and a test fails where the two print differently; those of
   steps 1 to 3 already did. `TestWeb` also fails if the `deox_host.js`
   it writes names either, which would be a second way to wait for a
   browser that has them. The help for `deox web` and the persona page
   say what is true now: a sleep and a fetch return to the page's event
   loop, whether or not the browser has JSPI. The page `deox web` writes is
   checked in Safari by hand, as Chrome is; what to check is on #83.

SPEC.md §8.5's sentence on `wasi/wasm32` and docs/freestanding.md's
step 4 change with the steps that make them wrong.

## Decided

Settled on the issue:

- **JSPI is dropped entirely** (open question 1): one way to wait, in
  every browser. Programs that sleep or fetch and have no tasks pay for
  Asyncify (an eighth more, measured in step 3); programs with tasks
  paid it already, and programs that do neither do not.
- **Step 4's test is node with JSPI hidden** (open question 2), as
  every step already runs it, and the page in Safari is checked by
  hand, as Chrome is. No browser driver comes into CI.

## Open questions

1. **A Worker mode**, for programs that compute for long in a page: a
   separate flag, later, or never. Not needed for this issue.
