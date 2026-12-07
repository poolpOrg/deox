package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// simProgram is fifty tasks over two unbuffered channels, a select
// and a mutex, each printing what it did: ten producers on each
// channel, twenty consumers that select between the two, ten counters
// under one lock. Every line is a decision of the scheduler's.
const simProgram = `import "sync"
import "task"

fn produce(id: int, out: chan int, wg: sync.WaitGroup) {
    for i in 0..3 {
        out <- id * 10 + i
    }
    wg.done()
}

fn consume(id: int, a: chan int, b: chan int, wg: sync.WaitGroup) {
    for _ in 0..3 {
        select {
            v = <-a => println(f"consumer {id} took {v or -1} from a")
            v = <-b => println(f"consumer {id} took {v or -1} from b")
        }
    }
    wg.done()
}

fn count(id: int, cell: sync.Mutex[int], wg: sync.WaitGroup) {
    for _ in 0..5 {
        cell.lock(fn(n) {
            n += 1
            println(f"counter {id} saw {n}")
        })
    }
    wg.done()
}

fn main() {
    let a = chan int()
    let b = chan int()
    let cell = sync.mutex(0)
    let wg = sync.wait_group()
    wg.add(50)
    with s = task.scope() {
        for id in 0..10 {
            s.start(fn() {
                produce(id, a, wg)
                return Ok
            })
        }
        for id in 10..20 {
            s.start(fn() {
                produce(id, b, wg)
                return Ok
            })
        }
        for id in 0..20 {
            s.start(fn() {
                consume(id, a, b, wg)
                return Ok
            })
        }
        for id in 0..10 {
            s.start(fn() {
                count(id, cell, wg)
                return Ok
            })
        }
        wg.wait()
        s.wait() or panic("a task failed")
    }
    println(f"total {cell.get(fn(n) => n)}")
}
`

// buildSim builds src with the runtime compiled for simulation
// (DEOX_CFLAGS=-DDX_SIM, docs/simulation.md step 1) and returns the
// binary.
func buildSim(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "prog")
	build := exec.Command(driver(t), "build", "-o", bin, "main.dx")
	build.Dir = dir
	build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-DDX_SIM")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build with -DDX_SIM: %v\n%s", err, out)
	}
	return bin
}

// TestSimRepeats runs simProgram under the simulated scheduler: the
// interleaving it prints is the same for one seed run twice, and
// differs between two seeds. Address-space randomisation is on for
// every run, and each run is a new process with its own layout, so
// two runs agreeing already shows that no address steers a decision;
// on Linux the third run is started with randomisation off as well,
// through setarch, where it is installed and allowed to (a container's
// seccomp profile may refuse it). macOS gives a process no
// supported way to start a child without it (the flag posix_spawn
// takes for that is private), so there the two runs with it on are
// what the test has.
func TestSimRepeats(t *testing.T) {
	bin := buildSim(t, simProgram)
	run := func(seed string, prefix ...string) string {
		t.Helper()
		cmd := exec.Command(bin)
		if len(prefix) > 0 {
			cmd = exec.Command(prefix[0], append(prefix[1:], bin)...)
		}
		cmd.Env = append(os.Environ(), "DEOX_SCHED="+seed)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("DEOX_SCHED=%s %s: %v\n%s", seed, strings.Join(prefix, " "), err, out)
		}
		return string(out)
	}
	seven := run("7")
	if n := strings.Count(seven, "\n"); n != 111 || !strings.HasSuffix(seven, "total 50\n") {
		t.Fatalf("seed 7: %d lines, want 111 ending in the total:\n%s", n, seven)
	}
	if again := run("7"); again != seven {
		t.Errorf("seed 7 run twice gave two interleavings:\n%s\n--- and ---\n%s", seven, again)
	}
	if runtime.GOOS == "linux" {
		if setarch, err := exec.LookPath("setarch"); err != nil {
			t.Logf("no setarch: the run with address-space randomisation off is not made")
		} else if out, err := exec.Command(setarch, "-R", "true").CombinedOutput(); err != nil {
			// A container's seccomp profile (Docker's default) refuses
			// the personality call setarch -R makes.
			t.Logf("setarch -R cannot run here (%v: %s): the run with address-space randomisation off is not made", err, strings.TrimSpace(string(out)))
		} else if off := run("7", setarch, "-R"); off != seven {
			t.Errorf("seed 7 with address-space randomisation off gave another interleaving:\n%s\n--- and ---\n%s", seven, off)
		}
	}
	if eight := run("8"); eight == seven {
		t.Errorf("seeds 7 and 8 gave the same interleaving:\n%s", seven)
	}
	// A zero is a seed, the one an unset variable means.
	zero := run("0")
	if unset := run(""); unset != zero {
		t.Errorf("DEOX_SCHED unset and DEOX_SCHED=0 differ:\n%s\n--- and ---\n%s", zero, unset)
	}
}

// simNetProgram is a server on a name and a client of it, over the
// simulated network with a latency of exactly 5 ms: the dial is a round
// trip, 10 ms, and a request and its answer another, so the times it
// prints are the virtual clock's and the same in every run. Then a dial
// out of the process, to an address and to a name.
const simNetProgram = `import "net"
import "runtime/sim"
import "task"
import "time"

fn serve(l: mut net.Listener) {
    let c = l.accept() or panic("accept")
    let msg = c.read(64) or panic("read")
    discard c.write("echo " + msg)
}

fn main() -> Result[(), Error] {
    sim.network().latency(5 * time.millisecond, 5 * time.millisecond)
    let l = net.listen("a:7000")?
    println(f"listening on {l.addr()}")
    let server = task.group()
    let mut listener = l
    server.start(fn() { serve(&listener) })
    let t0 = time.now()
    let c = net.dial("a:7000")?
    println(f"dialed after {time.since(t0).millis()} ms")
    c.write("hello")?
    let got = c.read(64)?
    println(f"{got} after {time.since(t0).millis()} ms")
    match net.dial("93.184.216.34:80") {
        Ok(_)  => panic("dialed out of the process")
        Err(e) => println(f"93.184.216.34:80: {e.message()}")
    }
    match net.dial("example.com:80") {
        Ok(_)  => panic("dialed a name nobody bound")
        Err(e) => println(f"example.com:80: {e.message()}")
    }
    return Ok
}
`

// TestSimNetwork holds the simulated network (docs/simulation.md,
// step 4) to its times and refusals: a listener on a name is found by
// it, a connection and a request each cost a round trip of the latency
// sim.Network.latency set, and nothing leaves the process, an address
// nobody listens on being refused and a name nobody bound not found.
func TestSimNetwork(t *testing.T) {
	bin := buildSim(t, simNetProgram)
	want := `listening on a:7000
dialed after 10 ms
echo hello after 20 ms
93.184.216.34:80: Connection refused
example.com:80: not found
`
	for _, seed := range []string{"1", "2"} {
		out, err := simRun(bin, seed)
		if err != nil || out != want {
			t.Errorf("DEOX_SCHED=%s: %v\n%s\nwant:\n%s", seed, err, out, want)
		}
	}
}

// simPartitionProgram is two hosts, a listening on every interface
// and b dialing it, with a latency of exactly 5 ms; a partition between
// them from 50 ms to 550 ms holds back what b writes at 110 ms.
const simPartitionProgram = `import "net"
import "runtime/sim"
import "task"
import "time"

fn serve(l: mut net.Listener, t0: int) {
    let c = l.accept() or panic("accept")
    loop {
        let msg = c.read(64) or break
        if msg.len() == 0 { break }
        println(f"a got {msg} at {(time.now() - t0) / 1000000} ms")
    }
}

fn client(t0: int, done: chan ()) {
    let c = net.dial("a:7000") or panic("dial")
    println(f"b dialed a at {(time.now() - t0) / 1000000} ms")
    discard c.write("one")
    time.sleep(100 * time.millisecond)
    discard c.write("two")
    time.sleep(1000 * time.millisecond)
    c.close()
    close(done)
}

fn main() {
    let nw = sim.network()
    nw.latency(5 * time.millisecond, 5 * time.millisecond)
    let t0 = time.now()
    // A task started in sim.host's function is a task of that host.
    let tasks = task.group()
    sim.host("a", fn() {
        let mut l = net.listen(":7000") or panic("listen")
        println(f"a listens on {l.addr()}")
        tasks.start(fn() { serve(&l, t0) })
    })
    let done = chan ()()
    sim.host("b", fn() {
        let d = done
        tasks.start(fn() { client(t0, d) })
    })
    time.sleep(50 * time.millisecond)
    nw.partition("a", "b")
    time.sleep(500 * time.millisecond)
    nw.heal()
    println(f"healed at {(time.now() - t0) / 1000000} ms")
    discard <-done
}
`

// TestSimPartition holds sim.host and sim.Network.partition
// (docs/simulation.md, step 5) to their times: a listener on every
// interface inside host a is bound on a, b's connection reaches it in a
// round trip, and what b writes while the two are partitioned arrives
// when they heal, under every seed.
func TestSimPartition(t *testing.T) {
	bin := buildSim(t, simPartitionProgram)
	want := `a listens on a:7000
b dialed a at 10 ms
a got one at 15 ms
healed at 550 ms
a got two at 550 ms
`
	for _, seed := range []string{"1", "2"} {
		out, err := simRun(bin, seed)
		if err != nil || out != want {
			t.Errorf("DEOX_SCHED=%s: %v\n%s\nwant:\n%s", seed, err, out, want)
		}
	}
}

// simFaultsProgram injects each of the network's faults at a rate of
// one, draws buggify a thousand times, and fails, so that the run lists
// the faults it injected.
const simFaultsProgram = `import "net"
import "os"
import "runtime/sim"
import "time"

fn main() -> Result[(), Error] {
    let nw = sim.network()
    let l = net.listen("127.0.0.1:0")?
    let c = net.dial(l.addr())?
    let srv = l.accept()?
    nw.faults(sim.NetFaults{ reset: 0.0, partial_read: 1.0, loss: 0.0 })
    c.write("abcdef")?
    time.sleep(10 * time.millisecond)
    let part = srv.read(64)?
    println(f"a partial read: {part.len() < 6 && part.len() > 0}")
    nw.faults(sim.NetFaults{ reset: 1.0, partial_read: 0.0, loss: 0.0 })
    c.write("lost")?
    time.sleep(10 * time.millisecond)
    discard srv.read(64)  // what the partial read left
    match srv.read(64) {
        Ok(s)  => println(f"read {s.len()} bytes after a reset")
        Err(e) => println(f"after a reset: {e.message()}")
    }
    match c.write("more") {
        Ok(_)  => println("wrote after a reset")
        Err(e) => println(f"and a write: {e.message()}")
    }
    let mut taken = 0
    for _ in 0..1000 {
        if sim.buggify() { taken += 1 }
    }
    println(f"buggify: {taken}")
    os.exit(1)
}
`

// TestSimFaults holds the network's faults and buggify
// (docs/simulation.md, step 5) to the seed: a partial read, a reset at
// both ends, and buggify's count are the same for one seed run twice;
// buggify is off under some seeds and on under others; and the run,
// which fails, ends with the faults it injected.
func TestSimFaults(t *testing.T) {
	bin := buildSim(t, simFaultsProgram)
	counts := map[bool]bool{}
	for _, seed := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		out, err := simRun(bin, seed)
		if err == nil {
			t.Fatalf("DEOX_SCHED=%s: the run did not fail:\n%s", seed, out)
		}
		for _, w := range []string{
			"a partial read: true\n",
			"after a reset: Connection reset by peer\nand a write: Connection reset by peer\n",
			"simulation: DEOX_SCHED=" + seed + ", ",
			"  fault at 0.0",
			": a read on 127.0.0.1:49152 returned ",
			": reset the connection between 127.0.0.1 and 127.0.0.1\n",
		} {
			if !strings.Contains(out, w) {
				t.Errorf("DEOX_SCHED=%s: the output lacks %q:\n%s", seed, w, out)
			}
		}
		if again, _ := simRun(bin, seed); again != out {
			t.Errorf("DEOX_SCHED=%s twice:\n%s\n--- and ---\n%s", seed, out, again)
		}
		counts[strings.Contains(out, "buggify: 0\n")] = true
	}
	if !counts[true] || !counts[false] {
		t.Errorf("buggify: want it off under some of the seeds 1 to 8 and on under others")
	}
}

// TestSimReplay holds DEOX_SCHED_TRACE and DEOX_SCHED_REPLAY
// (docs/simulation.md, step 7) to their meaning over simProgram: the
// decisions seed 7 traces, replayed under seed 8, give seed 7's
// interleaving; an empty file, or one whose decisions are all out of
// range, takes the first candidate everywhere, the same under any
// seed; and a replay traces what it decided.
func TestSimReplay(t *testing.T) {
	bin := buildSim(t, simProgram)
	dir := t.TempDir()
	run := func(seed string, env ...string) string {
		t.Helper()
		cmd := exec.Command(bin)
		cmd.Env = append(append(os.Environ(), "DEOX_SCHED="+seed), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("DEOX_SCHED=%s %v: %v\n%s", seed, env, err, out)
		}
		return string(out)
	}
	trace := filepath.Join(dir, "trace")
	seven := run("7", "DEOX_SCHED_TRACE="+trace)
	if got := run("8", "DEOX_SCHED_REPLAY="+trace); got != seven {
		t.Errorf("seed 7's decisions under seed 8 do not give seed 7's run:\n%s\n--- and ---\n%s", seven, got)
	}
	again := filepath.Join(dir, "again")
	run("8", "DEOX_SCHED_REPLAY="+trace, "DEOX_SCHED_TRACE="+again)
	a, _ := os.ReadFile(trace)
	b, _ := os.ReadFile(again)
	if strings.SplitN(string(a), "\n", 2)[1] != strings.SplitN(string(b), "\n", 2)[1] {
		t.Errorf("a replay traces other decisions than it replayed")
	}
	empty, wild := filepath.Join(dir, "empty"), filepath.Join(dir, "wild")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wild, []byte("s 99 2\nx 0 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	first := run("7", "DEOX_SCHED_REPLAY="+empty)
	for _, c := range []struct{ seed, file string }{{"8", empty}, {"7", wild}} {
		if got := run(c.seed, "DEOX_SCHED_REPLAY="+c.file); got != first {
			t.Errorf("DEOX_SCHED=%s replaying %s: not the first candidates' run:\n%s\n--- and ---\n%s", c.seed, filepath.Base(c.file), first, got)
		}
	}
	if first == seven {
		t.Errorf("the first candidates' run is seed 7's")
	}
}

// TestSimRefusesPipes holds the one wait that is still refused under
// simulation to its message: a descriptor that is not a socket, here
// the pipe of a child's output, has no poller to wait on.
func TestSimRefusesPipes(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("no sleep(1) to start")
	}
	bin := buildSim(t, `import "os/process"

fn main() -> Result[(), Error] {
    let mut args = [string][]
    args.push("5")
    let mut child = process.start("sleep", args)?
    let out = child.stdout()
    println(f"read {out.read(16)?}")
    return Ok
}
`)
	want := "panic: cannot wait on a descriptor under simulation: only sockets are simulated, and a pipe or a terminal is not one; run this test without -sched\n"
	out, err := simRun(bin, "12")
	if err == nil || !strings.HasPrefix(out, want) {
		t.Errorf("under simulation: %v\n%s\nwant it to begin:\n%s", err, out, want)
	}
	// A child process is foreign code (step 6).
	if child := "simulation: this run called foreign code (the child process sleep 1 time): "; !strings.Contains(out, child) {
		t.Errorf("under simulation the output lacks %q:\n%s", child, out)
	}
}

// TestSimStdNet runs std/net's and std/net/http's tests under the
// seeds 1 to 100 (docs/simulation.md, step 4): their listeners,
// connections, datagrams, stop channels and timeouts keep their meaning
// over sockets in memory, on the virtual clock.
func TestSimStdNet(t *testing.T) {
	if testing.Short() {
		t.Skip("a hundred seeds of two packages")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	t.Parallel()
	for _, pkg := range []string{"net", "net/http"} {
		t.Run(pkg, func(t *testing.T) {
			t.Parallel()
			// A test that hangs holds every seed for the minutes of its
			// own timeout: fail here first, with what passed so far.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, driver(t), "test", "-sched=seeds:100", filepath.Join(std, pkg))
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_SCHED_SAVE=0")
			cmd.WaitDelay = 10 * time.Second
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "ok: ") {
				t.Errorf("std/%s under -sched=seeds:100: %v\n%s", pkg, err, out)
			}
		})
	}
}

// simRun runs a binary built by buildSim under one seed and returns
// what it printed, both streams.
func simRun(bin, seed string) (string, error) {
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "DEOX_SCHED="+seed)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestSimClock holds the virtual clock (docs/simulation.md, step 2):
// an hour of time.tick, 3600 ticks of a second, is an hour on the
// clock that starts at 2025-01-01T00:00:00Z, the same in every run,
// and it costs the computation of 3600 ticks, not an hour. The bound
// is on the processor time of the child, a second where the run takes
// a few milliseconds: a clock that slept for real would spend nothing
// there and fail on the virtual hour instead, and one that spun would
// spend the hour.
func TestSimClock(t *testing.T) {
	bin := buildSim(t, `import "time"

fn main() {
    let start = time.now()
    let wall = time.unix()
    let t = time.tick(1 * time.second)
    for _ in 0..3600 { let _ = <-t.c }
    t.stop()
    println(f"{(time.now() - start) / 1000000000} s from {wall}, now {time.unix()}")
}
`)
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "DEOX_SCHED=5")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("an hour of ticks: %v\n%s", err, out)
	}
	if want := "3600 s from 1735689600, now 1735693200\n"; string(out) != want {
		t.Errorf("an hour of ticks printed %q, want %q", out, want)
	}
	if cpu := cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime(); cpu > time.Second {
		t.Errorf("an hour of virtual ticks took %v of processor time", cpu)
	}
}

// TestSimReports holds the simulator's two reports to their messages:
// a run in which every task waits and none sleeps is a deadlock, and
// ends with every task and what it waits on, then the panic with the
// seed; a task that reads the clock in a loop without parking, which
// would spin for ever on a clock that moves only when every task
// waits, panics with the instruction. runtime.dump_tasks lists the
// tasks too, from the scheduler, and the program goes on.
func TestSimReports(t *testing.T) {
	cases := []struct {
		name, src string
		fails     bool
		want      []string
	}{
		{"deadlock", `import "task"

fn wait_on(c: chan int) {
    println(f"{<-c or -1}")
}

fn main() {
    let c = chan int()
    let g = task.group()
    let w = c
    g.start(fn() { wait_on(w) })
    println(f"{<-c or -1}")
}
`, true, []string{
			"task dump: 2 tasks, 1 worker\n",
			"\ntask 1 (main) [chan receive on 0x",
			"]:\n  at main.main\n",
			"\ntask 2 [chan receive on 0x",
			"panic: every task is waiting, and nothing can wake one: a deadlock (DEOX_SCHED=12)\n",
		}},
		{"clock loop", `import "time"

fn main() {
    let start = time.now()
    while time.now() - start < 1000000 { }
    println("a millisecond passed")
}
`, true, []string{
			"panic: this task reads the clock 10000 times without parking; under simulation time moves only when every task waits: sleep, or wait on a channel or a timer (DEOX_SCHED=12)\n",
		}},
		// A loop that sleeps parks, and its reads start counting again.
		{"clock loop that sleeps", `import "time"

fn main() {
    let start = time.now()
    let mut n = 0
    while time.now() - start < 3600000000000 {
        for _ in 0..100 { n += (time.now() - start) % 2 }
        time.sleep(1 * time.second)
    }
    println(f"an hour passed, {n}")
}
`, false, []string{"an hour passed, 0\n"}},
		{"dump_tasks", `import "runtime"
import "task"
import "time"

fn napper() {
    time.sleep(10 * time.second)
    println("woke")
}

fn main() {
    let g = task.group()
    g.start(fn() { napper() })
    time.sleep(1 * time.millisecond)
    runtime.dump_tasks()
    println("after the dump")
}
`, false, []string{
			// Which frames of the sleeper are left depends on the C
			// compiler: time.sleep ends in a call, which gcc makes a
			// jump, and clang may inline napper into its closure; napper
			// prints after its sleep, so that one frame at least is left.
			"task dump: 2 tasks, 1 worker\n\ntask 1 (main) [runnable]:\n  at main.main\n\ntask 2 [sleep]:\n  at ",
			"after the dump\n",
		}},
		{"host", `import "runtime/sim"

fn main() {
    sim.host("a:7000", fn() { println("ran") })
}
`, true, []string{
			"panic: sim.host: \"a:7000\" is not a host; give a name (\"a\") or an IPv4 address (\"10.0.0.1\")\n",
			"simulation: DEOX_SCHED=12, 1 switch, 0 faults, 0.000 s virtual\n",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bin := buildSim(t, c.src)
			out, err := simRun(bin, "12")
			if (err != nil) != c.fails {
				t.Errorf("under simulation: %v\n%s", err, out)
			}
			at := 0
			for _, w := range c.want {
				i := strings.Index(out[at:], w)
				if i < 0 {
					t.Errorf("under simulation the output lacks, in order:\n%s\nit is:\n%s", w, out)
					return
				}
				at += i + len(w)
			}
		})
	}
}

// TestSimSqlite is docs/simulation.md's test of step 6:
// std/database/sqlite's tests under the simulator report the C
// functions they call, and under -sched=strict the first call fails
// each. Two of them do not pass under the simulator at all, which is
// what the report warns of: sqlite's busy timeout sleeps on the real
// clock, and a progress handler that reads the clock in a loop never
// lets the virtual one move.
func TestSimSqlite(t *testing.T) {
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	run := func(sched string) string {
		t.Helper()
		cmd := exec.Command(driver(t), "test", "-sched="+sched, filepath.Join(std, "database/sqlite"))
		// Its failures are shrunk, and kept nowhere: not in std.
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_SCHED_SAVE=0")
		out, _ := cmd.CombinedOutput()
		if !strings.Contains(string(out), "the_library_is_there") {
			t.Skipf("std/database/sqlite does not build here:\n%s", out)
		}
		return string(out)
	}
	out := run("seed:1")
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`(?m)^ok   every_type_both_ways \(seed 1, [^)]*\)\n     simulation: this run called foreign code \(sqlite3_open_v2 1 time, .*\): the schedule of its tasks repeats, what the C code did need not$`),
		regexp.MustCompile(`(?m)^ok   the_library_is_there \(seed 1, [^)]*\)\n     simulation: this run called foreign code \(sqlite3_libversion [0-9]+ times?\): `),
	} {
		if !re.MatchString(out) {
			t.Errorf("under -sched=seed:1 the output lacks %s:\n%s", re, out)
		}
	}
	out = run("strict")
	for _, w := range []string{
		"FAIL the_library_is_there (seed 1, ",
		"     panic: this test called foreign code, sqlite3_libversion, under -sched=strict: ",
		"FAIL every_type_both_ways (seed 1, ",
		"     panic: this test called foreign code, sqlite3_open_v2, under -sched=strict: ",
		"     rerun: deox test -sched=seed:1,strict ",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("under -sched=strict the output lacks %q:\n%s", w, out)
		}
	}
}

// TestSimStdTime runs std/time's and std/context's tests under the
// simulator, on the virtual clock, under three seeds: the timers, the
// tickers, sleep_or and the deadlines of contexts are tasks that sleep,
// and keep their meaning when time moves only as every task waits.
func TestSimStdTime(t *testing.T) {
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	t.Parallel()
	for _, pkg := range []string{"time", "context"} {
		for _, seed := range []string{"1", "2", "3"} {
			t.Run(pkg+"/"+seed, func(t *testing.T) {
				t.Parallel()
				cmd := exec.Command(driver(t), "test", filepath.Join(std, pkg))
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-DDX_SIM", "DEOX_SCHED="+seed)
				out, err := cmd.CombinedOutput()
				if err != nil || !strings.Contains(string(out), "ok: ") {
					t.Errorf("std/%s under DEOX_SCHED=%s: %v\n%s", pkg, seed, err, out)
				}
			})
		}
	}
}

// TestSimRandomness holds a simulated run's randomness to its seed
// (docs/simulation.md, step 3): the keys of the tables' hashes, which
// decide the order a Map is walked in, random.entropy and rand.bytes
// are the same for one seed run twice, whatever DEOX_HASH_SEED says,
// and differ between two seeds.
func TestSimRandomness(t *testing.T) {
	bin := buildSim(t, `import "crypto/rand"
import "math/random"

fn main() {
    let mut m = [string, int]{}
    for i in 0..16 { m.insert(f"k{i}", i) }
    let mut order = ""
    for (k, _) in m { order = order + k + " " }
    println(order)
    println(f"{random.entropy()}")
    let b = rand.bytes(16)
    let mut bytes = ""
    for i in 0..b.len() { bytes = bytes + f"{b[i]} " }
    println(bytes)
}
`)
	run := func(seed string, env ...string) []string {
		t.Helper()
		cmd := exec.Command(bin)
		cmd.Env = append(append(os.Environ(), env...), "DEOX_SCHED="+seed)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("DEOX_SCHED=%s: %v\n%s", seed, err, out)
		}
		return strings.Split(strings.TrimSpace(string(out)), "\n")
	}
	three := run("3")
	if len(three) != 3 {
		t.Fatalf("seed 3 printed %q, want three lines", three)
	}
	for _, env := range [][]string{nil, {"DEOX_HASH_SEED=1"}, {"DEOX_HASH_SEED=2"}} {
		if again := run("3", env...); strings.Join(again, "\n") != strings.Join(three, "\n") {
			t.Errorf("seed 3 with %v gave\n%s\nthen\n%s", env, strings.Join(three, "\n"), strings.Join(again, "\n"))
		}
	}
	four := run("4")
	for i, what := range []string{"the order of the map", "random.entropy", "rand.bytes"} {
		if four[i] == three[i] {
			t.Errorf("seeds 3 and 4 gave the same %s: %s", what, three[i])
		}
	}
}

// simQuicProgram is std/net/quic's echo between two hosts under the
// simulator: a latency of 2 to 20 ms, 5 % of the datagrams lost, and a
// partition of two seconds from 150 ms. The times it prints are the
// virtual clock's.
const simQuicProgram = `import "crypto/pkey"
import "crypto/x509"
import "io"
import "net/quic"
import "runtime/sim"
import "task"
import "time"

fn alpn() -> List[string] {
    let mut l = [string][]
    l.push("sim")
    return l
}

fn echo(st: mut quic.Stream) {
    let data = io.read_all(&st) or return
    discard st.write(data)
    st.close_write()
}

fn serve_conn(c: mut quic.Conn) {
    let streams = task.group()
    loop {
        let mut s = c.accept_stream() or return
        streams.start(fn() { echo(&s) })
    }
}

fn server(leaf: string, key: string, ready: chan string) {
    let mut chain = [x509.Certificate][]
    chain.push(x509.parse(leaf) or panic("the certificate"))
    let k = pkey.private_from_der(key) or panic("the key")
    let cfg = quic.ServerConfig{ chain: chain, key: k, alpn: alpn(), params: quic.params(), ticket_keys: [string][], early_data: false }
    let l = quic.listen("0.0.0.0:4433", cfg) or panic("listen")
    ready <- l.addr()
    let conns = task.group()
    loop {
        let mut c = l.accept() or return
        conns.start(fn() { serve_conn(&c) })
    }
}

fn client(addr: string, root: string, t0: int, done: chan ()) {
    let mut roots = x509.pool()
    roots.add(x509.parse(root) or panic("the root"))
    let mut cfg = quic.config(alpn())
    cfg.name = "server.test"
    cfg.roots = roots
    cfg.verify_at = time.unix()
    let c = quic.dial(addr, cfg) or panic("dial")
    println(f"connected after {(time.now() - t0) / 1000} us")
    for k in 0..6 {
        let mut s = c.open_stream() or panic("a stream")
        let mut sb = ""
        for i in 0..(10000 + 3000 * k) { sb.push_byte(u8.truncate(i * 7 + k)) }
        let msg = sb
        s.write(msg) or panic("write")
        s.close_write()
        let back = io.read_all(&s) or panic("read")
        assert(back == msg, "echoed whole")
        println(f"stream {k}: {back.len()} bytes back after {(time.now() - t0) / 1000} us")
    }
    c.close(0, "done")
    close(done)
}

fn main() {
    let nw = sim.network()
    nw.latency(2 * time.millisecond, 20 * time.millisecond)
    nw.faults(sim.NetFaults{ reset: 0.0, partial_read: 0.0, loss: 0.05 })
    let root_key = x509.ed25519_key("\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f\x20") or panic("a key")
    let root = x509.self_signed(x509.ca_template("Sim Root", 30), root_key) or panic("the root")
    let leaf_key = x509.ed25519_key("\x21\x22\x23\x24\x25\x26\x27\x28\x29\x2a\x2b\x2c\x2d\x2e\x2f\x30\x31\x32\x33\x34\x35\x36\x37\x38\x39\x3a\x3b\x3c\x3d\x3e\x3f\x40") or panic("a key")
    let leaf = x509.sign(x509.server_template("server.test", 30), leaf_key.public_key() or panic("public"), root, root_key) or panic("the leaf")
    let key_der = leaf_key.private_der() or panic("der")
    let leaf_der = leaf.der()
    let root_der = root.der()
    let ready = chan string(1)
    // A task started in sim.host's function is a task of that host.
    let tasks = task.group()
    sim.host("server", fn() {
        let (leaf, key, r) = (leaf_der, key_der, ready)
        tasks.start(fn() { server(leaf, key, r) })
    })
    let addr = (<-ready) or panic("no address")
    let done = chan ()(1)
    let t0 = time.now()
    sim.host("client", fn() {
        let (a, root, d) = (addr, root_der, done)
        tasks.start(fn() { client(a, root, t0, d) })
    })
    time.sleep(150 * time.millisecond)
    nw.partition("client", "server")
    time.sleep(2 * time.second)
    nw.heal()
    discard <-done
    println("done")
}
`

// TestSimQuic runs std/net/quic under the simulator with loss, latency
// and a partition healed (docs/quic.md, step 7): every stream comes
// back whole, a seed run twice prints the same virtual times, and two
// seeds print different ones.
func TestSimQuic(t *testing.T) {
	if testing.Short() {
		t.Skip("skipped with -short: QUIC under the simulator")
	}
	bin := buildSim(t, simQuicProgram)
	outs := map[string]string{}
	for _, seed := range []string{"1", "2", "3"} {
		out, err := simRun(bin, seed)
		if err != nil || strings.Count(out, " bytes back after ") != 6 || !strings.Contains(out, "\ndone\n") {
			t.Fatalf("DEOX_SCHED=%s: %v\n%s", seed, err, out)
		}
		again, err := simRun(bin, seed)
		if err != nil || again != out {
			t.Errorf("DEOX_SCHED=%s run twice gave two runs:\n%s\n--- and ---\n%s", seed, out, again)
		}
		outs[seed] = out
	}
	if outs["1"] == outs["2"] && outs["2"] == outs["3"] {
		t.Errorf("three seeds gave the same run:\n%s", outs["1"])
	}
}
