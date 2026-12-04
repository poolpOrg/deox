# Deterministic simulation testing: a design sketch

Status: built. The eight steps of "How it would be built" are done,
and their *Done* paragraphs say what was built and how it is tested;
the open questions at the end remain open. It is
written to find out whether `deox test` can run a concurrent
program's tests so that a failing interleaving of its tasks is found
by a seed, reproduced from it, and made small, and how much of the
runtime that asks to replace.

Issue: [#18](https://github.com/poolpOrg/deox/issues/18).

## Why

A concurrency bug is a schedule. The test that has it passes a
thousand times and fails on the build machine; the failure prints a
panic and nothing that would bring the schedule back. Adding prints
changes the timing, and the bug goes away.

Today's runtime cannot repeat a run, by design. Tasks are spread over
`DEOX_WORKERS` threads that steal from each other (SPEC §6.2). A
readied task sits in a next slot that another worker takes after ten
microseconds of real time. A timer thread readies sleepers by the
monotonic clock, and the same thread is the monitor that hands a
worker's queues to another when a foreign call lasts a hundred
microseconds. A poller thread readies tasks as the kernel reports
descriptors. Each of these depends on real time and on which thread
runs first.

The one seed there is does not help. SPEC §6.4 says the runtime's
random source is seedable; it is `dx_rand` in `runtime/deox.c`, a
xorshift that `dx_select` draws its starting case from, seeded by
`dx_init` from `DEOX_SEED` (a zero is ignored). The state is one word
that every worker reads and writes with relaxed atomics, so with more
than one worker the draws are shared out in whatever order the threads
reach it, and a seeded run still differs from the next. No test
mentions the variable; SPEC §6.4 now documents it, and that its draws
repeat only with one worker. The WebAssembly scheduler
(`runtime/deox_tasks.c`) is on one thread and its `dx_rand` starts from
a constant, so it repeats its select choices, but it cannot be seeded,
it runs its queue in order, and it sleeps on the real clock.

FoundationDB ran its whole cluster in one process, on one thread,
against a simulated network and disk, under a seed; TigerBeetle does
the same with a virtual clock and storage faults. Both found the bugs
that matter in a distributed database this way, before users did, at
the price of putting every source of nondeterminism behind it.

deoxlang is placed to pay less of that price. Tasks are the runtime's,
not the operating system's, and they switch only where they park or
yield (§6.1). Safe code cannot race on shared data (§1 goal 1): what
two tasks share goes through a channel, a `sync.Mutex` or a
`sync.AtomicInt`, whose operations are sequentially consistent
(`std/sync`). So a run on one thread that switches at those points,
and only there, can produce every outcome a parallel run of safe code
can. A simulator for C or Go cannot say that: a data race there has
outcomes no interleaving of whole operations gives.

This serves the people who write network services, storage engines
and databases, and the backends between them: a replication protocol,
a write-ahead log, a pool that must give back what it lent.

## The idea

`deox test -sched=seed:N DIR` runs each test under the simulator with
seed `N`. `-sched=seeds:K` runs each test under the seeds 1 to `K`.
A test that should always be simulated says so:

```
import "runtime/sim"
import "time"

@test(seeds: 500)
fn replica_catches_up() -> Result[(), Error] {
    let net = sim.network()
    let a = start_node(net, "a:7000")?
    let b = start_node(net, "b:7000")?
    a.put("k", "v")?
    net.partition("a", "b")
    time.sleep(30 * time.second)            // virtual: returns at once
    net.heal()
    eventually(fn() => b.get("k") == Some("v"), 10 * time.second)?
    return Ok
}
```

`@test` gains one optional argument, `seeds`, written as a call's
argument by name (SYNTAX.md §5b). The set of attributes is closed
(SYNTAX.md §16), so this is added there, not invented.

Under the simulator:

- **One thread runs every task.** There are no other workers, no
  poller thread, no timer thread and so no monitor. The program's
  first thread is the only one the runtime starts.
- **The seed chooses.** At each point where the real scheduler would
  let threads race, the simulator draws from a generator seeded by `N`:
  which runnable task runs next, the starting case of a `select`, and
  whether a task that readies another keeps running.
- **Time is virtual.** It moves only when no task can run, and then
  straight to the earliest thing waiting for it.
- **The outside is simulated.** Sockets are in-memory, names resolve
  from a table, and files are real but every operation can be made to
  fail, by rates the test sets and draws the seed makes.
- **What cannot be simulated is reported.** A foreign call, a child
  process, a callback from a thread of C's own.

The guarantee: **the same seed, the same test binary and the same
inputs (arguments, environment, the files read) give the same
schedule**: the same decisions, the same virtual times, the same
injected faults and the same output. Foreign code is outside it, and a
run that called any says so.

## What is virtualised

### The scheduler

The simulator's scheduler is the WebAssembly one's policy, natively.
`deox_tasks.c` already has what one thread needs: a run queue, a
deadline-ordered list of sleepers, channels, `select`, wait groups and
a mutex with locks that are nothing on one thread, and the deadlock
panic ("every task is waiting, and nothing can wake one"). What it does
not have natively is the switch, which is Asyncify's there. A native
build gives it `dx_ctx_switch`, the hosted runtime's own assembly, and
the task's stack from the hosted stack pool, so the prologue check and
the panic trace work as they do in a hosted build. As built (step 1),
less of `deox_tasks.c` was needed: only its mutex is taken, and the
channels, `select`, wait groups and sleepers are the hosted code, whose
locks nothing contends on one thread.

Three changes to that policy:

- The next task is drawn from the runnable ones by the seed, not
  taken from the head of the queue.
- `dx_rand` is seeded from `N`, and draws only for `select`.
- **Yield points.** A lock, an unlock, an `AtomicInt` operation and the
  start of a task may yield, with a probability the seed draws per run. This is
  what makes the claim of the previous section true: two tasks that
  update an atomic between parks interleave there in a parallel run,
  and the simulator must be able to interleave them too.

The runtime of a simulated test is a separate compile of the hosted
runtime, with `-DDX_SIM`, which takes the scheduler, the clock, the
sockets and the hooks from the simulator. The test runner already
compiles the runtime once per set of flags (`internal/testrun/rtcache.go`);
this is one more set. An ordinary build is not touched and pays
nothing, not even a branch.

### The clock

Four functions make up time for the whole runtime: `dx_now_ns` and
`dx_unix_ns`, which `time.now` and `time.unix_nanos` read;
`dx_sleep_ns`, behind `time.sleep`; and `dx_sleep_or`, behind
`time.sleep_or`. `time`'s timers and tickers are tasks that sleep
(`std/time/timers.dx`), and `std/context`'s deadlines are tasks that
call `time.sleep_or`, so both become virtual with nothing changed in
them. Task-scope deadlines (docs/scopes.md) are one timer each and
follow.

The virtual clock starts at a fixed instant, the same for every seed.
When the run queue is empty, the clock jumps to the earliest sleeper,
timer or network delivery, and readies what is due. A test that sleeps
for an hour takes as long as its computation.

Compute does not move the clock. A task that reads `time.now()` in a
loop without parking, waiting for it to change, would spin for ever.
The simulator counts clock reads between parks and, past a bound,
panics with the instruction: "this task reads the clock 10000 times
without parking; under simulation time moves only when every task
waits: sleep, or wait on a channel or a timer".

A run in which every task waits and nothing is due is a deadlock. A
hosted run would wait until the test's timeout; the simulator panics
at once, with `runtime.dump_tasks()`'s listing of what each task waits
on, and the seed.

### The network

The poller is replaced by a simulated network in the runtime: a
listener is an entry in a table of addresses, a connection is a pair
of in-memory queues, and a write is delivered to the other end after a
latency the seed draws within bounds the test sets. Readiness is a
delivery, ordered by the virtual clock. `net.listen`, `accept`, `dial`,
`read`, `write`, `close_write` and the UDP calls keep their signatures;
what changes is the runtime under `dx_rt_accept`, `dx_rt_dial`,
`dx_rt_read` and `dx_rt_write`.

Name resolution, which a hosted build does on threads of its own
(`dx_dns_main`), is a lookup in the simulated network's table. A dial
to an address nobody listens on is refused, as on a real host; a name
nobody registered is `io.Error.NotFound`. Nothing leaves the process.
Several nodes of a cluster are tasks of one process, each with
addresses of its own.

Which host a connection comes from is the task's (settled on #18):
every task runs as a host, the one of the task that spawned it, and
`127.0.0.1` for the main task. `sim.host("a", f)` runs `f`, and every
task it spawns, as host `a`; a dial from them comes from `a`, a listener
on every interface, `listen(":7000")`, is bound on `a:7000`, and
`localhost` is `a`. Code under test needs no change to be a node:

```
sim.host("a", fn() { start_node(net, ":7000") })
sim.host("b", fn() { start_node(net, ":7000") })
```

A dial that names its source (`sim.dial_from`) was not taken, since it
changes the code under test as a clock passed as an argument does; nor
was a partition by the listeners a task holds, which says nothing of a
task with none or with several.

### Files

Files are real, and the runtime's calls on them are synchronous system
calls, which run on the one thread in program order: they are
deterministic for the same files. What the simulator adds is failure.

### Faults

`runtime/sim` gives a test the hooks:

```
sim.disk(sim.DiskFaults{ error: 0.001, short_write: 0.001, fsync: 0.0005 })
let net = sim.network()
net.latency(1 * time.millisecond, 50 * time.millisecond)
net.faults(sim.NetFaults{ reset: 0.001, partial_read: 0.05, loss: 0.01 })
net.partition("a", "b")
net.heal()
if sim.buggify() { return Err(Timeout) }    // false outside the simulator
```

- A disk error is `io.Error.Other` with the system's code (EIO,
  ENOSPC), from the runtime's wrappers of open, read, write, rename and
  `sync`, so the code under test sees what a failing disk would give.
  A short write writes part and fails.
- A partition is between hosts, the tasks' (above): `partition("a",
  "b")` holds back everything delivered between the two.
- A reset ends a connection with ECONNRESET at both ends; a partial
  read returns fewer bytes than were available; a partition holds back
  deliveries between two addresses until `heal`.
- `sim.buggify()` is FoundationDB's: code under test marks a rare path
  (a timeout, a retry, a cache miss) and the simulator takes it at a
  rate the seed draws. Outside the simulator it is false, and the
  branch is a load of a constant.

Every fault is a draw from the seed's generator for faults, and a run
lists the faults it injected when it fails.

### Randomness

Every source a test could read gives the seed's numbers: the keys of
the tables' hashes, which decide the order a `Map` is walked in (what
`DEOX_HASH_SEED` fixes today), `random.entropy`, and `crypto/rand`. A
simulated test is a test build, and nothing in it is a secret.

Each purpose has a stream of its own, split from the seed: the
schedule, `select`, faults, entropy. A test that draws one more random
number then shifts that stream only, not the schedule, which keeps a
seed's run recognisable while the test is being edited.

The runtime must not let an address steer a decision. `dx_select`
sorts its channels by address, but only to lock them in order; the
case is chosen by the draw. That this holds everywhere is a test, not
an assumption (step 1).

### What breaks determinism, and is reported

- **Foreign calls.** C code may start threads, read the clock or the
  network, and keep state between calls. The simulator counts each
  `extern "c"` function called, and a run that called any ends its
  report with "this run called foreign code (sqlite3_step 41 times):
  the schedule of its tasks repeats, what the C code did need not".
  `-sched=strict` makes the first foreign call a failure instead. The
  runtime's own system calls (files, `print`) are not foreign here.
- **A blocking foreign call** holds the only thread. There is no
  monitor to hand its work to another, so a call that waits for
  something another task would do deadlocks the run. It is reported as
  a deadlock inside that call.
- **A callback from a thread of C's own** panics: "a callback from a
  thread that is not the program's cannot run under simulation".
- **Child processes** (`std/os/process`) run for real, on real time; a
  run that starts one is reported as foreign code is.

## Interaction with the rest of the language

- **Ownership and sharing** (§2, §6.3) are unchanged, and are what
  make the yield points enough: what is not behind a channel, a lock or
  an atomic cannot be reached by two tasks.
- **Biased counting** marks an object shared when it crosses tasks; on
  one thread every count update is still made, atomically or not as
  the header says, so the simulator runs the code a hosted build runs.
- **The cycle collector** runs per task, synchronously, with no thread
  of its own (§2.4). Its threshold adapts to counts, not time, so it
  collects at the same points in every run of a seed.
- **Panics** (§7.6) end the process; the runner reports the seed.
- **Generics** (§3.1) and the **backends** are untouched: both call
  the runtime, and the simulator is behind it. The test table
  `internal/cgen/gen.go` writes gains each test's `seeds`.
- **WebAssembly.** The same policy runs under Asyncify; a simulated
  `deox test -target wasi/wasm32` replaces its queue order and its
  `nanosleep` the same way.

## `deox test`

`internal/testrun` already runs each test as a process of its own,
`bin --run NAME`, with its environment set by the runner. A simulated
test is that process with `DEOX_SCHED=N`, once per seed, the runtime
compiled with `-DDX_SIM`. Seeds run in parallel, as packages do under
`-p`. The first failure stops that test's seeds and is reported:

```
FAIL replica_catches_up (seed 4127 of 500; 812 switches, 3 faults, 41.2 s virtual)
     panic: assertion failed: b has the entry a committed
       at raft.check_log (raft/raft_test.dx:88)
     rerun: deox test -sched=seed:4127 ./raft
     shrunk to 37 switches and 1 fault: testdata/sched/replica_catches_up/4127
```

A test's timeout stays real time: a simulated test can still compute
for ever.

## Shrinking

A run is a stream of decisions: for each choice, an index among the
candidates. With `DEOX_SCHED_TRACE=FILE` the runtime writes the
stream as it goes, and with `DEOX_SCHED_REPLAY=FILE` it reads choices
from the file instead of drawing them, taking the first candidate where
the file has none or names one out of range, as Hypothesis replays a
shortened input.

On a failure the runner shrinks, keeping each change after which the
test still fails with the same first line:

1. each injected fault, removed;
2. each switch away from a task that could have gone on, replaced by
   going on, so that the schedule has as few preemptions as it can
   (CHESS bounds its search the same way);
3. the decisions after the failure, dropped.

The result is written to `testdata/sched/NAME/SEED`, and every later
run of the tests replays it first, as the fuzz corpus is (SPEC §8.5).
A trace is tied to the binary it was made with: after a change to the
code it replays as far as its choices still make sense, which is what
a fuzz input does too.

## Alternatives not taken

- **The hosted runtime with `DEOX_WORKERS=1` and `DEOX_SEED`.** The
  closest thing today. It still has the timer, poller and monitor
  threads, the real clock, and grace periods measured in real
  nanoseconds, so it does not repeat.
- **Record and replay** (rr). It replays one run exactly, threads
  included, but explores nothing, and a recording is the one machine's.
  It stays useful beside this.
- **A clock passed as an argument**, an interface for time and one for
  the network, as many simulators in libraries do. It threads a
  parameter through every function and still misses the timers, the
  contexts and every library that reads the clock itself.
- **Deterministic multithreading** (Kendo, CoreDet). It keeps the
  parallelism and repeats the order of synchronisation, at a large
  cost in the runtime, and explores nothing either.
- **Exhaustive exploration** (loom, CHESS). Complete for small tests,
  and possible later over the same decision stream (Open questions).

## How it would be built

Each step stands alone, with its own test:

1. **A native single-threaded scheduler under a seed.** `-DDX_SIM` in
   `runtime/deox.c` takes `deox_tasks.c`'s queue, sleepers, channels,
   select, wait groups and mutex over `dx_ctx_switch`, starts no other
   thread, draws the next task and `select`'s case from `DEOX_SCHED`.
   Tests that touch the network are refused under it, saying so. Test:
   `TestSimRepeats` in `cmd/deox`, a program of fifty tasks over
   channels, select and a mutex, whose printed interleaving is the same
   for one seed run twice, once with address randomisation off and
   once on, and differs between seeds.

   *Done.* The hosted runtime compiled with `-DDX_SIM` is the
   simulator's scheduler, and until `deox test -sched` exists (step 3)
   a program is built with it through the driver's compiler flags:
   `DEOX_CFLAGS=-DDX_SIM deox build -o prog main.dx`, then
   `DEOX_SCHED=N ./prog`. The flags are in the cache's keys, so the two
   runtimes sit side by side in it. Under `DX_SIM` the runtime starts
   no thread but the program's own: `dx_run` makes one proc and one
   worker, as a hosted build with `DEOX_WORKERS=1` has them, and runs
   `dx_sim_schedule` on the first thread in place of the workers'
   loop; there is no poller, no timer thread and so no monitor, and
   no resolver threads. A task is a hosted task: its stack comes from
   the stack pool, so the prologue check, `runtime.with_stack`,
   foreign calls and the panic trace are what they are in a hosted
   build, and it runs until it parks, yields or ends. The runnable
   tasks are an array in the order they were readied, and at each
   switch the next is drawn from it by the seed, one draw where there
   is a choice: a task readied by the one running is a candidate like
   any other, no likelier to run next. Channels, select and wait
   groups are the hosted code, whose locks nothing contends on one
   thread; the mutex is `deox_tasks.c`'s (taken, or the task waits its
   turn, and an unlock hands the lock to the first waiter), since the
   hosted lock's barging is a race between threads and its starvation
   bound is a millisecond of real time. `DEOX_SCHED` is the seed, a
   zero included and the value when it is unset; two streams are split
   from it, the schedule's and `select`'s, so that a program that
   selects once more shifts `select`'s draws and not the schedule's;
   `DEOX_SEED` is not read. The sleepers are the hosted timer heap
   without its thread, still on the real clock: the scheduler readies
   those that are due before each draw and sleeps the thread until the
   first when nothing can run, which step 2 replaced. A socket
   (`listen`, `dial`, `bind`) and a wait on a descriptor are refused
   with a panic that says the network is not simulated yet and to run
   the test without `-DDX_SIM`; with nothing runnable and nothing
   asleep the run is a deadlock and panics saying so, with the seed.
   A callback from a thread of C's own that readies a task panics too.
   An ordinary build is untouched: with `DX_SIM` undefined the
   preprocessed runtime is byte for byte what it was. Tested by
   `TestSimRepeats` in cmd/deox (`sim_test.go`): fifty tasks over two
   unbuffered channels, a `select` and a mutex, each printing what it
   did; one seed run twice prints the same 111 lines, seeds 7 and 8
   differ, and `DEOX_SCHED=0` and the variable unset agree. Every run
   is a new process under address-space randomisation, so the two
   agreeing already shows no address steers a decision; on Linux a
   third run is made with randomisation off through `setarch -R`
   where it is installed, and on macOS, which gives no supported way
   to start a child without it, the test says so and makes only the
   runs with it on. `TestSimRefusesNetwork` holds the two panics to
   their messages.
2. **The virtual clock.** `dx_now_ns`, `dx_unix_ns`, `dx_sleep_ns`,
   `dx_sleep_or`; the deadlock report with the task dump; the bound on
   clock reads. Test: std/time's and std/context's tests pass under
   simulation, an hour of `time.tick` runs in milliseconds, and a
   deadlock and a clock loop are reported with their messages.

   *Done.* Under `DX_SIM`, `dx_now_ns` and `dx_unix_ns` read one
   virtual clock, which starts at 2025-01-01T00:00:00Z in every run,
   the monotonic reading and the wall clock's alike, so that
   `time.now`, `time.unix_nanos` and what is built on them give the
   same numbers for the same seed. `dx_sleep_ns` and `dx_sleep_or` are
   the hosted code: a sleeper is a deadline in the timer heap, read off
   the virtual clock, and the scheduler readies those that are due
   before each draw. When nothing is runnable the clock is set to the
   first deadline, at once, where step 1 slept the thread until it;
   nothing in the runtime of a simulated build waits on real time any
   more. `time`'s timers and tickers and `std/context`'s deadlines are
   tasks that sleep, and needed no change. The clock moves only there,
   so compute takes no time and a task that waits for the clock to
   change without parking would spin: the reads by tasks are counted,
   the runtime's own (a sleep's deadline, the scheduler's) are not, the
   count starts again whenever a task parks or ends (a yield does not
   let the clock move, and does not), and the ten thousand and first
   read panics with the instruction to sleep or wait, and the seed.
   With nothing runnable and nothing asleep, the deadlock's panic is
   now preceded by the task dump of `runtime.dump_tasks()`, every task
   and what it waits on, with its stack; the dump is taken by the
   scheduler between two tasks, where every stack can be walked and
   nobody needs stopping, and `runtime.dump_tasks()` itself works so
   too, at a yield (it waited for the poller thread before, which a
   simulated build does not have). The addresses of channels in the
   dump are the process's, and differ from one run to the next. An
   ordinary build is still untouched, its preprocessed runtime byte for
   byte what it was. Tested in cmd/deox (`sim_test.go`):
   `TestSimClock` takes 3600 ticks of a second from `time.tick`, which
   print an hour of virtual time from the fixed start, in well under a
   second of processor time; `TestSimReports` holds the deadlock's
   dump and panic, the clock loop's panic, a loop that reads the clock
   a hundred times between sleeps for a virtual hour without one, and
   `runtime.dump_tasks()` to their output; `TestSimStdTime` runs
   std/time's and std/context's tests under the seeds 1 to 3, all of
   which pass unchanged. Benchmarks under simulation are meaningless,
   since their loop's clock does not move; nothing refuses them yet.
3. **`deox test -sched` and `@test(seeds:)`.** The flag in
   `cmd/deox/flags.go`, the seeds in `internal/testrun`, the attribute's
   argument in the checker and in `gen.go`'s test table, hash keys and
   entropy from the seed. Test: a test in `internal/testrun/testdata`
   that loses an update across a park passes without `-sched`, fails
   under one of the seeds 1 to 200, and fails again under the seed it
   reports.

   *Done.* `deox test -sched=seed:N DIR` runs every test under the
   seed N, and `-sched=seeds:K` under the seeds 1 to K; a tree,
   `DIR/...`, passes the flag to each package's run. `@test(seeds: K)`
   runs a test under the seeds 1 to K without the flag, whose seeds
   replace its own. An attribute's argument may now be written by
   name, as a call's is: the parser keeps the names beside the
   arguments (`ast.Attr.ArgNames`), the formatter and the tree-sitter
   grammar write and read them, and the checker takes one only for
   `@test`, whose one argument is `seeds`, an integer literal of 1 or
   more; `@test(50)` is refused with the fix that names it, and a wrong
   name, a zero, a second argument or a name on another attribute each
   with what to write. The checker records the seeds
   (`Info.TestSeeds`), and the test table that `gen.go` writes has them
   beside the names, which the binary prints with `--list-seeds`. The
   runner (`internal/testrun/sim.go`) links a second binary when a
   test is simulated, the same program over the runtime compiled with
   `-DDX_SIM`, cached apart by its flags, and runs the test once per
   seed, each a process with `DEOX_SCHED` set, as many at a time as
   there are processors. It reports the smallest seed that fails,
   whatever run ended first: a seed above one that failed is not
   started, and those below it all finish. The report is that seed and
   how many there were, the run's output, and the command that reruns
   it, `rerun: deox test -sched=seed:N DIR`; the counts of switches and
   faults and the virtual time the sketch shows wait for steps 5 and 7.
   Under `DX_SIM` the keys of the tables' hashes and every random byte
   (`random.entropy`, `os.entropy`, `crypto/rand`) come from two more
   streams of the seed, after the schedule's and `select`'s, so a
   `Map` is walked in the seed's order; `DEOX_HASH_SEED` is not read.
   Benchmarks are not simulated, and `-sched` is refused with
   `-target wasi/wasm32` (step 8) and beside `-fuzz`. Tested by
   `TestSimLostUpdate` in internal/testrun (`sim_test.go`), over
   `testdata/lostupdate`: two deposits read a balance, hand an auditor
   what they read, which parks them, and write it back plus one. On one
   worker of the hosted scheduler they take turns and the test passes;
   the test pins `DEOX_WORKERS=1`, since on several workers the two
   can run at once and the race is lost about one run in five, which
   is the bug, found by chance. Under the seeds 1 to 200 it fails,
   naming a seed, and under that seed alone fails again with the same
   panic. `TestSimSeedsAttr` runs `testdata/seeded`, where the same
   deposit under `@test(seeds: 50)` fails without the flag, one that
   updates under the lock passes its fifty seeds, and a plain test runs
   once; `TestParseSched` holds the flag's errors to their words;
   `TestSimRandomness` in cmd/deox holds the hash order,
   `random.entropy` and `rand.bytes` to the seed, the same with
   `DEOX_HASH_SEED` set or not and different between two seeds; and
   `testseeds.dx` holds the checker's errors.
4. **The simulated network.** Listeners, connections, latency and
   names in the runtime under `dx_rt_*`; `runtime/sim`'s `network`.
   Test: std/net's and std/net/http's tests pass under a hundred seeds;
   a dial to an outside address is refused with its message.

   *Done.* Under `DX_SIM` the runtime's socket calls, `dx_rt_listen`,
   `accept`, `dial`, `read`, `write`, `close`, `close_write`,
   `local_addr`, `bind_udp`, `send_to` and `recv_from`, are the
   simulator's, and `std/net` is unchanged above them. A simulated
   socket's descriptor is 2^30 or more, so a file and a socket are told
   apart by the number, and is the lowest free one above that, as a
   host gives them. A listener and a UDP socket are an address in a
   table; a port of 0 is the next free one from 49152, the same in
   every run, and a listener on every interface (`:0`, `[::]:0`) takes
   a dial to any address. A name is known once something listens or
   binds on it and stays known for the run; `localhost` is 127.0.0.1
   and then ::1, as `a_name_is_dialed_at_each_of_its_addresses`
   expects of a host; a dial to an address nobody listens on is
   ECONNREFUSED, and to a name nobody bound `io.Error.NotFound`. An
   address is parsed by the hosted rules, so the same strings are
   refused, and no resolver is asked. A connection is two ends, each
   holding what was delivered to it and not read. A write is cut into
   segments of at most 64 KiB, each an event on the virtual clock at a
   latency drawn from a fifth stream of the seed, split after the
   others so that theirs do not move, and never before the end's last
   delivery, so a stream stays in order; what an end has written and
   its peer not read is at most 256 KiB, past which the write waits for
   a read, which is what a host's socket buffers do to a writer whose
   peer is slow or never reads. A datagram is an event of its own and
   may overtake another; one sent to a port nobody bound, or past 256
   waiting, is lost. A dial is a round trip: the connection reaches the
   listener's backlog after one latency and the dialer hears after
   another; a listener closed meanwhile, or one whose backlog of 128 is
   full, resets it. `close_write` and `close` send the end after what is
   on the way, a write after either is EPIPE, and a write to a peer that
   closed is EPIPE too. A task that must wait waits on the socket's
   channel of one byte, with its stop channel where it has one, which
   is looked at first as a host's wait does; whatever changes the
   socket sends on it, and a task that leaves something behind for
   another waiter sends again, so four tasks accepting on one listener
   are woken one per connection. The scheduler fires the events that
   are due before each draw, and when nothing can run the clock moves
   to the first sleeper or the first event, whichever is first; a run
   with neither and nothing runnable is still the deadlock it was.
   `runtime/sim` is a package of one handle for now: `sim.network()`,
   whose `latency(min, max)` sets the bounds of the latencies drawn
   from then on, 10 µs to 1 ms until it is called, and does nothing
   outside the simulator, so a test that sets it runs on a host too.
   Partitions, resets and the other faults are step 5's. A wait on a
   descriptor that is not a socket, a pipe or a terminal, still panics,
   now saying that only sockets are simulated. Tested in cmd/deox
   (`sim_test.go`): `TestSimNetwork` listens on `a:7000`, dials it and
   echoes a request with the latency set to exactly 5 ms, and the times
   it prints, 10 ms for the dial and 20 for the answer, are the virtual
   clock's under every seed; a dial to 93.184.216.34:80 is "Connection
   refused" and one to example.com:80 "not found". `TestSimRefusesPipes`
   holds the panic of a read from a child's output to its words, and
   `TestSimStdNet` runs std/net's 17 tests and std/net/http's 39 under
   `-sched=seeds:100`, which all pass unchanged; it is skipped with
   `-short`.
5. **Faults and `buggify`.** The disk and network faults of
   `runtime/sim`. Test: a write-ahead log that checks its fsyncs,
   under faults, recovers or reports every injected error as an
   `io.Error`; the fault list printed on failure.
   *Done.* Every task runs as a simulated host, an id in the task that
   the runtime gives a spawned task from the one that spawns it, 0 for
   127.0.0.1 and the main task. `sim.host(name, f)` sets the running
   task's for the call of `f` and puts it back after; a name or an IPv4
   address is taken, and anything else (`"a:7000"`, an empty string)
   panics with what to give. Under a host other than 127.0.0.1 a dial's
   end is that host, a listener or a UDP socket on every interface is
   bound on it, and `localhost` is it; the host is known to the network
   from its first use. Every event of the network says which two hosts
   it goes between: a connection's bytes and its end between the two
   ends' hosts, its arrival from the dialer's to the dialed one, and a
   datagram from its sender's host to the one it was sent to. A dial is
   now an arrival at the listener and an answer back, each after a
   latency, and it returns when the answer arrives, so a dial across a
   partition waits for the heal, or for its stop channel; a listener
   closed meanwhile is ECONNREFUSED. `sim.Network.partition(a, b)` cuts
   the two hosts both ways: an event between them that falls due is
   held back, in the order it fell due, and `heal()` ends every
   partition and gives the held events back to the clock at the present
   time with their place in the order events were made, which is before
   anything sent since, so a stream stays in order. Faults are drawn
   from a sixth stream of the seed. `sim.Network.faults(NetFaults{
   reset, partial_read })` makes a delivery of a connection's bytes
   reset it instead, at the rate `reset`: both ends read what they hold
   and then ECONNRESET, and their writes fail with it; and a read that
   could return n bytes, n of 2 or more, returns from 1 to n - 1 at the
   rate `partial_read`. Datagrams had no faults of their own beyond
   being lost when nobody is bound; docs/quic.md's step 7 added
   `NetFaults.loss`, the rate at which a datagram is lost on its way,
   drawn from the same stream and logged as the others are. `sim.disk(DiskFaults{ error,
   short_write, fsync })` falls on the runtime's calls on regular
   files: an open, `open_with` or `create`, a read, `read_all` or
   `pread`, a write, `write_all` or `pwrite`, and a rename fail at the
   rate `error` with EIO, a write as often with ENOSPC; a write is cut
   at the rate `short_write`, its first 1 to n - 1 bytes written and
   ENOSPC returned; and a sync fails with EIO at the rate `fsync`. A
   descriptor that is not a regular file, a pipe or a terminal, never
   fails, so the program's own output is not the disk. `sim.buggify()`
   is false outside the simulator, a call into the runtime that returns
   it, and under it true at a rate drawn once per run from the faults'
   stream: never in a quarter of the runs, and in the others one call
   in a hundred, in ten or in four; FoundationDB's choice per site is
   not made, since nothing in a run names a site the same way twice
   but its address, which differs between runs. Every fault injected,
   a true buggify included, is counted and the first fifty are worded
   with their virtual time; a run that panics, or exits with a code
   other than 0, which a failed test does, ends its output with a line
   saying its seed, how many switches the scheduler made, how many
   faults it injected and the virtual time, then the faults, which the
   runner shows with the rest of the run. Outside the simulator every
   call of `runtime/sim` does nothing. Tested by `TestSimDiskFaults` in
   internal/testrun (`sim_test.go`), over `testdata/wal`: a log of
   lines, each a payload and its checksum, acknowledges a record once
   it is written and synced, and after any error opens the file again,
   keeping the records that check and cutting off a torn write's
   bytes; under 2% of each disk fault, 200 records under each of the
   seeds 1 to 100 lose none that was acknowledged, every error the log
   reports is EIO or ENOSPC, and some are injected under every seed. A
   log that does not open the file again after an error loses most of
   its records under the first seed. A test there that trusts the disk
   fails, and its run's report lists the open that failed. In cmd/deox
   (`sim_test.go`), `TestSimPartition` runs two hosts with a latency of
   exactly 5 ms: a listener on `:7000` in host `a` is `a:7000`, `b`
   dials it in 10 ms, and what `b` writes at 110 ms, while the two are
   partitioned from 50 ms to 550 ms, arrives at 550; `TestSimFaults`
   injects a partial read and a reset, holds their outcome and
   buggify's count to the seed, finds buggify off under some of eight
   seeds and on under others, and reads the report of the failed run;
   and `TestSimReports` holds `sim.host`'s refusal to its words. Two
   things of step 4 changed on the way: a wait on a socket with no
   stop channel of its own stops with the task's scope, as a hosted
   wait now does, and the first write to a peer that closed is taken
   and lost, as on a host, and only the next fails with EPIPE, which
   std/net's `a_scope_stops_accept_and_read` relies on.
6. **Foreign code reported**, and `-sched=strict`. Test: std/database/sqlite's
   tests report their calls; under `strict` the first call fails.
   *Done.* Every foreign call cgen makes goes through
   `dx_foreign_call` with a carrier whose first word is the C
   function's pointer (the LLVM backend's bridge of a variadic call
   gained the word to match), and under `DX_SIM` the runtime counts the
   call by that pointer and names it through the dynamic linker, which
   names a library's functions (`sqlite3_step`); one linked into the
   program itself, which exports none, is named by its offset there,
   the same in every run. A child process started by `std/os/process`
   is counted too, as "the child process CMD". A run that called any
   ends with "simulation: this run called foreign code (sqlite3_open_v2
   1 time, sqlite3_step 9 times, and 16 more): the schedule of its
   tasks repeats, what the C code did need not", the first ten in the
   order they were first called, after the rest of the failure report
   when it fails; the runner shows the line under a test that passed,
   from the run of its last seed. `-sched` takes `strict`, alone or
   joined to a seed's part by a comma (`-sched=seeds:100,strict`); alone
   each test runs under its own `@test(seeds:)` or the seed 1. The
   runner then sets `DEOX_SCHED_STRICT=1`, and the first foreign call
   or child process panics with its name and the instruction to run
   without strict or keep the call out of the test; the rerun command
   keeps `,strict`. The runtime's own calls of the system, files and
   `print`, are not foreign. Tested by `TestSimForeign` in
   internal/testrun, over `testdata/foreign`: a test that calls `abs`
   41 times is reported as "abs 41 times" and one that calls nothing
   is not, and under strict the first fails with the panic and a rerun
   that keeps strict; `TestParseSched` holds the flag's new forms and
   errors; in cmd/deox, `TestSimSqlite` runs std/database/sqlite's
   tests under `-sched=seed:1`, where they report `sqlite3_open_v2`
   and the rest, and under `-sched=strict`, where each fails at its
   first call; and `TestSimRefusesPipes` finds its child process
   reported. Two of sqlite's tests fail under the simulator, which is
   what the report is there to say: its busy timeout sleeps in C, on
   the real clock, so the test that measures it sees no virtual time
   pass, and a progress handler that reads the clock in a loop inside
   a statement never lets the virtual one move.
7. **Traces and shrinking.** `DEOX_SCHED_TRACE`, `DEOX_SCHED_REPLAY`,
   the three passes, `testdata/sched`. Test: step 3's test shrinks to
   the two switches that lose the update, and its file replays.
   *Done.* Every decision of a simulated run goes through one function
   of the runtime, `dx_sim_decide(kind, n, raw)`, which takes `raw % n`
   from the purpose's stream as before, so that a seed's run is what it
   was: the next task (`s`), a select's first case (`c`), a latency
   (`l`), whether a fault falls (`f`, 1 when it does), how it falls
   (`a`: how many bytes a short write or a partial read keeps, EIO or
   ENOSPC) and buggify's rate for the run (`b`). `DEOX_SCHED_TRACE=FILE`
   writes each as a line, `KIND INDEX N`, after a comment naming the
   seed, and flushes them when the run ends, a panic included;
   `DEOX_SCHED_REPLAY=FILE` takes the decisions from the file in order,
   and the first candidate, 0, where the file has none, names another
   kind or one out of range. The streams are drawn from either way, so
   what the file does not decide, the hash keys and the entropy, is
   the seed's. The first candidate of a schedule's decision is the task
   readied longest ago, so a run of first candidates is the queue's
   order, the same under every seed. On a failure the runner
   (`internal/testrun/shrink.go`) runs the seed again with a trace and
   keeps the first line the run printed; it then replays changed
   traces, keeping each change after which the test still fails with
   that first line and taking the replay's own trace as the new one:
   each fault that fell, made not to fall; then each decision of the
   schedule that is not the first candidate, made the first, again
   until a pass changes nothing; and what follows the failure is not in
   any trace, since a run ends there. A shrink makes at most 300 runs.
   The result is written to `testdata/sched/NAME/SEED` beside the
   package, and the report says "shrunk to N switches and F faults",
   counting the switches to a task other than the first candidate, the
   preemptions in CHESS's sense, and the faults that still fall.
   `DEOX_SCHED_SAVE=0` shrinks without writing, for a tree that must
   not change, as the tests of std do. Every later run of the package's
   tests replays a test's files first, in the order of their seeds,
   whether or not the test is simulated otherwise, and a file whose
   replay fails fails the test, "replaying testdata/sched/NAME/SEED",
   before it runs any other way; the file stays, as a fuzz input does,
   and passes once the bug is fixed. Tested by `TestSimLostUpdate` in
   internal/testrun, over a copy of `testdata/lostupdate`: the failure
   the seeds 1 to 200 find, out of seven switches, is shrunk to one
   switch away from the queue's order and no fault (the sketch's two
   switches counted every switch between the deposits, not the
   preemptions), the file says so, and the next run without `-sched`
   replays it and fails with the same panic; by `TestSimReplay` in
   cmd/deox, where seed 7's trace replayed under seed 8 gives seed 7's
   run, a replay traces what it replayed, and an empty file, or one of
   decisions out of range, gives the queue's order under any seed. The
   tests whose packages fail on purpose (`testdata/seeded`,
   `testdata/wal`, `testdata/foreign`, std/database/sqlite) set
   `DEOX_SCHED_SAVE=0`.
8. **Yield points** at locks, atomics and spawns, then the same
   simulator under `-target wasi/wasm32`. Test: a lost update between
   two `AtomicInt` loads and stores with no park between them, found
   under some seed.

   *Done, the yield points.* Under `DX_SIM` a `sync` lock, before it
   is taken, an unlock, after it, a spawn, after the new task is
   readied, and every atomic operation of the program, before it, call
   `dx_sim_yield_point`, which yields at the run's rate: none in a
   quarter of the runs and one in fifty, ten or three in the others,
   drawn once (decision `p`) from a seventh stream of the seed, from
   which each point's draw comes too (decision `y`, 1 when it yields).
   The C backend writes `DX_SIM_YIELD_POINT()` before each `std/atomic`
   operation but a fence, which `deox_core.h` defines as that call
   under `DX_SIM` and as nothing otherwise; the simulator's binary
   compiles the program with `-DDX_SIM` as well as the runtime, so no
   other build has it. The LLVM backend open-codes atomics without one.
   A point in C's frames, a foreign call or a callback, does not
   yield. The shrinker treats a yield taken as a switch: it undoes it
   in its second pass and counts it among the switches it reports.
   Tested by `TestSimAtomicRace` in internal/testrun, over
   `testdata/atomicrace`: two tasks of fifty increments of an
   `AtomicInt` by a load and a store pass on one worker of the hosted
   scheduler, lose some under one of the seeds 1 to 200, and lose them
   again under that seed alone.

   *Done, under WebAssembly.* `deox test -target wasi/wasm32 -sched=…`,
   and a test written `@test(seeds:)`, run under the scheduler of
   `deox_tasks.c` compiled with `-DDX_SIM`, in a second module of the
   same tests, each seed a run of wasmtime with `DEOX_SCHED` set
   (`--env`). Its streams are split from the seed in a native
   simulated build's order: the next task is drawn from the ready ones
   in the order they were readied, select's first case from its own
   stream, the hash keys and every random byte (`random_get` no more)
   from theirs, and the yield points, with the same rates, at a lock,
   an unlock, a spawn and an atomic operation, though not where
   JavaScript is below, which no unwind saves; the same seed gives the
   same numbers natively and under WebAssembly, so `testdata/atomicrace`
   loses the same increments under seed 1 in both. The clock is virtual
   from 2025-01-01T00:00:00Z and moves to the first sleeper when nothing
   can run, where the hosted WebAssembly scheduler slept the thread; a
   deadlock says the seed. What the native simulator has beyond that
   is not here: WASI has no sockets, so no network; no faults are
   injected; nothing is traced, so a failure is not shrunk, and the
   runner reports the smallest seed that fails and the rerun, which
   names the target; the reads of the clock are not bounded; and
   `-sched=strict`, which watches a native run's foreign calls, is
   refused. The freestanding test main gained `--list-seeds`. Tested by
   `TestWasmSim` in cmd/deox (`free_test.go`): `testdata/atomicrace`
   passes under wasmtime without `-sched` and fails under one of the
   seeds 1 to 200, with the rerun that names the target; std/time's
   tests pass under three seeds; and strict is refused.

## Open questions

- **Crashes.** TigerBeetle's storage faults include a crash that loses
  what was written and not synced, and torn writes. That needs the
  simulator to hold unsynced writes itself, a file system in memory,
  which this sketch leaves for after step 5.
- **Exhaustive search.** The decision stream is what a depth-first
  search over schedules walks. Bounded by preemptions, as CHESS does,
  it would prove a small test correct for every schedule, not just
  the sampled ones.
- **Several processes.** A cluster as tasks of one process covers code
  written for it; a test of a real binary against another needs the
  simulator to run both, which FoundationDB did and this does not.
- **Seeds across changes.** Streams per purpose keep a seed's run
  recognisable while a test is edited, but not while the code under
  test is. Whether traces should carry enough to say "this no longer
  replays" is unclear.
- **`DEOX_SEED`.** Once the simulator exists, the hosted variable says
  less than it seems to. It could be documented as seeding `select`
  alone, or removed in favour of `DEOX_SCHED`.
