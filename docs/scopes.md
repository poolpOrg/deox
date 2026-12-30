# Structured concurrency: a design sketch

Status: built. The seven steps of "How it would be built" are done,
and their *Done* paragraphs say what was built and how it is tested;
the open questions at the end remain open. The scope's spawn, first
sketched as `s.spawn(f)`, is built as `s.start(f)`, since `spawn` is a
keyword; the text below uses the built name. The sketch was written to
find out whether a task can be given a lexical lifetime in deox,
so that the tasks a function starts end before it returns, and what
that buys: results without channels, errors that cancel, cancellation
without a `ctx` argument, and tasks that borrow.

Issue: [#17](https://github.com/poolpOrg/deox/issues/17).

## Why

`spawn` starts a task and forgets it (SPEC §6.1, SYNTAX.md §11). The
runtime makes a task (`dx_spawn` in `runtime/deox.c`), puts it on a
queue, and keeps nothing that would let the spawner wait for it. When
the main task returns, `dx_schedule` begins the end of the process
(`dx_stop_begin`) and every other task stops where it is, its
destructors not run. A program that wants to wait builds it:

- a `sync.WaitGroup`, `add` before each spawn and `done` at each end,
  as `std/crypto/argon2` does for its lanes;
- a channel of results, sized by hand, as `examples/wordcount.dx`
  does, with the errors carried in the values;
- a `context.Context` passed to every function that may wait, and a
  `select` on `ctx.done()` at every place it waits.

The checker sees none of it: a forgotten `done` hangs the program, an
error does not stop the siblings, a context is dropped by the first
function that forgets to pass it on. And since a
spawned task may outlive the frame that spawned it, it may borrow
nothing (§2.9, Closures): `spawn f(args)` takes every non-trivial
argument by `own`, a spawned closure captures by move, and the checker
refuses the rest ("the task may outlive it"). A task that reads a
large table copies it, or the table lives behind a `sync.mutex`, as
argon2's blocks do.

This serves programs that fan out: a backend handler that needs three
services' answers or none, an agent that runs its tool calls at once
and gives up on all of them at its deadline, a sysadmin tool that
checks a hundred hosts, a server that stops its connections.

Trio's nurseries and Kotlin's `coroutineScope` wait for every child
and cancel the rest on the first failure, with cancellation an
exception raised at each suspension point. Go's `errgroup` is the same
as a library, the context threaded by hand. Swift's task groups carry
cancellation implicitly. Rust's `thread::scope` lets threads borrow
from the frame, because the scope joins before the frame ends.

deox is placed to have all of it at once. Borrows are lexical
(§2.2) and the checker already records which places each borrow
derives from (§2.9), so a scope that ends at a brace is a borrow the
checker understands. Shareability is inferred (§6.3), so what may be
read from two tasks at once is known without a `Sync`. And errors are
values with `?` (§7.4), so the first error of a child can come back
through the parent's `?` without an exception.

## The idea

A **task scope** is a value of the type `task.Scope[E]`, bound by
`with`. Tasks started through it are its children:

```
import "task"

fn profile(id: int) -> Result[Page, Error] {
    with s = task.scope() {
        let user = s.start(fn() { return users.get(id) })
        let feed = s.start(fn() { return posts.recent(id, 20) })
        s.wait()?
        return Ok(render(user.take(), feed.take()))
    }
}
```

- `s.start(f)` starts `f` as a task and returns a `task.Handle[T]`,
  where `f` is a `fn() -> Result[T, E]`. The closure's result type is
  inferred as for any closure (SYNTAX.md §15), and `?` in it lifts into
  `E` as anywhere (§7.2).
- `s.wait()` takes the scope by `own`, parks until every child has
  ended, and returns `Result[(), E]`: `Ok` when all succeeded, else the
  first error. It is the guard pattern of §2.8, as `tx.commit()` is in
  SYNTAX.md §10.
- The first child to return `Err` cancels the others (below). Errors
  after the first are dropped.
- `h.take()` takes the handle by `own` and returns the child's `T`. It
  is allowed only after `s.wait()?`: by then every child has succeeded,
  so `take` has no failure to report.
- When the block is left without `wait`, by a `?`, a `return` or a
  `break`, the scope's destructor cancels the children, waits for them,
  and drops what they returned. That is the one join that reports
  nothing: the block is already leaving with a reason of its own.

`task.scope()` is `task.Scope[Error].new()`, the boxed error every
error lifts into. A scope with a typed error is written
`task.Scope[FetchError].new()`, a function on a generic type as in
SYNTAX.md §6.

### Groups: tasks a value owns

A scope ends at a brace, and some tasks must not: a server's
connection outlives the call that accepted it, a client's reader the
call that dialed. Those belong to a **task group**, a `task.Group`
held by `let` or in a field of what owns them:

```dx fragment
struct Server {
    conns: task.Group
}

fn (s: Server) accept_one(conn: Conn) {
    s.conns.start(fn() { serve(conn) })
}
```

- `g.start(f)` runs `f`, a `fn()`, as a task of the group. The closure
  captures by move and what it captures must be shareable: the task
  outlives the call. It owns its captures until it ends and moves none
  out, so a file it reads is lent, `drain(&f, out)`, and closed when
  the task ends.
- `g.wait()` parks until the tasks started so far have ended, without
  cancelling them; `g.cancel()` cancels them without waiting.
- Copies of a group are one group. When the last is dropped its tasks
  are cancelled and joined, so nothing a group starts outlives what
  owns it. The last copy dropped by one of the group's own tasks
  cancels the others and does not wait for itself.
- A group is a child of the scope it is made in: cancelling the scope
  cancels the group's tasks.
- What stops a group's task that waits on something other than the
  group, a listener or a connection whose `set_stop` channel it is,
  must run before the group is dropped. An `onexit` does when it is
  written after the `let g` (SPEC §11.14): `let g = task.group();
  g.start(...); onexit close(stop)` closes `stop`, then drops `g`,
  which joins a task that has woken. Written before the `let g`, the
  same `onexit` runs after the drop, which waits on a task nothing
  wakes, and the block never ends. A group in a field is dropped with
  what holds it, so the `onexit` goes after that `let`.

There is no detached task: every task belongs to a scope or a group
(#608). The timers of `std/time` need neither: `time.after`,
`time.timer` and `time.tick` are sent on by the runtime's timer heap,
with no task behind them.

### `with`, not a keyword

A keyword (`scope s { ... }`) was weighed: the block could be a value,
and the grammar would name the join. But `scope` is a name programs
use, and the keyword says nothing `with` does not: a `with` block owns
its binding and drops it at every exit, unwinding included (SYNTAX.md
§10), and a `Scope`'s drop is the join. Both backends already lower
`with` to a block with a cleanup (`genWith` in
`internal/cgen/body.go`). `Scope` is an ordinary struct of std/task,
written in deox over `sync` rather than known to the checker as a
builtin type, as the sketch first had it. Binding one anywhere but in
a `with` is to be an error (step 2), so that the join is always at a
brace.

## Borrowing from the enclosing frame

A child cannot outlive its scope, and its scope cannot outlive the
`with`. So a child may borrow what outlives the `with`. This is the
rule, in terms the checker already has:

- A capture of a variable **declared before the `with`** is a borrow
  of that variable, held until the `with` ends.
- A capture of a borrow local is allowed when every place it derives
  from (§2.9) is rooted before the `with`. A loop variable over a
  parameter's list borrows the list, which qualifies.
- A capture of a variable **declared inside the `with` body** is a
  move, as for `spawn` today: the body's locals are dropped before the
  scope's cleanup runs, so they could not be borrowed.
- The scope itself may be captured, so a child can start siblings.

What is captured by borrow must be shareable (§6.3) or trivially
copyable: it is read from other threads. A shared borrow never touches a count (§2.9), but a child
may `.copy()` a `string` it reads, and the object is owned by the
parent's task under biased counting. So at the spawn, the captured
place goes through the same share walk a move into a task makes today
(`shareFn` in `internal/cgen/gen.go`), once per place per scope. A
`List[int]` walks nothing; a `List[string]` marks each string shared.

```
fn checksum(data: []u8) -> Result[u64, Error] {
    let mid = data.len() / 2
    let mut left: u64 = 0
    let mut right: u64 = 0
    with s = task.scope() {
        s.start(fn() { left = fold(data[..mid]); return Ok })
        s.start(fn() { right = fold(data[mid..]); return Ok })
        s.wait()?
    }
    return Ok(left ^ right)
}
```

Exclusivity (§2.9) extends across the children by the place rule, with
each child's captures recorded as a borrow that lives from its spawn:

- A place a child **changes** (assigns, passes by `&`, calls a `mut`
  method on) is held by that child alone. No other child may capture a
  conflicting place, and the parent may not use it, until `s.wait()`
  on that path. `left` and `right` above are distinct variables, so the
  two children are allowed; `stats.a` and `stats.b` would be too.
- A place a child **reads** is frozen: the parent and every child may
  read it, nobody may change or move it, until `s.wait()`.
- After `s.wait()` returns nothing is held, even inside the block.
- A child that changes a captured place may not be spawned in a loop,
  or from inside another child: there would be several.
- When the scope has waited, what a child stored into a changed place
  was made by the child's task. The join runs the share walk over each
  such place, so the parent's later copies are counted atomically.

Indices end a static path (§2.9), so two children cannot each change a
part of one list. The idiom is the one above: borrow the input, give
each child its own output, assemble after `wait`. Generic code checks
once, at the declaration (§3.1): a `T` captured by borrow needs
`T: shareable` in its bound, and a function value needs
`F: fn(T) -> U + shareable`, since calling a closure from two tasks at
once would share its environment. A named function meets that bound,
and so does a closure written at the call, or kept in a `let` first,
when everything it captures is shareable and it changes none of it
(SPEC §6.3, #2222); a parameter of a written type `fn(T) -> U` does
not, since its captures are not known there.

## Cancellation and deadlines, carried by the task

Every task has a **context**: the scope it is a child of, or none. The
main task and a task from plain `spawn` have none. The runtime keeps it
in `dx_task`, beside `pads` and the cycle roots, set by `s.start`. A
scope is cancelled when a child fails, when its deadline passes, when
the scope it was made in is cancelled, or when the block is left
without `wait`. Cancelling a scope cancels its children's scopes, so a
tree of nested scopes is cancelled from the root down, through a list
the runtime keeps, with no task to propagate it. (`std/context` spawns
a task per `with_cancel` child and per deadline to do the same.)

`s.within(d)` gives a scope a deadline, which a nested scope inherits
or shortens. The deadline is one entry in the runtime's timer heap,
whatever the number of children.

A task in a cancelled scope does not wait. Each parking operation
completes at once, in the way its type already allows:

- I/O returns `io.Error.Cancelled`. The runtime's calls already take a
  stop channel (`dx_rt_read`, `dx_rt_accept`, `dx_rt_dial`,
  `dx_wait_fd_or`) for `set_stop` and `dial_until`; when none is set,
  the stop is the task's scope.
- A receive yields `None`, as from a closed channel, so a loop of
  `let j = <-jobs or break` ends.
- A send that would wait drops its value and returns.
- `time.sleep` returns early; `time.sleep_or` returns false.
- A `select` that would wait takes its `<-task.done() =>` arm, else
  its `_` arm, else its first receive arm with `None`.
- `WaitGroup.wait` and `Mutex.lock` still wait: they guard state the
  task may be in the middle of changing.

None of this can make a wrong result look right. A cancelled child's
`Ok` is never read: the scope's `wait` returns the error that
cancelled it, and `take` is only reachable after an `Ok` wait. For a
loop that computes without parking, `task.check()?` returns
`Err(task.Error.Cancelled)` or `Err(DeadlineExceeded)`, and
`task.cancelled()` says the same as a bool.

A deadline or a parent's cancellation must reach the scope's error
type, so `task.Scope[E].new()` asks that `task.Error` lift into `E`:
`E` is `Error`, or has a variant whose payload is `task.Error`.

For libraries that take a `context.Context` (`sql.exec_ctx`,
`http2.serve_ctx`), `task.context()` returns one that is done when the
current task's scope is. The other way, `s.within_context(ctx)` makes a
scope that is cancelled when `ctx` is done. Code that threads contexts
keeps working.

```
fn serve(l: net.Listener, h: Handler) -> Result[(), Error] {
    with s = task.scope() {
        loop {
            let conn = l.accept()?   // Cancelled when this task's own scope is
            s.start(fn() { return h.serve_conn(conn) })
        }
    }
}
```

Here `conn`, declared in the body, moves into the child; `h`, a
parameter, is borrowed and must be shareable. When the task running
`serve` is cancelled, as a child of a scope of its own, `accept`
fails, the `?` leaves the block, and the scope's destructor cancels
every connection and waits for them: a server's shutdown. A handle that is not
kept is dropped, and the child's result is dropped when it ends, so a
scope that runs for days does not grow. A handler that should not take
the server down returns `Ok` after logging its error (see Open
questions).

## Errors, onexit, panics

- `s.wait()?` that propagates is an exit through an error (§7.7): the
  block's `onerror`s run. A child's own `onexit`s and `onerror`s run
  in the child, as in any function.
- An `onexit` in the `with` body runs before the scope's join; what a
  child borrows is frozen, so it cannot be touched there.
- A panic in a child aborts the process (§7.6); the scope does not
  catch it.
- A panic in the parent unwinds its frames innermost first (`dx_unwind`):
  the body's locals, then the scope's cleanup, which cancels and waits,
  then the frames that own what the children borrowed. The order is the
  one `with` already gives. So no destructor runs on a place a live
  child can read, which is what the borrow rule needs. The cost: a
  panic waits for children that do not park before the process ends.

## Both backends and the runtime

- **Runtime.** `dx_scope`: a count of live children, the first error's
  slot, a cancelled flag, the deadline's timer, the child scopes, and
  the parked parent. `dx_scope_spawn` is `dx_spawn` with the task's
  context set and the count raised; a child's end lowers it and readies
  the parent at zero. A cancel readies the parked children, and each
  park site, finding its task's scope cancelled, completes as listed;
  the I/O calls take the scope as their stop. `deox_tasks.c`
  (WebAssembly) runs the same code on one thread.
- **C backend.** `s.start` lowers through `emitThunk`, with an
  environment that holds a pointer for each borrowed capture and a
  value for each moved one, plus the handle's slot. `genWith` is
  unchanged: the scope's cleanup is its drop.
- **LLVM backend.** `spawnStmt` in `internal/cgen/llvm2.go` gains the
  same environment layout; the runtime calls are the C backend's.
- **`none`** refuses `task` as it refuses `spawn` (docs/freestanding.md).

## Cost

Outside any scope, one load of the task's context at each park, which
is null. In a
scope: one allocation for the scope, an atomic increment and decrement
per child, one park for the parent, and a share walk per borrowed
place. A park inside a scope waits on one more source, the scope, as
`time.sleep_or` waits on a channel beside its timer; that is the
figure step 3 must measure. Nothing is paid per task for cancellation
that never comes, beyond that.

## What the checker says

Each error says what to write:

```
error: the scope s is not waited for when the block ends here
  --> app/feed.dx:14:5
   |
14 |     }
   |     ^ end the block with s.wait()?, which returns the first error of its tasks
```

- "user.take() reads the result of a task that may still be running;
  call s.wait()? before it"
- "two tasks of the scope s change total; give each task a variable of
  its own, or return each part through its handle and add them after
  s.wait()?"
- "total is changed by a task of the scope s, so it cannot be read
  here; read it after s.wait()?"
- "this task changes total and is started in a loop, so several would
  change it at once; collect the parts through handles instead"
- "the task borrows cache, of type shared Cache, which is not
  shareable (SPEC §6.3): tasks run on other threads at once. Put it in
  a sync.mutex, or move it into one task"
- "the task borrows line, which derives from buf, declared inside this
  with block and dropped before the scope waits; declare buf before
  the with, or capture an owned copy: let line = line"
- "task.Scope[FetchError] needs FetchError to hold a cancellation: add
  a variant Cancelled(task.Error), or use task.scope(), whose errors
  are boxed"
- "a task.Scope is bound by with, so that its tasks end at a brace:
  write with s = task.scope() { ... }"

Existing code is unchanged: `spawn` stays fire-and-forget, with no
context, the process still ends when `main` returns, and a task
outside a scope is never cancelled, so its receives, sends and sleeps
behave as before. `sync` and `std/context` do not change.

## Alternatives not taken

- **A library over `WaitGroup` and `context`.** Possible today. It
  cannot borrow, the checker cannot see the join, and every function
  that waits takes a `ctx`.
- **Cancellation by unwinding the child**, as Trio and Kotlin raise.
  deox has no exceptions and a panic is for bugs (§7.6); this
  would be a second kind of early exit for every destructor to expect.
- **Joining every spawn at the end of its function.** It breaks every
  server that spawns its connections.
- **A `Result` from every channel operation.** Exact, but it changes
  every receive and send in existing code; the completions above use
  what the types already say.
- **async/await.** Rejected by §6.1.

## How it would be built

Each step stands alone, with its own test:

1. **`std/task` and `dx_scope`, with moved captures only.** `Scope`,
   `spawn`, `wait`, `Handle.take`, the destructor's cancel and join;
   cancellation seen only through `task.check()` and
   `task.cancelled()`. Touches `std/task/task.dx` (new, `@builtin`),
   `internal/checker` (the builtin type and its methods, beside
   `spawn.go`), `internal/cgen/body.go` (`emitThunk`), and
   `runtime/deox.c`. Test: `TestTaskScopes` in the checker, std/task's
   tests (first error wins, siblings end, results in order of take),
   and `examples/wordcount.dx` rewritten without its channel.

   *Done.* `std/task` is written in deox over `sync`: a `Scope[E]`
   holds a wait group of its running children, an atomic cancellation
   flag and a cell for the first error; `task.scope()` is
   `Scope[Error]`, and `Scope[E].new()` takes any `E`. `s.start(f)` is
   the spawn (`spawn` is a keyword, and a selector that may be one would
   be new grammar, in the tree-sitter parser as well): `f` is a
   `fn() -> Result[T, E]`, its result goes into the `Handle[T]`'s cell,
   and its error, when its task is the one that sets the flag, into the
   scope's. `wait` takes the scope apart with a pattern, so its
   destructor does not run, waits on the group and returns the stored
   error; the destructor sets the flag and waits. `take` panics on an
   empty cell, the case step 2 makes a compile error.
   Three things are not deox. The checker treats a closure
   passed to `Scope.start` as a spawned one (`isTaskSpawn` in
   `spawn.go`): captures by move, each shareable, and a function value
   with an environment is refused with the edit that fixes it. The
   closure is a closure value, whose environment drops its captures,
   so unlike a spawned one its body may not move a capture out: it
   returns `path.copy()`, as wordcount does. The closure is marked
   `Task`, and both backends' closure builders
   (`genClosure`, `closureValue`) run the share walk over its captures,
   as `emitThunk` does for a spawn. Two private builtins of std/task's:
   `launch`, which hands the closure to `dx_spawn_scoped` in the
   runtime, and `cell`, `sync.mutex` without its `shareable` bound.
   And the runtime's task carries the flag (`dx_task.scope`, in
   `deox.c` and in `deox_tasks.c` for WebAssembly), which
   `task.cancelled()` reads; a scoped task holds a count on the flag
   and on the wait group, and once its closure has returned it collects
   its cycles, forgets the flag and drops the closure, and only then
   leaves the group. So when `wait` returns nothing of a child refers
   to what it handed over, and neither `T` nor `E` needs to be
   shareable: the boxed `Error`, an interface, never is. No `dx_scope`
   struct was needed yet; it comes with nesting and deadlines (step 4).
   Tested by `TestTaskScopes` (`internal/checker/scopes_test.go`: the
   boxed and typed scopes, `check()?` lifting into both, a named
   function, a capture that moves, and a capture consumed in the body,
   the borrow, the `shared` handle and the closure value refused, each
   message whole); std/task's tests,
   under both backends and the simulated scheduler (results taken in
   reverse order of start, the first error winning over the siblings'
   `Cancelled` and every sibling ended, `break`, `continue` and
   `return` out of the block joining, a boxed error and a list crossing,
   nothing cancelled outside a scope), clean under AddressSanitizer;
   and `examples/wordcount.dx`,
   whose tasks return each file's `Result` as their value and whose
   report now comes in the order of its arguments.
2. **The static checks:** `wait` on every path that falls off the
   block, `take` after `wait`, a `Scope` only in a `with`, the lift of
   `task.Error` into `E`. Touches `internal/checker/stmt.go`
   (`withStmt`) and the move tracking it already does per path. Test:
   each message above, and its fix accepted.

   *Done.* In `internal/checker/scopes.go`, hooked from `withStmt`,
   `letStmt`, the parameters of `checkBody`, the struct fields and the
   call of a function. Whether a scope has waited rides on the move
   tracking: `with` puts a marker for the scope among the moved
   variables, `s.wait()` takes it out, and since the paths' moves are
   joined as a union, the marker is there wherever some path has not
   waited; branches, `match`, `or`, loops and their `break` and
   `continue` need nothing of their own. A body that falls off its end
   with the marker there is refused at its closing brace, and a
   `take()` of a handle bound from `s.start`, or of the `start` call
   itself, where the marker is there. A handle the checker cannot trace
   (pushed into a list, as wordcount's are) is not checked and still
   panics at run time when taken early. A `Scope` bound by `let`, taken
   by an `own` parameter or held in a field is refused, outside std/task
   itself; a borrowed parameter is allowed, so a helper may start tasks
   in its caller's scope. And `Scope[E].new()` is refused when the
   error conversion of `?` (§7.2) does not take a `task.Error` into
   `E`; a type parameter `E` is not checked. The messages are the ones
   above, with the names of the program; the one for an `own`
   parameter and the one for a field are new. Tested by
   `TestScopeChecks` (`internal/checker/scopes_test.go`): each refusal
   whole, and beside it the code its message asks for accepted (a wait
   on one branch only and then on both, a `match` on `wait`, leaving by
   `return`, `break` and `continue`, a take before and after the wait
   and on a path where only one branch waited, the `let`, the `own` and
   the borrowed parameter, the field, an error with and without a
   `task.Error` variant). `TestTaskScopes`' cases now wait, and
   std/task's test of leaving without wait leaves only by `continue`
   and `break`, since falling off is now refused.
3. **Cancellation at park points.** The task's context in `dx_task`,
   `dx_park` and the I/O calls' stop, receive, send, sleep and select
   as listed. Touches `runtime/deox.c` and `runtime/deox_tasks.c`.
   Test: a child parked in each of receive, send, select, sleep,
   accept and read is woken by a sibling's error; `pipe`'s benchmark
   outside any scope is unchanged, and inside one is measured.

   *Done.* A scope's shared part holds a stop channel beside its flag,
   and the task that sets the flag, a failing child or the destructor,
   closes it. `launch` hands it to `dx_spawn_scoped`, and the task
   carries it (`dx_task.stop`, in `deox.c` and `deox_tasks.c`) and
   drops it when its closure has returned. No `dx_scope` struct and no
   list of parked children were needed: a closed channel already
   readies every task waiting on it, so each park site that finds its
   task's `stop` set waits on it too, as `time.sleep_or` waits on its
   channel beside the timer. `dx_select_in` is the select with one more
   receive, judged after every case so that what is ready still wins;
   a receive or a send that would park goes through it with its one
   case, a stop yielding `None` or dropping the sent value with the
   channel's own drop; `dx_select` adds the stop unless a case receives
   from it (`task.done()`, a new builtin returning the task's stop, or
   outside a scope a channel never closed), and when the stop fires
   takes the first receive, or with only sends the first send, whose
   value it drops: the checker holds that a `select` without a `_` arm
   takes an arm, so one always does. A `select` with no case still
   waits for ever. `dx_sleep_ns` in a scope and `dx_sleep_or` wait on
   the timer and up to two channels (`dx_sleep_on`); on WebAssembly
   they poll both every millisecond, as `sleep_or` did. The I/O waits
   (`dx_wait_fd_or`, `dx_stop_fired`, the name lookup, and UDP's
   `send_to` and `recv_from`, which had no stop at all) take the task's
   stop when the call has none of its own, so they return `ECANCELED`,
   which is `io.Error.Cancelled`; a stop set by `set_stop` or
   `dial_until` replaces the scope's rather than joining it. The name
   lookup and the select helper the runtime itself uses go through
   `dx_select_in`, so the runtime's own waits are not cut short by a
   scope they did not ask for. Outside a scope the cost is the load of
   `stop` at a receive, a send, a select or a sleep that parks, and at
   an I/O wait without a stop. Tested by std/task's
   `a_failing_task_wakes_its_parked_siblings` (seven children parked in
   a receive, a send of a string, a select's first receive, a select's
   `task.done()` arm, a select of one send, `time.sleep` and
   `time.sleep_or` for a minute each, all back within milliseconds of a
   sibling's error, the dropped strings clean under AddressSanitizer),
   under both backends and the simulated scheduler; `outside_a_scope_nothing_is_cancelled`
   now also holds that `task.done()` is open and a sleep runs its time;
   and std/net's `a_scope_stops_accept_and_read` (an accept and a read
   on a connection, neither with a stop channel, cancelled by a
   sibling). There is no `pipe` benchmark in the tree; the channel
   ping-pong of `bench/tasks` (200,000 round trips, one worker) is the
   measure. On a machine under a load average near two hundred, its
   CPU time outside a scope was the same before and after within the
   noise, and the same ping-pong between two children of a scope took
   0.05 s of CPU against 0.03 s: every park there locks the stop
   channel too and waits on two queues.
4. **Deadlines and nesting.** `within`, the inherited deadline, the
   scope tree, `task.context()` and `within_context`. Test: nested
   scopes cancelled from the root, a deadline ending an `sql` query
   through `task.context()`, no task left behind
   (`TestTimeoutsLeaveNothing` in `cmd/deox/sched_test.go` is the
   model).

   *Done.* The runtime has its `dx_scope` now, in `deox.c` and
   `deox_tasks.c`: a node with the reason it was cancelled (1 for
   `Cancelled`, 2 for `DeadlineExceeded`), its deadline in Unix
   nanoseconds, its stop channel and its links in the tree, all under
   one lock. It takes the place of step 1's flag and step 3's channel
   in `dx_task`, which keeps `stop` as a cached field so that a park
   still makes one load. `Scope[E].new()` makes the node under the
   current task's own node, inheriting its deadline, and cancelled at
   once if that one is. A cancel walks the subtree from the node down
   under the lock, closing each stop, with no task to propagate it, and
   the first cancel of a node is the one that wins, which is how the
   first error is elected. `wait` and the destructor end the node once
   the children have: it leaves the tree and its stop is closed, which
   releases whatever was waiting on it. std/task sees the node as an
   opaque `Node`, like `sync.WaitGroup`. A deadline is kept by a task
   rather than an entry of the runtime's own: `s.within(d)` shortens
   the node's deadline and spawns one task, which sleeps on the timer
   heap with `time.sleep_or(d, stop)` and cancels with
   `DeadlineExceeded` unless the scope ends first. That keeps the timer
   thread, the simulator's timers and the WebAssembly sleepers as they
   are. The scope counts those tasks, and `wait` returns only once they
   have ended, so a deadline that is called off leaves nothing asleep.
   `wait` returns the first child's error, or else, for a scope that
   its deadline or its parent cancelled, `DeadlineExceeded` or
   `Cancelled` converted into `E` by `lift`, a builtin that makes the
   conversion `?` would. Step 2's check that `task.Error` lifts into
   `E` is what makes it total. `check()` now tells the two reasons
   apart. `s.within_context(ctx)` takes `ctx`'s deadline and spawns
   one counted task that cancels the scope when `ctx` is done, with
   `ctx`'s reason. `task.context()` is `context.background()` outside a
   scope. Inside one it is a context with the scope's deadline, plus a
   task that cancels it when the scope is cancelled, or ends, so
   nothing of it outlives the scope. A deadline is left to the
   context's own timer, so that it reports `DeadlineExceeded`.
   Tested by std/task's tests, under both backends, three seeds of
   the simulated scheduler and AddressSanitizer:
   - two children each wait on an inner scope of three parked tasks,
     and a third child's error at the root wakes all six, each inner
     `wait` returning `Cancelled`;
   - a scope made in an already cancelled scope is cancelled;
   - a deadline wakes three parked tasks and `wait` returns
     `DeadlineExceeded`, not before;
   - an inner scope shortens an hour's deadline to ten milliseconds,
     and another inherits its outer scope's;
   - two thousand scopes with an hour's deadline end at once;
   - `task.context()` and `within_context` bridge both ways, with a
     cancelled context and one whose deadline passes.

   And by std/database/sql's `a_scope_deadline_ends_a_query`: a query
   of a million rows, read through `task.context()` in a child, stops
   at its scope's twenty-millisecond deadline, cancelled.
5. **Borrowing.** The capture rule, the cross-child exclusivity, the
   share walk at spawn and at join, pointers in the environment in both
   backends (`emitThunk`, `llvm2.go`'s `spawnStmt`). Test:
   `TestScopedBorrows` in `internal/checker` for every accepted and
   refused case above; `checksum` and a parallel map over a borrowed
   slice under `DEOX_CFLAGS=-fsanitize=thread` and under both backends.

   *Done.* The checker decides a task closure's captures in
   `scopeBorrow` (`internal/checker/scopes.go`), called from
   `funcLit` when the closure is passed to the `start` of a scope that a
   `with` of the same function binds. A variable declared before the
   `with` (by position, in the same frame) is borrowed. The closure
   records it in `ClosureInfo.ByRef`, with whether the task changes it,
   and both backends' closure builders (`genClosure`, `closureValue`)
   put a pointer in the environment for it, as they already did for
   a closure that does not escape. A borrow local declared in the body
   is copied as the view it is, when `borrowRoot` traces it to a
   variable declared before the `with`. A number the task only reads is
   still copied. The scope keeps what its tasks hold
   (`scopeState.holds`), checked at each new task (`scopeHold`) and
   at the block's uses (`scopeUse`, from `ident` and
   `checkMutablePlaces`). Whether the block has waited is step 2's
   marker, so a path that has not waited is caught as for `take`, and
   the holds go at the end of the `with`. The share walk at the start
   runs over what the pointer reaches. The one at the join runs in the
   environment's drop, which the runtime calls once the closure has
   returned and before the task leaves the scope's count, so every
   join is covered: `wait`, and the destructor's when the block is left
   early. In generic code a borrowed type that mentions a `T` not bound
   `shareable` is refused, as `IsShareable` leaves that to the
   instantiation.
   Three parts of the rules above are not built. Exclusivity is by
   variable, not by place: two children changing `stats.a` and
   `stats.b` are refused, with the message's fix of a variable each.
   The scope itself is not captured by borrow: `wait` takes it apart
   while children could still read it, so a child that starts
   siblings needs more than a pointer. And a child started from inside
   another child moves what it captures, by the rule above.
   The LLVM backend's `select` dropped the temporaries its cases made
   before the select ran: `<-task.done() =>` read a freed channel
   under AddressSanitizer. It now drops them once the select has
   chosen.
   Tested by `TestScopedBorrows` (`internal/checker/scopes_test.go`),
   each refusal whole and the code its message asks for beside it:
   - accepted: each child changes its own half; the result read after
     the wait, inside the block; four children read one list; a loop
     variable over a parameter's list; the block reads what children
     read; a variable read by a child and changed after the `with`;
     parts through handles in a loop; an owned copy of a borrow made
     in the body; a `T: shareable` borrowed;
   - refused: two children change one variable; one changes what
     another reads; the block reads what a child changes, on every
     path or on one that has not waited; the block changes what a child
     reads; a changing child started in a loop; a borrow of what the
     body made; a `T` without the bound.

   `TestTaskScopes`' cases follow the new rule: a capture from the body
   moves, and a borrowed parameter is captured. std/task's
   `tasks_borrow_from_the_frame` (the sketch's `checksum` over 200,000
   bytes, twenty times) and `a_parallel_map_over_a_borrowed_list` (64
   tasks reading the elements where they are, and one more building a
   list stored in the frame and copied after the wait, ten times) run
   under both backends, five seeds of the simulated scheduler and
   AddressSanitizer with both backends, and under ThreadSanitizer with
   the C backend, where nothing is reported (#455). A task is a fiber
   to the sanitizer, the locks a parked task holds, which its worker
   releases after the switch, are shown as the task's unlocks, and a
   `sync.Mutex` is a lock to it. The join and the share walk needed
   nothing of their own: the join is ordered by the wait group's lock,
   and the walk sets the shared flag only on an object not shared yet
   (`TestThreadSanitizerSeesTasks` in cmd/deox). The LLVM backend's
   own code was not instrumented then: its IR did not ask for it. Its
   test binaries are since #1371, which puts the sanitizers'
   attributes on the IR: `TestSanitizersReachTheIR` has two tasks
   writing one word reported as a data race on both backends, and the
   LLVM leg of CI's ThreadSanitizer job (`scripts/test.sh ci-job
   sanitize-thread`, the 23 packages with each backend) now sees the
   packages' own code.
6. **Unwinding through a scope.** The parent's panic joins before the
   outer frames' destructors. Test: a parent that panics while children
   read a borrowed list, under AddressSanitizer, finding no use after
   free.

   *Done.* Nothing had to be built. A panic runs each frame's cleanup
   handler innermost first (`dx_unwind`) before it ends the process,
   and the handler of the frame that holds the `with` drops the scope,
   whose destructor cancels the children and waits for them, parking
   the panicking task while they end. The frames above, which own what
   the children borrowed, are unwound only after that. A child that
   parks is woken by the cancel (step 3). One that computes without
   parking is waited for until it ends, the cost the sketch names.
   Tested by `TestScopePanicJoins` in `cmd/deox/scopes_test.go`, under
   both backends with AddressSanitizer. Four children each read a list
   borrowed from the frame above about a hundred thousand times,
   without parking, and the parent panics a millisecond in. The test
   checks that the process fails on the panic, that every child ends
   before the outer frame's destructor runs, and that the sanitizer
   reports nothing. With the destructor's wait taken out, it reports
   the children's reads as a heap use after free.
7. **Users.** argon2's lanes, `std/context`'s propagation and
   `http`'s per-connection tasks moved onto scopes, measured.

   *Done.* Three users moved onto scopes.
   - **argon2.** `run_tasks` in `std/crypto/argon2/argon2_tasks.dx` starts
     each slice's lanes as tasks of a scope, which borrow the pieces of
     memory and the shape from its frame (step 5). The wait group
     counted by hand, and the copy of the pieces' handles each task
     took, are gone.
   - **std/context.** A context is a node of the runtime's tree
     (`dx_scope_child`, a node under a given parent rather than the
     current task's), seen through std/context's own opaque `Node`,
     since std/task imports std/context and not the reverse.
     `with_cancel` makes a child node, and a cancel walks the tree
     below it. The task that `with_cancel` spawned to watch its parent
     is gone, as the sketch asked. A deadline still sleeps in a task of
     its own, as a scope's does (step 4). A node that is dropped leaves
     the tree without closing its channel, so a `done()` channel kept
     after its context is not closed by the context's going; a scope's
     node is still ended, and its channel closed, by `wait` and the
     destructor.
   - **http.** `Server.serve` accepts into a scope. Each connection is a
     task of it, handed the connection through a cell, since a task's
     closure cannot move a capture out. It always returns `Ok`, as the
     sketch suggests while supervision is open, so a connection's
     failure takes nothing else down. When accept fails for good, the
     loop stops the keeper and waits for the connections, which end at
     their next wait, so `serve` returns once they have; before, they
     ran on after it. A server whose task is cancelled, as a task of a
     scope of its own, has its accept and its connections cancelled.

   Measured on a machine under a load average of about 130, so each
   figure is several runs' range, not a precise ratio:
   - `context.with_cancel` and its cancel went from 26–27 µs to
     0.9–1.3 µs. 10,000 to 800,000 children that are never cancelled
     went from 39–51 µs each to 2.2–2.3 µs, the time of a task's start
     and of its stack against a node.
   - Argon2id with 4 lanes: at 1 MiB, 3 passes, 8.7–28 ms per hash on
     main against 11.9–19 ms; at 16 MiB, 246–520 ms against 150–167 ms.
     The scope costs nothing that shows.
   - An http server answering one request per connection took 3.5–5.6
     ms a request on main against 4.4–8.9 ms, a spread the load makes
     wider than any difference.

   Tested by std/context's, std/task's, std/time's, std/database/sql's,
   std/crypto/argon2's and std/crypto/password's tests, and by those of
   std/net/http, https, http2, websocket and wss, all unchanged.

## Open questions

- **Supervision.** A server wants a scope whose children's errors do
  not cancel each other, as Erlang's supervisors and Trio's
  `start_soon` with handlers. A `s.on_error(f)` that keeps the scope
  running may be enough; whether it belongs in the first version is
  unclear.
- **Splitting a list among children.** Disjoint `mut` slices of one
  list cannot be proven disjoint by the place rule. A `chunks_mut` that
  the checker knows, as it knows `swap`, would cover parallel loops.
- **Plain `spawn` inside a child.** It stays detached and without
  context. Inheriting the scope's cancellation would be convenient and
  would change what existing library code does when called from a
  scope.
- **`select` without a `task.done()` arm.** The completion above is
  defined but arbitrary. A warning for such a select in a function only
  called from scopes cannot be computed locally.
- **Limiting concurrency.** `s.limit(n)`, parking a spawn while `n`
  children run, is what a hundred hosts need; `start` becomes a park.
