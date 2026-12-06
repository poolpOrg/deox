# Effects: `@noalloc`, `@nopanic`, `@noblock` and `@realtime`

A chapter of the reference (docs/reference.md): what the four effects
promise, what each refuses, and the errors they raise. Why they are
built this way, and how, is in their design sketch, docs/effects.md.

## What they are for

An effect is a promise written on a function and checked through
everything it reaches. An audio callback must not allocate, lock or
wait; an interrupt handler must not panic; code that a page's
JavaScript calls must not park. Most functions carry no effect, and a
function without one calls one with one freely: only the function
that makes the promise is restricted.

## The four effects

- **`@noalloc`**: nothing it reaches allocates or releases heap memory.
  It refuses a `List`'s push and insert, map and set insertion, string
  building and f-strings, a `?` that boxes its error, a closure that
  outlives the call, starting a task, and dropping a value that owns
  heap storage. It allows arithmetic, fixed arrays and structs,
  borrows, indexing, methods that only read, and an empty collection,
  which allocates nothing until it grows. `push_within(x)` adds to a
  list without ever growing it.
- **`@nopanic`**: nothing it reaches can panic, and so nothing
  allocates either. Every check must be one the source proves: an
  index by a range loop's variable or a guarded test, a division by a
  checked or constant divisor. `+ - *` on integers are written in their
  wrapping or checked forms, `u32.wrapping_add(a, b)`, and a narrowing
  conversion as `T.truncate(x)` or `T.saturate(x)`. No recursion, no
  `or panic`, no unknown callee.
- **`@noblock`**: nothing it reaches parks the task or waits for
  another thread: no channel operation, `Mutex.lock`, `time.sleep`, or
  I/O, `print` included.
- **`@realtime`**: all three, and no lock, system call, change of a
  shared count, or loop that nothing bounds. Explicit atomics are
  allowed, which is what a lock-free queue to the rest of the program
  is built on.

A closure counts against the function it is written in, called there
or lent to what calls it, `xs.sort(fn(a, b) => a < b)`. One handed
over does not: written as the argument of an `own fn` parameter, it
belongs to the function that takes it, which may only store it if it
is to keep an effect itself.

```dx fragment
@noblock
fn (p: Page) update(m: Msg) -> Cmd {
    return task(fn() => Loaded(r: fetch(p.url)))  // waits later, in the task
}
```

Within a package effects are inferred from the bodies; across packages
only what is written counts, so a `pub` function's effects are part of
its API. `deox check -why noalloc PATH NAME` prints everything in a
function's reach that breaks an effect, under the calls that reach it.
`deox fix -effects` writes on `pub` functions the effects their bodies
keep.

## An example

A biquad filter that an audio callback may call, and a checksum that
cannot panic:

```dx file=code/effects_filter.dx
struct Biquad {
    b0: f32
    b1: f32
    b2: f32
    a1: f32
    a2: f32
    z1: f32
    z2: f32
}

// Filters buf in place. @realtime: nothing here allocates, panics,
// parks, takes a lock or makes a system call, so an audio callback may
// call it.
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

// @nopanic: the sum wraps rather than traps, and the index is proven.
@nopanic
fn checksum(xs: []u8) -> u32 {
    let mut sum: u32 = 0
    for i in 0..xs.len() {
        sum = u32.wrapping_add(sum, xs[i] as u32)
    }
    return sum
}

fn main() {
    let mut f = Biquad{ b0: 0.5, b1: 0.5, b2: 0.0, a1: 0.0, a2: 0.0, z1: 0.0, z2: 0.0 }
    let mut buf: [6]f32 = [1.0, 1.0, 0.0, 0.0, 2.0, 2.0]
    f.run(&buf[..])
    println(f"{buf}")
    let data: [4]u8 = [200, 100, 50, 25]
    println(f"{checksum(data[..])}")
}
```

```text output=code/effects_filter.dx
[0.5, 1, 0.5, 0, 1, 2]
375
```

## Errors

An error is reported at the operation that breaks the effect, and
names the chain of calls from the function that made the promise.

A push under `@noalloc`:

```dx fails=code/effects_push.dx
@noalloc
fn record(log: mut List[int], n: int) => log.push(n)

fn main() {
    let mut log = [int][]
    record(&log, 1)
}
```

```text error
code/effects_push.dx:2:50: record is @noalloc, but it calls List.push, and a push may grow the list; use push_within, which never grows it, or remove @noalloc; see docs/chapters/effects.md
1 error(s)
```

An operator that can overflow under `@nopanic`:

```dx fails=code/effects_overflow.dx
@nopanic
fn total(a: i32, b: i32) -> i32 => a + b

fn main() => println(f"{total(1, 2)}")
```

```text error
code/effects_overflow.dx:2:38: total is @nopanic, but it computes a + b, which may overflow; write i32.wrapping_add(a, b), or i32.checked_add(a, b) and say what happens on None, or remove @nopanic; see docs/chapters/effects.md
1 error(s)
```

A `print`, through another function, under `@noblock`:

```dx fails=code/effects_print.dx
fn report(n: int) => println(f"{n}")

@noblock
fn tick(n: int) => report(n)

fn main() => tick(1)
```

```text error
code/effects_print.dx:1:29: tick is @noblock, but it calls report (line 4), which calls println, a builtin that is not declared @noblock; use what the runtime declares @noblock, or remove @noblock; see docs/chapters/effects.md
1 error(s)
```
