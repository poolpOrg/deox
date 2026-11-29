package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// runBlocking runs testdata/blocking.dx in a mode with the environment
// given, and returns what it printed.
func runBlocking(t *testing.T, bin string, env []string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v %v: %v\n%s", env, args, err, out)
	}
	return string(out)
}

// TestBlockingCallGivesUpItsWorker: a task that stays in a foreign
// call, or in a system call of the runtime's own, keeps its thread and
// not its worker: the queues go to another thread while there is work
// for them (SPEC §6.2). Before, the task due in 50 ms woke when the
// second-long call returned, twenty calls of 100 ms on two workers took
// a second, and a ticker beside a sort in C or a loop of fsync never
// ticked on one worker.
func TestBlockingCallGivesUpItsWorker(t *testing.T) {
	bin := buildFile(t, t.TempDir(), "blocking.dx", nil)
	for _, workers := range []string{"1", "4"} {
		out := runBlocking(t, bin, []string{"DEOX_WORKERS=" + workers}, "timer")
		var woke, returned int
		if _, err := fmt.Sscanf(out, "woke after %d ms, call returned after %d ms", &woke, &returned); err != nil {
			t.Fatalf("timer: output %q: %v", out, err)
		}
		if woke < 50 || woke > 500 || returned < 1000 {
			t.Errorf("workers %s: the task due in 50 ms woke after %d ms, beside a call of %d ms", workers, woke, returned)
		}
	}

	out := runBlocking(t, bin, []string{"DEOX_WORKERS=2"}, "many", "20")
	var n, took, threads int
	if _, err := fmt.Sscanf(out, "%d calls took %d ms on %d threads", &n, &took, &threads); err != nil {
		t.Fatalf("many: output %q: %v", out, err)
	}
	if took < 100 || took > 600 {
		t.Errorf("20 calls of 100 ms on 2 workers took %d ms: about 100 when each has a thread, 1000 when they queue", took)
	}

	// The limit on threads holds, and at it the calls queue as before:
	// 8 threads, 50 calls of 100 ms, seven rounds. The process's first
	// thread, which is not a worker, the poller and the timer are the
	// three threads more.
	out = runBlocking(t, bin, []string{"DEOX_WORKERS=2", "DEOX_MAX_THREADS=8"}, "many", "50")
	if _, err := fmt.Sscanf(out, "%d calls took %d ms on %d threads", &n, &took, &threads); err != nil {
		t.Fatalf("many: output %q: %v", out, err)
	}
	if runtime.GOOS == "linux" && (threads < 4 || threads > 11) {
		t.Errorf("%d threads with DEOX_MAX_THREADS=8, want 11 at most", threads)
	}
	if took < 650 || took > 5000 {
		t.Errorf("50 calls of 100 ms on 8 threads took %d ms, want about 700", took)
	}

	start := time.Now()
	out = runBlocking(t, bin, []string{"DEOX_WORKERS=1"}, "exit")
	if out != "main returns\n" || time.Since(start) > 10*time.Second {
		t.Errorf("main returning beside a task asleep in C: %q after %s", out, time.Since(start))
	}

	out = runBlocking(t, bin, []string{"DEOX_WORKERS=1"}, "callback")
	var sorted bool
	var started, ran, ticks, late int
	if _, err := fmt.Sscanf(out, "sorted %t, %d tasks started and %d ran, %d ticks, the latest %d ms late", &sorted, &started, &ran, &ticks, &late); err != nil {
		t.Fatalf("callback: output %q: %v", out, err)
	}
	if !sorted || started == 0 || ran == 0 || ticks < 20 {
		t.Errorf("a sort in C calling back, on one worker: %s", out)
	}

	out = runBlocking(t, bin, []string{"DEOX_WORKERS=1"}, "fsync")
	var syncs int
	if _, err := fmt.Sscanf(out, "%d syncs in 300 ms, %d ticks, the latest %d ms late", &syncs, &ticks, &late); err != nil {
		t.Fatalf("fsync: output %q: %v", out, err)
	}
	if syncs < 1 || ticks < 20 {
		t.Errorf("a ticker of 2 ms beside a loop of fsync, on one worker: %s", out)
	}
}

// TestReadiedTaskRuns: a task that wakes another and then computes
// without parking does not keep the woken task waiting when another
// worker has nothing to do. The woken task sits in the waking worker's
// next slot (SPEC §6.1), and an idle worker takes it from there once it
// has waited a moment. In testdata/handoff.dx each waking task computes
// for 300 ms; the woken one reports how late it ran.
func TestReadiedTaskRuns(t *testing.T) {
	bin := buildFile(t, t.TempDir(), "handoff.dx", nil)
	for _, workers := range []string{"2", "3", "8"} {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		cmd := exec.CommandContext(ctx, bin)
		cmd.Env = append(os.Environ(), "DEOX_WORKERS="+workers)
		out, err := cmd.Output()
		cancel()
		if err != nil {
			t.Fatalf("workers %s: %v\n%s", workers, err, out)
		}
		var send, spawn, wg int
		if _, err := fmt.Sscanf(string(out), "send %d spawn %d wait_group %d", &send, &spawn, &wg); err != nil {
			t.Fatalf("workers %s: output %q: %v", workers, out, err)
		}
		// Far from the 300 ms of a task that waited for the other to
		// park, and loose enough for a machine that is busy.
		for name, late := range map[string]int{"a channel send": send, "a spawn": spawn, "a WaitGroup": wg} {
			if late > 250 {
				t.Errorf("workers %s: the task woken by %s ran %d ms late", workers, name, late)
			}
		}
	}
}

// TestHandoffStress: a million values pass down chains of tasks that
// compute after every send, at several worker counts. A wake-up lost by
// the scheduler leaves a chain parked and the program hanging.
func TestHandoffStress(t *testing.T) {
	bin := buildFile(t, t.TempDir(), "handoff.dx", nil)
	for _, workers := range []string{"1", "2", "3", "8"} {
		for round := 0; round < 3; round++ {
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			cmd := exec.CommandContext(ctx, bin, "stress")
			cmd.Env = append(os.Environ(), "DEOX_WORKERS="+workers)
			out, err := cmd.Output()
			cancel()
			if err != nil {
				t.Fatalf("workers %s: %v (a hang is a lost wake-up)\n%s", workers, err, out)
			}
			if got, want := strings.TrimSpace(string(out)), "sum 62499500000"; got != want {
				t.Errorf("workers %s: got %q, want %q", workers, got, want)
			}
		}
	}
}

// TestTimeoutsLeaveNothing: a timeout that is called off frees what it
// held at once. A context with a deadline had a task asleep behind it
// until the deadline whatever became of the context, on a list of
// timers that was searched from its head: twenty thousand requests
// with a timeout of an hour took 24 s and left 89 MB of parked tasks.
// The sleep now ends when the context is done (time.sleep_or), and the
// timers are a heap.
func TestTimeoutsLeaveNothing(t *testing.T) {
	bin := buildFile(t, t.TempDir(), "timeouts.dx", nil)
	for _, mode := range [][]string{{"20000"}, {"20000", "timer"}} {
		out := runBlocking(t, bin, nil, mode...)
		var n, took, resident int
		if _, err := fmt.Sscanf(out, "%d timeouts in %d ms, %d MB resident", &n, &took, &resident); err != nil {
			t.Fatalf("%v: output %q: %v", mode, out, err)
		}
		if took > 10000 {
			t.Errorf("%v: %d timeouts took %d ms", mode, n, took)
		}
		if runtime.GOOS == "linux" && resident > 40 {
			t.Errorf("%v: %d MB resident after %d timeouts that were called off", mode, resident, n)
		}
	}
}
