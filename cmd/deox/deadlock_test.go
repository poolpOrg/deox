package main

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const deadlockReport = "panic: every task is waiting, and nothing can wake one: a deadlock"

// TestDeadlock: the native runtime would report a deadlock as the wasm
// scheduler and the simulator do (switched off for now, below), every task waiting on another and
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
			// Deadlocks: for now, no report. The native report is
			// switched off (deox.c, DX_DL_REPORT) until its check is
			// proved against a worker's last look: a worker that counted
			// itself idle may still hold a task the timer thread queued
			// for it, and the check ended a correct program on Android.
			// #1229's follow-up turns it back on, and with it the checks
			// of the report and the task dump these modes had.
			runFor := func(bin string, d time.Duration, args ...string) string {
				cmd := exec.Command(bin, args...)
				done := time.AfterFunc(d, func() { cmd.Process.Kill() })
				defer done.Stop()
				out, _ := cmd.CombinedOutput()
				return string(out)
			}
			for _, mode := range []string{"send", "pair", "wg", "mutex", "late"} {
				// Well past the check's delay (DX_DL_DELAY_NS, 20 ms).
				if out := runFor(bin, 2*time.Second, mode); strings.Contains(out, deadlockReport) {
					t.Errorf("%s: reported while the report is off:\n%s", mode, out)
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
