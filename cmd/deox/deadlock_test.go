package main

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const deadlockReport = "panic: every task is waiting, and nothing can wake one: a deadlock"

// TestDeadlock: the native runtime reports a deadlock as the wasm
// scheduler and the simulator do, every task waiting on another and
// nothing outside the tasks to wake one (testdata/deadlock.dx), and
// stays silent while anything could still wake a task: a timer, a
// scope's deadline, a descriptor (a child's pipe or exit, stdin, a
// socket, the signal pipe), a task in a C call, or a thread of C's own
// that may call back (testdata/deadlock_cthread.dx). Under both
// backends.
func TestDeadlock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("signals, sh and sleep are POSIX's")
	}
	t.Parallel()
	backends := []string{"-backend=c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "-backend=llvm")
	}
	cache := sharedCache(t)
	for _, backend := range backends {
		t.Run(strings.TrimPrefix(backend, "-backend="), func(t *testing.T) {
			bin := buildFile(t, cache, "deadlock.dx", nil, backend)
			cbin := buildFile(t, cache, "deadlock_cthread.dx", nil, backend)
			run := func(bin string, args ...string) (string, error) {
				cmd := exec.Command(bin, args...)
				done := time.AfterFunc(20*time.Second, func() { cmd.Process.Kill() })
				defer done.Stop()
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			// Deadlocks: a panic, in well under the time out.
			for _, mode := range []string{"send", "pair", "wg", "mutex", "late"} {
				out, err := run(bin, mode)
				if err == nil || !strings.Contains(out, deadlockReport) {
					t.Errorf("%s: not reported: %v\n%s", mode, err, out)
				}
				// The task dump before it says where the tasks are; no
				// backtrace after it, which would be the timer thread's.
				if i := strings.Index(out, deadlockReport); i >= 0 && strings.Contains(out[i:], "  at ") {
					t.Errorf("%s: a backtrace after the report:\n%s", mode, out)
				}
				if !strings.Contains(out, "task dump:") {
					t.Errorf("%s: no task dump before the report:\n%s", mode, out)
				}
				if mode == "late" && !strings.Contains(out, "the third task ends\n") {
					t.Errorf("late: reported before the task that was still running ended:\n%s", out)
				}
			}
			// A correct program whose workers hand tasks on all the time,
			// built with a pause at every hand-off (deox.c, DX_HANDOFF,
			// -DDX_DL_INJECT) and run on two workers: never reported. A
			// task in a worker's hand during its last look for work is
			// in no queue, and a check that took that worker for idle
			// ended std/sync's test on Android. The deadlocks above are
			// still reported with the pauses. Its own cache: its runtime
			// is built with other flags.
			ibin := buildFile(t, t.TempDir(), "deadlock.dx", []string{"DEOX_CFLAGS=-DDX_DL_INJECT"}, backend)
			runEnv := func(bin string, env []string, args ...string) (string, error) {
				cmd := exec.Command(bin, args...)
				cmd.Env = append(os.Environ(), env...)
				done := time.AfterFunc(60*time.Second, func() { cmd.Process.Kill() })
				defer done.Stop()
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			for _, workers := range []string{"2", "3"} {
				out, err := runEnv(ibin, []string{"DEOX_WORKERS=" + workers}, "busy", "30")
				if err != nil || strings.Contains(out, "deadlock") || !strings.Contains(out, "ok\n") {
					t.Errorf("busy, %s workers, pauses at the hand-offs: %v\n%s", workers, err, out)
				}
			}
			// A wait for a signal asked for (os.notify), with the pauses:
			// silent, as without them.
			{
				// Well past the check's delay (DX_DL_DELAY_NS, 20 ms), then
				// killed: it waits for ever.
				cmd := exec.Command(ibin, "sigstuck")
				cmd.Env = append(os.Environ(), "DEOX_WORKERS=2")
				done := time.AfterFunc(2*time.Second, func() { cmd.Process.Kill() })
				out, _ := cmd.CombinedOutput()
				done.Stop()
				if strings.Contains(string(out), "deadlock") {
					t.Errorf("sigstuck, pauses at the hand-offs: reported:\n%s", out)
				}
			}
			for _, mode := range []string{"send", "pair", "wg", "mutex", "late"} {
				if out, err := runEnv(ibin, []string{"DEOX_WORKERS=2"}, mode); err == nil || !strings.Contains(out, deadlockReport) {
					t.Errorf("%s, pauses at the hand-offs: not reported: %v\n%s", mode, err, out)
				}
			}
			// What something outside the tasks ends: no report.
			for _, mode := range []string{"timer", "after", "deadline", "child", "childwait", "foreign"} {
				out, err := run(bin, mode)
				if err != nil || strings.Contains(out, "deadlock") || !strings.Contains(out, "ok\n") {
					t.Errorf("%s: %v\n%s", mode, err, out)
				}
			}
			if out, err := run(cbin, "later"); err != nil || !strings.Contains(out, "ok\n") {
				t.Errorf("a C thread's callback: %v\n%s", err, out)
			}
			// What waits on something outside the tasks for as long as
			// it lasts: silent, then ended by it, or killed.
			silent := func(name string, cmd *exec.Cmd, act func()) string {
				t.Helper()
				// A buffer each: exec copies the two streams in two
				// goroutines, and one buffer shared would be raced on.
				var out, errs bytes.Buffer
				pr, pw := io.Pipe()
				cmd.Stdout = io.MultiWriter(&out, pw)
				cmd.Stderr = &errs
				if err := cmd.Start(); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				ready := make(chan bool, 1)
				go func() {
					sc := bufio.NewScanner(pr)
					for sc.Scan() {
						if sc.Text() == "ready" {
							ready <- true
						}
					}
				}()
				exited := make(chan error, 1)
				go func() { exited <- cmd.Wait(); pw.Close() }()
				select {
				case <-ready:
				case err := <-exited:
					t.Fatalf("%s: ended before it was ready: %v\n%s%s", name, err, out.String(), errs.String())
				case <-time.After(20 * time.Second):
					cmd.Process.Kill()
					t.Fatalf("%s: never ready\n%s%s", name, out.String(), errs.String())
				}
				// Well past the check's delay, and past a report.
				select {
				case err := <-exited:
					t.Fatalf("%s: ended while it was to wait: %v\n%s%s", name, err, out.String(), errs.String())
				case <-time.After(1500 * time.Millisecond):
				}
				if act == nil {
					cmd.Process.Kill()
					<-exited
					return out.String() + errs.String()
				}
				act()
				select {
				case <-exited:
				case <-time.After(20 * time.Second):
					cmd.Process.Kill()
					t.Errorf("%s: did not end once woken", name)
				}
				return out.String() + errs.String()
			}
			if out := silent("stuck with a C thread possible", exec.Command(cbin, "stuck"), nil); strings.Contains(out, "deadlock") {
				t.Errorf("a program that gave C a way in reported a deadlock:\n%s", out)
			}
			if out := silent("stuck with a signal asked for", exec.Command(bin, "sigstuck"), nil); strings.Contains(out, "deadlock") {
				t.Errorf("a program that asked for a signal reported a deadlock:\n%s", out)
			}
			// A signal that finishes a WaitGroup through a task.
			sig := exec.Command(bin, "signal")
			if out := silent("signal", sig, func() { sig.Process.Signal(syscall.SIGUSR1) }); strings.Contains(out, "deadlock") || !strings.Contains(out, "ok\n") {
				t.Errorf("a wait that a signal ends:\n%s", out)
			}
			// stdin, written to late.
			in := exec.Command(bin, "stdin")
			w, err := in.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			if out := silent("stdin", in, func() { io.WriteString(w, "x\n"); w.Close() }); strings.Contains(out, "deadlock") || !strings.Contains(out, "ok\n") {
				t.Errorf("a read of stdin:\n%s", out)
			}
			// A socket whose peer is alive and never writes: silent for
			// as long as it lasts.
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			go func() {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					defer c.Close()
				}
			}()
			if out := silent("socket", exec.Command(bin, "socket", l.Addr().String()), nil); strings.Contains(out, "deadlock") {
				t.Errorf("a read on a live socket was reported:\n%s", out)
			}
		})
	}
}
