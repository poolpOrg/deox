# 11. Tasks, channels, select and context

Concurrency is Go's model with a structure: tasks talk over channels,
and `select` waits on several at once, but every task is started in a
task scope or a task group (std/task), which waits for it or owns it,
so that no task outlives the code that started it. A task is cheap (a
small stack, no thread of its own), and a task that waits on a
channel, a timer or a socket costs nothing while it waits.

```dx file=code/11_tasks.dx
import "context"
import "task"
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
fn worker(jobs: chan Job, results: chan (int, int)) {
    for job in jobs {
        results <- (job.id, fib(job.n))
    }
}

// A ticker that stops when its context is done.
fn heartbeat(ctx: context.Context, beats: chan int) {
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

fn main() -> Result[(), Error] {
    let jobs = chan Job(8)  // buffered
    let results = chan (int, int)(8)
    // Three workers in a task scope: the block ends when all of them have.
    with s = task.scope() {
        for _ in 0..3 {
            s.start(fn() {
                worker(jobs, results)
                return Ok
            })
        }
        for id in 0..8 {
            jobs <- Job{ id: id, n: 20 + id }
        }
        close(jobs)
        s.wait()?
    }
    close(results)

    let mut answers: [8]int = [8]int{}
    for r in results {
        let (id, value) = r
        answers[id as size] = value
    }
    for id in 0..8 { print(f"fib({20 + id}) = {answers[id as size]}") }

    // A task in the background, in a task group: main goes on while it
    // runs. Cancellation: the task selects on ctx.done().
    let ctx = context.with_timeout(context.background(), time.seconds(5))
    let beats = chan int()
    let g = task.group()
    let (mine, out) = (ctx.copy(), beats.copy())
    g.start(fn() { heartbeat(mine, out) })
    let mut seen = 0
    while let Some(n) = <-beats {
        seen = n
        if n == 3 { ctx.cancel() }
    }
    print(f"stopped after beat {seen}: {ctx.is_done()}")
    return Ok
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

## Task scopes

`with s = task.scope() { ... }` opens a block whose tasks end before
it does. `s.start(f)` starts the closure `f` as a task of the scope,
and `s.wait()` parks until every one of them has ended. A task of a
scope returns a `Result`: the first one to fail cancels the others,
and `wait()` returns its error, which `?` passes up. Every way out of
the block that does not go through `wait()`, a `return`, a `?` or a
`break`, cancels the tasks and waits for them all the same.

`s.start` returns a handle, and `h.take()` after `s.wait()?` is what
that task returned:

```dx fragment
with s = task.scope() {
    let a = s.start(fn() { return Ok(fib(20)) })
    let b = s.start(fn() { return Ok(fib(21)) })
    s.wait()?
    print(f"{a.take() + b.take()}")
}
```

Since the tasks end before the block does, a task's closure borrows
what was declared before the `with`: the workers above use `jobs` and
`results` with no copy. What is declared inside the block moves into
the closure.

## Task groups

A task that runs in the background while the code goes on, a server,
a ticker, a pool fed by a channel, is started in a group:
`let g = task.group()`, then `g.start(fn() { ... })`. Its tasks return
nothing. When the last copy of the group is dropped, at the end of
the block or function that holds it, its tasks are cancelled and
waited for: `heartbeat` above ends with `main` at the latest.
`g.wait()` waits for the tasks without cancelling them.

A cancelled task does not wait: a receive that would park yields
`None`, a `select` that would park takes its `<-task.done()` case,
and `time.sleep` returns early. A loop that never parks asks
`task.cancelled()`.

## Channels

`chan Job(8)` makes a channel of `Job` with room for eight. `chan int()`
has no buffer: a send waits for its receiver. `ch <- v` sends `v`: a
value is copied into the channel, and a resource is moved. `<-ch`
receives an `Option`: `Some(v)`, or `None` once the channel is closed
and empty, so `while let Some(n) = <-beats` and `for job in jobs` both
end when the sender calls `close`.

A channel is a handle. A copy of it, `let mine = jobs`, is another
end of the same channel, and that is how several tasks share one.

## What a task may capture

A group's task may outlive the code that started it, so what its
closure uses is its own, until it ends. A value it captures, such as
a channel, a string or a list, is copied, and the code that started it
keeps its own. A resource is moved into the task. Here the task takes
`conn`, and `main` no longer has it:

```dx fails=code/11_borrow.dx
import "task"

struct Conn {
    name: string
}

fn (c: own Conn) drop() {
    print(f"closed {c.name}")
}

fn main() {
    let conn = Conn{ name: "db" }
    let g = task.group()
    g.start(fn() {
        print(f"using {conn.name}")
    })
    print(conn.name)
}
```

```text error
code/11_borrow.dx:17:11: conn was moved at line 15 and cannot be used again; Conn cannot be copied, so conn can be used once: borrow it at line 15 instead (pass it without own), or restructure so that the move is its last use
1 error(s)
```

The fix is to finish with `conn` before the start, or to lend it to a
scope's task, below. A closure that moves a resource it captured out,
to a function that takes it `own`, is refused too, since a task may
not give away what it holds: hand the resource over in an `Option`
the task takes it from (`let mut slot = Some(conn)`, then
`slot.take()` in the closure).

A scope's task borrows instead, and the scope keeps the borrow honest.
A variable one of its tasks changes is that task's alone until the
scope has waited:

```dx fails=code/11_capture.dx
import "task"

fn main() {
    let mut log = List[string]()
    with s = task.scope() {
        s.start(fn() {
            log.push("from the task")
            return Ok
        })
        print(f"{log.len()}")
        s.wait() or panic("the task failed")
    }
    print(f"{log.len()}")
}
```

```text error
code/11_capture.dx:10:18: log is changed by a task of the scope s, so it cannot be read here; read it after s.wait()?
1 error(s)
```

After `s.wait()` the block has `log` back, and the last `print` sees
the task's line. Two tasks cannot both change one list: send the
lines over a channel, or put the list in a `sync.Mutex`.

This is the rule that makes data races a compile error: a value is
changed by one task at a time, unless its type is built to be shared.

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

A task scope waits for its tasks; `sync.wait_group()` counts tasks
that are not all of one scope. `sync.mutex(v)` wraps a
value in a lock: `m.lock(fn(v) { v += 1 })` runs the closure with the
value. `sync.atomic(0)` is an atomic integer. `deox doc sync` has the
details. Reach for a channel first.

When a program hangs, send it `SIGQUIT` (Ctrl-\\ in a terminal). It
prints every task, what each one waits on, and its stack, and carries
on.

Next: [modules, packages and the tools](12-modules-and-tools.md).
