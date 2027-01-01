# Checked effects: a design sketch

Status: built. The nine steps of "How it would be built" are done,
and their *Done* paragraphs say what was built and how it is tested:
the attributes with the inference of `@noblock`, `@noalloc`,
`@nopanic` and `@realtime`, the sanitizer, generics, function values
and interfaces, foreign functions, `deox check -why` with `deox fix
-effects`, and the standard library's computation packages annotated.
The open questions below remain open. A later change to how a closure
counts, "A closure that is handed over" (#918), is built too. It is
written to find out whether a function can promise not to allocate,
not to panic, not to block, or all three and more, and have the
checker hold it to that through every call it makes, including the
calls the compiler makes on its behalf.

Issue: [#15](https://github.com/poolpOrg/deox/issues/15).

## Why

Some code has a deadline or a context that forbids most of what a
program does. An interrupt handler runs with interrupts off, on
whatever stack it found. An audio callback has a few milliseconds to
fill a buffer, on a thread the host owns, and a lock or a page fault
taken there is a glitch the listener hears. A game loop has sixteen
milliseconds a frame. Safety-critical code is reviewed for the
absence of run-time errors, line by line. Embedded firmware has a heap
of a few kilobytes, or none.

What these have in common is a rule about everything a function
reaches: no allocation below this point, no panic, no wait. In C the
rule is kept by reading the code, and by tools that look at the
machine code afterwards. In deox it is harder to keep by reading,
because the compiler inserts operations the source does not spell out:

- a box for `ref T{ ... }` and for an interface value that is kept
  (SYNTAX.md §7); the growth of a list in `push` (`dx_list_grow`), of
  a map, of an f-string's builder; the error boxed by `?`; the buffer
  `List.sort` asks `malloc` for (`dx_sort` in `deox_core.c`);
- a count moved where a value is duplicated (SPEC §2.3), atomic once
  the object has crossed a task (§6.3), and a release that may free,
  or put a box in the cycle collector's root buffer and collect (§2.4);
- the overflow, bounds, division and shift checks (§2.6, §4.3), the
  run-time count of a borrow through a `shared` handle (§2.9) and the
  prologue's stack check (§6.1), each of which panics.

Other languages answer in parts. Clang checks `nonblocking` and
`nonallocating` attributes over C++ call graphs, with a sanitizer for
the rest at run time. Swift has experimental `@_noAllocation` and
`@_noLocks`. Rust has no checked form: `no_std` removes the
allocator, and crates detect a panic by failing to link. Zig makes
allocation visible by passing the allocator, and says nothing of
panics or waits. SPARK proves the absence of run-time errors, with a
separate prover and annotated loops.

deox is placed to do better for one reason: everything on the
list above is inserted by its own compiler, from facts the checker
already has. It knows which counts are elided (§2.9), which types are
cycle candidates (§2.4) and which shareable (§6.3), which indices are
proven (`internal/checker/bounds.go`), which calls of the runtime can
allocate, park or unwind (the leaf rule of §6.1,
`internal/cgen/leaf.go`), and SPEC §1 already promises "no hidden
allocation". An effect is a name for a set of those facts, required
of a function and of everything it reaches.

## The idea

Four attributes on a function:

- `@noalloc`: nothing it reaches allocates or releases heap memory.
- `@nopanic`: nothing it reaches can panic. It implies `@noalloc`,
  since out of memory is a panic.
- `@noblock`: nothing it reaches parks the task or waits for another
  thread.
- `@realtime`: all three, and nothing it reaches moves a count, takes
  a lock or makes a system call.

```
struct Biquad { b0: f32, b1: f32, b2: f32, a1: f32, a2: f32, z1: f32, z2: f32 }

@realtime
fn (f: mut Biquad) run(buf: mut []f32) {
    for i in 0..buf.len() {
        let x = buf[i]
        let y = f.b0 * x + f.z1
        f.z1 = f.b1 * x - f.a1 * y + f.z2
        f.z2 = f.b2 * x - f.a2 * y
        buf[i] = y
    }
}
```

Floats never trap (§4.3), nothing is allocated or counted, and the
index is a range loop's variable over the slice's length. That last
is not proven today: `bounds.go` has no facts about a `mut` parameter
(`stable`), so `buf[i]` keeps its check, which `@nopanic` refuses. A
`mut` slice never assigned whole cannot change length; step 3 adds
the fact.

An effect is a property, not a colour. A function without one calls
one with one freely; only a function that carries an effect is
restricted, in what it may reach. §6.1's "no coloured functions"
stands.

## What each effect refuses

`@noalloc` refuses, wherever it is reached: a `ref` or `shared` handle made;
an interface value made by moving a value into it; a closure that
outlives the call it is passed to, whose environment is boxed (§2.9,
"Closures"); `List.push`, `insert`, `extend`, `Map` and `Set`
insertion, a string's pushes; an f-string; a string concatenation; a
`?` that boxes its error; the start of a task; `chan`; an arena's `make`, which
may take a chunk; the drop of an owned value that holds heap storage;
the release of a count that may reach zero; the release of a cycle
candidate, which may run the collector.

It allows arithmetic, fixed arrays and structs, borrows of anything
(they move no count, §2.9), indexing, the methods that only read, and
a closure passed by borrow, whose environment is on the caller's
stack. A `push` onto a list given its capacity beforehand is still
refused: the check that it fits is not a proof. Such code calls
`push_within(x) -> Result[(), T]`, which hands the value back when the
list is full (step 2).

`@nopanic` refuses every trap of §2.6 and §4.3 not proven
unreachable, `panic`, a borrow through a `shared` handle (its count
panics on a conflict), a map index by key, recursion, an unknown
callee ("Stacks", below), and all that `@noalloc` refuses.

`@noblock` refuses a send, a receive, a `select` without a `_` arm
arm, `Mutex.lock`, `WaitGroup.wait`, `time.sleep`, the reads and
writes of files, pipes and terminals (`print` among them), and a
foreign call that is not declared `@noblock`. A `select` with
`_` arm keeps it: it never parks, though it holds each channel's
lock for a moment (`dx_chan` holds a `pthread_mutex_t`).

`@realtime` refuses, beyond the three, every count increment and
decrement on a value of a shareable type, because whether it is
atomic is decided at run time by the object's shared bit (`dx_inc`,
`dx_dec` in `deox_core.h`); every lock, a `select` with a `_` arm
included; every system call, even one that does not wait; and every
loop or recursion that nothing bounds ("Bounded time" below). It
allows explicit atomics (`AtomicInt`, and the orders of
docs/freestanding.md), which a lock-free queue between the audio
thread and the rest is built on.

A copy moves a count whether or not it is written. A value is copied
where it is taken (SPEC §2.1): a `return c.name`, a `let mut` of a
string, an argument a function keeps. The checker records each one
(`Info.ValueCopies`), and `@realtime` refuses them as it refuses a
written `.copy()`, with the same message. A copy that is the last use
of its variable is a move and costs nothing; a `let` that only reads
borrows and copies nothing.

## `@nopanic` and the checks that cannot be disabled

SPEC §2.6 is not weakened. No check is turned off, and no build flag
appears. `@nopanic` asks instead that every check in its reach be one
the source proves, which §2.6 already leaves out, or be written in a
form that has no trap.

- **Indices** are proven by the facts of `bounds.go`: a constant, a
  mask or a remainder by a constant on a fixed array, a range loop's
  variable, a test that guards the code. An index the pass cannot
  prove is an error that says how to prove it.
- **Overflow** has no proof beyond constants. `+`, `-` and `*` on
  integers are refused unless both sides are constants; the error
  names `u64.wrapping_add` or `i32.checked_sub`, the forms of §4.3
  that never trap. Range facts are an open question.
- **Division and remainder** by a constant other than zero (and other
  than -1 for a signed type) are fine; by a variable, they need a
  fact, `if d == 0 { return }` before the division, which the bounds
  pass records as it records `v >= xs.len()`.
- **Shifts** by a constant below the width are fine; by a variable,
  they need `n < 64` as a fact, or a mask, `x >> (n & 63)`.
- **Narrowing conversions** are written `T.truncate(x)` or
  `T.saturate(x)`; the plain conversion traps.
- **Forced unwraps and `or panic`** are refused. Code that knows a
  value is there writes `if let` and says what happens otherwise.

Code generation does not change for any of these: a proven index is
already emitted without its check (`Info.InBounds`).

## Stacks

The prologue check of §6.1 panics, so a `@nopanic` function may not
recurse, but into itself under `@bound(n)`, which its bound counts as
`n` frames ("Bounded time" below), and may call only what the checker
can see: no function
value without a bound, no interface method without a declared effect,
and no method through an interface value at all: the vtable reaches
the method's own prologue check, which can panic, and its stack is not
in the caller's bound. A method the interface declares the effect on
is called through a bound, `[F: Filter](f: mut F)`, which is the
type's own method, per instance (#2418).
Its calls form a tree whose frames have a bound, computed as `leaf.go`
bounds an unchecked function's: twice every parameter and local, four
times every aggregate an expression makes, 32 bytes an expression.

A method called through a bound in a generic `@nopanic` or
`@realtime` function is the instance's type's own: the checker puts it
in the tree at each instantiation, with what it calls, so that the
instance calls its body without a check and its stack is in the bound,
the largest over the instances (#2418). Through a handle to the type,
`shared F`, the bound's declared effect is read as well (#2474).

A function value a `@nopanic` function passes to a function of the
tree, for a borrowed `fn` parameter or a type parameter bounded by a
`fn` type, or to a function value it calls, runs during that call
(#2418). The caller's bound counts its stack on top of the callee's,
summed over what the call passes, since one may run inside another.

- **A face.** A function, or a closure written at the call, is passed
  as a face, which calls its body without a check, where the callee
  does nothing with the parameter but call it, or pass it on to a
  callee that keeps the same rule. A face reaches no builtin, no C
  function and no closure, so the runtime never calls one.
- **The ordinary value.** Anywhere else, when the callee calls the
  parameter in a closure for one, or when the function holds a secret,
  it is the ordinary value. Its entry checks the stack, and the check
  cannot fail: the stack it checks is in the bound.
- **Refused.** A value whose function is not known where it is passed,
  `h.f`, is refused, and the message names it. A parameter passed on
  is counted by the caller that passed it.
- **Recursion through the argument.** `apply(down, x)` in `down`
  needs `@bound(n)`, and each level counts apply's chain. Through a
  function value, the stack on each level is not known, and it is
  refused.

A function without the effect passes the ordinary value: its entry
checks its own stack, as any call from such a function does.

The check moves to the caller. A function without the effect checks,
before it calls a `@nopanic` one, that the bound fits below the stack
pointer, and panics if not; the callee and everything it calls go
unchecked. A `@nopanic` caller adds the callee's bound to its own.
When C calls one directly, as an interrupt does, the stack is the
host's to give (docs/freestanding.md), and `deox build` reports each
exported function's bound.

The bound is an estimate from the source, held to the code as compiled
in two ways (#2418):

- A function under `@bound(n)` that calls itself counts n of its own
  frames and each callee's once. Inlined into it, a callee would be
  paid at each of the n levels: a `@bound(100)` function calling an
  `@inline` one with a 16 KB local took 1.6 MB under a bound of 225,728
  bytes, and on a 512 KiB stack that passed the check ended in SIGSEGV.
  Such a body calls the other `@nopanic` functions of its tree out of
  line, builtins aside, which run in the margin: in C through an entry
  without a check, `NAME_ni`, that is `noinline`, in IR by a
  `noinline` call. `@inline` on the callee is not followed there.
- Every build compares, for each `@nopanic` body, the frames the
  compiler reports for its tree (`-fstack-usage`) with the bound its
  entry checks, and refuses one under them as an internal error
  (`framesplit.MeasuredNeeds`): the body's frame n times under
  `@bound(n)`, and the deepest callee's tree along the calls in its
  unit. cgen marks each body with its bound and depth for it. A builtin
  runs in the margin below the bound, as below any checked function,
  and is not counted. With the out-of-line calls taken away, it refuses
  the 1.6 MB tree above in the three builds that inlined it; all of
  std's `@nopanic` trees are within their bounds, on both backends and
  in both modes.

Nothing below a `@nopanic` function can unwind, so one that owns
values registers no handler on the pad stack (§7.6): a push and a pop
saved on every call, in both backends.

## Inference and annotation

Annotate at boundaries, infer within a package.

- **Within a package**, effects are inferred over the call graph, by
  strongly connected components: mutually recursive functions keep
  `@noalloc` or `@noblock` when all of them do, and never `@nopanic`.
- **Across packages**, only what is written counts, whatever the body
  does today. The annotation is part of the API, as a parameter's mode
  is: a change that breaks it is an error in the package that changed,
  not in its users a release later.
- **Builtins and foreign functions** are declared, never inferred.

On a private function an annotation is an assertion. `deox fix
-effects` writes on `pub` functions the attributes inference finds.

## Generics, function values and interfaces

A generic function is checked once, where it is written (§3.1), and
an effect is no exception. What its body does with a `T` it can only
do through bounds, so the bounds say what effects those operations
keep:

- A method of an interface bound keeps an effect when the interface
  declares it on the method: `interface Filter { @realtime fn
  run(mut, buf: mut []f32) }`. A type satisfies the interface only if
  its method keeps it, checked where the type is converted to the
  interface or claims it (`struct Biquad : Filter`). Under `@nopanic`
  and `@realtime` such a method is called through the bound, not an
  interface value, whose call is refused there ("Stacks" above).
- An effect is also a marker bound: `T: copyable + noalloc` says that
  copying, dropping, and the equality, order, hash and formatting the
  other markers give keep `@noalloc` for `T`. `int` satisfies every
  effect; `string` satisfies none, since dropping one may free it.
- A function value is a type parameter bounded by a `fn` type with
  the effect, as with `shareable` today (`gain` below).

A parameter of plain `fn` type, borrowed, is transparent, as Swift's
`rethrows` is: the function's effects are inferred as if the argument
kept them, and each call is checked with its argument. It is sound
because a borrowed function value cannot be stored (§2.2), so it runs
only during the call. `xs.sort(less)` therefore keeps whatever both
`dx_sort` and `less` keep, which is not `@noalloc`. A function value
stored in a field or a list keeps no effect when called; the fix is a
struct generic over `F`.

```
@realtime
fn gain[F: fn(f32) -> f32 + realtime](buf: mut []f32, curve: F) {
    for i in 0..buf.len() { buf[i] = curve(buf[i]) }
}
```

A type parameter bounded by a `fn` type is instantiated with that
type, so the call is indirect (`p_f.fn(p_f.env, ...)` in the C); the
bound, checked at the instantiation, is what the checker trusts.

A drop the checker cannot see is counted as a drop of something
unknown. Where a value ends behind an interface, in a closure's
environment, or as a value of a type parameter, the code its drop runs
is the concrete type's, and nothing at that place says which: it may
park (a `task.Group` waits for its tasks), allocate, panic or take
unbounded time. Such a drop breaks every checked effect, except those
a type parameter's bound says its drop keeps (`T: noblock`, or a value
bound, `trivial` or `copyable`, whose drop runs no code of its own),
and the error names the value: "drops a Named, an interface value
whose drop is not known here; borrow it or hand it on". The same holds
for an aggregate that holds one, for the drop after a call that an
interface or a `fn` type keeps and the function only lends, and for a
type argument bound to a type parameter bounded by the effect. A
function value bound so is read where the instance is made, from the
value passed for a parameter of the bare type parameter that the
function keeps (#2228): one it only borrows is not dropped by it. A
named function and a closure that captures nothing have no
environment, and one that does not outlive the call points at the
caller's variables; a closure that does outlive it frees the box that
holds its captures, which only `@noblock` allows, and drops each of
them. A capture whose type is a private function's own type parameter
asks it the effect, as passing the value itself does: `nb(fn() => u)`
in a private `outer[U]` asks `U: noblock`. A function given inside another type, `Some(f)` for
an `Option[T]`, has an environment not known there, and is refused as
the closure in a struct is. The way out is to borrow the value, to
hand it on, or to bound the type parameter. A function that is not `pub` has that bound inferred from
its own attribute (#608 step 14): a `@noalloc fn keep[T](x: T)` that
drops `x` asks `T: noalloc`, a `@realtime` function that calls its `F`
asks `F: ... + realtime`, and a call is checked against it as against
a written one ("keep asks T: noalloc at a.dx:5, and List[int] does not
satisfy noalloc"). A private caller that passes its own `T` asks it
too; a function with no attribute asks nothing of its `T` because a
caller has one. A method's receiver type's parameter is narrowed as the
method's `where` says, written or learned, for that method alone: a
private `@noalloc fn (b: Box[T]) put(x: T)` that drops `x` is declared
only where `T: noalloc`, and `Box[string]`'s call of it is refused once,
naming that line. An interface or a `fn` type cannot yet promise anything
about its drop: a `@noblock` drop declared on an interface, checked
where a value is boxed or a closure made, is an option for later. When this was built (2026-12-07) no
function of std, the examples, the tools or the tests was newly
refused by it.

## Tasks

Starting a task and `chan` allocate, and a send, a receive and a `select`
without a `_` arm may park, so code that carries an effect talks to
other tasks only through what does not wait: a `select` with
`_` arm under `@noblock`, an atomic under `@realtime`. A task's own
entry function may carry an effect, and the task then runs under it.
The scheduler does not preempt (§6.2: "nothing else interrupts a task
that does not park"), so a `@noblock` function, once entered, runs to
its end on its thread.

## Foreign functions and builtins

A foreign function keeps no effect unless it is declared with it, and
the declaration is trusted as its signature is (§9):

```
@noalloc @nopanic @noblock
extern "c" fn memchr(s: *ffi.c_void, c: ffi.c_int, n: int) -> *ffi.c_void
```

A C function pointer type carries effects the same way, written before
`extern`, so that a call through a pointer read from memory keeps them
where a value of a plain `extern "c" fn` type keeps none:

```
type NewStringUTF = @noblock extern "c" fn(*ffi.c_void, *ffi.c_char) -> *ffi.c_void
```

A call of a value of the type is trusted to keep what the type says,
as a declaration's is. A deox function converted to the type by
name is checked to keep it once its package's effects are inferred:
`parks is converted to Unary, which is @noblock, and parks does not
keep @noblock`. The effects are part of the type. This is what a JNI
export needs (docs/mobile.md, step 6): it must run on the thread Java
called it on, so it is `@noblock`, and the functions it calls are
read from the `JNIEnv`'s table.

A header imported as a package (`import "zlib.h"`) gives no effects;
`deox bind` writes declarations to edit instead. The switch to the
system stack around a foreign call (§6.1) makes no system call and
keeps every effect. A callback C calls is checked as any function is.

The standard library's 352 `@builtin` declarations are the runtime's
foreign functions, annotated the same way by hand: `@noalloc @nopanic
@builtin pub fn (l: List[T]) len() -> int`. A wrong one is a bug in
the runtime, which the sanitizer mode (below) is there to catch.

## Both backends

Effects are the checker's. They change the code of either backend in
one place: a `@nopanic` function is emitted without its stack check
and its frame registration, and its caller checks the bound. Both ask
one predicate, as both ask `uncheckedLeaf` today.

The sanitizer mode is the cross-check. Under `deox test -effects` the
runtime keeps a per-thread depth of annotated calls, which both
backends raise and lower around each such call, and its allocator
(`dx_malloc` and the box cache), its park, its atomic count path and
its system calls abort with the effect's name when the depth is not
zero. A test that passes under it shows that no builtin's declaration
lied, on the paths the test ran.

## Errors, and asking why

An error is at the call or the operation that breaks the effect, and
names the chain that leads there from the annotated function, since
that function is where the promise was made:

```
app/mix.dx:14:5: mix.render is @noalloc, but it calls mix.voice (line 31), which calls List.push on out, and a push may grow the list; use out.push_within(v), which never grows it, or remove @noalloc
app/mix.dx:22:17: a + b may overflow, and mix.step is @nopanic; write i32.wrapping_add(a, b), or i32.checked_add(a, b) and say what happens on None
app/mix.dx:40:9: mix.voice is @nopanic and calls itself; recursion needs a stack check, which can panic: write the recursion as a loop, or remove @nopanic
```

A mechanical fix, a wrapping form for an operator, is carried for
`deox fix`. `deox check -why noalloc PATH NAME` prints the whole tree
instead of the first chain: every operation in NAME's reach that
breaks the effect, under the calls that reach it.

```
$ deox check -why noalloc app render
mix.render  app/mix.dx:12
  mix.voice  app/mix.dx:14
    List.push  app/mix.dx:31      may grow out
  strings.join  app/mix.dx:18     not declared @noalloc (package strings)
```

## Freestanding builds

A kernel's interrupt handler (docs/freestanding.md), called from
assembly with C's representation, wants `@nopanic @noblock`: a panic
there is a crash, and the context cannot park. The host learns from
the source which functions it may call there and with how much stack.

## Alternatives not taken

- **A run-time sanitizer only.** Clang's realtime sanitizer finds a
  violation on the path a test took. Kept, as the cross-check of step
  5, not as the rule: the promise should hold on every path.
- **An effect system with variables** (Koka): effects in every
  function type, polymorphic in effect variables. It expresses more,
  and it is the vocabulary SPEC §1 goal 4 rules out. Bounds and
  transparent borrowed function values cover the cases above.
- **Inferring across packages.** Nothing to write, and a body change
  in a dependency silently breaks its users.
- **Turning the checks off in `@nopanic` code.** It would make the
  effect a way to buy undefined behaviour, which §2.6 refuses.
- **An allocator-free build** (Rust's `no_std`). Too coarse: an audio
  plugin allocates freely outside its callback.

## How it would be built

Each step stands alone, with its own test:

1. **The attributes, and inference of `@noblock`.** The four join
   `attrKinds` (`internal/checker/checker.go`); `parseInterface`
   (`internal/parser/parser.go`) reads attributes on interface
   methods; SYNTAX.md §16 lists them. A new pass,
   `internal/checker/effects.go`, builds the package's call graph from
   `Info.Calls` and infers `@noblock`, the effect with the fewest
   sources. Test: `TestEffects` in internal/checker: a chain of three
   functions where the last parks, the error naming the chain; mutual
   recursion; an unannotated function of another package refused.

   *Done.* The four attributes are in `attrKinds`, and `parseInterface`
   reads attributes before a method, which the formatter prints back.
   `internal/checker/effects.go` runs after a package's bodies: it
   walks each function for the operations that park (a send, a
   receive, a `select` without a `_` arm, a `for` over a channel), for
   its calls, and for the drops of what it owns, then takes the
   greatest fixed point over the package's call graph, so functions
   that call each other keep `@noblock` together; what it infers is in
   `Info.Effects`. A callee of another package, a builtin or a C
   function keeps the effect only with `@noblock` on its declaration;
   a call through a function value, an interface or a bound keeps
   nothing until step 6; a closure in the body is in its reach, a
   spawned call is not. An annotated function that keeps nothing is
   reported at the operation that parks, with the shortest chain of
   calls from it. The builtins of std/prelude, std/strings, std/math
   and std/encoding/binary that never park are declared `@noblock`,
   all but `print`, `eprint` and those that take a function value.
   `@noalloc`, `@nopanic` and `@realtime` parse and are refused with
   the step that will check them. Tested by
   `internal/checker/testdata/err/effects.dx` (the chain of three, the
   two mutual recursions, `time.sleep` and `print` refused, a function
   value, a closure, a drop, the interface) and by `TestEffects`,
   which reads `Info.Effects`; `TestInterfaceMethodAttrs` in
   internal/parser. The tree-sitter grammar does not yet read an
   attribute before an interface method.
2. **`@noalloc`, with the builtins declared.** The implicit
   allocations above, read from `Info`; `List.push_within` in
   std/prelude; the `@builtin` declarations of std/prelude,
   std/strings, std/encoding/binary and std/math annotated. Test:
   `TestEffects` for each source; std/prelude's tests for
   `push_within`.

   *Done.* `effects.go` infers each effect apart over the same call
   graph: a source names the effects it breaks, and the fixed point
   keeps a set per function, so a `spawn` keeps `@noblock` and breaks
   `@noalloc`. The allocations it finds are a `ref` made, a channel
   made, a `spawn`, a value moved into an interface (recorded by the
   checker in `Info.IfaceBoxes` where it boxes; one lent to a borrowed
   parameter is not), a closure that escapes with captures
   (`ClosureInfo.Escapes`), an f-string that interpolates, a string
   `+` or `+=`, a `?` or `or` whose conversion is `ConvBox`, an
   arena's `make` (`Info.ArenaMakes`), `m[k] = v` (`Info.MapStores`),
   the `copy()` of a value that holds heap storage, and each builtin,
   C function or function of another package not declared `@noalloc`;
   `List.push` is named with `push_within` as the fix. The releases are
   a variable or an `own` parameter of a type that may free (a string,
   a handle, a list, a map, a channel, an interface value, a closure,
   or an aggregate holding one, `mayFree`), the result of a call
   dropped as a temporary, and the old value a plain assignment
   replaces; they are judged by type, not by count, and an error names
   an allocation in the reach before any release. The destructor of
   what the function owns is a call the source does not show, counted
   for every effect: of a variable, of a call's result or a literal
   that is a temporary, of the old value a plain assignment replaces
   (a field, an element, a map's entry), and of an `own` parameter or
   receiver the body moves nowhere, which the function drops at its
   end. What leaves
   the function whole where it is made, returned, stored, put in a
   field or an element, or given to a parameter that keeps it, is not
   dropped by it; the subject of a `?` or an `or` is, for the part the
   function does not take. A parameter that only some path moves away
   is not counted yet, and a variable is counted even when every path
   moves it away: what a drop means there, and whether a panic's
   unwinding counts, is not settled yet. Operators on user
   types are followed to their methods (`Info.OpCalls`), for
   `@noblock` too. `List.push_within(x) -> Result[(), T]` is a builtin
   of the C runtime, which both backends call. Declared `@noalloc`:
   the prelude's `assert`, `panic`, `close`, `swap`, `replace`,
   `List.get`, `len`, `pop`, `remove`, `swap`, `Map.len`,
   a string's `get`, `truncate` and `as_bytes`, and every `Simd` and
`Mask` builtin but `format`; strings' searches,
   `trim_space`, `fields` and its iterator, `parse_int`, `to_bytes` and
   `from_bytes`, whose results share the string's buffer; binary's
   readers and `put_` writers; all of math. `contains`, `index_of`
   and the `Map` lookups are not, since they run `T`'s equality and
   hash, whose effects are step 6; nor is `parse_float`, which may copy
   a long string to terminate it. Tested by
   `internal/checker/testdata/err/effects.dx` (one function per
   source, the chain through two calls, what is accepted: arrays,
   borrowed loops, `push_within`, a lent interface value) and by
   `TestEffects`, which reads both effects of every function there and
   of four prelude builtins; std/prelude's `push_within` test runs a
   `@noalloc` caller under both backends.
3. **`@nopanic`.** The bounds pass gains facts about divisors, shift
   counts and `mut` slice parameters never assigned whole; unproven
   traps, recursion and unknown callees are refused; both backends
   move the stack check to the caller and skip the frame
   registration. Test: `TestEffects` for each trap; `TestNopanicStack`
   in internal/cgen/cgen_test.go reads the C and the IR for the
   caller's check and the callee's missing prologue, and runs a deep
   chain to see the caller's check fire.

   *Done.* `@nopanic` is the third effect of `effects.go`, inferred
   over the same call graph, and it implies `@noalloc`: every source
   that breaks `@noalloc` breaks it, and a declaration that says
   `@nopanic` keeps both. `internal/checker/nopanic.go` adds the
   checks that may fail: `+`, `-` and `*` on integers or integer
   lanes, and their assignment forms, unless the checker folds the
   result to a constant (the error names the `wrapping_` and
   `checked_` forms); a negation of a signed integer; a division, a
   remainder or a shift that the bounds pass did not prove
   (`Info.SafeOps`); a conversion that may not fit (named with
   `truncate` and `saturate`); an index not in `Info.InBounds`, a
   slice with a bound, `m[k]` read on a map; a field or a method
   reached through a `shared` handle; a send; `panic` and `assert`,
   which the error names as such; a call of a generic function,
   whose stack bound is per instance until step 6; and every call on
   a cycle, found by strongly connected components, each call that
   leads back being the error. The bounds pass learns three facts. A
   divisor `d` is not zero after `if d == 0 { return }`, in
   `if d != 0 { .. }` and on the right of `d != 0 && ..`, and a signed
   one is at least 1 after `if d < 1 { return }` and its kin: a
   signed `/` needs that, since `T.min / -1` traps, and `%` and an
   unsigned `/` only the first. A shift count is proven by a constant
   below the width, a mask by one, `n & 63`, or an unsigned `n` below
   the width by a test. A `mut` slice parameter is a collection the
   facts may be about, as a local is: its length changes only by an
   assignment of the whole slice or a `&buf`, which ends the facts
   about it, so `Biquad.run` above is accepted as written. The prelude
   builtins that cannot panic (`List.len`, `get`, `pop`,
   `push_within`, `Map.len`, a string's `get` and `as_bytes`, `swap`,
   `replace`) and every builtin of std/math are declared `@nopanic`.
   What a `@nopanic` function reaches is listed in
   `Info.NoPanicCalls`, with what each calls, and both backends emit
   each such function as a body without a stack check or a frame
   registration on the pad stack, `NAME_np` in C and `@ll_NAME` in
   IR, behind an entry under the usual name that checks its bound,
   `DX_STACK_NEED(n)` (deox.h, and deox_free.h for a freestanding
   build): the stride's mask says there is room, or
   `dx_stack_remaining()` is asked near a stride's end. The bound is
   the function's frame, taken from its source as `leaf.go` takes a
   leaf's, plus the most any callee needs. A function of the set
   calls another's body directly; every other caller goes through the
   entry, which C inlines into it, and an IR caller emits the check
   itself before the call, so a function value, an interface table, a
   drop and C go through a check whatever calls them. `deox build`
   does not report the bounds yet; step 9's interrupt handler needs
   them. Tested by `internal/checker/testdata/err/nopanic.dx`, one
   function per trap and the accepted forms of each, which
   `TestEffectsNoPanic` reads for the inferred effect and the reach;
   by `TestNopanicStack` in internal/cgen, which reads the C and the
   IR of `internal/cgen/testdata/nopanic.dx` for bodies without a
   check or a pad, direct calls between them and checked entries, and
   runs both backends' builds: a function whose bound is larger than
   a task's stack runs on one made large enough, and on a 256 KiB
   stack its caller's check panics with `stack overflow` before it
   runs.
4. **`@realtime`.** Count traffic on shareable types, locks, system
   calls. Test: `TestEffects`; `Biquad` above accepted, and refused
   once it copies a string.

   *Done.* `@realtime` is the fourth effect of `effects.go`, and
   implies the three others: every source that breaks one breaks it,
   and a declaration that says `@realtime` keeps all four, so what it
   reaches is in `Info.NoPanicCalls` and goes without a stack check.
   What it adds is little, because the others already refuse most of
   it. Count traffic is the `copy()` of a value that holds a count,
   named as moving one ahead of the allocation `@noalloc` names; every
   release is already refused, and the counts of borrows are elided
   (§2.9). Locks are a `select` with a `_` arm, which keeps
   `@noblock` and takes each channel's lock, and every builtin not
   declared `@realtime`, `Mutex`'s among them. System calls are
   builtins too, and none that makes one is declared `@realtime`, so
   `print` and `time.sleep` are refused as undeclared. Declared
   `@realtime`: the prelude builtins and std/math's that are
   `@nopanic`, std/atomic's operations, and `sync.AtomicInt`'s `load`,
   `store`, `add` and `compare_swap`, so an atomic is how a callback
   talks to the rest. Loops were not refused then; "Bounded time" below
   says how they are now. Tested by `internal/checker/testdata/err/realtime.dx`,
   whose errors `TestErrors` checks: the Biquad accepted, the same
   filter refused once it copies a string, an atomic accepted, a
   select, a `Mutex`, `print`, `time.sleep` and an overflow refused;
   `TestEffectsRealtime` reads the inferred effects and the reach.
5. **The sanitizer mode.** `deox test -effects`, in internal/testrun,
   the runtime and both backends. Test: the standard library's tests
   pass under it in both; a builtin wrongly declared `@noalloc` in a
   fixture aborts with its name.

   *Done.* `deox test -effects` (`testrun.Options.Effects`) generates
   the tests with `cgen.GenerateTestsEffects`, or its LLVM twin, and
   compiles the program and the runtime with `-DDX_EFFECTS`. Every
   function and builtin whose declaration carries an effect is emitted
   as a body, `NAME_fx` (`NAME_np` for a `@nopanic` one), behind an
   entry under its name that calls `DX_FX_ENTER(mask, "NAME")`, the
   body and `DX_FX_LEAVE()` (`internal/cgen/effects.go`); the mask is
   what the declaration promises, implications included
   (`checker.DeclaredEffects`). Calls between `@nopanic` bodies go
   through the entries too, and under the LLVM backend a function
   declared with an effect is left to the C one, which the IR calls
   through its bridge, so that both backends see every entry. The
   runtime keeps the stack of effects per task, since a task may park
   under `@noalloc` and another run on its thread, and per thread for
   code outside a task; `dx_malloc`, `dx_calloc`, `dx_realloc`,
   `dx_free`, `dx_box_new` and `dx_box_free` check `@noalloc`,
   `dx_park` `@noblock`, `dx_panic` and `dx_panic_cstr` `@nopanic`, and
   the atomic path of `dx_inc` and `dx_dec`, `print` and `eprint`
   `@realtime` (`dx_foreign_call` did too, until step 7: the switch to
   the system stack keeps every effect, and a C function is trusted as
   declared). One that finds the effect in force writes
   `effects: NAME is @EFFECT, but it allocates` (or `frees`, `parks`,
   `panics`, `moves a shared count`, `writes to a file`)
   and aborts, so the test fails with it. A panic outside `@nopanic`
   empties the stack first: what its unwinding frees is the test's,
   so a failing `assert`, declared `@noalloc`, is reported as the
   panic it is. A builtin inlined at its call
   site has no entry, and is seen only through the annotated function
   that calls it; a system call other than these is not seen. Without
   the flag nothing is emitted for it. Tested by `TestEffectsSanitizer` in internal/testrun,
   which runs `internal/testrun/testdata/effects` over a copy of std
   whose prelude declares `List.push` `@noalloc`: under both backends
   the test whose `@noalloc` function pushes aborts with
   `List.push is @noalloc, but it allocates`, and the one that uses
   `push_within` passes, and a failing `assert` is a plain panic; and by `TestStdPackagesEffects`, every std
   package's tests under the C backend, and under the LLVM backend the
   packages that declare effects (prelude, math, strings,
   encoding/binary, sync, atomic).
6. **Generics, function values and interfaces.** Effects as marker
   bounds, `fn(...) + realtime` bounds, interface methods with
   effects checked at conversion, transparent borrowed `fn`
   parameters. Test: `TestEffects` for `gain` above; `sort` refused
   under `@noalloc` because of `dx_sort`'s buffer.

   *Done.* The four effects are marker bounds of the universe, which
   `T: copyable + noalloc` and `F: fn(f32) -> f32 + realtime` name,
   `realtime` implying the three others and `nopanic` `noalloc` as the
   attributes do (`types.MarkerImplies`). `internal/checker/fneffects.go`
   reads them in the effects pass: a call of a value of a type parameter
   keeps what its bounds name, a comparison of two `T` too, a `T` with
   `noalloc` is no longer a value whose drop may free (`mayFree`), and
   `T.name()` keeps what the bound interface declares on `name`. A type
   argument is checked twice: where the bound is satisfied, a type
   whose drop may free satisfies no effect but `noblock`; once the
   package's effects are known, its `drop` and its `equals`, `compare`
   and `hash` methods must keep the marker, and a function passed for
   an `F` must keep it, a named function by what it keeps (declared,
   across packages) and a closure by its own reach, which the pass now
   infers for every closure as for a function. An interface method
   carries the effects written before it (`types.Method.Effects`): a
   call through the interface or a bound keeps them, and each value
   used as the interface (`Info.IfaceBoxes`, lent or boxed) is refused
   when its type's method does not keep them; a claim,
   `struct Biquad : Filter`, is not checked yet. A borrowed parameter of
   a plain `fn` type is transparent: calling it adds nothing, and each
   call of the function adds what the argument reaches, a named
   function as a call of it, a closure written there already in the
   reach, a value of a bounded type parameter what its bound says, any
   other function value nothing kept. A call of a function value kept
   anywhere else keeps nothing, as before. A generic function is no
   longer refused under `@nopanic`: both backends emit each instance a
   `@nopanic` function reaches without a stack check, its bound
   computed from its source with the instance's type arguments in
   place. A call through an `F`, an interface or a closure enters the
   callee through its checking entry, which is safe and is the one
   place a `@nopanic` chain still checks the stack. `List.sort` stays
   refused under `@noalloc`: it is not declared so, since it asks
   `malloc` for its buffer. Tested by
   `internal/checker/testdata/err/fneffects.dx`: `gain` accepted with a
   `@realtime` function and a closure and refused with one that prints,
   `sort` refused, a `T: noalloc` dropped and a bare `T` refused,
   `T: equatable + noalloc` compared and a bare `equatable` refused, a
   `string` and a type with a printing `drop` refused for `T: noalloc`,
   an interface method declared `@realtime` called and a type that
   prints refused as the interface, an undeclared one refused under
   `@noalloc`, and a transparent `fn` parameter given a closure and a
   function that prints; `TestNopanicStack` emits a generic `@nopanic`
   instance without its check.
7. **Foreign functions.** Attributes on `extern "c"` declarations, and
   `deox bind -effects` leaving a place for them. Test: `TestEffects`,
   a declared `memchr` accepted and an undeclared one refused.

   *Done.* The attributes were read on `extern "c"` declarations since
   step 1, and trusted as a builtin's are: a C function keeps an effect
   only when its declaration says so, and the error for one that does
   not now says to declare it, with no step to wait for. The sanitizer
   no longer checks `dx_foreign_call` under `@realtime`: the switch to
   the system stack makes no system call and keeps every effect, and
   what the C function does is beyond what the runtime can see. `deox
   bind -effects` (`bind.Options.Effects`) writes
   `// @noalloc @nopanic @noblock @realtime` above each function it
   binds, and says at the top of the file what the line is for: the
   author uncomments those the library promises and deletes the rest.
   Tested by `internal/checker/testdata/err/effects.dx`, a `@realtime`
   function calling a `memchr` declared with all four and a `@noalloc`
   one refused for an undeclared `memrchr`, whose effects `TestEffects`
   reads; by `TestBindEffects` in internal/bind, the place above every
   function of `demo.h` with the flag and none without; and by
   `TestEffectsSanitizer`, a `@realtime` function calling C's `abs`
   under `-effects`.
8. **`deox check -why` and `deox fix -effects`.** In cmd/deox. Test:
   cmd/deox's CLI tests print the tree for a fixture and write the
   attributes a package's `pub` functions could carry.

   *Done.* The effects pass keeps what it judged of each function in
   `Info.EffectSteps`, the operations that break an effect and the
   calls of the package's functions in the order written, and the file
   of each in `Info.FuncFiles`. `deox check -why EFFECT PATH NAME`
   (`cmd/deox/effectscmd.go`) checks the package, finds `NAME`, a
   function or `Type.method`, and prints the tree: the function at its
   declaration, under it each call of a function of the package that
   does not keep the effect, at the call, and each operation that
   breaks it, at its line, with what it does. A function that keeps
   the effect says so, and one that is not there is named with those
   that are. A call of another package's function is a leaf, the
   undeclared callee named, as the error names it. `deox fix -effects`
   writes, on its own line before each `pub` function with a body
   outside the test files, the strongest effects inference finds and
   the declaration does not say, `@realtime`, or `@nopanic` or
   `@noalloc` and `@noblock`, at the declaration's indentation; `-n`
   and `-d` list and diff as for `deox fix`. Tested by
   `TestEffectsCommands` in cmd/deox: the tree of a renderer that
   pushes through a helper and joins strings, a function that keeps
   `@noalloc`, an effect that is not one refused; the three attributes
   written on three `pub` functions and none on the private one, what
   is written checking, and a second run with nothing to do.
9. **The standard library annotated.** The computation packages
   (`sha256`, `chacha20`, `poly1305`, `curve25519`, `binary`,
   `zstd`'s decoder core) carry the effects they keep, and a
   freestanding interrupt handler uses them. Test: `TestFreestanding`
   (cmd/deox) gains a handler marked `@nopanic @noblock`, called from
   the host's C, with its reported stack bound.

   *Done.* `deox fix -effects` wrote what inference finds on the `pub`
   functions of std/crypto/sha256 (`new` and `new224` `@realtime`, the
   `Hasher`'s `update`, `write` and `sum_into` `@noalloc @noblock`),
   chacha20, poly1305, curve25519 (its point arithmetic `@realtime`,
   the scalar functions `@noalloc @noblock`) and compress/zstd; a second
   run finds nothing more. std/encoding/binary is builtins, declared
   since step 2, and zstd's decoder core is private, where inference
   needs no attribute: what is written is what its `pub` functions
   keep. Few are `@nopanic`, since most of this code indexes with what
   the bounds pass cannot prove and adds with `+`, which is the first
   open question below. An exported `@nopanic` function's stack bound
   is `cgen.StackBounds`, which a freestanding `deox build` prints on
   standard error: `deox: on_tick is @nopanic and checks no stack: it
   and its calls use at most N bytes below its caller`.
   The bound printed is one the build has held to the frames the
   compiler made ("Stacks" above).
   Tested by
   `TestFreestanding`: `prog.dx` exports `on_tick`, `@nopanic
   @noblock`, which calls sha256's `@realtime` `new` and `block_size`;
   the host calls it through a weak symbol before `dx_start`, as an
   interrupt may come before the program starts, and prints
   `irq 78`; the test reads the bound the build reported. The
   annotated packages' tests pass, under `-effects` too.

## A closure that is handed over

Issue: [#918](https://github.com/poolpOrg/deox/issues/918). Designed
here first, for the user's review; the user took every recommendation
of "Choices for the user" below (2026-12-06), and the rule is built as
"What was built" at the end says.

### What is wrong today

A closure written in a function is part of that function's reach,
"whether or not the body calls it" (step 1). So a function that only
makes a closure and gives it away is held to what the closure does:

```
@noblock
fn (c: mut Counter) update(m: Msg) -> ui.Cmd[Msg] {
    match m {
        Load => return ui.task(fn() => Loaded(r: web.get(c.url)))
        ...
    }
}
```

`update` does not wait: it builds a command and returns. `web.get`
runs later, in a task the runtime starts. The checker refuses it all
the same, "update is `@noblock`, but it receives from a channel", and
std/ui works around it with functions passed by name
(docs/components.md, "Open questions"). The rule was right for the
closures the effects were built for, those a function calls or lends
to what calls them (`xs.sort(fn(a, b) => a < b)`), and wrong for one
that leaves.

Four places already had to say so by hand: what `js.promise`, std/js's
`run`, a task scope's `start` and a task group's `start` are given is
"not this function's reach" in the pass, a list of names in the
checker. Each of them takes its function as an `own fn` parameter. The
rule below is that list made general.

### The rule

**A closure written as the argument of an `own` parameter of `fn` type
is not in the reach of the function it is written in.** The function
that takes it owns it from there, and what happens during the call is
what that function does, which the checker knows already.

Nothing has to be proved about the callee to make this sound, and
"never called there" is not a new analysis. It falls out of two rules
the pass has:

- A function that **calls** a function value it owns keeps no effect:
  "calls a function value, whose effects are not known". Only a
  borrowed `fn` parameter is transparent, and only because it cannot be
  stored.
- A caller keeps an effect only if its callee does.

So there are two cases, and the checker tells them apart today:

| The callee, given `f: own fn()` | What it keeps | The writer of the closure |
| --- | --- | --- |
| stores it: in a field, a variant, a list, a channel | its own effects, the closure's body not among them | keeps them too: the body does not run during the call |
| calls it, or passes it to something that calls it | nothing | keeps nothing either, by the call, as now |

Checked on main with a probe: `@noblock fn keep(f: own fn() -> int) ->
Cmd => Cmd{ f: f }` is accepted, and `@noblock fn call_it(f: own fn()
-> int) -> int => f()` is refused, as is a `@noblock` function that
reaches `call_it` through a third. What changes is only that the
closure's body stops being added to its writer a second time.

The closure is still checked, by itself: the pass infers every
closure's reach as a function's (step 6), and whoever calls a stored
function value is the one that keeps nothing for it. No effect is lost;
it is counted where the closure runs.

### What "handed over" covers, and what it does not

Covered by the rule as proposed:

- a closure literal passed directly for an `own fn` parameter of a
  function or a method written in deox, generic or not, in this
  package or another: `ui.task(fn() => ...)`, `group.start(fn() => ...)`,
  `ui.on_input(fn(s) => Typed(text: s))`, `ui.map(node, fn(a) => Wrap(a))`.

Still in the writer's reach, as today:

- **a closure passed for a borrowed `fn` parameter.** It runs during
  the call; that is what transparent means. `xs.sort(less)`, `xs.map(f)`.
- **a closure passed for a type parameter with an effect bound,**
  `F: fn(f32) -> f32 + realtime`. It is checked against the bound by
  its own reach, where the instance is made; nothing changes.
- **a closure the function calls,** directly, `(fn() => x)()`, or
  through a local, `let f = fn() => ...; f()`. A closure bound to a
  local stays counted whatever is done with the local afterwards: the
  rule reads the argument, not the flow of a variable (see choice 1).
- **a closure given to C or to a builtin.** An `extern "c"` function
  and a builtin have no body for the checker to read, so nothing shows
  that they do not call it at once. They keep what their declaration
  says, and the closure stays the writer's.
- **what making the closure costs.** A closure that outlives the call
  and captures is boxed: "makes a closure that outlives the call, whose
  captures are boxed" stays an error under `@noalloc`, `@nopanic` and
  `@realtime`. In practice the rule serves `@noblock` alone: a function
  that owns a function value is itself refused under the three others
  ("owns a fn() in f, and dropping it may free it"), so nothing that
  takes an `own fn` keeps them, and its caller cannot either. So
  std/ui's `update` gains from this and an audio callback does not,
  which is as it should be: a callback that queues work allocates.

Not decided by the rule, and listed as choices below: a closure put
straight into a field or a variant, sent on a channel, or returned.
Each is as much "only stored" as an argument is, and each is refused
today.

### What it costs the checker

One condition in one place. `collect` (internal/checker/effects.go)
already skips the closures it calls detached; the set is filled from
four names. It would be filled instead from every call whose
parameter is `own` and of `fn` type and whose callee is a deox
function, read from the call's signature (`Info.Calls`), which the
pass has. No new pass, no change to the fixed point over the call
graph, and no change to the sanitizer: `deox test -effects` marks what
runs inside a function that carries an effect, and a closure the
runtime runs later is outside it. A closure that some `@noblock`
function wrongly ran would trap there, which is the check behind the
check.

The stack bound of a `@nopanic` function (see "Stacks") is taken over
its reach, so a handed-over closure leaves it too. That is right for
the same reason: it runs on another call's stack.

`deox check -why` is unchanged: it lists what breaks an effect in a
function's reach, and a closure that is handed over is no longer in
it, so there is nothing to list.

### How std/ui then reads

`update` stays `@noblock`, as the user decided, and the page's first
example is accepted as written:

```
Load => return ui.task(fn() => Loaded(r: web.get(c.url)))
```

`ui.task` is `@noblock pub fn task[M](f: own fn() -> M) -> Cmd[M]`
already, and it only stores `f` in the command; the runtime's loop
starts it. A named function still works where it reads better,
`ui.task(load)`.

`ui.task_for(arg, f)` existed only because a closure could not carry
the argument. With the rule it had no use a closure does not cover, and
it was removed (choice 4, #960).

### Tests the change would come with

In internal/checker/testdata/err/fneffects.dx, beside step 6's: a
closure that waits, handed to a function that stores it, accepted
under `@noblock`; the same closure handed to a function that calls it,
refused, with the chain through the callee; handed to a function that
passes it on to one that calls it, refused; passed for a borrowed
parameter, refused as now; bound to a local and then handed over,
refused under choice 1's recommendation; a capturing closure handed
over under `@noalloc`, refused for its box. And std/ui's example with
a closure, run under `-effects`.

### Choices for the user

The user's answer (2026-12-06): "Yes, all five", the recommendation of
each.

1. **Which places hand a closure over.**
   - (A, recommended) An argument for an `own fn` parameter, and
     nothing else. It is #918's wording, it needs no flow analysis, and
     it covers std/ui, tasks and std/js.
   - (B) Also a closure written straight into a field or a variant of
     `fn` type, `Cmd{ f: fn() => ... }`, and one sent on a channel.
     Sound for the same reason (whoever calls a stored function value
     keeps nothing), and it would let a package build its own commands
     without a helper function. It is a second and third place to
     explain.
   - (C) Also a closure that is returned, `return fn() => ...`.
   - (D) Any closure the function does not itself call, wherever it
     goes, a local included. The most permissive, and the only one
     that needs the checker to follow a local through the body.
2. **Closures given to builtins and to C stay counted** (recommended),
   since nothing shows they are not called at once. The alternative is
   an attribute on the declaration that says a parameter is only
   stored, which is a promise the checker cannot hold a C function to.
3. **The names in the checker go where the rule covers them**
   (recommended): `js.promise` and a scope's and a group's `start`, when
   they are functions written in deox, since one rule is easier to
   trust than a rule and a list. std/js's `run` is a builtin, which
   choice 2 leaves counted, so it stays on the list, as the one
   builtin known to run its function as a task. A spawned call is not
   a closure argument and keeps its own treatment.
4. **`ui.task_for` is removed** (recommended), since std/ui had no
   users to break yet and a closure says the same with one function
   fewer; or kept as a shorthand for the case of one text argument.
   Taken: #960 removed it.
5. **Where it is written down.** SPEC's effects section gains the rule
   and the cases above, and docs/chapters/effects.md a paragraph and an
   example, in the PR that builds it.

### What was built

`handsOver` (internal/checker/effects.go) says whether an argument of
a call is given to an `own` parameter of plain `fn` type of a function
written in deox, and `collect` leaves a closure written there out of
the reach it walks, while still counting its box against `@noalloc`.
`js.promise` and a scope's and a group's `start` are no longer named in
the pass: the rule covers them. std/js's `run`, a builtin, stays named.
Nothing else in the pass changed, and neither backend.

Since #608's step 10 the mode of a function value's parameter is read
from the callee's body where none is written: a function that stores
`f`, returns it or passes it to one that keeps it is one that keeps
it, and the rule reads that. `handsOver` takes the mode from the
callee's declaration, which is final when the effects are judged, and
not from the call as it was checked. It is the same set of functions,
found instead of declared: `later` in the test below and `task` in
handover.dx no longer write `own`.

Tested by internal/checker/testdata/err/fneffects.dx: a closure that
waits, handed to a function that stores it, accepted under `@noblock`;
handed to a function that calls it, and to one that passes it on to
that function, refused with the chain through the callee; lent to a
borrowed parameter, bound to a local first, and put straight into a
field, each refused as before. internal/checker/testdata/ok/handover.dx
is std/ui's shape in small, a `@noblock` update that returns a command
around a closure that waits: it runs under both backends
(internal/cgen's `TestPrograms` and `TestLLVMBackend`). SPEC's effects
section and docs/chapters/effects.md state the rule (#947). std/ui's
own change followed in #960, by the main lane: `ui.task` is given a
closure in an update, and `ui.task_for` is gone.

## An effect on a plain function type (a sketch, #1102)

Status: a sketch for the user's choice; nothing is built.

### What is wrong today

std/ui runs a component's handlers in the loop's task: `on_input`'s
function maps a field's text to a message, `map`'s lifts a child's
message, `on_address` and `on_window` make one from an event of the
window. docs/components.md says a handler makes a message and nothing
else. Nothing checks it. A handler that receives on a channel or calls
a function that parks holds the page's loop, and every event after it
waits.

Only two things can promise an effect about a function value today: a
C function pointer type, `@noblock extern "c" fn(...)`, and a type
parameter bounded by one, `F: fn(f32) -> f32 + realtime`. Neither
fits. The bound cannot be stored: `fn on_input[M, F: fn(string) -> M
+ noblock](f: own F)` cannot put `f` into `Handler.Text(f: fn(string)
-> M)`, which is refused as "cannot use a value of type F as
fn(string) -> M", and `M` cannot be inferred through the bound. A
plain `fn` type refuses the attribute ("an attribute in a type is an
effect of a C function pointer type").

### The rule

A plain function type may carry the checked effects, as a C function
pointer type does: `@noblock fn(string) -> M`. The effects are part of
the type (`types.Signature.Effects`, which C pointer types use already).

- **Where a marked type is wanted**, a function named there is held to
  its effects once its package's are known (the `fnPtrConvs` check of
  C pointer types). A closure written there is checked as a function
  declared with them, its callees inferred within its package as any
  function's are. Across packages only what is written counts.
- **A value of an unmarked type does not convert to a marked one.**
  The error says where to write the effect. A marked value converts
  to the unmarked type, and to a type marked with fewer effects: it
  keeps more than either promises. (C pointer types stay as they are,
  two types, since C sees no conversion.)
- **A call through a marked value keeps its effects.** A call through
  an unmarked one keeps none, as today.
- **Handing over is unchanged.** A closure given to an `own @noblock
  fn` parameter is still out of its writer's reach; it is checked
  against the type in its place.

It is not an effect system with variables (see "Alternatives not
taken"): there is no effect polymorphism, only a fixed promise written
on a type. A generic function over a function value keeps its bound,
`F: fn(f32) -> f32 + realtime`, and is transparent as before.

### How std/ui then reads

`on_input[M](f: own @noblock fn(string) -> M)`,
`map[A, B](node: own Node[A], f: own @noblock fn(A) -> B)`,
`on_address[M](f: own @noblock fn(string) -> M)` and
`on_window[M](event: string, f: own @noblock fn() -> M)`. The
`Handler` and `Op` variants and the loop's lists hold the marked types.
The events of #1102 (`on_event`, `on_pointer_down`) would be written
the same way. `task` stays unmarked: its closure is the one that may
wait. A handler that parks is refused where it is passed: "on_input's
handler must not park: slow receives on a channel (line 12)".

### What it costs, measured on main (2026-12-07)

- **Programs.** Every function given to `on_input` (18 places in the
  todo example, cmd/deox's pages and std/ui's tests; the docs show the
  same shapes), `on_address` (4), `map` (4) and `on_window` (2) was
  read. All but
  one build a message from what they are given, or call `len()`.
  The one, the todo example's `route`, reads `dom.location()`: std/dom
  writes no effect on it, so it would be refused until it does.
  Writing `@noblock` on `dom.location` and `dom.path` was tried, and
  both keep it as written. So the cost is an annotation on the std/dom
  getters a handler may call, and no change to a program.
- **The checker.** The parser accepts the attributes on a plain `fn`
  type. The assignment rule gains the conversion above. A closure is
  checked against the type where one is wanted, and `valueCall` keeps
  a marked type's effects (today it does so for C pointer types alone).
- **The backends.** Nothing at run time: the effects are erased. The
  type's mangled name carries them (`eff1.`), so a marked type and its
  unmarked twin must name one C type, or the conversion must be a
  cast. To settle in the PR.

### Alternatives

- **(B) Generic constructors with a marker bound,** `F: fn(string) ->
  M + noblock`. They need a conversion of `F` to a plain `fn` type and
  inference of `M` through a bound, two changes that serve only this.
  The handler stays unmarked once stored, so the loop's call keeps
  nothing.
- **(C) Leave it.** A blocking handler blocks the loop's task; the docs
  say so, and nothing checks it.

### Choices for the user

1. (A), (B) or (C). Recommended: (A).
2. Which effects a plain function type may carry: all the checked ones
   (`@noblock`, `@noalloc`, `@nopanic`, `@realtime`), as a C pointer
   type may. Recommended: all, since the rule is the same for each.
   Or `@noblock` alone for now.
3. Whether a marked value converts to the unmarked type silently.
   Recommended: yes, since it keeps more than the unmarked type asks.

## Bounded time

Issue: [#464](https://github.com/poolpOrg/deox/issues/464), step 3.
What the four effects refuse makes the time of each operation
independent of other threads and of the system; nothing bounded how
many there are. Now nothing a `@realtime` function reaches may loop
without a bound or recurse:

- A `for` over a range, an array, a slice, a list, a map or a set is
  bounded by it, and accepted.
- A `while`, a `while let`, a `loop` and a `for` over an iterator are
  refused: `render is @realtime, but it loops while a condition holds,
  which bounds nothing; bound its rounds with @bound(n), or loop over
  a range, or remove @realtime`. The refusal breaks `@realtime` alone:
  such a loop keeps the three others.
- A function that calls itself is refused, as `@nopanic` refuses it,
  and so are two that call each other.

`@bound(n)` is the way out, `n` a constant `int` above 0: a literal,
or a package-level `const` or `let` that holds one. Before a loop, on
its line or the lines above it and before its label, it promises at
most `n` rounds:

```
@realtime
fn settle[S: Solver](state: mut S) -> f32 {
    let mut err = state.error()
    @bound(16) while err > eps {
        err = state.refine()
    }
    return err
}
```

Before a function, it promises at most `n` calls of itself under one
another. The function may then call itself, under `@realtime` and
under `@nopanic`, and the bound of its stack ("Stacks" above) counts
`n` of its own frames and the deepest chain under the innermost one.
Its calls of the other `@nopanic` functions of its tree are never
inlined into it, so each one's frame is paid once, as the bound counts
it; a builtin it calls runs in the margin ("Stacks" above).
Two functions that call each other are still refused: one function
under `@bound` is the form to write them in. `@bound` is the only
attribute a statement takes (SYNTAX §16), and `deox fmt` writes it on
the loop's line.

The promise is trusted, as a builtin's effects are: the checker does
not prove that a loop ends within `n` rounds. The sanitizer checks it.
Under `deox test -effects` a loop under `@bound(n)` counts its rounds
and the runtime aborts on the round past `n`, `effects: a loop of
dsp.settle, line 4, runs more than its @bound(16) rounds`; a function
under it is entered through an entry that pushes its name on the
task's stack of effects, which `dx_fx_depth` counts, `effects:
dsp.walk calls itself deeper than its @bound(8)`. Under the LLVM
backend such a function is compiled by the C one, as an annotated
function is, so that the counts are seen. The stack of effects keeps
1024 frames, so a depth past that is not counted.

What `@bound` does not say is what a round costs: that is the effects'
business, and how long the whole takes is left to measurement. A
bound the source could prove, a counter below a constant, is the
overflow proofs' open question again.

*Done.* `internal/checker/bound.go` checks the attribute and records
the unbounded loops as sources that break `@realtime`; the recursion
check of `nopanic.go` lets a function under `@bound` call itself;
`cgen/nopanic.go` counts its frames, and `cgen/effects.go` and
`body.go` emit the counts, with `dx_fx_bound` and `dx_fx_depth` in the
runtime. The parser, the formatter and the front end in deox
(tools/frontend) read and write the attribute before a loop. Tested by
`internal/checker/testdata/err/realtimebound.dx`, each loop form and
both recursions refused, a loop in a callee refused with its chain,
and every wrong argument; `testdata/ok/realtimebound.dx`, each form
accepted under `@bound` and the bounded `for`s without it;
`internal/parser/testdata/errors/message20.dx`, an attribute before a
statement that is not a loop; and `TestBoundSanitizer`, a loop and a
recursion past their bounds aborted under `-effects` in both backends.
No `@realtime` function of the standard library loops without a
bound, so none changed.

## Open questions

- **Overflow proofs.** Wrapping forms everywhere in `@nopanic` code
  are honest and tiring. Range facts (a `u8` widened, a counter below
  a constant) would admit most arithmetic; how far the bounds pass
  should go before it is a prover is not clear.
- **Per-instance inference.** Inferring a generic function per
  instance, as the C generator instantiates it, accepts more, and
  bends the rule of §3.1.
- **Frees under `@noalloc`.** Refusing a drop that frees is what audio
  code wants and more than an embedded heap needs; `@nofree` as a
  fifth effect is possible.
