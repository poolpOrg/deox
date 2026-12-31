# Audio: a design sketch

Status: built, in seven steps: this page, `std/audio` on ALSA and
CoreAudio, bounded time under `@realtime` (#539), a CLAP plug-in in
examples/clap, output and input on Android through AAudio (#742), and
examples/tone.dx, which plays on all three. Each *Done* paragraph says what was built and how it
is tested. It was written to find out whether a deox program can
make and take sound through the system's own API, with the audio
callback checked by `@realtime` from its first line to the last, and
whether a plug-in in deox can run inside another program's audio
thread: both can.

Issue: [#464](https://github.com/poolpOrg/deox/issues/464).

## Why

The site tells an audio or DSP engineer two things deox does not
do yet (htdocs/for-you.html, htdocs/security.html): std has no audio
I/O and no plug-in format, so a program binds PortAudio, CoreAudio or
JACK through their C headers; and `@realtime` refused locks, system
calls and allocation but not a loop that never ends.

The second is closed: step 3 below made time part of `@realtime`
(#539). The first is what this page is for. The checker can already
prove what an audio callback must not do (docs/effects.md), and the
FFI can already be called from a thread of C's own (SPEC §9). What is
missing is the piece between them: a stream that a program opens with
a callback, on macOS and Linux, without writing C and without a
dependency to install.

## How others do it

- **PortAudio** and **RtAudio** put one C (or C++) API over each
  system's: a stream opened with a callback that fills a buffer of
  frames, on a thread the library or the system owns. PortAudio also
  has a blocking `Pa_WriteStream` for programs that would rather push.
  Nothing checks what the callback does.
- **miniaudio** is the same idea in one C file: a `ma_device` with a
  data callback, and backends for CoreAudio, ALSA, PulseAudio,
  PipeWire, JACK, WASAPI and more, chosen when the device starts.
- **JUCE** (C++) has an `AudioIODeviceCallback` whose method the
  device calls with input and output channels; its documentation asks
  the callback not to allocate, lock or wait, and leaves keeping that
  to the programmer.
- **cpal** (Rust) opens a stream with a closure that is `FnMut(&mut
  [T], &OutputCallbackInfo) + Send + 'static`, on ALSA (and JACK),
  CoreAudio and WASAPI. `Send` is what keeps it sound to move the
  closure to the audio thread; that it does not allocate is left to a
  test-time crate, `assert_no_alloc`, which aborts when the global
  allocator is entered on that thread.
- **Clang 20** has function effects, `[[clang::nonblocking]]` and
  `[[clang::nonallocating]]`, checked where the attributes are written
  (`-Wfunction-effects`), and a RealtimeSanitizer
  (`-fsanitize=realtime`) that aborts when a function so marked calls
  `malloc`, a lock or a system call at run time. Neither bounds a
  loop.
- **CLAP**, the plug-in format Bitwig and u-he published in 2022, is a
  C ABI in a header under the MIT licence: a shared library exports
  `clap_entry`, and the host calls a plug-in's `process` on its audio
  thread with the buffers and the events of that block (notes and
  parameter changes among them). VST3 is a C++ COM-like ABI under its
  own licence, and AU is Apple's.

What deox can add is what none of these check: that everything
the callback reaches keeps the audio thread's rules, through every
call, std and C included, and that its loops end.

## The idea

A stream is opened with a state the program moves into it and a
method that renders into a buffer. The method is `@realtime`, as the
interface that names it declares, so the checker refuses anything in
its reach that allocates, frees, panics, parks, takes a lock, moves a
shared count, makes a system call or loops without a bound
(docs/effects.md, "What each effect refuses", and "Bounded time"):

```
import "std/audio"
import "std/math"
import "std/time"

struct Sine : audio.Render {
    phase: float,
    step: float,
}

@realtime
fn (s: mut Sine) render(out: mut []f32, channels: int) {
    for i in 0..out.len() {
        out[i] = (0.2 * math.sin(s.phase)) as f32
        s.phase += s.step
        if s.phase > 2.0 * math.pi { s.phase -= 2.0 * math.pi }
    }
}

fn main() -> Result[(), audio.Error] {
    let cfg = audio.Config{rate: 48000, channels: 1}
    let stream = audio.output(cfg, Sine{phase: 0.0, step: 2.0 * math.pi * 440.0 / 48000.0})?
    time.sleep(2 * time.second)
    stream.stop()
    return Ok(())
}
```

The names are the sketch's; step 2 settles them. What matters is the
shape:

- **The state is moved in.** `audio.output[R: Render + shareable](cfg,
  r: R) -> Result[Stream[R], Error]` takes the state as its owner
  and gives it to the audio thread, as a task group gives a task what
  its closure captures (SPEC §6.3). The callback borrows it, `mut`,
  for each buffer: a borrow moves no count, so `@realtime` keeps. `stop` waits
  for the device to stop and hands the state back, with whatever the
  callback left in it.
- **The interface carries the effect.** `interface Render {
  @realtime fn render(mut, out: mut []f32, channels: int) }`, so a
  type is a `Render` only if its method keeps `@realtime`, checked
  where it claims the interface (docs/effects.md, "Generics, function
  values and interfaces"). `Capture` takes `input: []f32` and `Duplex`
  both.
- **Samples are `f32`, interleaved.** Every system can give `f32`; a
  device that wants `i16` or `i32` is converted to inside std, after
  the callback returns. A slice is a pointer and a length, which is
  what CoreAudio and ALSA hand over, so no copy is made on the way in.
- **The rest of the program talks to the callback through atomics.**
  A gain, a frequency or a note is a value the UI sets and the
  callback reads. `audio.Param` is an `f32` kept in an atomic `u32`
  (`std/atomic`'s operations, which are `@realtime`), and
  `audio.Ring[T: trivial]` a ring of a fixed capacity, made before the
  stream starts, with one producer and one consumer, whose `push` and
  `pop` are `@realtime` and never wait: a full ring refuses, an empty
  one gives `None`. Either end may be the audio thread.

## Bounded time under `@realtime`

"Bounded time" cannot mean a time in microseconds: that depends on
the machine, its caches and what else runs on it, and no checker in
reach of this project computes a worst case. It means what the
checker can prove from the source, which is what an audio programmer
otherwise checks by reading: everything the callback reaches ends, in
a number of steps fixed by its inputs.

- A `for` over a range or a collection runs as many rounds as the
  range or the collection has, so it is bounded. In a callback that
  is almost always the buffer: `for i in 0..out.len()`.
- A `while`, a `while let`, a `loop` and a `for` over an iterator are
  refused, as nothing in them bounds the rounds. `@bound(n)`, written
  before the loop, is the way out: a promise of at most `n` rounds,
  `n` a constant.
- Recursion was already refused under `@nopanic`, which `@realtime`
  implies, since the stack check it needs can panic. `@bound(n)`
  before a function lets it call itself at most `n` deep, and its
  stack bound counts `n` frames (a gap, as of 31 December 2026, #2418:
  a callee inlined into such a body is counted once but paid at every
  level; docs/effects.md, "Stacks"); two functions calling each other
  stay refused.
- A `@bound` is trusted as a builtin's effects are, and checked where
  the tests run: `deox test -effects` counts a loop's rounds and a
  function's depth and aborts past the bound, naming the function and
  the line.

The cost of a round is not bounded, only that there are finitely many
of them, and the buffer's length is a run-time value. What the
callback costs on a given machine is measured, not proven; an open
question below asks whether `deox test -effects` should measure it.

## The thread the callback runs on

The callback runs on a thread C made, not on a worker. SPEC §9 already
covers that: a call from a thread of C's own, outside any task, runs
as a guest, on a task-sized stack and in a task context the thread
keeps for its next call, and cannot park. Two things change for audio:

- **The first call allocates.** The runtime makes the guest's worker
  and its stack at a thread's first call (`dx_guest_call` in
  `deox.c`), which is an allocation and an `mmap` on the audio thread,
  at the moment the first buffer is due. Step 2 makes the guest before
  the device starts and lets the first call adopt it, so that no call
  from the audio thread allocates, the first included. The guest is
  freed when its thread exits, by a key's destructor; before, each
  stream's thread left its guest behind, which LeakSanitizer reported
  of the input stream (`TestGuestsGoWithTheirThreads`, cmd/deox).
- **The thread's priority is the system's.** CoreAudio's I/O thread is
  a real-time thread already. On Linux a thread std makes is not:
  step 2 asks for `SCHED_FIFO` with `pthread_setschedparam`, which
  needs `RLIMIT_RTPRIO`, and keeps the normal priority when refused,
  which `Stream.realtime()` reports.

The callback is `@nopanic` by `@realtime`, so its stack bound is known
(docs/effects.md, "Stacks"), and step 2 checks it against the guest's
stack once, when the stream is opened, rather than on every buffer.
A gap, as of 31 December 2026 (#2418): that bound is estimated from the
source, and a callee the C compiler or LLVM inlines into a recursive
`@bound(n)` body is counted in it once but paid at every level, so such
a tree can overrun a stack that passed the check; a non-recursive tree's
estimate is not yet checked against its measured frames
(docs/effects.md, "Stacks").

## The systems

**macOS: CoreAudio.** An output AudioUnit
(`kAudioUnitSubType_DefaultOutput`, or `HALOutput` for a device of the
program's choice, and for input) with an `AURenderCallback`: plain C,
from `link "framework:AudioToolbox"` and `link "framework:CoreAudio"`
(SPEC §9). The callback gets an `AudioBufferList` with `f32` buffers
when the stream format asks for them, which std hands to `render` as a
slice. A device that changes (headphones plugged in) is followed by
the default output unit itself.

**Linux: ALSA.** `libasound` is one plain C library, present wherever
there is sound, and PipeWire and PulseAudio both serve ALSA programs
through their ALSA plug-ins, so one backend plays on all three.
ALSA's callbacks are deprecated, so std makes the audio thread itself
(`pthread_create`, through the FFI) and runs the loop there: wait for
room (`snd_pcm_wait`), call `render`, write (`snd_pcm_writei`), and
recover from an underrun (`snd_pcm_recover`). The loop makes system
calls and is not `@realtime`; the method it calls is, and is checked
as the callback is on macOS.

**Linux: PipeWire, later.** A native PipeWire stream has a lower
latency floor and a graph of its own, but its setup builds SPA pods
with macros and inline functions, which the FFI would have to reach
through. It is the backend to add when ALSA's latency is not enough
(open questions).

**Android: AAudio.** AAudio is the NDK's C API for audio, in
`libaaudio.so` from API 26; deox builds every Android target for API
29 (docs/mobile.md), so `link "aaudio"` needs no `dlopen`. A stream
comes from an `AAudioStreamBuilder`: a direction, `f32` samples
(`AAUDIO_FORMAT_PCM_FLOAT`), the channels and the rate, the low-latency
performance mode, and a data callback that AAudio calls on a thread of
its own with room for a number of frames. That is CoreAudio's shape, so
the backend is the CoreAudio one's: std's callback reaches the stream
through its context and calls `render_step`, and asking for
`Config.frames` frames per callback
(`AAudioStreamBuilder_setFramesPerDataCallback`) keeps `render`'s
blocks the same size on every system. Unlike CoreAudio's default
output, an AAudio stream does not follow a device change: it is
disconnected (`AAUDIO_ERROR_DISCONNECTED`, through its error callback)
when headphones are plugged in, and has to be closed and opened again.
std does that itself, so that a program sees what CoreAudio's default
output gives it: the error callback hands the stream to a thread of
std's, as the NDK's guide asks (a stream cannot be closed from its own
callbacks), which closes it and opens one with the same configuration
and the same `Render`. Oboe, Google's C++ library over AAudio and OpenSL ES,
is not used: it is C++, and it adds only the older APIs below API 26.

**Windows: WASAPI, later.** WASAPI is COM, through interface tables
rather than functions, and Windows is out of this issue's scope for
now (docs/windows.md). Its event-driven shared mode fits the ALSA
backend's shape, a thread of std's that waits and calls `render`,
once the FFI's COM story is written.

## A plug-in: CLAP

A plug-in is the same callback, called by another program. CLAP is
the format to show it: a C header, an open licence, and a `process`
call on the host's audio thread with everything the block needs,
parameter changes included, so no ring is needed for them.

Step 4 is an example, not a package: a gain or a filter, built with
`deox build -buildmode=c-shared` (docs/mobile.md) into `NAME.clap`,
a shared library that exports `clap_entry`. Its `process` is
`@realtime`, through a C function pointer type that carries the
effect (docs/effects.md, "Foreign functions and builtins"), so the
checker refuses anything in it the host's thread cannot take. The
plug-in's state is reached from the `clap_plugin_t` the host passes,
whose `plugin_data` points at it; `ffi.Handle[T]` does not fit there,
since its `get` moves a count and checks the task, and the host's
thread is no task of the plug-in's.

## Testing

- **Without a device.** `audio.render_offline(r, cfg, frames)` runs a
  `Render` on the calling task into a list, so a test compares
  samples: a sine's zero crossings, a filter's response.
- **On Linux CI.** ALSA's `null` device takes every frame and needs no
  sound card, so a stream opens, runs and stops on a runner. A test of
  a real device runs where there is one and says it skipped where
  there is not.
- **On macOS.** The default output where the runner has one, and the
  same skip where it has not.
- **On Android.** CI's Android job runs std's tests in an x86-64
  emulator of API 29 (`scripts/test.sh ci-job android-emulator`), so a
  stream test of AAudio runs there as the ALSA one runs on the `null`
  device: open, render or capture some blocks, stop. The emulator is
  started with audio for them (decided for #742; it was started with
  `-no-audio`), so that AAudio has a device to open.
- **Under `deox test -effects`.** The callback runs behind the
  sanitizer's entry, so an allocation, a lock, a system call or a
  round past a `@bound` on the audio thread aborts the test with the
  function's name, as for any annotated function (docs/effects.md).
- **The plug-in.** A host in C, in the test, `dlopen`s the plug-in,
  activates it, calls `process` on a buffer with a parameter event,
  and checks the output, as docs/mobile.md's test of a shared library
  does. `clap-validator`, where installed, runs over it too.

## Alternatives not taken

- **Binding PortAudio or miniaudio in std.** Either would give more
  systems at once, but PortAudio is a library to install and miniaudio
  a single C file of tens of thousands of lines to vendor and
  compile. The callback would be the same C callback, checked the
  same way. The systems' own APIs keep std free of a dependency, and
  two of them cover the platforms in scope.
- **A blocking stream as the primary API.** A task that writes
  buffers to a stream parks when the device is full, and when it runs
  again is the scheduler's to decide, which is latency the listener
  hears. It can come later, on top of a `Ring`, for programs that
  play a file and do not care.
- **JACK.** The API of Linux's pro-audio world, which PipeWire also
  serves. It is a callback API and would fit, but ALSA reaches more
  machines; it can be a backend later, beside PipeWire's.
- **A worst-case execution time.** Bounding a callback in cycles needs
  a model of the processor, which tools such as aiT build for a few
  embedded cores. Bounded loops are what the source can prove; the
  time is measured.

## How it would be built

1. **The sketch:** this document.

   *Done.* This page.

2. **Audio output and input on Linux and macOS:** `std/audio` with
   `Render`, `Capture` and `Duplex`, `output`, `input` and `duplex`,
   `Stream` with `stop`, `Param` and `Ring`, `render_offline`; the
   CoreAudio backend and the ALSA one, with its thread and its
   priority; a guest made before the device starts; an example that
   plays a tone. Tested offline, on ALSA's `null` device in CI, under
   `deox test -effects`, and by hand on a machine with speakers.
   WASAPI is later (open questions).

   *Done.* `std/audio` has `Render` and `Capture`, whose methods are
   `@realtime` in the interface, `output` and `input`, `Stream` with
   `stop`, `blocks` and `realtime`, `Param`, `ring` with its
   `Producer` and `Consumer`, and `render_offline`. The ALSA backend
   (`alsa_linux.dx`) opens the device with `snd_pcm_set_params` for
   `f32` interleaved at twice a block of latency, makes the audio
   thread with `pthread_create`, asks for `SCHED_FIFO` there, and
   loops: render and `snd_pcm_writei`, or `snd_pcm_readi` and
   capture, with `snd_pcm_recover` on an underrun. The CoreAudio
   backend (`coreaudio_darwin.dx`) is the default output AudioUnit
   with a render callback. Every other system gets `Unsupported`.
   Where it differs from the sketch above:

   - Every call of `render` gets the same number of frames,
     `Config.frames`, which also sets the latency. CoreAudio's callback
     asks for a number of its own, so it copies out of the last block
     and renders the next when that runs out. That number also spares
     `render` the slicing that `@nopanic` refuses.
   - The callback C calls is std's, not the program's: a function of
     C's types cannot be generic, so it reaches the stream's state
     through a closure that calls `render_step[R]`, which is
     `@realtime` and generic. That small trampoline is not
     `@realtime`, since a function value read from a field keeps no
     effect; everything from `render_step` down is checked.
   - `ring[T: trivial](capacity)` returns the two ends, `Producer[T]`
     and `Consumer[T]`, each `@shareable` and moved, not copied, so a
     ring has one pusher and one popper by its types. Its memory is C's
     (`calloc`), counted by the two ends and freed by the last one
     dropped. `Param` is an `f32` in a `sync.AtomicInt`.
   - `ffi.as_ptr`, `as_void`, `ptr_at` and `address` are now declared
     `@nopanic` and `@realtime`, which they always kept: they convert a
     pointer and touch no memory.
   - Not done yet: `Duplex`, input on macOS, a device by name on macOS,
     the example that plays a tone, and a guest made before the device
     starts. On Linux the thread std makes calls into deox first
     with nothing due, so the guest is made before the first block.
     CoreAudio's first render callback still makes it, an allocation
     on the I/O thread once per stream (open questions).
   - Android, which a `_linux` file builds for, has no libasound:
     the ALSA backend and its stream tests are built `os != "android"`,
     and Android gets the backend that returns `Unsupported` until
     AAudio is written.
   - iOS, which a `_darwin` file builds for, has neither the default
     output unit nor the CoreAudio framework: the CoreAudio backend is
     built `os != "ios"`, and iOS and its simulator get the backend
     that returns `Unsupported` until one on the RemoteIO unit is
     written.

   It is tested by `std/audio/audio_test.dx` and
   `stream_test_linux.dx`. They cover offline blocks and their order,
   a configuration of nothing, a `Param` seen through a copy, a ring's
   order, fullness and wrap-around, and a ring between two tasks. On
   ALSA's `null` device they cover an output stream that renders until
   stopped, an input stream that captures silence, a stream that stops
   when dropped, and a device that is not there. All of them pass
   under both backends and under `deox test -effects`.
   `TestStdPackages` skips the package where `libasound` cannot be
   linked. The CoreAudio backend is checked here with
   `deox check -target darwin/arm64` and `darwin/amd64`, and has not
   run on a Mac yet.

3. **Bounded time:** the checker refuses an unbounded loop or
   recursion in what a `@realtime` function reaches, with `@bound(n)`
   as the way out.

   *Done.* In #539. A `while`, a `while let`, a `loop` and a `for`
   over an iterator break `@realtime` alone, and the error, at the
   loop, says to bound its rounds or loop over a range; a `for` over
   a range or a collection is bounded by it. `@bound(n)`, `n` a
   constant int above 0 (a literal, a `const` or a package-level
   `let`), is the first attribute a statement takes: before a loop, on
   its line or the lines above and before its label, it promises at
   most `n` rounds; before a function, at most `n` calls of itself
   under one another, which `@nopanic` then allows, and the stack
   bound counts `n` frames (a gap, as of 31 December 2026, #2418: a
   callee inlined into such a body is counted once but paid at every
   level; docs/effects.md, "Stacks"). Mutual recursion stays refused. The
   parser, the formatter, the front end in deox and the
   tree-sitter grammar read and write it. `deox test -effects` counts
   rounds and frames and aborts past the bound, in both backends
   (`dx_fx_bound`, `dx_fx_depth`). It is tested by
   `internal/checker/testdata/err/realtimebound.dx` and its `ok/`
   twin, a parser error case, a golden file of the formatter, a corpus
   case of the grammar, and `TestBoundSanitizer`, which runs a test
   within its bounds and two past them under each backend. No
   `@realtime` function of std reached an unbounded loop, so std is
   unchanged. SPEC §6.1, SYNTAX §8 and §16, docs/effects.md ("Bounded
   time") and docs/reference.md describe it.

4. **A plug-in:** an example CLAP plug-in, a gain or a filter, built
   with `-buildmode=c-shared`, whose `process` is `@realtime`. Tested
   by a host in C that loads it and runs a block through it.

   *Done.* examples/clap is a gain: one stereo input and output, and
   one parameter, which the host sets with events inside a block, each
   applied at its frame. clap.dx writes the part of CLAP 1.2's ABI it
   uses in `deox bind`'s form, each struct under `@size` and its fields
   under `@offset` with the figures of a 64-bit target. CLAP's own
   headers, those of the tag 1.2.10 (MIT), are vendored in
   examples/clap/include with their licence, for the test's host
   alone: the plug-in does not include them. `process` is converted to a
   `@realtime extern "c" fn` type, and the event list's `size` and
   `get`, which it calls, are of `@realtime` types too: the checker
   refuses an allocation in it, `plugin_process is converted to
   PluginProcess, which is @realtime, and plugin_process does not keep
   @realtime`. The instance is a `@c` struct calloc'd by
   `create_plugin`, `clap_plugin_t` first, so that the pointer the host
   passes back is the instance's; it is reached through raw pointers,
   not `ffi.Handle[T]`, as the sketch says. The buffers are read
   through addresses with wrapping arithmetic, which `@nopanic` asks
   for. The descriptor holds pointers, which no constant does, so
   `clap_entry`'s `init` writes it into C's memory.

   The open question below, whether `@export` takes a constant table
   of function pointers, was answered no: the code generator had no
   constant for a function named where a C function pointer is
   wanted, so the table had to be built by an initialiser, which runs
   only on the first call into the library, after the host has read
   it. Now such a name is a constant, the address of the function's
   trampoline, declared ahead of the unit's static data (internal/cgen
   static.go); a named C pointer type, `type InitFn = extern "c"
   fn(...)`, gets its trampoline as an unnamed one did, and the header
   of a library spells it. The tables of the example, the entry, the
   factory and the two extensions, are static data.

   Tested by `TestCLAPPlugin`, under both backends: testdata/clap/host.c
   includes CLAP's headers and asserts the figures of clap.dx of their
   types with `_Static_assert`, so that a struct written wrong fails
   its build; it dlopens the library as `gain.clap`, reads
   `clap_entry` before any of its code has run, and checks the factory,
   the descriptor, the ports and the parameter. It then processes three
   blocks, each on a thread of its own as a host's audio thread is,
   which the plug-in runs as a guest: one at the default gain, one with
   two events inside it, each applied at its frame, and one after a
   flush outside processing, whose value is held to the range. And by
   `TestStaticFunctionTable`, a table of two functions as static data,
   which qsort calls through. The Android, iOS and Windows tests build
   it as a library of their targets, as they build examples/mobile.
   Not done: a macOS bundle (`gain.clap/Contents/MacOS`), a run under
   clap-validator, which is not installed here, and a GUI.

5. **Output on Android through AAudio:** `aaudio_android.dx`, built
   `os == "android"`, which `none_other.dx` then leaves out: `output`
   opens an AAudio output stream of `f32` at the configuration's
   channels, rate and frames per callback, in low-latency mode, and the
   data callback renders through `render_step` as CoreAudio's does.
   `Stream.stop` and a drop stop and close it; `realtime` reports
   whether AAudio's callback thread is `SCHED_FIFO`, which it is on the
   low-latency path where the device grants it. A device by name is
   `Unsupported` for now. A disconnected stream is closed and opened
   again by a thread of std's, with the same configuration and
   `Render`. Tested by `stream_test_android.dx`, in CI's emulator,
   once the Android job starts it with audio: an output stream renders
   blocks until stopped, one stops when dropped, every block has
   `Config.frames` frames, and a device by name is refused; the test
   also runs under `deox test -effects`, so an allocation or a lock
   reached from the callback aborts it. `TestAndroidExamples` keeps
   building the package for both Android targets.

   *Done.* `aaudio_android.dx` declares the
   part of `aaudio/AAudio.h` it calls, as `alsa_linux.dx` does ALSA's,
   with AAudio's documented values for its constants. `output` builds a
   stream of `f32`, shared, in low-latency mode, with `Config.frames`
   frames per data callback, and starts it. The data callback copies out
   of the last block rendered, as CoreAudio's does, and on its first
   block records whether its thread is `SCHED_FIFO`. Stopping requests a
   stop, waits up to a second for the stream to be stopped, and closes
   it. The error callback hands a disconnected stream to a detached
   thread of std's, which closes it and opens another with the same
   rate, channels and frames on the same `Driver`; stopping waits for
   such a thread first. The backend's state (the stream, its rate,
   whether it is being reopened) is a `@c` struct in C's memory, freed
   when the stream stops. Input and a device by name return
   `Unsupported`, and `none_other.dx` no longer builds for Android.
   `stream_test_android.dx` also checks that input is refused until
   step 6. The package and its tests type-check for `android/amd64` and
   `android/arm64`, and they pass in CI's Android emulator, which has
   a sound card since #759: on #774's run, the output stream rendered
   its blocks in 149 ms. `internal/checker`'s table of std's roots lists
   AAudio's functions under no capability, as ALSA's and CoreAudio's
   are: a sound device is the system's.

6. **Input on Android through AAudio:** `input` opens an AAudio input
   stream and calls `Capture` with each block, as on Linux. Recording
   needs the `RECORD_AUDIO` permission, which a test binary run by
   `adb shell` may not hold: without it AAudio refuses to open the
   stream, and `input` returns an `Error` that says so. Tested from the
   shell in CI's emulator: an input stream that captures blocks of the
   emulator's microphone where the shell may record, and the error
   where it may not. Only if the shell can never record does the test
   move to the sample app's instrumented test (examples/mobile), which
   declares the permission and grants it.

   *Done.* `aaudio_android.dx` opens an input stream as it does an
   output one, in the same mode, with its own data callback, which
   copies AAudio's frames into the block and calls `Capture` each time
   the block is full; the callback also records whether its thread is
   `SCHED_FIFO`, and a disconnected input stream is opened again as an
   output one is. Where AAudio will not open or start an input stream,
   `input`'s `Error` gives AAudio's reason and says that recording
   needs the `RECORD_AUDIO` permission, which the process may not hold.
   A device by name is `Unsupported`, as for output.
   `stream_test_android.dx`'s input test takes either outcome: a stream
   that captures at least four blocks of `Config.frames` frames, or
   that error. In CI's emulator the shell may not record: on #831's
   run, the test took 19 ms, against 17 ms for each test that opens no
   stream and 149 ms for the output stream's four blocks. So the
   capture test is the sample app's: examples/mobile's library exports
   `record` on Android, which captures blocks from `input` and counts
   them, the app's manifest declares `RECORD_AUDIO`, and its
   instrumented test grants it through the shell, puts the activity in
   front and asserts that four blocks are captured.

7. **A tone everywhere, and the persona's line:** the example that
   plays a tone, step 2's "not done", as `examples/tone`: a sine at a
   `Param`'s frequency on the default output of Linux, macOS and
   Android. Tested by its selftest, which plays a second of it on
   ALSA's `null` device, and on Android by a run of it in CI's
   emulator, whose exit code says whether the stream rendered its
   blocks. This step updates `htdocs/personas.html`'s line on audio
   for the games persona.

   *Done.* `examples/tone.dx` plays each frequency it is given for
   half a second on the default output, in stereo: its `Render` reads
   the frequency from a `Param` the main task sets, and keeps its phase
   from one block to the next and across a change of frequency, so a
   new note starts where the last one stopped. Its selftest renders a
   second at 440 Hz and a second at 880 Hz offline and checks that the
   samples rise through zero 440 and 880 times, peak at 0.2, and never
   step further than the faster sine does, at the change or anywhere;
   it then plays a second where a device is sure to be there: ALSA's
   `null` device on Linux, and AAudio's default output on Android,
   where it fails unless a second's blocks are rendered within five
   seconds. `scripts/selftests.sh` runs it on every system CI has,
   Android's emulator among them (`scripts/test.sh ci-job
   android-emulator`); on macOS, and on Windows and iOS, which have no
   backend, it checks the samples only, since CI's machines there have
   no output to count on. Two things in `std/audio` came with it.
   `backend()` names the backend streams run on, `"alsa"`,
   `"coreaudio"`, `"aaudio"` or `""`, which is how the selftest knows
   that `null` is a device here. And `Config`'s fields are `pub`: until
   now a program outside the package could build a `Config` only
   through `config`, so it could choose neither the frames of a block
   nor a device.

## Open questions

- **WASAPI.** When Windows is in scope, the FFI needs a way to call
  through a COM interface's table first; docs/windows.md is where that
  belongs.
- **PipeWire's native API**, for latency below what its ALSA plug-in
  gives, and JACK beside it.
- **How the guest is made ahead of time.** CoreAudio calls from its
  own I/O thread, and may move to another after a device change, so a
  guest made at `output` must be adopted by whichever thread calls
  first. Whether the runtime keeps a small pool per stream, or the
  trampoline takes it through the callback's context, is not settled.
  Step 2 left CoreAudio's first callback to make it.
- **A capability for a microphone.** `input` records the room, and no
  capability of docs/capabilities.md covers that: a sound device is
  the system's, as a GPU is.
- **Real-time priority without privileges.** PipeWire and PulseAudio
  ask rtkit over D-Bus when `SCHED_FIFO` is refused; std has no D-Bus.
- **Measuring the callback.** Under `deox test -effects` the sanitizer
  could time each call against the buffer's period and report the
  worst, which is the measured half of bounded time.
- **Other sample formats.** `f32` interleaved is the one the callback
  sees. A program that wants planar buffers or `f64` converts; whether
  `Render` should be generic over the format waits for one that needs
  it. Interleaving has a cost under `@nopanic`: `out[i * channels + c]`
  is refused, since neither the product nor the index is proven, so
  step 2 may give the callback a view by frame (`out.frames(channels)`,
  each frame a fixed array) or a slice per channel instead.
