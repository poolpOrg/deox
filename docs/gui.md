# Desktop GUIs: a design sketch

Status: built. Every step of "How it would be built" is done, and its
*Done* paragraph says what was built and how it is tested. The page
starts with how to write a GTK program; the rest is the sketch it was
built from, kept as the record of what was chosen and why. It was
written to find out what a desktop program with windows, buttons and
text fields needs from deox, which of it belongs in the language,
the runtime and the driver, and which in a library outside std, and
to pick the first toolkit to bind.

Issue: [#85](https://github.com/poolpOrg/deox/issues/85).

## Writing a GTK program

GTK 4 comes as a module of its own,
[github.com/poolpOrg/deox-gtk](https://github.com/poolpOrg/deox-gtk),
which a program requires in its `deox.mod`:

```
module example.com/counter
require github.com/poolpOrg/deox-gtk https://github.com/poolpOrg/deox-gtk.git v0.1.0
```

`deox get .` fetches it and pins it in `deox.lock`. Building needs
GTK 4's headers and pkg-config (`apt install libgtk-4-dev`,
`brew install gtk4`): the module says `link "pkg-config:gtk4"`, and
the driver asks pkg-config for the rest.

```
import "github.com/poolpOrg/deox-gtk/gtk"

struct Clicks {
    n: int
}

fn main() {
    let clicks = shared Clicks{ n: 0 }
    discard gtk.app("org.example.Counter", fn(a: gtk.App) {
        let w = a.window("counter")
        let col = gtk.vbox(6)
        let count = gtk.label("0 clicks")
        let plus = gtk.button("+")
        col.append(count.widget())
        col.append(plus.widget())
        w.set_child(col.widget())
        let n = clicks.copy()
        plus.on_click(fn() {
            n.n += 1
            count.set_text(f"{n.n} clicks")
        })
        w.present()
    })
}
```

What to know:

- **The main thread.** GTK is not thread-safe, and on macOS the
  window system answers only the process's first thread. `gtk.app`
  runs the application there, through `runtime.main_thread`, and
  returns when its last window is closed. Every other function of the
  module panics on any other thread, and the message says so.
- **Signals are closures.** `on_click` keeps its closure in an
  `ffi.Handle` for as long as the button lives. GTK's destroy notify
  releases it.
- **Work that waits goes to a task.** A click handler runs inside
  GTK's loop and must not park. To fetch a URL, it spawns a task. The
  task posts its answer to a `gtk.Mailbox`, made on the main thread,
  and GTK's loop hands each post to the mailbox's closure there,
  through `g_idle_add`.
- **Below the module** is the header itself:
  `import c "gtk/gtk.h"` binds all of GTK 4 (step 5), for what the
  safe layer does not cover yet, inside `unsafe`.
- **A Windows program** is built with `deox build -gui`, so that it
  opens no console.

[`examples/gtk/`](../examples/gtk) is a counter and a text field whose
URL a task fetches. `examples/gtk selftest` drives it: it clicks, then
fetches from a server in the same process, and prints what the labels
then read. CI runs that under Xvfb.

## Why

The website lists desktop GUIs among the things deox does not
cover. Nothing stops a program from calling a toolkit through the FFI
(SPEC §9): `import "gtk/gtk.h"` reads the header, and a top-level
function with C's types is a callback. Three things stop it from
working:

- **The main thread.** Cocoa refuses to make a window anywhere but on
  the process's first thread, and AppKit asserts on it. GTK and Win32
  are less strict, but a toolkit's objects belong to the thread that
  made them, and its event loop must run there. A deox task runs
  on whichever worker takes it from a queue and may be on another after
  any park or long foreign call (SPEC §6.2: "What a task may assume
  about threads"), and the main task is pushed to the global queue like
  any other (`dx_run`), so no task can promise a toolkit a thread, let
  alone the first one.
- **Finding the library.** `link "z"` becomes `-lz`, and a header is
  looked for where the C compiler finds `#include <zlib.h>`. GTK's
  headers are under `/usr/include/gtk-4.0` and need GLib's beside them,
  which only `pkg-config --cflags gtk4` says; Cocoa is a framework,
  `-framework Cocoa`, which `link` cannot spell.
- **A program with no console.** On Windows a program linked as it is
  now opens a console window beside its own.

And one thing makes it awkward: every toolkit hands a callback a `void
*user_data` and nothing else, while a callback here is a top-level
function. The binding needs a way to get from that pointer back to a
deox value it owns.

## How others do it

- **Go** has no GUI in its library. Programs bind a toolkit through
  cgo (gotk4 for GTK, the Fyne and Gio toolkits draw their own widgets
  over OpenGL), or a webview (Wails). Every one of them calls
  `runtime.LockOSThread()` in an `init` function, which pins the main
  goroutine to the thread it started on, the first one: the rule is
  enforced by convention, and a program that forgets it crashes on
  macOS only.
- **Rust** has no runtime between a program and its threads, so `main`
  is on the first thread. Its options are bindings (gtk-rs, objc2 for
  AppKit, windows-rs), toolkits of its own that draw everything (egui,
  iced, Slint), and Tauri's webview. winit, under most of them, panics
  when its event loop is made off the main thread.
- **Swift** has `@MainActor`: a type or function marked so runs on the
  main thread, and the compiler inserts the hop.
- **Python** binds Tk (in its library), Qt or GTK; its interpreter's
  main thread is the process's.
- **Zig, Odin, C** programs bind a C toolkit directly, or an immediate
  mode library, Dear ImGui (through cimgui), Nuklear or microui, over
  a window and a GPU context from GLFW or SDL.

Three shapes, then:

1. **Bind a native toolkit**: GTK 4 (C), AppKit (Objective-C, through
   its C runtime), Win32 (C). Native widgets, accessibility, input
   methods, text that renders as the system's. One platform each,
   except GTK, which runs on the three but looks native on one.
2. **A webview**: the window is the system's web engine (WKWebView,
   WebKitGTK, WebView2), the interface is HTML, and the program talks
   to it through strings. Tauri and Wails do this; the `webview/webview`
   library wraps the three engines in a C API of twenty functions.
3. **A toolkit of one's own**, drawing every widget: Fyne, Gio, egui,
   Slint, Flutter. The look is the same everywhere and the work is
   enormous: text shaping, input methods, accessibility, clipboard,
   drag and drop, scaling. Immediate-mode libraries (Dear ImGui) are
   the cheap end of this, good for tools and games, without
   accessibility or input methods.

## The decision

**No GUI in std, and no toolkit of deox's own.** A toolkit is
larger than the compiler and is not what the compiler or the runtime
needs (SPEC §1, non-goals); a deox toolkit that draws its own
widgets would be years of work behind Fyne and egui, and would not have
accessibility. What deox owes a GUI program is what no library can
add: a thread that is the first thread, linking a library that
pkg-config or a framework describes, and a program without a console.
Those are the first four steps, and they serve #80 (games: SDL and
raylib want the main thread on macOS too) as much as this.

**The first binding is GTK 4, as a module outside std,** for three
reasons:

- It is C. `import "gtk/gtk.h"` reads it, and what `deox bind` gets
  wrong on a header of that size (GObject's casts are macros,
  `g_signal_connect` is a macro over `g_signal_connect_data`, property
  setters are variadic) is worth finding for every C library, not only
  this one. A webview library is C++ inside, which the driver cannot
  build, and AppKit is Objective-C, whose `objc_msgSend` must be called
  through a typed pointer per signature.
- It is a real toolkit: accessibility, input methods, high-DPI, text
  editing, on all three systems.
- It runs where CI runs, Linux, under Xvfb, so the sample app is
  tested, not only built.

The cost is the look on macOS and Windows, and an install there (`brew
install gtk4`, MSYS2). A webview binding is the likely second module,
for programs that want the system's look on all three with one
interface; it is an open question below, and nothing in the first four
steps depends on which comes first.

## The main thread

```
import "runtime"

fn main() {
    // Anything before: on any worker.
    runtime.main_thread(fn() {
        // On the process's first thread, until this returns.
        unsafe { gtk.gtk_init() }
        ...
        app.run()                  // the event loop, one long foreign call
    })
}
```

- **`runtime.main_thread(f)`** runs `f` on the process's first thread
  and returns when `f` does; `runtime.main_thread_get(f)` returns what
  `f` returns, as `with_stack_get` does. The task is the caller's: `f`
  borrows the caller's locals, and a panic in it is the task's.
  Between the call and its return the task runs on the first thread
  and nowhere else: it may park (a channel, a sleep, a lock), and when
  it is woken it is run there again. Every foreign call it makes is on
  that thread, whose stack is the one the system gave the process.
- **The first thread is not a worker.** `dx_run` starts its workers
  on threads of their own and keeps the first one for this: it waits
  until a task asks for it, runs that task until `main_thread` returns,
  and waits again. A program that never calls `main_thread` has a
  thread that sleeps, which costs a stack's address space and nothing
  else. Nothing else runs on it, so the task is never kept waiting by
  another, and no worker is lost while the event loop runs; the
  scheduler's monitor has nothing to take from it, since it holds no
  queues.
- **One task at a time.** A second task that calls `main_thread` while
  another holds the thread waits for it, as for a lock. A call inside
  `f` (or anywhere on the task while it holds the thread) runs its
  function at once.
- **`runtime.is_main_thread()`** is true while the task holds it: what
  a binding's safe wrapper checks before touching the toolkit, to
  panic with "call this inside runtime.main_thread" rather than let
  AppKit abort the process.
- **Callbacks.** An event loop is one foreign call that calls back:
  each callback runs on the first thread, on the task's stack, as
  every callback does (SPEC §9). It cannot park (§6.1), so a handler
  that has to wait spawns a task or sends on a channel with room, and
  the result comes back to the interface through the toolkit's own
  way of running something on its thread (`g_idle_add`,
  `dispatch_async_f`, `PostMessage`).
- **Under simulation** (`-DDX_SIM`) every task is on the first thread
  already, and under WebAssembly there is one thread: `main_thread`
  calls `f`.

Why a function and not an attribute on `main` (`@main_thread fn
main()`, Swift's `@MainActor`): the attribute set is closed (SYNTAX.md
§1), a function needs no checker, and the scope is visible: the thread
is held for exactly what `f` does, like a stack from `with_stack`.
Why not Go's `LockOSThread`: a lock and an unlock are two calls to keep
paired, and pinning to "the thread the task is on" is not the first
thread unless the task happens to be the main one and nothing has moved
it yet.

## Linking what pkg-config and frameworks describe

```
link "pkg-config:gtk4"        // the flags of pkg-config --cflags --libs gtk4
link "framework:Cocoa"        // -framework Cocoa, on darwin
```

A `link` string with a prefix says where the flags come from; without
one it is a library name as now. `pkg-config:` runs `pkg-config` once
per build for the packages named across the program, gives its
`--cflags` to clang when a header is imported and to the C compiler of
each unit, and its `--libs` to the link. A missing package is an error
at the `link` that names it, with pkg-config's own message and the
install command for the system the driver knows (`apt install
libgtk-4-dev`, `brew install gtk4`). `framework:` is refused on a
target other than darwin and ios, with the edit to move the `link` into
a `_darwin.dx` file (§8.5). The output of pkg-config is part of the
build cache's key, so an upgraded library rebuilds.

A string keeps the grammar as it is: `link` already takes one, and
the parser, the formatter and the tree-sitter grammar do not change.

## A program without a console

`deox build -gui` links a Windows program for the GUI subsystem
(`-mwindows`): no console opens, and `print` goes nowhere, as for any
such program. On the other systems the flag changes nothing. A macOS
program is a plain executable, which AppKit runs as an application
when it calls `setActivationPolicy:` itself; an `.app` bundle with an
`Info.plist` is an open question.

## Handles for `user_data`

```
let h = ffi.Handle.new(counter)          // owns the value
g_signal_connect_data(button, "clicked", on_click, h.ptr(), ...)

fn on_click(w: *ffi.c_void, data: *ffi.c_void) {
    let counter = ffi.Handle[Counter].get(data)   // a borrow of it
    ...
}
```

`ffi.Handle[T]` is Go's `cgo.Handle`: it owns a value and gives C an
opaque pointer that names it, a number, never the value's address, so C
holding it longer than the program does finds nothing rather than freed
memory. `get` checks the number against a table and the type against
`T`, and panics on a handle that was dropped or made for another type.
It is deox in `std/ffi` over a table that is the runtime's, a map
under a lock, one for the process (#2074); the toolkit's destroy notify
(`GClosureNotify`) is where a binding drops it.

Settled on #85 when step 4 was built: a `shared T` cannot sit in a
table that every task reaches (SPEC §6.3), and neither can a closure or
an interface value over one, so the table holds numbers alone, the type
key and the address of a record. `get` returns another count of the
value, a `shared T`, rather than a borrow, which would have no source.
Three builtins make this possible: `ffi.type_key[T]()`,
`ffi.into_raw[T](h)`, which moves a handle's count into a record that
notes the task it belongs to, and `ffi.from_raw[T](addr)`, unsafe, which
takes it back and panics in any other task.

## The binding and the sample

A module, `github.com/poolpOrg/deox-gtk`, fetched with `deox get`
(§8.3): `import "gtk/gtk.h"` with `link "pkg-config:gtk4"`, and over it
a safe layer for what a first program uses (an application, a window,
a box, a label, a button, an entry, signals as closures through
`Handle`), each wrapper checking `is_main_thread`. The sample is a
counter and a text field that fetches a URL in a task and shows the
answer, which uses the hop back through `g_idle_add`. This repository
keeps a copy of the sample under `examples/gtk/`, built in CI and run
under Xvfb, so that a change to the FFI that breaks a real toolkit is
seen here; it skips, saying so, where GTK 4 is not installed.

## Errors

- `runtime.main_thread` has no errors of the checker's: it is a
  function.
- A toolkit called off the thread is the binding's panic, through
  `is_main_thread`, with the edit: "call this inside
  runtime.main_thread(fn() { ... })".
- `link "pkg-config:NAME"` with pkg-config missing: "pkg-config is not
  installed; install it (apt install pkg-config, brew install
  pkg-config) or link the library by name: link "gtk-4"". With the
  package missing: pkg-config's message and the install line.
- `link "framework:NAME"` in a file built for linux: "a framework is
  linked only on darwin: move this link into a file named
  NAME_darwin.dx".
- A `link` with a prefix the driver does not know: the two it knows.

## Alternatives not taken

- **A toolkit of deox's own** (Fyne, egui): above. Not now and
  likely never in this repository.
- **Dear ImGui first**: C++ under cimgui, a GPU backend to choose and
  bind, no accessibility or input methods. It suits tools and games,
  and #80's framework is the place for it.
- **AppKit first**: one platform, and every call an `objc_msgSend`
  through a pointer cast to its signature, plus classes defined at run
  time for delegates. A binding generator for Objective-C would come
  before it.
- **Main thread by default**: running the main task on the first
  thread always and keeping it there would give every program a worker
  less while `main` waits, and change §6.2 for programs that have no
  window.

## How it would be built

Each step stands alone, with its own test:

1. **`runtime.main_thread`, `main_thread_get` and `is_main_thread`.**
   The first thread stops being worker 0 and becomes the host of the
   task that asks for it: `dx_run` starts every worker on a thread of
   its own, and the first thread waits on a condition variable for a
   request; a task that calls `main_thread` puts itself in the request
   and parks, the first thread runs it on its own stack with no proc
   (as a thread back from a foreign call that was taken from), and
   while the task holds the thread `dx_ready` hands it back to the
   first thread instead of a queue. The end of the process, done by
   worker 0 today (`handoff`), moves to the first thread. `DX_SIM` and
   WebAssembly call `f`. Touches `runtime/deox.c`, `deox.h`,
   `std/runtime/runtime.dx` (`@builtin`), `internal/cgen/builtins.go`,
   SPEC §6.2. Test: std/runtime's tests, from the main task and from
   spawned ones, that `is_main_thread` is true inside and false
   outside, that it stays true across a sleep, a channel receive and a
   lock taken inside `f`, that a second task waits its turn, and that
   other tasks progress while `f` is in a long foreign call; platform
   test files that check the thread against the system's own answer
   (`pthread_main_np` on darwin, `gettid() == getpid()` on linux,
   `GetCurrentThreadId` against the id `main` saw on windows); and a
   program in both backends' tables.

   *Done.* The first thread runs `dx_host_loop` once the workers are
   started, each on a thread of its own (thread 0 in `dx_stop.threads`
   is the first thread, the workers 1 to n, then the poller and the
   timer). A task that asks is queued in `dx_host` and parks; the
   first thread runs it with no proc, and `dx_ready` of a task whose
   `host` count is set wakes the first thread instead of a queue. A
   yield there offers nothing, a foreign call that left no proc loses
   none, and the release switches back so that the task is pushed to
   the global queue once it is off the first thread's stack. Under
   `DX_SIM` the turns are kept by a queue of its own (`dx_sim_host`).
   A library built with `-buildmode=c-archive` (#84) has no host
   thread, and `main_thread` there panics, saying the program that
   links it runs its own loop (cmd/deox's `TestCArchiveMainThread`).
   The task dump says "waiting for the main thread"; the debugger
   scripts' table is unchanged and they say "parked". Tests: std/
   runtime's `main_thread_test.dx` (inside and outside, across a
   receive, a sleep, a lock and a nested call, `main_thread_get`, six
   tasks taking turns, another task running while the first thread
   spins), and `main_thread_darwin_test.dx` and `main_thread_linux_test.dx`
   against `pthread_main_np` and `gettid() == getpid()`, also after a
   long foreign call. Not done: the Windows check against the system,
   and a program in the backends' tables, which std/runtime's tests
   under `-backend=llvm` stand in for.
2. **`link "pkg-config:NAME"` and `link "framework:NAME"`.** In
   `cmd/deox` (the flags, the cache key), `internal/bind` and the
   header import (the include path), the checker (the target check and
   its error), SPEC §8.6, SYNTAX.md §12. Test: a fake `pkg-config` on
   `PATH` in the driver's tests, a header that only its `--cflags`
   find, every error above, and `framework:Foundation` linked on
   darwin.

   *Done.* `internal/target` splits a link line (`SplitLink`), asks
   pkg-config once a process for each package (`PkgConfig`, which
   reads `$PKG_CONFIG`), and turns a program's lines into the
   compiler's and the linker's flags (`LinkFlags`), which the driver,
   the test runner and the REPL use where they wrote `-l` before. The
   checker refuses an unknown prefix, a prefix with nothing after it,
   `framework:` for a system other than darwin, and a package
   pkg-config does not find, with its message and the `apt` or `brew`
   command (`checkLink`); a freestanding or WebAssembly build is left
   to the driver, which refuses every link line there. A header import
   gets the `--cflags` of the packages its importer links, both to find
   the header and to bind it. The units are compiled with them, and the
   executable's cache key holds both sets of flags. A c-archive's
   header writes the flags in its "link with" comment. Tests:
   `internal/target`'s `TestSplitLink` and `TestLinkFlags`, the
   checker's `TestLinkErrors` (every error, and the lines that are not
   one) and `TestHeaderPkgConfig` (a header only `--cflags` find), and
   the driver's `TestLinkPkgConfig` (a fake `pkg-config` on `PATH`, a
   header and a static library it alone knows the place of, run, and an
   unknown package) and `TestLinkFramework` (`framework:Foundation` on
   darwin). The prefixes are spelled in the string, so the grammar,
   the formatter and the tree-sitter grammar are unchanged.
3. **`deox build -gui`.** In `cmd/deox`, SPEC §10. Test: the
   windows-cross job checks the subsystem in the PE header.

   *Done.* `-gui` adds `-mwindows` to the link of a Windows program,
   and to the executable's cache key; for another system it adds
   nothing. With `-buildmode=c-archive` or `c-shared` it is refused,
   since the host's link decides. Tests: `TestWindowsGUI`, run by the
   windows-cross job, reads the PE header
   with `debug/pe`: the console subsystem without the flag, the GUI
   one with it. `TestGUILibraryRefused` covers the refusal.
4. **`ffi.Handle[T]`.** In `std/ffi`. Test: std/ffi's tests (a round
   trip through a C callback, a dropped handle and a wrong type each
   panic), and `examples/callbacks.dx` given a context.

   *Done.* `std/ffi/handle.dx` is the handle and its table,
   `sync.Mutex[Map[u64, (u64, size)]]`, as the amendment above says.
   Since #2074 the table is the runtime's (`dx_ffi_handle_*`,
   `deox_core.c`), through three builtins, and a handle's number is
   `std/internal/ids`' (the runtime's counter), so that every unit of a
   REPL session reaches one table rather than a copy each.
   `ffi.type_key`, `into_raw` and `from_raw` are cgen builtins:
   `type_key` is FNV-1a of `types.KeyString` at compile time;
   `into_raw` writes a `dx_raw_ref` (the box, and the task's roots as
   its identity, which every runtime has), and `from_raw` checks the
   task and frees the record. The checker refuses `from_raw` outside
   unsafe, with the edit. The handle is a number with no destructor:
   C may hold it past any scope, so it is released by `release()`, and
   `Handle[T].from_ptr` rebuilds one from a destroy notify's pointer.
   Tests: std/ffi's `handle_test.dx` (a round trip through an
   `extern "c"` callback, two handles, the table's count dropped by
   release, type keys); cgen's `TestPrograms` on `handlereleased.dx`,
   `handletype.dx` and `handletask.dx`, each with its panic; the
   checker's `fromraw.dx`; and `examples/callbacks.dx`, whose click
   callback reads its counter through a handle.
5. **GTK 4 through `import "gtk/gtk.h"`.** Whatever the header shows
   `deox bind` gets wrong, fixed in `internal/bind`, one commit each.
   Test: `internal/bind`'s tests on the reduced cases, and a program
   that opens a window and closes it, under Xvfb, in the cgen tables,
   skipped without GTK 4.

   *Done.* Two things stood in the way, both in `internal/bind`, one
   commit each. clang read the header as its main file, where
   `#pragma once` does nothing: gtk.h, included again from one of its
   parts, undefined `__GTK_H_INSIDE__` before the parts that check it.
   bind now reads a unit that includes the header (`TestBindOnce`,
   over `testdata/once`, an umbrella of the same shape). And graphene's
   types, which gtk.h holds, have SIMD vector fields (`float32x4_t` on
   arm64, `__m128` on x86-64), which bind took for one float. A vector
   field is now its elements, the struct takes C's alignment, and a
   function that passes a vector by value is left out
   (`TestBindVectors`, `TestVectorType`). cgen's `TestPrograms` runs
   `testdata/gtkwindow.dx`, which initialises GTK on the main thread
   and opens, titles, shows and destroys a window. It is skipped
   without pkg-config's gtk4 or a display, and passes under
   `xvfb-run` on Ubuntu 24.04 arm64 with libgtk-4-dev. The cgen tests'
   own link turns link lines into flags through `target.LinkFlags`,
   as the driver does. Nothing else in gtk.h is refused: the import
   checks whole. The C half of the cgen job installs GTK 4 and Xvfb and
   runs under `xvfb-run`, so it runs the program and does not skip it.
6. **The module and the sample**, `deox-gtk` in a repository of its
   own and `examples/gtk/` here, with a CI job that installs GTK 4 and
   Xvfb and drives the sample (a click through `gtk_widget_activate`,
   the label read back). A page, `docs/gui.md` turned from a sketch
   into how to write one, beside docs/macos.md.

   *Done.* The module is
   [github.com/poolpOrg/deox-gtk](https://github.com/poolpOrg/deox-gtk),
   a repository of its own, as the user chose over a directory here.
   It holds one package, `gtk`, over `import c "gtk/gtk.h"`:
   - `app`, which runs a `GtkApplication` inside
     `runtime.main_thread_get`;
   - windows, a vertical box, labels, buttons and entries;
   - `on_click`, whose closure an `ffi.Handle` keeps and GTK's
     destroy notify releases;
   - `run_until`, which turns GTK's loop until a condition holds;
   - `Mailbox`, which a task posts strings to, and which `g_idle_add`
     hands to a closure on the main thread.

   Every function checks `runtime.is_main_thread` and panics with the
   way out. glib's few functions are declared in the module, since
   `deox bind` keeps only gtk/'s own declarations.
   `examples/gtk/` requires it at `v0.1.0`, pinned in its `deox.lock`
   and `deox.sum`. It is a counter and an entry whose URL a task
   fetches, the answer coming back through a mailbox.
   cgen's `TestGTKSample` fetches the module with
   `modget.Download`, builds the sample under both backends, and
   runs `selftest`. That clicks three times through
   `gtk_widget_activate`, waiting each time for the click from GTK's
   loop (a shown button is pressed for a moment first), then fetches
   from a server in the same process, and checks what the labels
   read. It runs in the C half of the cgen job, under `xvfb-run`.
   `compileLLVM` now links through `target.LinkFlags` as `compileC`
   does, since `pkg-config:gtk4` is not a library name. The driver's
   tests that build every example for Windows, Android and iOS skip
   examples/gtk, which those targets have no GTK for. The section
   above is the how-to.

## Open questions

- **#80's main thread.** docs/games.md (#80) first proposed the
  main task on the first thread and `runtime.lock_thread()`, a guard
  that keeps a task on its thread; it now builds on `main_thread`
  instead, and keeps `lock_thread` among its alternatives, for the
  thread-local C state (a GL context) of a task that is not on the
  first thread.
- **A webview module**, and when: over `webview/webview` (C++, so a
  library the user builds and links, since the driver builds no C++),
  or over the three engines directly. It would give the system's look
  everywhere, and the interface in HTML.
- **`.app` bundles** on macOS: `deox build -gui` could write
  `NAME.app` with an `Info.plist` and the icon, as `go` does not and
  Fyne's tool does. Not needed for a window to open.
- **Where the module lives**: settled. It is
  `github.com/poolpOrg/deox-gtk`, a repository of its own (step 6).
- **Callbacks that wait**: a handler that could park, by running each
  callback as a task the event loop waits for, would let a click
  handler read a channel. It needs the toolkit's loop to be re-entered
  while it waits, which only some toolkits allow.
