# A game framework through the FFI: a design sketch

Status: a sketch, nothing of it built. It is written to find out
whether a C game framework can be used from deoxlang as it is written,
through `import "SDL3/SDL.h"`, by a small game that CI plays without
a screen, and to fix what that finds wrong with the FFI. It is issue
#80, from the website's persona page: "not yet a fit if you need
bindings to a game engine".

## Why

A game is the program that leans on every part of the FFI at once. It
calls thousands of C functions a second, passes small structs (a
point, a rectangle, a colour) by value, hands C function pointers that
are called back with a `void *` of the program's, reads events out of a
C union, and must do most of it on one particular thread. SPEC §9 has
each piece: foreign calls on the system stack, `@c` structs by value,
callbacks through a trampoline, `deox bind` and header imports. None of
them has been used together on a library of real size. What breaks
when they are is what this sketch is for; the bindings themselves are
a by-product.

Reading `internal/bind` and the runtime against SDL3's headers already
finds four things that would break:

1. **An umbrella header binds nothing.** `SDL3/SDL.h` declares nothing
   itself; it includes `SDL3/SDL_video.h` and fifty more. `deox bind`
   binds what a header declares and the headers "under a directory
   named after it" (`ours` in internal/bind/bind.go): for
   `.../SDL3/SDL.h` that is `.../SDL3/SDL/`, which does not exist. The
   binding is empty and every name is undefined.
2. **The event is a union.** `SDL_Event` is a union of thirty structs,
   and a game reads one every frame. A union becomes an opaque struct,
   usable through pointers only (SPEC §9): no `SDL_Event` can be
   made, so there is nothing to hand `SDL_PollEvent`.
   Several structs that hold a union by value go opaque with it.
3. **Most flags are lost.** `SDL_WINDOW_RESIZABLE` is
   `SDL_UINT64_C(0x0000000000000020)`, a function-like macro around the
   literal. `macroValue` reads the macro's text as written, a literal
   or a string, so every 64-bit flag of SDL3 is left out without a word.
4. **The main thread.** On macOS, Cocoa takes windows and events only
   on the process's first thread, and SDL says the same of its video
   and event functions everywhere. A GL or Metal context is per thread.
   The runtime pushes the main task on the global queue
   (`dx_run` in runtime/deox.c), so any worker may take it first, and
   SPEC §6.2 promises a task nothing about its thread between two
   foreign calls. A game whose `main` calls `SDL_CreateWindow` works or
   aborts by the scheduler's luck, and may move to another thread after
   any receive or any call to C that lasted a hundred microseconds.

The other two pain points the issue names are smaller than they look.
Structs by value are in (examples/ffi.dx); SDL3 passes most rectangles
by pointer, and the ones it passes by value, `SDL_FPoint` and
`SDL_FColor`, are floats only, which arm64 passes in floating-point
registers (a homogeneous aggregate): that wants a test on both
backends, not a design. Callbacks are in too; what they lack is a safe
way back from the `void *userdata` C hands them to the deoxlang value
behind it, which the game below can do without (its state is a
package-level value), so it is an open question rather than a step.

## How other languages do it

- **Zig** imports `SDL3/SDL.h` with `@cImport`, unions included (Zig has
  `extern union`), and macros through its translator, which evaluates
  what it can and drops the rest. The main thread is the program's
  problem: Zig's `main` is the process's main thread, since there is no
  scheduler.
- **Go** (`go-sdl2`, `raylib-go`) is the closest case: a scheduler that
  moves goroutines between threads. Every such binding tells the
  program to call `runtime.LockOSThread()` in an `init` function, which
  wires the main goroutine to the main thread for good, and some
  (`go-sdl2`'s `sdl.Main`, `mainthread`) run every call through a
  channel to that thread. cgo has no unions: a union is a byte array
  of its size, which the binding casts. Callbacks with user data go
  through `cgo.Handle`, an integer that names a Go value in a table.
- **Rust** (`sdl3-sys`, `raylib-sys`) generates with bindgen, which
  writes C unions as Rust `union`s, read in `unsafe`. The safe layer
  (`sdl3`) keeps the main thread with a token, `Sdl`, that is `!Send`,
  so the checker refuses video calls from another thread.
- **Odin** ships SDL3 and raylib in its `vendor` collection, written by
  hand and kept current by its authors.

The choice of library is between raylib, SDL3 and sokol, which all have
a C ABI and are used from every language above. SDL3 is the one taken:

- **It runs headless with pixels.** `SDL_VIDEO_DRIVER=offscreen` with the
  software renderer draws into memory, and `SDL_RenderReadPixels` hands
  the frame back, so CI can play a game and compare what it drew.
  raylib needs a GL context, and sokol's dummy backend draws nothing.
- **It is the hardest of the three for the FFI.** Unions, 64-bit flag
  macros, an umbrella header, callbacks with user data
  (`SDL_AppIterate`, audio streams, event watches), and the main-thread
  rule. What makes SDL3 bind will make raylib bind; the converse is not
  true. raylib's many small structs by value are covered by the
  aggregate test above.
- **Its ABI is stable** within 3.x, so bindings written once keep.

sokol is header-only, which would need a C file compiled into the
build; that is a driver feature of its own and not one the others need.
Neither SDL3 nor raylib is packaged for Ubuntu 24.04, CI's image, so
either is built from a release there (step 4).

## The design

### Binding SDL3

`import "SDL3/SDL.h"` should give a package `SDL` whose every name a
game needs is there, with no file written by hand. Three changes to
`internal/bind`, each a rule rather than a special case:

- **A header in a directory binds the directory.** When a header is
  imported, or given to `deox bind`, by a path with a directory part,
  `SDL3/SDL.h`, the headers in that directory of the include root,
  `.../SDL3/*.h`, are the binding's own, as the header's are. A path
  without one, `zlib.h` or `stdio.h`, binds as now, so `stdio.h` does
  not bind all of `/usr/include`. `deox bind` takes the directory as
  `-dir`, for a header given by its full path.
- **A union is its bytes.** A union clang can lay out becomes an `@c`
  struct of its size and alignment holding one byte array, with the
  `@size` the binding already writes:

  ```dx fragment
  // A union: each member is bound as its own struct; read one through
  // a pointer to this.
  @c @align(8) @size(128) struct SDL_Event {
      @offset(0) bytes: [128]u8
  }
  ```

  It can be declared, zeroed, passed by value and held in a struct, so
  the structs that hold a union bind with their fields. Its members are
  bound as the structs they are, and a member is read as cgo reads one:

  ```dx fragment
  let mut ev = SDL.SDL_Event()
  unsafe {
      while SDL.SDL_PollEvent(&ev) {
          let kind = *ffi.as_ptr[u32](ffi.as_void[SDL.SDL_Event](&ev))
          if kind == SDL.SDL_EVENT_KEY_DOWN as u32 {
              let key = ffi.as_ptr[SDL.SDL_KeyboardEvent](ffi.as_void[SDL.SDL_Event](&ev))
              game.press((*key).key)
          }
      }
  }
  ```

  An anonymous union member of a struct is bound the same way, as a
  field of a union type the binding names after the struct and the
  field. A union of a bit-field, or one clang cannot lay out, stays
  opaque.
- **A macro's value is what the preprocessor makes of it.** The binding
  already runs `clang -E -dD`. A second pass preprocesses one line per
  macro it found, `NAME`, and reads the expansion instead of the
  definition, so `SDL_UINT64_C(0x20)` is read as `0x20ULL`, a literal.
  An expansion that is a literal with a cast, `((Uint32)0x1u)`, is the
  literal. An expansion of other macros joined by `|`, `<<` and
  parentheses is written as the same constant expression over the names
  bound, which deoxlang evaluates (SPEC §11.12). What is still not a
  constant is left out with a comment, as an inline function is.

What none of these does: a member of a union by name (`ev.key.key`) is
not written; a C enum is still `ffi.c_int` constants; a function that
takes a `va_list` is left out. A safe package over the bindings, owned
types whose drops call `SDL_DestroyWindow`, is a library's to write,
outside std (below).

### The main thread

Two guarantees, one for `main` and one for any task:

- **The main task starts on the process's first thread.** `dx_run`
  puts it in the first worker's next slot instead of the global queue,
  before the other workers start, so nothing can take it first. This
  costs nothing and makes a C program's "call it first thing in `main`"
  true of deoxlang.
- **`runtime.lock_thread()` keeps a task on its thread.** It returns a
  `ThreadLock`, owned, not `Send`, whose drop lets the task go, Go's
  `LockOSThread` with deterministic cleanup:

  ```dx fragment
  fn main() {
      let _thread = runtime.lock_thread()   // the first thread, until main returns
      unsafe { SDL.SDL_Init(SDL.SDL_INIT_VIDEO) }
      ...
  }
  ```

  While the lock is held the task runs on that thread only. When it
  parks, its thread gives its queues to another, as a thread in a long
  foreign call does (SPEC §6.2), and waits; readying the task wakes that
  thread and nothing else. When a long foreign call returns and finds
  its queues gone, a locked task runs on without queues, as a callback
  does: a task it spawns or wakes goes to the global queue. Nothing
  else on the thread runs while the lock is held, so state C keeps per
  thread, a GL context or `errno`, is the task's for as long as it
  holds it. Locks nest, counted, as Go's do. The simulated scheduler
  has one thread and takes the lock as a no-op.

  It is a library function and not an attribute on `main` because a GL
  context wants it in any task, and a server that talks to a C library
  with thread-local state wants it in a pool of tasks.

### The game, played headless

`examples/grid/` is a small game of the snake kind on a grid, with
SDL's renderer and keyboard. Its state and its rules are deoxlang with
no C in them, a `step(state, input)` at a fixed tick, so `deox test`
checks them without SDL. The C side is one file: open the window, read
the events into inputs, draw the grid with `SDL_RenderFillRect`.

CI plays it. Run with `SDL_VIDEO_DRIVER=offscreen`,
`SDL_RENDER_DRIVER=software` and `-script=FILE`, the game takes its
inputs from the file, one line a tick, instead of the keyboard (and,
to test the event path, pushes them as `SDL_EVENT_KEY_DOWN` with
`SDL_PushEvent`), plays a fixed number of ticks, reads the last frame
back with `SDL_RenderReadPixels`, and prints the score and a SHA-256 of
the pixels. The test compares both with what was recorded. Nothing
reads the clock, so the frame is the same on every machine the software
renderer runs on.

### Where the bindings live

Not in std: SPEC §1 rules out a library beyond what the compiler and
the runtime need, and SDL is a dependency no other package should
have. The example imports the header directly, which is the point: no
generated file to keep. A safe SDL package, once the example shows its
shape, is a module of its own outside this repository, fetched with
`deox get` (SPEC §8.3). Godot's GDExtension, whose interface is a
table of C function pointers handed over at load, is later, and asks
for a shared-library build mode (SPEC §9.1) first.

## What the checker says

Nothing new until the open questions are settled. A `ThreadLock` sent
to another task is the error every non-`Send` value gives. If the
first open question below is answered with an attribute, its errors
are written then, each with its fix and its test.

## Alternatives not taken

- **A `union` in the language.** Rust and Zig have one; reading a member
  is unsafe in both. A byte array of the right size and alignment is
  what cgo does and is enough to declare, pass and read the value; a
  union type is a language feature to want once a program needs member
  access by name, which a pointer cast covers until then.
- **Every call on the main thread through a channel**, as Go's
  `mainthread` does. It is a library over `lock_thread`, not instead of
  it, and puts a channel round trip on every draw call.
- **`main` always locked.** It would cost a program that spawns
  nothing nothing, but a server's `main` that accepts and hands off would
  pin a worker's thread to a task that sleeps; asking is one line.
- **raylib**, for its smaller and flatter API. Above: it would test less
  of the FFI and needs a GL context in CI.

## How it would be built

Each step is one pull request with its tests.

1. **Bind SDL3's headers.** The three rules of "Binding SDL3" in
   internal/bind and the header import (internal/checker/header.go):
   a directory with the header, unions as their bytes, macros by their
   expansion. Test: a new testdata/umbrella/ of a few headers laid out
   as SDL3's are (an umbrella header including its siblings, an event
   union with a struct holding it and an anonymous member, flags under
   a `UINT64_C` macro, flags joined by `|`), bound by `TestBind`'s
   checks, imported as a header by a program that declares the union,
   passes it to C and reads a member, in `TestPrograms` and
   `TestLLVMBackend`; demo.h's expectations change for its union.
2. **The main thread.** The main task in the first worker's slot, and
   `runtime.lock_thread()` in runtime/deox.c and std/runtime. Test: a
   program that compares its thread with the process's first
   (`pthread_main_np` on macOS and the BSDs, `gettid() == getpid()` on
   Linux) at the start of `main`, and again after a receive, a sleep and
   a C call of a millisecond while other tasks run, with and without the
   lock, under both backends; a locked task in a spawned task keeps its
   thread across the same; a `ThreadLock` moved to `spawn` is refused.
3. **Small float structs by value.** A C file of the test's that takes
   and returns `struct { float x, y; }` and `{ float r, g, b, a; }`,
   both ways across a callback too. Test: in `TestPrograms` and
   `TestLLVMBackend`, under arm64's qemu as well. If it passes as it is,
   this step is the test alone.
4. **The game.** examples/grid/, its rules under `deox test`, its
   headless run in the cgen tests, skipping without SDL3; a CI job that
   builds a pinned SDL3 release on ubuntu-24.04 (cached as `ci-apt.sh`
   caches packages) and takes Homebrew's on macOS-15, where the window
   is a real Cocoa one and the main-thread rule bites; its skip
   allowed nowhere else. The bindings' remaining gaps found by writing
   it are fixed here or listed in this sketch.
5. **The SPEC.** §9 for unions, directories and macros, §6.2 for the
   main task and `lock_thread`, §11.20 for the union's layout, and the
   persona page's line, which the website's owner changes.

## Open questions

- **A thread lock as a value or as an attribute.** `runtime.lock_thread()`
  above, or `@main_thread` on an `extern "c"` declaration, which would
  make the runtime check, at the call, that it runs on the first thread
  and panic otherwise (one comparison a call), so a binding could say
  which of its functions need it. The two do not exclude each other;
  the attribute is what a safe binding would want to write once. This
  decides step 2.
- **User data in callbacks.** A callback reaches the program's state
  through the `void *` C gives back. Today that is `ffi.as_void(&x)`
  in `unsafe`, with nothing keeping `x` alive. A `cgo.Handle`, a table
  of owned values named by integers, makes the round trip safe at the
  cost of a lookup; a borrow that C holds for the length of one call
  (`SDL_qsort_r`) needs nothing more than today. The game does not need
  either.
- **Union members by name.** Whether a bound union should carry a method
  per member (`ev.as_key() -> *SDL_KeyboardEvent`), written by the
  binding, so that a program does not spell the cast.
- **SDL's own `main`.** `SDL_main.h` renames `main` on some platforms
  (iOS, Android, the GDK). A desktop game never includes it; the mobile
  targets of #84 will, and should meet this sketch's main thread rather
  than another.
