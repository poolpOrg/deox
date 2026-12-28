package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestThreadSanitizerSeesTasks builds two programs under
// ThreadSanitizer (#455). The first has no race: tasks hand values
// along a chain of channels, sleep, and park and resume on other
// threads. Each task is a fiber to the sanitizer, and the runtime's
// own locks and hints are shown to it as they are, so it reports
// nothing. Before, every task switch read as one thread touching
// another's stack, and every lock a parked task held as unlocked by
// the wrong thread. The second has a race, two tasks bumping one word
// of C memory, and it is reported, between the two tasks. A third
// takes two sync.Mutexes in both orders, which the sanitizer reports
// as a deadlock in waiting, on Linux: on the macOS runner it reported
// none, though the race of the second is seen there. A fourth makes foreign calls long enough
// for the monitor to hand their procs to other threads, and must run
// with nothing reported. A fifth shares lists and maps between tasks
// by copying them. A sixth collects cycles on two tasks at once, whose
// collections shared one list of members until #2017, and a seventh
// sleeps in a member's drop while other tasks collect. Then the tests of std/sync run under it
// and pass with nothing reported, and last the deadlock check's stress
// (testdata/deadlock.dx busy, with -DDX_DL_INJECT). All of it under either backend: the
// LLVM backend's own code is instrumented as the C backend's is (#501).
func TestThreadSanitizerSeesTasks(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	for _, b := range []string{"c", "llvm"} {
		t.Run(b, func(t *testing.T) {
			if b == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			threadSanitizerSeesTasks(t, b)
		})
	}
}

func threadSanitizerSeesTasks(t *testing.T, backend string) {
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	build := func(name, src string) string {
		path := filepath.Join(dir, name+".dx")
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(dir, name)
		cmd := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, path)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=thread -g")
		if out, err := cmd.CombinedOutput(); err != nil {
			if strings.Contains(string(out), "tsan") || strings.Contains(string(out), "sanitize") {
				t.Skipf("this C compiler has no ThreadSanitizer to link:\n%s", out)
			}
			t.Fatalf("build %s: %v\n%s", name, err, out)
		}
		return bin
	}
	quiet, racy, order := build("quiet", tsanQuietProgram), build("racy", tsanRacyProgram), build("order", tsanLockOrderProgram)
	handoff := build("handoff", tsanHandoffProgram)
	deadline := build("deadline", tsanDeadlineProgram)
	cow := build("cow", tsanCowProgram)
	collect := build("collect", tsanCollectProgram)
	suspend := build("suspend", tsanSuspendProgram)
	for i := 0; i < 3; i++ {
		out, err := exec.Command(quiet).CombinedOutput()
		if err != nil || strings.Contains(string(out), "ThreadSanitizer") {
			t.Fatalf("a program without a race, run %d: %v\n%s", i+1, err, out)
		}
		if !strings.Contains(string(out), "23900 9940050000") {
			t.Fatalf("a program without a race printed:\n%s", out)
		}
	}
	// Foreign calls that last: the monitor gives their procs to other
	// threads, whose own calls count on from the number left. Before,
	// a thread read that count again after leaving it, a race with the
	// proc's next holder.
	for i := 0; i < 5; i++ {
		cmd := exec.Command(handoff)
		cmd.Env = append(os.Environ(), "DEOX_WORKERS=2")
		out, err := cmd.CombinedOutput()
		if err != nil || strings.Contains(string(out), "ThreadSanitizer") || !strings.Contains(string(out), "4800") {
			t.Fatalf("procs handed on from foreign calls, run %d: %v\n%s", i+1, err, out)
		}
	}
	// Deadlines that fire on the timer's thread as the task drops the
	// contexts they belong to. Before the timer's scope was shared, the
	// two threads moved its count as a plain integer (#608 step 4b).
	for i := 0; i < 3; i++ {
		out, err := exec.Command(deadline).CombinedOutput()
		if err != nil || strings.Contains(string(out), "ThreadSanitizer") || !strings.Contains(string(out), "done true") {
			t.Fatalf("deadlines fired beside their contexts' drops, run %d: %v\n%s", i+1, err, out)
		}
	}
	// Lists and maps copied into tasks share their buffers, whose counts
	// turn atomic as they cross; a change on either side copies the
	// buffer first, and the drops on both sides race only on the count
	// (#608 step 9a).
	for i := 0; i < 3; i++ {
		out, err := exec.Command(cow).CombinedOutput()
		if err != nil || strings.Contains(string(out), "ThreadSanitizer") || !strings.Contains(string(out), "16 64 64 s0") {
			t.Fatalf("lists and maps shared by tasks, run %d: %v\n%s", i+1, err, out)
		}
	}
	// Tasks on two threads collecting cycles at once: the list of a
	// collection's members was one for the process, a race on every
	// run (#2017); each task's own now.
	for i := 0; i < 3; i++ {
		cmd := exec.Command(collect)
		cmd.Env = append(os.Environ(), "DEOX_WORKERS=2")
		out, err := cmd.CombinedOutput()
		if err != nil || strings.Contains(string(out), "ThreadSanitizer") || !strings.Contains(string(out), "live 0") {
			t.Fatalf("tasks collecting cycles at once, run %d: %v\n%s", i+1, err, out)
		}
	}
	// A member's drop that sleeps mid-collection while other tasks
	// collect: a collection's lists are the thread's only up to its
	// members' drops (#2017, kept within a task's size).
	for i := 0; i < 3; i++ {
		cmd := exec.Command(suspend)
		cmd.Env = append(os.Environ(), "DEOX_WORKERS=2")
		out, err := cmd.CombinedOutput()
		if err != nil || strings.Contains(string(out), "ThreadSanitizer") || !strings.Contains(string(out), "live 0") {
			t.Fatalf("drops that sleep while tasks collect, run %d: %v\n%s", i+1, err, out)
		}
	}
	// A task's end collects until no cycle is left and is counted out
	// of its group or scope only after (#2045): the drops of a task's
	// end run before its wait returns, with two workers, the waiter on
	// the other thread.
	for _, tc := range []struct{ name, want, workers string }{
		{"taskend", taskEndOut, "2"}, {"taskstart", taskStartOut, "2"}, {"taskendsuspend", taskEndSuspendOut, "2"}, {"dropwaits", dropWaitsOut, "2"},
		// A recursive value's cells, freed from the running task's list
		// (#2078), with four workers: a release resumed on another
		// thread raced with the one it left, and read its freed block.
		{"cellthreads", cellThreadsOut, "4"}, {"cellend", cellEndOut, "4"}, {"cellnested", cellNestedOut, "4"},
		// Cycles through closures' captures collected in four tasks at
		// once, each tracing its environments through their descriptors
		// (#1995).
		{"closuretasks", "live 0\n", "4"},
	} {
		src, err := os.ReadFile(filepath.Join("testdata", "cycledrop", tc.name+".dx"))
		if err != nil {
			t.Fatal(err)
		}
		bin := build(tc.name, string(src))
		for i := 0; i < 3; i++ {
			cmd := exec.Command(bin)
			cmd.Env = append(os.Environ(), "DEOX_WORKERS="+tc.workers)
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			if err != nil || strings.Contains(stderr.String(), "ThreadSanitizer") || stdout.String() != tc.want {
				t.Fatalf("%s, a task's end collected before its wait returned, run %d: %v\n%s\nwant:\n%s\n%s", tc.name, i+1, err, stdout.String(), tc.want, stderr.String())
			}
		}
	}
	// A drop that panics mid-release while another task's release is
	// parked, four workers (#2078): the panic ends the program, with no
	// race between the two releases' lists. TestCycleDropPhases runs it
	// under AddressSanitizer (#2080).
	{
		src, err := os.ReadFile(filepath.Join("testdata", "cycledrop", "cellpanic.dx"))
		if err != nil {
			t.Fatal(err)
		}
		bin := build("cellpanic", string(src))
		for i := 0; i < 3; i++ {
			cmd := exec.Command(bin)
			cmd.Env = append(os.Environ(), "DEOX_WORKERS=4")
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			if err == nil || strings.Contains(stderr.String(), "ThreadSanitizer") || stdout.String() != "dropped before the panic: 599\n" || !strings.Contains(stderr.String(), "panic: an item's drop panics") {
				t.Fatalf("cellpanic, a panic mid-release beside a parked one, run %d: %v\n%s\n%s", i+1, err, stdout.String(), stderr.String())
			}
		}
	}
	// Two workers, to be safe rather than of need: the second gate's
	// spin holds a proc, and the other task gets past it with one
	// worker too (tsanRacyProgram, #2094).
	rcmd := exec.Command(racy)
	rcmd.Env = append(os.Environ(), "DEOX_WORKERS=2")
	out, err := rcmd.CombinedOutput()
	text := string(out)
	if err == nil || !strings.Contains(text, "WARNING: ThreadSanitizer: data race") || !strings.Contains(text, "bump") {
		t.Fatalf("the race between two tasks was not reported: %v\n%s", err, text)
	}
	// A sync.Mutex is a lock to the sanitizer, so two taken in both
	// orders are a deadlock it reports, though this run never waits.
	// Linux only: the sanitizer of the macOS runner's clang reported no
	// lock-order inversion of this program, under either backend, where
	// it reports the race above (platforms run 47426357752).
	if runtime.GOOS == "linux" {
		out, err = exec.Command(order).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "WARNING: ThreadSanitizer: lock-order-inversion") {
			t.Fatalf("two Mutexes taken in both orders were not reported: %v\n%s", err, out)
		}
	}
	// std/sync's own tests: contended locks, waits, a lock that starves.
	// Before the fiber switches were left out of the instrumentation
	// they crashed in the sanitizer's shadow call stack, which the
	// programs above happened not to.
	cmd := exec.Command(driver(t), "test", "-backend="+backend, filepath.Join(std, "sync"))
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=thread -g")
	out, err = cmd.CombinedOutput()
	if err != nil || strings.Contains(string(out), "ThreadSanitizer") || !strings.Contains(string(out), "ok: ") {
		t.Errorf("std/sync under ThreadSanitizer: %v\n%s", err, out)
	}
	// The deadlock check's stress (TestDeadlock's busy) under the
	// sanitizer, with a pause at every hand-off (-DDX_DL_INJECT): the
	// counts the check reads are read under their locks, so nothing is
	// reported, and the busy program is not taken for a deadlock. Its
	// own cache: its runtime is built with other flags.
	busy := buildFile(t, t.TempDir(), "deadlock.dx", []string{"DEOX_CFLAGS=-fsanitize=thread -g -DDX_DL_INJECT"}, "-backend="+backend)
	for _, workers := range []string{"2", "3"} {
		cmd := exec.Command(busy, "busy", "5")
		cmd.Env = append(os.Environ(), "DEOX_WORKERS="+workers)
		out, err := cmd.CombinedOutput()
		if err != nil || strings.Contains(string(out), "ThreadSanitizer") || strings.Contains(string(out), "deadlock") || !strings.Contains(string(out), "ok\n") {
			t.Errorf("the deadlock check's stress under ThreadSanitizer, %s workers: %v\n%s", workers, err, out)
		}
	}
}

// tsanCollectProgram: two tasks, each closing cycles by a dropped copy
// past its collector's threshold, collecting at the same time (#2017).
const tsanCollectProgram = `import "runtime"
import "task"

struct Node {
    next: Option[shared Node]
}

fn cycles(n: int) {
    for _ in 0..n {
        let a = shared Node{ next: None }
        a.next = Some(a.copy())
    }
    runtime.collect_cycles()
}

fn main() {
    let before = runtime.live_boxes()
    let g = task.group()
    for _ in 0..2 {
        g.start(fn() { cycles(300) })
    }
    g.wait()
    runtime.collect_cycles()
    println(f"live {runtime.live_boxes() - before}")
}
`

// tsanSuspendProgram: cmd/deox/testdata/cycledrop/dropsuspend.dx.
const tsanSuspendProgram = `// A member's drop that suspends its task, a sleep, while another task
// keeps closing cycles and collecting (#2017's fix): with two workers
// the first task resumes where it may, and the thread it left runs the
// other's collections. A collection's lists are the thread's only up to
// its members' drops, so no other collection on that thread finds them
// in use. Every cycle is taken in the end.
import "runtime"
import "task"
import "time"

struct Node {
    next: Option[shared Node]
}

struct Sleepy {
    name: string
    me: Option[shared Sleepy]
}

fn (s: own Sleepy) drop() => time.sleep(time.millisecond)

fn sleepers() {
    for i in 0..20 {
        let s = shared Sleepy{ name: f"sleepy {i}", me: None }
        s.me = Some(s.copy())
    }
    runtime.collect_cycles()
}

fn busy() {
    for _ in 0..3000 {
        let p = shared Node{ next: None }
        p.next = Some(p.copy())
    }
    runtime.collect_cycles()
}

fn main() {
    let before = runtime.live_boxes()
    let g = task.group()
    g.start(fn() { sleepers() })
    g.start(fn() { busy() })
    g.start(fn() { sleepers() })
    g.start(fn() { busy() })
    g.wait()
    runtime.collect_cycles()
    println(f"live {runtime.live_boxes() - before}")
}
`

const tsanCowProgram = `import "task"
import "time"

fn main() {
    let mut xs = [string][]
    for i in 0..64 { xs.push(f"s{i}") }
    let mut m = [int, string]{}
    for i in 0..64 { m.insert(i, f"v{i}") }
    let out = chan int(8)
    let g = task.group()
    for t in 0..32 {
        let mine = xs
        let table = m
        let to = out
        g.start(fn() {
            let mut a = mine
            let mut b = table
            if t % 2 == 0 {
                a.push("more")
                a[0] = "changed"
                b.insert(1000, "new")
                b[0] = "zero"
            }
            if t % 5 == 0 { time.sleep(time.millisecond) }
            to <- if a.len() > 64 && b.len() > 64 { 1 } else { 0 }
        })
        if t % 3 == 0 {
            xs[1] = f"main{t}"
            m[1] = "main"
        }
    }
    let mut total = 0
    for _ in 0..32 { total += <-out or 0 }
    println(f"{total} {xs.len()} {m.len()} {xs[0]}")
}
`

const tsanQuietProgram = `import "task"
import "time"

fn relay(from: chan int, to: chan int) {
    for v in from { to <- v + 1 }
    close(to)
}

fn worker(id: int, n: int, out: chan int) {
    let mut sum = 0
    for i in 0..n { sum += i * id }
    if id % 7 == 0 { time.sleep(time.millisecond) }
    out <- sum
}

fn main() {
    let first = chan int()
    let mut last = first
    let g = task.group()
    for _ in 0..20 {
        let next = chan int()
        let (from, to) = (last, next)
        g.start(fn() { relay(from, to) })
        last = next
    }
    let feed = first
    g.start(fn() {
        for i in 0..200 {
            feed <- i
            if i % 50 == 0 { time.sleep(time.millisecond) }
        }
        close(feed)
    })
    let mut relayed = 0
    for v in last { relayed += v }
    let tasks = 200
    let out = chan int(4)
    for i in 0..tasks {
        let to = out
        g.start(fn() { worker(i, 1000, to) })
    }
    let mut total = 0
    for _ in 0..tasks { total += <-out or 0 }
    println(f"{relayed} {total}")
}
`

const tsanDeadlineProgram = `import "context"
import "time"

fn main() {
    let mut fired = 0
    for i in 0..400 {
        let parent = context.with_timeout(context.background(), time.microseconds(i % 40))
        let c = context.with_timeout(parent, time.microseconds((i * 7) % 40))
        if i % 3 == 0 { time.sleep(time.microseconds(30)) }
        if c.is_done() { fired += 1 }
    }
    time.sleep(time.milliseconds(5))
    println(f"done {fired > 0}")
}
`

const tsanRacyProgram = `import "atomic"
import "ffi"
import "task"

extern "c" fn calloc(n: ffi.c_size_t, size: ffi.c_size_t) -> *mut i64
extern "c" fn usleep(us: ffi.c_uint) -> ffi.c_int

// The two tasks' writes must not be ordered by happens-before, which
// is what the sanitizer judges, not time (#2094). Under it every task
// switch is a synchronising fiber switch: a worker carries the clock
// of the task it ran last into the next one. So a task that goes
// through a sync point between its writes and the other task's (the
// return from a foreign call, a park) may acquire the other's writes,
// and the race is ordered away. Two gates rule that out:
// - The first, waited for in C, lets both tasks start on two threads:
//   the one that arrives first gives up nothing but its thread, whose
//   proc the monitor may give to another, where the second runs. The
//   first is not requeued when its call returns: it goes on without a
//   proc, on its own thread, until it parks (dx_proc_retake).
// - The second is spun on with relaxed loads only: no call, no park,
//   and the hosted runtime never preempts. A task marks it only after
//   every sync point it can pass (the first gate's wait included), and
//   from then until its writes are done it does nothing that
//   synchronises; the gates are relaxed, which orders nothing. So
//   neither task's writes can happen before the other's.
// The spin holds a proc, which the other task does not need: back
// from its call without one, it runs on its own thread. The control
// runs with DEOX_WORKERS=2 to be safe, not of need; with one worker it
// reports the race too. Both waits are bounded, and fail with a
// message rather than hang if a task never arrives.
fn bump(p: *mut i64, gate: *mut i64, gate2: *mut i64, done: chan ()) {
    unsafe {
        discard atomic.fetch_add(gate, 1, atomic.Order.Relaxed)
        let mut naps = 0
        while atomic.load(gate, atomic.Order.Relaxed) < 2 {
            naps += 1
            if naps > 50000 { panic("racy: the other task never reached the first gate (10 s)") }
            discard usleep(200 as ffi.c_uint)
        }
        discard atomic.fetch_add(gate2, 1, atomic.Order.Relaxed)
        let mut spins = 0
        while atomic.load(gate2, atomic.Order.Relaxed) < 2 {
            spins += 1
            if spins > 1000000000 { panic("racy: the other task never reached the second gate") }
        }
    }
    for _ in 0..1000 {
        unsafe { *p = *p + 1 }
    }
    done <- ()
}

fn cell() -> *mut i64 {
    unsafe { return calloc(1 as ffi.c_size_t, 8 as ffi.c_size_t) }
}

fn main() {
    let p = cell()
    let gate = cell()
    let gate2 = cell()
    let done = chan ()(2)
    let g = task.group()
    let (d1, d2) = (done, done)
    g.start(fn() { bump(p, gate, gate2, d1) })
    g.start(fn() { bump(p, gate, gate2, d2) })
    discard <-done
    discard <-done
    println("done")
}
`

const tsanHandoffProgram = `import "ffi"
import "task"

extern "c" fn usleep(us: ffi.c_uint) -> ffi.c_int

fn caller(n: int, done: chan int) {
    let mut calls = 0
    for _ in 0..n {
        unsafe { discard usleep(500 as ffi.c_uint) }
        calls += 1
    }
    done <- calls
}

fn main() {
    let done = chan int(16)
    let g = task.group()
    for _ in 0..16 {
        let d = done
        g.start(fn() { caller(300, d) })
    }
    let mut calls = 0
    for _ in 0..16 { calls += <-done or 0 }
    println(f"{calls}")
}
`

const tsanLockOrderProgram = `import "sync"

fn main() {
    let a = sync.mutex(0)
    let b = sync.mutex(0)
    a.lock(fn(x: mut int) { b.lock(fn(y: mut int) { y += 1 }) })
    b.lock(fn(y: mut int) { a.lock(fn(x: mut int) { x += 1 }) })
    println("done")
}
`
