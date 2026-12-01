# 11. Tasks, channels, select and context

Concurrency is Go's: `spawn` starts a task, tasks talk over channels,
and `select` waits on several at once. A task is cheap (a small stack,
no thread of its own), and a task that waits on a channel, a timer or
a socket costs nothing while it waits.

```dx file=code/11_tasks.dx
import "context"
import "sync"
import "time"

struct Job {
    id: int
    n: int
}

fn fib(n: int) -> int {
    if n < 2 { return n }
    return fib(n - 1) + fib(n - 2)
}

// A worker receives jobs until the channel is closed.
fn worker(jobs: own chan Job, results: own chan (int, int), wg: own sync.WaitGroup) {
    for job in jobs {
        results <- (job.id, fib(job.n))
    }
    wg.done()
}

// A ticker that stops when its context is done.
fn heartbeat(ctx: own context.Context, beats: own chan int) {
    let mut n = 0
    loop {
        select {
            <-ctx.done() => {
                close(beats)
                return
            }
            <-time.after(time.milliseconds(10)) => {
                n += 1
                beats <- n
            }
        }
    }
}

fn main() {
    let jobs = chan Job(8)  // buffered
    let results = chan (int, int)(8)
    let wg = sync.wait_group()
    for _ in 0..3 {
        wg.add(1)
        spawn worker(jobs.copy(), results.copy(), wg.copy())
    }
    for id in 0..8 {
        jobs <- Job{ id: id, n: 20 + id }
    }
    close(jobs)
    wg.wait()
    close(results)

    let mut answers: [8]int = [8]int{}
    for r in results {
        let (id, value) = r
        answers[id as size] = value
    }
    for id in 0..8 { print(f"fib({20 + id}) = {answers[id as size]}") }

    // Cancellation: the task selects on ctx.done().
    let ctx = context.with_timeout(context.background(), time.seconds(5))
    let beats = chan int()
    spawn heartbeat(ctx.copy(), beats.copy())
    let mut seen = 0
    while let Some(n) = <-beats {
        seen = n
        if n == 3 { ctx.cancel() }
    }
    print(f"stopped after beat {seen}: {ctx.is_done()}")
}
```

```text output=code/11_tasks.dx
fib(20) = 6765
fib(21) = 10946
fib(22) = 17711
fib(23) = 28657
fib(24) = 46368
fib(25) = 75025
fib(26) = 121393
fib(27) = 196418
stopped after beat 3: true
```

## Channels

`chan Job(8)` makes a channel of `Job` with room for eight. `chan int()`
has no buffer: a send waits for its receiver. `ch <- v` sends and moves
`v` into the channel. `<-ch` receives an `Option`: `Some(v)`, or `None`
once the channel is closed and empty, so `while let Some(n) = <-beats`
and `for job in jobs` both end when the sender calls `close`.

A channel is a handle. `jobs.copy()` is another end of the same
channel, and that is how several tasks share one.

## A task owns what it uses

A task may outlive the function that started it, so it cannot borrow
from that function. The compiler refuses a borrowing parameter:

```dx fails=code/11_borrow.dx
fn worker(jobs: chan int) {
    for job in jobs {
        print(f"job {job}")
    }
}

fn main() {
    let jobs = chan int(4)
    spawn worker(jobs)
    jobs <- 1
    close(jobs)
}
```

```text error
code/11_borrow.dx:9:18: spawn passes jobs to worker by borrow, but the task may outlive it; declare the parameter 'own jobs' and pass an owned value
1 error(s)
```

Declare the parameter `own` and pass `jobs.copy()` if the spawner still
needs its end, as the program above does.

A closure that is spawned captures by move for the same reason. Here
the task takes `log` and `done`, and the function that started it no
longer has them:

```dx fails=code/11_capture.dx
fn main() {
    let mut log = List[string]()
    let done = chan ()()
    spawn fn() {
        log.push("from the task")
        done <- ()
    }
    discard <-done
    print(f"{log.len()}")
}
```

```text error
code/11_capture.dx:8:15: done was moved at line 6 and cannot be used again; call done.copy() at line 6 if both uses are needed
code/11_capture.dx:9:14: log was moved at line 5 and cannot be used again; call log.copy() at line 5 if both uses are needed
2 error(s)
```

For `done` the fix is the one in the message, a copy of the handle made
before the `spawn`. For `log` there is nothing to copy that would help:
two tasks cannot both own one list. Send the lines over a channel, or
put the list in a `sync.Mutex`.

This is the rule that makes data races a compile error: a value is in
one task at a time, unless its type is built to be shared.

## select

`select` waits until one of its cases can proceed. In `heartbeat` it
waits for the context to be done or for ten milliseconds to pass,
whichever comes first. `time.after(d)` is a channel that delivers once.
A `_ =>` arm makes a `select` that does not wait.

## Context

`context` carries cancellation and deadlines down a tree of tasks, as
in Go. `ctx.done()` is a channel that closes when the context is
cancelled or its deadline passes. Standard functions that wait take
one: `http.get_ctx(ctx, url)`, `net.dial_ctx(addr, ctx)`.

## Shared state

`sync.wait_group()` waits for a set of tasks. `sync.mutex(v)` wraps a
value in a lock: `m.lock(fn(v) { v += 1 })` runs the closure with the
value. `sync.atomic(0)` is an atomic integer. `deox doc sync` has the
details. Reach for a channel first.

When a program hangs, send it `SIGQUIT` (Ctrl-\\ in a terminal). It
prints every task, what each one waits on, and its stack, and carries
on.

Next: [modules, packages and the tools](12-modules-and-tools.md).
