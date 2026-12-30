# iOS and Android libraries: a design sketch

Status: built. Steps 1 to 6 of "How it would be built" are done, and
their *Done* paragraphs say what was built and how it is tested. It was
written to find out what it takes for a deox library to run inside
an iOS or an Android app, called from Swift or Kotlin through the C
ABI, and how much of that is a new build mode rather than new targets.
A user interface written in deox is not part of it (see "How far
to go").

Issue: [#84](https://github.com/poolpOrg/deox/issues/84).

## Why

The website's persona list says it plainly: "Mobile, desktop GUIs and
machine learning: not covered yet." A team that writes its protocol,
its storage format or its crypto once wants the same code on the
server, the desktop and the phone. In C that is the norm (SQLite,
libsodium, zstd); in Rust it is a staticlib and uniffi; in Go it is
gomobile. deox has most of the pieces and none of the whole:

- **Exports are in.** `@export("name")` gives a top-level function with
  C's representation throughout a C symbol (SPEC §9), and its C face
  (`exportFunc`, `internal/cgen/placement.go`) already runs the body
  through `dx_callback_call`: on the task's stack when C called from a
  task, and on a stack the thread borrows, kept for its next call, when
  C called from a thread of its own.
- **The library build mode is not.** SPEC §9.1 says so: "the build mode
  that writes a library is not" in. A hosted build always writes an
  executable whose C `main` (`emitMain`, `internal/cgen/gen.go`) calls
  `dx_init` and `dx_run`, which starts the scheduler, runs the
  packages' initialisers on the main task and ends the process when it
  returns. Without `main` nothing starts the scheduler, nothing runs the
  initialisers, and an exported function that parks (a receive, a
  sleep, a read on a socket) has no worker to park to.
- **The targets are not.** `internal/target` knows linux, darwin, the
  BSDs, windows, none and wasi. An iOS object is not a macOS object
  (another platform in the Mach-O load commands, another SDK), and an
  Android one is not a glibc one (bionic, and the NDK's own sysroot).
- **Nothing builds a sample app.** No CI job has an Xcode project or a
  Gradle build in it.

The first of these is not about phones at all. A C-ABI library is what
a Python extension, a Node addon, a plugin of a desktop app or a C
program that wants deox's `json` or `zstd` needs too. It is also
what can be built and tested on Linux in CI today, so it comes first.

## How other languages do it

**Go.** `-buildmode=c-archive` and `-buildmode=c-shared` write a `.a`
or a `.so`/`.dylib` and a header of the `//export` functions.
`GOOS=android` and `GOOS=ios` are systems of their own that imply the
`linux` and `darwin` build tags, so a `_linux.go` file builds for
Android. The runtime starts from a constructor in `.init_array` (or
the Mach-O equivalent) on a thread of its own, and an exported call
waits for it. A call from a thread Go did not start takes an "extra M"
(`needm`): the calling thread itself runs the goroutine, and when it
blocks, it is that thread that blocks while the others run on. gomobile
`bind` then generates Java and Objective-C wrappers over the exports,
with strings, byte slices and interfaces translated, and packages an
`.aar` or an `.xcframework`.

**Rust.** Targets `aarch64-apple-ios`, `aarch64-apple-ios-sim`,
`aarch64-linux-android` and `x86_64-linux-android`, with
`crate-type = ["staticlib"]` for iOS and `["cdylib"]` for Android
(Kotlin's `System.loadLibrary` loads a shared library). In `cfg`,
Android is `target_os = "android"`, not `linux`, and the simulator is
`target_abi = "sim"`. No runtime, so nothing to start: an async runtime
is started by the library's own code. Mozilla's uniffi generates the
Swift and Kotlin bindings from an interface description; cargo-ndk
drives the NDK's clang.

**Zig.** `aarch64-ios`, `aarch64-ios-simulator`, `aarch64-linux-android`:
the simulator and Android are an ABI of their system, as glibc and
musl are of Linux. Zig carries no iOS SDK and no bionic, so it needs
Xcode's and the NDK's.

**Nim.** Compiles to C as deox's C backend does, with
`--app:staticlib` and `--os:ios`/`--os:android`. The host must call
`NimMain()` before anything else, and forgetting to is the classic
crash of Nim on mobile.

**Kotlin/Native and Swift** go the other way round (Kotlin compiled for
iOS, Swift for Android) and are not a model here.

What they agree on: the library is a static archive for iOS and a
shared library for Android; the foreign language reaches it through the
C ABI; a binding generator over that is a separate, later tool; and
the system's own toolchain (Xcode's clang, the NDK's clang) does the
compiling. Where they differ is how a runtime starts and how a call
from a thread the runtime does not own is run.

## The design

### A library build mode

```
deox build -buildmode=c-archive -o libgreet.a ./greet
deox build -buildmode=c-shared  -o libgreet.so ./greet
```

Go's spelling, which SPEC §9.1 already cites, so that a reader who
knows one knows the other. The default, `-buildmode=exe`, is today's
build. `c-archive` writes a static archive of the program's units and
the runtime's objects; `c-shared` a shared library (`.so`, `.dylib`),
everything compiled position-independent. Both write a header beside
the library, `libgreet.h` for `-o libgreet.a`, declaring each exported
function and value with C's standard types (`int32_t`, `double`,
`void *`, the `@c` structs it names) and nothing of the runtime's.
A program links at most one deox `c-archive`, which carries the
runtime: a second fails to link, and the linker names
`deox_one_c_archive_per_program_build_the_others_c_shared` among what
it finds twice (#2274). Two deox libraries in one process are built
`c-shared`, each with a runtime of its own.

The package built is any package with at least one `@export`. A `main`
in it is refused: a library has no entry point of its own, and a `main`
that never runs would be a lie. Both are driver errors with their fix:

```
deox build -buildmode=c-archive: greet has a main function, and a library has none; remove it, or build an executable without -buildmode
deox build -buildmode=c-archive: greet exports nothing, so C could call nothing in the library; add @export("name") to the functions C calls
```

A test of the package is `deox test`, as for any package. The library
is what `deox build` writes; nothing else changes.

### Starting the runtime

The runtime starts on the first call into the library: every exported
function's C face begins with `dx_lib_enter()`, which is a
`pthread_once` of `dx_lib_start` and a load once it has run. That
starts the scheduler as `dx_run` does, but with every worker on a
thread of its own, none on the caller's, and no main task: it runs the
packages' initialisers as one task and waits for it, then returns.
Nothing ends the process when no task is left; the library lives as
long as the process that loaded it. An initialiser that calls C which
calls one of the library's exports back would wait in that once for
the start that waits for it, for ever: an export entered from the
initialisers' own task panics instead, saying so (#2273,
`TestLibInitCallsBack`). A task the initialisers started waits for
the start to end and then runs, as before. When the initialisers join
the group of a task that waits so, in either order, the program
panics: each side, the task coming to wait and the initialisers
coming to join, looks for the other under one lock (#2293). A task
cannot park in a callback C made during its own foreign call, its
stack holding C's frames, so a park on the start's end in place of
the once is no way out. What still waits for good is the initialisers
waiting on a channel such a task would send on, a thread of C's they
start and join that calls the library back, and a task started by
such a task rather than by the group they join.

Not a constructor, as Go has. Work in a static initialiser runs before
the app's `main`, in an order the app does not choose, and Apple asks
that it be kept to nothing. Not an explicit `greet_init()`, as Nim has:
it is a call the host can forget, and every export would still have to
check it. The cost of the lazy start is one load and a branch a call.

`os.args()` is empty in a library, `os.exit` ends the app as it ends a
program, and a panic aborts the app with its message and trace on
standard error, which on Android is logcat's and on iOS the device
log. A panic does not cross into Swift or Kotlin as an exception: as in
Go and in Rust (where unwinding out of an `extern "C"` function aborts),
the boundary is the end. One case runs more than the panicking call's
own cleanups: an export the host calls from inside a callback that
another export made runs, as it panics, the cleanups of that outer
export too, across the host's frames between them, which never resume
(#2391); then the app aborts.

### A call from a thread the runtime did not start

Swift's main thread, a Grand Central Dispatch queue and a Kotlin
coroutine dispatcher all call from threads that are not workers. Today
such a call runs on a borrowed stack on the calling thread, which is
right for code that never parks and wrong for code that does: there is
no task to park and no worker to switch to. A library has to run both.

The rule:

- A call from a worker (C called back into the library while a task
  was in a foreign call) is `dx_callback_call`, unchanged.
- A call from any other thread to a function the checker has inferred
  `@noblock` (docs/effects.md, step 1: nothing it reaches parks) runs
  on the calling thread, on its borrowed stack, as today. This is the
  common case of a library (parse, hash, compress, encode) and it costs
  a stack switch.
- Any other call is handed to the scheduler: the C face makes a task of
  the thunk, readies it, and waits on a semaphore of the calling
  thread's until the task has finished and stored its result. Parking,
  task scopes and groups, channels, sockets and timers all work in it, since it is a
  task like any other. It costs a wake-up of a worker and of the
  caller, which step 2 measured at 100 µs and more on macOS.

A program that calls a parking export in a tight loop from Swift pays
that every time; one that wants better calls a function that does the
loop. Running the task on the calling thread itself, as Go's `needm`
does, would save the hand-off and is an open question below: it needs
a task that is bound to a thread, which the scheduler does not have.

The calling thread blocks for the call's length either way. Calling a
library function that does network I/O from iOS's main thread freezes
the interface, as it would in C; Swift's `Task.detached` or a
background `DispatchQueue` is the answer there. The sample app's
tests call from threads of their own, with `Thread.detachNewThread`.

### What a library must not do to its host

A program owns its process; a library shares one. In both library
modes the runtime:

- does not set `SIGPIPE` to ignored (a program does, `dx_os_init` in
  `deox_os_posix.c`) but asks each socket not to raise it
  (`MSG_NOSIGNAL` on Linux and Android, `SO_NOSIGPIPE` on Darwin);
- installs no handler for a signal the program did not ask for. In a
  library the task dump's is armed only when `DEOX_TASKDUMP` names a
  signal (#2375), so the host's `SIGQUIT`, ART's thread dumps
  included, stays the host's; a program arms it on `SIGQUIT` by
  default. `SIGPROF`'s is installed when a CPU profile is started or a
  dump is taken, both asked for, and stays installed after. For a
  signal it asks for with `os.notify`, its handler replaces the
  host's, an app's own crash reporter included, and does not chain to
  it (`dx_rt_signal_notify` in `deox_os_posix.c` keeps no previous
  action; not done, step 2), and nothing puts the host's back. It
  installs none for `SIGSEGV`, which Android's runtime takes for its
  own null checks, and none at start: a host's actions are the same
  after its first calls as before (TestLibrarySignals, and
  TestAndroidLibrary on the emulator);
- reads its `DEOX_*` variables as a program does, which an app never
  sets.

### The targets

New systems, as Go has them, each implying the one it runs on:
`android` is `linux` too, `ios` is `darwin`, and `iossimulator` is
`ios` and so `darwin` (decided on #84; see "Open questions"). The
system is in the triple, the sysroot and the objects, so it is in the
target's name and in every cache key.

| Target | Triple | Toolchain |
|---|---|---|
| `android/arm64` | `aarch64-linux-android29` | the NDK's clang, from `$ANDROID_NDK_HOME` |
| `android/amd64` | `x86_64-linux-android29` | the same, for the emulator |
| `ios/arm64` | `arm64-apple-ios15.0` | `xcrun --sdk iphoneos clang` |
| `iossimulator/arm64` | `arm64-apple-ios15.0-simulator` | `xcrun --sdk iphonesimulator clang` |

Android is Linux with bionic: epoll, `/proc` and the system calls of
`std/os/*_linux.dx` are the same, and what differs is the C library's,
which SPEC §8.5 already gives to the runtime ("what differs by C
library is the runtime's business, in C, where the preprocessor
knows"). iOS is Darwin with another SDK: kqueue, the arm64 context
switch and `dladdr` are macOS's. So `_linux` files build for Android
and `_darwin` files for iOS, as Go has it, and `@build(os == "linux")`
holds on Android. What a phone does not have is the runtime's, under
`__ANDROID__` and `TARGET_OS_IPHONE`:

- no `/tmp` on Android: `os.temp_dir()` is `$TMPDIR` when set, which an
  app's process has, and its fallback, `system_temp_dir` in
  `std/os`, asks the runtime there rather than saying `/tmp`
  (`/data/local/tmp` for a test binary run through adb);
- `getrandom` is API 28 on bionic and `getentropy` iOS 10, both below
  the minimums above;
- `posix_spawn` exists on both and fails in the sandbox: `process`
  returns the error, it does not need to be absent;
- the panic trace reads symbols with `dladdr` on both, and Android's
  `liblog` gets the message as well as standard error, since an app's
  standard error goes nowhere by default.

The driver finds the toolchain as it finds the others, and its
preflight says what is missing: no NDK (`$ANDROID_NDK_HOME` unset, or
the path to set), no Xcode or no iOS SDK (`xcode-select --install` is
not enough: the Command Line Tools have no iOS SDK). `zig cc` is not
used for these, since zig carries neither SDK.

`deox test -target android/amd64` runs the test binary in a
running emulator through `adb push` and `adb shell`, as Go's
`go_android_exec` does, and `deox test -target iossimulator/arm64`
through `xcrun simctl spawn booted`. Every other test of a target that
does not run here stays refused.

Packages that bind a system library are the exception. `link "ssl"`
finds no OpenSSL on either system: iOS has none and Android's
BoringSSL is private. `https`, `wss` and what else binds OpenSSL do
not link for a phone until an OpenSSL built for it is given with
`$DEOX_OPENSSL_DIR`, which the driver already reads; the error at the
link says so.

### The sample apps

`examples/mobile/` holds one app per platform, built in CI:

- **iOS:** a SwiftUI app and its XCTest, in an Xcode project that
  links `Greet.xcframework`, made with `xcodebuild -create-xcframework`
  from the device and simulator archives. Swift imports the generated
  header through a module map and calls the exports directly; strings
  cross as a pointer and a length.
- **Android:** a Kotlin app and its instrumented test, a Gradle build
  that packages `libgreet.so` under `jniLibs/arm64-v8a` and
  `jniLibs/x86_64`. Kotlin calls JNI, so the library's exports are
  named as JNI looks them up, `Java_org_deox_greet_Greet_add`, taking
  `*mut ffi.c_void` for the `JNIEnv *` and the class: no C between
  them. A string in or out goes through `JNIEnv`'s functions, called
  from deox through the function table, which a small package in
  the example wraps.

CI builds the iOS app and runs its XCTest on a simulator on a macOS
runner, and builds the Android app and runs its instrumented test on an
x86-64 emulator on a Linux runner. Both are jobs that report without
failing the workflow until they have been seen to pass, as the macOS
and FreeBSD jobs were (SPEC §10's table).

### How far to go

This sketch stops at libraries. A deox user interface on a phone is
a toolkit binding (UIKit through the Objective-C runtime, Android's
views through JNI), each a large library outside std, and #85 is
deciding the same question for the desktop. The sample apps' interfaces
are Swift and Kotlin; deox is the logic under them, which is how
Go, Rust and C reach phones today.

A binding generator, gomobile's `bind` or uniffi, is not in it either.
The header is generated; the Swift and Kotlin over it are written by
hand in the examples. A generator would read the same exports and is a
tool for after the exports have been used enough to know what they
should carry (strings, lists, errors, callbacks).

## Alternatives not taken

- **`linux-android` and `darwin-ios`, spelt as `linux-musl` is.** The
  same file selection by another road, but the part after the hyphen
  has meant the C library until now, and iOS is not a C library of
  macOS. Proposed in the first version of this sketch; Go's spelling,
  a system that implies another, was chosen instead.
- **New systems that do not imply the others, as Rust has.** Every
  `_linux` file of std would need an `_android` twin or a condition,
  for no difference in what they do.
- **Running every foreign call on the scheduler.** Correct, and a
  hand-off for each call of a hash function from Swift.
- **Running every foreign call on the calling thread.** Fast, and
  wrong for any function that parks.
- **A constructor, or an explicit init function.** See "Starting the
  runtime".

## How it would be built

Each step stands alone, with its own test:

1. **`-buildmode=c-archive` on the hosted targets.** The flag, the
   archive (`ar rcs` of the units and the runtime's objects), the
   header, the two refusals; `dx_lib_enter` and `dx_lib_start` in
   `runtime/deox.c`; a C face for each export that enters the
   library and hands a call from a thread that is not a worker to the
   scheduler, every call, `@noblock` or not. Touches `cmd/deox`
   (`main.go`, `flags.go`), `internal/cgen` (`placement.go`, a library
   entry in place of `emitMain`, the header) and the runtime. Test:
   `TestCArchive` in `cmd/deox`: a C host links `libgreet.a`, includes
   `libgreet.h` under `-Wall -Werror -pedantic`, and calls an export
   that computes, one whose package initialiser set a value it reads,
   and one that spawns tasks and receives from a channel, from its main
   thread and from four threads of its own at once; under both
   backends; each refusal with its message whole.

   *Done.* `deox build -buildmode=c-archive` (flags.go, `libcmd.go`)
   checks that the package has no `main` and exports something, sets
   `Info.Library`, compiles the runtime and the units with `-DDX_LIB=1`,
   which keeps their objects apart from a program's in the cache, and
   archives them with `ar rcs` (`$AR`, `zig ar` or `llvm-ar` across
   targets) where a program would be linked. Both generators write
   `dx_lib_inits`, the packages' initialisers, in place of `main`
   (`emitLibEntry`). `LibraryHeader` (`internal/cgen/header.go`)
   spells numbers in `<stdint.h>`'s names, ffi's types in C's, raw
   pointers (`*T` as `const T *`), `extern "c" fn` as typedefs and `@c`
   structs with their attributes, and refuses anything else with what
   it takes. In the runtime, `dx_run` is cut in three, the stacks'
   sizes (`dx_stack_sizes`), the scheduler's state (`dx_sched_init`)
   and a worker's thread (`dx_worker_start`), so that `dx_lib_start`,
   under a `pthread_once` that `dx_callback_call` enters first, starts
   every worker on a thread of its own and runs `dx_lib_inits` as a
   task. A call from a thread with no task is `dx_lib_handoff`: a task
   of the call, readied on the global queue, and a condition variable
   the caller waits on. The export's C face, which already went
   through `dx_callback_call`, did not change; under the LLVM backend
   it was never written, since that generator did not seed the
   exports, and now does. Tested by `TestCArchive` and
   `TestCArchiveRefused` in `cmd/deox/carchive_test.go`, the library in
   `testdata/carchive/greet` and the host in `testdata/carchive/host.c`:
   the header compared whole and compiled under `-Wall -Werror
   -pedantic -std=c11`, an exported value, a `@c` struct by pointer, a
   table the initialiser made, and four tasks over a channel, called
   from the main thread and from four threads at once, under both
   backends; the refusals of a `main`, of no export, of a tuple
   parameter, of `-cover`, of a freestanding target, of `c-shared` and
   of an unknown mode.
2. **The `@noblock` fast path, and the library's manners.** A call to an
   export inferred `@noblock` runs on the calling thread; `SIGPIPE` left
   alone in a library. Test: the C host of step 1 calls a `@noblock`
   export a million times from four threads and checks on which thread
   each ran; a benchmark of the call against the hand-off; a library
   that writes to a closed socket leaves the host's `SIGPIPE` handler
   as it was.

   *Done.* An export the checker infers `@noblock` has a C face that
   enters through `dx_callback_noblock` in a library
   (`exportFunc`, `internal/cgen/placement.go`), and every other
   through `dx_callback_call` as before; both are
   `dx_callback_enter` in `runtime/deox.c`. "As today" turned out not
   to be enough: the borrowed stack had no task, so the first function
   with a cleanup frame, or a cycle root, read a worker that was not
   there. A thread of C's own now runs such a call as a guest
   (`dx_guest_call`): a worker and a task of the thread's own, made at
   its first call and kept, known to no scheduler, holding no proc,
   with `callback` at 1 so that a park panics as in any callback and
   what it spawns goes to the global queue. This holds in a program
   too, where a thread of C's own calling an export crashed on the
   same read. Under the guest's foreign call, a call into an export
   that may park is handed off as from any thread of the host's. In a
   library `dx_os_init` no longer ignores `SIGPIPE`; `dx_lib_start`
   blocks it on the calling thread while it makes the runtime's
   threads, which inherit the mask (`dx_os_lib_threads`), so on Linux a
   write on one of them gets `EPIPE` and the signal stays pending
   there. That was not enough on Darwin, where a socket's `SIGPIPE` is
   sent to the process and reached the host's handler on its main
   thread: every connection the runtime makes or accepts sets
   `SO_NOSIGPIPE` (`dx_conn_opts`), in a program as well. Tested by
   `TestCArchive` in `cmd/deox/carchive_test.go`, under both
   backends: the host of step 1 installs a `SIGPIPE` handler, calls
   `greet_where`, which owns a list and returns the thread it ran on,
   a million times over four threads and checks each answer against
   `pthread_self`, checks that `greet_where_task`, which passes a
   value through a channel, did not run on the caller's thread, and
   has `greet_closed_write` write to a connection whose peer closed
   until the write fails, with the handler still the host's and never
   run. `BenchmarkCArchiveCall` has the host time both calls: on an
   Apple M5 a call on the calling thread is 47 ns, and one handed to
   the scheduler 100 to 130 µs, the wake-up of a worker parked on a
   condition variable and then of the caller (see "Running a parking
   call on the calling thread"). Not done: chaining to a host's handler
   for a signal the program subscribed to (`os.notify`), which no test
   of this step needed: the program's handler replaces the host's.
3. **`-buildmode=c-shared`.** Position-independent objects, the runtime
   included, under a cache key of their own; the shared library and its
   header. Test: a C host that `dlopen`s `libgreet.so` (`.dylib` on
   macOS) and calls the exports of step 1; two libraries built from
   different packages loaded into one host, each with its own runtime.

   *Done.* `deox build -buildmode=c-shared` writes `libNAME.so`, or
   `libNAME.dylib` on Darwin, and the header of step 1, less the
   comment on what to link with. Its objects are those of a static
   library, compiled with `-DDX_LIB=1`, and on ELF always with
   `-fPIC`, hardened or not (Darwin's code always is): a hardened
   static library already had it, so the two share their objects in
   the cache, and a shared library built with `-hardening=off` has
   objects of its own. `writeShared` (`cmd/deox/libcmd.go`) links them
   with `-shared` and a soname, or `-dynamiclib` and an
   `@rpath/` install name, and with the hardening of a program's link
   but `-pie`. What it makes visible is the exports and nothing else,
   a version script on ELF and an exported symbols list on Darwin
   (`cgen.LibraryExports`): without it, a second library loaded with
   `RTLD_GLOBAL` would have its runtime's calls bound to the first
   one's, and its initialiser never run. A C function the library
   declares and does not define is the host's, found when it is
   loaded, on ELF by default and on Darwin with `-undefined
   dynamic_lookup`. A DLL is not built: `-target windows/...` is
   refused, with `c-archive` as the way. Tested by `TestCShared` in
   `cmd/deox/cshared_test.go`, under both backends: the host of step 1
   linked against `libgreet` runs as it does with the archive, and
   `testdata/cshared/host.c` `dlopen`s `libgreet` and
   `testdata/cshared/tally`, another package with an initialiser and an
   export that parks, calls both from its main thread and four of its
   own, and finds no runtime symbol in either; `TestCSharedRefused`
   checks the refusals.
4. **`android/arm64` and `android/amd64`.** The target, the
   NDK toolchain and its preflight, the runtime's bionic corners,
   `deox test` through adb. Test: the selection and toolchain tables
   of `cmd/deox/target_test.go`; every example cross-built where the
   NDK is installed; in CI, std's tests and the examples' selftests run
   in an x86-64 emulator.

   *Done.* `android` is a system of `internal/target`, paired with
   `amd64` and `arm64`, and `Implies` makes it `linux` as well:
   `Target.IsOS` is what file selection and `@build` ask
   (`internal/checker/module.go`), so every `_linux` file of std builds
   for it unchanged and `deox check -target android/arm64` says of each
   package of std what it says for `linux/arm64`. The triple is
   `ARCH-linux-android29`, `target.AndroidAPI` fixed. The driver builds
   with the NDK's clang (`ndkClang`, `cmd/deox/target.go`), which links
   with lld by itself, archives with the NDK's `llvm-ar`, and its
   preflight refuses a build with no `$ANDROID_NDK_HOME`, saying where
   an NDK is installed, and checks that the headers are Bionic's at API
   29. What Bionic does not have at 29 is the runtime's, under
   `__ANDROID__`: the chdir action of `posix_spawn` is API 34, so a
   child given a directory is forked, and changes directory and execs
   itself, its error before the exec coming back through a pipe
   (`dx_android_spawn`); Bionic's `posix_spawnp` reports a command it
   cannot run as a child that exits with 127, so the command is looked
   for on `$PATH` first and one that is nowhere is `ENOENT`
   (`dx_android_find`); a panic's message is written to liblog too
   (`dx_panic_log`, and `-llog` in `LDFlags`). `system_temp_dir` is
   `/data/local/tmp` there (`std/os/tempdir_android.dx`) rather than a
   question to the runtime. `getrandom`, `getauxval` and `dladdr` are
   below 29, and an amd64 build keeps frame pointers for the trace, as
   on every x86-64 system without glibc. `deox test -target
   android/ARCH` builds the tests with the NDK and runs each through
   adb (`internal/testrun/android.go`) in a copy of the package's
   directory under `/data/local/tmp`, with a `$TMPDIR` of its own;
   `scripts/adb-run.sh` runs a program so for `scripts/selftests.sh`.
   Tested by `TestTriples`, `TestSelectToolchain` and `TestTargetErrors`
   in `cmd/deox/target_test.go`, `TestFileSelectionMatrix` and
   `TestBuildConditionMatrix` in `internal/checker/target_test.go`,
   `TestAndroidWithoutNDK`, and `TestAndroidExamples`
   (`cmd/deox/android_test.go`), which builds every example for both
   targets and `testdata/carchive/greet` as a shared and a static
   library, and checks each file's machine and loader. The `android`
   job of `ci.yml` runs that test with the runner's NDK, starts an
   x86-64 emulator of API 29 from its SDK, and runs std's tests and the
   examples' selftests there (`scripts/test.sh ci-job android`, then
   `ci-job android-emulator`). It reported without failing the workflow
   until it had been seen to pass; since 8 December its failure fails
   "all checks". Its first runs had every example
   built for both targets, every example's selftest and 91 of std's
   107 packages pass in the emulator; of the others, those that link
   OpenSSL or SQLite (no Android build of either), make hard links
   (which a shell's process may not under `/data/local/tmp`), need
   64-bit integers of the emulator's Vulkan or a `SIGWINCH` of its
   console are skipped there, by name, in `scripts/test.sh`, and
   `std/os/process` failed until the two fixes above, checked on Linux
   with the Android path forced on.
5. **`ios/arm64` and `iossimulator/arm64`.** The targets, the
   `xcrun` toolchain and its preflight, the runtime's iOS corners,
   `deox test` through `simctl`. Test: the tables of step 4; on the
   macOS runner, std's tests and the examples' selftests run in a
   simulator, and the device archive is built and linked.

   *Done.* `ios` and `iossimulator` are systems of `internal/target`,
   arm64 alone: `ios` implies `darwin` and `iossimulator` implies
   `ios`, so `IsOS` follows the chain and `Family` is where it ends,
   which is what the object format and the linker's flags go by
   (Mach-O, `-dead_strip`, a dylib, no `-pie`). `deox check` says of
   each package of std for both what it says for `darwin/arm64`. The
   triples are `arm64-apple-ios15.0` and its `-simulator`,
   `target.IOSVersion` fixed. The driver builds with `xcrun --sdk
   iphoneos|iphonesimulator clang` (`iosSDK`, `cmd/deox/target.go`) and
   archives with the SDK's `ar`; its preflight asks xcrun for the SDK
   and says, when there is none, that the Command Line Tools have no
   iOS SDK and how to get Xcode's iOS platform, then checks the headers
   are iOS's or the simulator's (`TARGET_OS_SIMULATOR`). The iOS SDK
   marks posix_spawn's chdir action unavailable, so a child given a
   directory is forked there as on Android (`dx_fork_spawn`, now under
   `DX_SPAWN_NO_CHDIR` for both, and with `pipe` and `FD_CLOEXEC`,
   `pipe2` being iOS 27's); the sandbox of an app on a device refuses
   to spawn at all, and that is the error then. A shared library is
   linked without `-undefined dynamic_lookup`, which iOS deprecates:
   what it calls is linked with it. `deox test -target
   iossimulator/arm64` runs the package's tests in the booted simulator
   through `xcrun simctl spawn` (`internal/testrun/device.go`, where the
   Android runner now shares the build and the loop), all in one process
   unless `DEOX_TEST_BATCH=0` (a launch is half a second, #2203; a test
   that ends the process has its verdict, the rest run in another), which starts it
   elsewhere than the package's directory: a test binary enters
   `$DEOX_TEST_DIR` first when it is set (`emitTestMain`), and simctl
   passes it as `SIMCTL_CHILD_DEOX_TEST_DIR`. simctl's path and the
   booted simulator are found once a process, or taken from
   `$DEOX_SIMCTL` and `$DEOX_SIMULATOR` (a UDID) when the run found them
   itself, as scripts/test.sh does once for all of std's packages
   (#2203). No booted simulator is
   an error that says how to boot one; a test of `ios/arm64` itself is
   refused, as a device is not reached. Tested by the tables of step 4
   (`TestTriples`, `TestSelectToolchain`, `TestTargetErrors`,
   `TestFileSelectionMatrix`, `TestBuildConditionMatrix`) and by
   `TestIOSExamples` (`cmd/deox/ios_test.go`), which builds every
   example for both targets, `testdata/carchive/greet` as an archive
   and `testdata/cshared/tally` as a dylib, and checks that each is
   arm64 Mach-O whose `LC_BUILD_VERSION` names the target's platform
   and iOS 15.0. The `ios` job of `ci.yml`, on the macOS runner, runs
   that test, boots an iPhone simulator and runs std's tests and the
   examples' selftests there (`scripts/test.sh ci-job ios`, then
   `ci-job ios-simulator`); it reports without failing the workflow
   until it has been seen to pass. This machine had no simulator
   runtime installed, so the simulator half is known only from CI.
6. **The sample apps.** `examples/mobile/ios` and
   `examples/mobile/android` as above, and their CI jobs. Test: the
   apps' own tests, run in the simulator and the emulator.

   *Done.* `examples/mobile/greet` is the library under both apps, a
   package with a module of its own: C exports that Swift calls
   through the generated header, a string in as a pointer and a length
   and out into a buffer the caller gives, its length the result; and,
   on Linux, Android among them, JNI exports named as JNI looks a
   native method up (`Java_org_deox_greet_Greet_hello`), whose strings
   cross through the `JNIEnv`'s table, read in deox by
   `greet/jni` as a `@c` struct of function pointers, with no C
   between them. A `JNIEnv` is its thread's, so the JNI path must run
   on the thread Java called it on, which only a `@noblock` export
   does; its calls are values read from memory, which kept no effect,
   and the table's fields are now `@noblock extern "c" fn` types, the
   effects on a C function pointer type that the checker took for
   this step (docs/effects.md, "Foreign functions and builtins"). ffi's
   builtins are declared `@noblock`, and its casts `@noalloc` as well,
   which none of them ever broke. A named type over a C function
   pointer type did not build before either, under either backend.
   `examples/mobile/ios` is a SwiftUI app and its hosted XCTest in an
   Xcode project written by hand, linking `Greet.xcframework`, which
   `ios/build.sh` makes with `xcodebuild -create-xcframework` from the
   archives for `ios/arm64` and `iossimulator/arm64`, each header beside
   a module map that names it `CGreet`; the device build is linked
   without signing. `examples/mobile/android` is a Kotlin app with
   plain views and its instrumented test, a Gradle build (AGP 8.13,
   Kotlin 2.0, API 29 to 35) that packages `libgreet.so` for
   `arm64-v8a` and `x86_64`, which `android/build.sh` builds as shared
   libraries. `scripts/test.sh ci-job ios-app` and `ci-job
   android-app` run the library's own tests and each app's
   `build.sh test`, at the end of the `ios` and `android` jobs of
   ci.yml, after the simulator's and the emulator's std tests; the
   `ios` job still reports without failing the workflow, and the
   `android` job fails it. Tested by the apps'
   tests, five each, which call every export from the test's thread
   and from eight threads of their own, and on Android through the
   activity on the main thread as well; by `TestMobileLibrary` (cmd/deox), whose C host calls
   the library as the apps do under both backends, and on Linux
   counts the calls of its own `JNIEnv`'s functions made on another
   thread than the native method's, none; and by `TestAndroidExamples`,
   `TestIOSExamples` and `TestWindowsExamples`, which build
   `examples/mobile` as the library it is. The first run of both apps,
   on pull request #424, built the iOS app for a device and the
   simulator and passed its XCTest in an iPhone simulator, and built
   the Android app and passed its instrumented test in the x86-64
   emulator of API 29.

## Open questions

- **Target names.** *Settled on #84:* Go's, `android/ARCH` and
  `ios/ARCH`, new systems that imply `linux` and `darwin` for file
  selection and `@build`, rather than `linux-android` and `darwin-ios`
  after `linux-musl`, whose hyphen has meant the C library. The
  simulator is `iossimulator/arm64`, a system that implies `ios`:
  Go has no system of its own for it and tells it apart by the SDK,
  but here the SDK is in the target's name, as it is in the triple.
- **Minimum versions.** *Settled on #84:* fixed, Android API 29
  (Android 10, the first with ELF thread-local storage, which the
  runtime's `__thread` variables want in a shared library; below it
  the NDK emulates them, more slowly) and iOS 15, which covers every
  device Apple still updates. No flag lowers them.
- **Running a parking call on the calling thread.** A task bound to a
  thread, whose park waits on the thread's semaphore and whose waker
  signals it, would remove the hand-off, as Go's `needm` does, at the
  cost of a second kind of task in the scheduler. Step 2's benchmark
  measured a hand-off at 100 to 130 µs on macOS, against 47 ns for a
  call on the calling thread: far more than the few microseconds
  guessed above, and enough to matter for a parking call made per
  frame or per item. Spinning a worker briefly for a host's call, or a
  thread-bound task, would each cut it; which is a question for
  whoever first needs it.
- **Passing more than numbers.** Strings, byte buffers and owned values
  across the boundary need a convention: a pointer and a length in, a
  value C frees with a generated `greet_free` out. Settling it is the
  first thing a binding generator needs. The sample apps did without
  one: a string goes out into a buffer the caller gives, and the
  caller calls again with a larger one when the result says it did not
  fit, which costs Swift a loop and the library a second computation;
  on Android the `JNIEnv` makes the string, which no other host has.
- **Stopping.** A library never stops its runtime. On ELF targets a
  shared library is linked with `-z nodelete`, so it stays loaded once
  opened: a host's `dlclose`, a plug-in host's on a rescan, leaves it
  mapped, its threads still running (#2272). On macOS, whose linker has
  no such flag, a deox dylib was measured to stay mapped after
  `dlclose` as well (TestCSharedUnload on the apple workflow), for a
  reason that is dyld's: nothing in the library asks for it, and a
  later macOS that unloads it turns that test red. Unloading a library
  for real would need the workers ended first, with no task parked and
  no C thread inside the runtime.
