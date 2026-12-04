# A game framework through the FFI: a design sketch

Status: done. Every step of "How it would be built" has shipped, and
its *Done* paragraph says what was built and how it is tested. The main
thread is docs/gui.md's (#85). It is written to find out whether a C
game framework can be used from deoxlang as it is written, through
`import "SDL3/SDL.h"`, by a small game that CI plays without a screen,
and to fix what that finds wrong with the FFI. It is issue
#80, from the website's persona page: "not yet a fit if you need
bindings to a game engine".

Issue: [#80](https://github.com/poolpOrg/deox/issues/80).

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

This sketch takes the design of docs/gui.md (#85), which meets the
same rule for windows, and adds nothing of its own: two mechanisms for
one rule would be one too many. `runtime.main_thread(f)` runs `f` on
the process's first thread, which stops being a worker and hosts
whichever task asks for it, until `f` returns; the task may park inside
and is run there again when woken.

```dx fragment
fn main() {
    runtime.main_thread(fn() {
        unsafe { discard SDL.SDL_Init(SDL.SDL_INIT_VIDEO as u32) }
        game.run()        // every frame on the first thread
    })
}
```

A game wants nothing more. Its loop is on the first thread for as
long as it runs; a task that computes the next level or loads a file
runs anywhere and hands its result over a channel, which the loop
reads between frames with `select` and a `_` arm. A GL or Metal
context, per thread, is made and used inside `f`, so it is the first
thread's. SDL's callbacks, an event watch or `SDL_AppIterate`, run on
the thread SDL calls them on, which is the first one when SDL is
driven from `f`.

What the game would add to gui.md is a test: the headless run of step 4
on macOS-15, where the window is a real Cocoa one and a call off the
first thread aborts.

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

Nothing new: the bindings are declarations the checker already reads,
and the main thread is a library function.

## Alternatives not taken

- **A `union` in the language.** Rust and Zig have one; reading a member
  is unsafe in both. A byte array of the right size and alignment is
  what cgo does and is enough to declare, pass and read the value; a
  union type is a language feature to want once a program needs member
  access by name, which a pointer cast covers until then.
- **Every call on the main thread through a channel**, as Go's
  `mainthread` does. It puts a channel round trip on every draw call;
  `main_thread` puts the whole loop there instead.
- **`runtime.lock_thread()`**, Go's `LockOSThread` with a guard that
  unlocks on drop, which this sketch proposed first. It keeps a task on
  whatever thread it is on, which is the first one only if the task is
  `main` and nothing has moved it yet; gui.md's function names the
  thread that matters. A library with thread-local state on another
  thread is a case for it, and none has come up.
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

   *Done.* `bind.Options.Dir` (`deox bind -dir DIR`) makes the headers
   under a directory the binding's own, and a header imported by a
   path with a directory part, `import "SDL3/SDL.h"`, binds its
   directory (internal/checker/header.go). Writing it found that a
   declaration in a header the bound one includes was taken for the
   includer's, since clang's `includedFrom` names a file too: `files`
   skips it now, so an umbrella binds nothing without its directory. A
   union is an `@c @align(a) @size(n)` struct of `bytes: [n]u8`, its
   size and alignment read by `unionLayouts` (internal/bind/layout.go)
   from `char[sizeof]` and `char[_Alignof]` probes, which reach an
   anonymous union through `__typeof__` of its field; a named field of
   an anonymous union type is a union named after the struct and the
   field, `Game_Binding_input`. An anonymous struct member is opaque,
   as before. A macro not read as written is read as the preprocessor
   expands it (`expandMacros`), with parentheses and a cast around a
   literal taken off, and then as a constant expression of integers and
   the macros read, joined by `| & << >> + - *`, over its definition or
   its expansion. A macro is a `pub let` of `int`, so a flag is
   converted where a `u32` is wanted: `GAME_EVENT_MOVE as u32`. Tested
   by `TestBindUmbrella` (internal/bind), which binds
   testdata/umbrella/game/ with and without its directory and checks
   the result, by `TestBind`'s union and the struct that holds it, and
   by `TestUmbrellaHeader` (internal/cgen), which imports the header
   from a program that fills the union in C, reads two of its members
   through pointers, passes and returns it by value, writes through an
   anonymous union member and prints the flags, under both backends;
   a test of its own rather than an entry of the tables, since it links
   the C that implements the header.
2. **The main thread** is docs/gui.md's step 1 (#85), built there.
   This step waits for it and adds what a game needs of it: a program
   that calls `SDL_Init` and makes a window inside `main_thread`, run
   on macOS-15 in step 4's job. It is not built twice.

   *Done.* #85's step 1 landed `runtime.main_thread` (PR #138), and
   `TestSDLMainThread` (internal/cgen) imports SDL3's own
   `SDL3/SDL.h`, calls `SDL_Init` and makes a hidden window inside
   `main_thread`, polls its events and prints the video driver, under
   both backends: Cocoa on macOS, offscreen elsewhere. On macOS the
   same `SDL_Init` outside it, on a worker, is refused by SDL ("No
   available video device"), which shows the rule biting and that
   `main` is never on the first thread by luck. It skips where clang
   does not find SDL3, through `$CPATH` and `$LIBRARY_PATH` or
   Homebrew's prefix on macOS; step 4's job installs it. Importing the
   real header found two gaps, fixed here: Xcode's clang reports the
   SDK's `SDKSettings.json` before the header under `-H`, so the
   header import took it for the header and failed for every system
   header (the import now takes the first file at depth one that is the
   path); and `SDL_MAX_UINT64` and `SDL_SIZE_MAX` do not fit `int`, so
   a macro past it is bound as a `u64`. The umbrella test data has
   both macros.
3. **Small float structs by value.** A C file of the test's that takes
   and returns `struct { float x, y; }` and `{ float r, g, b, a; }`,
   both ways across a callback too. Test: in `TestPrograms` and
   `TestLLVMBackend`, under arm64's qemu as well. If it passes as it is,
   this step is the test alone.

   *Done.* It passed as it was: the step is the tests. `TestFloatStructs`
   (internal/cgen) links testdata/floatstructs' main.dx with a C file
   that takes and returns `{ float x, y; }` and `{ float r, g, b, a; }`
   by value, sums six of them, past the registers onto the stack, and
   calls back into the program with both, by value each way, under both
   backends. floatstructs.dx (checker/testdata/ok), in `TestPrograms`
   and `TestLLVMBackend`, passes the two-float struct to libm's
   `conjf`, `cabsf` and `cimagf`, since C's `float complex` is laid out
   and passed as that struct on amd64, arm64 and riscv64, and both
   structs through `extern "c" fn` pointers to functions of its own;
   cmd/deox's `TestCrossBuildRuns` runs it for the other architecture
   under qemu against that architecture's libm, under both backends.
4. **The game.** examples/grid/, its rules under `deox test`, its
   headless run in the cgen tests, skipping without SDL3; a CI job that
   builds a pinned SDL3 release on ubuntu-24.04 (cached as `ci-apt.sh`
   caches packages) and takes Homebrew's on macOS-15, where the window
   is a real Cocoa one and the main-thread rule bites; its skip
   allowed nowhere else. The bindings' remaining gaps found by writing
   it are fixed here or listed in this sketch.

   *Done.* examples/grid/ is a module of two packages: `game`, the
   rules, a snake on a 16 by 12 grid with its own generator for the
   food, tested by `deox test examples/grid/game` without SDL; and the
   program, which imports `SDL3/SDL.h`, runs inside `main_thread`,
   draws with `SDL_RenderFillRect` and reads the arrow keys. With
   `-script=FILE` it pushes each line's input as an
   `SDL_EVENT_KEY_DOWN`, reads it back through `SDL_PollEvent` as the
   keyboard's, draws into a hidden window with the software renderer,
   and prints the score and the SHA-256 of the last frame, read back
   with `SDL_RenderReadPixels`. `TestGrid` (internal/cgen) plays
   testdata/grid/game.script under both backends and compares both
   lines; Cocoa, SDL's offscreen driver and its dummy one give the same
   frame. scripts/ci-sdl3.sh builds SDL 3.4.20, checked by its SHA-256,
   without X11 or Wayland (`SDL_UNIX_CONSOLE_BUILD`), into a directory
   the `sdl` job of ci.yml caches by the script's hash, and that job
   runs `TestSDLMainThread` and `TestGrid` with no skip allowed; the
   macOS job runs the same against Homebrew's SDL3, in Cocoa windows.
   Elsewhere the two skip without SDL3, and `TestWindowsExamples`
   skips the game, whose header no Windows toolchain there has.

   Writing it found one bug, fixed here: an enum with no negative
   values is unsigned to clang, which wraps each initializer in a
   conversion, and `deox bind` read past it and numbered the constants
   from zero, so `SDL_PIXELFORMAT_ARGB8888` was bound as 29 and not
   `0x16362004`. The value is now read under the conversions
   (`enumValue`), tested by demo.h's `demo_format`. Two frictions are
   left as they are: a bound `float` field is `ffi.c_float`, distinct
   from `f32`, so a rectangle is written with `as ffi.c_float`; and
   `&x` passed for a `*T` parameter, `SDL_RenderFillRect`'s `const
   SDL_FRect *`, still asks for `let mut x`. SDL's own: its offscreen
   driver makes a window for GL unless the render driver is named
   first, so the game sets `SDL_HINT_RENDER_DRIVER` to `software`
   before it makes one.
5. **The SPEC.** §9 for what step 3 and 4 settle, §11.20 for the
   union's layout, and the
   persona page's line, which the website's owner changes.

   *Done.* §9 says that a struct of floats is passed as C passes it
   (with step 3), that an enum's constants are bound at clang's
   values, and that a library bound to the first thread is called
   inside `runtime.main_thread`, with examples/grid as the program
   that does; §11.20 gives a C union's layout as the `@c` struct of its
   bytes. The persona page's line on game engines is the website
   owner's to change, now that a game on a C framework is tested. What
   is left open is below: user data in callbacks (gui.md's
   `ffi.Handle[T]`), union members by name, a check of which C
   functions need the first thread, and SDL's own `main` on the mobile
   targets.

## Open questions

- **Which functions need the first thread.** The design is settled:
  gui.md's `main_thread(f)` landed and step 2 took it. If a binding
  should also say which of its functions need the first thread,
  `@main_thread` on an `extern "c"` declaration could make the runtime
  check it at the call (`is_main_thread`, one comparison) and panic
  rather than let Cocoa abort.
- **User data in callbacks.** A callback reaches the program's state
  through the `void *` C gives back. Today that is `ffi.as_void(&x)`
  in `unsafe`, with nothing keeping `x` alive. gui.md's step 4,
  `ffi.Handle[T]` after `cgo.Handle`, a table of owned values named by
  integers, makes the round trip safe at the cost of a lookup; a borrow
  that C holds for the length of one call (`SDL_qsort_r`) needs nothing
  more than today. The game needs neither.
- **Union members by name.** Whether a bound union should carry a method
  per member (`ev.as_key() -> *SDL_KeyboardEvent`), written by the
  binding, so that a program does not spell the cast.
- **SDL's own `main`.** `SDL_main.h` renames `main` on some platforms
  (iOS, Android, the GDK). A desktop game never includes it; the mobile
  targets of #84 will, and should meet the same `main_thread` rather
  than another.
