# deoxlang — design specification

Status: draft. Inner workings here; syntax in SYNTAX.md.
Author: Gilles Chehade. Last updated: 2026-11-28.

## 1. Goals

deoxlang is a compiled, statically typed, general-purpose language meant to
cover the whole range from low-level system code to high-level programs such
as network services and APIs.

It exists because each of the languages it borrows from is missing something:

- **C** reaches the metal but is too fragile to write large programs in.
- **Rust** is safe and fast but demands lifetimes before a programmer can be
  productive.
- **Python** has excellent ergonomics, context managers in particular, but is
  not compiled.
- **Go** has the right concurrency model and feel, but its tracing garbage
  collector costs memory and makes foreign allocations painful.

Non-negotiable properties, in order:

1. **Safe.** Safe code cannot read freed memory, overrun a buffer, dereference
   null, or race on shared data. Undefined behaviour does not exist outside
   explicitly marked unsafe regions.
2. **Fast.** Native code, no tracing collector, no hidden allocation.
3. **Memory efficient.** Deterministic destruction, no heap kept alive waiting
   for a collector.
4. **Learnable.** A C or Go programmer should write useful code on day one
   without ever writing a lifetime annotation.
5. **Writable by agents.** Code will be written by people and by language
   models with no training corpus for this language. That makes four things
   design constraints rather than follow-ups: a single reference document
   that fits in a context window, compiler errors written as instructions
   with the edit that fixes them, one formatter with no options, and a
   context-free grammar. It also rules out syntax that diverges from Rust,
   Go, and Swift for the sake of brevity (SYNTAX.md §1).

Non-goals, for now: an ecosystem, a package manager, a standard library beyond
what the compiler and the runtime need, and self-hosting.

Audience: the author, alone, until the design stabilises.

## 2. Memory model

This is the central design decision; everything else follows from it.

### 2.1 Ownership and moves

Every value has exactly one owner. Passing a value to a function, storing it in
a struct, or sending it on a channel **moves** it: the previous owner can no
longer use it, and the compiler rejects any attempt to. There is no implicit
copying of owned heap data.

Plain structs of scalars have value semantics and copy freely; the compiler
knows which types are trivially copyable.

### 2.2 Borrows are lexically scoped

A borrow is a temporary, non-owning reference to a value. The rule that keeps
the language learnable:

> A borrow may only be used within the lexical scope that created it. It
> cannot be stored in a struct, global, or collection, sent on a channel,
> captured by an escaping closure, or otherwise outlive that scope. It may
> be returned only when derived from a borrowed parameter (§2.9).

This is checkable without annotations. The compiler never has to answer "how
long does this live?" because the answer is always "until the closing brace"
or, for a returned borrow, "as long as the parameter it came from".

Mutable borrows are exclusive: while a mutable borrow is live, no other borrow
of the same value may be used. Shared borrows may coexist. This is Rust's
aliasing rule restricted to the cases that need no lifetime inference.

"The same value" is a place: a variable and the fields selected under it.
A borrow of `b.members` and a mutation of `b.slow` are of different
values and do not conflict; §2.9 gives the exact rule.

A borrow of a temporary lives until the end of the enclosing statement.
So does a borrow that may be one: the value of `if c { xs } else {
make() }` borrows `xs` on one path and a temporary on the other, and
neither it nor anything reached inside it, a field, an element, a slice
or a borrowed result, can be bound to a name.

A **slice** `[]T` is a borrow that has a type: a pointer and a length
into storage that a list, an array or another slice owns. It copies
freely and is a borrow all the same. It may be a parameter, a local
variable, or a result declared `-> borrow []T`. It may not be a field, a
variant's payload, an element of a tuple or of an array, a type argument
(`Option[[]T]`, `List[[]T]`), what a channel or a counted object holds,
or a package-level value: each of those would carry the view out of the
scope that made it. A substring `text[a..b]` is a borrow of `text` in the
same way: it shares the buffer without touching its count (§5.2), and
`.copy()` makes it an owner.

### 2.3 Reference counting for everything that outlives a scope

When a value needs more than one owner or needs to outlive the scope that
created it, it lives in a **reference-counted** heap cell. Counting is
automatic, destruction is deterministic and happens when the last owner goes
away.

Design choices that keep counting cheap:

- The compiler elides count traffic for moves and for borrows, which are the
  common case. Counts are only touched when ownership is genuinely duplicated.
- Counts are **non-atomic by default**. A counted object is owned by a single
  task until proven otherwise (see §6.3). Only objects that are allowed to
  cross a task boundary use atomic counts.

This is the Rust `Rc`/`Arc` fallback promoted to the default, instead of the
borrow checker. The cost is a count increment in places where Rust would have
proven a borrow safe for free. The gain is that nobody writes a lifetime.

### 2.4 Cycles

Reference counting leaks cyclic structures. The language handles this in two
layers:

- **Backup cycle collector.** The compiler determines, per type, whether a
  value can participate in a cycle (it contains a counted pointer to something
  that can transitively reach its own type). Only those types carry a cycle
  bit in their header and are candidates for tracing. The collector runs on
  demand over candidate objects only; it never scans the whole heap and never
  stops the world. A struct of integers, a string, a buffer, a list of
  strings: none of these are ever traced.
- **Weak references.** A field may be declared `weak`. It does not own, it
  reads as `Option`, and it opts the containing type out of cycle candidacy
  when it breaks the only cycle. A programmer who cares about the last few
  percent writes `weak` on back-pointers and gets Swift's cost profile.

Model: Nim ORC for the collector, Swift for `weak`.

**Trigger.** The collector is synchronous trial deletion. A cycle-capable
object whose count drops but not to zero is a possible cycle root and enters
a root buffer if not already there. Collection runs when the buffer exceeds
a threshold, traces only from those roots and only through cycle-capable
objects, so its cost is bounded by the candidate subgraph, never the heap.
The threshold adapts: it doubles after a collection that freed little and
shrinks after one that freed a lot. An explicit call collects at a known
quiet point, and a per-program switch disables the collector entirely for
code that has made every back-pointer weak.

Implementation status: in. A box whose type can reach itself through
strong handles carries a descriptor (full drop, shallow drop, trace); when
its count drops without reaching zero it enters the task's root buffer,
and trial deletion runs over that buffer at an adaptive threshold, on an
explicit `runtime.collect_cycles()`, and when the task ends. Weak handles
keep only the memory: a box whose strong count hit zero is dead, its
value already dropped, and `upgrade()` on it yields `None`.

**The collector is per task, and a shareable type may not be
cycle-capable.** A type that can cross a task boundary (§6.3) and could form
a cycle is a compile error until a `weak` field breaks the cycle.
Non-shareable cyclic objects belong to one task and are collected by that
task, synchronously, with no synchronisation. Shareable objects are acyclic
by construction and never traced. There is no background collector thread,
no idle trigger, and no stop-the-world anywhere in the runtime; that is a
rule, not an optimisation.

### 2.5 Nullability

There is no null. A value that may be absent has type `Option[T]` and must be
unwrapped, through pattern matching or an explicit operator. Forced unwrap
exists, traps on absence, and is the programmer saying "trust me".

Implementation status: in. An `Option` over a handle (`ref`, `ref mut`,
`weak`, `chan`) is represented as the handle itself with null standing
for `None`, one word rather than a tag and a pointer, so the null the
language forbids is exactly what the representation uses; every other
`Option` carries a tag.

### 2.6 Runtime checks that cannot be disabled

In safe code, always, in every build mode:

- Array and slice indexing is bounds-checked and traps on violation.
  Indexing a map by a key it does not hold traps the same way.
- Integer arithmetic traps on overflow. Wrapping and saturating arithmetic
  exist as explicit operations. A left shift is a bit operation and
  drops what it shifts out; its count is checked (§11.10).
- Forced unwrap of an empty `Option` traps.
- A call of a `@cpu` function (SYNTAX §16) from a function that lacks
  one of its features tests the CPU first, and traps when it lacks the
  instructions, saying which and what to test.

A check is left out only where the source alone proves that it cannot
fail, which changes nothing a program can observe. The proofs are:

- a call of a `@cpu` function from a function compiled with its
  features, or under `if cpu.X()` for each one the caller lacks, `&&`
  joining them, closures there included (docs/hwcrypto.md);
- a constant index below the length of a fixed array, or one masked or
  reduced by a constant that keeps it below, `a[i & 15]` or `a[i % 16]`
  on a `[16]T`;
- `xs[xs.len() - k]` for a constant `k` of at least 1, since the
  subtraction traps below zero;
- an index variable `v`, or `v + j` for a constant `j`, that something
  known bounds where the index is evaluated: `v + k < c` with `c` no
  greater than the length of the fixed array, or `v + k < xs.len()` of
  the collection `xs` indexed, for a constant `k` of at least `j`
  (`k` is 0 when the test is on `v` itself). A `for v in lo..hi` loop
  says so in its body, as do the tests that guard code: the body of
  `if v < xs.len()` and of `while v + 1 < xs.len()`, the right of
  `v < xs.len() && ..`, the code after `if v >= xs.len() { return }`.
  `v < xs.len() - k` says `v + k < xs.len()`, as
  `for v in 0..xs.len() - k` does, since the subtraction traps when
  `xs` is shorter than `k`; `v <= xs.len() - k` and `..=` say one
  less, and `v + k <= xs.len()` for `k` of at least 1 says
  `v + k - 1 < xs.len()`. `let w = v` and `w = v` give `w` what is
  known of `v` there.
- **A load or a store of `N` lanes** (`Simd[T, N].load(xs, v)`,
  `x.store(&xs, v)`, below) is the `N` indices `v` to `v + N - 1` at
  once, under the same facts: proven by `v + k < xs.len()` with `k` of
  at least `N - 1`, which is what `v + N <= xs.len()` says, or by
  `v + k < c` with `c + N - 1 - k` no greater than the length of a fixed
  array, or by a constant `v` of at most that length less `N`. The
  slice is `xs`, `&xs`, or a whole view of one, `xs[..]` or `&xs[..]`;
  a store's `&xs` changes `xs`'s elements and not its length.

What a test says holds from the test to the first statement that could
change `v` or the length of `xs`: an assignment to either, `&v` or
`&xs`, a method that takes `xs` by anything but a borrow. A `for` loop
reads its bound once, so a bound on a length holds only if the body
does not change that length. A variable that a closure changes, a
package-level one or a `mut` parameter has no facts, but for a `mut`
slice parameter's length, which nothing but the function's own
assignment of the whole slice or `&xs` can change. The same tests
prove what `@nopanic` asks of a divisor, not zero after
`if d == 0 { return }` and at least 1 after `if d < 1 { return }`,
and of a shift count below the width (§6.1); the checks of a division
and a shift stay. An index computed
from the variable otherwise (`a[i - 1]`, `a[2 * i]`), a bound that is
another variable, a test on another collection: each keeps its check.

An index the source proves out of range is an error, not a check that
will trap: a constant index or slice past the end of a fixed array; an
index under a test that puts it past the end, `xs[i]` under
`if i >= xs.len()`; a load or a store at a constant offset whose lanes
go past the end of a fixed array; the variable of a loop that goes past the end on a
round the body cannot skip, `for i in 0..=xs.len() { xs[i] }` or
`for i in 0..5 { a[i] }` on a `[3]T`, when the index is evaluated on
every round and nothing in the body leaves the loop early.

There is no "danger" build flag that turns these off. A program that is wrong
stops immediately with a defined trap rather than continuing with garbage.
(Swift's stance; explicitly rejecting Nim's `-d:danger` and Rust's
release-mode wrapping overflow.)

### 2.7 Unsafe

Low-level code that needs raw pointers, manual allocation, unchecked indexing,
or foreign calls lives in `unsafe` regions. Inside them the language is
roughly C with better types. Outside them raw pointers do not exist.

Every unsafe region is syntactically marked so that a codebase can be audited
by grepping for them. Calling a foreign function is unsafe by definition.

Two packages give unsafe code what device registers and lock-free
structures need. `volatile.read(p)` and `volatile.write(p, v)` are
one access of a number through a raw pointer, which neither backend
merges, removes or reorders against another volatile access; they
order nothing else. `atomic.load`, `store`, `swap`, `compare_swap` and
`fetch_add` act on an integer through a raw pointer with one of C11's
orders, `atomic.Order.Relaxed`, `Acquire`, `Release`, `AcqRel` or
`SeqCst`, and `atomic.fence(order)` orders the memory operations
around it. The order is a variant written at the call, never a value
computed at run time, since it decides the instruction; a load that
releases, a store that acquires and a fence that is `Relaxed` are
errors that name the order to write. `compare_swap` fails with its
order less the release, and `fetch_add` wraps. Each call but a
fence's is in `unsafe`, and the pointee is a number of at most 64
bits, an integer for an atomic. `ffi.ptr_at[T](addr)` is the pointer
to an address, and `ffi.address(p)` the address a pointer holds.

What neither reaches, a special register, port I/O, a barrier or an
instruction with no portable form, is written as inline assembly: an
`asm` statement inside `unsafe`, with a block per architecture whose
operands name the values it reads, the places it writes and the
registers it changes (SYNTAX §12, docs/asm.md). The checker holds a
block to its operands: their types fit their registers, outputs are
mutable locals, a local is assigned after the statement when every
block writes it, a block that reads a `Secret` writes only secrets
(§4.6), and a build for an architecture with no block is an error.
What the instructions do is the author's, as a C function's is.
A block may not name the stack, frame and instruction pointers, nor
the registers LLVM keeps as a base pointer, `rbx` on amd64 and `x19`
on arm64: a block that writes one, as `cpuid` writes `rbx`, saves it
by hand in a register of its own. Without `options(nomem)` the
compilers write memory back before the block and read it again after;
without `preserves_flags` the flags are lost; without `nostack` an
amd64 block runs below the red zone. A block is never removed, nor
moved across another, a `volatile` access or an atomic.
Both backends compile the amd64, arm64 and riscv64 blocks.

### 2.8 Deterministic cleanup

Because destruction happens when the last owner leaves scope, resource cleanup
is a property of the type, not of the call site. A type declares its
destructor as `fn (x: own T) drop()`; inside it, the receiver's fields are
released at the end without calling the method again. A file, a lock guard, a
transaction: each closes itself when dropped. Python's context manager is the
special case where the resource is scoped to a block; here it is the general
case, and a `with`-style block is sugar for "a scope that owns this value".

A type with a destructor is an owner whatever it is made of. A struct
around one raw pointer or one descriptor would otherwise be trivially
copyable, like its field; with a `drop` it moves, it is dropped exactly
once, and it has no `copy()`, since a copy made field by field would
release the same resource twice.

Panics unwind the stack and run destructors on the way out, so cleanup is
reliable even on failure.

What Python's `__exit__` does with the exception in hand, deciding whether
to commit or roll back, is expressed as the **guard pattern**: the
destructor does the failure action, and the success action is an explicit
call that consumes the value so the destructor never runs. There is no hook
that can see or swallow an error on the way out.

That consuming call is written with a pattern. Taking a struct apart,
`let Writer{ sink, buf: _ } = w`, moves its fields into the bindings,
drops the fields no binding takes, and ends the value without its
destructor: there is nothing left for it to run on. For a type that
has a destructor only the package that declares it may write this, as
only that package may read the type's private fields, so a caller
cannot skip a destructor: it can only call what the package offers,
such as an `into_inner()` that flushes and hands back what the value
wrapped. A `forget(x)` that any package could call on any value was
the alternative and was not taken: it leaks whatever the fields own
unless each is dealt with by hand, and it makes "the destructor runs
exactly once" a convention where the pattern keeps it a rule with one
exception, visible in the type's own file.

### 2.9 Borrow elision: when counts move

Implementation status: the checker in `internal/checker` enforces all of
this section: moves, borrow scoping, explicit copies, parameter modes,
returned borrows, shareability, and exclusivity. Moves are tracked per
path: what a branch, a match arm or an `or` fallback moves before it
leaves through `return`, `break`, `continue` or `panic` is moved on
that path only, so `let v = lookup() or return cache` leaves `cache`
usable where the lookup succeeded. A borrow local records
the places it derives from and lives until its scope ends; while it
lives, assigning to a place that overlaps one of them, calling a mut
method on it, passing it as `&x`, or moving it is an error that names
the borrow (the exact rule is under Exclusivity below). Within one
call, `&x` may not appear together with any other use of a place that
overlaps `x`, and the
rule reaches into the operands: a closure passed to a call that holds
`x` by mut may not use `x`, and an operand that changes `x` may not
sit beside one that borrows from inside it, as in
`xs[0].push(grow(&xs))`. Operands are evaluated left to right in both
backends, and outside a call an operand that is read where it lies may
not be followed by one that changes what it reads, as in
`xs[0] == take_all(&xs)`. An assignment evaluates its right side before
it locates its target, so `xs[i] = f(&xs)` is defined. The
dynamic exclusivity flag is in: a sixteen-bit field of the box header
counts the borrows kept through `ref mut` handles, every form of them
(a `let`, the bindings of a `match`, an `if let` or a `while let`, a
`for` loop) and in every box on the way; a change through a handle
requires the count to be what the checker has accounted for through
that same handle place, and a mut method call through a handle, on
the object or on one of its fields, holds it exclusively for the call,
so a borrow or a change made through another handle meanwhile traps
with a message naming the rule (the exact rule is under Exclusivity
below). A borrow made for one call or one operator counts itself the
same way, for that operation, when what runs meanwhile could reach
another handle to the object, which its types tell. Nothing is atomic: what a `ref mut` can reach never crosses a
task. A borrow through a handle also holds, statically, the place the
handle is stored in, so the object outlives the borrow (below, under
Exclusivity).

The rule in one sentence:

> A count changes only when an owned handle is explicitly duplicated or
> dropped. Borrows, moves, returns, and field access never touch a count.

The rest of this section makes that sentence hold without annotations.

#### Parameter modes

Every parameter has one of three modes, written in the signature:

- **Borrow**, the default. The callee gets shared read access for the
  duration of the call. No count traffic. The callee may read the value,
  project fields out of it, and pass it on as a borrow to other functions.
  It may not store it, send it, capture it in an escaping closure, or return
  it except as a derived borrow (below). If it needs to keep the value it
  makes an **explicit copy**, and that is where the increment appears,
  visibly, at the point of need.
- **Mutable borrow**, written `mut`, the keyword that means "this may
  change" wherever it appears. As above with exclusive access: for the
  duration of the call nothing else may read or write the caller's value.
- **Move**, written `own`. Ownership transfers; no count traffic, the handle changes hands.
  The callee may store, return, or send it. The caller cannot use it
  afterwards and the compiler rejects any attempt.

Moves are implicit at the call site when the parameter is in move mode: pass
the value, lose it. **Duplicating a counted handle is never implicit.** This
is the inverse of Swift, which copies implicitly and moves on proven last
use, and it is what makes every count increment greppable in source.
Trivially copyable types copy implicitly because there is nothing to count.

The compiler may turn an explicit copy followed by a drop into a move when
the source is dead afterwards. That optimises code the programmer wrote; it
never changes what the code means.

#### Returned borrows

Without an exception to §2.2, every accessor would return a counted copy and
reading an element out of a list would cost an increment. So:

A function may return a borrow **derived from one of its borrowed
parameters**. The returned borrow lives exactly as long as that parameter's
borrow does at the call site. Which parameter it derives from is:

- elided when there is exactly one borrowed parameter, or when there is a
  receiver, in which case it is the receiver;
- otherwise named explicitly, by parameter name, in the return type.

A slice parameter is a borrowed parameter here, though a slice copies
freely: `fn first(xs: []string) -> borrow string` returns an element of
what `xs` views, and `fn tail(xs: []T) -> borrow []T` a part of it. At
the call the result borrows what the argument does, the array or the
list that was passed. Inside, the result must be reached from the
parameter itself, `xs[i]` or `xs[a..b]`: a slice first held in a local
is refused, since what a local slice views is not tracked.

The way from the parameter may pass through `ref` handles it holds:
`fn (c: Column) i64s() -> borrow []i64` may return
`c.buf.ints[c.start..c.end]` where `buf` is a `ref Buf`. No handle
changes the object behind a `ref`, and the parameter keeps its handle,
so the object, for as long as the caller's borrow of it lasts. A `ref
mut` on the way is refused: another handle may change its object
meanwhile. This is how a value that shares its buffers by count, as a
frame's columns do, lends them as slices.

A returned borrow is shared, with one exception: `-> borrow mut E` is
the result of a method `index_mut` from a `mut` receiver, and of no
other function (§3.1). It is a place in the receiver, reached from it
by fields and built-in indexing (or through another type's
`index_mut`), and it is never bound to a name: `m[i, j]` calls it
where an element is changed, and the borrow ends with that statement,
as the place `m[k]` of a `Map` does. While it lives, the receiver is
borrowed mutably under the rules above, so `swap(&m[0], &m[1])` is
refused as two mutable borrows of `m`. A call of `index_mut` by name
is refused.

This is Rust's lifetime elision rule with the lifetimes removed. There are no
lifetime variables, no generic lifetime parameters, no variance, and no
struct ever holds a borrow. Those four are where Rust's difficulty lives;
returning a view into a receiver is not one of them. The one struct
that holds a borrow is an `@arena` struct or enum (docs/arenas.md), and
what it holds is `borrow T` or `Option[borrow T]` of a value its own
arena made: to the checker such a borrow is a view of the arena, as a
slice is of what it slices, and the rules above keep it in the arena's
scope.

What arenas a function is given, an `arena.Arena` and borrows of what
arenas made, are taken to be **one arena**: inside, the function may
store any of them in another (a node made from a parameter, a `mut`
field set to one), and return any of them, the elided source of a
result `-> borrow T` or `-> Option[borrow T]` being the Arena if there
is one. Each call is checked to give it what one arena made, and such a
function with two or more of them is not a function value. This is the
one region a function sees, as a value has the one region of the arena
that made it.

An `@arena` type may own a string, a list, a map or a `ref`: the arena
drops them when it is reset or released, the newest first. A type with
a destructor is refused in it, as is an interface or a closure, which
may hold one. A field declared `mut` is assigned whole through any
borrow of the value; it is a borrow, an `Option` of one or a plain
value, reading it copies it, and nothing borrows into it.

#### Closures

A closure passed to a borrow-mode parameter captures by borrow, because the
callee cannot keep it and so the borrow cannot escape. A closure passed to a
move-mode parameter, stored anywhere, or handed to a spawned task must
capture by move or explicit copy. The callee's parameter mode decides; there
is no escaping annotation on the closure itself. The one exception is the
closure a task scope's `start` is given: its task ends before the `with`
does, so it borrows what is declared before the `with` (§6.1).

A closure may be called more than once, so inside its body its captures
are borrows and cannot be moved out; copy them. A capture by borrow is
the variable itself: an assignment to it inside the closure is seen
outside, where a closure that captured by move writes its own copy. The one exception is a
spawned closure, which runs exactly once and may consume what it captured.
`spawn f(args)` likewise passes every non-trivial argument by own: the task
may outlive the caller's frame, so it cannot borrow from it. The callee
is a named function, a method that takes its receiver by own (or whose
receiver is trivial to copy), or a function value that is shareable: a
named function held in a variable, a closure without captures, a type
parameter bound `fn(...) + shareable`. The value and the arguments are
evaluated where the spawn is written. A method reached through an
interface, a type parameter or a handle, a built-in method and a
function value that may carry an environment are refused: write
`spawn fn() { ... }`, which says what the task captures.

A closure value owns its environment: it is not trivially copyable and not
shareable. One that cannot outlive the call it is passed to keeps its
environment on the caller's stack and costs no allocation.

#### Iteration

Iterating a collection borrows it for the duration of the loop and yields
elements as borrows derived from it. Mutating the collection inside the loop
is rejected by exclusivity, whatever the loop binds: a loop over a list, a
map, a set or a slice holds the collection even when its elements are
numbers or the pattern is `_`, because the loop itself reads storage that a
push or an insert may move. A loop that must change what it walks walks an
index instead. A fixed array is walked where it lies and its storage
never moves: while its elements are numbers, which the loop copies, the
body may change the array, and each round reads its element as it is
when the round begins.

#### Exclusivity and the one runtime cost

A borrow **freezes the place it derives from**: while a shared borrow of a
place is live, nothing that overlaps that place can be mutated or moved;
while a mutable borrow is live, nothing else may touch it. Because every
borrow is scoped, the compiler checks this statically.

A **place** is a variable and the sequence of field names selected under
it: `b`, `b.members`, `s.config.limits`. The variable may be a local, an
`own` or `mut` parameter, or a borrowed one. A borrow records the place
it was taken from, and a place stands for everything stored under it.

> Two places **conflict** when they are rooted at the same variable and
> the path of one is a prefix of the path of the other, equal paths
> included. `x.a` conflicts with `x.a`, with `x.a.b` and with `x`; it does
> not conflict with `x.b`.

While a borrow lives, each of these is refused when its place conflicts
with a place the borrow holds: assigning to the place or through it,
passing it as `&p`, calling a method on it that takes its receiver by
`mut` or `own`, and moving it. An operation on a whole variable
(`x = y`, `&x`, a `mut` method called on `x`, passing `x` by `own`)
has the place `x` and so conflicts with every borrow under `x`: the
callee may touch any field. Sibling fields never conflict, so inside a
method `let m = b.members.get(id)` leaves `b.slow.push(id)` free, while
`b.note(id)`, which takes all of `b` by `mut`, stays refused until `m`
goes out of scope.

Only field names extend a path, and a tuple's positions are field
names: `t.0` and `t.1` are sibling places, so `f(&t.0, &t.1)` is allowed
and a borrow of `t.1` leaves `t.0` free. These **end the static path**:
what is reached through them borrows the place reached so far, whole.

- An index or a slice: `xs[i]` and `xs[a..b]` borrow `xs`, because two
  indices cannot be proven distinct, and a push may move every element.
  A map index `m[k]` is the same: it borrows `m`.
- A call that returns a borrow: `b.members.get(id)` borrows `b.members`,
  the place of the receiver or of the named parameter the result derives
  from. A map lookup is such a call.
- A payload: what `?`, `or`, or a variant or tuple pattern reaches inside
  `x.state` borrows `x.state`, since assigning `x.state` would drop it.

A counted handle does not end the path; it adds a level to it. What is
read through a handle stored at `p` is inside the object behind it, and
that object is only known to live while the handle stays at `p`. So a
borrow taken through a handle **holds the place of the handle**: while
it lives the handle cannot be assigned, moved or passed by `&`, and
neither can anything it is stored in.

```
let mut h = ref mut Noisy{ name: f"n{1}" }
let a = h.name
h = other            // refused: a borrows h.name, and this drops the object
```

This holds for `ref` as for `ref mut`, for a handle in a field
(`s.h.name` holds `s.h`), in a collection (`xs[0].name` holds `xs`), or
in another object (`p.inner.name` holds `p` and `p.inner`), for the
bindings of a `match`, `if let` or `while let` and for a `for` loop
through a handle. The walk `while let Some(n) = cur.next { cur = n.copy() }`
is refused for that reason, `n` being read through `cur`: take the next
handle in a scope of its own, `let next = match cur.next { Some(n) =>
n.copy(), None => break }`, then assign. A borrow through a temporary
handle, `make().name`, lasts for the statement, like any borrow of a
temporary.

A change made through the same place, `h.name = x`, `h.rename()`,
`&h.items`, is one level down too and is checked by the same prefix
rule against the borrows taken there: `let a = h.items.get(0)` refuses
`h.items.clear()` and leaves `h.hits` alone. The place may lie as deep
in the object as fields and elements reach, `h.a.name = x`,
`h.items[1] = x`, `h.items[1].name = x`: it is assigned as it is passed
by `&`, under the same checks. A change never conflicts with a
borrow of the place the handle itself is stored in, so a binding that
is a handle may be assigned through, as in `Some(n) => { n.name = x }`.
A borrow that a call returned through a handle may point anywhere in
the object, behind further handles included. A `ref mut` handle handed
to a call may not sit beside an operand that points into the object
behind it, `f(h.name, h)`: the callee could change the object under
the borrow, and the checker can see that it is the same handle. What a
second handle to the same object does, in the callee or elsewhere,
cannot be seen statically and is covered by the two layers below.

A variable that holds a slice borrows what the slice views from its
declaration to the end of its scope, like any borrow local:
`let s = xs[0..2]` makes `xs` read-only while `s` lives, and so does a
slice of a field (`b.items[..]` holds `b.items`), of another slice, of a
borrowed result, or one joined from two branches. Unlike other borrow
locals it may be declared with `let mut` and assigned again, and then it
holds **everything it was ever assigned**: after `s = ys[..]` both `xs`
and `ys` are read-only until `s` goes out of scope, because which
assignment ran last is not known where `s` is used next. Narrowing,
`s = s[1..]`, adds nothing and is allowed anywhere. A view of something
new must outlive the variable, and cannot be taken up inside a loop or a
closure that the variable was declared outside of, where code already
checked would run again with the new view in place. A `mut` slice
parameter may only be narrowed: the caller goes on tracking its variable
as a view of what it passed. Its argument is a slice variable, `&s`, or
a view made for the call, `&xs[a..b]` or `&xs[..]`, of an array, a List
or another slice that the caller may change: a mutable borrow of `xs`
for the call, under the rules of any `&` argument, through which the
callee writes the caller's elements (`fn zero(buf: mut []u8)`). An
array or a List is not passed whole, `&xs`: write `&xs[..]`. A function returns a slice only as a borrow
derived from a borrowed parameter, which may itself be a slice. Writing
through a slice variable, `s[0] = x`, changes what it views: it is in
the way of every other borrow of that storage, and not of its own.

A struct pattern does extend the path: over a place, the bindings of
`Name{ a, b }` borrow `x.a` and `x.b`. A borrow taken from a borrow
local holds the longer place (`let a = x.inner` then `let b = a.field`
holds `x.inner.field`), and keeps holding it if it leaves the block or
the match arm that made it. A value that may come from several places,
`if c { x.a } else { y.b }` or a `match` whose arms differ, holds all of
them, and a tuple written as a match subject holds one place per
element. A borrow may not leave a block as its value when it borrows
from a variable declared in that block.

The same rule orders the arguments of one call: two `&` arguments, or a
`&` argument and any other argument that is read where it lies, or the
receiver, may not have conflicting places. `f(&x.a, &x.b)` is allowed;
`f(&x.a, &x.a)` and `f(&x, &x.a)` are not.

**An argument is a borrow whatever its type.** A number, a bool, a rune
or a raw pointer is copied where it is evaluated, and is finished
there. Every other argument is handed to the callee where it lies: a
struct, a tuple, an array or an enum is a use of its place until the
call returns, even when its type is trivial to copy, and even when the
parameter is `own`, whose copy is made as the call is made. So with a
`p` of two integers, `first(p, bump(&p.x))` is refused like any other
borrow beside a change: evaluate one of the two into a variable first,
or pass `p.copy()`. Without the rule the callee would see `p` as it was
before `bump` ran or after, depending on whether the value travels in
registers or by address (§10, calling convention). A value passed by `own` conflicts the same way
with every other use of it in the call. The rule reaches into the
operands: one that changes a place may not sit beside one that borrows
from inside a conflicting place, as in `xs[0].push(grow(&xs))`, while
`f(x.a, grow(&x.b))` is allowed. A closure passed to the call uses,
whole, each variable it captures: it may not use a variable the call
holds by mut or takes by own, it may not change one that another
operand borrows, and its body may not mutate a variable while a borrow
of it lives outside the closure. A slice argument is a use of what it
views, written `xs[a..b]` or made from a list or an array.

**Evaluation order.** Operands are evaluated left to right, as written:
the operands of an operator; the receiver of a call and then its
arguments, named ones in the order they are written and not in the order
of the parameters; the elements of a tuple or an array literal and the
fields of a struct literal, in the order written; the parts of an
interpolated string, each formatted before the next is evaluated; the
collection of an index before the index, and the lower bound of a range
or a slice before the upper. `&&`, `||` and `or` evaluate their right
side only when the left does not settle the result. The one exception is
assignment: `target = value` and `target += value` evaluate `value`
first and then locate `target`, so `xs[i] = f(&xs)` stores into the list
as `f` left it. Both backends implement this order; the C backend
computes an operand into a temporary wherever C would leave the order
open.

An operand that is copied where it is evaluated, a number, a bool, a
rune or a raw pointer, is finished there: `n + bump(&n)` reads `n`
and then calls. An operand that is read where it lies is still needed
after the operands that follow it: the left side of `==`, `<` or `+` on
strings, structs, tuples and other values that are not copied, the
collection of an index, a fixed array included, an element of a tuple
of borrows written as a match subject. Such
an operand may not be followed, in the same expression, by one that
changes or moves a place it reads from, or that hands a callee the
`ref mut` handle it was read through (another handle to the same object
is the run-time count's, below):

```
xs[0] == take_all(&xs)       // refused: == reads xs[0] after take_all has run
xs[grow(&xs)]                // refused: the list is located, then changed
take_all(&xs) == xs[0]       // allowed: the change comes first
f"{xs[0]} {take_all(&xs)}"   // allowed: xs[0] is formatted before the call
xs[0].len() == grow(&xs)     // allowed: a length is a copy
```

The message says what to do: evaluate one of the two into a variable
first, or copy what is read. The operands of one call follow the
stricter rule above, whatever their order.

Moves stay per variable: a field cannot be moved out of its struct, and
a moved variable is gone whole. What takes a value out of a place that
stays is an exchange: `replace(&x.field, v)` puts `v` there and returns
what the field held, `swap(&a, &b)` exchanges two places, and an
`Option` field gives up its payload with `x.opt.take()`, which leaves
`None`, or `x.opt.replace(v)`. They are prelude functions under the
rules of any `&` argument, so they work on a field, an element, and
through a `ref mut` handle: `let job = h.current.take()`. The value of an `if`, of a `match` arm or
of a block is no exception: it owns what it holds unless it is a borrow,
so a variable written there is moved on that path, as in
`if c { a } else { b }`, and a field of an owned variable is refused
there as anywhere else. `Ok(r) => r.body`, where `r` owns the payload of
a temporary, would hand out `body` and then drop `r` with `body` in it;
write `r.body.copy()`, or take the payload apart in the pattern,
`Ok(Reply{ body, status: _ }) => body`, which drops the fields no binding
takes.

A field of a temporary is the one field that moves. No variable owns
the result of a call, of a `?`, of an `or`, of a block, an `if` or a
`match`, or a literal, so `make().body`, `f()?.body` and `tup().1`
written where a value is kept take the temporary apart: the field
leaves, and the fields that stay behind are dropped one by one at the
end of the statement, as the struct pattern above does. The same holds
down a path, `make().inner.body`, and for the subject of a `match`, an
`if let` or a `while let`, whose bindings then own the payloads. Read
and not kept, as in `make().body.len()`, the temporary is dropped
whole. A type with a destructor is never taken apart: a field of such
a temporary is a borrow that lasts for the statement, and keeping it
takes a `.copy()`. An element of a temporary collection, `make()[0]`,
is a borrow as well.

The temporaries made for the subject of an `if let` or a `while let`
live as long as the bindings may borrow from them: the whole `if`, its
`else` included, and one round of the loop.

**Temporaries are dropped in the reverse of the order they were made**,
at the end of their statement, whatever made them: a call, a literal,
or an `if`, a `match` or a block used as a value. In `f(make(1), if c {
make(2) } else { make(3) })` the second argument is dropped and then the
first, after `f` has returned, and a temporary made for an earlier
operand is there for as long as a later one is being evaluated. The
temporaries of a condition are the one early case: what is made to
evaluate the condition of an `if` or of a `while`, or a guard, is
dropped as soon as the bool is known, before either branch runs, since
nothing can borrow from it any more; an `if` in the middle of an
expression drops its condition's temporaries there and no others. Both
backends follow this order, and `temporder.dx` holds them to it.

That check cannot be static across two counted handles to the same object:
if one handle borrows a field and another replaces that field, the borrow
dangles. This is precisely what Rust's borrow checker exists to prevent, and
there is no borrow checker here. Two layers close the hole:

- **Counted objects are immutable by default.** A counted string, a parsed
  configuration, a request, a tree built once and then read: none of these
  ever need a check, and a shared borrow into them is always safe because
  nothing can replace what it points to. This is also how most real sharing
  looks.
- **Mutable counted objects are declared as such and carry a dynamic
  exclusivity flag.** Taking a borrow through such a handle checks and sets
  the flag; a conflicting borrow traps. The flag is a byte in the object
  header and is **not atomic** for objects that cannot cross tasks, which is
  most of them. The compiler elides the check whenever it can see that the
  handle is unique or that no conflicting borrow can be live. This is
  Swift's runtime exclusivity enforcement, restricted to objects that opted
  into mutation.

**What takes the count, and what checks it.** A borrow that is kept
counts itself in every `ref mut` box it was read through, from where it
is read to the end of the scope that keeps it: a `let`; the bindings of
a `match` or an `if let`, for the whole match or if, the arms that bind
nothing and the else branch included; those of a `while let`, for one
round; a `for` loop. What the borrow is made of does not matter: a
field, an element, a slice, the result of a call that returns a borrow,
the value of a branch or a block, in which case it is held where the
value lands. The handle is evaluated once, where the borrow is read.

A borrow made for one operation, an argument of a call or its receiver,
an operand of an operator, a collection being indexed, a part of an
interpolated string, lives until that operation is done. The static
rules cover it against the handle it was read through. It takes a count
for the operation only when the code that runs meanwhile could reach a
`ref mut` handle to an object of the same type: the callee, through
another argument, its receiver, what a closure argument mentions, the
borrowed value itself or a package-level value; an operand evaluated
after it, through what it passes to a call or changes. Types alone
decide: a value leads to a handle through its fields, payloads,
elements and handles, and a closure with an environment, an interface
and a type parameter may hide one.

```
f(h.name)            // no count: nothing f is given leads to a handle
f(h.name, g.name)    // no count
f(h.name, k)         // k is a ref mut of h's type: h.name counts until f returns
node.depth()         // a Node holds handles to Nodes: the object counts for the call
h.items.len()        // no count: len() runs no code
h.name == wipe(k)    // h.name counts until == is done: wipe(k) traps if it changes h's object
```

A number, a bool or a raw pointer is copied where it is read and never
counts; a larger value that is trivial to copy does, since a callee may
be handed it where it lies. A place passed by `&` through a handle
counts the same way from where it is located, and for the call itself
the object is held exclusively, as by a mut method: the callee may
read it through another handle, and may neither change it nor keep a
borrow of it that way while it writes through the place. Two places
passed by `&` through the same handle place, `swap(&h.a, &h.b)`, share
one hold.

A change through a handle, an assignment, a `&` argument, a mut
method on the object or on one of its fields, checks the count of its
box. It may find exactly the borrows the checker has accounted for:
those live in the same function that were read through the same handle
place, which the place rule has already found disjoint from the change,
and the borrows that an operation around the change counts for itself
through that place, as `h.name` in `f(h.name, bump(&h.hits), k)`.
Any other count is a borrow through another handle, and the change
traps.

```
let a = h.name
h.hits += 1          // goes ahead: a sibling of h.name, through h
k.hits += 1          // traps: k is another handle, and the object is borrowed
match h.state {
    Running(job) => print(job)
    Idle         => { h.state = State.Running(job: "next") }   // goes ahead
}
```

The checker accounts for a borrow only where it can name the handle's
place, a variable and the fields under it. A handle reached through an
index or a call (`hs[0].name`), a borrow joined from two branches, and
a handle captured by a closure are counted and not accounted for: a
change through that same handle traps while such a borrow lives, sibling
field or not. The way out is the usual one: copy what is needed before
the change, end the borrow's scope first, or bind the handle to a
variable (`let h = hs[0].copy()`) and work through that.

That flag is the tax that replaces lifetimes. It is paid only by mutable
shared objects, only on borrows the compiler cannot prove safe, and it costs
a byte compare. Data races across tasks are prevented statically by the
shareability rule (§6.3), so the flag never needs to be atomic in safe code.

#### Pattern bindings

A `match`, `if let`, or `while let` on a **variable** binds its payloads as
borrows of that variable, or of the place matched when the subject is a
field path; the variable is not moved and may be reassigned
after the match. Only a **temporary** subject (a call result, a received
value) hands its payloads over as owned values. A `let` destructure of a
variable moves it. This is what makes "replace the best candidate so far"
writable without a non-lexical borrow checker: match by borrow to decide,
then assign. Moving a payload out of a variable through a pattern is
asked for with `own` before the subject, in `match`, `if let` and
`while let` (SYNTAX.md §20): the variable is consumed whether or not
the pattern matches, and what no binding takes is dropped there.

Changing a payload where it lies is asked for with `mut` in the same
place: `match mut x`, `if let P = mut x`, `while let P = mut x`.
The subject is then a place the function may change, as `&x` asks of
an argument, and each binding is that part of the subject itself, with
the standing of a `mut` parameter: it is assigned, passed by `&`
and is the receiver of `mut` methods, and it cannot be moved out of.
It is the third of the three words a parameter has, and it means the
same thing: a borrow by default, `own` to take, `mut` to change. A
binding holds the part it names for as long as it is in scope, as a
mutable borrow at a call does for the call: the subject cannot be
assigned, moved or dropped under it, a call cannot be handed the
binding by `&` and the subject besides, and the bindings of one arm
hold separate parts (`x.Rect.w` and `x.Rect.h`), so one does not lock
out the other. That holds for a subject that is an element or a map
entry too, `match mut xs[i]`, though an index ends the static path
(§2.9): the element is located once, for the match, so the parts its
pattern names are as apart as the fields of a variable, while the
collection itself is held whole, against a push, another index or a
second match of it, for as long as a binding lives. A binding that is
itself matched with `mut` holds what that match binds inside it:
assigning it under them is refused. An arm that binds nothing may replace the subject,
which is how a state machine steps: `Idle => state = State.Running(0)`.
The subject is not reached through a `ref mut` handle, where
exclusivity is a run-time count that an arm of any length would hold
(§2.9): there a field is assigned through the handle, or exchanged
with `replace`. A guard reads the bindings, as it does in any match.

A match arm may have a **guard**, `pattern if cond => body`. The guard
is evaluated after the pattern has matched and before the arm is
chosen; when it is false the next arm is tried, against a subject that
is as it was. That fixes what a guard may do. In it the bindings are
borrows whatever the subject is, a variable, a temporary or the
subject of a `match own`: they become owned values, and the payloads
that no binding takes are dropped, only once the guard has held, so a
guard that fails has moved nothing out of the subject. A guard may not
move any other variable either, since the arms below would run after
the move, and it may not leave through `?`, `return`, `break` or
`continue`, with the subject still to be matched. It is evaluated once
for each arm that reaches it, in order, and its temporaries are dropped
before the arm's body runs. For exhaustiveness a guarded arm covers
nothing: it is left out when the checker asks whether every value is
matched and whether a later arm can be reached, and is itself
unreachable when the unguarded arms above it already match all it
does. `name @ pattern` binds the whole of what `pattern` matched, as a
borrow where the bindings borrow and as the owner otherwise; an owner
leaves nothing for the pattern beside it to bind, which is refused.

What a pattern binds exists only where the pattern matched: the then
branch of an `if let`, the body of a `while let`, the one arm of a
`match`. The `else` branch of an `if let`, as a statement or as a value,
and each later `else if`, runs with nothing bound, and a name the pattern
used means there what it meant outside.

#### What a borrow cannot do, listed once

Be stored in a struct, global, or collection. Be sent on a channel. Be
captured by an escaping closure. Be returned, unless derived from a borrowed
parameter. Outlive the scope that created it. Coexist with a mutation or a move
of a place that conflicts with the one it borrows. Everything a borrow cannot do, an explicit copy to an owned handle can,
and that copy is the only place a count moves.

## 3. Type system

- **Strong and static.** Every value has one type known at compile time.
  There are no implicit conversions: an 8-bit integer does not silently widen
  to 64 bits, an integer does not become a float, a byte buffer does not
  become a string. Conversions are explicit and visible. Distinct named types
  over the same representation are distinct types, so a file descriptor and a
  byte count cannot be confused even if both are integers.
- **One exception, deliberately: an array or a `List` passed to a borrowed
  slice parameter.** `total(a)` with `a: [3]int`, `total(xs)` with a
  `List[int]` and `total([1, 2, 3])` are accepted where `total` takes a
  `[]int`, as if `a[..]` had been written. It is not a conversion of a value:
  a slice is a borrow (§2.2), an unmarked parameter is a borrow, and
  borrowing all of an array for the length of a call is what passing it by
  borrow already means. The argument only has to outlive the call, which a
  variable does and a temporary does too, since it lives to the end of its
  statement. Nothing is copied and no type changes representation, which is
  what the rule against implicit conversions is there to prevent. It stops
  at the call: a slice that is stored in a `let` or returned is written
  `a[..]`, because there the borrow outlives the expression and should be
  seen; `mut` and `own` parameters take what they name; and a spawned
  task takes no slice at all, since it may outlive what the slice borrows.
- **Inferred locally.** Types of locals are inferred from their initialiser;
  function signatures, struct fields, and package-level declarations are
  always explicit, so a reader never needs the compiler to know a type.
- **Generics from day one**, monomorphised. A counted language without generic
  containers is unusable, and monomorphisation is what makes them free.
  Details in §3.1.
- **Sum types** with exhaustive pattern matching. `Option` and `Result` are
  ordinary sum types from the standard prelude.
- **Interfaces are structural**, as in Go: a type satisfies an interface by
  having the methods. A type may also declare that it implements an interface
  explicitly, so the compiler checks the intent and reports the mismatch at
  the declaration rather than at the use site.
- **Marker properties are inferred** from a type's contents, not declared:
  trivially copyable, copyable at all, can-form-cycles, shareable across
  tasks (§6.3).

### 3.1 Generics

**Bounds are interfaces, written inline, with a `where` escape.** A type
parameter is constrained by naming an interface, satisfied structurally.
A `where` clause exists for what inline bounds cannot express: a relation
between two type parameters, or a constraint on an associated type. It is
the escape hatch, not the norm.

**Interfaces may have associated types.** An iterator names what it yields;
a container names its element type. Without this every such interface needs
a type parameter that every use site repeats; this is the corner Go is still
working its way out of. `where` is what constrains them.

**An unconstrained type parameter can only be moved.** Generic code may
store, move, and drop a bare `T` and nothing else: no copy, no comparison,
no hashing, no formatting. Everything else requires a bound. Rust's default,
the opposite of C++'s, and what makes generic code mean what it says.

**Marker properties are bounds.** Trivially copyable, copyable, and
shareable across tasks are nameable as bounds. A channel of `T` requires `T`
shareable; a function that duplicates its argument requires it copyable.
Inferred for concrete types, checked for generic ones, declared nowhere.
`numeric` implies the three, since every type that meets it is a
built-in number or a named one over a number, and a `numeric` parameter
is the one type parameter with a default value (§11.2): `T()` is its
zero, so `let mut acc = T()` starts a sum over any number type. It is
`formattable` too, and an f-string formats it as it formats the
number type, through that type's own `format()` when it has one.
`float` narrows `numeric` to the float types, and gives all that
`numeric` gives.

**A generic body may branch on its type parameter.** `match type T`, on
a type parameter of the function or its receiver, names in each arm
types `T`'s bounds allow, joined by `|`, and ends with `_`, since no
bound is a list of types. An arm that names one type is checked with
`T` that type, so in `f32 => return matmul_f32(a, b)` a `Tensor[T]` is
a `Tensor[f32]`; each instance compiles the first arm that names its
type, or `_`, and none of the others. A named number is its own type,
not the one it is named over. This is how a kernel written once over
`T` takes a vector path for `f32` (docs/tensors.md).

**A bound can ask about fields.** `fields[B]` is satisfied by a struct
each of whose fields, those the bound's package can name, satisfies
`B`, and `for f in fields[T]` walks them: checked once, with the field's
type a type parameter bounded by `B`, and unrolled per struct by code
generation, so a describer, a field-wise equality or a serializer is
written once and costs what the hand-written version costs. A bound may list
alternatives, `fields[int | string | Encode]`, and `match type f.type`
picks the arm a field takes, checked to cover them and compiled only for
it. The marker `formattable` is what an f-string interpolates. A field
may carry tags, `@tag("json", "id")`, and so may an enum's variant,
which the compiler does not interpret: `f.tag("json")` is an `Option[string]` the build fixes, read
by the library the key is for. A literal `T{ for f in fields[T] { ...;
f: value } }` builds a `T` field by field, each field given one value
in every round, which is checked once, in the body. It builds only a
struct whose every field the literal's package can name; a failure part
way drops the fields already made. docs/reflection.md is the design.

An alternative may name an element, `List[E: Encode]`, met by a `List`
whose element meets the bounds. `json.encode`, `json.decode` and
`rows.scan` are written this way, and the order of the fields they
see, the declared one, is the order of the members they write.

`variants[B]` is the same bound for an enum, over its variants'
payloads. `for v in variants[T]` walks the variants, `for p in
fields[v]` a variant's payload, and `v{ for p in fields[v] { ... } }`
makes one. Reading a payload's field from a value that is another
variant panics.

**An interface can ask for a function on the type.** `fn Self.name(...)`
in an interface is satisfied by a type that declares `fn T.name(...)`
with that signature, `Self` being the type, and is called on a type
parameter so bounded, `T.name(...)`. The call is resolved in each
instance, not dispatched. Such an interface is a bound only: no value
is boxed into it.

**A variant takes what it leaves unsaid from what is wanted.** `None`
says nothing of what it holds, and `Ok(x)` nothing of its error type.
The type wanted of the value decides: the type written before it,
`Option[string].None`, a declared type, a parameter, a result, the other branch of an `if` or a `match`, the left of an `or`.
The wanted type reaches inside a literal, so `[Some(1), None]`,
`(None, Ok(3))` and a struct literal's fields are typed element by
element; in an array with no wanted type the first element that has a
type decides for the others, `[None, Some(2)]`. In a call of a generic
function the other arguments decide, as in `pick(None, 7)`. Where
nothing says, it is an error that asks for a type.

**A key is hashable and equatable.** `hashable` is a marker like the
others, inferred for a concrete type and written as a bound for a type
parameter. `Map[K, V]` and `Set[T]` ask it of their key, with
`equatable`, since a key is hashed and then compared; `hash.of` asks it
alone. So a generic declaration that puts its own parameter in a key
position repeats the bound, `struct Cache[K: hashable + equatable, V]`,
and the error for a bare one says so. No other marker implies it. A
type opts in with a `hash() -> u64` method, and the pairing with
equality is checked where the type is declared: a type with `hash()`
must be comparable, and a type with its own `equals()` and no `hash()`
is not hashable, because the hash derived from its fields need not
agree with its equality.

**Operators go through well-known interfaces.** Structural interfaces are
about methods, and `==` on an integer is not one. A small fixed set of
built-in interfaces (equality, ordering, hashing, the arithmetic operators)
is satisfied intrinsically by the built-in types and by a user type through
the corresponding method; operators desugar to those methods. Two are
derived automatically: a struct whose fields are all equatable is equatable,
one whose fields are all hashable is hashable. Ordering is never derived,
because field order is rarely the right order. Arithmetic is never derived.
**Arithmetic on a user type** is the method call it stands for. On a
type that is not a number, `a + b`, `a - b`, `a * b`, `a / b` and
`a % b` are `a.add(b)`, `a.sub(b)`, `a.mul(b)`, `a.div(b)` and
`a.rem(b)`, and `-a` is `a.neg()`, when the type declares the method
in the one shape an operator has: `fn (a: T) add(b: T) -> T`, the
receiver and the parameter borrowed, both of the type, and a new value
of the type returned. The operator is checked and compiled as that
call, so its operands follow the rules of any call's (§2.9), its result
is a temporary dropped with the statement, and it traps only where the
method does: overflow trapping is a property of the built-in numbers.
`a += b` is the assignment `a = a + b`, right side first, with the
value `a` held dropped as it is replaced; its target is a variable or a
path of fields, since an element would be located twice. The operands
have one type because that is what the built-in operators promise and
what a reader assumes: `a * b` has the type of `a` and of `b`. The
language has no overloading, so a type has one `mul`; were it free to
take an `f64`, `*` would mean a product of two matrices in one library
and a scaling in the next, and the left operand's type would have to
be known to read either. **A number beside the type** is the one
exception, and it has one meaning too: a type's single method `fn (v:
T) scale(k: S) -> T`, where `S` is a number type, makes `S` its
*scalar*, and `v * k` and `k * v` are `v.scale(k)`; `v / k` is
`v.unscale(k)` when the type also declares `fn (v: T) unscale(k: S) ->
T`, with the same `S`; `v *= k` and `v /= k` are the assignments
written out. Because there is no overloading there is one `scale` and
so one scalar, and a reader of `v * k` finds what `*` means in that
one declaration: the operand that is no number is the type, and its
`scale` is the operation. `k * v` is read as `v.scale(k)` because a
number commutes with what it scales (vectors, matrices, polynomials);
its operands are still evaluated as written, `k` first. `k / v` and `v
% k` are refused, since neither has one meaning. A value of another
number type is refused with the conversion to write, `v * k as f32`; a
literal takes the scalar's type as it takes any type wanted of it
(§4.2). A `scale` of another shape, `fn (p: mut Point) scale(k: f64)`,
is a method and no operator, and `p * 2.0` on its type says so. A
method named `add` of another shape (a set's `add(x)`) is no
operator, and using `+` on its type says so.
Arithmetic that can fail is the case that matters: `decimal.Decimal`
has a fixed precision, and its `add` returns a `Result[Decimal,
Error]`. An operator has nowhere to put a failure, and a `?` after
every `+` is the method call with less to read it by, so such a method
is behind no operator unless it says so: `a + b` is refused with a
message that names the result, says that the method behind an operator
returns the type itself, and that the method stays available,
`a.add(b)?`. **`@trap`** before the method, `@trap pub fn (a: Decimal)
add(b: Decimal) -> Result[Decimal, Error]`, says so: `a + b` calls it
and is what `Ok` holds, and on `Err` it panics, naming the type, the
operator and the error's message, `decimal.Decimal +: the exact result
needs more than 38 digits`, as integer arithmetic traps on overflow.
The method keeps its `Result`, for code that handles the failure as a
value. `@trap` goes before `add`, `sub`, `mul`, `div`, `rem` or `neg`
in the operator's shape but for that result, a `Result[T, E]` whose `E`
has `message() -> string` (an `Error`); anywhere else it is an error. A
`@nopanic` function cannot use such an operator, and a `const` whose
evaluation traps is a compile error, as any panic at build time is. The
marker `numeric` stays what it was, the built-in numbers: generic code
bounded by it uses literals and conversions that no method gives. A
type parameter has no operators of a user type's, as it has no methods
but those of its bounds, except through the markers `ring` and
`field` (§11.1), which give it the arithmetic and no literal. **Indexing a user type** reads through a
method of one fixed shape too: `fn (m: T) index(i: I, j: J) -> borrow
E`, the receiver and the indices borrowed, no type parameter, at least
one index and a returned borrow (§2.9), makes `m[i, j]` the call
`m.index(i, j)`, with as many indices as the method takes. Its result
is that borrow, so `let e = m[i, j]` borrows from `m` as `let v =
xs[i]` borrows from a list, and `index` may return any borrow, a row
`-> borrow []f64` among them, so that `m[i][j]` indexes the row. A
range is refused there, since the method takes indices. **An element
changed**, assigned (`m[i, j] = x`), changed by a compound assignment
(`m[i, j] += x`), passed by `&`, the receiver of a `mut` method or
matched by `mut`, is reached through `fn (m: mut T) index_mut(i: I, j:
J) -> borrow mut E` instead, the one function that returns a mutable
borrow (§2.9): it takes the indices of `index` and gives its element,
and a type that declares it declares `index` too. `m[i, j] += x`
evaluates `x`, then calls `index_mut` once and changes the place it
returns, so the element is located once. Without `index_mut` an
element is read and not changed, and the refusal names the method to
declare. Through a `ref mut` handle `h[i, j] = x` changes the object
behind it, under the handle's exclusivity flag as a `mut` method does.
The checks are the methods': §2.6's proofs leave out the built-in
collections' checks only. A named type over an array, a slice or a
string keeps the built-in indexing.

One comparison asks nothing of what a value holds: `x == V` and `x != V`
with a variant `V` that carries nothing test which variant `x` is, so
`opt == None` is written for an `Option` of anything, a handle, a
closure, a type with no `==`, and `is_none()` and `is_some()` say the
same. Two values, or a variant with a payload, are compared in full.

**Interfaces as values.** An interface is a bound at compile time and a type
at runtime. As a type parameter bound it is static and monomorphised. As a
parameter, field, or element type it is dynamic: a counted handle plus a
method table. The interface value owns its underlying object. Converting a
counted handle to an interface reuses the handle and allocates nothing;
converting a plain value boxes it once. A borrowed interface value is a
borrow plus a table and follows every rule of §2.9.

A plain value becomes an interface value wherever one is wanted and its
type has the methods, and the place that wants it decides what happens
to the value, as for any value. Where the interface value is kept, the
value moves into a box that is dropped once, with the interface value:
an `own` parameter, a `let` or `let mut` of the interface type and an
assignment to one, a field, an element of a tuple, an array, a `List`
or a `Map`, the payload of a variant (`Some(c)` for an
`Option[Named]`), a `return`, the value of an `if` or a `match` whose
type is the interface, the error of a `?`. The name it had is moved
from. Where the interface value is borrowed, the value is lent: a
borrowed parameter, each argument of a variadic part, the default of a
borrowed parameter. `show(c)` with `fn show(x: Named)` allocates
nothing and takes nothing; `c` is used again after the call, and a
temporary lent this way lives to the end of its statement like any
other. The callee cannot tell the two apart and needs not: it may not
move a borrow in either case. Only an argument lends. A value that is
itself only borrowed, an element of a list, a field reached through a
parameter, cannot be kept as an interface value, as it cannot be moved
anywhere else: `let n: Named = cats[0]` is refused and `cats[0].copy()`
is what to write (a scalar is copied without being asked). Nor can a
function that returns `-> borrow Named` return a plain value: the
interface value would borrow a frame that is gone. `x.copy()` of an interface value that
owns its box is another handle to the same box; of one that is lent a
plain value it is a box of its own over a copy of the value, since the
value stays its lender's, and it panics if the value's type cannot be
copied (it has a `drop` or holds something that cannot be): a function
that keeps what it is given says `own`. A `mut` parameter of an
interface type takes an interface value to change in place, not a
plain one: that is what a type parameter is for, `fn fill[W:
Writer](w: mut W)`.

**Constant parameters, integers only.** A fixed-size array needs its length
as a parameter or arrays are second-class in generic code, so type
parameters may also be integer constants. Nothing beyond integers, and no
computation on them beyond a constant expression. Enough for arrays, fixed
buffers, and small-vector types; well short of type-level programming.
Inside the function the parameter is a value too: where an expression
is wanted, `N` is the constant it stands for, of the type it was
declared with, so `for i in 0..N`, `N / 2` and `f(N)` are written as
with any `size`. It is passed on like any parameter, by name in
`zeroed[N]()` or by an array of that length. It is no place, and an
array length is still a literal or a parameter, not an expression:
`[N]u8`, not `[N + 1]u8`.

**Inference.** Type arguments are inferred from the value arguments and from
the expected type when there is one, so a constructor assigned to an
annotated variable needs none. When neither suffices they are written. No
inference across statements: `let x = Err("e")` and `let y = None` are
errors, since nothing in the statement says the `T` they leave open; annotate
the variable, `let x: Result[int, string] = Err("e")`. So is such a value as
the subject of a `match`, an `if let` or a `while let`, or in a `discard`. A closure without a
result type takes it from its returns together: `return Err(e)` says the E of
a Result and a later `return Ok(1.5)` its T. One that only returns `Err(e)`
says nothing of T, so `run(fn() { return Err(e) })` is an error that asks for
`run[int](...)`, an annotated variable or a result type on the closure; inside
a generic function, its own T is a type like any other.

**Deliberately absent:**

- *Default method bodies in interfaces.* With structural satisfaction a
  default body makes every type satisfy the interface. Shared behaviour over
  an interface is a generic free function.
- *Type parameters on an interface method.* Every interface is also a
  type with a method table, and a table holds one function per method. A
  method that needs its own type parameter is a generic free function
  bounded by the interface.
- *Adding methods to types from other packages.* Structural satisfaction
  plus package-local methods lets two instantiations of the same generic
  type disagree on what hashing means; this is why Rust has the orphan rule.
  The answer is a wrapper type, as in Go. Most likely of these to be
  revisited once there is code to judge it against, and only with a
  coherence rule.
- *Specialisation, variance, higher-kinded types.* Type parameters are
  invariant, every instantiation is the same code with types substituted,
  and an interface cannot be parameterised over a type constructor.

**Functions on a type.** `fn T.name(...)` declares a function in the
namespace of the type `T`: it has no receiver, and `T.name(...)` calls
it. It is an ordinary function of the package, which is how both
backends compile it; what the type gives it is a name, so that what
makes a `Point` is found under `Point` and two types may each have an
`origin` or a `parse`. On a generic type it is generic in the type's
parameters, under the names the declaration writes, `fn List[T].filled`,
and then in its own, `fn Stack[T].mapped[U]`. The parameters are the
function's own, with the bounds the type declares: a `where` clause
narrows one for this function alone (`where T: copyable`), which a
method cannot do, since a method's receiver already is a value of the
type as declared. At a call the type's arguments are written,
`List[int].with_capacity(8)`, or inferred like any type argument, from
the value arguments and from the type wanted. Like a method it is
declared only in the package of its type (below, on methods of foreign
types), and a type's methods and its functions are one set of names, so
that `T.f` and `x.f` never mean two things. It may not be named as a
variant is, nor as an operation the language defines on the type:
`from_ordinal` and `count` (§3.2), the conversions and the non-trapping
arithmetic (§4.3, §4.4) and the limits (§4.1), each on the types that
have them. There is no associated constant on a user's type: a
function without parameters says the same, and a package-level `let`
is the constant form.

### 3.2 Enum ordinals

An enum none of whose variants carries a payload numbers its variants in
declaration order, from zero. That number is the variant's ordinal, and
it is reached by conversion, never implicitly:

- `e as int`, `e as u8` and the other integer conversions give the ordinal.
  Nothing traps: the checker knows how many variants there are and
  refuses a target they do not fit in, so an enum of 300 variants does
  not convert to `u8`.
- `E.from_ordinal(n)` is the way back, an `Option[E]` that is `None`
  when `n` is negative or not below the count. `n` is any integer. There
  is no `E(n)`: a number that names no variant is ordinary input, not a
  bug, so the conversion that can fail returns an `Option`.
- `E.count()` is the number of variants, an `int`. All the variants are
  `for i in 0..E.count()` with `E.from_ordinal(i)`; there is no list of
  them, which would be an allocation for a loop.

An enum with a payload variant has no ordinals and says so. Reordering
the variants of an enum renumbers them, so what is written to disk or
sent on a wire is an ordinal only when the declaration says the order is
the format. For the same reason a `@nonexhaustive` enum's ordinals belong
to its package: outside it all three forms are refused, since the
attribute is a promise that callers do not depend on the variant list.
The package exports a function when it wants to commit to a numbering.

Implementation status: in. An enum's tag is its variant's index in both
backends, so the conversion reads it and `from_ordinal` writes it after
one unsigned comparison.

### 3.3 Named types

`type T = U` declares a distinct type with the representation of `U`: a
number, a string, a tuple, an array, a function type, another named
type. It has the operations of its representation (arithmetic, indexing
and slicing, iteration, destructuring and patterns, calling, `==` and
hashing where `U` has them) and its own methods, and none of the methods
of `U`.

- **Conversion is `x as T`, both ways.** `x as T` takes a value of the
  type `T` is declared over, and `t as U` goes back, the type written as
  it is in a declaration: `t as string`, `q as [4]u8`, `p as (int,
  string)`, `names as List[string]`. Two named types declared over the same type
  convert to each other. Nothing is copied: the conversion moves its
  argument, as a `let` would, so a borrow is converted with `.copy()`.
  For numbers it is the conversion of §4.4.
- **A literal adapts; a value does not.** A numeric literal has no type
  until context gives it one (§4.2), which is why `let p: Port = 8080`
  needs no conversion. The same holds for every literal written where a
  named type is wanted: a tuple literal, an array literal, a string, a
  bool, a closure. `let p: Pair = (1, "one")` is a `Pair`; a variable of
  type `(int, string)` is not, and is converted. The line is the same
  one as for numbers: what is written in place takes the type wanted of
  it, what already has a type keeps it.
- **Equality and hashing follow the methods.** A named type with its own
  `equals()` or `compare()` is compared through it, and is a map key
  under the pairing rule of §3.1; without them it compares and hashes as
  `U` does.

Implementation status: in. Both backends give a named type the layout
of what it is declared over, so a conversion is a move and nothing else.
`==` and `<` on a named number with its own `equals()` or `compare()` go
through the method, as on a named string, in both backends.

**Units of measure** (docs/units.md) are dimensions on the built-in
numbers, checked where a named number only keeps numbers apart. `unit
m` declares a base unit, a dimension of its own; `unit N = kg * m /
s**2` an alias, another name for a product of base units, and `unit
rad = 1` an alias of no unit at all. A unit is a name of its package,
exported with `pub` and named across packages as a type is. Any
built-in number may carry one, `f64[m/s]`, `i64[eur_cent]`: the
bracket after a number's name holds a unit expression, names, `*`,
`/`, `**` with an integer and parentheses, since no built-in number
takes a type argument. A number with a unit is a type of its own:
`f64[m]` and `f64[s]` are two types, `f64[N]` and `f64[kg*m/s**2]` one,
and `type Speed = f64[m/s]` names one as §3.3 names any type. The
operators keep their meaning and gain a rule on units: `+`, `-`, `%`
and the comparisons need the same unit on both sides, and refuse two
with the difference named, `the units differ by m/s`, which is what a
missing factor looks like; `*` adds the vectors and `/` subtracts
them, so `f64[m] / f64[s]` is an `f64[m/s]` and `f64[m] / f64[m]` a
plain `f64`, which is the one departure from §3.1's rule that an
operator's operands have one type, for a meaning that is the
language's and the same for every unit; `-x` keeps the unit, and a
shift keeps the left operand's and takes a count with none. A literal
adapts: beside `+`, `-`, `%`, a comparison and wherever a type is
wanted it takes the unit wanted of it, `d < 3.0` compares with three
metres; beside `*` and `/` it is a scale and has none. A unit's name
in an expression is the untyped constant one of that unit, so `x * m`
attaches a unit to a plain `x` without a multiplication, `9.81 * m /
(s * s)` is a constant with a unit that takes `f32` or `f64` from its
context, and `(d / m) as f64` strips one. `x as T` is the conversion
of §4.4 and never changes a unit into another: `x as f64[m]` attaches
`m` to a plain `x`, `d as f64` strips it, `n as f64[m]` converts an
`i32[m]` and keeps the unit, and `t as f64[m]` of an `f64[s]` is
refused. A number
with a unit has the arithmetic but is not `numeric`: a generic body
checked once could not tell that a square metre is not a metre.
Units are erased before code generation: `f64[m]` is a `double` to
both backends, so a program with units compiles to the code of the
same program without them. An `extern "c"` declaration may give its
parameters and result units, `extern "c" fn hypot(x: f64[m], y:
f64[m]) -> f64[m]`, and an `@c` struct's fields, which keep C's
layout; a value with a unit for a C parameter without one is refused
with the edit, `x as f64`, as one without for a parameter with one is,
`x as f64[m]`. A debug build (`-g`) declares a number with a unit
under a typedef of the number, `dxu_f64_m_per_s`, which the
debugger's description names `f64[m/s]`, and gdb and lldb show the
value with its unit, `2.5 m/s`; a build without `-g` has no trace of
it.

A **scaled unit**, `unit km = 1000 * m`, `unit eur_cent = EUR / 100`
or `unit deg = (math.pi / 180.0) * rad`, is a symbol of its own:
`f64[km]` and `f64[m]` are two types, and `+`, a comparison, an
assignment or `as` between them is refused with how they relate, `1
km is 1000 m`, and the edit, `f64[m].rescale(x)`. Its factor is
positive and constant: number literals and package-level `let`s of
constant numbers, joined by `*`, `/` and `**`; a number has no other
place in a unit, so `f64[1000 * m]` is refused. `T.rescale(x)` changes
the scale: `x`'s unit and `T`'s are one dimension once every scaled
unit is replaced by its definition, and the value is multiplied by the
ratio of their factors, computed exactly and rounded once to `T`, so
`f64[m / s].rescale(v)` of an `f64[km / h]` multiplies by 1000/3600.
The number is not converted, `T` and `x` are one numeric type, and a
constant `x` takes `T`'s. On an integer the ratio is an integer and the
multiplication traps on overflow (§4.3); a ratio below one, the way
from cents back to euros, is refused, since it would drop a remainder.
A **unit parameter**, `fn mean[U: unit](xs: []f64[U]) -> f64[U]`, is
a compile-time parameter bounded by `unit`. In the body `U` is a unit
of its own, so the body is checked once: `sum + x` of two `f64[U]` is
accepted and `x + 1.0 * m` is refused, whatever `U` is. A call infers
`U` by matching, not solving: an argument whose type is `f64[U**k]`
times known units, against an `f64` with a unit, binds `U` to what is
left once the known units are divided out, each exponent divided by
`k`; an exponent that is not a multiple of `k` is refused, naming the
unit whose exponent it is. A result wanted, `let z: f64[kg] =
zero()`, binds `U` too. A constant with no unit binds nothing, and a
`U` that only such constants were passed for is no unit, so
`math.sqrt(2.0)` is the root of an `f64`. A `U` that nothing binds is
refused with the edit, `zero[m]()`, and is written in brackets as a
unit expression of names, `*`, `/` and `1`: `mean[m / s](vs)`.
Units are erased, so a function generic only in units has one
instance, compiled as a function not generic; one generic in types as
well has an instance for each binding of its type parameters alone.
`math.sqrt` is `fn sqrt[U: unit](x: f64[U**2]) -> f64[U]`: the root
of an `f64[m**2]` is an `f64[m]`, and of an `f64[m**3]` is refused.
A struct, an enum or a named type may have unit parameters,
`struct Vec3[U: unit] { x: f64[U], y: f64[U], z: f64[U] }`. Its
argument is a unit expression, `Vec3[m / s]`, and `Vec3[m]` and
`Vec3[s]` are two types: one is refused where the other is wanted,
and a call infers `U` from a `Vec3[m]` as from an `f64[m]`. A receiver
`Vec3[U]` makes `U` a unit of the method, whose body is checked once
and may return `f64[U**2]` or `Vec3[U / s]`. Units are erased, so
every `Vec3[...]` has the layout of a `Vec3` without units and a
method of a type generic only in units has one instance.
The package `units/si` declares the SI's base units, its derived
units with names (`si.N = kg * m / s**2`, `si.J`, `si.W`, `si.V`),
scales (`si.km`, `si.g`, `si.ms`, `si.h`, `si.deg`) and constants
with their units (`si.g0`, `si.c`, `si.G`). `units.name(x)` is the unit
of `x` as a constant string, resolved at the call, which does not
evaluate `x`: the units of the numerator and then those of the
denominator, each in the order of their names, `kg*m/s**2`. An alias
is its definition and a scaled unit keeps its name. It is refused on a
number without a unit and on one whose unit has a unit parameter in
it, since the one instance of a function generic in units has no
unit to name. `deox doc` lists a package's units as declared.

### 3.4 Default arguments and variadic parameters

Two conveniences at the call, both resolved by the compiler from the
declaration and neither part of a function's type.

**A default is an expression evaluated for each call that leaves the
argument out**, `fn connect(addr: string, timeout: Duration = 30 *
time.second)`. It is not restricted to constants, and it is not
evaluated once. A constant-only rule would refuse `time.second * 30`
in a package that computes its durations, an empty `List[T]()`, a
`strbuf()` or a configuration read from the environment, and would
need a definition of "constant" that the language otherwise does
without; a value computed once and shared by every call is Python's
mutable-default trap, and would make every default a package-level
value that must be shareable. Evaluated per call, a default is just an
argument the caller did not have to type: an owned temporary of the
call's statement, borrowed by the parameter and dropped with the
statement, in the same order as if it had been written last. A default
that is a literal or constant arithmetic costs what the literal costs.

The expression is checked once, where it is declared, in the scope of
the function's package: it reads package-level names and calls
functions, of that package and of those it imports, whatever the
caller imports. It sees no parameter and no receiver: the arguments
are evaluated left to right and the defaults after them, in parameter
order, and a default that read an argument would make that order part
of every signature. A value that depends on another argument is an
`Option` decided in the body, or a second function. The compiler
declares one function per default, of no parameters, beside its owner,
and a call that leaves the argument out calls it; it is inlined, it is
a block of its own to coverage, and a panic in it is traced at the
default's line.

A parameter with a default is a borrow: a `mut` argument is a place
of the caller's and an `own` argument a value the caller gives up, and
a call names both. Its type is written out and does not depend on a
type parameter, since the default is one expression of one type; a
slice has no default, there being nothing for it to borrow from. After
the first default every parameter has one, so a call leaves arguments
out from the end, or names the ones it passes after a gap.

**A variadic part is the last parameter, `xs: ..T`.** The callee is
given a `[]T` and treats it as any slice parameter (§2.2): a borrow of
what the caller passed, which it reads, iterates and passes on, and
from which a `-> borrow T` result may derive. The caller writes the
elements one by one, `f(a, b, c)`, none included, or spreads one
array, list or slice, `f(..xs)`, which is the array-to-slice rule of
§3 with the dots saying what is meant; the two forms do not mix in one
call, since that would copy the list.

Written one by one, each element is an argument of a borrowed
parameter of type `T`, under every rule of §2.9: it is borrowed where
it lies, it is not moved, a number is copied where it is evaluated,
`f(a, change(&a))` is refused as it is for two ordinary parameters,
and an element read through a `ref mut` handle is counted for the call
when the callee could reach another handle. The elements are then
packed: an array of their bits in the caller's frame, which the slice
views and which is not dropped, each element being still owned by
whatever owned it, a variable or a temporary of the statement. A
result that borrows from the variadic part may point into that array,
so it lasts for the statement, like a borrow of a temporary; spread
from a list, it borrows the list. `own ..T`, which would move the
arguments into a list the callee keeps, is not offered: that is a
`List[T]` parameter, and the caller builds the list.

A function with a default before a variadic part is refused: `log("x")`
could not say which of the two its argument is for.

**Neither is in the type.** `fn(string, Duration) -> Conn` is the type
of `connect`, and `fn(string, []string) -> string` of a `join(first:
string, rest: ..string)`: a function value, a closure and an interface
method are called with every argument, the variadic part as a slice,
and they declare neither form. A table of function values or an
interface would otherwise need the default of each implementation at
a call that does not know which one it reaches. `extern "c"` functions
take no default and have C's variadic part (§9), whose arguments are
values with C's representation, not a slice.

Implementation status: in, in both backends, which see only ordinary
functions, calls and one array of borrows; `params.dx` holds the
order of evaluation and of drops. The library uses them where a pair
of functions differed by one trailing option: `assert(cond)` has a
default message, `gzip.decompress` and `zlib.decompress` a default
output limit, and `path.join` and `winpath.join` take any number of
elements.

### 3.5 Bit-field structs

`@bits(uN) struct T { ... }`, with N one of 8, 16, 32, 64 and 128, is
one integer whose fields are bit ranges (docs/layout.md): placed from
the least significant bit up, in the order written, their widths adding
up to N exactly, which the checker holds them to and, when they do not,
says by how many bits and which field to add or narrow. A field is a
`bool` (one bit); a width, `u1` to `u127` or `i2` to `i127`; a
fixed-width integer, `u8` to `u128` or `i8` to `i128`, at its own width;
a payload-free enum of a power of two variants, at the width of its
ordinal (§3.2), so that every pattern of its bits is a variant; or
another `@bits` struct, at the width of its integer. A gap is a field
named `_`, as many as needed, which is never read, written or named in
a literal.

A width is not a type: `u40` is written only as the type of a field of
a `@bits` struct, and anywhere else is refused with the standard type
to write. The field reads as the smallest standard integer that holds
it, `u40` as a `u64` and `i12` as an `i16`, sign-extended. A write is a
narrowing conversion (§4.4): a value the width does not hold traps,
leaving the integer as it was, and a constant that it does not hold is
a compile error; keeping the low bits is written out, `x & 0xFF`. A
compound assignment, `e.avail += 1`, is the assignment `e.avail =
e.avail + 1`, and is refused where its target is an element, which it
would locate twice. `T.from_bits(raw)` makes a value of the integer,
`v.bits()` gives it back, `_` bits included; every pattern is a value,
so neither can fail. A literal names every field but the `_` ones, which
are zero; every other write keeps them, so a reserved bit that hardware
set is written back as it was.

A field of a `@bits` struct is bits of an integer and has no address:
`&v.f` is refused, and a field of a `@bits` field is changed by
assigning the field whole, which the error says how to write. A `@bits`
struct has no pattern, no reflected fields and no type parameters, and
takes neither `@c`, `@packed`, `@align` nor `@arena`. It is its
integer: trivially copyable, equal when the integers are, `_` bits
included, `@size(n)` states its size, the integer's, and it has C's
representation of a struct of that integer, so it may be a field of a
`@c` struct and cross a foreign call (§9), where every supported ABI
passes it as it passes the integer.

Implementation status: in. Both backends lay the struct out as C's
`struct { uintN_t m_bits; }`; a read is a shift and a mask of the
member, a write a mask, a shift and an or, never C's bit-fields, whose
order is the ABI's.

### 3.6 Wire structs

`@wire(be) struct T { ... }`, `@wire(le)` or `@wire` gives a struct a
byte form (docs/layout.md): its fields one after the other in the order
written, with no padding, each its own size. A word wider than a byte
is in the struct's order, big-endian or little-endian, or in the one
`@be` or `@le` before its field says; `@wire` alone is for a struct none
of whose words is wider than a byte, and a word whose order nothing
says is refused with both ways to say it. A field is a fixed-width
integer of 8 to 64 bits, `f32` or `f64` as its IEEE bits, a `@bits`
struct as its integer (§3.5), another `@wire` struct, in the order that
struct says, or an array of these. Not `int`, `uint`, `size` or
`offset`, which are ordinary numbers and never a format's field; not
`bool`, whose byte could be neither 0 nor 1; not a 128-bit word; and
nothing that owns memory. Every field is named: bytes a format
reserves are a field such as `reserved: [2]u8`.

In memory a `@wire` struct is an ordinary struct, laid out as the
compiler likes, trivially copyable, compared and hashed by its fields.
`@size(n)` states the size of its byte form and `@offset(n)` a field's
offset in it, with the real figures in the error when they disagree. It
takes neither `@c`, `@packed`, `@align`, `@arena` nor type parameters.

The compiler derives, for a `@wire` struct `T`:

- `T.wire_size`, the size of the byte form, a `size` constant;
- `T.get(xs: []u8, at: size) -> Option[T]` and `T.read(s: string, at:
  size) -> Option[T]`, `None` when fewer than `T.wire_size` bytes follow
  `at`: a message too short for its header is input, not a bug;
- `v.put(xs: mut []u8, at: size)`, which writes the byte form and,
  out of range, panics and writes nothing, and `v.push(sb: mut
  strbuf)`, which appends it.

A function or a method of the same name declared on `T` is refused.
Each checks its length once, and every load and store after it is
unchecked; a read copies out of the bytes, so nothing keeps a borrow
of them, and `put` of what `get` read gives back the same bytes.
`get` and `read` are `@noalloc @noblock @nopanic`, `put` `@noalloc
@noblock` and `push` `@noblock` (docs/effects.md).

Implementation status: in, without the `T: wire` bound of
docs/layout.md. Both backends call the four functions as C the C
generator writes beside the derived equality: an unaligned load or
store of the runtime for each word, swapped where the order is not the
target's.

### 3.7 Register blocks

`@mmio struct T { ... }` is the register map of a device
(docs/layout.md): its registers placed one after the other from offset
0, in the order written, gaps being fields named `_` of any size. It
is never a value: it cannot be made, copied or borrowed, and is reached
only through `volatile.Regs[T]`, which `volatile.at[T](addr)` makes
from the device's address. That call is the one claim the program
makes, that a device of this shape is mapped there, so it is refused
outside `unsafe`, and on a `T` that is not `@mmio`; every access after
it is safe, since a register holds bits and nothing a device puts there
invalidates a value of the program.

Each register says its mode, `@ro`, `@wo` or `@rw`, and one that says
none is refused. A register is an unsigned integer of 8 to 64 bits, a
`@bits` struct of at most 64 bits (§3.5), or an array of these, whose
elements are registers; its offset is a multiple of its width, which
the checker holds it to with the offset in the refusal. `@size(n)`
states the map's size and `@offset(n)` a register's offset. An `@mmio`
struct takes neither `@c`, `@packed`, `@align`, `@arena`, `@bits`,
`@wire` nor type parameters.

`regs.f.read()` is one volatile load of the register `f` at its width,
and `regs.f.write(v)` one volatile store; a register of an array is
indexed first, `regs.f[i].read()`, with a bounds check. `read` on a
`@wo` register and `write` on an `@ro` one are refused with the mode
and where it is written, and `regs.f` used any other way is refused:
it is not a value, so a read that pops a FIFO is seen where it
happens. A change of one field of a `@bits` register is written out, a
`read`, an assignment and a `write`. The backends emit exactly one
access a call, never merged, split or reordered against another
volatile access. `volatile.Regs[T]` is an address: trivially copyable,
and not shareable (§6.3), since two tasks changing one register race
in a way no type can see.

Implementation status: in. A register's access is a load or a store
through a volatile pointer of its width in C, `load volatile` and
`store volatile` in the IR; a `@bits` register is its word.

## 4. Numerics

The type names are settled (SYNTAX §4); §11.10 to §11.12 give the
operators, conversions and constants in full.

### 4.1 Types

- Fixed-width integers: `i8 i16 i32 i64 i128` and `u8 u16 u32 u64 u128`.
  The 128-bit types are cheap in both backends and useful for hashes,
  timestamps and the double-width products of 64-bit limbs.
- Floats: `f32` and `f64`, IEEE 754, and the 16-bit `f16` (IEEE 754
  binary16: 11 bits of precision, up to 65504) and `bf16` (bfloat16:
  an `f32`'s range with 8 bits of precision), with every rule of a
  float (docs/f16.md). Each operation on a 16-bit float is correctly
  rounded in its own type, whatever the processor has: it is computed
  in `f32` and rounded back, which gives the same bits, and `a + b + c`
  is two roundings, as for any float. A 16-bit float is two bytes,
  aligned at two. By value in a C signature it is C's `_Float16` or
  `__bf16` (§9).
- **`int`** and **`uint`**: the default arithmetic integers, always 64 bits.
  `int` is a distinct type, not an alias of `i64`, so that it means
  "an ordinary number" and never "exactly this C type".
- **`size`**: unsigned 64-bit, distinct. The type of every length, capacity,
  index, and allocation size. Equivalent of `size_t`.
- **`offset`**: signed 64-bit, distinct. File offsets, seek positions,
  pointer differences, anything relative that may be negative. Equivalent of
  `off_t` and `ptrdiff_t`.
- **The three are 64 bits on every target**, a 32-bit one included
  (wasm32 now, the 32-bit machines of docs/targets.md after it), so that a
  program means the same everywhere: an overflow that traps on one target
  traps on all, a constant that fits fits everywhere. A pointer, a handle
  and a C function pointer are the target's pointer width in memory; a
  length of anything in memory fits a `size` whatever the width, and a
  `size` above the address space is an allocation that fails. It is the signed
  partner of `size`: it compares with one, indexes and slices as one
  does (a negative offset is out of range), and moves one,
  `pos + delta` being a `size` (§4.3).
- **`bool`** is not an integer: no arithmetic, and no conversion but the
  explicit one to an integer type (§4.4).
- **Limits are constants of the type.** `T.max` and `T.min` are the
  largest and the smallest value of an integer type; of a float type
  they are the largest finite value and its negation, and `T.epsilon`
  is the gap between 1 and the next value (2^-10 for `f16`, 2^-7 for
  `bf16`). Each is the literal it
  stands for, typed, so `u8.max - b` is a `u8` and a table of them is
  static data. A type declared over a number has them too
  (`Port.max`).
- C's own integer types (`c_int`, `c_long`, `c_char`, `c_ssize_t`, ...) exist
  only under C names in the FFI package, so a foreign signature reads like
  its header. `c_size_t`, `c_ssize_t`, `c_ptrdiff_t`, `c_intptr_t` and
  `c_uintptr_t` are the pointer's width: `size` and `offset` on a 64-bit
  target, `u32` and `i32` on wasm32, as `c_long` is 32 bits on Windows
  and wasm32. A binding is written against them, and a `size` passed to
  C is converted with `as`, which traps where it does not fit. There is no signed-size type in safe code: a call that returns
  a count or fails returns a `Result`, not minus one.

### 4.2 Literals

Literals are **untyped** until context gives them a type, Go style. `x + 1`
works for any integer type without a conversion; `1 << 70` is a valid
compile-time constant; a literal that does not fit the type it lands in is a
compile error. With no context, an integer literal becomes `int` and a float
literal `f64`. A loop over a range of a length infers its variable as `size`,
so indexing rarely needs a conversion.

A literal inside a variant is as untyped beside `==` or `!=` as one
written bare: `bytes.get(0) == Some(65)` compares two `Option[u8]`,
whichever side the variant is on and however deep the literal lies
(`Some(Some(1))`, `Ok(4)`), and `Some(300)` there is the same error as
`b == 300`.

An array or tuple literal carries the rule to its elements: `[1, 2]` is a
`[2]u8` where one is wanted and a `[2]int` where nothing is. The context
may be the other branch of an `if` or a `match`, or the other operand of
a comparison, and it may come after the literal as well as before it:

```
let m = match o {                 // o: Option[[2]u8]
    Some(a) => a
    None    => [0, 0]             // a [2]u8
}
let same = w == [1, 2]            // w: [2]u32
```

Only a literal adapts, element by element, and each number must fit; an
array with a variable in it has that variable's type, wherever the
variable stands: `[1, x]` is an array of what `x` is. The numbers of an
array literal that nothing else types take one type together, as the two
sides of an operator do: `[1, 2.5]` is a `[2]f64`. A tuple's elements
are typed one by one, so `(1, 2.5)` stays an `(int, f64)`. An array length is
an integer literal in any base, `[0x10]u8`, a constant parameter, or the
name of a `const` of an integer type, `[block_size]u8` or
`[sizes.block]u8` (§8, docs/consteval.md). The compiler computes such a
const while it types the declarations that name it, before any is laid
out, and it may be declared anywhere in its package; its value must be
between 0 and 2^40. A const whose value needs the array type it sizes,
through the functions it calls, is refused with that chain.

`[]` is the empty array literal. It has no element to take a type from,
so its type is the one wanted of it: a `[0]T`, or the `[]T` of a
borrowed parameter, `total([])`. With nothing wanted it is an error.
No literal becomes a `List`, so the empty list stays `List[T]()`, or
`List()` where the type is wanted. A list whose size is known is made
at that size: `List.filled(n, x)` is n copies of x in one allocation,
and `List[T].with_capacity(n)` an empty list whose first n pushes
allocate nothing; `Map[K, V].with_capacity(n)` is a table that n
inserts do not rehash, and `strbuf.with_capacity(n)` a builder that n
bytes do not grow.

**A type of the program's own takes literals through one function on
the type**, `fn T.from_literal(lit: K) -> Result[T, E]` (docs/literals.md).
Its parameter type `K` is one of four shapes and says which constants
the type takes before anything runs: `literal.Integer` integer
constants, `literal.Decimal` the constants whose decimal expansion
ends, an integer among them, `literal.Rational` any numeric constant,
and `string` a string literal. The name is reserved, as `drop` is: a
`from_literal` of another shape is an error at its declaration, which
names the four; it must be `pub` for literals outside its package, and
`E` has a `message()`, which is what a literal the type refuses
reports. A generic type declares it once, `fn Complex[T].from_literal`,
and each instance converts its literals with `T` bound to its argument.
A constant of the wrong kind, `1.5` where a `literal.Integer`
is taken or `1 / 3` where a `literal.Decimal` is, is refused at the
literal. A type with no `from_literal` is refused with the hint to
declare one.

The conversion runs when the program is built, by the evaluator of
a `const` (§8, docs/consteval.md): the constant is
handed to `from_literal` in its shape, a lone literal as written (`1.50`
is the digits `150` at scale 2) and an expression with the smallest
exact scale, and the `Ok` is the literal's value. An `Err` is a compile
error at the literal with the error's `message()`. A `from_literal`
that does what only the running program can, such as printing, is an
error at its declaration; one that traps or does not end within its
step budget is an error at the literal. A literal stands where its
type is wanted: in a `let`, an argument, a field, a result, and beside
a value of the type in an operator, where it takes that type before
the operator is looked up, so `big * 3` is `big.mul(3)` and `n == 0`
is `n.equals(0)` with the literal converted; a `mul` that returns a
`Result` is still no operator, and `price * 3` is refused as any
`price * other` is.
The value is read-only data, as a `const`'s is: no code of the type
runs for it when the program does, its strings are immortal, and a
list in it is copied from read-only items at each evaluation of the
literal, so that the copy is the program's own.

**A constant expression is exact.** An expression of untyped constants
is evaluated by the compiler, without rounding or overflow, in the
arithmetic of the type it takes: an integer type divides as integers
and a float type as rationals, so `7 / 2` is 3 as an `int` and 3.5 as
an `f64`, and `0.1 + 0.2` as an `f64` is the double nearest 0.3. `%`,
the shifts and the bitwise operators take integers whatever the result
becomes, and `~` flips the bits of the type it lands in, so `~0` is 255
as a `u8`. Only the final value must fit: `(1 << 70) >> 68` is the
`int` 4, `200 + 100 - 100` is a `u8`, and `let a: u8 = 200 + 100` is
the error that names 300 and the range of `u8`. A conversion is a
context like any other: `300 as u8` is the same error, and
`u8.truncate(300)` is how 44 is written. An integer constant holds at
most 512 bits, so `1 << 100000000` is refused, as is an integer
division by zero. Floats never trap (§4.3), so a float constant that
exact arithmetic cannot give, `0.0 / 0.0` or `1.0e308 * 10.0`, is left
to run time, where it is a NaN or an infinity. The program is compiled
with the folded value, not the arithmetic.

This is the one piece of flexibility that keeps a no-implicit-conversion
language pleasant to write.

### 4.3 Arithmetic

- Integer overflow **traps**, in every build mode, as do division by zero,
  the minimum value divided by minus one, and a shift by a negative count
  or by the type's width or more. A left shift by a count in range drops
  the bits shifted out, as in C, Rust and Go. Division truncates toward
  zero and the remainder takes the sign of the dividend (§11.10).
- Addition, subtraction and multiplication have explicit **wrapping**,
  **saturating**, and **checked** variants, named on the type as the
  conversions are: `u64.wrapping_mul(a, b)` keeps the low bits,
  `u8.saturating_add(a, b)` clamps to the type's range, and
  `i32.checked_sub(a, b)` is an `Option[i32]`, `None` where the others
  would differ from the true result. Both operands have the type named.
- An integer power is named on the type too: `i64.pow(x, n)` is `x`
  multiplied by itself `n` times, `1` for `n == 0`, and traps on
  overflow as `*` does; `wrapping_pow`, `saturating_pow` and
  `checked_pow` are its forms that do not trap, as for the other
  arithmetic. The exponent is a `u64`, so a signed one is converted,
  `n as u64`, which traps on a negative `n` (§4.4). A number with a
  unit (§3.3) has no power, as the power's unit would not be the
  base's, and a `Secret[T]` (§4.6) has none either, as the power is a
  loop over the exponent's bits. `math.ipow(b, e)` is `int.pow(b, e as
  u64)`.
- **`x ** n` is the power** where it has one meaning. On an integer it
  is `T.pow(x, n)`, with `n` a `u64` and a signed one converted, `x **
  n as u64`; on a float, `x ** y` with both of one float type is the
  library's `pow` (`powf` for an `f32`), a call at run time and inexact
  as below, and `x ** 2` is that call too, not `x * x`; on a type of
  the program's own it calls the method `fn (x: T) pow(n: u64) -> T`,
  the receiver borrowed and a new value returned, as `bigint.Int`
  declares. A constant base takes the type wanted of it, `let b: u8 =
  3 ** 5`. A number with a unit, a `Secret[T]`, an `f16` or a `bf16`
  has no `**`, and `x ** p` with a raw pointer `p` says to write `x *
  *p`, which is what `x**p` meant before `**` was an operator. `**`
  binds tighter than `*` and looser than `as`; `-x ** 2` and `a ** b **
  c` are refused with the parentheses to write (SYNTAX.md §14), and
  there is no `**=`.
- Negating the smallest value of a signed type traps, as subtracting it
  from zero does; `-128` written as an `i8` is a constant, not a negation.
- **Integers of different types compare by value.** `==`, `!=`, `<`,
  `<=`, `>` and `>=` take any two of the predeclared integer types and
  give the answer the numbers give: `o < xs.len()` with `o: offset` is
  true for `o == -1`, and `small == big` with an `i8` and a `u64` asks
  whether they are the same number. Nothing is converted, so C's
  `-1 > 0u` cannot happen. A type declared over an integer (`type Port
  = u16`) compares only with itself, and an untyped constant still
  takes the other side's type, so `-1 < xs.len()` is the error that
  -1 is not a size.
- **A size moves by an offset.** `s + o` and `s - o`, with `s: size`
  and `o: offset`, and `s += o` and `s -= o`, are a `size`, and trap
  where the true result is below zero or above `size.max`. The size
  is written first; `o + s` is refused with the spelling that
  replaces it. No other operator mixes the two.
- Floats never trap: NaN propagates, division by zero yields infinity.
- **Portable vectors** (docs/simd.md). The prelude's `Simd[T, N]` is
  `N` lanes of the number `T`, operated on together: `T` is `i8` to
  `i64`, `u8` to `u64`, `f16`, `bf16`, `f32` or `f64`, never `int`, `uint`, `size`
  or `offset`, which mean an ordinary number and not a width a
  register is cut into, or a secret of an integer lane type (§4.6),
  and `N` is a power of two with `N` lanes of at
  most 512 bits. A `Simd` is plain bits, copied as a number is and
  aligned as its lane, and an array literal of `N` lanes becomes one
  where one is wanted. Arithmetic is lane by lane through the
  operators, both operands of the one type: `+ - * /` and unary `-` on
  float lanes, `+ - *`, unary `-` on signed lanes, `& | ^ ~` and the
  shifts by one integer count on integer lanes. Integer lanes keep
  every rule above: a lane that overflows traps with the operator's
  message, as does a shift count at or past the lane's width, and the
  wrapping, saturating and checked forms are named on the type,
  `Simd[u32, 4].wrapping_add(a, b)`. Integer lanes have no `/` and no
  `%`, which no target computes on lanes. Float lanes follow the
  exactness rules below lane for lane, so a lane of a vector result
  equals the same computation on that lane's numbers. `a == b` is one
  `bool`, true when every lane is equal, and `a < b` is refused: the
  lanes are compared with `a.lt(b)` and its kin, each a `Mask[T, N]`,
  which has `& | ^ !`, `any`, `all`, `count`, `bits`, `first` and
  `m.choose(a, b)`, each lane from `a` where the mask is set. A mask is
  not a `bool`. `v[i]` is a lane, to read or to assign, with its index
  checked. `Simd[T, N].load(xs, i)` reads `xs[i..i + N]` from a slice of
  `T` and `v.store(&ys, i)` writes it, each with one check,
  `i + N <= len`, which traps as an index does and goes where the
  source proves it (§2.6). `arr as Simd[T, N]` converts from `[N]T` and `v as [N]T`
  back; `v as Simd[U, N]` converts each lane under §4.4, trapping where one
  does not fit, and `truncate` and `saturate` are named on the type. A
  number beside a vector is refused with the splat to write, `v *
  Simd[f32, 4].splat(k)`. A shuffle takes its lanes as a literal,
  `v.shuffle([3, 2, 1, 0])`, a `Simd` of as many lanes, and
  `a.shuffle_with(b, [0, 4, 1, 5])` numbers `a`'s lanes and then `b`'s;
  a lane that is not there, or lanes that are not a literal, are an
  error. `reduce_sum`, `reduce_min` and `reduce_max` give a `T`: a float
  sum is a tree of adjacent pairs, `(v0 + v1) + (v2 + v3)`, on every
  target, and an integer one traps when the sum does not fit `T`.
  `min`, `max`, `abs`, `sqrt`, `floor`, `ceil`, `trunc`, `round` and
  `a.fma(b, c)` are lane by lane what `math` gives one number, the last
  four and `sqrt` and `fma` on float lanes; a float `min` or `max`
  takes the other lane where one is NaN and orders `-0.0` below `0.0`,
  so that no result depends on the target, and an integer `abs` of the
  minimum traps. A lane of `f16` or `bf16` rounds as its scalar does,
  each operation, each pair of a sum's tree among them, correctly
  rounded into the lane's type; such a vector has no `fma`, which would
  round twice. `v.to_bits()` is a float vector's encodings, a `Simd`
  of the unsigned integers of its lanes' width, and
  `Simd[f32, 4].from_bits(u)` the floats back. `Simd[T, N].from_bits(v)`
  takes any `Simd` of the same width in bits: the same bits under other
  lanes, lane `i` the bytes a little-endian target's memory holds there,
  as every target has, so a `Simd[u8, 16]` is a `Simd[u32, 4]` of four
  little-endian words. The C backend lowers a
  `Simd` to the C compiler's vectors, or to a loop over the lanes where
  it has none, and the LLVM backend to LLVM's vectors, with the same
  bits.
- **Which float results are exact.** `+ - * /` on floats, the
  conversions, and `math.sqrt` are correctly rounded, as IEEE 754
  requires; `floor`, `ceil`, `trunc`, `round`, `abs`, `fmin`, `fmax` and
  `fmod` are exact, and `math.fma(x, y, z)` is `x * y + z` correctly
  rounded, once. Nothing is contracted into a fused multiply-add
  behind the program's back: `x * y + z` is two operations, each
  rounded, under either backend, and `math.fma` is how the fused form
  is asked for. The other functions of `math` (`sin`,
  `cos`, `tan`, their inverses and hyperbolic forms, `exp`, `exp2`,
  `log`, `log2`, `log10`, `pow`, `cbrt`, `hypot`) are **not** required
  to be correctly rounded, which IEEE 754 does not ask and no C library
  delivers at an acceptable cost: each is the function of the target's
  C library, within a unit in the last place of the true result, so
  `cbrt(27.0) == 3.0` may be false and such a result is compared with a
  tolerance. What is required is that **one call has one result on a
  target**: the same argument gives the same bits whether it is a
  constant or was read from a file, at any optimisation level, with
  `-g` or without, and under either backend. The compiler therefore
  never evaluates one of these calls itself; every one is a call of the
  library at run time. Different targets may differ in the last bit,
  as their libraries do.

Implementation status: in, for every integer type, the 128-bit ones
included, in both backends. The wrapping forms are straight-line code
with no trap in them, which is what arithmetic on secrets is written in
(`std/crypto/poly1305`); the operators trap, and a trap is a branch on the
operands. The C compiler is told that it knows nothing of the library's
inexact functions (`-fno-builtin-cbrt` and its kin, `target.MathFlags`),
since it would otherwise fold a call on constants with correct rounding
where the library, at run time, is a bit off: `cbrt(27.0)` was 3 in a
release build of the C backend and 3.0000000000000004 under `-g`, under
the LLVM backend, and for an argument that was not a constant.
`mathsame.dx` holds both backends to it. A signed 128-bit multiply is checked on the magnitudes of its
operands, so that no build asks its C library for a helper.
A comparison of two integer types widens both to a 128-bit type that
holds each, signed, or unsigned when one is a `u128` and the other
unsigned; a `u128` against a signed value is decided by the sign
first. `size ± offset` is one `__builtin_add_overflow` in C, which
checks an operation on mixed types against the type of its result,
and in the IR a wrapping add or subtract with one unsigned comparison,
chosen by the offset's sign. `mixedints.dx` and `offsettrap.dx` hold
both backends to the results and the traps.

### 4.4 Conversions

- **A conversion is written `x as T`**, an operator and not a call, so
  that a conversion is never read as a function of the type's name
  (which a function may take, `fn u64() -> u64`). It binds tighter than
  every binary operator and looser than a prefix one: `xs.len() as int
  - 1` subtracts from the converted length, `-n as u8` converts `-n`,
  and `n as u8 as int` converts twice, left to right. Unlike Rust's
  `as` it never changes a value to make it fit: it traps, and the forms
  that change the value are calls on the type, `T.truncate(x)` and
  `T.saturate(x)`. `T(x)` is an error whose fix writes `x as T`, with
  the parentheses the operator needs, so `deox fix` moves code across.
  `T()` stays the default value of a type, which converts nothing.
- No implicit conversions between any two numeric types, including between
  widths of the same signedness and between integers and floats. A
  comparison of two integer types converts neither (§4.3).
- **Widening** is a plain explicit conversion.
- **Narrowing traps** if the value does not fit. A separate **truncating**
  conversion chops bits and says so in its name.
- `int` to `size` traps on a negative value, which is exactly the check
  wanted at that point.
- Float to integer traps on NaN or out of range; a saturating variant
  exists.
- **A float's bits.** `T.to_bits(x)` is the encoding of a float `x` of
  type `T` as the unsigned integer of its width, `u16`, `u32` or `u64`,
  and `T.from_bits(u)` the float whose encoding `u` is; neither
  changes a bit.
- A `bool` converts to any integer type: `b as T` is 0 for `false` and 1
  for `true`. It is a widening of one bit, with no branch in it, so a
  comparison becomes a number and from there a mask:
  `u64.wrapping_sub(0, (a < b) as u64)` is all ones or zero. Nothing
  converts to a `bool`; the way back is the comparison, `x != 0`. A
  `bool` has no `truncate` or `saturate` and no conversion to a float
  or a `rune`.

Implementation status: in. `x as T` is the trapping conversion: to an
integer type it checks the value against the target's range in 128-bit
arithmetic, or against the open upper bound for a float source, and a
constant is spelled in the target type after the checker has found it
representable. `T.truncate(x)` keeps the low bits of an integer
source; it refuses a float, which has no bits to keep. `T.saturate(x)`
clamps a number to `T`'s range; for a float source NaN becomes zero and
the infinities the bounds. Both exist for every integer `T` and nothing
else, and both are plain C once the checker has sized them. `b as T` of
a `bool` is a cast in C and a `zext` in the LLVM backend's IR.

### 4.5 Byte order

Explicit big-endian and little-endian encode and decode functions
(`std/encoding/binary`), and the byte form of a `@wire` struct (§3.6),
whose declaration says the order of each word. Byte order is part of a
declaration and never of a type, and the target's own order cannot be
observed by safe code.

### 4.6 Secrets

`Secret[T]`, for `T` an integer type, is a prelude type over `T`
(§3.3) whose bits must not reach the timing of the program, nor its
output, except through `declassify(s)`, the prelude function that
gives the `T` inside. Code that handles keys is held by the checker to
the rules constant-time code is written by (docs/secrets.md):

- `& | ^ ~` on secrets, the wrapping forms of §4.3 but the power, and
  shifts by a public count give secrets. A shift by a secret count is an error.
- `+ - *` and unary `-` on a secret are errors, whose message gives the
  wrapping form: the trap is a branch on the operands. So are the
  checked and saturating forms.
- `/` and `%` with a secret on either side are errors.
- `==`, `!=`, `<`, `<=`, `>`, `>=` on secrets give a mask of the
  operands' type: all ones when the comparison holds, zero when it
  does not. Both backends compute it by arithmetic, never by a machine
  comparison.
- A secret is not a `bool`: `if`, `while`, a guard, `&&`, `||` and `!`
  on one are errors that say why, and so are a `match` on a secret, a
  literal or range pattern tested against one, and a range bound that
  is one.
- Indexing by a secret is an error; indexing an array of secrets by a
  public index is not.
- `==` and `!=` on an array, tuple or struct that holds secrets are
  errors: the comparison stops at the first difference.
- `T(s)` of a secret is a secret of `T` when it widens, as is
  `T.truncate(s)`; a narrowing `T(s)`, `T.saturate(s)` and `U(s)` of
  the secret's own `U` are errors.
- A public `T` is taken as a `Secret[T]` where one is wanted, as an
  operand beside a secret, an argument, a field or a `let`, and so is
  an array `[N]T` where a `[N]Secret[T]` is wanted, which is copied. A
  slice is not, nor an array passed `mut`: what they view stays
  public. A secret is never given where a public value is wanted, and
  is never formatted.
- At build time (a `const`, docs/consteval.md) a secret is evaluated
  as the integer it holds, its comparisons as masks, and `declassify`
  and `subtle.barrier` give their argument: a constant computed by
  arithmetic over secrets is a constant.
- A foreign declaration (§9) may take and return pointers to secrets,
  `*Secret[u8]`, and the C behind it is trusted to keep the rules as
  its signature is trusted. A pointer to secrets is not given where a
  pointer to public data is wanted, and `ffi.as_void` of one is an
  error: C would read the secrets as plain bytes. A raw read through
  a `*Secret[T]` gives a secret.
- A `Simd` or a `Mask` (§4.3, docs/simd.md) may have secret lanes,
  `Simd[Secret[u32], 4]`, which have the representation of the lanes
  they wrap. Its operations are the lane-wise forms of the rules above:
  `splat`, `load`, `store`, `& | ^ ~`, shifts by a public count, the
  wrapping forms, `truncate`, `reverse`, `shuffle`, `from_bits`, a
  `Mask`'s `choose`, and `v[i]`, a secret. The rest are errors that say
  why: `+ - *` and negation, the comparisons and `==`, the saturating
  and checked forms, `min`, `max`, `abs`, the reductions, a `Mask`'s
  `any`, `all`, `count`, `bits` and `first`, a conversion lane by lane
  and formatting. A public vector is taken as one of secret lanes where
  one is wanted, as an array of its lanes is, and `declassify(v)` gives
  the public vector. In code generic over `Simd[T, N]`, an operation
  that secret lanes do not have is an error unless a bound (`numeric`,
  `equatable`, `ordered` or `hashable`) says `T` is no secret. An
  intrinsic of std/internal/cpu marked `@ct`, whose instruction runs
  in time that does not depend on its operands, takes secret lanes
  where it takes lanes and gives them when an operand has them;
  another takes public lanes only.
- `Secret[T]` is `trivial`, `copyable` and `shareable`, and not
  `equatable`, `ordered`, `hashable`, `numeric` or `formattable`: a
  `List`, a `chan` or an `Option` holds one, a `Map` key cannot be one,
  and no generic code can branch on one.
- Storage that holds secrets is overwritten with zeros where it ends,
  through the runtime's wipe, which no optimiser may drop: a local
  array, struct or tuple with a secret in it and nothing to drop, at
  the end of its scope by every path out of it (the end of the block,
  `return`, `?`, `break`, `continue`); the buffer a `List` of such
  elements leaves when it grows, and its whole capacity when it is
  dropped; and the slot of a channel of them once its value is
  received, and its buffer when it is freed. A scalar secret, a
  parameter and a value a panic leaves behind are not wiped: a panic
  ends the process (§7.6), and the wipes are not the panic handler's.
- The stack a function that holds a secret used is zeroed when it
  returns to a caller that holds none: the frames of that call, and
  those of every function it called that holds secrets, with the
  registers a call may clobber. A function holds a secret when its
  receiver, a parameter, its result, a local or a value it computes
  has a type that holds one. A call between two such functions is
  not scrubbed; the caller's own return is.

Implementation status: the type, its rules and the masks are in, in
both backends, and every mask a comparison makes passes a value
barrier, so that neither gcc, clang nor LLVM can turn it back into a
conditional move or a branch; `TestSecretNoBranch` holds the code made
on amd64 and arm64 to it. std/crypto/subtle has the forms over
secrets: `choose_secret` by a mask, `equal_secrets` giving one, `lookup`
of a row of a table, and the `barrier` and `mask_of` they are made of,
which both backends write in place of a call. The wipe of secret
storage is in, in both backends, and so is the statistical test of
time, `@ct_test` (§8.5). `poly1305`, `chacha20`, the bitsliced
`aes`, `curve25519`, `x25519` and `ed25519`'s signing are written over
secrets, and each package's doc counts its `declassify` calls, and
secrets cross into foreign code by pointers to them. `chacha20`'s
rounds on four blocks, `aes`'s round keys and `sha3`'s state on
arm64's SHA-3 instructions are secret lanes, `Simd[Secret[T], N]`,
which the instructions marked `@ct` take (docs/secrets.md, steps 9
and 10).

## 5. Strings

The deciding question is whether `string` guarantees valid UTF-8. Rust says
yes and pays with `OsStr`, `Path`, `CStr`, and the conversions between them,
because file names and network data are not text. Go says no and treats a
string as bytes that are usually UTF-8. deoxlang takes Go's side with one
correction for strong typing.

### 5.1 Types

- **`string`**: an immutable sequence of bytes, UTF-8 by convention, not
  enforced.
- **`bytes`**: an immutable sequence of bytes with no textual pretension.
- Same representation, distinct types, explicit and free conversion between
  them, written `strings.to_bytes(s)` and `strings.from_bytes(b)`; there
  is no `bytes(s)` or `string(b)`. The distinction is intent, which is
  what the type checker is for.
- **`rune`**: a distinct 32-bit type holding a Unicode scalar value.
  Character literals are runes; one below 128 is also a `u8` where a
  byte is wanted, so `s[i] == '*'` compares a byte of a string, and one
  above is not. A rune converts to and from the integer
  types with `n as rune` and `r as u32`, checked like any integer conversion.
- **`strbuf`**: a growable, exclusively owned builder for constructing text
  in loops. Converted to a `string` by move, without copying.
- A **C string** is a distinct NUL-terminated type that exists only in the
  FFI package. Converting to it copies and appends the NUL; converting back
  copies up to the NUL. Ordinary strings carry no hidden terminator, so a
  substring can never be passed to C by accident.

### 5.2 Representation

A string is a **counted, immutable heap buffer**. Copying a string is a count
increment. A **substring shares the buffer**: it is an offset and a length
into the same counted allocation, so slicing never copies and never dangles.
Passing a string to a function is a scoped borrow and touches no count.

Small strings may be stored inline in the handle; that is an implementation
detail the type does not expose.

### 5.3 Operations

- **Indexing yields bytes.** Length is byte length (a `size`), indexing by
  a `size` or an `offset` yields a `u8`, slicing is by byte offset. There is no O(n) character
  indexing hiding behind an integer subscript.
- **Decoding is explicit**: an iteration that yields runes and substitutes
  the replacement character for invalid sequences.
- Concatenation allocates a new string. Building in a loop goes through
  `strbuf`.
- **Comparison and hashing are bytewise.** Locale-aware collation is a
  library.
- **Case is Unicode's, without locale or context.** The rune mappings
  are the simple one-to-one ones. The string mappings add the common
  full ones that change length: a sharp s is `SS` in upper case, and
  the Latin ligatures are spelled out. A capital I with a dot lowers
  to a plain `i` and a dotless i raises to a plain `I`, as in Go; a
  final sigma is not given its final form; the Greek letters with an
  iota subscript and the other rare full mappings keep their simple
  form. A byte that is not UTF-8 passes through a case change as it
  is. Comparison without case (`unicode.equal_fold`) is simple
  folding, so a sharp s does not equal `ss`; `unicode.caseless_equal`
  folds in full, and it does.
- **Nothing normalises behind the program's back.** Two strings that
  a reader cannot tell apart may differ in bytes, and then they
  differ: `unicode.normalize` makes them the same when the program
  asks, and `unicode.graphemes` counts what the reader counts.

### 5.4 Command literals

A command literal, `cmd"..."` (SYNTAX §19b), is a value of type
`process.Pipeline` and needs `import "os/process"`; building it runs
nothing, and its methods run it (§8.2, docs/commands.md). Its text is
split into stages, words and redirections when the program is
compiled, from the text alone: a value interpolated is one argument
(`{x}`) or one per element (`{..xs}`), and is never split, expanded,
or read as an operator, and no shell runs. So no value can become an
option it was not written as, a second command or a redirection. An
interpolation takes what an f-string takes; a list, an array or a
slice written `{x}` is refused with `{..x}` as the fix. The
interpolations are evaluated left to right when the literal is
reached, each formatted as an f-string formats it; an empty value is
an empty argument, and one that holds a NUL fails when the pipeline
starts. The program is found as `process.Command` finds it, on PATH
unless the word holds a slash. A literal is lowered to calls of
`process.command` and `process.pipeline`, so it may stand wherever
their results may, a package-level `let` included, and it is a use of
the `process` capability where its pipeline is run.

The program started may itself hand an argument to a shell: `sh -c`
(and `bash`, `dash`, `zsh`, `ksh`, `mksh`, `ash`, with `-c` alone or in
a cluster such as `-ec`) runs the word after it as a script, and `ssh`
joins the words after its host into a command line the remote shell
splits. An interpolation into that script, or into a word after the
host of `ssh`, is a warning (§10) that names `process.quote(x)`, which
quotes for a POSIX shell. A shell or `ssh` is found wherever it
stands in a stage, after `sudo` or `docker exec` too; an option of
`ssh` that takes a value is skipped with it. There is no warning when
each value interpolated there is a call of `process.quote`, directly
or as an interpolation of an f-string all of whose interpolations
are, nor for the host itself, nor for the words after a script, which
the shell gives it as `$0`, `$1`, and so on.

## 6. Concurrency

### 6.1 Tasks

Lightweight tasks in the goroutine sense: cheap to spawn, multiplexed over OS
threads, blocking on channels and I/O without holding a thread.

Tasks are **stackful**. Each task gets a fixed region of reserved virtual
address space with pages committed by the OS on first touch. On 64-bit this
is effectively free: ten thousand tasks reserve gigabytes of address space
and use a few megabytes of real memory. Stacks are never moved or grown by
copying, which is what a tracing collector would be needed for.

- **Default reservation is 256 KiB per task**, with a program-wide
  default (`DEOX_STACK`, in bytes, rounded up to a power of two and
  never below 128 KiB). The last 64 KiB are the margin of the check
  below, so a function with trivial frames recurses four to six
  thousand deep in the default, by backend, and three in a debug build.
- **The main task reserves 8 MiB**, what a C program's main thread
  has, since a program that spawns nothing does all its work there,
  recursion included. `DEOX_MAIN_STACK` (in bytes) sets it, up or down
  to the default; it is also raised to the default when `DEOX_STACK`
  is larger. It is address space like any other stack: the pages are
  committed as the recursion reaches them.
- **A larger stack is asked for where it is needed**, with a library
  call rather than at the spawn: `runtime.with_stack(bytes, f)` runs
  `f` on a fresh stack of at least `bytes` and returns when it does, and
  `runtime.with_stack_get` returns what `f` returns. `spawn` has no
  syntax for a size and gets none: the call covers a spawned task
  (`spawn fn() { runtime.with_stack(64 << 20, fn() { walk(tree) }) }`)
  and also the case `spawn` could not, a deep walk in the middle of a
  task that is otherwise shallow, with the closure borrowing the
  caller's locals. The task may park while it is on the larger stack.
  A size is rounded up to a power of two and is never less than the
  default.
- **Freed stacks are pooled.** Those of the default size come from
  slabs of 32 and go back to a free list, whose pages are released to
  the OS once it holds more than a burst needs. A larger stack is a
  mapping of its own; when it is freed its pages are given back with
  madvise and the mapping is kept for the next request of that size,
  sixteen of them at most, the rest being unmapped. OpenBSD accounts anonymous
  mappings against the data-size limit, so a server holding a hundred
  thousand tasks there raises the limit or lowers the default, and the
  main task's 8 MiB counts there too; Linux and macOS overcommit and do
  not care.
- **Overflow is caught by a prologue check, not a guard page.** One compare
  and branch per call, as Go does. A guard
  page splits a mapping and Linux caps a process at about sixty-five
  thousand mappings, so a hundred thousand guarded stacks cannot exist.
  Without guard pages, stacks come from large slabs in a handful of
  mappings, and overflow is a clean panic with a message rather than a
  segmentation fault, on a stack of any size. The check masks the stack
  pointer with the default size and compares what is left with a margin
  of 64 KiB, so it reads one global and no per-task state. A stack of
  the default size is aligned to its size, and the check is exact. A
  larger stack is a whole number of default-sized strides, and in it
  the same check also fires in the lowest 64 KiB of every stride; the
  call it then makes looks at the task's real bounds, returns when the
  stack pointer is only at a stride boundary, and panics when it is in
  the last 64 KiB of the stack. So the default stack pays nothing for
  the larger ones, and a larger one pays that call, a few nanoseconds,
  for each function entered while the stack pointer is in a quarter of
  its depth beyond the first 192 KiB.
- **A leaf goes unchecked.** A function that passes its check is
  entered with at least the margin below it, 64 KiB, in which its own
  frame and the runtime's C functions run. A small function that calls
  nothing checked runs there too, without a check of its own: `add`,
  `rotr`, `load32`, a field multiplication, the helpers that hashes and
  ciphers are written with, for which a compare and a branch on every
  call cost more than the body. The rule: such a function is written
  with a body and is generic in nothing; its parameters, locals and
  result are numbers or aggregates of numbers without a destructor (a
  parameter may also be a string or a slice, read where it lies); it
  makes no call through a function value, an interface or a handle, no
  foreign call, no call into the runtime that could allocate, park or
  unwind, and no call of a checked function, so it reaches nothing
  that recurses. Along any chain of such functions the frames, bounded
  from the source at twice the size of every parameter and local, four
  times that of every aggregate an expression makes and 32 bytes per
  expression, add up to no more than 8 KiB: an eighth of the margin,
  the rest being what it was for. Everything else is checked,
  including every closure and every function reached indirectly. Both
  backends decide by this one rule; the LLVM backend, whose frames
  hold every aggregate in memory, checks a leaf after all when its
  frame is more than half the bound. A test compiles the hashes and
  the public-key code without optimisation and holds each unchecked
  function's real frame to half its bound.
- **Foreign calls run on the OS thread's own stack.** C code has no prologue
  checks and may use arbitrary stack, so the runtime switches to the
  thread's system stack for the duration of a foreign call and back
  afterwards, at a cost of a few nanoseconds. This is also what makes "a
  panic never unwinds into a foreign frame" (§7.6) mechanically obvious:
  there is a stack boundary there.

Consequences: a task can call C and block in it, recursion works, debuggers
show an ordinary backtrace, and there are no coloured functions. Stackless
state machines (Rust async) are explicitly rejected.

**A task scope gives tasks a lexical lifetime** (std/task,
docs/scopes.md). A `task.Scope[E]` is bound by `with`, and the tasks
started through it are its children; `task.scope()` is a
`Scope[Error]`. `s.start(f)`, the scope's spawn (`spawn` itself is a
keyword), runs the closure `f`, a `fn() -> Result[T, E]`, as a task and
returns a `task.Handle[T]`. A child cannot outlive its scope, nor its
scope the `with`, so the closure **borrows** what is declared before
the `with`. A capture of a variable declared before it is a borrow,
through a pointer in the environment, and so is a borrow local whose
source was declared before it, such as a loop variable over a
parameter's list. A variable declared in the `with` body is captured
by move, as a spawned closure's are, and so is a number only read,
which is copied. What a child borrows or captures must be shareable,
or trivially copyable: in generic code a borrowed `T` needs
`T: shareable`. Exclusivity (§2.9) extends across the children by
variable. A variable a child changes is held by that child alone until
`s.wait()`: no other child may capture it, and on any path that has
not waited the block may not use it. A variable a child reads may be
read by every child and by the block, and changed by none of them
until `s.wait()`. A child that changes a variable may not be started in
a loop inside the `with`, where several would change it at once; its
parts come back through handles instead. A child started from inside
another child captures by move. What a child stores into a variable
it changes is marked shared when the child ends, before `wait` returns.
A function value with an environment is refused, and the captured
values are marked shared when the closure is made. Unlike a spawned
closure's, its body cannot move a capture out, since its environment
drops what it captured: it returns a copy. `s.wait()` takes the scope by own, parks until
every child has ended, and returns `Ok` or the first error a child
returned; the first child to fail cancels its siblings, and the errors
after it are dropped. `h.take()` takes the handle by own and returns the
child's value, and is called after `s.wait()?`. A block left without
`wait`, by `?`, `return`, `break` or `continue`, runs the scope's
destructor, which cancels the children, waits for them and drops what
they returned. The checker holds a scope to four rules, each refusal
saying what to write. A `Scope` is bound only by `with`: not by `let`,
not by an `own` parameter, not in a field; a function that starts
tasks in its caller's scope takes the scope by borrow. Every path that
falls off the end of the `with` body has called `s.wait()`; the paths
that leave by `?`, `return`, `break`, `continue` or a panic need not.
`h.take()` of a handle bound from `s.start`, or called on the `start`
itself, is refused where some path to it has not waited; a handle the
checker does not trace to its scope, one kept in a list, panics at
run time when its child failed or has not ended. And
`task.Scope[E].new()` needs `task.Error` to lift into `E` (§7.2): `E`
is `Error`, or an enum with a variant whose one payload is
`task.Error`, so that a cancellation has somewhere to go.
A task of a cancelled scope does not wait: each operation that would
park completes at once, in a way its type already has. A receive
yields `None`, as from a closed channel; a send drops its value and
returns; a `select` takes its `case <-task.done():` arm, else its first
receive with `None`, else, with only sends, its first send, whose value
is dropped; `time.sleep` returns early and `time.sleep_or` returns
false; and a read, a write, an accept, a dial or a name lookup that has
no stop channel of its own (`set_stop`, `dial_until`) returns
`io.Error.Cancelled`. A `select` with a `default` or no case at all,
`sync.WaitGroup.wait` and `Mutex.lock` are unchanged. What is ready is
still taken: only the wait is cut short. `task.done()` is a channel
closed when the task's scope is cancelled, one that never closes
outside a scope. For a loop that computes without parking,
`task.check()` returns `Err(task.Error.Cancelled)` in a task of a
cancelled scope and `task.cancelled()` says so as a bool, both false
outside a scope. A task started by plain `spawn`, the main task
included, is never cancelled, and its parks are unchanged. A child's result and error need not
be shareable: a child is taken off its scope's count only once it has
returned, collected its cycles and dropped its closure, so when `wait`
returns nothing of the child refers to what it handed over. A scope
made in a task of another scope is its child. Cancelling a scope
cancels every scope below it, and a scope made in a cancelled one is
cancelled at once. `s.within(d)` gives a scope a deadline `d` from
now, which the scopes made in its tasks inherit and may shorten. When
it passes, the scope is cancelled with `task.Error.DeadlineExceeded`,
which `check()` returns. `wait` returns the first error a child
returned. Failing that, a scope its deadline or its parent cancelled
returns `DeadlineExceeded` or `Cancelled`, converted into `E` as `?`
converts. `task.context()` is a `context.Context` that is done when the
current task's scope is cancelled or ends, with the scope's deadline,
and `context.background()` outside a scope. `task.deadline()` is that
deadline alone, in Unix nanoseconds, or `None`, for a library that only
says how long its caller will wait. `s.within_context(ctx)`
cancels the scope when `ctx` is done, with `ctx`'s reason, and takes
`ctx`'s deadline. A panic in the block unwinds the scope like any
`with` (§7.6): its destructor cancels the children and waits for them
before the frames above, which own what they borrowed, are unwound. A
panic in a child ends the process, as any task's does. In std, the
lanes of `crypto/argon2` are a scope's tasks, `http`'s `serve` runs
each connection as a task of a scope and returns once they have
ended, and `std/context`'s tree is the runtime's tree of scopes, so
`with_cancel` starts no task.

**`@noblock` is a checked promise that a function never parks.** A
function declared `@noblock` (SYNTAX.md §16) may reach nothing that
parks the task or waits for another thread: a send, a receive, a
`select` without a `default` arm, a `for` over a channel, and any call
of a function that does not keep the promise. Within a package the
effect is inferred over the call graph: a function keeps it when every
operation of its body and every function it calls keep it, functions
that call each other keeping or losing it together, so only a function
that carries the attribute is held to it, and an unannotated helper
may be called. Across packages only what is written counts: a `pub`
function of another package, a builtin or a C function keeps the
effect only when its declaration says `@noblock`, whatever its body
does, so that a change to a dependency breaks its own package and not
its users. A closure written in the body is part of the function's
reach, called or not; what a `spawn` starts is not. The drop of a
value the function owns is a call of its type's `drop`. A generic
function is checked once, where it is written, so what it does with a
`T` keeps an effect only when `T`'s bounds say so: the effects are
markers, `T: copyable + noalloc`, under which dropping, copying and
comparing a `T` keep the effect, and `F: fn(f32) -> f32 + realtime`
is a function value whose call keeps it. Each instance is checked
where it is made: a type argument whose `drop`, `equals`, `compare` or
`hash` breaks the effect is refused, as is a function or a closure
passed for such an `F` that does not keep it. A method of an interface
keeps what the interface declares on it, `@realtime fn run(...)`, and a
type used as the interface must keep it in its method. A borrowed
parameter of a plain `fn` type is transparent: a call of it keeps every
effect, and each call of the function is checked with what it passes,
since a borrowed function value cannot be stored (§2.2). A C function
pointer type keeps what is written on it, `@noblock extern "c"
fn(...)`: a call through a value of the type keeps those effects, a
promise about C as a C function's declaration is, and a function
converted to the type, by name, must keep them, checked once the
effects of its package are known; the effects are part of the type,
so `@noblock extern "c" fn(int)` and `extern "c" fn(int)` are two.
Any other call of a function value keeps nothing. The
error names the chain of calls from the annotated function to the
operation that parks, and what to write instead. An effect is a
property, not a colour: a function without one calls one with one
freely.

**`@noalloc` is a checked promise that a function neither allocates
nor frees.** It is inferred and declared as `@noblock` is, over the
same call graph, and the two are kept apart: a `spawn` keeps
`@noblock` and breaks `@noalloc`. What breaks it includes what the
compiler allocates on the source's behalf (§1, "no hidden
allocation"): a `ref` or `ref mut` made, a channel made, a `spawn`, a
value moved into an interface (one lent to a borrowed parameter is
not boxed), a closure that outlives the call it is passed to and
captures something, an f-string that interpolates, a string
concatenation, a `?` or `or` that boxes its error into `Error`, a
value made in an arena, `m[k] = v` on a map, the `copy()` of a value
that holds heap storage, and every builtin not declared `@noalloc`:
`List.push`, which may grow the list, among them. It also refuses the
release of anything that may free: a variable or an `own` parameter of
a type holding a string, a handle, a list, a map, a channel, an
interface value or a closure, dropped at the end of its scope; the
result of a call dropped as a temporary; the old value an assignment
replaces. The check is of types, not of counts: a string the function
owns may be one another owner keeps alive, and it is refused all the
same. Borrows of anything, arithmetic, arrays and structs of scalars,
indexing and the builtins that only read keep it, and
`List.push_within(x) -> Result[(), T]` pushes into the room the list
already has and hands `x` back when there is none. The error names the
allocation before any release on the way.

**`@nopanic` is a checked promise that a function never panics.** It
is inferred and declared as the other two are, and implies
`@noalloc`, since running out of memory is a panic. No check of §2.6
is turned off: every check in the function's reach must be one the
source proves, or be written in a form that has none. So `+`, `-` and
`*` on integers are refused unless the result is a constant, in favour
of `T.wrapping_add(a, b)` and `T.checked_add(a, b)`; so is a negation
of a signed integer; a division or a remainder needs a divisor that is
a constant other than zero (and other than -1 for a signed `/`), or a
variable a test proves not zero, or for a signed `/` at least 1
(`if d < 1 { return }`); a shift needs a constant count below the
width, a count masked by one, or an unsigned count a test bounds; a
conversion that may not fit is written `T.truncate(x)` or
`T.saturate(x)`; an index must be proven as in §2.6, a slice with
bounds and a map read by key are refused, as are a borrow through a
`ref mut` handle (its count panics on a conflict), a send (on a closed
channel it panics), `panic`, `assert` and `x or panic(..)`. The stack
check of a prologue panics too, so a `@nopanic` function may not
recurse, but for a function that calls itself under `@bound(n)`
(below), call a function value or a method through an interface or a
bound, or call a generic function, and what it reaches has no stack
check of its own: it is entered through a check that the stack its
whole chain may use, bounded from the source, is there, which a
`@nopanic` caller does not repeat. The builtins that cannot panic are
declared `@nopanic`. What the checker trusts, a builtin's or another
package's declaration, `deox test -effects` checks at run time (§10).

**`@realtime` is a checked promise for code with a deadline.** It
implies the three others, and refuses, beyond them, what makes the
time a call takes depend on another thread or the system: a `copy()`
of a value that holds a count, which moves it atomically once the
object has crossed a task (§6.3); a lock, a `select` with a `default`
arm among them; and every builtin, C function or function of another
package not declared `@realtime`, which is how a system call is
refused. Explicit atomics are declared `@realtime`, `sync.AtomicInt`'s
methods and std/atomic's operations, so that a callback shares data
with the rest of the program through them.

Time is bounded too: nothing a `@realtime` function reaches may loop
without a bound or recurse. A `for` over a range, an array, a slice, a
list, a map or a set is bounded by it. A `while`, a `while let`, a
`loop` and a `for` over an iterator are refused, and so is a function
that calls itself, as `@nopanic` refuses it. `@bound(n)` is the way
out, `n` a constant `size` above 0, known when the program is built: a
literal, or a package-level `const` or `let` that holds one. Written
before a loop statement, on its line or the ones above and before its
label, it promises at most `n` rounds:

```
@bound(64) while err > eps { err = refine(&state) }
```

Written before a function, it promises at most `n` calls of the
function under one another, so that it may call itself, and its
stack's bound counts `n` frames; two functions that call each other
are still refused. `@bound` is the only attribute a statement takes.
Like a builtin's declared effects, the promise is trusted: the checker
does not prove it, and `deox test -effects` aborts when a loop runs a
round past its bound or a function calls itself deeper than its own
(§10). The number of rounds is all `@bound` says: what each round
costs is the effects' business, and how long the whole takes is left
to measurement.

### 6.2 Scheduler

M:N work-stealing scheduler over a pool of OS threads, Go style. Blocking
I/O is integrated with the scheduler through the platform's readiness
interface: kqueue on OpenBSD and macOS, epoll (later io_uring) on Linux. A
task waiting on a socket costs no thread.

Any number of tasks may wait on one descriptor. A connection's reader
and its writer are two tasks, each woken by its own event. Tasks that
wait in the same direction, several accepting on one listener say, are
all woken when the descriptor is ready and each tries again: which of
them gets the connection or the bytes is not defined, as it is not for
two threads in one `read`. A descriptor closed while tasks wait on it
wakes them with the system's "Bad file descriptor"; only foreign code
can do that, since a `Conn` or a `File` stays open while anything holds
it.

A task that readies another (a channel operation, a spawn, a lock
released) leaves it in its worker's next slot, to run on that very
thread when the readying task parks: a hand-off between two tasks stays
on one core. The slot is not a place to wait. A worker with nothing to
do takes a task that has sat in another's slot for ten microseconds, a
hundred times what a hand-off takes, so a task that wakes another and
then computes for a second keeps nobody waiting while a worker is free.
A worker counts itself idle before its last look at every queue, and a
worker that stops looking because it found work wakes the next, so a
task made runnable is found by an idle worker however the two race.

A foreign call that blocks takes its OS thread with it and not its
worker. A worker is two things, as in Go: the queues its tasks are
scheduled with, of which there are `DEOX_WORKERS` (the number of
processors by default), and the thread that holds them and runs the
tasks. A thread that enters foreign code leaves its queues where a
monitor can take them, and takes them back when the call returns: one
compare-and-swap, about five nanoseconds a call. The monitor is the
timer's thread. It looks when work is queued and no worker is idle, and
not otherwise, so a program whose calls into C are short, or that has a
worker to spare, never wakes it. A worker whose thread it finds in the
same foreign call twice, a hundred microseconds apart, has its queues
given to another thread, which runs what is queued there and whatever
becomes runnable: a timer, a socket, a task another one wakes. The
returning call finds its queues gone, puts its task on the global queue
to be run by a thread that has some, and its thread waits to be given
queues in its turn. A hundred microseconds is ten times what the
exchange costs (waking a thread, requeueing a task), so a call that
long loses a tenth at most and the calls that make up ordinary traffic
with C never pay; a task waits that long for a worker held by C, or a
millisecond more when the monitor was not yet looking.

What counts as foreign code for this: every call of an `extern "c"`
function, and so everything the library does through one (SQLite,
OpenSSL, zlib), for as long as it lasts and whatever it does, block or
compute; and the system calls of the runtime's own that may block:
reading and writing a file, a pipe or a terminal (`print` included),
`sync` and `datasync`. Opening, listing and renaming files still hold
their worker, as do the calls that never wait (`try_lock`). A worker
found in foreign code four looks in a row, in whatever calls, is taken
from as well: a task that makes one short call after another without
parking, a loop of writes, gives way there to what waits, since
nothing else interrupts a task that does not park.

**The simulated scheduler.** The same runtime compiled with `-DDX_SIM`
(docs/simulation.md; `deox test -sched` and `@test(seeds: N)` run tests
under it, §8.5, and `DEOX_CFLAGS=-DDX_SIM deox build` builds a program
with it) runs every task on the program's first thread and starts no
other: no second worker, no poller, no timer thread and so no monitor.
A task is what it is in a hosted build, on a stack from the same pool
with the same prologue check and panic trace, and runs until it parks,
yields or ends; the next task to run is then drawn from the runnable
ones, kept in the order they were readied, by a generator seeded from
`DEOX_SCHED` (a number; a zero is a seed, and the value when the
variable is unset), one draw wherever there is a choice, so a task
readied by the one running is no likelier to run next than any other.
`select`'s starting case comes from a second stream of the same seed,
and the keys of the tables' hashes (so the order a `Map` is walked in)
and every random byte, `random.entropy`, `os.entropy` and
`crypto/rand`'s, from two more: a simulated program is a test, and
nothing in it is a secret. `DEOX_SEED` and `DEOX_HASH_SEED` are not
read.
A lock is taken, or the task waits its turn and is handed the lock by
the unlock, as on one thread there is nothing to barge. The same seed,
binary and inputs give the same interleaving for a program that uses
channels, `select`, locks and wait groups, whatever the addresses the
process was laid out at. Time is virtual: `time.now` and
`time.unix_nanos` read one clock that starts at 2025-01-01T00:00:00Z in
every run and moves only when no task can run, straight to the first
sleeper's deadline, so a sleep, a timer, a ticker or a context's
deadline takes no real time and compute takes no virtual time. A task
that reads the clock ten thousand times with no task parking meanwhile
panics, saying to sleep or wait instead. A run in which every task
waits, none sleeps and nothing is on the way on the network is a deadlock: it prints the task dump of
`runtime.dump_tasks()` and panics, with the seed.
The network is simulated, in memory, and nothing leaves the process.
`std/net`'s calls keep their signatures. A listener and a UDP socket
are an address in the simulator's table; a port of 0 is the next free
one from 49152, the same in every run. A host name is known once
something has listened or bound on it (`net.listen("a:7000")`) and
stays known; `localhost` is 127.0.0.1 and then ::1; an address is
itself, and a listener on every interface takes a dial to any of
them. A dial to an address nobody listens on is refused
(ECONNREFUSED), and one to a name nobody bound is `io.Error.NotFound`.
What one end of a connection writes reaches the other after a latency
drawn from a fifth stream of the seed, in the order it was written; a
datagram arrives after one of its own, so two may arrive out of order,
and one that nobody is bound to receive is lost. `runtime/sim`'s
`sim.network().latency(min, max)` sets the bounds of the latencies
drawn from then on, 10 µs to 1 ms until it is called, and changes
nothing outside the simulator. A delivery is an event on the virtual
clock, which moves to the first sleeper or the first delivery,
whichever comes first; a dial takes a round trip. A connection holds
256 KiB that its peer has not read, beyond which a write waits for the
peer to read. A wait on any other descriptor, a pipe or a terminal,
panics, saying that only sockets are simulated.
Every task runs as a host, the one of the task that spawned it, and
127.0.0.1 for the main task; `sim.host(name, f)` runs `f`, and what it
spawns, as `name`, a name or an IPv4 address. A dial comes from the
task's host, a listener on every interface is bound on it, and
`localhost` is it. A dial returns when the listener's answer arrives,
a round trip. `sim.Network.partition(a, b)` holds back what is
delivered between two hosts, both ways, until `heal()`, which delivers
it in the order it was sent; a dial across a partition waits for the
heal or its stop channel. The faults of `sim.Network.faults` and
`sim.disk` are drawn from a sixth stream of the seed: a delivery that
resets its connection (ECONNRESET at both ends, after what they hold),
a read that returns part of what is there, a datagram lost on its way;
and on the runtime's calls
on regular files, an open, read, write or rename that fails with EIO (a
write as often with ENOSPC), a write cut short with ENOSPC, a sync that
fails with EIO. `sim.buggify()` is false outside the simulator and,
under it, true at a rate drawn once per run (never, 1%, 10% or 25%).
A simulated run that panics or exits with a code other than 0 ends its
output with its seed, its switches, the faults it injected and its
virtual time, and the first fifty faults with the time of each.
Foreign code is outside the guarantee: a simulated run counts each C
function it calls, by name, and each child process it starts, and one
that called any ends with a line that names the first ten and says
that the schedule repeats and what the C code did need not.

Threads are made as they are needed and kept: there are never more
than the workers plus the calls that were taken from at one time, and
never more than `DEOX_MAX_THREADS` (256) besides the first thread's,
the poller's and the timer's. At the limit a call keeps its worker, as
every call did before this existed, until a thread is free. A call that
computes in C for a long time is given up like one that sleeps, so a
program can run more threads than it has workers for a while; the limit
is what bounds it.

What a task may assume about threads: one thread from one park to the
next. A task runs on whichever thread took it from a queue, and may be
on another after any operation that parks (a yield parks it too). A
foreign call that lasted does not move it: when the call's proc was
given to other work meanwhile, the task goes on without one, on the
same thread, until it parks. So state C keeps per thread (`errno`, a
library's last error such as OpenSSL's, a locale) is the task's from
one call to the next as long as nothing in between parks. `errno` is
still read by the call's own wrapper, since the runtime's own code
between two calls may change it. A GPU context or anything else that
must outlast a park belongs on `runtime.main_thread`.
A callback from C runs on the
thread C called it on, under C's frames. It runs without a worker's
queues, since those may have been given away while C ran: a task it
spawns or wakes goes to the global queue, and it cannot park, as before
(§6.1).

**The main thread.** The process's first thread is not a worker. It is
kept for `runtime.main_thread(f)`, which a GUI toolkit needs (AppKit
makes windows nowhere else; GTK and Win32 keep their objects on the
thread that made them): the calling task moves there, runs `f`, and
moves back to the workers when `f` returns; `main_thread_get(f)`
returns what `f` returns. Until then the task runs on that thread and
nowhere else, parks included, and nothing else runs there; every
foreign call it makes and every callback C makes into it is on that
thread, on the stack the system gave the process. The thread holds no
worker's queues, so a long call there, an event loop, keeps no task
waiting. One task holds it at a time: another that asks waits its
turn, in order, and a call inside `f` runs at once.
`runtime.is_main_thread()` is true while the task holds it. A program
that never asks has a first thread that sleeps. Under simulation every
task is on the first thread already, and one at a time holds it as
here. The first thread is also where the process ends: the thread
that begins the end joins the others and hands over to it, as before
to worker 0. The main task itself runs on the workers like any other.
A library (`-buildmode=c-archive`) has no first thread of its own,
since the program that links it holds that thread and runs its event
loop there: `main_thread` in a library panics, saying so.

### 6.3 Sharing across tasks

The compiler infers, per type, whether a value may cross a task boundary.
Roughly: a value is **shareable** if everything it contains is shareable, and
a counted pointer is shareable only if it uses atomic counts and points to
something that is itself safe to share.

Sending a value on a channel or capturing it in a spawned task **moves** it,
and requires the type to be shareable. The compiler refuses anything else.
This is Rust's `Send` inference without the trait vocabulary.

Immutable counted objects (`string`, `bytes`, `ref T`) are shareable: nothing
can mutate them, so only their counts need care. A function value is
shareable when it has no environment: a named function, or a closure
without captures. A closure with captures is not, whatever it captures,
since its environment is owned by the one value; a type parameter
bounded by a `fn` type and `shareable` admits only the former. A single type cannot have
two count flavours, so the runtime uses **biased reference counting**: an
object's header records the task that created it, and that task updates the
count without atomics; the first time a handle crosses to another task the
object is marked shared and every update from then on is atomic. Most
strings never cross and never pay. `ref mut T` is never shareable; shared
mutable state goes through the synchronised types.

Shared mutable state between tasks is only possible through explicit
synchronised types: a mutex-wrapped value, an atomic, a channel. Nothing else
crosses. What a `sync.Mutex` holds is reached by every task that has the
lock, so it counts as crossed: the value it is made with, what `swap` puts
in, what is left in it when `lock` or `get` returns, and what `get` returns
are marked shared. An interface value is marked with what its box holds,
whatever the type behind it. The walk stops at a `ref` or an interface's box
already marked, whose contents were marked with it. The cost of atomic
counting is paid only by objects that actually cross, which the type system identifies statically; everything else keeps
plain integer counts.

A `sync.Mutex` is not fair in the short run and is in the long run, as
Go's is. A release frees the lock and wakes one waiter, and a task that
is already running may take the lock before that waiter gets to it; a
task that finds the lock held spins for a moment before it parks. A
lock handed straight to the first waiter would stay held, by a task
that is not running, for a trip through the scheduler, with every other
task queueing behind it: four tasks on four threads then get less done
than one. A waiter that has waited a millisecond turns this around: the
lock is handed to the waiters in turn, each let run at once, until none
is left or one comes that has not waited that long. So no task waits
for ever, and none waits much longer than a millisecond plus its turn
while the holders keep giving their thread up; a task that never parks
keeps its thread whatever it holds (§6.2).

### 6.4 Channels and select

Typed, optionally buffered, with the usual send/receive/close and a `select`
over several. Sending moves. There is no way to send a borrow.

**Select picks uniformly at random among the ready cases**, as in Go, with a
non-blocking form that falls through when nothing is ready. First-ready in
source order is deterministic and starves whatever is written last under
load; starvation bugs are worse than nondeterminism. The runtime's random
source is seedable, so a test that needs reproducible select behaviour can
have it: `DEOX_SEED` (a nonzero number) seeds the hosted runtime's
draws, which repeat only with one worker, since the workers share the
generator and reach it in whatever order they run; under the simulated
scheduler (§6.2) `DEOX_SCHED` seeds `select`'s draws, the schedule, the
hash keys and the random bytes together, and the whole run repeats.

Closing is done by the sending side. Receiving from a closed channel yields
an absence rather than a value. Sending on a closed channel panics.

### 6.5 Kernels

**A kernel is a function a device runs once an invocation, all at once**
(docs/gpu.md). It is a top-level function marked `@kernel`, not generic
and returning nothing, whose first parameter is the invocation's index,
a `size`; the others are numbers, `bool`s, `Simd` values and `@c`
structs of those, and slices `[]T` and `mut []T` of them, the dispatch's
buffers. `gpu.Device.run(kernel, n, args...)` calls it for each index
from 0 to `n`, and waits for the last: a `[]T` parameter takes a
`gpu.Buffer[T]`, a `mut []T` one `&b` of one, and any other its own
type. The checker types the call against the kernel's parameters, and
the borrows of the call are those of any call, so a buffer written by
one dispatch is not also read by it. A kernel is also an ordinary
function, which a program may call.

What a kernel reaches is what a device runs. Its values are the ones
its parameters may be, payload-free enums, arrays of those and the
unit; its statements are `let`, assignments, `if`, `while`, `loop`,
`for` over a range, `match`, `break`, `continue` and `return`. It calls
functions that keep the same rules, which a device inlines, so no
function on a cycle of calls; builtins of those values, such as
`std/math`'s, and `std/gpu`'s atomics. It has no heap value (a string, a
`List`, a handle, an f-string), no interface or function value or
closure, no foreign call, no `panic` or `assert`, no task, channel,
`defer`, `with`, unsafe code or package-level `let mut`. What it
cannot have is an error at the operation, with the function that
reaches it named.

**The invocations of a dispatch do not race (§1).** A `[]T` parameter
is read at any index, since nothing writes it during the dispatch. A
`mut []T` parameter is indexed only at the invocation's own index,
`ys[i]` with `i` the first parameter itself, and passed to no other
function; or else it is used only through `gpu.atomic_add(&ys, k, v)`
and its kin, at any index, which a device has for `u32` and `i32`
alone. One parameter is one or the other; `ys.len()` is either.

**A kernel may run in workgroups** that share memory. `@kernel(workgroup: N)`,
with N a literal power of two from 1 to 1024, runs the invocations in
groups of N, and `run`'s n is a multiple of N or `run` is an `Error`.
Invocation `i` is the `gpu.local_index()`-th, `i % N`, of the group
`gpu.group_index()`, `i / N`. A parameter `tile: shared [N]T`, an array
of a kernel's plain values, is the group's memory: zero when the group
starts, one for each group, and `run` takes no argument for it.
`gpu.barrier()` waits until the whole group is there, and makes what
each invocation wrote to the shared parameters before it visible to all
after it. The checker requires every invocation of a group to reach
each barrier: a barrier is a statement at the top level of the kernel's
body, or of a `for` over a range whose bounds are constants, parameters
other than the index, lengths of parameters, or variables of enclosing
such loops, with no `break` or `continue`, nested as deep as wanted; a
kernel with a barrier has no `return`. Between two barriers an
invocation writes a shared parameter only at `tile[gpu.local_index()]`,
or at a `let` bound to it, and reads it at any index. These three are
called in a kernel's own body alone. On `gpu.cpu()` a group's
invocations run as tasks, each to a barrier, then each on to the next,
so each phase between two barriers runs for the whole group before the
next begins; a kernel without a barrier runs them one after another.

A bounds check and an overflow trap are kept in a kernel as anywhere
else (§2.6). On a Vulkan device a check that fails writes what failed,
where, and the invocation's index to a status buffer the dispatch
carries, the first invocation to fail by an atomic compare-and-swap,
and the invocation returns; when the dispatch ends `run` panics on the
host with that message, as the check would have on the processor:

```
panic: index out of range
  in kernel main.peek (/src/app/main.dx:10), invocation 299
  at gpu.Device.kernel_dispatch
  at main.main
```

What the other invocations wrote is in the buffers, and nothing reads
it: the process is ending (§7.6). `gpu.cpu()` is a device that runs the
invocations one after another on the processor, the reference a GPU's
results are compared with. The compiler writes a kernel's SPIR-V
(internal/gpugen) for what docs/gpu.md's steps have reached: integers
of 32 and 64 bits, bools, `f32` and `f64`, `Simd` and `Mask` of 2 and
4 lanes of those, the atomics, workgroups, and control flow so far. On
a Vulkan device a kernel beyond them is an `Error` of `run` that says
what it uses and which step brings it, and it runs on `gpu.cpu()`.

**A kernel's floats keep §4.3 on a device**, but for subnormals. `+ - *`
round once and are never fused; `/` and `math.sqrt` are correctly
rounded in software, since Vulkan lets a device's own be inexact, and
`gpu.fast_div(a, b)` and `gpu.fast_sqrt(x)` are the device's own, for a
program that asks for them by name; the rest of `math` does not run in
a kernel on a GPU. A device may flush a subnormal operand or result to
zero, as most do: a float kernel runs only on a device opened with
`gpu.open_flushing()`, which accepts that, and `run` on another is an
`Error` that says so.

## 7. Errors and failure

Recoverable errors are values; bugs are panics. This section is about the
first; panics are §7.6.

### 7.1 What an error is

Any value can be an error. There is no base class, no required allocation,
no required string. A function that can fail returns `Result[T, E]` and
chooses `E`. For low-level code `E` is a small sum type that lives on the
stack and costs nothing. An `errno` from a syscall becomes a typed variant
in the FFI package, not an integer the caller must remember to check.

One standard **structural interface, `Error`**, has a message method,
`message() -> string`. Any type with it satisfies it. (A cause method for
chaining was planned and is not built: the chain is kept inside the
boxed value that `wrap` makes, §7.3.) It exists so that code which does not care about the specific error has
a single type to name.

### 7.2 Composition

Rust gives every function a precise error type and makes the programmer
write the conversions between them by hand, which is why `thiserror` and
`anyhow` exist outside the language. Go makes every error the same interface,
which composes trivially but tells the caller nothing statically. deoxlang
keeps Rust's precision and removes the boilerplate:

- **Automatic lifting into variants.** When the caller's error type is a sum
  type with a variant whose payload is the callee's error type, the
  propagation operator lifts the callee's error into that variant with no
  declared conversion. Write the enum that lists what can go wrong, and
  propagation just works.
- **Explicit conversions** for everything else: a type may declare how to
  build itself from another error type, and the operator uses it. This
  covers a parse error that should pick up a line number on the way out.
  Not built: today `?` passes an error of the same type, lifts it, or
  boxes it, and nothing else. When two variants carry the callee's error
  type the lift is ambiguous and is an error that names both (not
  yet: today the first such variant is taken).
- **Boxing into `Error`, always.** Any error converts into the `Error`
  interface through the operator with no declaration. The boxed form is a
  counted handle: one allocation, cheap to pass around.

A library defines its error enum and gets a precise signature. An
application calling five libraries returns `Result[T, Error]` and the
operator boxes everything. No glue, and the library's callers still see
exactly what it can fail with.

Conversion only goes **upward**. A typed error becomes boxed through the
operator; a boxed one never silently becomes typed. Recovering a concrete
error from the interface is an explicit downcast through the cause chain,
the equivalent of Go's `errors.As`. Not built yet: a boxed `Error`
answers `message()` and nothing else.

### 7.3 Context

An error crossing a layer usually needs a sentence attached, and experience
shows people only attach one when it costs a single call. The boxed `Error`
has a **wrap** operation that attaches a message and keeps the original as
its cause. The compiler records the source location of the wrap as a
constant, at no runtime cost.

No backtraces by default: capturing one costs real time, and the cause chain
with locations gives most of the value. Backtrace capture on construction can
be enabled per build for debugging.

### 7.4 The propagation operator

On an error it converts as in §7.2, returns early, and runs destructors on
the way out like any return. It works in any function returning a `Result`;
in a function returning an `Option` it propagates the absence. A `main` that
returns a `Result` prints the error chain and exits non-zero.

### 7.5 Ignoring an error is a compile error

A `Result` that is neither propagated, matched, nor explicitly discarded does
not compile. Discarding is a deliberate, visible operation.

Operations the syntax must provide, as a checklist: propagate; match on the
variants exhaustively; unwrap with a default; unwrap or return a different
error; unwrap or panic, for when failure is a bug; wrap with context;
downcast through the chain (not built, §7.2).

### 7.6 Panics

Panics are for bugs: a failed bounds check, an overflow, a forced unwrap of
nothing, an explicit assertion. A panic unwinds the stack running
destructors, and an uncaught panic in any task aborts the process. There is
no catching a panic as control flow.

A panic **never unwinds into a foreign frame**. If one reaches the boundary
of a callback invoked from C, the runtime aborts there rather than unwinding
through stack frames it does not understand.

Implementation status: in. A function that owns anything keeps its owned
locals, drop flags, defer flags, and whatever a deferred statement
mentions in a frame struct, and registers a cleanup handler for that
frame on the task's handler stack at entry. A panic prints its message,
runs every registered handler from the innermost frame outward, each
guarded by the same flags a normal exit consults, then aborts. A function
that owns nothing registers nothing. Temporaries of the statement that
panicked are not released; the process is about to end.

After the message, which stays the first line, a panic prints the stack
of the panicking task to standard error, innermost frame first, before
any destructor runs:

```
panic: index out of range
  at main.Counter.check (/src/app/main.dx:9)
  at main.main (/src/app/main.dx:35)
```

A frame is `package.function`, `package.Type.method`, an instance of a
generic function with its type arguments in brackets, `<closure>`, or
`<spawn>` for the entry of a task, where the trace of a spawned task
ends. The file and line are there when the program was built with `-g`
(§10). Without it the names are read back from the generated C names,
and a function the C compiler inlined has no frame to show. The runtime
reads the executable's own symbol and line tables for this and runs no
other program; a stripped executable prints the message alone. Only the
innermost 64 frames are listed. `DEOX_BACKTRACE=0` turns the trace
off. On Linux x86-64 with glibc a release build is walked through its
unwind tables, by the unwinder of libgcc; every other build is walked
through the frame pointers, inside the task's stack and never past it:
a debug build, every build on arm64 and macOS, and a release build for
x86-64 with musl or on a BSD, or for riscv64, which the driver compiles
with frame pointers because no unwinder is sure to be there. RISC-V's
frame pointer is the caller's stack pointer, with the record below it. Elsewhere than Linux
the names come from the dynamic linker and there are no lines.

### 7.7 Scope exit

Destructors cover cleanup that belongs to a type (§2.8). For ad-hoc cleanup
at a call site there is a **scope-exit statement**, `defer`, after Go's
but scoped to the enclosing block rather than the function and reading
its operands when it runs rather than when it is reached (§11.14), and a variant that runs only
when the block exits through an error, after Zig's `errdefer`. A block
exits through an error when a `?` in it propagates, or when a `return`
leaves the function with a Result that is `Err`; the variant is tested at
run time when it is not written out. Falling off the end, `break`,
`continue`, a return of `Ok` or of a plain value, and a panic are not exits
through an error: a panic runs the plain defers and the destructors (§7.6),
never the `errdefer`s.

## 8. Packages and modules

Code is organised in **packages**, Go style: a package is a directory, every
file in it belongs to it, and a package is the unit of compilation,
visibility, and import.

- **Imports** name a package by path. An import brings the package name into
  scope; its exported members are reached through that name. No wildcard
  imports, so every identifier in a file is traceable to a declaration.
  The prelude is the one package whose exports are in scope unqualified,
  and it has a name as well: `prelude.Error`, `prelude.Option`,
  `prelude.print`. The name is for the package that declares one of the
  prelude's names itself, most often an `Error` enum: its own
  declaration hides the prelude's, as an inner declaration hides an
  outer one, and `Result[T, prelude.Error]` still says the boxed
  interface. A declaration or an import named `prelude` hides the name
  in turn.
- **Visibility** is per declaration: a declaration is either exported from
  its package or private to it. The only finer grain is the `internal`
  directory rule in §8.4.
- **One namespace, and types where types are written.** The functions,
  values, types and imports of a package share its names, and a local
  declaration hides an outer one of the same name. Where the grammar
  asks for a type, though, only a type can stand: in a signature, a
  field, `let x: T`, a type argument. A name written there means the
  nearest type of that name, whatever hides it in expressions, so
  `fn u64() -> u64` is a function that returns a `u64`. In an
  expression the nearest declaration wins: in that package `x as u64`
  calls the function, and the conversion cannot be written. An error
  that comes of a hidden name says so, with both declarations: a local
  `at` called where the function `at` was meant, a function called
  where a conversion was.
- **A field and a method may share a name.** The fields of a type and
  its methods are two sets of names: `x.key` is the field and `x.key()`
  the method, so an accessor can be named after what it reads, and a
  field that another package cannot see does not hide a public method.
  A call looks for a method first and then for a field that holds a
  function; `(x.run)(a)` calls such a field when a method has its name.
- **No cyclic imports.** The package graph is a DAG, which makes separate
  compilation and incremental builds straightforward.
- **Initialisation order** follows the import graph: a package's
  package-level values are initialised after those of everything it imports.
  Inside a package the order is that of §11.17.
  An array, tuple or struct whose initialiser is a compile-time constant
  (literals, integer arithmetic that cannot trap, aggregates and enum
  values of them, and constants declared before it) is not initialised at
  all: it is static data in the executable, read-only for a `let`, so a
  table costs nothing at start-up and exists before any initialiser runs.
  A `let` of a number, a bool or a rune with such an initialiser is a
  constant of the program: every use of it, in its package or another,
  compiles to the value itself, never to a read of memory, so a named
  constant costs what the literal would.
  A `mut` is laid out this way only while no initialiser of its package
  has run, so a store made by one is never kept past the variable's own.
  A `let` whose initialiser calls functions is computed by the compiler
  when what it reaches is pure and it is given constants
  (docs/consteval.md): integer arithmetic of every width, the 128-bit
  types included, with the traps of §4.3 and its named forms,
  `bool`, `rune`, `f32` and `f64`, strings, `strbuf`, `List[T]`,
  `Map[K, V]` and `ref T`, and arrays, tuples, structs and enums of
  them, through loops, matches (through a `ref` too), struct patterns,
  `?` and `or`, methods, generic functions and the reflection of §3.1
  (fields and variants loops, their names, tags and `match type`). A
  string, a list or a `ref` in the result is frozen as an immortal
  object, never counted nor freed; a `Map` may be used while the value
  is computed, but not iterated over and not kept in the result, since
  its layout and its order are those of the process's hash key (§8.2). A float is computed with the
  operations §4.3 calls exact, each rounded to its type as the target
  rounds it and none fused, so the value is the bits the program would
  compute at start-up; the inexact functions of `math` are never
  computed by the compiler, as one call has one result on a target,
  its C library's. A NaN computed so is a quiet NaN whose sign and
  payload are not the program's to rely on, as at run time. A `Secret[T]` may be made, from a constant or as a
  default, and copied, but not operated on: its operators are not the
  public ones (§4.6). Its value is static data as above, the same on every
  target. Anything else the evaluation reaches (a builtin, a foreign
  function, a package-level `mut`, a value that is not itself a
  constant, an inexact function of `math`, a 16-bit float, a `Map` in
  the result or iterated over, an operator on a secret), a trap, or more than ten million steps
  of evaluation leaves the value to its initialiser, which computes it
  at start-up, and traps there if it traps: the compiler changes when
  the value is computed, never what it is.
  A `const` (SYNTAX.md §3) is a `let` whose value the compiler must
  compute: the same type rules, the same uses, a pattern constant
  among them, and its value is read-only static data. What would leave
  a `let` to start-up is an error for a `const`, at its initialiser,
  that says what stopped the evaluation and what to do about it, with
  the chain of calls that led there, innermost last: a spent budget, a
  trap (an overflow, an index out of bounds, an `assert` that fails or
  a `panic`, with its message), something only the
  running program can do (a builtin that reaches the system or the
  process, a foreign function, a package-level `let mut`, an inexact
  function of `math`, a `Map` in the result or iterated over), or what
  the evaluator does not compute yet (16-bit floats, closures, most
  builtins). Its
  budget is a hundred million steps, which `@steps(n)` before it
  replaces (SYNTAX.md §16), so that what a package means depends on its
  sources and on no flag; a `let` it reads is evaluated on a `let`'s
  budget. `const _ = check(...)` names nothing and is never emitted:
  it is a check at build time, whose trap is an error that says
  "this check at build time fails" and gives the message, as
  `peg.check` uses it. The language server does not evaluate a
  `const`; `deox check` and every build do.
- **Package-level values** own their data and cannot be moved; copy them.
  Every task can reach one, so its type is held to what may cross a task
  boundary. A package-level `let` must be shareable (§6.3), as what a
  spawned task captures must be: a number, a string, a table of them, a
  `ref T` to something shareable, a `sync.Mutex`. A `ref mut`, a `weak`
  handle, an interface value or a closure with captures is one task's
  object, and at package level it would be in every task's hands, with
  counts and an exclusivity flag that are not atomic: the compiler
  refuses it and says to put it behind a `sync.Mutex` or to make it a
  local that is passed down. A package-level `let mut` is unsynchronised
  state visible to every task, so it may only hold a trivially copyable
  type: a write by one task and a read by another are not ordered, and
  of a value wider than a machine word a reader may see half, which is
  wrong and never unsafe, since such a value holds nothing that is
  owned (§11.18 says how that is kept true). State that tasks must agree
  on goes through `sync.AtomicInt`, a channel or a synchronised type (§6.3).
- A **program** is a package with an entry-point function; a **library** is
  a package without one. Both compile the same way. A module may contain
  several programs.

### 8.1 Modules

A **module** is the unit of distribution and versioning: a directory tree
with a manifest file at its root, containing one or more packages. The
manifest states the module's **import prefix** (`poolp.org/deox`, say) and
lists its dependencies.

An **import path** is a module prefix followed by a directory path within
that module. Resolution is one rule: find the module whose prefix is the
longest match for the import path, among the current module, the standard
library, and the declared dependencies; map the remainder onto a directory
under that module's root. No search path, no include path, no environment
variable. Two machines with the same manifest and lockfile resolve
identically.

The manifest is `deox.mod` at the module root, line based:

```
module example.com/app
require example.com/lib ../lib
require example.com/net https://host/net.git v1.2.0
```

`module` states the import prefix; each `require` names a dependency's
prefix and its location: a directory relative to the manifest, or a git
URL (anything with a scheme, a `git@` host, or a `.git` suffix) followed
by a version, which is a tag, a branch, or a commit hash. The compiler
finds the manifest by walking up from the package being built; a
package with none above it is a lone package that can import only the
standard library.

Implementation status: in. `deox build DIR` builds the package in a
directory within its module; the internal rule of §8.4 and the file
suffixes of §8.5 are enforced; git requires go through the lockfile of
§8.3; the standard library is embedded in the `deox` binary and
unpacked once per version into the user's cache, with `DEOX_STD`
overriding it for work on the library itself. Packages are compiled
separately: each package is generated as one C translation unit and
compiled to an object cached by the hash of its own C, so a change to
one package recompiles that package alone, and the standard library's
objects are shared by every program that imports them. Plain functions
and globals have external linkage under names mangled from their
package path; generic instantiations, interface tables and runtime
helpers are emitted as statics in every unit that uses them, since
they are instantiated on demand rather than per package. The main
package is imported by nothing, so its leaves, the plain functions
that call nothing with a body of its own and touch no channel, are
static under those same names, which lets the C compiler inline one
into its only caller as it would in a program built as one unit; the
rest of its functions, and every function of a `-profile` build, keep
external linkage and so a frame of their own in a trace, a task dump
or a profile.

### 8.2 Standard library

Reserved by shape: an import path whose first element contains no dot is
the standard library, resolved from the toolchain installation. `io`, `net`,
`os` are standard; anything from a domain is not. It needs no entry in any
manifest.

The library is laid out as Go's is: `crypto/` holds every hash,
cipher, key and protocol, those Go keeps in golang.org/x/crypto
included, and the rest is grouped under `archive/`, `compress/`,
`database/`, `encoding/`, `hash/`, `math/`, `net/`, `os/`, `path/`,
`tensor/`, `time/` and `units/`, or stands at the top. A package is
named by the last element of its path, so `import "crypto/sha256"` is
used as `sha256`; where Go's name differs (`math/big`, `regexp`,
`os/exec`, `math/rand`) the deoxlang one is kept. The packages, each
with the first sentence of its documentation:

<!-- generated: packages, by go run ./internal/lists; do not edit -->
- `archive`: What the archive and compression packages share: telling a format from the first bytes of a file, and the rules under which a name from an archive may become a path on disk.
- `archive/tar`: tar archives, read and written as streams: a Reader over any io.Reader yields each member's Header and then its bytes, a Writer over any io.Writer takes them, and extract and create move a whole tree between an archive and a directory.
- `archive/zip`: zip archives: read from a file or from a string that holds one, written as a stream through any io.Writer, and extracted under the same rules as tar.
- `arena`: Values made together and released together, with no count and no collector between them (docs/arenas.md).
- `atomic`: Atomic operations on an integer through a raw pointer, with C11's memory orders: what lock-free structures, a kernel's per-CPU data and memory shared with another process are built of.
- `audio`: Audio output and input through the system's own API (docs/audio.md): ALSA on Linux, CoreAudio on macOS.
- `bytes`: Slices of bytes: to and from strings, comparison and search.
- `compress/bzip2`: Decompression of bzip2 files: whole strings, and a Reader over an io.Reader that decodes a block at a time.
- `compress/flate`: DEFLATE (RFC 1951): the compressed format inside gzip, zlib, zip and PNG.
- `compress/gzip`: The gzip file format (RFC 1952): a header, a DEFLATE stream, and the CRC-32 and length of the original.
- `compress/lz4`: LZ4: the block format, which is the bare compressed data, and the frame format around it, which is what the lz4 command writes.
- `compress/snappy`: Snappy: Google's block format, the bare compressed data that Parquet, LevelDB and Cassandra store, and what snappy::Compress makes.
- `compress/xz`: Decompression of .xz files and of the older .lzma files: whole strings, and a Reader over an io.Reader that decodes a piece at a time.
- `compress/zlib`: The zlib format (RFC 1950): two bytes of header, a DEFLATE stream, and the Adler-32 of the original.
- `compress/zstd`: Zstandard (RFC 8878): compress and decompress on whole strings, a Reader and a Writer that do the same over an io.Reader and an io.Writer a piece at a time, and dictionaries for decompression.
- `context`: Cancellation and deadlines for a tree of tasks.
- `crypto/aead`: The common shape of authenticated encryption with associated data: the errors every AEAD in the library reports, and a value that holds one algorithm, so that a program can pick one at run time.
- `crypto/aes`: AES (FIPS 197) with keys of 128, 192 and 256 bits, in constant time, and the two unauthenticated modes that existing formats still ask for: CTR and CBC.
- `crypto/aesgcm`: AES-GCM (NIST SP 800-38D): authenticated encryption with associated data under an AES key of 128, 192 or 256 bits and a 96-bit nonce.
- `crypto/aesgcmsiv`: AES-GCM-SIV (RFC 8452): authenticated encryption with associated data that resists the misuse of a nonce, under an AES key of 128 or 256 bits and a 96-bit nonce.
- `crypto/aeskw`: AES key wrap (RFC 3394) and AES key wrap with padding (RFC 5649): a key, or any short secret, encrypted and authenticated under a key-encryption key, deterministically, with no nonce.
- `crypto/argon2`: Argon2 (RFC 9106), version 1.3: the memory-hard function for hashing passwords and deriving keys from them, in its three kinds: Argon2id, Argon2i and Argon2d.
- `crypto/bcrypt`: bcrypt: the password hash of OpenBSD, in its `$2b$` form, for the user tables that already hold it.
- `crypto/blake2`: BLAKE2 (RFC 7693): the hashes BLAKE2b, with a digest of up to 64 bytes, and BLAKE2s, of up to 32, each with a keyed mode, a salt and a personalisation.
- `crypto/blake3`: BLAKE3: a cryptographic hash with a 32-byte digest by default, an output of any length, a keyed mode and a key derivation mode.
- `crypto/chacha20`: ChaCha20 (RFC 8439): a stream cipher under a 256-bit key and a 96-bit nonce, and HChaCha20 with the 192-bit nonce of XChaCha20.
- `crypto/chacha20poly1305`: ChaCha20-Poly1305 (RFC 8439) and XChaCha20-Poly1305: authenticated encryption with associated data under a 256-bit key.
- `crypto/curve25519`: The arithmetic of curve25519: the field of integers modulo 2^255 - 19, the Montgomery ladder of RFC 7748, the points of the twisted Edwards curve of RFC 8032, and the scalars modulo the order of its base point.
- `crypto/ecdh`: Elliptic-curve Diffie-Hellman on the NIST curves P-256, P-384 and P-521, through the system's libcrypto: two parties each make a key, exchange public keys and compute the same secret.
- `crypto/ecdsa`: ECDSA signatures on the NIST curves P-256, P-384 and P-521, through the system's libcrypto.
- `crypto/ed25519`: Ed25519 (RFC 8032): signatures on curve25519.
- `crypto/hkdf`: HKDF (RFC 5869): keys derived from a secret that is already strong, over any hash.
- `crypto/hmac`: HMAC (RFC 2104, FIPS 198-1): a message authentication code from any hash and a secret key.
- `crypto/md5`: MD5 (RFC 1321), for the formats and protocols that still carry it: a one-shot sum and a streaming Hasher that is also an io.Writer.
- `crypto/mldsa`: ML-DSA (FIPS 204): the signature over module lattices that NIST standardised from Dilithium, at its three parameter sets, ML-DSA-44, ML-DSA-65 and ML-DSA-87.
- `crypto/mlkem`: ML-KEM (FIPS 203): the key encapsulation mechanism over module lattices that NIST standardised from Kyber, at its three parameter sets, ML-KEM-512, ML-KEM-768 and ML-KEM-1024.
- `crypto/password`: Storing and checking the passwords of users: the one package an application should call for it.
- `crypto/pbkdf2`: PBKDF2 (RFC 8018, PKCS #5): a key derived from a password by running HMAC many times, over any hash.
- `crypto/pkey`: The key handle of the system's libcrypto (OpenSSL's EVP_PKEY) and the operations on it, as `rsa`, `ecdsa`, `ecdh` and `x509` share them: the binding those packages are written over.
- `crypto/poly1305`: Poly1305 (RFC 8439 §2.5): a message authentication code with a 16-byte tag under a 32-byte key that is used for one message only.
- `crypto/rand`: Cryptographic randomness: bytes and numbers from the operating system's generator, for keys, nonces, salts, tokens and anything else an attacker must not guess.
- `crypto/rsa`: RSA signatures and encryption, through the system's libcrypto: PSS and PKCS #1 v1.5 signatures, OAEP encryption (RFC 8017).
- `crypto/scrypt`: scrypt (RFC 7914): a memory-hard function for deriving a key from a password.
- `crypto/sha1`: SHA-1 (FIPS 180-4), for the protocols that still need it: a one-shot sum and a streaming Hasher that is also an io.Writer.
- `crypto/sha256`: SHA-256 and SHA-224 (FIPS 180-4): a one-shot sum and a streaming Hasher that is also an io.Writer, so a Reader can be copied into it.
- `crypto/sha3`: SHA-3 (FIPS 202): the four fixed-length hashes SHA3-224, SHA3-256, SHA3-384 and SHA3-512, the two extendable-output functions SHAKE128 and SHAKE256, and from SP 800-185 their customisable form cSHAKE and the MAC built on it, KMAC.
- `crypto/sha512`: SHA-512 and the three hashes cut from it, SHA-384, SHA-512/256 and SHA-512/224 (FIPS 180-4): a one-shot sum and a streaming Hasher that is also an io.Writer.
- `crypto/subtle`: Operations on secrets that take the same time whatever the secrets are: comparison, selection and xor of byte strings; and the erasing of a secret from memory.
- `crypto/tls`: TLS over a net.Conn, as a binding to the system's OpenSSL: the protocol is the library's, this package is the ownership, the scheduling and the errors around it.
- `crypto/x25519`: X25519 (RFC 7748): Diffie-Hellman key agreement on curve25519.
- `crypto/x509`: X.509 certificates, through the system's libcrypto: reading one, verifying a chain, and making certificates and signing requests, enough for a private certificate authority.
- `database/sql`: A small interface to SQL databases, the same over every driver: queries with parameters, rows with typed columns, prepared statements, transactions that cannot be left open, errors as values.
- `database/sqlite`: SQLite, as a driver for `sql`: a binding to the system's libsqlite3 through the FFI.
- `dom`: The page's document, for a program built for wasi/wasm32 and run in a page (deox web, docs/js.md): elements found, made, changed and listened to, the page's address, its localStorage and its animation frames, so that a page program needs no JavaScript of its own.
- `encoding/base64`: Base64 text for bytes, the standard alphabet with padding (RFC 4648).
- `encoding/binary`: Fixed-width integers as bytes, little- and big-endian: appended to a strbuf, read from a string at an offset, read from and written to a slice of bytes.
- `encoding/csv`: CSV, comma-separated values as RFC 4180 writes them: records of fields, one record a line, read from an io.Reader and written to an io.Writer, and records as structs through the fields of a type.
- `encoding/hex`: Hexadecimal text for bytes.
- `encoding/json`: JSON: a Value tree, a parser that accepts exactly RFC 8259, and an encoder that writes object keys in sorted order so output is stable.
- `encoding/msgpack`: MessagePack (github.com/msgpack/msgpack/blob/master/spec.md): a Value for data of any shape, a decoder for bytes from anywhere, and an encoder that writes each value in its smallest form (docs/msgpack.md).
- `encoding/parquet`: Parquet, the columnar file format of Spark, pyarrow, DuckDB and Polars: reading flat files, a column at a time.
- `encoding/pem`: PEM, the textual encoding of keys and certificates (RFC 7468): bytes in base64 between a `-----BEGIN label-----` and an `-----END label-----` line.
- `encoding/protobuf`: Protocol buffers: the wire format, and a struct written as a message and read back from one, field by field, by code the compiler unrolls for each struct (docs/reflection.md), as json's typed codec is.
- `encoding/toml`: TOML 1.0.0: a Value tree, a parser that accepts exactly the specification, and an encoder whose output parses back to the same Value (docs/config-formats.md).
- `encoding/yaml`: YAML 1.2, the part configuration files are written in, read by the core schema only (docs/config-formats.md): a Value tree, a parser for text from anywhere, and an encoder whose output parses back to the same Value.
- `ffi`: C's own types under C's names, and C strings, for declarations of `extern "c"` functions (SPEC §4.1, §9).
- `fft`: The discrete Fourier transform of any length, complex and real, by mixed radix Cooley-Tukey and Bluestein's algorithm (docs/fft.md).
- `flag`: Command-line flags: declare them with a default and a help line, parse the arguments, read them by type, and print a usage text.
- `frame`: Dataframes: columnar tables of named, typed columns, in the spirit of Polars.
- `gpu`: GPU compute through Vulkan (docs/gpu.md): a device, buffers of device memory, and a dispatch of a SPIR-V module over them.
- `hash`: Hashing: FNV-1a over bytes, the runtime's own hash of any value a Map can key on, and the checksums of the compression formats, CRC-32, CRC-64 and Adler-32.
- `hash/xxhash`: xxHash: the fast 32-bit and 64-bit checksums of LZ4 and Zstandard frames.
- `io`: Reader and Writer, the two interfaces bytes move through, the error of the operating system's I/O calls, and buffering over either.
- `js`: The page's JavaScript, for a program built for wasi/wasm32 and run in a page (deox web, docs/js.md).
- `linalg`: Linear algebra over tensors of rank 2: the products gemm and gemv, a linear system by LU, and the eigenvalues of a symmetric or any square matrix, in deoxlang, or on BLAS and LAPACK in a build with -with blas (docs/numerics.md).
- `linalg/blas`: Package blas binds the BLAS and LAPACK routines std/linalg and std/tensor call in a build with -with blas (docs/numerics.md): CBLAS's gemm and gemv, and LAPACK's getrf and getrs, syev and geev, on OpenBLAS, or Accelerate on macOS.
- `linalg/sparse`: Sparse matrices and their solvers (docs/numerics.md, "Large and sparse systems"): Coo, triplets in any order, to build one; Csr, compressed rows, and Csc, compressed columns, to compute with; a sparse LU, and conjugate gradients and GMRES.
- `literal`: The shapes a type takes a literal in.
- `log`: Logging: lines with a level, a time and a prefix, to stderr through the package's functions or to any io.Writer through a Logger.
- `math`: Mathematics: the floating-point functions of the C library on f64, which follow IEEE 754 and answer NaN or an infinity instead of failing, a few integer helpers, and bit counts.
- `math/bigfloat`: Floats of any precision, correctly rounded: the precision is part of the type, Float[P], P bits of significand, and every operation gives the exact result rounded once, as MPFR does (docs/bigfloat.md).
- `math/bigint`: Integers of any size: Int, a sign and as many limbs of 64 bits as the value needs.
- `math/complex`: Complex numbers over any number type: Complex[T], a real and an imaginary part.
- `math/decimal`: Exact decimal arithmetic, for money and measurements: numbers that are what their digits say, where a float is only near.
- `math/ntheory`: Number theory: the integers modulo M as a ring, Mod[M], and what is computed over the integers: primality, primes, factoring, the Chinese remainder theorem, Jacobi symbols and square roots modulo a prime.
- `math/poly`: Polynomials in one variable over any ring: Poly[T], dense, its coefficients from the constant term up.
- `math/random`: Pseudo-random numbers: a seeded generator (xoshiro256**) that is deterministic from its seed, and entropy from the operating system to seed it when reproducibility is not wanted.
- `math/rational`: Exact rational numbers: Rational, a fraction of two bigint.Int in lowest terms.
- `math/special`: Special functions over f64: the gamma function and its relatives, the error function and its inverse, the Bessel functions of integer order, and the regularised incomplete gamma and beta functions with their inverses (docs/special.md).
- `net`: TCP and UDP sockets.
- `net/http`: HTTP/1.1 over net: a client that follows redirects and reads Content-Length, chunked and close-delimited bodies, and a server that keeps connections alive and hands each request to a Handler.
- `net/http2`: HTTP/2 (RFC 9113) with HPACK (RFC 7541): the same requests, responses and handlers as `http`, many at a time over one connection.
- `net/http3`: HTTP/3 (RFC 9114) over std/net/quic, as docs/quic.md builds it: requests and responses are net/http's, a handler serves them as net/http2's does, and the fields go in QPACK (RFC 9204), with a dynamic table each way.
- `net/https`: HTTP over TLS: the client and the server of `http` with `tls` underneath, in a package of their own so that a program that speaks plain HTTP imports `http` and links no TLS library.
- `net/quic`: QUIC version 1 (RFC 9000), as docs/quic.md builds it.
- `net/sse`: Server-sent events (text/event-stream), read from any io.Reader and written to any io.Writer: an http response's Body as it arrives, a streaming response's pieces, a string in a test.
- `net/url`: URLs: parsing into parts, assembling, percent-encoding and query strings, after RFC 3986.
- `net/websocket`: WebSocket (RFC 6455): messages in both directions over one connection that starts as an HTTP request.
- `net/wss`: WebSocket over TLS: a client for wss:// URLs, which is `websocket` with `tls` underneath, in a package of its own so that a program that serves WebSocket or dials ws:// imports `websocket` and links no TLS library.
- `ode`: Ordinary differential equations: dy/dt = f(t, y) from an initial value, by the classical RK4 with a fixed step, Dormand–Prince 5(4) with an adaptive one, and Radau IIA of order 5 for stiff systems, over f64 slices or over numbers with units (docs/numerics.md).
- `os`: The operating system: files and directories, the arguments and the environment, the standard streams, signals, and ending the process.
- `os/process`: Child processes: run one to completion with its output captured, spawn one and talk to it through its standard streams, or run a pipeline of them, wired as a shell wires `a | b > f`, where a failure in any stage is an Error.
- `os/pty`: Pseudo-terminals: a pair of ends, a master a program holds and a slave that is a terminal to whatever runs on it.
- `os/term`: The terminal a program runs in: whether there is one, its size, raw mode, a password read without echo, and the few escape sequences that colour text and move the cursor.
- `path`: Slash-separated paths, as strings; nothing here touches the file system.
- `path/winpath`: Windows paths, as strings; nothing here touches the file system, so it works the same on every system and a program on Linux can take a Windows path apart.
- `peg`: Parsing expression grammars: a grammar in a string is parsed, checked, compiled to a small instruction set in the style of LPeg's parsing machine, and run over an input with an explicit stack, so neither a deep grammar nor a deep input can overflow the task's stack (docs/parsers.md).
- `plot`: Package plot draws line, scatter, bar and histogram charts and writes them as SVG (docs/plotting.md).
- `prelude`: The prelude is imported into every package without a name.
- `regex`: Regular expressions: a pattern is parsed into a tree, compiled to a small instruction set, and run by a Pike VM, so every thread of the non-deterministic machine advances in lock step over the input and the time is linear in the text times the pattern, with leftmost-first matching and capture groups as in Perl (SPEC §8).
- `runtime`: A window on the runtime: its memory management, for tests and for programs that want reference cycles collected at a moment they choose, and its profiler and task dump, for a program that wants to look at itself while it runs (SPEC §10).
- `runtime/sim`: What a test sees of the simulator (docs/simulation.md): the network that deox test -sched runs it against, its hosts and its faults.
- `slices`: Whole-slice operations on elements that are plain bytes (`trivial`: numbers, bools, and structs and arrays of them), done as one memory operation instead of a loop of checked stores.
- `strings`: Strings as bytes and as UTF-8 text: searching, splitting and joining, trimming, case, parsing numbers, and runes.
- `sync`: Shared state between tasks: a lock around a value, an atomic integer, a wait group, and a Once.
- `task`: Task scopes: tasks that end before the block that started them (docs/scopes.md).
- `tensor`: Dense n-dimensional arrays of numbers: Tensor[T], with the element type in the type and the shape a value.
- `tensor/device`: Tensors on a GPU (docs/tensors.md, "On a device"): a device.Tensor[T] is a shape and a gpu.Buffer[T] on one device, row-major and contiguous as a tensor.Tensor[T] is on the host.
- `tensor/grad`: Reverse-mode gradients over std/tensor, on a tape (docs/tensors.md, "Gradients").
- `time`: Clocks, durations, sleeping, timers that deliver on channels, calendar dates with their RFC 3339 text, and days with no time of day (day.dx).
- `time/business`: Business-day calendars: which days of the week are not business days, which holidays a market or a country closes on, and the range of days those holidays are known for; and the arithmetic of business days over them.
- `time/daycount`: Day count conventions: the fraction of a year between two days that interest accrues for, as ISDA's 2006 definitions (§4.16) fix it.
- `unicode`: Unicode character classes and case mappings, for every code point.
- `units`: What a program says of its units (docs/units.md).
- `units/si`: The International System of Units (docs/units.md): the seven base units, the derived units with names of their own, and the scales and units outside the system that programs use most.
- `volatile`: Volatile access through a raw pointer: the reads and writes of a device register, of memory another agent changes behind the program's back (a DMA buffer, a page shared with another process, /dev/mem), which the compiler must neither merge, remove nor reorder against each other (docs/freestanding.md).
- `web`: What a WebAssembly program has of the web page that runs it (`deox web`, runtime/deox_host.js): the page's fetch.
<!-- end generated: packages -->

Implementation status: the library is small and written in deoxlang
where it can be, with `@builtin` bodies in the C runtime where it must
be. `@builtin` is the standard library's alone: a package outside std
that writes it is refused, since the runtime would otherwise be reached
past the std package that wraps it and without `unsafe`. What is in: `prelude` (Option, Result, Error, List with
binary_search, insert_sorted and dedup, first, last, index_of, reverse,
extend and truncate, Map with keys, values, clear, and update and
upsert, which change a stored value in place, Set, Deque, Heap,
OrderedMap (an AVL tree over index-linked nodes: insert, get, remove,
update, upsert, first, last, each and each_range in key order), strbuf
(push, push_byte, push_rune and push_bytes; copy_within, which appends
bytes read from the builder itself and repeats them when the range
passes the end, the match copy of an LZ77 decoder; push_repeat,
truncate, reserve, remove_front, substring, as_bytes, a borrowed view
that keeps the builder from growing while it lives; into_string hands
the builder's memory to the string and copies nothing),
the Iterator interface with range, into_iter and the adapters map,
filter, take, enumerate, zip, fold, count, collect, any and all, print,
eprint, assert, panic; a for loop also walks a map's pairs and a set's
members). The order in which a Map or a Set is walked, by a for loop,
`keys` or `values`, is unspecified and differs from one run of a
program to the next, deliberately, as in Go: code that needs an order
sorts the keys, or uses OrderedMap. The cause is that the tables' hash
is keyed: its key is drawn from the system's entropy when the process
starts, so that someone who chooses the keys of a table (the names in
a JSON object, a request's headers, numbers in a file) cannot choose
them to fall in one run of slots, which with an unkeyed hash made
20 000 inserts cost 3 seconds where they cost 10 ms. The key comes
from the source `rand` has, and a process that cannot have it ends
with the reason, as `rand` does, rather than run on a key that can be
guessed; `DEOX_HASH_SEED`, a number, fixes the key and asks the
system for nothing. A key of one
word, an integer, a bool, a rune, is hashed by two folded
multiplications with secret words; a string by SipHash-1-3; any
other key, a tuple, a struct, an enum, by SipHash-1-3 over its
scalars and length-prefixed strings in turn. A float is hashed by a
canonical form of its bits, since keys that compare equal must hash
alike: `0.0` and `-0.0` are one key, alone or inside a tuple or a
struct. A NaN equals nothing, itself included, so a NaN key is never
found again: `insert` adds an entry each time, `get` and `contains`
miss, and only a walk of the map reaches it, as in Go. `DEOX_HASH_SEED=n`
fixes the key, for a run that must repeat exactly; a test that passes
only with it set is wrong. `regex` (compile, is_match, find, find_from, find_all,
replace, replace_with and split over a Pike VM with capture groups;
nesting is limited to max_nesting and matching does not recurse, so
no pattern overflows the stack);
`peg` (compile, a parsing expression grammar in a string checked for
undefined and duplicate rules, left recursion, repetitions of what
matches nothing and labels given twice, each refusal naming the fix,
and compiled to a parsing machine; Grammar.parse, which must consume
the whole input and runs with an explicit stack, max_depth calls deep
and max_steps long, into a flat Tree of rule nodes and labelled
children, or a ParseError at the farthest byte reached with what was
expected there; decode[T] and from_node[T], a struct from a node, each
field from the children labelled with its peg tag or its name, a
string as the one child's text, a bool as whether there is one, an
Option or a List of them, or a type with a Decode function;
from_choice[T], an enum from a node, the variant named by the label of
its first child that names one, a named payload field from that
child's labelled children and an unnamed one from the child itself;
an Error.Mismatch with the path from the node, "rest[1].op", when a
child is missing or given more times than the field takes; must, a
grammar compiled or a panic with compile's message, so that
`const g = peg.must(text)` is a grammar in static data whose mistake
is a build error; check[T] and check_choice[T], which panic when a
field of T reads a label the rule does not give, or takes it a number
of times the rule does not, or a variant has no alternative labelled
with its name, so that `const _ = peg.check[T](g, "Rule")` holds the
types to the grammar at build time; `%prec(Operand; ops; ops...)`, binary
operators by precedence, loosest level first, a level associating
right when it starts with `right`, each operator a node of the rule
with children labelled left, op and right, and the operand's own
children when no operator applies, refused when the operand or an
operator can match nothing, when an operator follows one that starts
it in its level or is given twice; from_binary[E], an operator's node
as its left operand, the operator's text and its right operand;
docs/parsers.md);
`io` (Error, the Reader
and Writer interfaces, BufReader with read_line, read_until, which
stops at a length, and read_all, BufWriter that flushes when dropped,
copy and copy_n; ReaderAt and Seeker for sources read at an offset,
StringReader and SectionReader, which are such sources over a string
and over a window of another, and the adapters limit, tee,
multi_reader and discard_writer); `os`
(files, streaming reads, the standard streams, stdin_lines; a File
opened by open_with as OpenOptions says, create_new included, with
seek and tell, read_at and write_at that leave the position alone,
truncate, sync and datasync, stat and size of the open file, and
advisory locks, lock, try_lock, their shared forms and unlock, where
lock waits by sleeping the task; the file
system: stat, is_dir, is_file, list_dir, walk, mkdir_all, remove_all,
rename, copy_file, read_lines, write_lines, glob and glob_match, cwd,
temp_dir; what an archiver restores: chmod, set_modified, truncate,
hard_link, and symbolic links through symlink, read_link, lstat and
is_link, which walk and remove_all list and remove but never follow;
stat also reports uid, gid, nlink, inode, device, the access and
change times, the block size and the storage taken; chown and lchown,
mkfifo, read_dir, whose entries carry their kind without a stat each,
create_temp and mkdir_temp, sync_dir, and write_file_atomic, which
writes beside the path, syncs, renames over it and syncs the
directory, so that the file is at every moment and after a crash
either what it was or all of the new data;
args, env, exit, pid, and signals through notify); `path`
(join, base, dir, ext, clean, split, rel, of slash-separated paths on
every system); `winpath` (the same and volume, is_abs, a join of any number of elements,
to_slash and from_slash for Windows paths, with drives, `\\host\share`
and both separators, by the rules of Go's path/filepath, on any
system); `flag` (a flag set with
bool, int, float, string and duration flags, long and short names,
`--name=value`, `--` and the positional rest, parse_or_exit and a
usage text); `strings` (search,
split, join, trim, case, parse_int in any base, parse_float, and
parse_f16, parse_bf16 and parse_f32, each the text rounded once into
its type, runes:
decoding, counting, classes and case maps, lines, count, split_n,
padding, reverse, and bytes to and from strings; case and classes
answer for ASCII on the spot, sixteen bytes at a time for a string,
and ask `unicode` about the rest); `unicode` (for every code point:
upper, lower, title and simple_fold of a rune, the classes is_letter,
is_upper, is_lower, is_digit, is_number, is_space, is_punct,
is_symbol and is_control, to_upper, to_lower and to_title of a
string, and equal_fold; normalize to NFC, NFD, NFKC and NFKD, run
by run so that memory follows the longest run and not the text,
is_normalized by the quick-check properties, equivalent, and a
Normalizer for text that arrives in pieces; graphemes,
next_grapheme and grapheme_count over extended grapheme clusters,
emoji sequences and flags included; width and rune_width in the
columns of a terminal; fold, fold_string, caseless_equal and
canonical_caseless_equal by simple and full case folding; category,
is_mark, is_assigned, script and in_script. Word and sentence
boundaries are not there, nor collation, which needs the data of
CLDR. Its tables are generated by `internal/unicodegen` from Go's
`unicode` package and from the Unicode Character Database of the
same version, and state that version; the official conformance
files run against them);
`math` (libm, nan and inf tests, integer min, max, abs, clamp, gcd,
lcm and ipow, popcount and the zero counts); `time` (Duration with
constructors, parse_duration and a readable format, sleep, sleep_or
(a sleep a channel can end), since, after, timer (an after that can be
stopped), tick, and Date: Unix time to and from a calendar date in UTC or
the local zone, weekday, yearday, arithmetic, RFC 3339 formatting and
parsing; and Zone, a named zone of the IANA database read from the
system's TZif files by load_zone, or made by posix_zone, fixed_zone
and utc_zone: offset_at, abbrev_at and is_dst_at an instant, in_zone
to show one, format_zone to print it with the zone's abbreviation, and
zoned and resolve to go from a wall clock back to an instant, with the
gap and the overlap of a clock change told apart; and Day, a calendar
day with no time and no zone (docs/business-days.md), a count of days
since 1970-01-01, equal, ordered and hashed by it: day, which refuses a
day that does not exist, its fields, add_days, days_since, add_months
and add_years, which clamp to the end of a shorter month, ISO 8601's
2026-11-28 by format and parse_day, and at and Date.to_day between a
day and an instant); `time/business` (Calendar, a business-day
calendar made from data, with no holiday data of its own: parse reads
a text of a name, a weekend and the range the holidays are known for,
then a holiday a line; calendar makes the same from values and
weekends a calendar of a weekend alone, which covers every day;
is_business, is_holiday and holidays answer about a day, and every
question about a day outside the range is OutOfRange, an error
rather than a guess; join is closed when either calendar is, over the
days both cover; adjust moves a day by a Roll, Unadjusted, Following,
ModifiedFollowing, Preceding or ModifiedPreceding, add_business_days
is the nth business day after a day, the day itself not counted, and
business_days_between counts as NumPy's busday_count, the first day
counted and the last not; easter, nth_weekday, last_weekday and
observed, with an Observance, are the rules a program writes its
calendar files from); `time/daycount` (the day count conventions
of ISDA 2006 §4.16, a Convention, ACT/360, ACT/365 (Fixed), ACT/ACT
(ISDA) and the three 30/360, and act_act_icma, whose year fraction is a
Fraction, an exact numerator and denominator in lowest terms, with of
to multiply a Decimal by it and round once; 30E/360 (ISDA) needs the
maturity, and its fraction without one is NeedsMaturity, an error); `net` (TCP and UDP, with a stop channel on a listener or connection
that wakes a blocked accept, read or write; an address is `host:port`
with an IPv6 address in brackets, `[::1]:8080`, read and printed that
way, and split_host_port and join_host_port for its parts);
`process` (run, start, Child, run_timeout, run_ctx, run_until; a
Command's three streams, each a Stream: a pipe, this program's own, the
null device, a file read, written or appended to, or for standard error
standard output; a Pipeline of commands, each one's standard output the
next one's input, run with run, output, lines, status or capture, that
fails as under pipefail with the first stage that failed, a stage
before the last that SIGPIPE ended not counted, as an Error: NotFound,
Io, or Exit with the status and the last 4 KiB of the stage's standard
error, which is copied to the program's own as it arrives; an argument
holding a NUL is refused; a stage that cannot open a file of its
streams is Io, naming the file; a Pipeline is written as a command
literal, cmd"a {x} | b > {f}", §5.4; docs/commands.md);
`context` (a tree of cancellation: background, with_cancel,
with_deadline, with_timeout, done as a select arm, cancel, err,
remaining; a context copies and crosses tasks; one with a deadline that
is done before it holds nothing until it); `url` (parse into scheme,
user, host, port, path, query and fragment, to_string, host_port,
request_uri, query pairs, relative resolution, percent and query
escaping); `http` (HTTP/1.1 over net with string bodies: Headers,
Request, Response, a client with get, post, head and send that follows
redirects and reads Content-Length, chunked and close-delimited
bodies, and a server that keeps connections alive and hands each
request to a Handler, or to a function through serve_fn, one task per
connection; both ends read under Limits on line length, header count
and body size, the client gives up after its timeout and the server
after its header, body and write timeouts, with 431, 414, 413 and 408
for answers; a message that can be read two ways is refused, as is
one to send that holds a line break, and a redirect to another origin
goes without the request's credentials; `read_response_head` stops at
the end of the headers and gives the body as a `Body`, an `io.Reader`
that reads it as it arrives, framed as the headers say and refused as
a whole body is, in constant memory and without `max_body`;
`Client.open`, with `open_ctx` and `open_until`, is `send` that
returns an `Incoming` at the end of the last head, its timeout
covering the connections, the redirects and the head and not the
body, whose waits end with the caller's stop or context, and whose
drop ends the call; given no stop, `open` and `send` take the task
scope's, `task.done()`, so a scope's deadline or a sibling's error
ends them and a read of the body; `streaming` is a Response whose body a `Producer`
makes after the head, a piece at a time, each piece one chunk asked
for only once the one before is written, under its own write timeout,
unframed to HTTP/1.0 and cut short when the producer fails or the
server stops, and answered with 500 over HTTP/2;
`streaming_trailed` takes a `Trailing`, a producer that gives the
trailers to send after the body once it has ended; a
Response's trailers are read after a chunked body, a `Body`'s by its
`trailers`, and sent after one when a handler sets them, except to
HTTP/1.0); `sync` (Mutex, AtomicInt, WaitGroup, and Once: a function run once
however many tasks ask; AtomicInt is built on `atomic`);
`task` (task scopes, §6.1: Scope bound by `with`, start, wait, a
Handle's take, within and within_context, and check, cancelled, done and context for the task that asks);
`atomic` (load, store, swap, compare_swap and fetch_add on an integer
through a raw pointer, and fence, each with a memory order written at
the call, §2.7) and `volatile` (read and write of a number through a
raw pointer, as one access the compiler keeps), both in `unsafe` and
both built for every target, `none` included; `js` (what a page's
JavaScript functions, §9, name beyond numbers, strings and byte
slices: `js.Error`, what one threw, by `String(e)`; and, built for
`wasi`, `js.Value`, any JavaScript value held in a slot of the host's,
released by its drop, with `global()`, `get`, `set`, `index`, `call`,
`new`, `kind` and the `as_` conversions, and `js.Promise[T]`, whose
`wait` parks the calling task alone until the promise settles;
`js.promise(f)`, a promise that f, run as a task, settles; `js.func(f)`,
a JavaScript function of a closure; and `js.events`, the events of an
`EventTarget` a for loop receives); `dom` (a page's document over
`js`: elements found, made, changed and listened to, the page's
address, its localStorage and its animation frames);
`random` (a seeded generator: integers, floats, gaussian, bytes,
shuffle and pick, not for secrets; and `uuid()` and `entropy_bytes(n)`,
which take no generator and every byte from the system's); `rand`
(bytes and unbiased numbers from the operating system's generator,
for secrets);
`hash` (FNV-1a as it is defined, the keyed hash of any Map key, which
like the Map's differs between runs, CRC-32 and Adler-32, and the
`Hash` interface of the cryptographic ones); `sha256`, `sha512`,
`sha3`, `sha1` and `md5` (a one-shot sum, a streaming Hasher that is
an io.Writer, hex digests); `hmac` (over any of them, with a streaming
Mac and a comparison in constant time); `hkdf` and `pbkdf2`; `subtle`;
`password` (stored passwords: hash, verify, needs_rehash) over
`argon2`, `scrypt` and `bcrypt`; `blake2` (BLAKE2b and BLAKE2s);
`blake3` (the same shape as `sha256`, with a keyed mode
that is a MAC, key derivation from a context and key material, and an
output of any length read as a stream; the portable scalar algorithm
in deoxlang, one thread and no SIMD); `chacha20poly1305` and `aesgcm`
(authenticated encryption, `seal` and `open` with the errors and the
run-time choice of `aead`; in deoxlang and in constant time, over
`chacha20`, `poly1305` and a bitsliced `aes` that also has CTR and CBC); `log` (levels, a prefix, a time stamp, to stderr or a
Logger over any Writer); `hex`, `base64`, `binary` (fixed-width
integers in either byte order, appended to a strbuf, read from a string
or read from and written to a `[]u8`: one unaligned load or store and
one bounds check each), `bytes` (a `[]u8` to and from a string, equal,
index_of, and common_prefix, the match length of two byte ranges
compared eight bytes at a time and never read past either end;
`strings.common_prefix` is the same on strings) and `slices` (fill and
copy over elements that are plain bytes, as one memory operation);
`json` (a Value tree, an encoder, and a parser for untrusted text: it
does not recurse, refuses nesting past max_depth, numbers no f64
holds, invalid UTF-8 and lone surrogates, and returns an error for
anything that is not RFC 8259); `csv` (RFC 4180 records read from an
io.Reader and written to an io.Writer, strict by default with every
error naming its line and column, the bytes of a quoted field kept as
they are so that every record written reads back as itself, and
records as structs through `fields[T]`, a column by its csv tag or its
field's name); `msgpack` (MessagePack: a Value with one Int whatever
the width written, floats that keep theirs, a str kept as its bytes,
extensions and the timestamp, a decoder for untrusted bytes that does
not recurse, refuses nesting past max_depth and checks every length
against the bytes left before allocating, and an encoder that writes
each value in its smallest form); `toml` (all of TOML 1.0.0: a Value whose tables keep
the document's order, a Datetime of TOML's four kinds, a parser for
untrusted text that refuses everything the specification calls
invalid with an error naming its line and column, an encoder whose
output parses back to the same Value, and structs through `fields[T]`,
a key by its toml tag or its field's name, a nested struct as a
`[table]` and a List of them as `[[tables]]`); `yaml` (the part of
YAML 1.2 that configuration files use, read by the core schema only,
so that yes and on are strings: block and flow collections, every
scalar style, documents, and anchors whose aliases are copies within a
budget the text's size sets; any other tag, %TAG, an explicit, complex
or empty key and a duplicate key refused with an error naming its line
and column; an encoder whose plain scalars a 1.1 reader reads the same,
and structs through `fields[T]`, a key by its yaml tag); `frame` (dataframes: tables of named columns typed I64,
F64, Bool, Str, Dec of one scale and Time, with nulls, made from a
slice of structs and read back as them through `fields[T]`, the
struct checked against the frame before the first row with every
field that does not fit listed; projections and views that share the
columns' buffers by count, `concat`, and `format` in Polars's layout;
a column's values lent as a slice borrowed from it; expressions, values
built from `col` and literals with `+ - * /` and methods, checked
against the frame's types before any row is computed, the operands of
one type but for an integer in a decimal's place, integer overflow and
division by zero errors and not traps, decimals exact unless a scale
and a rounding are named, a null in an operand a null in the result;
`filter`, `with_column` and `project`, the arithmetic and comparisons
of I64 and F64 four lanes at a time; a stable `sort` by several
columns, nulls last unless told; `group_by` and `agg`, the groups in
the order of their first row whatever the hash, with `count`, `sum`,
`min`, `max`, `mean`, `mean_dec`, `first`, `last` and `n_unique`,
nulls skipped; `join` on key columns, `Inner`, `Left`, `Semi` or
`Anti`, the rows in this frame's order and a null key matching
nothing; `read_csv` with a schema, `read_csv_infer`, which reads a
number with a point as a decimal and never a float, and `to_csv` and
`write_csv`, floats written to read back to the last bit;
`read_parquet`, `to_parquet` and `write_parquet`); `parquet` (flat
Parquet files written, PLAIN and a dictionary for strings, under no
codec, SNAPPY or ZSTD, and read from an
io.ReaderAt a column at a time, every type and logical type, PLAIN and
dictionary values in data pages v1 and v2, under no codec, SNAPPY,
GZIP, ZSTD or LZ4, the footer read by a bounded Thrift reader and
every offset checked against the file); `protobuf` (protocol buffers: a wire Writer and Reader a
field at a time, and a struct as a message through `fields[T]`, each
field numbered by its proto tag, `@tag("proto", "3,zigzag")`, with
`zigzag`, `fixed` and `unpacked` saying what the type does not; a
nested message, a proto enum (a named `i32`) and the element of an
`Option`, a `List` or a `Map` are types that say so through the
`Message` and `Enum` interfaces. Encoding writes fields in number
order whatever the declaration's, leaves out proto3's zero values but
writes an `Option` that is `Some`, packs lists of numbers and writes a
map's entries by key, so one value has one encoding, the one protoc
writes; decoding keeps the last of a scalar seen twice, merges a
message seen twice, takes a list packed and unpacked, skips unknown
fields and those of the wrong wire type, checks every length before
taking it, refuses a string that is not UTF-8 and nesting past
max_depth, and `decode_limited` a message past a size. A tag that is
wrong (no number, one out of range or taken twice, a mode the type
cannot have) panics, naming the field, the first time its struct is
encoded or decoded; docs/grpc.md is the design); `flate` (DEFLATE in the language itself: inflate with an output
limit, 1 GiB by default, and every malformed stream an error value;
deflate at levels 0 to 9 with hash chains over a 32 KiB window and a
Huffman code per block; an Inflater and a Deflater fed in pieces, the
Deflater reset between streams so that its tables are made once),
`gzip` (compress and decompress, header fields, several members, a
Reader and a Writer over io's interfaces) and `zlib` (compress and
decompress); the other formats, written in the language as well and
each treating its input as hostile, with every malformed file an error
value that names the byte at fault and a cap on what a decoder may
produce or hold: `zstd` (Zstandard: every valid frame decoded,
dictionaries included, under a window cap of 128 MiB; compression at
levels 1 to 9, about the reference's 1 to 3; a Reader and a Writer),
`lz4` (the block format and the frame format with all its options,
both ways, a Reader and a Writer), `snappy` (the block format Parquet
stores, both ways, the stated length capped before anything is
allocated), `xz` (decompression of .xz with its
checks, index and filters, and of .lzma, under a dictionary cap; a
Reader), `bzip2` (decompression, several streams, a Reader) and
`xxhash` (XXH32 and XXH64, the checksums of the first two; CRC-64 is
in `hash`); the archives: `tar` (a Reader and a Writer over io's
interfaces for v7, ustar, PAX and the GNU extensions, sparse members
read as their content; `extract`, which writes below a directory and
nowhere else, with caps on members and bytes and a report of what it
refused, and which restores owners and replaces files by rename only
when asked; `create`, which archives a tree in name order with fixed
times and owners, or each file's own, and a file that has several
names once with hard links for the rest), `zip` (read through an
io.ReaderAt, a file opened by path or a string, so that an archive is
never in memory whole, with ZIP64, data descriptors, Unix modes and
owners, overlapping members refused; written as a stream; the same
`extract`) and `archive` (which format a file is,
from its first bytes, and the rules `extract` applies to a member's
name); `runtime` (collect_cycles, live_boxes, with_stack and
with_stack_get, which run a closure on a larger stack, §6.1,
stack_remaining, the bytes of stack a recursion still has, and
start_cpu_profile, stop_cpu_profile, write_heap_profile and dump_tasks,
§10); `runtime/sim` (what a test sees of the simulator, §6.2:
network, with the latency of its deliveries, its faults and its
partitions, the task's host, the disk's faults, and buggify); `ffi`;
`tls` (a binding to the system's OpenSSL: a Config, whose groups name
the key exchanges to offer, X25519MLKEM768 among them from OpenSSL
3.5, a Context made from it once, client, server, dial, dial_ctx and
listen, and a Conn that is an io.Reader and an io.Writer with close,
peer_certificate, version, cipher, group, alpn and key_update); `https` (http's client and
server over tls, with the same limits, timeouts and strictness: get,
post, a Client that follows redirects between the two schemes, a
Server, serve and listen_and_serve; both ends speak HTTP/2 when ALPN
agrees on it, the server with the same Handler and the client over
one connection per origin, and HTTP/1.1 otherwise; `Client.open`, with
`open_ctx` and `open_until`, returns an `https.Incoming` at the end of
the last head, as http's does, whose `Body` is read as it arrives over
either, and a handler's streaming response streams over either;
`serve_all` and `listen_and_serve_all` answer HTTP/3 too, over QUIC on
the same port, and say so in Alt-Svc, and the client sends its
requests to an origin that advertised HTTP/3 over it, back to TCP when
the QUIC handshake does not finish within `http3_timeout`); `http2` (RFC 9113
with HPACK: what https speaks, a cleartext server for clients that
start with it, and a ClientConn that many tasks send requests over;
header blocks, streams, resets, control frames and windows are
bounded, server push is refused, and a response's trailers go in a
last header block after its body; `ClientConn.open` gives a
response's body as a `Body` read as it arrives, its stream's window
given back as it is read and not held to `max_body`, and a
streaming response goes out a piece at a time, each made once the
one before is within the window; a request made by
`http.streaming_request` goes out the same way, and the response's
head may come back before it has ended; `serve_streams` hands each
request to a `StreamHandler` at its head, with its body as a `Body`
read as it arrives under the stream's window, so that a message can
be answered while the next is on its way); `quic` (RFC 9000's wire
format, RFC 9001's packet protection and its TLS 1.3 handshake, and
the connection so far, docs/quic.md:
variable-length integers, packet headers up to the packet number,
every frame and the transport parameters, each encoded and parsed, a
malformed one refused with the code a connection closes with; the
keys of a TLS 1.3 secret and the Initial ones, payloads sealed under
AES-GCM or ChaCha20-Poly1305 and headers masked, packet numbers
shortened and recovered, the Retry integrity tag and key update, a
packet that does not open dropped; a TLS 1.3 handshake in deoxlang
without records, fed and polled by encryption level, on x25519 or
P-256 and a server's RSA, ECDSA or Ed25519 certificate verified by
`x509`, carrying ALPN and the transport parameters, a peer's mistake
refused with CRYPTO_ERROR and its alert; and the connection as a
machine without I/O, internal until step 6's dial and listen: the
handshake over CRYPTO frames, the packet number spaces and their ACKs,
streams with their states and flow control, connection IDs, closing,
draining, the idle timeout, stateless reset and key update, and limits
on what a peer may make it hold, each refused with its code; RFC 9002's
loss detection, probe timeout and NewReno with pacing; `dial`,
`listen`, `Conn` and `Stream` over UDP, a task for each socket and
each connection, Retry under load, and streams as io.Reader and
io.Writer that a drop resets; and under the simulator, between two
hosts with datagrams lost and a partition healed, for a hundred seeds);
`http3` (RFC 9114 over `quic`, with QPACK, RFC 9204, and its dynamic
table each way, whose encoder never makes the peer wait: `serve` with `net/http`'s handlers, a request a stream
in a task of its own, and a client connection that many tasks send
over; the control and QPACK streams held to their rules, a malformed
request reset with H3_MESSAGE_ERROR, and what breaks the protocol
closing the connection with its code); `websocket` (RFC 6455 over a
connection an http handler takes over, or one dialed: accept and
upgrade with an Origin check and subprotocols, dial, a Conn that
reads messages while any number of tasks write through its Sender,
pings answered, the closing handshake, limits on message and frame
size, permessage-deflate), `wss` (its dial over tls) and `sse`
(server-sent events after the WHATWG standard, read from any Reader
under limits on a line and an event, with the last id and retry kept,
and written to any Writer, a line break that would make two fields of
one refused).
`bigint` is integers of any size: an `Int` is a sign and limbs of 64
bits, a value that every operation returns anew, made from any integer
type, from text in any base from 2 to 36 and from bytes of either
order, and converted back with an error when it does not fit. Its
arithmetic methods are named `add`, `sub`, `mul`, `div`, `rem` and
`neg`; division is spelled in its four conventions (`div` and `rem`
truncate as the built-in integers do, `div_floor` and `mod_floor`,
`div_euclid` and `rem_euclid`, `div_ceil`), and dividing by zero
panics as it does there, with `checked_div_rem` for a None instead.
`pow`, `mod_pow`, `mod_inv`, `gcd`, `lcm`, `ext_gcd`, `sqrt`,
`nth_root`, shifts, and the bit operations with a negative number in
two's complement; `compare`, `equals`, `hash` and `format`, so `==`,
`<`, a Map key and an f-string work; `is_prime`, exact below 2^64 and
Miller-Rabin with random bases above; random numbers below a bound
from `rand`. Multiplication is schoolbook, then Karatsuba from forty
limbs; division is Knuth's algorithm D; a power modulo an odd number
is Montgomery's. None of it is constant time, and the package says
so: arithmetic on secrets stays with `curve25519` and libcrypto.
Its tests draw the operands a Python script drew and compare
checksums of every result (`scripts/bigint_vectors.py`), and a Go
test asks a running `python3` and `math/big`.
`decimal` is exact decimal arithmetic for money and measurements: a
`Decimal` is a coefficient of up to 38 digits in 128 bits, a sign and
a scale from 0 to 38, the DECIMAL(38, s) of SQL; a plain value that
copies like an integer and allocates nothing while intermediate
results fit 128 bits (past that it borrows `bigint`). It has no
exponent beyond the scale, no infinity and no NaN. Nothing rounds
unless the program says how: `add`, `sub` and `mul` are exact, at the
larger scale and at the sum of the scales, and a result that needs
more than 38 digits is `Error.Overflow`, a value, never a panic and
never a rounded number; `div`, `mul_round`, `round` and `quantize`
take the scale and a `Rounding` (HalfEven, HalfUp, Down, Up, Ceiling,
Floor); `div_rem` is the whole quotient and the rest. `parse` reads
plain and scientific text exactly and `format` prints plain digits at
the scale, with a point whatever the locale; `to_scientific`,
`normalize`, `trunc`, `floor`, `ceil`, conversions to integers that
fail on a fraction, `to_f64`, and `from_f64`, which takes the
shortest digits that read back as the float and says that a float is
a lossy input. 1.50 equals 1.5 and hashes alike, and prints as it was
written. Its tests compare checksums with Python's `decimal` module
on operands both sides draw (`scripts/decimal_vectors.py`); a Go test
asks a running `python3` at random and runs the cases of the General
Decimal Arithmetic test suite that apply to a fixed scale.
`tensor` is the dense n-dimensional array, `Tensor[T: numeric]`, the
type every numerical library passes (docs/tensors.md): the element type
is in the type and the shape is a value, the elements are contiguous
and row-major in a `List[T]`, and a tensor is a value that moves, with
no views (`transpose`, `slice` and `expand` copy, `reshape` moves the
buffer, `row(i)` and `data()` borrow it, `into_list` and `from_list`
move it out and back). `+`, `-`, `*` and `/` are element by element,
their shapes broadcast by NumPy's rule (`broadcast_shape`: matched from
the last axis, each pair equal or one of them 1), and a mismatch panics
with both shapes and the axes that differ; `t * k`, `k * t` and `t / k`
scale by a `T`, and `matmul` is the product of a matrix by a matrix or
a vector, which does not broadcast. The rest is what every array
library has: `at` and `set` with an index per axis, `concat`, `stack`,
the in-place `add_from`, `sub_from` and `mul_from`, which broadcast the
right operand to the left one's shape and never grow it, and
`scale_by`, `sum_to`, which sums a tensor back to a shape that
broadcasts to its own, `sum`, `max`, `mean` and `argmax` over all
elements and `_along` an axis, with `_along_keep` forms that keep the
axis as 1, `map`, `exp`, `log`, `tanh`, `sqrt` and `softmax`
computed in `f64`, `relu`, `to[U]()`, and formatting as NumPy prints.
Its kernels are scalar, written once over `T`, but for `f32` and `f64`,
whose `matmul`, `sum`, `max` and `softmax` along the last axis are in
`Simd[f32, 8]` and `Simd[f64, 4]` lanes, with `fma`, in an order the
package fixes, so their bits are the same on every target; a large
`matmul` splits its rows across the tasks of a scope, which changes
where an element is computed and never its bits. `max` of those types
passes over a NaN, as `math.fmax` does. A tensor of `f16` or `bf16`
is storage: its `matmul`, `sum`, `max` and `softmax` along the last
axis are the `f32` kernels' of its elements widened, which is exact,
each result rounded back once, and `to[f32]()` and `to[f16]()` or
`to[bf16]()` from `f32` convert eight lanes at a time, bit for bit as
`as` does. `tensor.randn(shape, &rng)`
draws a tensor from the standard normal distribution with a
`random.Rng`.
`tensor/grad` takes gradients in reverse mode on a tape,
`grad.Tape[B]`, which owns every array: a `Var` is a node's index and
the tape's identity, a trivial value, and each operation is a method of
the tape, `g.matmul(x, w)`, that computes the value and records its
backward rule. `param` and `input` make the leaves, `mark()` and
`rewind(m)` drop the nodes after the mark and every gradient so that a
training step reuses the tape, `backward(loss)` fills the gradients of
a loss of one element, `grad(v)` and `value(v)` borrow them, and
`step_sgd(lr)` moves every parameter. The operations are closed: the
element-wise ones, `scale`, `matmul`, `add_rows`, `sum`, `mean`,
`relu`, `tanh`, `exp`, `log`, `softmax`, `cross_entropy` over class
labels, `mse`, `reshape`, `transpose` and `concat`; `custom(inputs,
forward, backward)` adds one from two closures. A `Var` of another
tape, or of a node a rewind dropped, panics saying which. The arrays
are a `grad.Backend`'s, an interface whose associated types are the
element and the array and whose methods are the operations the rules
call: `grad.host[T]()` makes a tape over `grad.Host[T]`, whose array
is `tensor.Tensor[T]`, and `grad.on(device.backend[f32](dev))` one
over `device.Tensor[f32]` on a GPU (`tensor/device`). An operation
that fails, on a device, is kept by the tape, and `backward` and
`step_sgd` return it as a `Result`. Its tapes' identities come from
`sync`, so it is not built for `os = "none"`.
`sql` is a small interface to SQL databases, the same over every
driver, in the spirit of Go's `database/sql` without a pool: a `Conn`
with `exec`, `query`, `query_row` and `prepare`, their `_named` forms
for parameters given by name and `_ctx` forms that a context stops;
`Rows` read one `Row` at a time, with typed columns by position and
by name (`int`, `float`, `text`, `blob`, `bool`, `decimal`, `time`,
`is_null`, and `opt_` forms that give None for NULL), or as a
struct by `scan[T]`, each field from the column its `sql` tag or its
name names; `exec_struct` and `query_struct`, on a `Conn`, a `Tx` and a
`Stmt`, bind each `:name` parameter of the statement from that field of
a struct, ignore the fields it does not name and refuse a parameter no
field gives, with an error of kind `Arguments`; a `Value` enum
with Null; and errors as values that carry a `Kind`, the driver's
code and the SQLSTATE. A value never becomes part of the text of a
query: it travels beside it, bound by its type, and no function takes
a query assembled from data. `transaction` runs a function inside a
transaction, committed when it returns Ok and rolled back when it
returns Err, and what the function returns in its Ok is the result of
`transaction`, whatever its type; a `Tx` that is dropped any other way, an early return or
a panic, rolls back in its destructor; `nested` does the same with a
savepoint. `migrate` applies, in order, each `migration(version,
name, text)` of a list that the table `deox_migrations` does not
record, each in its own transaction with its row, so a failure leaves
the database at the migration before it; an applied migration whose
text's SHA-256 has changed, a database at a version the list does not
have and a list out of order are errors of kind `Arguments`, before
anything is applied. There are no down migrations. `query[P, R](text)` is a `Query[P, R]`,
the text bound to the struct whose fields give its parameters and the
struct each row fills; `one` (an error of kind `NoRows` when there is
no row), `optional`, `all`, `rows` and `exec` run it on a `Db`, which
a `Conn` and a `Tx` are, and `NoParams` and `NoRow` stand for none.
`check` prepares it on a database and compares names, not types: each
parameter is given by a field of `P`, each field of `R` reads a column
the statement returns, and no two of those columns share a name, each
mismatch a line of the error with the edit that fixes it;
`check_all` runs the `checker()` of every query and reports every
failure in one error. A Conn keeps the
statements it has prepared, by their
text. A driver is a package that implements the `DriverConn` and
`DriverStmt` interfaces and returns `sql.connect` of the first;
`DriverConn.split` cuts a text into its statements by the database's
rules, which is how `migrate` runs a text of several.
`sqlite` is the driver for SQLite: a binding to the system's
libsqlite3 through the FFI, linked only into programs that import it.
`open`, `open_memory` and `open_with` an `Options` (read-only, create,
URI, in memory, busy timeout, foreign keys) return a `sql.Conn`;
`enable_wal` and `version`. Every `sqlite3` and `sqlite3_stmt` is held
by a struct whose destructor frees it, and a statement holds a counted
handle on its database, so the database is closed after its last
statement is finalized and a Rows or a Stmt that outlives its Conn
reads on rather than touch freed memory. A text of more than one
statement is refused whole; `split` cuts one at each `;` after which
`sqlite3_complete` says a statement is whole, so strings, comments and
trigger bodies keep theirs. A Decimal is stored as its exact text and
a Time as RFC 3339. A call into SQLite holds its runtime worker until
it returns; a `_ctx` call is stopped by the library's progress
handler, which asks the context as the statement runs, so that it
needs no other task to run. Not in: user-defined functions, the
backup API, a pool.
`gpu` is GPU compute through Vulkan (docs/gpu.md): a binding to the
loader, libvulkan, linked only into programs that import it, whose
declarations were written by `deox bind` and are kept in the package,
so that checking it needs no Vulkan headers. `open` takes the first
discrete GPU, then the first integrated one, then any device with a
compute queue; `open_named` the one `devices` lists by that name. A
`Device` holds the instance, the logical device and one compute queue.
A `Buffer[T]`, of a trivially copyable `T`, is `n` elements in memory
the host and the device both see, made by `upload` (a copy of a slice)
or `zeroed`, read by `read` and written by `write` (a slice of its
length), never mapped into the program; its drop frees the memory,
and it holds a counted handle on its device, which is destroyed after
its last buffer. `run_spirv(code, words, entry, groups, buffers...)`
runs a SPIR-V module over `groups` workgroups, buffer `k` bound as
storage buffer `k` of set 0, and waits on a fence, a foreign call
during which the scheduler gives the worker to other tasks (§6.2). It
takes the module as a raw pointer, so it is called in `unsafe`: nothing
checks what the module does with the buffers. A loader with no driver,
no device that computes, no device of the name asked for, a buffer of
no elements and a write of the wrong length are each an `Error` that
says so; a machine with no loader does not link the program.
`cpu` is the processor as a device, whose buffers are host memory and
which runs kernels (§6.5) but no SPIR-V module; `run(kernel, n, ...)`
dispatches a kernel, and `atomic_add` and its kin (`sub`, `min`, `max`,
`and`, `or`, `xor`, `exchange`, `load`, `store`) are what a kernel's
invocations share a `mut []u32` or `mut []i32` through, each returning
what the element held, the arithmetic wrapping. `open_flushing` is the
device `open` takes, for float kernels, accepting that it may flush
subnormals; `fast_div` and `fast_sqrt` are the hardware's division and
square root, and `div_f32`, `div_f64`, `sqrt_f32` and `sqrt_f64` the
correctly rounded ones a kernel's `/` and `math.sqrt` are on a device.
`term` is the terminal a program runs in: `is_terminal`, `size` and
`set_size`, `window_changes` (a channel fed by SIGWINCH), `make_raw`,
which returns a guard that owns the file, reads keys through it and
puts the terminal back when it is dropped, at the end of a scope, on
an early return or on a panic, `read_password`, which turns echo off
before the prompt shows, and the ANSI sequences kept small: sixteen
colours with `fg`, `bg` and `paint`, `colors`, which is false off a
terminal, under NO_COLOR and for a dumb terminal, and the cursor.
`pty` is pseudo-terminals: `open` gives a `Master` that knows the
path of its slave, and `start` runs a `process.Command` on a new one
at a given size, as the leader of a session whose controlling
terminal it is; the `Session` reads and writes the master through
the poller, so a task waiting for the child parks, resizes it
(`resize`, `match_size`), hangs up, kills and waits, and reaps the
child when it is dropped without a wait. The end of the output is an
empty read, on Linux too, where the system reports it as an error.
Both sit on one marked block of the runtime (`posix_openpt`, `fork`
and `setsid` for the child, `ioctl` for sizes, termios); a system
without POSIX terminals gets the calls with ENOSYS behind them.
The driver for PostgreSQL is not in the library: it is the module
`github.com/poolpOrg/deox-postgres`, written in the language over `net`
and `tls`, which a program requires as it does any other (§8.3). It
takes `:name` parameters as well as PostgreSQL's own `$1`, and
numbers them itself before the server sees the text, outside strings,
quoted identifiers, dollar quotes, comments and `::` casts, so that
`exec_named` and `exec_struct` work there as over SQLite; a text with
both kinds is refused.
Each package's `_test.dx` files are its tests.

A value stored in a `Map` is changed where it is. `m[k]` is a place
under the rules of a list element (§2.9): `m[k] += 1`,
`m[k].count += 1` and `m[k].items.push(x)` find the entry once and
change it there, `let v = m[k]` borrows from `m`, and a key that is
absent is a panic, `key not found`, as an index out of range is;
`get` stays the lookup that answers `None`. The key of a lookup is
borrowed. `m[k] = v` as a whole assignment is `m.insert(k, v)`: it
inserts or replaces, drops the value it replaces, and moves `k` in.
`m.update(k, f)` runs `f: fn(mut V)` on the stored value and says
whether the key was there; `m.upsert(k, init, f)` inserts `init`
first when it was not. The closure gets the value and nothing else:
the call holds the map by mut, so a closure that uses the map is
refused, which is why the table cannot grow under the value. A
counter is `if !m.update(w, fn(n) { n += 1 }) { m[w.copy()] = 1 }`,
which copies the key only the first time. There is no `add(k, delta)`:
a method cannot bound its receiver's `V` by `numeric`. Indexing is
built in for arrays, slices, lists, strings and `Map`; a type written
in the language has it through its `index` and `index_mut` methods
(§3.1), and `OrderedMap` has both: `m[k]` reads the value of a key
that is there and changes it in place (`m[k] = v`, `m[k] += 1`,
`m[k].push(x)`), and panics on a key that is not. Unlike a `Map`'s,
`m[k] = v` on an absent key does not insert; `insert(k, v)` does. Through a `ref mut` handle, `h.m[k]` reads, and
changes a number in place; anything else there goes through the
methods, which take the exclusivity flag. `values()` asks for values
that can be copied, and so do `keys()` of its keys and a `Set`'s
`items()` of its members; a `List`'s `contains` and `index_of` ask for
elements that `==` compares. The collection's own bounds promise none
of these, so each is asked at the call, of a type parameter (which
then needs the bound, `[K: copyable]` or `[T: equatable]`) as of a
concrete type. `OrderedMap` has no `keys()`, since its `K` is
only `ordered`. Zones
live in `time` and not in a package of their own because a zone and a
Date are defined in terms of each other; the database itself is the
system's, searched for in `$ZONEINFO` and the usual directories, and
is not embedded. A Date still carries only its offset: the
abbreviation is a fact of the zone and the instant, so format_zone
takes the zone. A blocking read, write, accept, dial or wait for a
datagram in `net` and `os` watches a stop channel when one is set
(`set_stop`, `Udp.set_stop`, `dial_until`, `dial_ctx`): the task parks on the descriptor and on the
channel at once, as a select does, and the call fails with
`io.Error.Cancelled` when the channel receives or closes first. An
accepted connection inherits its listener's channel, so `http.serve_ctx`
and the client's `get_ctx`, `post_ctx` and `send_ctx` end with a
context. An accept that fails for want of a file descriptor or of
memory says nothing against the listener. The raw code under
`io.Error.Other` differs between systems: the method
`is_temporary()` asks the runtime, which knows this system's numbers.
`io.Error` kept its four variants for a long time, since every
exhaustive match on it would have broken with a fifth, and paid for it:
a reader that decodes a format had only `Other(5)`, the system's "I/O
error", to say that a checksum was wrong, and kept the reason aside in
a `failure()` that nothing above it asked. It now has a fifth,
`Data(why: string)` (`io.Error.data(why)` builds one from a borrowed
string), for bytes that are not what was expected of them, and is
`@nonexhaustive`, so that this was the last time a variant could break
a match: outside `io` a match on it ends in a wildcard. The `Reader`s
of `zstd`, `xz`, `bzip2`, `lz4`, `gzip`, `tar` and `zip` return their
own error's words that way, so a `.tar.zst` cut short fails with
"tar: zstd: the data ends early, at byte 472, inside frame 1" where
it failed with "Input/output error". Each of them says where the input
ended when it ends early, `Truncated(at: ...)`: the byte of the input,
and the frame (`zstd`, `lz4`), the member (`gzip`) or the stream and
its whole blocks (`xz`, `bzip2`) it ended in; `flate` gives the byte
of the deflate stream. With a string in it an `io.Error` is no longer trivially
copyable: one that is kept while it is also returned is copied,
`e.copy()`.
`accept` passes over a connection its peer gave up before it was
accepted; `net.Listener.accept_retry` waits a temporary failure out,
pausing 5 ms and then twice as long each time up to a second
(`net.retry_pause`), and `http.Server.serve` and `https`'s do the same
and log each as a warning (`log` writes to the descriptor itself, so the line is not lost for want of one). All three still end at once on any other
error, and within a pause of a stop channel that fires.

Cryptography. The policy is that what is small, fixed and checkable
against published answers is written in the language, and what is
large and attacked through its edge cases is the system's: hashes,
MACs, key derivation, AEADs and curve25519 are deoxlang; RSA, the
NIST curves and X.509 go through the system's libcrypto, alongside
`tls`. What exists: `sha256` (with SHA-224), `sha512` (with SHA-384,
SHA-512/256 and SHA-512/224), `sha3` (SHA3-224 to 512, SHAKE128 and
SHAKE256 with an output read as a stream, cSHAKE and KMAC; its state
is `Secret[u64]` lanes, wiped where a hasher ends, and `update_secret`,
`sum_secret_into` and `read_secret` feed and read it with secrets),
`blake3`,
`blake2` (BLAKE2b and BLAKE2s of RFC 7693, with any digest length, a
key, a salt and a personalisation), and `sha1` and `md5`, which are
broken for collision resistance and kept for the protocols that name
them; `hmac` (RFC 2104), `hkdf` (RFC 5869) and `pbkdf2` (RFC 8018);
`subtle` (comparison, selection and xor in constant time, the same over
`Secret[T]` with a table lookup, and `wipe`);
`rand`. For the passwords of users there is `password`, the one
package an application calls: `password.hash(pw)` returns an Argon2id
string in the PHC format with the second recommended parameters of
RFC 9106 under a random salt, `password.verify(pw, stored)` reads the
parameters back and compares in constant time, and
`password.needs_rehash(stored, params)` says which stored strings to
replace at the next login. `verify` also reads Argon2i and Argon2d,
scrypt, bcrypt and passlib's PBKDF2 strings, parses strictly, and
refuses, before allocating, a string that asks for more memory or
time than a `Limits` value allows, since whoever can write a stored
string decides what verifying it costs. Underneath are `argon2`
(RFC 9106, the three kinds, with the lanes of a slice computed by
tasks), `scrypt` (RFC 7914) and `bcrypt` (`$2b$`, with passwords over
its 72 bytes an error and not a silent cut). A hash package exports a one-shot
`sum` and `hex_sum`, a Hasher with `update`, `write` and a `sum` that
does not end it, `digest_size` and `block_size`, and a fresh Hasher
under the name `hash` that stands for the function: the code that
works over any hash is generic in `H: hash.Hash + copyable` and takes
that value, as in `hmac.sum(sha256.hash, key, msg)`,
`hkdf.derive(sha512.hash384, ikm, salt, info, 32)` and
`pbkdf2.derive(sha256.hash, password, salt, 600000, 32)`, so the
choice of hash costs no allocation and no indirect call. A length or
a count out of range is an error value. The hashes are portable
scalar code, with no assembly and no SIMD; none branches or indexes
memory on the bytes it is given. `internal/cpu`, which only the
library imports, says which of the CPU's instructions for cryptography
the machine has (`aes`, `clmul`, `sha1`, `sha2`, `sha512`, `sha3`),
as the runtime reads them once; `DEOX_CPU`, a comma-separated list of
`-aes` and its kin or `none`, takes features away, never adds one, for
a run on the portable code on a machine that has them. No package
uses it yet (docs/hwcrypto.md). `internal/ct`, which only the
library imports and only its tests use, marks bytes and values
undefined and defined to Valgrind's Memcheck (`poison`, `unpoison`,
`undefined`, `defined`), so that a test run under it reports every
branch and address that depends on a secret (docs/assurance.md). The
marks are compiled in only with `-DDX_CT_VALGRIND`, and in that build
`declassify` and `subtle.equal` mark their answers defined; elsewhere
they are nothing. The password hashes do index memory
by the password, by design: Argon2d and Argon2id, scrypt, and bcrypt
through Blowfish's S-boxes. `subtle.wipe` overwrites an array, a
struct of numbers, a List's elements, a strbuf or, with `wipe_bytes`,
the bytes a view covers (`&key[..]`, `&block[16..32]`) with zeros through a
runtime builtin (explicit_bzero, or memset through a volatile pointer)
that no compiler may drop; the password hashes wipe their memory and
working blocks with it, `hmac` and `pbkdf2` the padded key and their
blocks, and the keyed BLAKE2 one-shots their hasher. A `string` is
immutable and may be shared, so the password or the key that arrived
as one is never wiped. `rand` is the other piece with a
builtin: getrandom(2) on Linux, with /dev/urandom for a kernel
without it, and arc4random_buf on macOS and the BSDs; when the system
gives no random bytes the program ends, and nothing weaker is ever
substituted. On Linux a request of up to 64 bytes is served from a
page of the kernel's bytes that each thread keeps, which makes
`rand.uint64()` 50 ns where the system call made it 400: a byte is
zeroed in the page as it is handed out, the page stays out of core
dumps, and the kernel empties it in a child of fork
(`MADV_WIPEONFORK`), so parent and child never draw the same bytes; a
kernel that will not promise that gets a system call per request, as
before.

Public keys follow the same policy, and it draws the line through
them. `x25519` (RFC 7748 key agreement) and `ed25519` (RFC 8032
signatures, with Ed25519ctx and Ed25519ph) are written in the
language over `curve25519`, a low-level package that holds the field
modulo 2^255 - 19 in five 51-bit limbs with 128-bit products, the
Montgomery ladder, the Edwards curve and the scalars modulo the group
order; its constants and its table of base multiples are `const`s
computed at build time by that same arithmetic (§8, docs/consteval.md),
with checks that fail the build if one is wrong, and the arithmetic is
tested against Python's integers. They are the ones to use by default: any 32 bytes
are a key, there is no parameter to choose, and nothing links. Making
a key, signing and agreeing on a secret take the same time whatever
the secrets hold: no branch and no table index depends on one, the
ladder swaps by a mask and the signing multiplication reads every
entry of a table row for each digit. Verification works on public
values and does not try to. A shared secret of all zeros, which is
what a peer's point of low order gives, is an error value.
`ed25519.verify` is strict, and says exactly how, because verifiers
that disagree are how systems that must agree fork: RFC 8032 without
the cofactor, S below the group order, canonical encodings of the key
and of R, and neither of them a point of small order, which are the
verdicts of libsodium and of dalek's `verify_strict` on the twelve
cases of ed25519-speccheck; it refuses nothing an honest signer
produces, and it refuses the keys of small order that OpenSSL and Go
take. Keys of both read and write as PKCS #8 and SubjectPublicKeyInfo
(RFC 8410), DER or PEM.

`mlkem` is ML-KEM (FIPS 203), the post-quantum key encapsulation, at
ML-KEM-512, 768 and 1024, written in the language as these are and
for the same reason (docs/postquantum.md): a key type pair for each
set over one implementation generic over the module's rank. A
decapsulation key is its 64-byte seed `d || z` (`seed()`,
`decapsulation_key768(seed)`), and reads and writes the expanded form
of FIPS 203 §7.1 too, checking the hash it holds (§7.3); a key read
that way has no seed. An encapsulation key is checked as it is read,
every coefficient below q (§7.2), and a key that fails is the error
`Modulus`, not a panic. Decapsulation of a ciphertext of the right
length always gives 32 bytes: one that was tampered with gives the
implicit rejection secret, picked by a mask; only a wrong length is an
error. Randomness is `rand`'s, and the deterministic forms that
NIST's tests need are private. The arithmetic is over `Secret[u16]`
and `Secret[u32]` (§4.6), so the checker holds it to constant time:
compression divides by q with Barrett's multiplication and a shift,
and decapsulation compares the re-encryption with
`subtle.equal_secrets` and chooses with `subtle.choose_secret`. The
shared secret and the keys' bytes leave as strings, declassified, as
`x25519`'s do. It is tested against every case of NIST's ACVP files
for the three sets, Wycheproof's, CCTV's for the modulus check and
for a comparison that stops at a zero byte, Go's `crypto/mlkem` over
ten thousand rounds, and the openssl command both ways.

`mldsa` is ML-DSA (FIPS 204), the post-quantum signature, at
ML-DSA-44, 65 and 87, in the same shape: a key type pair for each set
over one implementation generic over the matrix's dimensions. It is
pure ML-DSA, a message signed as it is in a context of up to 255
bytes, `""` for none; HashML-DSA and the external μ form are not
offered. A private key is its 32-byte seed ξ (`seed()`,
`private_key65(seed)`), and reads and writes the expanded form of FIPS
204 §7.2 too; reading it checks what the standard does not ask, that
s1 and s2 are in range and that t0 and tr are what the rest of the key
gives, and a key that fails is the error `PrivateKey`. `sign` is
hedged with 32 bytes of `rand` and `sign_deterministic` uses none; a
longer context is the error `ContextLength`. `verify65(public, msg,
sig, ctx)` and the method on a public key answer a bool, false for
anything malformed. The arithmetic is over `Secret[u32]`, with
Montgomery multiplication, so the checker holds signing to constant
time but for what FIPS 204 lets be known: how many candidates signing
tried, one declassified bit each, and which bytes key generation
rejected for s1 and s2; the challenge is sampled by masks, and a
`@ct_test` times one attempt. Decompose divides by 2γ2 with a multiplication and a shift.
The matrix is expanded from its seed where it is used and the key's
vectors live in lists, so signing with ML-DSA-87 fits a task's stack.
It is tested against every case of NIST's ACVP files but HashML-DSA's,
the external μ form's through private functions, Wycheproof's, and
the openssl command both ways.

`rsa` (PSS and PKCS #1 v1.5 signatures, OAEP encryption), `ecdsa` and
`ecdh` (P-256, P-384, P-521) and `x509` are for interoperability, and
go through the system's libcrypto by way of `pkey`, the binding they
share: an owning handle on an EVP_PKEY, and `pkey.Error`, the error
of all of them, which carries the library's own reason for every call
that fails; nothing aborts. A program that imports one of them links
`libcrypto`, as
one that imports `tls` links `libssl`; the rest of the library does
not. Only the EVP layer is used, and only calls that OpenSSL 1.1.1
and LibreSSL also export, with two marked exceptions; what OpenSSL 3
renamed is read out of the SubjectPublicKeyInfo instead, with a few
lines of DER in the language. The glue is where these packages can be
wrong, so it is strict: a hash is named and an unknown name is an
error; `rsa.generate` refuses a key below 2048 bits; a PSS verifier
holds the salt to the length asked, where the library's default takes
any; a failed OAEP decryption says nothing about why; PKCS #1 v1.5
encryption is left out; an ECDSA signature has two encodings, DER and
the fixed-width r||s of JOSE, each with its own functions and a
strict conversion between them; a public key that the library reads
but that is not DER is refused; an EC point off its curve is an error.
`pem` (RFC 7468) is written in the language and is strict inside a
block. `x509` parses a certificate into plain data, verifies a chain
against the system's roots or a pool given explicitly, for a name, a
time and a usage, with a distinct error value for an expired
certificate, one not yet valid, an unknown issuer, a name mismatch, a
bad signature and a wrong usage, and makes self-signed certificates,
signing requests and certificates signed by an authority, which is
enough for a private CA; revocation is not checked. `tls` still takes
its certificate and key as files: `cert.pem()` and the key's PEM
written to disk are the bridge.

TLS is a package, as Rust has it, and the protocol is not written
here: `tls` binds the system's OpenSSL through the FFI of §9. It lives
in the standard library and not in a module to fetch because the
library does not come to depend on OpenSSL by it: a `link` directive
reaches only the programs that import its package (§8.6), so `tls`,
`https` and `wss` are the packages that need `libssl`, and they and the
packages over `pkey` the ones that need `libcrypto`, at build time
and at run time, and a program that imports none of them, the
compiler included, builds and runs on a machine that has neither.
No headers are needed anywhere: the C functions are declared by hand.
`http` therefore does not import `tls`. It speaks `http://`, answers
an `https://` URL with an error that names the `https` package, and
exports the pieces a transport is built from: for a client,
`outgoing`, the request as it is sent, checked; `exchange_on`, one
request and response over any Reader and Writer, within the client's
limits; `redirected`, the request a redirect asks for, without its
credentials when the origin changes, and the scheme is part of the
origin; `deadline`, the client's timeout as a channel; for a server,
`keeper`, the task that keeps the deadlines of a listener's
connections, and `serve_stream`, the server's loop over one
connection, with `serve_conn` for one that a handler may take over
(`Response.take_over`, which is how `websocket` gets its connection:
as a `Raw`, bytes both ways through one task that owns the stream).
A server that has said its last word on a connection, a request
refused on its first line say, does not close at once: `hang_up` ends
its sending half (`net.Conn.close_write`, which a `Stream` has too),
reads what the peer is still sending for half a second or a megabyte at
most, and closes then. A close over bytes nobody read makes the system
reset the connection, and a reset can destroy the answer on its way.
`https` is those over a `tls.Conn`, with a redirect loop
that picks the transport by scheme, so it has http's limits, timeouts
and refusals and none of its own, and the price of HTTPS is one
import, paid only by the programs that write it. A server's deadline
closes the stop channel of the `net.Conn` under the session, which
ends a handshake that stalls as it ends a request that does.

The library never sees the socket. An `SSL` object reads and writes
two memory BIOs, and `tls.Conn` moves the bytes between them and its
`net.Conn`: when the library wants more input the task reads the
connection, which parks it on the descriptor and on the stop channel
like any other read, and what the library wants sent goes out with an
ordinary write. No call into OpenSSL can block a worker thread, the
runtime needed no new way to wait on a descriptor, and cancellation is
net's own. OpenSSL keeps its error queue per thread and a task changes
threads when it parks, so the queue is cleared before every call that
can fail and read right after it, before anything that can wait; no
error is left on it. Every `SSL_CTX`, `SSL`, `BIO` and `X509` is held
by a private struct whose destructor frees it (§2.8). A Context is
shareable and copies, since a configured `SSL_CTX` is safe to use from
many threads; a Conn is shareable and does not copy, so it can be
handed to a task but never used by two.

A client verifies the chain against the roots (the system's store, or
a file or directory the Config names) and the name against the
certificate, DNS name or IP address, and sends the name as SNI; there
is no way to get a session that skipped this short of setting
`insecure_skip_verify`. The end of a stream is the peer's
close_notify: a connection that ends without one is
`tls.Error.Truncated`, never an empty read, and `close()` sends one,
while dropping a Conn does not, so that a writer that failed half way
is not taken for one that finished. The minimum version is TLS 1.2
unless the Config says otherwise, and renegotiation is off.

Written and tested against OpenSSL 3.x (3.0.13). OpenSSL 1.1.1 has
every function used but one, `SSL_get1_peer_certificate`, which is
`SSL_get_peer_certificate` there; LibreSSL needs that same name, has
`SSL_CTX_set_options` only as a macro over `SSL_CTX_ctrl`, and may
lack `OPENSSL_sk_num` and `OPENSSL_sk_value` under those names. Each
is marked where it is declared in `std/crypto/tls/tls.dx`; a platform file
with the other spelling is what a port takes. Not in: session
resumption on the client, choosing a certificate by SNI on the server,
certificates and keys from memory rather than from PEM files,
revocation checking, and a Conn split into a reading and a writing
half for two tasks.

### 8.3 Dependencies

A dependency is a module prefix and a location. A location is a **local
directory**, relative to the manifest or absolute, which covers vendoring
and multi-module workspaces, or a **git repository** at a version. A git
location is resolved to a commit and recorded in a **lockfile** so builds
reproduce. Fetching is a tool, not the compiler: the compiler reads the
lockfile and refuses to build if something it needs is absent.

`deox get DIR` is the tool. It walks the requires of the module above
DIR and of every dependency's own manifest, resolves each git version
with one `ls-remote` (an annotated tag to the commit it names), clones
each module once at its commit into the **module cache** (`$DEOX_CACHE`,
else `$XDG_CACHE_HOME/deox`, else `~/.cache/deox`, under
`mod/<prefix>@<commit>`, without its `.git`), and writes `deox.lock`
next to the manifest: one line per git module in the whole build, direct
or not, `PREFIX URL VERSION COMMIT`. Beside it goes `deox.sum`, which
is to the manifest what `go.sum` is to `go.mod`: for each of those
modules at its commit, `PREFIX COMMIT h1:HASH` with the SHA-256 of the
fetched tree (every file by path, size and bytes) and
`PREFIX COMMIT/deox.mod h1:HASH` with that of its manifest. Both files
are meant to be committed. `deox get` checks the hashes each time it
runs, fetched or cached, and stops when a commit no longer hashes as
recorded, so an edited cache or a repository that serves something else
for the same commit is caught before the build; it also says when a tag
or a branch has moved since it was pinned. The compiler maps a git
require to the cache directory its lock line names, and stops with a
message saying to run `deox get` when the lockfile or the hash file is
missing, has no entry for the module, pins a different version than the
manifest asks for, or names a commit the cache does not hold. It does
not hash the cache on every build: `deox mod verify` does that on
demand. A module's local requires are followed the same way without
either file.

`deox mod tidy` makes the manifest say what the sources import. It
reads every `.dx` file under the module root, test files and files for
other platforms included (not a nested module, a directory whose name
starts with a dot or an underscore, or `testdata`), removes each require
that no import uses, and then runs `deox get`, which rewrites the
lockfile and the hashes to match. An import that no require provides is
an error naming the file: there is no registry and no short form, a
dependency is always written with the URL it is fetched from, so the
tool cannot add it.

`deox mod download` fetches into the module cache what `deox.lock`
pins and the cache lacks, and checks every pinned tree against
`deox.sum`. It resolves no version and writes neither file, which is
what tells it from `deox get`: it is for a machine that must build
exactly what was committed, and it builds nothing.

`deox mod vendor` copies each git dependency, as the lockfile pins
it and the cache holds it, to `vendor/PREFIX@COMMIT` at the module
root, and lists them in `vendor/deox.vendor`. A module that has that
list is built from `vendor/` and never from the cache: there is no
flag, and no fallback, so the same sources build the same way on every
machine and with no network. Each tree is hashed against `deox.sum`
before it is copied and after, and `deox mod verify` hashes
`vendor/` instead of the cache for such a module. The compiler stops,
saying to run `deox mod vendor`, when the list lacks a module the
lockfile pins or holds it at another commit; removing `vendor/` goes
back to the cache. Local requires are directories already and are not
copied. `deox mod tidy`, `deox test DIR/...` and the language
server do not read `vendor/` as the module's own sources. The command
refuses to replace a `vendor` directory it did not write.

`deox mod graph` prints the requirement graph, an edge a line: the
module that requires, the one required, and where it comes from (the
URL, the version asked for and the commit pinned, or a directory).
`deox mod why PKG` prints the shortest chain of imports from a
package of the module to the package, or to the first package of the
module, that PKG names; the module's test files count, a dependency's
do not.

**One version of a module per build.** If two dependencies want different
versions of a third, that is an error the root manifest resolves by
choosing; `deox get` and the compiler both report it, naming the two
requesters and what each asked for. Linking two versions of the same module is useful in a large
ecosystem and confusing in a small one, and under monomorphisation it also
duplicates every generic instantiation. The rule most likely to loosen
later; strict first.

**Capabilities.** The checker computes, for every function, what its
code can do to the world outside the program (docs/capabilities.md):
`fs`, naming a file or a directory; `net`, opening a connection or a
listener by address; `env`, reading the environment; `process`,
starting a process, sending a signal or installing a signal handler;
`clock`, reading the wall clock, and not the monotonic `time.now`;
`random`, reading the system's entropy; `ffi`, a C declaration, a
header import or a `link` line; `unsafe`, an `unsafe` block. Each is
granted by name, `clock` and `random` as strictly as the others. A capability is acquired by name: the standard library's
roots, listed in one table of the checker, are the functions that make
a handle from a name (`os.open`, `net.dial`, `os.env`,
`Command.start`), and using a handle once held (`File.read`,
`Conn.write`) is none. A function uses what it names, transitively: the
functions it calls or names as values, the defaults of its parameters,
the closures written in its body, the methods of a value it converts to
an interface that the interface has, and the methods that the bounds of
a generic it instantiates ask of the type arguments it chooses. A call
through an interface, a function value or a bound names nothing: the
code that made the value named what it runs. A generic body's
capabilities are its own package's wherever it is compiled. A table
entry stops the walk (`sqlite.open` is `fs`, `sqlite.open_memory`
none), and the standard library's own `unsafe` and C are never charged
to a caller. A package uses the union over its functions and its
package-level initialisers.

**Grants.** `allow PREFIX CAP...` in the root manifest grants the
packages under PREFIX the capabilities listed, `none` for none; a
dependency's own allow lines are not read. A package takes the line
with the longest prefix that matches its path, as imports resolve. A
manifest with no allow line checks nothing. Once it has one, every
package of a dependency is checked, and one that no line matches is
granted nothing; a package of the root module is checked only where a
line at or below the root's prefix matches it. A package that uses a
capability beyond its grant is an error at the first place its code
names what brings it, with the chain from there to the standard
library and the allow line that would grant it. `deox mod allow`
appends a line for each dependency that no line covers, with what its
packages use on every hosted target, tests included: the lines record
the present, and a later version that reaches for more is refused.

A grant of `ffi` or `unsafe` is a trust boundary: C and a raw pointer
can do anything, and the line says that a person read that code and
what it does. A function of a package so granted, that uses what the
line grants of the two, charges its callers in other packages the
line's other capabilities in their place, so a safe wrapper over C
granted `ffi unsafe` needs no grant from its callers, and one granted
`ffi unsafe fs` charges them `fs`. What a line does not grant of the
two is charged as any capability is.

`deox audit DIR` reports them. It checks the package in DIR for every
hosted target of §8.5, all but `none`, and prints for each module of
the build, the root first: each place where its code names a function
of another module or of the standard library, under every capability
that function uses; its `unsafe` blocks, with the function they are in
and the lines they span; its `extern "c"` declarations, `link` lines
and header imports; and its calls to its own C functions. A line found
for only some of the targets that build ends with them, an operating
system standing for all of its architectures, and the targets the
package does not build for are named at the end; one that does not
build for this machine is an error. A local dependency is shown with
its directory, a git one with the version the lockfile pins. `-json`
writes one object a line, a field for each column, for a CI job to
compare with the last release's. With allow lines, each module is shown with its
grant, the root as not checked where no line names it, the refusals
of every target that builds go to standard error, and the audit exits
1 when there is one.

### 8.4 Package names and internal packages

A package's **name is its directory name**. There is no package clause in
source files; a file belongs to the package of the directory it sits in. An
import binds the last path element as the name by default; an alias is
allowed at the import and required when the directory name is not a valid
identifier or collides with another import.

A package under a directory named **`internal`** can be imported only from
packages rooted at that directory's parent. One path check at import
resolution, and it is the whole answer to package-private-but-shared.
The standard library has one too: `import "internal/x"` names
`std/internal/x`, and only a package of the standard library may write
it. A program's package is refused, whatever its own path looks like.

### 8.5 Platform and test files

Foreign-function code is platform-specific by nature, so the mechanism is
cheap and greppable: a **file-name suffix** selects the operating system,
the architecture, or both. A file ending in `_openbsd` builds only there,
`_arm64` only there, `_linux_amd64` only on that pair. A file-level build
condition handles combinations the suffix cannot express. A file with a
`_test` suffix belongs to the package's test build and nothing else,
and what stands before `_test` selects it like any other file:
`pipe_windows_test.dx` holds tests for Windows alone.

The systems are `darwin`, `ios`, `iossimulator`, `linux`, `android`,
`openbsd`, `freebsd`, `netbsd`, `windows`, `none` and `wasi`, the
architectures `amd64`, `arm64`, `riscv64`, which pairs with `linux`,
the BSDs and `none`, `arm`, which is an armv7 with `linux` and a
Cortex-M4 with `none`, `386` (i686 with SSE2), which pairs with
`linux` alone, `riscv32` (rv32imac), which pairs with `none` alone,
and `wasm32`, which pairs with `wasi` alone;
`android` pairs with `amd64` and `arm64`, `ios` and `iossimulator` with
`arm64`. Any other word after an underscore is part of the file's
name. A system may be another as well, as in Go: `android` is Linux
with Bionic for its C library, and is `linux`; `ios` is Darwin with
another SDK, and is `darwin`; `iossimulator` is `ios`, and so
`darwin`. A `_linux` file builds for android, `@build(os == "darwin")`
holds on ios and on its simulator, and a `_android`, `_ios` or
`_iossimulator` file, or a condition naming the system, selects that
one alone (and what is that one). `wasi/wasm32` is WebAssembly under a WASI
runtime: files, clocks, the environment and randomness as WASI gives
them, and tasks and channels on one thread, switched by binaryen's
Asyncify; it builds a `.wasm` module whose tests `deox test -target
wasi/wasm32` runs under wasmtime. In a page (`deox web`), the page's
event loop is the scheduler's idle, and a fetch (`std/web`) parks only
the task that makes it: the others run, and the page goes on, until
the response is in. A program that sleeps or fetches has the scheduler
there even when it has no tasks, and needs nothing of the browser
beyond WebAssembly (docs/web-event-loop.md). Sockets, processes and terminals are
not there. `none` is no system at all: a freestanding
build for a kernel or firmware, which `deox check -target none/amd64`
checks a program for (docs/freestanding.md). There `spawn`, making a
channel, sending, receiving and `select` are errors, since the host
does its own scheduling, and the standard packages that are the
system's (`os`, `net`, `process`, `sync`, `rand`, `runtime` and the
rest) have no file for it, so importing one is refused by name. The
others build unchanged; where one had a corner that asks the system,
that corner is in a file of its own with `@build(os != "none")` and the
part that takes what it would have asked for stays: `time` has its
durations, dates and zones without the clock; `password.hash_with_salt` and
`bcrypt.hash_with_salt` take the salt a host supplies, and argon2
computes its lanes in turn. `deox build -target none/ARCH -o prog.o`
writes one relocatable object that defines `dx_start`, which the host
calls, and leaves undefined only the hooks the host defines
(docs/freestanding.md has them, and what a freestanding build cannot do
yet: format a float). The platform is the **target** of the build, not
the machine the compiler runs on: the two differ under `-target` (§10),
and every tool that reads a package for a target selects its files the
same way.

The build condition is `@build(...)` at the top of the file, above the
first declaration: comparisons of `os` and `arch` with a string by `==`
and `!=`, joined by `&&`, `||` and `!`, with parentheses, as in
`@build(os == "openbsd" || arch == "arm64")`. A file is in the build
when its suffix and its condition both hold. A string that is not a
known system or architecture, any other name, and `@build` below a
declaration are errors rather than false: a misspelt condition would
otherwise drop its file from every build without a word. The C library
is not something a suffix or a condition can ask about; what differs by
C library is the runtime's business, in C, where the preprocessor knows.

A condition may also ask for a name the build was given: `with("blas")`
holds in a build run with `-with blas` (§10), and joins the comparisons
as they join each other, `@build(os == "linux" && with("blas"))`. A
package then has a file for a build that asks for a library and one
for a build that does not, `@build(with("blas"))` and
`@build(!with("blas"))`, and every build of the program has the same
choice for every package. A name is lowercase letters, digits, `_` and
`-`, starting with a letter. Unlike a system's, a name no build gives
is false and not an error: the names are the program's to choose, and a
misspelt one is found by the build that lacks what it asked for. A
default build gives no name, so what a program does without `-with` is
what it does on every machine. std/linalg is the first package to ask
(docs/numerics.md): `-with blas` builds it on BLAS and LAPACK.

A test is a `@test` function with no parameters that returns nothing or
a `Result[(), E]`; it fails by panicking or by returning an error. The
error is printed whatever `E` is: a boxed `Error` or a type with
`message()` by its message, one with `format()` by that, and an enum
without either by its variant and payload, `ParseError.Bad(7, a stray
comma)`.
`deox test DIR` builds the test binary of the package in DIR and runs
each test in a process of its own, so one test's panic cannot take the
others down, and reports each with its output when it fails. The
standard library's packages carry their own tests this way.

A doc comment may hold examples: under a line that is `Example:` and
nothing else, the lines indented further are code (SYNTAX §2). It is
written as code that imports the package would be, the package's name
in front of its members, `strings.trim(s, " ")`, and may use what the
package's files and test files import. The test build makes each
example a test of its own, `example_NAME` after the declaration the
comment documents (`example_Counter_add` for a method), from a file of
the test build laid out so that every line and column of the code is
where it is in the comment: an error in an example is reported there.
So the examples `deox doc` shows are code that runs.

A test file may import what the package itself does not, and its own
types and helper functions may name what it imports, as in `fn
wait_for(c: own process.Child)`. Such an import may even be of a package
that imports the one under test: the test files' imports are loaded
once the package's own signatures exist, and the test files' types and
signatures are resolved after them.

A benchmark is a `@bench` function with one `int` parameter, the
iteration count, that runs its body that many times. `deox test
-bench DIR` runs the tests and then each benchmark in a process of its
own, doubling the count until a run takes half a second, and reports
the nanoseconds per iteration of that run. A test binary is compiled at
the optimisation level that compiles fastest; with `-bench` it is
compiled as `deox build` compiles a program, so that a figure is that
of the code a built program runs. `deox test -cover DIR`
also reports the share of the package's statements the tests ran
(§10).

A fuzz function is a `@fuzz` function with one `string` parameter, the
input, and no result; it fails by panicking. The tests run it on the
empty input and on each file of its corpus, the package's
`testdata/fuzz/NAME`, in a process of its own. `deox test -fuzz=NAME
DIR` fuzzes it instead: the package's unit is compiled with
`-fsanitize-coverage=trace-pc`, which both gcc and clang have, and with
AddressSanitizer when the compiler has it, and linked with the engine
of `runtime/deox_fuzz.c`. The engine counts the edges the function's
code takes, keeps an input that reaches a count no input reached
before, and makes the next ones by mutating those it kept, as AFL does.
The inputs it keeps go to the cache, and the next run starts from
them. An input that makes the function fail is written to
`testdata/fuzz/NAME/crash-HASH` by the handler of the abort a panic
ends in, so the tests run it from then on. `-fuzztime=D` stops after
D; without it, fuzzing goes on until an input fails. Fuzzing is not yet
available on Windows, where the corpus still runs with the tests.

A timing test is a `@ct_test(N)` function, N an integer literal from 1
to 2^20, with one `string` parameter, the input, and a result as a
`@test` has. The tests run it twice, on N zero bytes and on N random
ones. `deox test -ct DIR` then times each in a process of its own, as
the benchmarks are, built as `deox build` builds: on inputs of the two
classes, the class of each call chosen at random and the inputs of a
round of calls made before the first is timed, it reads the processor's
cycle counter around each call (`rdtsc` on amd64, `cntvct_el0` on
arm64, the monotonic clock elsewhere), drops the times above the
slowest tenth of the first ten thousand calls, and compares the classes
by Welch's t-test. The test fails when |t| exceeds 10, as dudect takes
a leak to show, and passes when `-cttime=D` (ten seconds by default)
runs out first; an error the function returns fails it too. A pass is
evidence about this machine, not a proof, and a busy machine fails what
a quiet one passes, which is why the timing is asked for. It is the
check of time behind the rules of secrets (§4.6); the targets without
the hosted runtime run no timing tests.

A test may run under the simulated scheduler (§6.2), once per seed.
`deox test -sched=seed:N DIR` runs every test under the seed `N`, and
`-sched=seeds:K` under each of the seeds 1 to `K`. A test written
`@test(seeds: K)` (SYNTAX §16) runs under the seeds 1 to `K` without the
flag, and the flag's seeds replace its own. Each seed is a process of
its own, the test binary linked with the runtime compiled with
`-DDX_SIM` and run with `DEOX_SCHED` set to the seed, as many at a time
as there are processors. A test that fails under a seed is reported
under the smallest seed that fails, which does not depend on which run
ended first, with that run's output and the command that reruns it,
`deox test -sched=seed:N DIR`; a seed above one that failed is not
run. The same seed, test binary and inputs give the same run, so the
command gives the same failure. A test's timeout is real time, a
seed's run each. Benchmarks are not simulated. The tests of `-target
wasi/wasm32` are simulated by the WebAssembly
scheduler over the same streams of the seed (the schedule, select,
the hash keys and the entropy, the yield points, the virtual clock),
without a network, faults, traces or `strict`. A test
whose runs called foreign code passes with the line that names it
beneath. `-sched=strict`, alone (each test under its own seeds or the
seed 1) or after a comma (`-sched=seeds:K,strict`), makes the first
foreign call or child process of a run a panic that names it.
A run's decisions, which task runs next, a select's first case, a
latency, whether a fault falls and how, are written by
`DEOX_SCHED_TRACE=FILE` and read back by `DEOX_SCHED_REPLAY=FILE`, which
takes the first candidate (the task readied longest ago, no fault, the
least latency) wherever the file says nothing or something out of
range. A failure is shrunk: of its faults and of its switches to
another task than the first candidate, each that the failure, the same
first line of output, does not need is removed, and the result is
written to `testdata/sched/NAME/SEED` (`DEOX_SCHED_SAVE=0` writes
nothing). Every later run of the tests replays those files first, a
test's in the order of their seeds, and one that fails fails the
test. A `sync` lock, an unlock, a spawn and an atomic operation are
yield points under the simulator: at a rate the seed draws for the run
each may let another task run, so that two tasks can interleave between
two atomic operations as on several threads.

`deox test -effects DIR` runs the tests under the sanitizer of the
checked effects (§6.1), which checks at run time what the checker
trusts: the declarations of builtins and of other packages. Every
function and builtin declared with an effect is entered through a C
entry that pushes what it declares, with its name, on the running
task's stack of effects, and the runtime, compiled with `-DDX_EFFECTS`,
aborts the test with `effects: NAME is @EFFECT, but it ...` naming the
innermost function that declared the effect, when it allocates or frees
under `@noalloc`, parks under `@noblock`, panics under `@nopanic`, or
moves a shared count or writes to a file under `@realtime`. A C
function is trusted as declared, and the switch to the system stack
around its call keeps every effect.
The promises of `@bound(n)` are checked alike: a loop under it counts
its rounds and aborts with `effects: a loop of NAME, line L, runs more
than its @bound(n) rounds`, and a function under it is entered through
an entry that counts its own frames on the stack of effects and aborts
with `effects: NAME calls itself deeper than its @bound(n)`.
Under the LLVM backend a function declared with an effect, or under
`@bound` or holding a loop under it, is compiled by the C one, so that
its entry and its counts are seen. A pass shows that no declaration
lied on the paths the tests took. It does not combine with
`-cover`, `-fuzz`, `-sched` or another target.

A package may carry data files: `@embed("PATH")` before a package-level
`let NAME: string` makes the contents of the file at PATH its value
(SYNTAX §16). PATH is below the directory of the declaring file, so a
module carries what its packages embed, and `deox get` fetches it with
the sources: the hash of a module's tree covers every file in it. The
contents are a literal of the generated code, so the cache keys that
cover the code cover them too, and a change to the file alone rebuilds.

### 8.6 Linking

A package that calls C declares what it links against **in source, next to
its foreign declarations**, and the compiler aggregates the requirements
across the build. Platform differences live in the platform-suffixed files
that already hold the platform-specific declarations. No build script for
the common case; a build script is a later tool for the uncommon one.

```
link "z"                      // -lz
link "pkg-config:gtk4"        // the flags of pkg-config --cflags --libs gtk4
link "framework:Cocoa"        // -framework Cocoa
```

A link line is a library's name, or a prefix that says where the flags
come from and a name. `pkg-config:` asks pkg-config (`$PKG_CONFIG`, else
`pkg-config` on `PATH`): its `--cflags` go to clang when a header is
imported (§9) by a package that links it, and to the C compiler of each
unit; its `--libs` go to the link. What it says is part of the build
cache's key, so an upgraded library rebuilds. A package it does not find
is an error at the line, with its message and the command that installs
the package. `framework:` is a macOS framework: on another system it is
an error, and the line belongs in a `_darwin.dx` file (§8.5). Another
prefix, or a prefix with no name after it, is an error. A colon that
starts the string has no prefix before it: `link ":libz.a"` is
`-l:libz.a`.

A program holds what it reaches. A release build compiles every
function and every package-level table into a section of its own and
the link leaves out those nothing refers to, so importing a package for
one function does not bring the tables of the others: `unicode` for
`is_letter` adds a few kilobytes to a program, not the 180 its tables
take. A `-g` build links everything, since the debugger reads a
description of the program that the program itself never refers to.
On Windows nothing is left out: the format's unwind tables refer to
every function.

### 8.7 Separate compilation

A package is compiled once per build, keyed by a hash of its sources, the
target platform, and the hashes of its imports, with the output cached
outside the source tree. The no-cycles rule and manifest-only resolution are
what make this exact rather than heuristic. Generic instantiations are
compiled where they are used; that is the cost of monomorphisation and it
is accepted.

## 9. Foreign function interface

The C ABI is the lingua franca of the platform, and the FFI is built on it.
Calling C is a first-class, zero-marshalling operation:

- A foreign function is declared with its C signature and called directly.
- A struct marked as C-layout has exactly the layout the platform C ABI gives
  it, so it can be passed to and received from C by pointer or by value.
  A struct of floats only, as SDL3's `SDL_FPoint` is, is passed as C
  passes it, in floating-point registers where the ABI says so.
  `@c @packed` asks for every field at the next byte, as C's `packed`
  attribute does, and `@c @align(n)` for an alignment of n bytes; a
  field of a packed struct is a number, a bool, a raw pointer or a value
  of alignment 1, and `&` of a wider one is an error, since the pointer
  would be misaligned. `@size(n)` on a `@c` struct and `@offset(n)` on
  a field assert that layout in bytes: the checker computes the layout
  C gives the struct, the same computation the LLVM backend lays out
  its IR by and the C unit checks with `_Static_assert`, and refuses an
  assertion that disagrees with the real figures (docs/layout.md).
- `@export("name")` gives a top-level function with C's representation
  throughout, or a package-level value of one, a C symbol of that name,
  which C calls or reads; `@section("name")` puts a function or a
  package-level value in that section of the object, and `@align(n)` a
  value at a multiple of n. The name is an ELF section's, as
  `.text.boot`: a Mach-O object names a section by its segment too, so
  `@section` is an error when the target is darwin (or iOS). A value placed or exported is in the object
  with its value, which is a constant.
- Foreign calls run on the OS thread's system stack, not the task's (§6.1).
  A callback from C into deoxlang runs on that system stack with a
  borrowed task context, as Go does; the mechanics belong to the runtime
  design, not this document.
- Foreign calls are `unsafe`; the caller is responsible for the contract.

Memory allocated by C stays C's: there is no collector that needs to know
about it and no hidden finaliser that might free it. Wrapping a foreign
resource in an owned type with a destructor is how it becomes safe to use from
safe code.

Implementation status: in. A foreign function's prototype is generated
from its deoxlang signature under a private name bound to the real
symbol with an assembler label, so it can never clash with a header the
runtime includes; `@c` structs are emitted with their fields in order,
which is C's layout since every field type has C's representation; the
`ffi` package holds C's types as distinct typedefs, with platform files
for the ones whose width differs, C strings, and `string_data` and
`string_from` to pass a string's bytes to C and to take a buffer's
back; `link` directives become `-l` flags, collected from the
packages a program imports and from no others.
Callbacks are in: a top-level function with C's representation
throughout converts to an `extern "c" fn` pointer to a trampoline that
moves back onto the task's stack and runs the generated function there,
in the task's context, so a panic inside a callback unwinds the frames
above it and aborts as usual; a callback cannot park (§6.1), and a
yield inside one, `time.sleep` of nothing, returns at once. A
function named where a C function pointer is wanted is a constant,
the address of its trampoline, so a package-level `@c` struct of them
is static data, and one under `@export` a table C reads before any
code of the library has run, as CLAP's `clap_entry` is
(docs/audio.md, step 4). A call
from a thread of C's own, outside any task, runs on that thread as a
guest: on a task-sized stack and in a task context the thread keeps
for its next call, so that what the call owns is released and a panic
unwinds as on a worker; it cannot park either. Foreign
calls run on the thread's system stack as §6.1 asks, through a wrapper
per C pointer type that carries the arguments across the switch.
Variadic C functions are in: a trailing `...` in an `extern "c"`
declaration or pointer type takes any further arguments, each a value
with C's representation and its own type, passed with C's promotions;
each call site gets its own carrier across the stack switch.
A 16-bit float by value in a C signature, of a C function, a C
function pointer type, a callback or an `@export` function, is C's
`_Float16` for an `f16` and `__bf16` for a `bf16`, which the C ABIs of
amd64 and arm64 pass in a vector register (docs/f16.md); on any other
target, wasm32 among them, whose C has neither, it is refused, with
`f16.to_bits(x)`, a `u16`, to pass instead. A `@c` struct that holds
one is refused by value, since C passes it in vector registers as well:
it is passed through a pointer. In the variadic part of a C call, which
C promotes to a `double`, it is refused with the `as f64` to write.
`deox bind` binds `_Float16` as an `f16`, `__bf16` as a `bf16`, and
ARM's `__fp16`, a storage format, as an `f16` in memory.
A C library that must be called on the process's first thread, as
SDL's video functions and AppKit must, is called inside
`runtime.main_thread` (§6.2), where every call of the task is made from
that thread. examples/grid is a game on SDL3 so written, whose rules
are deoxlang tested without SDL and whose frames CI checks by their
pixels, headless and in a Cocoa window (docs/games.md).
A callback that needs a context gets it as C's `user_data`, an
`ffi.Handle[T]` (docs/gui.md): `Handle[T].new(v)` keeps a `ref mut T`
in a process-wide table and `h.ptr()` is the handle's number as a void
pointer, never an address. `Handle[T].get(p)` returns another count
of the value, and panics when the handle was released, when it was made
for another type (`ffi.type_key[T]()`, a hash of the type's full name),
or when the task asking is not the one that made it, since a `ref mut`
never crosses tasks (§6.3). `h.release()` lets the value go, and
`Handle[T].from_ptr(p)` finds the handle for a destroy notify. The table
holds numbers alone: `ffi.into_raw[T]` moves a handle's count into a
record that notes its task, and `ffi.from_raw[T]`, which is unsafe,
takes it back.

`deox bind HEADER` writes the declarations of a C header from what clang
reads of it (`-ast-dump=json`, and `-E -dD` for the macros), through a
unit that includes it, as a program would: a header is not a main file,
and its `#pragma once` holds. It binds
what the header declares, the headers under a directory named after it,
those under `-dir DIR`, and what those declarations use from elsewhere.
A C typedef is an alias
of its type, so it is written out as that type, and only a struct keeps
a name. A C enum is an int: its constants become `ffi.c_int` constants, at
the values clang gives them, those of an enum it makes unsigned since
none is negative included.
A union is its bytes: an `@c @align(a) @size(n)` struct holding
`bytes: [n]u8`, at the size and alignment clang gives it, which can be
made, passed and held by value, and whose members are read through a
pointer to it; a named field of an anonymous union type has a union
named after the struct and the field. A macro is bound when its value,
as written or as the preprocessor expands it, is a number or a string,
under parentheses or a cast, or a constant expression of numbers and
the macros bound, as a `pub let`: an untyped constant, or a `u64` when
the number is past `int`, as `SDL_MAX_UINT64` is.
A SIMD vector (`__m128`, NEON's `float32x4_t`, GCC's `vector_size`) is
its elements in a struct, `[4]ffi.c_float`, at the offset clang gives
it, and the struct is written `@align` with C's alignment. A function
that takes or returns one is left out, since C passes it in a vector
register.
A run of bit-fields is written as `@bits` structs (§3.5), one for each
unit: the widest integer, no wider than the struct's alignment, that
lies at a multiple of its own size inside the bytes the run has, and
holds the bit-fields clang places in it, the bits no field takes
written as `_`. The struct holds each unit as a field at the unit's
offset, named `bits0`, `bits1` and so on, of a type named after the
struct and the field (`demo_flags_bits0`), and so a bit-field `a` is
`f.bits0.a`. clang applies the target's rules, so bind copies where it
places each bit and keeps no rules of its own; a probe then asks clang
whether a struct of those units is laid out as the C struct is, and
one whose units are less aligned than it carries `@align(n)`. A bit-field of `char` or of an enum,
whose signedness is the compiler's, a signed one of one bit, one that
no unit can hold, or one in a packed struct, makes the struct opaque.
A struct that cannot be laid out here otherwise, with an anonymous
struct member, becomes opaque. One that is packed, under
`#pragma pack` or given an alignment is bound as a `@c @packed` struct
when clang places every field at the next byte and each field may lie
at any address, as a plain `@c` struct when its layout is the natural
one, and as an opaque one otherwise. Every struct bound with its
fields carries `@size(n)`, and every field `@offset(n)`, from the
layout clang reports (`-fdump-record-layouts`), so a layout the
compiler would get wrong is an error at the binding and never a silent
mismatch. What cannot be said at all, `long double` or an inline
function, is left out with a comment, never guessed.

**A header is a package.** `import "zlib.h"` binds the header the same
way when the program is checked, as Zig's `@cImport` does, and checks
what it declares as a package named after it, `zlib`, or the import's
alias; every name in it is public. The path ends in `.h`, which no
package path does. The header is looked for beside the importing
package first, then where the C compiler finds `#include <zlib.h>`;
the importing package's directory is on the include path. A path with
a directory part, `import "SDL3/SDL.h"`, binds the headers of that
directory with it, since an umbrella header declares little itself. A call into
it is a foreign call, in `unsafe`, and the library is linked with
`link "z"` as for declarations written by hand. A binding is kept for as
long as the process runs, by the header's path, size and time, so a
language server reads each header once. Where the declarations need
editing (a pointer that is a buffer, an int that is a flag set, a
struct that should be opaque), `deox bind` writes them to a file to
edit instead. A C function keeps no checked effect (§6.1) unless its
declaration says so, `@noalloc @nopanic @noblock extern "c" fn
memchr(...)`, which is trusted as the signature is; a header imported
as a package gives none, and `deox bind -effects` writes the four
effects, commented, above each function, for the author to keep those
the library's documentation promises. V's `#include`, by contrast, reaches the C compiler only,
and V asks for each C function and struct to be declared again by hand.

**A page's JavaScript.** Built for `wasi/wasm32` and run in a page
(`deox web`), a program calls JavaScript through `extern "js" fn`
declarations (docs/js.md). Each is a WebAssembly import from the module
named by the package's path and the JS file beside the declaring one,
`app/app_wasi.js` for `app_wasi.dx`, whose export of the same name is
the implementation; `deox web` copies the file under `js/` and the host
refuses to start a program whose file lacks one. A parameter is a
`bool`, a fixed-width integer of up to 64 bits, `int`, `uint`, `f32`,
`f64`, a `string`, a `[]u8` or a `js.Value`, borrowed, or a
`mut []u8`; the result is one of them but the slice, a
`js.Promise[T]` of one of them or of `()`, nothing, or a
`Result[T, js.Error]` of one (std/js). A promise's `wait()` is the
value it resolves with, held to `T` as a result is, or what it rejects
with as the error. In such a build, an `@export("name")` whose
parameters and result are all of these is an export to JavaScript,
which deox_host.js's `start` gives the page: its parameters are
borrowed for the call, its result crosses as an `extern "js"`
function's parameter does, and since JavaScript is below it on the
stack it is held to `@noblock`, as if written; an export that waits
returns a `js.Promise[T]` of `js.promise(f)`. A `bool` crosses as a `boolean`, a 64-bit integer as a
`bigint`, any other number as a `number`, unsigned ones raised as
unsigned; a `string` as a JS string, decoded from UTF-8 and encoded
back, a copy each way; a `[]u8` as a `Uint8Array` viewing the slice's
elements, so that what JS writes into a `mut []u8` is in the slice,
valid for the call only; a `js.Value` as the value its slot holds,
and a `js.Value` result as any value at all, in a new slot that the
result owns. A result of another JS type than the one
declared (a `number` where a `bigint` is, a `string` where a
`number` is) is a `TypeError`. Whatever the function throws, that
`TypeError` included, is the error of a `Result[T, js.Error]`, whose
`message()` is `String(e)`; with any other result it is a panic,
"f threw " and that text. A result narrower than 32 bits is narrowed as
it comes back. The call is foreign, in `unsafe`, and charged `ffi`
(docs/capabilities.md). A declaration is refused for any other
target, and a file for the page goes under the `_wasi` suffix.

### 9.1 Other languages

The goal is to tap into existing libraries wherever they are written. The
route is always the C ABI, because every language that matters can speak it:

- **Rust, Zig, C++ (with `extern "C"`), Swift, Nim, OCaml:** build the
  library as a C-ABI shared or static library and declare its functions as
  foreign. No different from calling C.
- **Go:** `go build -buildmode=c-shared` produces a C-ABI library with its
  own runtime inside. Callable, with the caveat that the Go runtime brings
  its own threads and collector along; acceptable for tapping a library,
  not for mixing freely.
- **Python, Lua, and other interpreted languages:** through their embedding
  C API, by linking the interpreter and wrapping it in an owned type whose
  destructor tears it down.

Two things are explicitly not attempted: ABI-level interop with another
language's native calling convention or object model (no direct C++ classes,
no Rust generics), and a binding generator in the first version. Bindings are
written by hand, in unsafe code, and wrapped in a safe package. A generator
that reads C headers is a later tool, not a language feature.

Going the other way, a deoxlang package can be built as a C-ABI library so
that other languages can call it. Exported functions get C-compatible
signatures and C-layout types at the boundary. `@export("name")` gives a
function or a value a C symbol of its own, which a freestanding build's
host calls and reads (docs/freestanding.md). An exported `@nopanic`
function checks no stack on the way down (§6.1), so a freestanding
`deox build` reports on standard error the stack it and its calls use
at most below its caller, for the host to give it: an interrupt's
handler runs on the stack it interrupts. `deox build
-buildmode=c-archive -o libNAME.a` writes a static library of the
program's objects and the runtime's, with `libNAME.h` beside it, which
declares each export with C's standard types (`int32_t`, `double`, the
`@c` structs it names) and says in a comment what to link with. The
package has no `main`, and exports something; a parameter the header
cannot spell in C (a tuple, a slice, a plain struct) is refused at the
build, with what it can take. The runtime starts on the first call into
the library, from whichever thread makes it: the scheduler's workers
each on a thread of its own, the packages' initialisers run as a task
and waited for, and nothing ends the process when no task is left. A
call from a thread the runtime did not start becomes a task, and the
calling thread waits for it, so what it calls may park, spawn and wait
on sockets as any task does, unless the exported function is
`@noblock`, written or inferred (§6.1): nothing it reaches
parks, so it runs on the calling thread as a guest, as above, for the
cost of a stack switch instead of a hand-off to a worker and back. A
call from a task that is in a foreign call is a callback, as above. A
panic in a library aborts the process, as in a program. A library
leaves the process's signals to its host: it does not ignore
`SIGPIPE` as a program does, and a write to a closed pipe or socket on
its threads, which block the signal (and on Darwin, where a socket's
`SIGPIPE` is the process's, with `SO_NOSIGPIPE` on each connection),
fails with an error without the host's handler seeing it.
`-buildmode=c-shared` writes a shared library instead (`libNAME.so`,
`libNAME.dylib` on Darwin), every object position-independent, with
the same header: it makes visible its exports and nothing of the
runtime's, so that two libraries in one process each have their own,
and a C function it declares and does not define is the host's, found
when the library is loaded. The targets of phones are docs/mobile.md's
later steps.

## 10. Compiler and toolchain

- **Implementation language: Go**, for immediate productivity. Self-hosting is
  a non-goal until the language is stable.
- **First backend: C.** Emitting C gives every platform, a debugger, and a
  readable intermediate on day one. Codegen quality is not a concern while the
  language is still moving.
- **Calling convention.** A `mut` parameter is a pointer to the
  caller's place, and an `own` parameter is the value, which the callee
  holds from then on. A borrowed parameter, the default mode, is the
  value when it is small, a number, a handle, a slice, a string, a
  struct of up to 32 bytes, and the address of the caller's value when
  it is larger: a key schedule, a hash state or a block of words is
  read where it lies and not copied at each call. That is sound
  because an argument is a borrow whatever its type (§2.9): from where
  it is evaluated until the call returns nothing may change the place
  it was read from, so the address is as good as a copy, and the
  pointers of one call alias nothing the call writes. The C backend
  declares them `restrict`; the LLVM backend, which passes every
  aggregate by address, marks a borrowed one `noalias readonly`. Where
  an argument has no storage of the caller's own that stays unchanged,
  the result of a call, a value reached through a handle, a
  package-level `let mut` (which the callee may assign by name), a
  temporary holds it for the call. In the C backend the pointer form
  is the function itself, and whatever reaches a function without
  seeing its declaration goes through a by-value entry that the C
  compiler inlines: function values, interface method tables, spawned
  calls, C callbacks, and the helpers behind `==`, `<`, a Map key and
  an f-string. Closures, builtins and C functions take values. The
  rule is written out where it is decided, `internal/cgen/conv.go`.
- **LLVM backend status** (`internal/cgen/llvm.go`, `llvm2.go`,
  `llvm3.go`, `deox build -backend=llvm`). Stages one to three are
  in: user functions are emitted as LLVM IR and everything else stays
  C. The C unit is generated in a bridge mode where literals and
  globals have external linkage and every C function the IR calls is
  reached through a bridge that takes aggregates by pointer and
  scalars as int64, double or pointer, so no C calling convention is
  ever reproduced in IR; the other way round, every IR function also
  gets a C thunk under its C name, which is how generic C instances,
  closure thunks, task entries and main's C wrapper reach it. A C
  function is called through the wrapper of its pointer type, on the
  thread's stack, a variadic one through a bridge shaped like the
  call. Aggregates live in memory in the IR as well, laid out as the C
  compiler lays out the C type, which the C unit checks with
  `_Static_assert` on every size, alignment and offset the IR assumes,
  the value's offset inside a counted box included. Integer arithmetic
  traps through the overflow intrinsics, the prologue stack check is
  the same mask of the stack pointer, `List.push` and `List.len` are
  open-coded, and `math.sqrt` is the intrinsic. Ownership is tracked
  as in the C backend: owned variables and `own` parameters carry a
  live flag, statement temporaries are dropped at the end of the
  statement or on the path that leaves it early (`return`, `?`,
  `break`, `continue`), every scope exit drops the bindings of the
  scopes it leaves, and a borrow through a `ref mut` handle counts
  itself in the box for its scope while a modification through one
  checks that none is live (§2.9). Every alloca of a function is a
  slot of one frame, reused once its statement or scope is over, and
  a function with cleanups registers the frame with a handler of its
  own on the task's pad stack, so a panic runs its live destructors
  and defers innermost first exactly as the C backend does (§7.6).
  What it covers: scalars, strings, structs, tuples, fixed arrays,
  lists, maps and the other collections through their C instances,
  ranges, slices, enums and `match` with nested patterns, `if let`
  and `while let` as statements and as values, Option and Result with
  `or` and `?` (lifting and boxing the error), f-strings, the numeric
  conversions, the 16-bit floats (an `i16` in IR, each operation
  widened to `float` and rounded back: through the IR's `half` on
  arm64, in integer instructions for `bf16`, through the runtime's
  conversions for `f16` elsewhere, and from an `f64` or an integer
  rounded once in the runtime, the same bits as the C unit's),
  globals, closures and their captures, `spawn`,
  channels, `select`, `defer` and `errdefer`, `with`, `for` over
  slices, lists, channels and
  iterators, labelled jumps, interfaces and dynamic dispatch, `ref`,
  `ref mut` and `weak` handles with `upgrade`, reading, matching,
  calling and assigning through them, raw pointers, C function
  pointers and functions handed to C as callbacks, calls into generic
  C instances and calls from them back into IR, cleanup on panic, and
  a main that returns a Result. Twenty-nine programs build under both
  backends and print the same, leak-free under `leaks`: hello, the
  sieve, mandelbrot and n-body benchmarks, wordcount, the checker
  programs basics, collections, tasks, net, words, convert, narrow,
  stdio, ownership, matchown, generics, xlok, cycles, refmatch,
  cbwait, panics and panicdefer, and the examples kv, mk, chip8,
  lisp, rx, callbacks, ffi, and the corners program (rune literals,
  slice indexing, variables declared before their value, 128-bit
  literals, spawning a method call). Anything the backend finds it does
  not cover reports itself as unsupported rather than miscompiling. The IR is compiled by clang
  (`$DEOX_CLANG`, else `clang`), which must speak opaque pointers
  (15 or later).
- **The driver** (`cmd/deox`). `deox help` lists the commands and
  `deox help COMMAND`, or `-h` after any command, its flags; the list
  is one table in `cmd/deox/help.go`, which the usage text, the
  completions (`deox completion bash|zsh|fish`), the package comment
  and the README are generated from or tested against. `deox version`
  (also `-version`, `--version`) prints `deox VERSION` and then the
  commit, the date, the Go version, the default backend, the host, the
  target and the C compiler a build would run; a release carries its
  tag, linked in by `scripts/release.sh`, and any other build what the
  Go toolchain stamped it with. `deox env` prints what the driver
  resolved from the environment as `NAME=value` lines, and `deox env
  NAME` one value. `$DEOX_CFLAGS` holds more flags for the C compiler,
  put first in every compile and link of `build`, `run` and `test`
  alike: `DEOX_CFLAGS="-fsanitize=address,undefined" deox test DIR`
  runs a package's tests under the sanitizers. The runtime knows when
  it is built that way: it tells AddressSanitizer of every move from
  one task's stack to another, names the stacks to its leak check so
  that what a task parked at the end still holds is not a leak, gives
  tasks four times the stack, since every frame carries red zones, and
  turns the check for a use after return off, whose fake frames the
  leak check cannot follow from a parked task (`ASAN_OPTIONS` turns it
  back on). `runtime.stack_remaining()` is the room a recursion has in
  the build it runs in. `deox run PATH ARGS` builds for this machine into
  the cache and runs the program, whose exit status is its own. It
  runs the cached executable where it lies, which the cache writes only
  by renaming a whole file into place, so that a program that did not
  change is one file from run to run (on macOS the system assesses
  each new executable before its first run, docs/startup.md). A file
  run on its own whose packages, its own aside, are all the standard
  library's, and that embeds nothing, is recorded under a key of its
  path and bytes, the `deox` executable's hash, the target, the mode,
  the backend and the environment a build reads (`$CC`,
  `$DEOX_CFLAGS`, `$DEOX_CLANG`, `$DEOX_SYSROOT`, `$DEOX_TCC`,
  `$DEOX_OPENSSL_DIR`, `$PATH`, and `$DEOX_STD` with its tree's
  content); a later run with that key execs the cached executable
  without parsing anything.
  `deox repl` reads a session one input at a time (docs/repl.md):
  declarations join the session's package, statements are the body of
  its `fn main() -> Result[(), Error]`, and an input whose `let` names
  a name of an earlier input is a block nested in the one before, so
  that it hides that name (§11.4). An input that is one expression is
  shown with its type, through a borrow, so that naming a value does
  not move it. An input with an error leaves the session as it was; a
  declaration replaces the earlier one of its name when the session
  still checks with it. Errors are at the input's line and column,
  `[n]:L:C`. On Linux, macOS, the BSDs and Windows the inputs are
  run, in a host process that holds the session's values: each input of
  statements is a function whose parameters are the values of earlier
  inputs that it sees, `let mut` ones as `mut` and the others
  borrowed, compiled at `-O0` into a shared object the host loads; it
  ends by handing the host the values the next input sees, which then
  runs inside it, so that an input's values live until the session
  ends, and are dropped then, the last input's first, as nested blocks
  end (§11.14). A value an input moves is not passed on, and a later
  input does not move an earlier one's. An input that ends through an
  error prints `error:` and the message, drops its own values and is
  forgotten. A shown expression and each name a `let` declares are
  shown with their type and their text: through `message()` or
  `format()` when the type has one, numbers as an f-string writes
  them, strings quoted, lists, arrays, tuples, structs and enums item
  by item to a depth of four and twenty items, and anything else as
  `<T>`. A type cannot be redefined while a value of the session has
  it. A panic, or a signal, ends the host and the session's values:
  the session restarts, names the values that are gone, and keeps its
  declarations and the inputs that made the values, which `:replay`
  runs again in order and nothing runs by itself; a later input that
  names a gone value is told so and which input made it. At a terminal
  `^C` at the prompt drops the input being typed. A redefined function
  is reached by every later input and by the values of earlier ones
  that hold the old one, a closure, a function value or an interface's
  method, unless a type the function's parameters hold was redefined
  in between: those values keep the old body. An input that the
  compile-time evaluator computes (docs/consteval.md) within a budget
  of 10^6 steps is answered without being compiled, with the text the
  compiled input would show: an expression of integers, bools, runes,
  floats, and tuples, arrays and the session's structs of them, or
  immutable `let`s of those without runes or units, whose values the
  next compiled input receives as literals. It reads only constants
  and the values the evaluator computed; anything else is compiled.
  `deox repl -json` is the same session for a program, a notebook's
  kernel (editors/jupyter): JSON requests and replies, one a line,
  the program's output among the replies (docs/repl.md, step 6).
  `^C` while an input runs ends the host: the session restarts, as
  after a panic. Implementation status: a redefined generic function
  is reached by earlier values only when the latest input uses it, and
  a redefined `@nopanic` one not at all; an imported package's
  `let mut` values are each input's own; on Windows, where each input
  is a DLL linked against the host's import library, sessions have
  not been run yet (docs/repl.md, step 7).
  A build is fast or release. A release build compiles the C at `-O2`;
  a fast one at `-O0`, where the C compiler spends a quarter of the
  time (bench/RESULTS.md), and with tcc when `$DEOX_TCC` names one,
  or when tcc is on PATH and `$CC` names no other compiler. Whatever
  tcc cannot compile, cc compiles at `-O0`, and the build says so in a
  line; today that is everything, since the runtime and the generated
  code use `__int128`, which tcc lacks. `build` is a release build,
  `run` and `test` fast ones; `-fast` and `-O` (or `-release`) choose,
  and `$DEOX_MODE` (`fast` or `release`) sets the default of all
  three. `test -bench` builds for release in either mode, so that the
  figures are those of the program, and the LLVM backend's builds do
  not change with the mode. The level is in the flags and so in every
  object's cache key: a fast object is never linked into a release
  build, nor the reverse. The units a build compiles, the runtime and
  the LLVM backend's IR unit among them, are compiled side by side, `-j
  N` at a time (default `$DEOX_JOBS`, else the number of processors;
  `build` and `run` take it). What the compilers say is printed in the
  units' order once all are done, and when several units fail, the
  first of them is the one reported, its C kept at
  `deox-last-build.c` in the temporary directory, so that a build
  says the same whatever order its compilers finish in.
  `deox clean` removes the cached objects, executables, script keys,
  debug sources and unpacked standard library, and with `-modcache` the fetched
  dependencies. `deox fmt -l` (or `-check`) lists the files that are
  not in the canonical style and `-d` prints the change as a unified
  diff, both exiting 1 when there is one; `deox fmt -` formats
  standard input to standard output and, for a file that does not
  parse, writes nothing and exits 1 with the error on standard error.
  `deox fix PATH` checks a package and makes the fixes its errors
  carry: an error whose message names the one change that removes it
  (`var` for `mut`, `let mut`, a `let` that is assigned, `&` on an
  argument to a mut parameter, `.copy()` on a borrow that must be
  owned, `[]` where a List is wanted, a spawned call of a closure, the
  import of the one package a name can mean, an import nothing uses)
  holds the edit, as offsets into the file. It checks again after each
  round, as one fix lets the check go further, until a round fixes
  nothing, then writes the files of that package and no other; `-n`
  lists the fixes and `-d` prints a diff, both exiting 1 when there is
  one. A fix that is a choice, the arms a match lacks, is only offered
  by the language server. `deox fix -effects PATH` writes instead,
  before each `pub` function with a body, the checked effects (§6.1)
  the checker infers for it and its declaration does not say: the
  strongest that hold, `@realtime`, or `@nopanic` or `@noalloc` with
  `@noblock`. Across packages only what is written counts, so this is
  what makes them part of the package's API. `deox check -why EFFECT
  PATH NAME` prints why the function `NAME` (`fn` or `Type.method`) of
  the package at `PATH` does not keep `EFFECT`: every operation in its
  reach that breaks it, each at its file and line, under the calls of
  the package that reach it, from `Info.EffectSteps`.
- **Warnings.** The checker reports errors, which stop the build, and
  warnings, which do not: what may be a mistake but is not one in
  every program. They are in `Info.Warnings`, and `deox check`,
  `deox build` and `deox run` print each as `FILE:LINE:COL: warning:
  MESSAGE` on standard error, before any error, and exit as they would
  without it; the language server sends each as a diagnostic of
  severity Warning. A warning is silenced by writing what it asks
  for, not by a flag or an attribute. `deox run` of a script it has
  cached runs the executable without checking it again, so it prints
  no warning. The only warning so far is a command literal's
  interpolation into a shell within (§5.4).
- **Documentation** (`internal/doc`, `deox doc`) is generated from
  source: the `///` comments and the package overview of SYNTAX §2, and
  every exported declaration printed as source. `deox doc PATH` prints
  a package as text, `deox doc PATH NAME` one declaration in full,
  `deox doc -brief PATH NAME...` the declarations named one a line
  (the signature without `pub` and its attributes, then the first
  sentence of its doc comment as a `//` comment; a type is followed by
  its methods, a name the package lacks is an error naming it, and
  nothing is printed), and
  `deox doc -html -o DIR PATH...` writes a static site, a page per
  package with links between the types they name; `std` as a path is
  the whole standard library, and a standard package is named by its
  import path alone. It reads the parser's tree, so
  it documents the files the platform selects (§8.5), by name and by
  `@build`, without the tests; `-target OS/ARCH` documents another
  platform's. The text, the full and the `-brief` forms of one package
  also check it, and say after each function what it uses of the world
  outside the program (`// uses fs`, `Uses fs.`, §8.3's capabilities);
  a package that does not check is documented without them, and the
  site does not check.
  The standard library is documented throughout, and its tests keep it
  so: a package without an overview, or an exported name without its
  comment, fails `go test ./internal/doc`.
- **Coverage** (`internal/cgen/cover.go`, `internal/cover`).
  `deox test -cover DIR` counts the statements of the package under
  test that its tests run and adds the share to the summary line:
  `ok: 9 passed, coverage: 96.5% of statements`. The model is Go's. The
  C backend gives every basic block a counter: a block is a run of
  statements entered only at its top, so a statement that may leave or
  that holds code of its own ends its block (an `if`, a loop, a
  `match`, a `select`, a closure, a `defer`, a `?`, an `or return`),
  what follows it starts another, and what it holds are blocks
  themselves: a branch, a loop body, a match arm, a select case, a
  closure body, a deferred statement, the block or the jump of an `or`.
  The condition of an `else if` is a block of one statement, from its
  `if` to its body, as Go counts it: its count is how often the
  condition before it was false. The guard of a match arm is a block of
  one statement too, from its first token to the arrow: its count is
  how often its pattern matched, and its arm's how often it then held,
  so a guard that never held shows as an arm that never ran beside a
  guard that did. The default of a parameter is a block: it runs for
  the calls that leave the argument out (§3.4).
  A counter belongs to a place in the source, so the instances of a
  generic function share one set, and a generic function nothing
  instantiates is listed as not run. Code in `_test.dx` files is not
  counted. `-covermode=set`, the default, stores a 1, which is right
  from any number of threads; `-covermode=count` counts with atomic
  adds and costs several times more. `-coverpkg=PATH,...` instruments
  other packages instead, standard ones included: an import path,
  `PATH/...` for what is under it, `.` for the package under test,
  `./...` for its module, `...` for the whole program.

  The counters and a table of where each block is are static data of
  the unit, and the runtime writes them out when the process ends: at
  the end of `main`, at `os.exit`, and at a panic, since a run that
  panics is one whose coverage is wanted; a process killed by a signal
  or at a test's timeout writes nothing. The profile is the text
  format of Go's, a `mode:` line then
  `file:line.col,line.col statements count` per block, so tools that
  read Go's read it. A file is named by its path from the root of its
  module, or by its absolute path when it is of the standard library
  or of no module. Each process writes a file of its own into the
  directory `$DEOX_COVERDIR`; `deox test` gives each test one and
  merges them, and `-coverprofile=FILE` keeps the result. `deox
  build -cover` makes any program write one the same way.
  `deox cover -func=FILE` prints the share of each function, of each
  package after its functions, and the total, and `deox cover
  -html=FILE -o OUT.html` writes one static page of the sources with
  what ran and what did not marked; for a count profile what ran is
  shaded by how often, in ten steps of the logarithm up to the busiest
  block, and says its count when pointed at. FILE may be a directory
  of profiles, and the sources are looked for from the root of the
  module the command is run in, at any depth. `deox test DIR/...`
  (`...` for the current directory) tests every package below DIR,
  each directory with a `.dx` file but for `testdata`, `vendor` and
  names that start with a dot or an underscore: every package is built
  and run by a process of its own, `-p N` at a time (the number of
  processors by default), and reported on one line in the order of the
  directories, with its output when it failed; with `-cover` the last
  line has the coverage of the profiles merged, which `-coverprofile`
  keeps. Without `-cover` the generated C is byte
  for byte what it was, and the objects of a coverage build have cache
  keys of their own. `-cover` composes with `-g`. The LLVM backend
  counts the same blocks: they are found from the syntax tree, the
  counters and the block table stay in the bridging C unit, where the
  generic instances already count, and the IR writes the same slots, a
  store in set mode and an atomic add in count mode. `deox build
  -cover -backend=llvm` and `deox test -cover -backend=llvm` (which
  builds the tests themselves as IR) give the profile the C backend
  gives for the same run, and a test holds the two to each other on a
  fixture.
- **Reproducible builds.** `deox build` writes the same executable,
  byte for byte, from the same sources with the same compiler and
  flags: in whatever directory, at whatever time, and whether the
  cache was cold or warm. A release build holds no path and no date:
  the generated C has no line directives, the runtime uses neither
  `__FILE__` nor `__DATE__`, and its panic trace names functions and
  no files. A debug build (`-g`) is for a debugger on the machine that
  built it and names its sources where they are, so it is the same
  only when built in the same place; `-g -trimpath` gives that up for
  a debug build that is the same everywhere: sources are named
  relative to the module's root, or to the directory of a lone file,
  the standard library's under `deox/std`, and the directory the
  generated C is compiled in is `.`. A debugger started at the
  module's root finds the sources, and a panic trace names them from
  there (`./main.dx:12`). The driver's tests build one program in two
  directories with two caches for each backend and compare. On macOS
  the linker signs a program under the name of the file it writes, so
  the driver has it write `a.out` and moves the file into place, and
  the comparison holds there too (docs/macos.md).
- **Hardened builds** (docs/hardening.md). A program for a hosted
  target is built with the exploit mitigations of
  `target.HardenFlags` and `target.HardenLDFlags`, whatever the C
  compiler defaults to: on Linux, the BSDs and macOS stack canaries,
  `-fstack-protector-strong` for the runtime and `-fstack-protector`,
  the one for arrays, for the program's units, whose accesses are
  checked; on the ELF systems a position-independent
  executable with full RELRO (`-z relro -z now`) and a stack that is
  not executable; on the same systems landing pads for indirect
  branches, `-fcf-protection=branch` (IBT) on amd64 and
  `-mbranch-protection=standard` (BTI and signed return addresses) on
  arm64; on Linux amd64 and arm64 stack clash probes, and in
  an optimised build `_FORTIFY_SOURCE=2`; on Windows ASLR with high
  entropy and DEP. The LLVM backend's functions carry the attributes,
  and its module the flags, that the IR's clang gives C compiled so,
  read from what it writes for an empty function. They
  lead the compiler's flags, so `$DEOX_CFLAGS` can take one back;
  `deox build -hardening=off` leaves them all out. A library
  (`-buildmode=c-archive`) gets the compile flags alone, `-fPIC`
  for `-fPIE`; a shared one (`c-shared`) the link's too, but for
  `-pie`; and the tests
  that `internal/testrun` builds get none.
- **CPU levels** (docs/simd.md, Targets). `deox build
  -cpu=x86-64-v2`, `-v3` or `-v4` lets an amd64 program use what that
  level of CPU has: `-march` for the C units and the runtime,
  `target-cpu` for the IR, in every cache key. Before `main` the
  program checks with `cpuid` that the CPU has every feature the
  compiler was told it may use, and panics naming the level and the
  first feature missing. Another target is refused. A wasi/wasm32
  build has WebAssembly's 128-bit vectors (`-msimd128`), and a build
  whose target has no vector registers (`-mgeneral-regs-only`) the
  lanes of the portable form. `@clones("x86-64-v3")` on a function
  (SYNTAX §16) compiles it for the baseline and for each level named,
  and a call runs the copy for the highest of them the CPU has, chosen
  before `main`; every copy gives the same result.
- **A program without a console** (docs/gui.md). `deox build -gui`
  links a Windows program for the GUI subsystem (`-mwindows`): no
  console opens when it starts, and what it prints goes nowhere. The
  flag is in the executable's cache key, and changes nothing for
  another system. A library (`-buildmode=c-archive`, `c-shared`) is
  refused it: the host's link decides.
- **Language server** (`internal/lsp`, `deox lsp`). The Language
  Server Protocol over standard input and output, with the JSON-RPC
  framing and the protocol's types written by hand, since the toolchain
  depends on nothing but Go's standard library. It is the compiler's own
  parser, checker and formatter behind another door: open buffers are
  laid over the files the checker reads, a document's package is
  checked from them a moment after each edit, and diagnostics, hover,
  definitions, references, completion, signatures, inlay hints and
  semantic tokens are read off what the checker recorded. A directory
  is checked as a package with its test files, or file by file when two
  of its files declare `main`. References and rename look through every
  package under the workspace folders and the document's module whose
  source mentions the name. A rename is checked before it is answered
  and refused, with the reason, when the name is declared outside the
  workspace, when a use of it is, or when the document's package would
  no longer check as it did. Code actions are the edits the compiler's
  messages spell out, and no others. A hover on a function ends with
  the capabilities it uses (§8.3). The setting `target` (`OS/ARCH`,
  default `$DEOX_OS/$DEOX_ARCH`, else the host) is the platform
  packages are checked for (§8.5), as `-target` is for a build and for
  `deox doc`. Messages are read ahead of the handler, so a request
  cancelled before its turn is not run. Positions are converted between
  the compiler's byte columns and the protocol's UTF-16 code units, and
  a message is read only up to 16 MiB.
- **Debugging** (`deox build -g`, C backend). The generated C carries
  `#line` directives, so gdb and lldb see the `.dx` source: `break
  main.dx:12` stops there, `next` and `step` move by source statement,
  and a backtrace shows `.dx` files and lines, for a task's stack as for
  any other, since a task's frames are ordinary C frames (§6.1). Every
  line of C written for a statement is on that statement's line; a
  function's prologue is on the line of its `fn`, the cleanups it runs
  when it falls off its end on its closing brace, and a task's entry on
  its `spawn`. What has no source (drop and equality helpers, cleanup
  handlers, instances of builtins) is on the lines of the generated C,
  which is kept with the runtime's sources under `debug/` in the cache
  so the debugger can show that too. The build is `-g -O0` with frame
  pointers: at `-Og` the C compiler still merges statements and answers
  "optimized out" for locals, and a debug build is for stepping.
  Functions go by their C names: `dxe_<package>_f_<name>`,
  `dxe_<package>_<Type>_m_<name>`, `dxf_...` for a generic instance.
  Locals go by their source name and a number, in order of declaration
  in the function, so `info locals` lists them and `print total_1`
  prints one; a local that owns something (a string, a list, anything
  with a destructor) is a field of the frame struct `f_`, next to its
  drop flag: `print f_.label_2`. Parameters are `p_<name>`, the
  receiver is `self`. A struct's fields are `m_<name>`, `print
  p_2.m_x`, and an enum is a `tag` and a union `u` with a member
  `v_<Name>` for each variant that has a payload, its fields `m_<name>`
  when they are named and `_0`, `_1` when they are not. No name of the
  program reaches the C compiler as it was written: the C library's
  headers define macros under names anyone might choose (`unix`,
  `linux`, `EOF`, `errno`, `stdout`, `st_atime`, `M_PI_2`), a different
  set on every system, and C has its keywords, so every name is behind
  a prefix of the generator's, or before a number. A local whose name
  does not start with a lowercase letter is `l_<name>_<n>` for the
  same reason. A string prints as its buffer, offset and
  length; `print *s.buf.data@s.len` shows the text. A debug build's
  frames are larger, so a program that recurses deeply may need
  `DEOX_STACK` or `DEOX_MAIN_STACK` raised (§6.1). The flags are part of the key every object is
  cached under, so debug and release builds share nothing. With
  `-backend=llvm` the IR carries its own debug information
  (`internal/cgen/llvmdebug.go`, `llvmdebug2.go`): a compile unit, a
  file per source file, a subprogram per function whose name is the
  source name (`main.parse`, `<closure 3>`, `<spawn 2>`) and whose
  linkage name is the IR symbol, and on every instruction the line of
  the statement it was emitted for, or of the call it belongs to when
  the statement spans several. It is compiled at `-O0` with frame
  pointers. So a debugger stops by file and line and by source name,
  steps by statement, and shows source names and lines in backtraces,
  for tasks too. Every parameter and local is described where it is
  kept, in a lexical block for the scope that declares it, under the
  C backend's name for it (`p_text`, `total_2`). A type is described
  by name: a typedef of the name the C unit gives it over a struct
  that is only declared, which the debugger completes from the C
  unit's description of the same struct; the C unit of a debug build
  mentions each such type in a function nothing calls so that it is
  described. The layouts are the same by construction (the unit's
  `_Static_assert`s), so values, arguments and locals show exactly as
  in the C backend, through the same scripts. A function's stack check
  and the settling of its parameters are on no line, and its prologue
  ends at one store on the line of its `fn`: a breakpoint on the
  function lands there, the arguments in place. The C the IR bridges
  to, the generic instances and the runtime, is debugged as in the C
  backend.
  The C names above are what the debugger's own commands take. So that
  a program can be read as its source, a debug build also says what the
  C compiler's debug information cannot (`internal/cgen/debuginfo.go`):
  a JSON text per unit in the section `.deox_debug` with the source
  type behind each C type name, a struct's fields, an enum's variants
  in tag order with their payloads, the source name of each function
  and the type behind each interface method table; on ELF a weak,
  typeless second symbol for every function with external linkage that
  is its source name, so `break main.parse` works; and an empty marker
  `<local>_in_` in the C block of each local kept in the frame struct,
  which has no scopes of its own. The scripts of `internal/debugger`
  read these. For gdb the script is in the program itself
  (`.debug_gdb_scripts`), loaded when the program is under gdb's
  `auto-load safe-path`, and `deox gdb-script` writes it to a file to
  `source`; `deox lldb-script` is lldb's, to `command script import`.
  They print every value as the source writes it (strings, lists,
  maps, sets, arrays, slices, enums by variant, structs by field,
  tuples, handles with their counts, channels with their waiters,
  function values, interface values with their dynamic type,
  durations and dates), name frames `package.function` and leave the
  runtime's out, list a frame's locals under their own names with the
  innermost of two in scope (`deox-locals`), set breakpoints by
  source name on every instance of a generic function
  (`deox-break`), and list the tasks (`info tasks`, `deox-tasks`):
  every live task found as the runtime's own dump finds them, by the
  owner word of each stack, with its state and what it waits on. In gdb
  `task N` shows a parked task's stack in place of the selected
  thread's, through an unwinder that gives the thread's innermost
  frame the registers the task was switched out with (x86-64 and
  arm64), so `bt`, `up` and the locals work in it, also on a core file
  left by a panic; lldb prints such a stack by its frame pointers.
  `runtime/deox.c` ends with the one table the scripts need that debug
  information does not hold, `dx_debug_layout`: the numbers behind the
  runtime's macros and anonymous enumerators, with a version.
  `docs/debugging.md` is the user's page.
- **Profiling.** Any program can be looked at while it runs, with
  nothing but its own executable and `deox`; none of it costs anything
  until it is asked for.
  *CPU.* `DEOX_CPUPROFILE=FILE` profiles a whole run, and
  `runtime.start_cpu_profile(path)` and `stop_cpu_profile()` a window of
  it. The runtime samples: a timer interrupts each of its threads 100
  times per second of CPU time the thread uses (`DEOX_CPUPROFILE_HZ`),
  and the signal handler records the stack it finds, so a task that
  waits is never sampled and a profile adds up to the CPU time used. On
  Linux the timers are one per thread (`timer_create` on the thread's
  CPU clock, the signal sent to that thread), because the one
  process-wide `ITIMER_PROF` hands its signal to whichever thread the
  kernel picks and merges signals still pending, which undercounts a
  program on many cores; elsewhere, and where a thread timer cannot be
  made, it is `ITIMER_PROF` (`DEOX_CPUPROFILE_TIMER=process` asks for
  it). A timer that fired more than once before its signal was taken
  counts for as many samples. The handler takes no lock and allocates
  nothing; it tells what the thread was doing from the interrupted
  stack pointer and reads only the current task's stack, between that
  pointer and its end: a worker with no task, or in the middle of a
  switch, is `runtime.scheduler`; C code called from a task is the
  leaf under a `runtime.foreign` frame, itself under the task's frames
  that made the call (the C frames in between are not walked); the
  timer and poller threads are `runtime.timer` and `runtime.poller`;
  what could not be attributed has buckets of its own
  (`runtime.unwalkable`, `runtime.lost_samples`,
  `runtime.other_threads`). How much of a stack a sample has depends on
  the build. With frame pointers (`deox build -profile`, which adds
  them to a release build, leaf functions included; `-g`) it is the
  whole stack; an arm64 build has them without being asked, except in
  leaf functions, whose caller a sample may then miss. A plain release
  build on x86-64 keeps none, and a signal handler cannot use the
  unwinder the panic trace uses (it may take the loader's lock), so
  there a sample is the function it was in, exactly, and the function
  the task was started with: the flat profile is right and the call
  tree has two levels. `-profile` is about 2 percent more instructions
  on the benchmarks (bench/RESULTS.md); it is the build to profile, and
  to run where a profile may be wanted.
  *Memory.* `DEOX_MEMPROFILE=FILE` records allocations: one in about
  every 512 KiB allocated (`DEOX_MEMPROFILE_RATE` bytes, the interval
  drawn from an exponential distribution as Go's is; 1 records all),
  with the stack that made it, and its release when that comes. Every
  allocation of the runtime and of generated code goes through one
  wrapper, whose cost with the profile off is a load and a branch. The
  profile is written when the program ends, and by
  `runtime.write_heap_profile(path)` at any moment before: per site,
  `alloc_space` and `alloc_objects` since the start and `inuse_space`
  and `inuse_objects` now, scaled from the sampled blocks to an estimate
  of all. A task's stack is not counted (it is pooled address space);
  the task is, as its descriptor.
  *Output.* Both are pprof's `profile.proto`, uncompressed, with the
  names already resolved by the panic trace's symboliser (§7.6):
  `package.function`, a file and line in a `-g` build, `<closure N>`
  and `<spawn N>` for what has no name, the C name for the runtime's
  functions, the library for an address outside the program. `deox
  prof FILE` prints the flat table, own and cumulative; `-tree` the call
  tree; `-collapsed` folded stacks for flamegraph.pl or speedscope;
  `-html OUT` a flame graph as one static page; `-sample NAME` picks
  among a heap profile's four values. `go tool pprof` reads the same
  file.
  *Tasks.* SIGQUIT makes the program print every task to standard error
  and carry on: running (on which worker), in a foreign call, runnable,
  or parked and on what (a channel send or receive with the channel's
  address, a select, a sleep, a descriptor, a WaitGroup, a mutex), each
  with its stack. `runtime.dump_tasks()` does the same from inside.
  `DEOX_TASKDUMP` names another signal (`USR1`, `USR2`, a number) or
  `0` for none; a program that subscribes to the signal itself with
  `os.notify` takes it over. The workers are stopped for the instant
  the stacks are copied. Without frame pointers a parked task's stack
  is read for return addresses instead, which finds every live frame
  and now and then one that has already returned; the dump says when
  it did so.
- **Valgrind.** A program runs under `valgrind` as any C program does,
  release or debug: the runtime registers every task stack with it
  (its client requests, a few instructions that do nothing outside
  valgrind, so no header and no flag is needed), and tells memcheck of
  the word a call writes when it enters a stack by a switch, to and
  from foreign code. When the main task returns, or on `os.exit`, the
  runtime stops its worker, poller and timer threads and joins them
  before it calls `exit`, so that exit handlers do not run under
  threads still at work and no thread is reported lost. A worker stops
  between two tasks; one that has not after a tenth of a second (a
  task inside a C call that blocks, a task that never parks) is left
  running and the process exits as before. The threads made for
  workers that foreign calls held (§6.2) are stopped and joined the
  same way. `valgrind
  --error-exitcode=1 --leak-check=full` on the examples and on the
  standard library's tests reports no error and nothing definitely
  lost. A panic aborts at once, with its threads as they are, so its
  report lists what the C library keeps for them as possibly lost.
- **Cross-compilation.** A build has a target, an operating system and
  an architecture written `OS/ARCH` as Go writes them: `deox build
  -target linux/arm64`, with `$DEOX_OS` and `$DEOX_ARCH` as the
  defaults and this machine as theirs. `check` and `emit` take the same
  flag; `test` runs what it builds and so refuses any target but this
  machine. `-with NAME`, or `-with A,B`, given once or more to `check`,
  `emit`, `build`, `run` and `test`, makes `with("NAME")` hold in the
  build conditions (§8.5); `deox test DIR/...` passes it to the test of
  each package, and the cache of `deox run` keeps a file's executables
  for different names apart. The language server and `deox doc` read a
  package as a default build does, with no name. The target selects the platform files and decides the build
  conditions (§8.5), which is all the compiler proper needs of it: the
  generated C and IR are the same for every target apart from what those
  files say, since `size` and pointers are 64 bits on all of them, which
  the code generator checks of the target and the runtime header asserts
  of the C compiler. The rest is the C toolchain. For this machine it is
  `$CC`, else `cc`, and naming this machine as the target changes
  nothing: the executable is the same bytes. A machine with neither
  and zig on `PATH` builds with `zig cc -target` this machine's triple,
  musl's where musl's loader is in `/lib`, and with no zig either the
  build fails saying what to install, or to build elsewhere with
  `-target` and copy the executable (docs/startup.md). For another target it is
  `$CC` when set (given `--target=TRIPLE` when its name contains
  `clang`, run as it is otherwise, as a cross gcc wants), else `zig cc
  -target TRIPLE` when zig is installed, because zig carries the C
  library of its targets, else `clang --target=TRIPLE`, which needs the
  target's headers and libraries from the system's cross packages or
  from `-sysroot DIR` (`$DEOX_SYSROOT`), passed as `--sysroot`, and
  links with lld when lld is installed and the target's own `ld` is not.
  The triples are `x86_64-linux-gnu`, `aarch64-linux-gnu`,
  `riscv64-linux-gnu` (rv64gc, lp64d), `arm64-apple-macos`, `x86_64-apple-macos`,
  `ARCH-unknown-openbsd|freebsd|netbsd`, `ARCH-w64-mingw32`,
  `ARCH-linux-android29`, `arm64-apple-ios15.0` and
  `arm64-apple-ios15.0-simulator`. iOS is built on macOS with Xcode's
  clang and the SDK of the device or of the simulator, through `xcrun
  --sdk iphoneos|iphonesimulator`, for iOS 15, also fixed; `deox test
  -target iossimulator/arm64` runs each test in the booted simulator
  through `xcrun simctl spawn`, which sees this machine's files, with
  the package's directory given as `$DEOX_TEST_DIR`. Android is built with the NDK's clang, from
  `$ANDROID_NDK_HOME`, for API 29 (Android 10), the first with ELF
  thread-local storage; the level is fixed (docs/mobile.md). Its
  executables and shared libraries link liblog, which a panic's
  message goes to as well as to standard error, and `deox test -target
  android/ARCH` runs each test through adb on the device or emulator it
  reaches, in a copy of the package's directory under
  `/data/local/tmp`.
  Windows is built with mingw-w64, since the generated C is GNU C and
  Microsoft's compiler does not read it: on Windows `$CC`, else `gcc`,
  else `clang` from `PATH`, there being no `cc`; for Windows from
  another system the cross gcc (`x86_64-w64-mingw32-gcc`) when it is
  installed, before zig and clang. Its executables are named `.exe`,
  link winpthreads and the compiler's support library in so that they
  need no DLL but the system's, and ask for a main thread stack of
  8 MiB. Only the C backend builds for Windows, and only x86-64
  (docs/windows.md). Linux has a second C library:
  `linux-musl/amd64`, `linux-musl/arm64` and `linux-musl/riscv64` are
  targets of their own (`x86_64-linux-musl`, `aarch64-linux-musl`,
  `riscv64-linux-musl`). The C library is in the
  target's name because it is in the triple, the sysroot and the
  objects: a musl object and a glibc object of the same unit must not
  meet in one link, so they must not share a cache key, and a spelling
  such as a separate flag would let them. It is not in file selection,
  where nothing depends on it. Before compiling for another target the
  driver compiles a three-line probe that includes the headers the
  runtime needs and checks that they are the target's own (a clang with
  no sysroot reads this machine's `/usr/include` for any target, which
  fails by luck for some and would silently link glibc for musl), and a
  failure there or at the link says what is missing (the compiler, the
  headers, the linker, the startup files and libraries) and how to
  provide it, before the compiler's own words. Every cached object is
  keyed by the target's name as well as the compiler and its flags, so
  one cache serves every target and none borrows another's objects.
  What the runtime needs of a target is declared in one header,
  `deox_os.h`: a context switch, memory for task stacks, a readiness
  poller, random bytes, process spawning, and the frames and names of
  a panic's trace. One file provides it for Linux, macOS and the BSDs
  (epoll or kqueue, an x86-64, arm64 or riscv64 switch, an ELF executable or
  `dladdr`); for Windows another does, together with the POSIX calls
  the rest of the runtime is written in, over Win32.
  Status: from Linux amd64, `linux/arm64` is built with clang, lld and
  the distribution's cross C library and every example's selftest runs
  the same under qemu's user-mode emulation as natively, under both
  backends; `linux-musl/amd64` is built against musl's headers and
  static libraries and runs. The macOS and BSD targets are checked,
  their file selection is tested, and nothing more: no SDK or sysroot
  for them has been tried, and the zig path is tested only as the
  command line it produces. `windows/amd64` is built with the
  mingw-w64 cross gcc: every example, and the test binary of every
  standard package, compiles and links (those that bind OpenSSL
  compile, there being no Windows build of it to link here), and
  the continuous integration runs on Windows what Linux built.

  What is supported, and how it is known:

  | Target | Built | Verified |
  |---|---|---|
  | `linux/amd64` | natively | run in CI: the whole suite |
  | `linux/arm64` | from `linux/amd64` (clang, lld) | cross-built, and run under qemu in CI; a native job runs when the repository is public |
  | `linux/riscv64` | from `linux/amd64` (clang, lld, or `riscv64-linux-gnu-gcc` as `$CC`) | cross-built, and run under qemu in CI by `TestCrossBuildRuns`: sum's, pipe's and sim's selftests and a panic's trace, under both backends (docs/targets.md) |
  | `linux/386` | from `linux/amd64` (clang, Debian's i686 cross C library and libatomic) | cross-built, and run natively in CI by `TestCrossBuildRuns`, through the cross C library's dynamic linker: the examples' selftests and a panic's trace, under the C backend (docs/targets.md, step 9) |
  | `linux/arm` | from `linux/amd64` (clang, lld, Debian's armhf cross C library) | cross-built, and run under qemu in CI by `TestCrossBuildRuns`: the examples' selftests and a panic's trace, under the C backend, which is the only one that builds for a 32-bit target (docs/targets.md, step 8) |
  | `linux-musl/amd64` | natively (`musl-gcc`) | built and run in CI |
  | `none/amd64`, `none/arm64`, `none/riscv64` | from `linux/amd64` (clang, lld) | objects linked with a host of system calls and run under qemu in CI by `TestFreestanding`, and booted as kernels under qemu's system emulators by `TestBoot`, riscv64's through OpenSBI (docs/freestanding.md, docs/targets.md) |
  | `none/arm`, `none/riscv32` | from `linux/amd64` (clang, lld, and the bare-metal gcc's libgcc for the host to link) | objects linked with a host of system calls and libgcc and run under qemu's user-mode emulation in CI by `TestFreestanding` (docs/targets.md, step 7) |
  | `darwin/arm64` | natively | run in CI for a push to the `platforms` branch (last run green at commit 533bdca), failing the workflow when it fails: build, check, the tests of every standard package, the examples' selftests; the driver's and the backends' Go suites weekly, reporting without failing the workflow (docs/macos.md) |
  | `freebsd/amd64` | natively, in a virtual machine | run in CI weekly: build, check, hello and a hundred tasks run repeatedly, the standard library's tests; reports without failing the workflow, and has not passed yet (docs/freebsd.md) |
  | `windows/amd64` | natively (mingw-w64 gcc or clang), and from Linux (mingw-w64) | run in CI for a push to the `platforms` branch (last run green at commit 533bdca), failing the workflow when it fails, natively and cross-built on Linux then run on Windows: build, check, a panic's trace, the tests of every standard package, the examples' selftests; the driver's Go suite and the backends' programs weekly, reporting without failing the workflow (docs/windows.md) |
  | `android/arm64`, `android/amd64` | from `linux/amd64` (the NDK's clang) | every example and a shared library built for both, and the tests of every standard package and the examples' selftests run in an x86-64 emulator, in CI; reports without failing the workflow (docs/mobile.md) |
  | `ios/arm64`, `iossimulator/arm64` | on macOS (Xcode's clang, through `xcrun`) | every example and a static and a shared library built for both, and the tests of every standard package and the examples' selftests run in an iPhone simulator, in CI; reports without failing the workflow (docs/mobile.md) |
  | `darwin/amd64` | not yet | type-checks, and its units compile to objects on a Mac; nothing is linked or run |
  | `linux-musl/arm64`, `linux-musl/riscv64` | from `linux/amd64` (zig cc, with the musl it carries) | cross-built and run under qemu by `TestCrossBuildRuns` where zig and qemu are installed, under both backends: sum's, pipe's and sim's selftests and a panic's trace; not in CI |
  | `freebsd/arm64`, `freebsd/riscv64`, `openbsd`, `netbsd`, `windows/arm64` | not yet | type-checks only (`deox check -target`); `TestCrossObjects` compiles their objects where clang has the system's headers (`-sysroot`), which CI does not |

  A job that reports without failing the workflow has not yet been
  seen to pass; its line says what it is meant to show.
- **Runtime** is small: task scheduler, stack allocator, channel
  implementation, cycle collector, panic/unwind support, and the allocator.
  No tracing collector, no write barriers, no safepoints.
- **Runtime status** (`internal/cgen/runtime`). The scheduler of §6.1
  and §6.2 is in: stackful tasks on mmap'd stacks with a context switch
  in assembly (arm64 and x86-64), a pool of worker threads sized to the
  machine, tasks that park on channels and are readied by whoever
  completes the operation, unbuffered channels that rendezvous, and a
  `select` that waits on all its channels with the uniformly random choice
  of §6.4. Readiness is integrated: a poller thread on kqueue (BSD, macOS)
  or epoll (Linux) wakes tasks that parked on a socket, so a task waiting
  on the network costs no thread; the `net` package (listen, accept, dial,
  read, write) is built on it. Still standing in for the design: reads of
  regular files are plain blocking calls (they are always ready to the
  poller anyway) and a count goes atomic per object when it first crosses
  a task. Foreign calls are as designed: a call to an `extern "c"`
  function, direct or through a pointer, runs on the worker thread's own
  stack (8 MiB), and a callback from C into generated code moves back
  onto the task's stack for its duration, nesting either way; a callback
  cannot park, so a channel, timer or socket operation inside one is a
  panic. A worker that a foreign call holds is given another thread
  (§6.2): its queues are an object of their own (`dx_proc`), its
  thread another (`dx_worker`), and the monitor that moves the first
  between threads runs on the timer's thread, woken by a push that
  finds no worker idle. One blocking call is kept off the workers
  another way: a host name is looked up by
  the system's resolver on a helper thread (eight at most, each gone
  when no lookup is left) while the task parks, because a stop channel
  ends that wait and lets the late answer be dropped, which a call
  made on the task's own thread could not offer. Stacks are as designed: slabs without guard pages, overflow caught
  by the prologue check every generated function starts with, 64 KiB
  below the limit kept for the runtime's own frames. The check reads no
  thread-local: stacks are a power of two in size and aligned to the
  default size, so the base of a default stack is the stack pointer
  masked, which stays right after a task
  moves to another thread while a caller holds a cached thread-local
  address (a C compiler at -O1 does exactly that). That is also why a
  larger stack does not get a limit of its own in a thread-local or in
  the task: generated code has nowhere safe to read it from. The mask
  stays global, and the stride boundaries it finds inside a larger
  stack are told from its end by `dx_stack_strip`, a few instructions
  of assembly around a C function that reads the current task afresh.
  It returns with every general register as it found it, and its
  callers are told so (clang's `preserve_most` in C and in the IR; on
  x86-64 under gcc, which has no such convention, the call is made in
  inline assembly below the red zone), so the code of a function up to
  the branch is what it was when the check could only panic: nothing
  is saved or moved on account of a call the default path never makes.
  Two exceptions: under gcc on arm64 it is an ordinary call, and under
  clang on arm64 a function with floating-point parameters keeps them
  in callee-saved registers across it. Stacks do not grow:
  a task costs one resident page (16 KiB on Apple Silicon, 4 KiB on
  Linux) for as long as it lives, against about 3 KiB for a goroutine,
  and a hundred thousand parked tasks are 1.6 GiB on macOS. Growth was
  weighed and declined. Copying stacks, Go's answer, is impossible
  under a C backend, whose code holds raw pointers into frames.
  Segmented stacks, which Go and Rust both abandoned, would need
  segments smaller than a page to save anything on macOS, and the
  prologue check can only promise a fixed margin below the stack
  pointer: frames of the runtime's own C functions and of generated
  functions with large locals are unknown to it, so a 2 KiB margin
  inside a 4 KiB segment would turn those into silent corruption where
  today's 64 KiB margin in 256 KiB absorbs them. What is done instead:
  stacks of finished tasks are reused, and once the free pool holds
  more than a burst needs the pages of further ones are given back to
  the OS with madvise, so a storm's peak does not stay resident. The
  run queue is as designed too: a next-slot and a ring per worker, a global queue, and
  stealing between workers, from the ring at once and from the next
  slot after a grace (§6.2), so a hand-off between two tasks stays on
  one thread, a spawn storm spreads, and a task readied by one that
  computes on is run elsewhere. Timers are in: `time.sleep` parks the task on the timer thread's
  heap and the task is readied when its deadline passes;
  `time.sleep_or(d, stop)` waits on the timer and on a channel at once
  and takes itself off the heap when the channel ends the sleep, which
  is what `time.timer(d)` with its `stop()`, a Ticker's `stop()` and a
  context's deadline are made of, so a timeout that is called off holds
  nothing until its time. `time.after(d)` has no handle to stop it by
  and sleeps all of d.
- **Platforms exercised**: macOS arm64 natively; Linux arm64 and Linux
  amd64 in Docker (`scripts/linux-test.sh`), which covers the epoll poller
  and both context switches. OpenBSD is a target that has not been
  built yet; the runtime was audited for it: task stacks are mapped
  with `MAP_STACK`, which its kernel requires of any memory a stack
  pointer points into; the poller is kqueue as on macOS; thread-local
  storage, `clock_gettime`, `madvise(MADV_FREE)`, `sched_yield` and the
  assembly symbol names (no underscore prefix) are all as OpenBSD has
  them; nothing uses `pthread_getattr_np`, `memmem` or epoll outside
  Linux. What remains is to run it there, raise or lower the default
  stack size against the data-size limit, and watch the storm's
  mappings against the per-process limit.

## 11. Semantics reference

The sections above give the design and the reasons for it. This one
states, in one place and without the reasons, the rules a second
implementation needs and that the design leaves implicit: the ones C,
Rust and Go each write down and that deox had only in its compiler.
Where the compiler does not yet do what a rule says, the rule says so
and docs/spec-audit.md has the program that shows it.

### 11.1 The types

Every type of the language, by kind. Size and alignment are given where
the language fixes them; everywhere else the layout is the
implementation's (§11.20).

| Type | What it is | Size | Default (§11.2) |
|---|---|---|---|
| `bool` | `false` or `true`, not a number | 1 | `false` |
| `i8 i16 i32 i64 i128` | two's complement signed integers | 1, 2, 4, 8, 16 | `0` |
| `u8 u16 u32 u64 u128` | unsigned integers | 1, 2, 4, 8, 16 | `0` |
| `int` | signed, 64 bits, distinct from `i64` | 8 | `0` |
| `uint` | unsigned, 64 bits, distinct from `u64` | 8 | `0` |
| `size` | unsigned, 64 bits: lengths, indices, capacities | 8 | `0` |
| `offset` | signed, 64 bits: differences, file offsets | 8 | `0` |
| `f32 f64` | IEEE 754 binary32 and binary64 | 4, 8 | `0.0` |
| `f16 bf16` | IEEE 754 binary16, and bfloat16 (docs/f16.md) | 2, 2 | `0.0` |
| `rune` | a Unicode scalar value, 0 to 0x10FFFF less 0xD800 to 0xDFFF | 4 | `'\0'` |
| `string` | immutable bytes, UTF-8 by convention (§5) | — | `""` |
| `bytes` | immutable bytes that are not text (§5) | — | empty |
| `strbuf` | a growable builder of text, one owner | — | empty |
| `()` | the unit type, one value, `()` | 0 | `()` |
| `never` | no value: the type of `return`, `break`, `continue`, `panic(...)` | — | none |
| `[N]T` | N elements of `T` in place; N a literal or a constant parameter | N × size of `T` | each element's |
| `[]T` | a borrowed view of consecutive elements (§2.2) | — | none |
| `(T, U, ...)` | a tuple of two or more elements | — | each element's |
| `struct` | named fields, declared | — | each field's, when every field has one |
| `enum` | one of its variants, each with or without fields | — | none, except `Option` |
| `Option[T]` | `Some(T)` or `None` (prelude enum) | — | `None` |
| `Result[T, E]` | `Ok(T)` or `Err(E)` (prelude enum) | — | none |
| `List[T]`, `Map[K, V]`, `Set[T]`, `OrderedMap`, `Deque`, `Heap` | prelude collections, owned | — | empty |
| `ref T`, `ref mut T` | counted handles (§2.3) | one word | none |
| `weak T`, `weak mut T` | non-owning handles | one word | none |
| `chan T` | a channel handle (§6.4) | one word | none |
| `fn(A, ...) -> R` | a function value, a named function or a closure | — | none |
| an `interface` | a value of any type with the methods (§3.1) | — | none |
| `*T`, `*mut T` | raw pointers, inside `unsafe` only | one word | none |
| `extern "c" fn(...) -> R` | a C function pointer | one word | none |
| `type T = U` | a distinct type over `U` (§3.3) | that of `U` | that of `U` |
| `Secret[T]` | an integer `T` that only constant-time code may touch (§4.6) | that of `T` | that of `T` |

There is no type of one element in parentheses: `(T)` is `T`. There is
no anonymous struct, no union, no directional channel type and no
pointer to a borrow. C's types are in the `ffi` package (§9).

The **markers** are properties computed from what a type holds, never
declared (§3.1, §6.3):

- `trivial`: plain bits, copied by assignment and by passing, with no
  `.copy()` written: the numbers, `bool`, `rune`, `()`, raw and C
  function pointers, and arrays, tuples, structs and enums made only of
  trivial types and declaring no `drop`. Everything else moves. A slice
  is copied like a trivial value but stays a borrow.
- `copyable`: has `.copy()`. Every type is, except one with a `drop`
  and one that holds a non-copyable type. Copying a handle copies the
  handle; copying a collection copies its elements.
- `equatable`, `ordered`, `hashable`: §11.6.
- `shareable`: may cross to another task (§6.3).
- `numeric`: the built-in number types and types declared over them,
  except `Secret[T]` (§4.6).
- `float`: `f16`, `bf16`, `f32`, `f64` and types declared over them,
  without a unit. It implies `numeric`, so a `float` parameter has all
  that a `numeric` one has; generic code over it is code for the float
  types only, such as std/math/complex's elementary functions.
- `ring`: `+`, `-`, `*`, unary `-` and their compound assignments on
  `T`, and the functions `T.zero()` and `T.one()`; `field` adds `/`. The
  built-in numbers without a unit are rings and the floats fields
  (`int.zero()`, `f64.one()` are the constants); an integer is no
  field, as its `/` truncates. A type of the program's own is a ring
  when it has `add`, `sub`, `mul` and `neg` in the operator's shape
  (§3.1) and `fn T.zero() -> T` and `fn T.one() -> T`, and a field when
  it also has `div`, which a `field` body takes as an exact division:
  `rational.Rational` is one. `bigint.Int` is a ring and no field: its
  quotient would truncate, as an integer's does, so it has no `div` and
  no `/`, and names each quotient by how it rounds, `div_trunc`,
  `div_floor`, `div_euclid` and `div_ceil`.
  `decimal.Decimal` is not, as its `add` can fail. `numeric` implies
  `ring` and `float` implies `field`. A body bounded by `ring` alone
  has no literals, `T.zero()` is written for `0`, and each instance
  compiles the built-in operator where `T` is a number and the method
  call where it is a type of the program's own.
- `formattable`: what an f-string interpolates (SYNTAX §19).

### 11.2 Default values

There are no zero values in the sense of Go: a variable is given a
value when it is declared (§11.3), and a struct literal names every
field. A default value is asked for, by `T()` or by an array literal
with fewer elements than its length, `[4]u8{}` and `[4]u8{1, 2}`, the
missing ones taking the default. A type has a default when the last
column of §11.1 gives one: the numbers are zero, `bool` is false, a
`rune` is U+0000, a string, a `bytes`, a builder and a collection are
empty, `Option[T]` is `None` whatever `T` is, and an array, a tuple or
a struct has one when each of its elements or fields has one, made of
theirs. Asking for the default of any other type is an error that
names the element without one. A default is a valid value of its type
in every respect: dropping it, copying it and matching on it behave as
for any other value.

Implementation status: not yet. The default is emitted as zeroed
memory, which is right for the scalars and wrong elsewhere: a zeroed
`Option` reads as `Some(0)`, since `Some` is variant 0, and a zeroed
string inside a struct, a tuple or an array is not a valid string.

### 11.3 Declarations and definite assignment

`let name = e` and `let name: T = e` bind a value that is never
assigned again. A `let` has a value, always.

`let mut name = e` and `let mut name: T = e` bind a variable. `let mut name: T`,
with the type and no value, declares a variable that is not yet
assigned: every path from the declaration to a read of it must assign
it first, as a branch of an `if` or every arm of a `match` may. Reading
it where some path has not is an error, at the read, that names the
path. A variable that is moved from is unassigned again until it is
assigned, under the same rule (§2.1).

A package-level `let` or `let mut` has a value written or is an `@embed`,
and a `const` has a value written;
the order in which those values are computed is §11.17.

Implementation status: in, but the error for a read of a variable never
assigned is the one for a moved variable, "x was moved at line N",
which names the declaration as the move.

### 11.4 Scope

Scopes nest, from the outside in:

1. the universe: the built-in types, `true`, `false`, `nil`;
2. the prelude's exports (§8);
3. the package: every package-level declaration of every file of the
   package, and every import of every file. An import is visible in all
   the package's files, not only the one that writes it, unlike Go;
4. a function: its type parameters, its receiver and its parameters,
   which share one scope with the top level of the body;
5. each block, each arm of a `match` or `select` with its bindings,
   the body of a `for` with its variable, the branch of an `if let` or
   a `while let` with its bindings.

A name declared in an inner scope hides the same name outside it. Two
declarations of one name in one scope are an error, so `let x = 1` and
then `let x = x + 1` in the same block is refused, as is a local of a
function's body named like one of its parameters. Inside a package,
package-level names may be used before the line that declares them,
except in the initialisers of package-level values (§11.17). Where a
type is written, a name means the nearest type of that name (§8). An
unused local or import is not an error; an unused value is (§11.22).

### 11.5 Type identity and implicit conversions

Two types are identical when they are the same named type with
identical type arguments, or the same built-in constructor with
identical parts: arrays of the same length, slices, tuples of the same
arity, handles, channels, raw pointers, and function types with
identical parameter types and modes, result, `borrow` result,
`extern` and variadic part. A named type is never identical to what it
is declared over (§3.3). Type parameters are invariant.

A value of one type is used where another is wanted only in these
cases, which are all there are:

1. an untyped constant, where its value fits the type wanted (§4.2,
   §11.12);
2. a literal, array, tuple, string, closure or variant written where a
   named type over its type is wanted (§3.3);
3. a variant written bare where its enum, or an `Option` or `Result`
   of it, is wanted (SYNTAX §6);
4. an array or a `List` passed to a borrowed `[]T` parameter (§3);
5. a value whose type has an interface's methods, where the interface
   is wanted (§3.1);
6. a named function where a function type is wanted (SYNTAX §15), and
   a top-level function with C's representation where an `extern "c"`
   function pointer is (§9);
7. an expression of type `never`, anywhere;
8. an ASCII rune literal where a `u8` is wanted (§5.1);
9. a value of an integer type `T` where a `Secret[T]` is wanted (§4.6).

There are no others: no widening, no conversion of a number to a
float or of a `bool` to a number, no conversion of `T` to `Option[T]`.
Every other change of type is a conversion, written `x as T` (§11.11).

A closure captures by borrow when it is passed to a borrowed
parameter and by move everywhere else, a `let` included (§2.9). What
it captures by move is its own: an assignment to a captured variable
changes the closure's copy, not the variable it was taken from.

Implementation status: in, except that an assignment to a variable
captured by move is accepted silently; it should be an error that says
the variable outside will not change.

### 11.6 Equality, ordering and hashing

| Type | `==` `!=` | `<` `<=` `>` `>=` | hashable |
|---|---|---|---|
| numbers, `bool`, `rune` | yes; floats by IEEE 754 | numbers and `rune`; not `bool` | yes; floats as §8.2 hashes them |
| `string`, `bytes` | bytewise | bytewise | yes |
| `()` | yes | no | yes |
| arrays, tuples | element by element, when the elements have it | no | when the elements are |
| `List[T]` | element by element | no | no |
| `Option`, `Result`, user enums | variant, then payload, when the payloads have it | no | when the payloads are |
| structs | field by field, when every field has it, or `equals()` | only with `compare()` | when every field is, or with `hash()` |
| `Map`, `Set`, handles, channels, function values, interfaces | no (`equals()` on an interface's type does not give the interface `==`) | no | no |

Comparing a value with a variant that carries nothing tests the
variant alone, whatever the rest holds (§3.1). Equality on floats is
IEEE's: `NaN` is not equal to itself, and an aggregate holding one is
not equal to itself either. `<` and its kin take two operands of the
same type and give a `bool`; they associate left, so `a < b == c`
compares a `bool` with `c`. There is no comparison of handles by
identity; a program that needs one compares a field it gives each
object.

### 11.7 Recursive types

A type may not contain itself by value, directly or through other
types held by value: a field, a tuple or array element, a variant's
payload, an `Option` of it. It may contain itself behind anything that
is a handle or a heap allocation: `ref`, `ref mut`, `weak`, `List`,
`Map`, `Set`, a channel, an interface. `struct Node { next:
Option[Node] }` is an error that says to write `Option[ref Node]`.

Implementation status: not yet. The checker accepts such a type and the
C compiler then refuses it.

### 11.8 Method calls and interfaces

A method is declared in the package of its receiver's type, with a
receiver mode: borrowed, `mut` or `own`. At a call `x.m(...)`:

- a borrowed receiver borrows `x`, whatever `x` is;
- a `mut` receiver needs `x` to be a place the caller may change: a
  `let mut` variable, a `mut` parameter, a field or an element of one, or
  a temporary; the call writes no `&`. Through a `ref mut` handle it
  changes the object; through a `ref` it is refused;
- an `own` receiver moves `x`, or copies it when it is trivial;
- a method is found through a handle with nothing written: `h.m()` on
  a `ref T` is `T`'s `m`.

A call looks for a method of that name first, then for a field that
holds a function (SYNTAX §6). On a generic type the receiver's brackets
declare the type's parameters under new names: `fn (b: Box[T]) m()`.
There are no methods for one instantiation, `fn (b: Box[int]) m()`
declaring a parameter named `int`.

A type satisfies an interface when it has each of the interface's
methods with the same name, parameter types and modes, and result, and
a receiver that fits the mode the interface asks for: a borrowed
receiver fits `fn m()` and `fn m(mut)`, a `mut` receiver fits only
`fn m(mut)`, and an `own` receiver fits only `fn m(own)`. A method that
is not `pub` belongs to its package: it satisfies interfaces declared
in that package and no other, so that a private method cannot be
called from outside through an interface.

Implementation status: in, except the last rule: an unexported method
satisfies an interface declared in another package today.

An exported function may name an unexported type in its signature;
callers outside use values of it and its `pub` methods and fields but
cannot name it. Struct fields are private unless `pub`, and a struct
literal outside its package needs every field visible.

### 11.9 The methods behind operators

| Operator | Method | Signature on a type `T` |
|---|---|---|
| `==`, `!=` | `equals` | `fn (a: T) equals(b: T) -> bool` |
| `<`, `<=`, `>`, `>=` | `compare` | `fn (a: T) compare(b: T) -> int`: negative, zero or positive as `a` is below, equal to or above `b` |
| a `Map` or `Set` key | `hash` | `fn (a: T) hash() -> u64`, with `a.equals(b)` implying `a.hash() == b.hash()` |
| `+ - * / %` | `add sub mul div rem` | `fn (a: T) add(b: T) -> T` (§3.1) |
| unary `-` | `neg` | `fn (a: T) neg() -> T` |
| `{x}` | `format` | `fn (a: T) format() -> string` |

A method with one of these names and another signature is not an
operator method, and using the operator says which signature it needs.

Implementation status: in, except that the checker only tests that
`equals` and `compare` exist; another signature reaches the C compiler.

### 11.10 Arithmetic

The operands of a binary arithmetic or bitwise operator have one type,
the result's, except the count of a shift (below). On integers:

- `+`, `-`, `*` trap when the true result does not fit (§4.3).
- `/` truncates toward zero: `-7 / 2` is -3. `%` is the remainder of
  that division, so `(a / b) * b + a % b == a` and the remainder takes
  the sign of the dividend: `-7 % 2` is -1, `7 % -2` is 1. A divisor
  of zero traps for both. `T.min / -1` traps; `T.min % -1` is 0.
- `&`, `|`, `^` and `~` operate on the two's complement bits.
- `x << n` and `x >> n` take a count of any integer type. A count that
  is negative, or not below the width of `x`'s type, traps. `<<` drops
  the bits shifted out and never traps otherwise, as in C, Rust and
  Go: it is a bit operation, and `u64.checked_mul(x, 1 << n)` is the
  arithmetic form. `>>` is arithmetic on a signed type, filling with
  the sign, and logical on an unsigned one.
- Unary `-` on an unsigned type is an error; there is no unary `+`.

On floats, `+ - * /` are IEEE 754 operations in round-to-nearest-even,
never contracted (§4.3), and never trap: a division by zero is an
infinity or a NaN, NaN propagates, and the sign of zero is kept. `%`
is not defined on floats; `math.fmod` is. There is no access to the
floating-point environment: rounding mode and exception flags are
always the defaults.

`&&` and `||` take `bool` operands and evaluate the right one only
when the left does not decide (SYNTAX §14). `!` is on `bool` only.

### 11.11 Conversions

Every conversion is written. `x as T` converts to `T`:

| From → to | Rule |
|---|---|
| integer → integer | exact; traps when the value does not fit |
| integer → float | rounds to nearest even; a value beyond the float's range is an infinity; never traps |
| float → integer | truncates toward zero, then traps when the truncated value does not fit or the source is NaN: `255.9 as u8` is 255 and `-0.9 as u8` is 0 |
| `f64` → `f32` | rounds to nearest even; a finite value beyond `f32.max` becomes an infinity, NaN stays NaN |
| `f32` → `f64` | exact |
| `f16`, `bf16` → `f32`, `f64` | exact |
| float or integer → `f16`, `bf16`; `f16` ↔ `bf16` | rounds once, to nearest even, from the source's exact value (not through `f32` first, which would round twice); a finite value beyond the range is an infinity |
| `bool` → integer | 0 or 1 (§4.4) |
| integer → `rune` | traps outside the scalar values (§11.1) |
| `rune` → integer | the code point, checked like any integer conversion |
| fieldless enum → integer | the ordinal (§3.2) |
| `U` ↔ `type T = U` | a move (§3.3) |
| `string` ↔ `bytes` | `strings.to_bytes(s)` and `strings.from_bytes(b)`, not `x as T` (§5.1) |

Anything else, `x as bool`, `n as string`, `r as string`, a pointer to an
integer, is an error; text is made with f-strings or `strings`. The
non-trapping forms are `T.truncate(x)` for integers, `T.saturate(x)`
for integers and floats (NaN to zero), and `T.from_ordinal(n)` for
enums (§3.2, §4.4).

A constant converted is checked when the program is compiled: an
untyped float constant never becomes an integer, `2.0 as int` and `let
n: int = 1e3` included, and an integer constant becoming a float is
rounded to the nearest, `let f: f64 = 9007199254740993` being
9007199254740992.

Implementation status: in, except that the float to integer bound is
checked before the truncation (`-0.9 as u8` traps) and that integer to
`rune` accepts any value.

### 11.12 Constant expressions

A **constant expression** is made of untyped literals (integer, float,
rune), the names of package-level `let`s whose initialiser is one, the
limits `T.max`, `T.min` and `T.epsilon`, parentheses, unary `-` and
`~`, the binary arithmetic, bitwise and shift operators, and the
comparisons between them. It is evaluated when the program is compiled
with the exact arithmetic of §4.2, in every context the expression
stands in, a `bool` one included, and an error in it (a division by
zero, a shift count out of range, a value that does not fit where it
lands) is a compile error, never a trap.

An untyped constant takes its type from where it is used; with nothing
to say, an integer constant is an `int`, a float constant an `f64`, a
rune constant a `rune`. A named constant, `let K = 1 << 20`, has the
type it was given or took, and is no longer untyped; `let M: u8 = 200`
makes `M + 100` an addition of `u8`s, which does not fit. A rune
constant is one character: there is no arithmetic on runes, so `'a' +
1` is refused and the way is `('a' as u32 + 1) as rune`. A rune constant
outside the scalar values is an error.

Implementation status: not yet in full. Constants are folded only where
they land in a number: in a `bool` context, `1 << 70 > 0` is computed at
run time and traps. A named constant does not take part in the exact
arithmetic, and a rune constant is not range-checked.

### 11.13 Ranges and `for`

`lo..hi` and `lo..=hi` are written in three places only: as what a
`for` walks, as the index of a slice expression (`xs[1..n]`, `xs[..]`,
`xs[k..]`), and as a pattern (SYNTAX §8). A range is not a
value: it is not bound to a name, passed or returned. Its type is the
type of its bounds, which have one type, `size` when either is a
length.

`for v in lo..hi` runs `hi - lo` rounds, none when `lo >= hi`;
`lo..=hi` runs `hi - lo + 1`, none when `lo > hi`, and ends after
`hi` without computing `hi + 1`, so `0..=u8.max` is 256 rounds.

`for` walks: a range; an array, a slice or a `List`, each element
borrowed; a `Map` or `OrderedMap`, `(key, value)` pairs borrowed; a
`Set`, members borrowed; a channel, values received and owned until it
is closed and empty; `fields[T]` (§3.1); any value with a method
`next(mut) -> Option[T]`, each `T` owned. A string is not iterable:
`strings.runes(s)` and indices are. The loop variable is fresh in each
round and cannot be assigned. What the loop walks is borrowed for the
loop (§2.9).

Implementation status: not yet. `..=` up to `T.max` never ends, and the
checker accepts a range bound to a name, which code generation then
fails on.

### 11.14 Drop order and `defer`

When a scope ends, what it owns is dropped, and its `defer`s run, in
the reverse of the order they were declared, interleaved: a `defer`
written after `let a` and before `let b` runs after `b` is dropped and
before `a` is. This is true on every exit: falling off the end,
`return`, `break`, `continue`, `?`, and a panic's unwinding (§7.6).

- A struct drops its fields in declaration order, after its own `drop`
  has run; a tuple and an array drop their elements first to last; a
  `List` its elements first to last; an enum the fields of the variant
  it holds, in order.
- An assignment drops the value it replaces when the assignment
  happens, after the right side is evaluated.
- `let _ = e` and a `_` in a destructuring pattern drop what they match
  at once.
- A temporary is dropped at the end of its statement (§2.9).
- A value moved out is not dropped where it was.

A `defer` or `errdefer` statement is run as it is written when the
scope exits: its operands are read then, not when the `defer` is
reached, so `let mut x = 1; defer print(f"{x}"); x = 2` prints 2. This is
where deox departs from Go. What a pending `defer` names is borrowed by
it until it runs: such a variable may be assigned but not moved from.

A panic while unwinding, in a destructor or a `defer`, prints its own
message and aborts the process at once. `os.exit(n)` ends the process
without running a `defer` or a destructor.

Implementation status: in, except the rule on moves: a variable named
by a pending `defer` can be moved, and the `defer` then reads what was
dropped.

### 11.15 Program execution

A program is a package with a function `main`, which takes no
parameters and returns nothing or `Result[(), E]`. Before `main` runs,
every package-level value of the program is initialised (§8, §11.17).
The process ends:

- with status 0 when `main` returns, or returns `Ok`;
- with status 1 when `main` returns `Err(e)`, after printing `error:`
  and `e.message()` on standard error, through the whole context of a
  boxed `Error` (§7.3);
- by `SIGABRT`, after the panic's message and trace (§7.6), when any
  task panics;
- with status `n % 256` when a task calls `os.exit(n)`.

When `main` returns, the process ends whatever the other tasks are
doing: they are not waited for, and nothing of theirs is dropped. A
program that must wait for its tasks waits for them, in a task scope
(§6.1), with a channel or with a `sync.WaitGroup`.

Implementation status: in, except that an `E` other than `Error` prints
`error` alone, without its `message()`.

A **script** is a file whose first line is `#!`, such as
`#!/usr/bin/env deox`, built on its own. Statements may stand at its
top level, among its declarations: they are the body of a `main` the
compiler writes, `fn main() -> Result[(), Error]`, in the order they
stand, ending in `return Ok` when the last of them falls through. So
`?` works on any error at the top level, and an error that reaches it
is printed and ends the script with status 1, as above.

- A top-level `let` or `let mut` of a script is a local of that `main`:
  it may hold any type and its value may use `?`. A function of the
  script does not see it, and the error says to pass the value as a
  parameter; a closure within the top level does.
- Declarations stay declarations, visible everywhere, a `const` among
  them. A script with statements has no `fn main` besides; a `#!` file
  with no statement is an ordinary program.
- A script is a package of its own: one with statements, checked with
  other files of its directory or imported, is an error. A file that
  is not a script and has a statement at the top level is told to put
  it in `fn main` or to make the file a script, with the edit that
  adds the `#!` line.
- `deox FILE ARG...` is `deox run FILE ARG...` for a `.dx` file, and
  for a file of any other name that starts with `#!` and is not named
  as a command is, so that a script installed as
  `/usr/local/bin/backup` runs through its `#!` line.

Implementation status: in.

### 11.16 Runtime panics

These are all the conditions that panic in safe code, with the message
that opens the report (§7.6):

| Condition | Message |
|---|---|
| index outside an array, a slice, a `List` or a string | `index out of range` |
| slice bounds outside, or reversed | `slice bounds out of range` |
| `m[k]` read on a key that is not there | `key not found` |
| `+ - *` or negation that does not fit | `integer overflow in OP` |
| integer division or remainder by zero | `division by zero` |
| `T.min / -1` | `integer overflow in /` |
| shift count negative or too large | `shift count out of range` |
| `x as T` that does not fit, NaN to an integer | `value does not fit in conversion` |
| send on a closed channel | `send on closed channel` |
| closing a closed channel | `close of closed channel` (not yet: see below) |
| every task waiting and nothing able to wake one | `every task is waiting, and nothing can wake one: a deadlock` |
| a change through one handle while a borrow through another lives (§2.9) | `exclusivity violation: ...` |
| `copy()` of a lent interface value whose type cannot be copied (§3.1) | `copy of an interface value that borrows a value whose type cannot be copied: ...` |
| a `sync.WaitGroup` count below zero | `wait group count went negative` |
| a C callback that would wait | `a callback from C cannot wait: ...` |
| no memory for a new task's stack | `cannot allocate a task stack` |
| stack exhausted | `stack overflow` |
| memory exhausted | `out of memory` |
| `panic(msg)`, `x or panic(msg)`, `assert(c, msg)` | the message given |

Implementation status: in, except two: closing a closed channel does
nothing, and a program whose only task is `main`, waiting on a channel
no one else holds, hangs instead of reporting the deadlock. A frame
larger than the stack's guard margin (64 KiB) is not probed, so it
overflows the stack without the `stack overflow` panic.

### 11.17 Initialisation inside a package

§8 orders packages: a package is initialised after everything it
imports, and two packages that do not import each other in any order.
Inside a package, the package-level values are initialised in the
order of their files' names, bytewise, and in each file in the order
they are declared. A value that is static data or a constant (§8) is
there before any initialiser runs.

An initialiser may read only values initialised before it: one
declared above it in its file, or in a file whose name sorts before.
It may call functions, and what those functions read, through any
chain of calls, is held to the same rule. A read of a value not yet
initialised is a compile error that names the value and the chain of
calls that reaches it. There is no `init` function; a value whose
initialiser has to do work calls a function.

Implementation status: not yet. Only a read written in the initialiser
itself is refused; one through a function reads memory that is not yet
a value of its type.

### 11.18 Memory model

A task sees its own operations in the order written. Between tasks,
an operation is ordered before another, and so is seen by it, only
through one of these edges:

- `spawn` is before the start of the task it spawns;
- a send on a channel is before the receive that takes that value
  completes;
- `close` of a channel is before a receive that yields `None` because
  of it;
- a receive from an unbuffered channel is before the send it pairs
  with completes;
- `sync.Mutex`: the end of one `lock` call's closure is before the
  start of the next one's;
- `WaitGroup.done()` is before the return of the `wait()` it releases;
- `sync.Once`: the call that runs is before every call's return;
- `sync.atomic` operations are sequentially consistent with each
  other.

Safe code cannot race on owned data: a value is in one task at a time
(§6.3). The one place two tasks reach the same memory without one of
these edges is a package-level `let mut` of a trivially copyable type
(§8). Each machine word of it is read and written atomically, with no
ordering, so a reader sees for each word some value that was written to
it, and a value of several words may mix two writes; nothing is
undefined, and a program that needs more uses a channel, a lock or an
atomic.

Implementation status: not yet. A package-level `let mut` is an ordinary C
global, and a race on it is undefined behaviour for the C compiler,
which hoists a load out of a loop that waits on another task's store.

### 11.19 Unsafe code

Inside `unsafe`, and only there, a program may: dereference a raw
pointer `*p`, read and write a field through one, `p.f`; take `&x` as a
raw pointer; write `nil` and compare a pointer with it; call an
`extern` function or a C function pointer; and convert pointer types
with `ffi.as_ptr` and `ffi.as_void`. There is no pointer arithmetic, no
indexing of a pointer and no conversion between a pointer and an
integer: an array is passed as a pointer to its first element and a
length, and a C helper does what more is needed.

The behaviour is undefined, and the language promises nothing about
the rest of the program, when unsafe code: dereferences a pointer that
is `nil`, dangling, misaligned or out of its object; writes through a
pointer to something reached by a live borrow; races with another task
on memory one of them writes; or makes a value its type does not
allow, a `bool` other than 0 or 1, a `rune` that is not a scalar
value, an enum tag that names no variant, a handle or string not made
by the runtime. A C function called is held to what its own
documentation allows.

The generated C is compiled with `-fno-strict-aliasing`, so that a
pointer converted with `ffi.as_ptr` may read what another type wrote.

Implementation status: in, except the last paragraph: the flag is not
passed today. There is no way yet to ask a type's size, alignment or a
field's offset, which FFI code needs; until there is, it is spelled as
a number (SYNTAX §12).

### 11.20 Layout and foreign types

Only these types have a layout the language fixes, and only they may
appear in an `@c` struct, as a parameter or result of an `extern "c"`
function, or behind a raw pointer passed to C: the integer and float
types (as the C types of the same width), `bool` (as C's `_Bool`),
`rune` (as `uint32_t`), the types of `ffi`, raw pointers, `extern "c"`
function pointers, `@c` structs, `@bits` structs (as a struct of their
integer, §3.5), and fixed arrays of these, which C receives as a
pointer. An `@c` struct is laid out as C lays out the
struct with the same members in the same order. A C union has no type
of its own: it is an `@c @align(a) @size(n)` struct holding one field,
`bytes: [n]u8`, at the union's size and alignment, which C passes,
returns and places in a struct as it does the union, and a member is
read or written through a pointer to it converted with `ffi.as_ptr`
(§9). Everything else,
strings, collections, handles, enums, tuples, plain structs, has a
layout of the implementation's choosing, which a program cannot
observe in safe code and may not depend on in unsafe code.

Implementation status: not yet. The checker accepts any type in an `@c`
struct and in an `extern "c"` signature. A package cannot yet be built
as a library with a C interface (§9.1).

### 11.21 Implementation limits

A conforming implementation accepts at least the following, and
reports an error, never a crash or a hang, beyond what it accepts:

| Limit | At least |
|---|---|
| bits of an untyped constant during evaluation | 512 |
| decimal exponent of a float literal | ±10000 |
| frames printed by a panic | 64 |
| frame of one function | any; a frame larger than the stack's guard margin is probed |

The depth to which generic instantiations may nest is limited, and an
implementation says what its limit is; going past it is an error at
the call that does.

Implementation status: not yet in full. Polymorphic recursion, `fn
f[T](x: own T) { f((x, 1)) }`, instantiates without end instead of
reporting the depth.

### 11.22 What the language does not have

So that no implementation adds them by accident: `goto`; `fallthrough`
between `match` arms; a switch on the type of an interface value
(an interface value is not taken apart; a function that needs the
concrete type takes it); `loop` or a block with a label as a value, and
`break` with a value; labels on anything but a loop; `++` and `--`;
assignment as an expression; the ternary operator; implicit numeric
conversions; null outside `unsafe`; exceptions and catching a panic;
inheritance; function overloading; default method bodies in
interfaces; methods on another package's types; macros.

Every value computed must be used: an expression statement whose
value is not `()` or `never` is an error, a `Result` among them (§7.5),
and `discard e` says that it is meant.

## 12. Open questions

Every inner-workings question raised so far is settled. Four real
programs, the word counter, the HTTP server, the Lisp interpreter and
the key-value server in `examples/`, have been written against the
implementation. The key-value server, an owner task for a map answering
over channels and a thousand connection tasks, found one checker gap
(a counted field of a mut parameter could not be assigned, only
op-assigned) and nothing else. The server
needed three string functions and found a temporary leaked past a `?`
that succeeded. The interpreter found two syntax frictions, now removed
(`return` as an expression in a match arm, and `else` at the start of a
line), two checker gaps (a match whose arms all return, and a bare `None`
against the other branch's type), a layout bug (a box defined before the
type it holds by value was complete), and one memory-safety bug: the
generator took ownership of a borrowed `Option` matched or unwrapped
with `or`, dropping what the list still owned. Expressions that are
borrows are now recorded by the checker for the generator. Four more,
a diff, a parallel file hasher, a Markdown converter and a maze solver,
found one friction, now removed (a character literal could not be
compared with a byte of a string, so parsers wrote character codes),
and one bug in the LLVM backend: a panic read the drop flags of locals
not yet initialised. They also met two things left as they are: a
tuple could not be built from two borrows to match them together, and
the wrapping operations of §4.3 were not written, so a generator
multiplied wide and truncated; both are in now. Writing those found
that a literal too large for its type was accepted, and that the
backends disagreed on negating the smallest value of a narrow type.
Twelve more, written at once (a calculator, a CSV query tool, a
template engine, a chat broker, a staged pipeline, an HTTP checker, an
LRU cache with a trie and a Bloom filter, a shop simulation, big
integers, a tar archiver, an assembler with its machine, and a
compressor), found the most so far. Memory safety: an `if` or a `match`
that yields a borrow in one branch was dropped as if it owned it, on
both backends; `let (n, _) = pair` of a borrowed tuple dropped what `_`
skipped; under LLVM a temporary on the right of `&&` was dropped when
it had not been made, and one an iterator was built from was dropped
after the first turn. The scheduler starved a task woken by a timer
while others handed work to each other on one worker. The checker
swallowed a syntax error inside an f-string along with its statement,
bound a package-level constant named in a pattern instead of comparing
it, refused a mut call through an indexed local, and refused a
function ending in a select whose cases all return. A user `compare()`
was checked and not compiled. Added because they were missed: struct
patterns, to take an owned struct apart; equality of lists; a format
spec on a Formattable; `math.fmod`, `os.chmod`, `strbuf.get`, the
system's text for an error code, and no delay on TCP sockets. Left as
they are and listed in the README: borrows were per variable and not
per field; they are per place now (§2.9). A map's value could not be
updated in place; it can now (§8.2). What
remains is flagged for revisiting once there is code to judge against:
methods on foreign types (§3.1), one module version per build (§8.3),
and the 256 KiB stack default on OpenBSD (§6.1).
