package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// allocBuild builds src with DEOX_CFLAGS set to cflags for that build
// alone: the test runtime's refusal (-DDX_TEST_ALLOC_FAIL), which no
// build the driver makes defines (TestAllocKnobIsTests).
func allocBuild(t *testing.T, cache, dir, cflags string, args ...string) {
	t.Helper()
	cmd := exec.Command(driver(t), append([]string{"build"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_CFLAGS="+cflags)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("deox build %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// allocRun runs bin with its allocation numbered n and every later one
// refused (a test build makes no core: deox.c, dx_test_alloc_refused): its output, and whether it ended by
// SIGABRT, as a panic does, or exited, and with what status.
func allocRun(t *testing.T, bin string, n int, env ...string) (out string, aborted bool, code int) {
	t.Helper()
	// A run that waits for ever, a task parked on what a refusal
	// left, is killed, and reads as neither an end nor an abort.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(append(os.Environ(), fmt.Sprintf("DEOX_TEST_ALLOC_FAIL=%d", n)), env...)
	var b bytes.Buffer
	cmd.Stdout, cmd.Stderr = &b, &b
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return b.String(), ws.Signal() == syscall.SIGABRT, -1
		}
		return b.String(), false, ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return b.String(), false, 0
}

// TestAllocFailure refuses each allocation of a program in turn, and
// every one after it, under both backends (#1594): a box, a list, a
// string, a Mutex's cell, a Frozen's and an atomic
// (testdata/allocfail/hosted.dx), a group of tasks with channels and
// a select (tasks.dx), ffi.Handle's table growing (handles.dx), and a
// group's launches (spawn.dx), whose refusals, a task's stack among
// them, must give the group's count back (#2100), and the copy a panic
// under a Mutex's lock keeps of its message (poison.dx, #2105). Every run either ends
// as the program does, or panics "out of memory", or for a stack
// "cannot allocate a task stack", and aborts: none writes through the
// NULL a refused allocation gives,
// and the panic itself, with every allocation refused, allocates
// nothing it needs. secret.dx, under ASan, fails while a secret is
// live: its function's onexit, which the panic's cleanup runs, wipes
// the key and finds zeros, and ASan reports nothing in any run.
func TestAllocFailure(t *testing.T) {
	backends := []string{"c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "llvm")
	} else {
		t.Logf("no clang: the LLVM backend is not tried")
	}
	cache, dir := t.TempDir(), t.TempDir()
	// Refuses allocation from, and every one after, then from+1, until
	// the program ends as it should; returns the first that ended so.
	sweep := func(t *testing.T, bin, want string, from int, each func(n int, out string), env ...string) int {
		t.Helper()
		for n := from; ; n++ {
			if n > 5000 {
				t.Fatalf("still refused after %d allocations", n)
			}
			out, aborted, code := allocRun(t, bin, n, env...)
			if code == 0 {
				if out != want {
					t.Errorf("allocation %d on: exit 0 and %q, want %q", n, out, want)
				}
				t.Logf("%s: allocations %d to %d refused in turn", filepath.Base(bin), from, n-1)
				return n
			}
			if !aborted || !strings.Contains(out, "panic: out of memory\n") && !strings.Contains(out, "panic: cannot allocate a task stack\n") {
				t.Errorf("allocation %d refused: aborted %v, exit %d:\n%s", n, aborted, code, out)
			}
			if strings.Contains(out, "AddressSanitizer") {
				t.Errorf("allocation %d refused: ASan reports:\n%s", n, out)
			}
			if each != nil {
				each(n, out)
			}
		}
	}
	for _, backend := range backends {
		t.Run(backend, func(t *testing.T) {
			src, _ := filepath.Abs("testdata/allocfail/hosted.dx")
			bin := filepath.Join(dir, backend+"-hosted")
			allocBuild(t, cache, dir, "-DDX_TEST_ALLOC_FAIL", "-backend="+backend, "-o", bin, src)
			sweep(t, bin, "made 100 and 1 3 4 5\n", 0, nil)

			// The scheduler's: a group of tasks, channels and a select.
			src, _ = filepath.Abs("testdata/allocfail/tasks.dx")
			bin = filepath.Join(dir, backend+"-tasks")
			allocBuild(t, cache, dir, "-DDX_TEST_ALLOC_FAIL", "-backend="+backend, "-o", bin, src)
			sweep(t, bin, "2686700\n", 0, nil)

			// A launch refused: the group's drop in the panic's cleanup
			// waits for its tasks, which a count left for the task never
			// made keeps waiting, and the panic ended as a deadlock (#2100).
			// The sweep refuses each allocation and every one after it,
			// which a deadlock's report then cannot make either; each
			// allocation is then refused alone, every later one made, and
			// each such refusal must end in its one panic. One worker.
			t.Run("spawn", func(t *testing.T) {
				t.Setenv("DEOX_WORKERS", "1")
				src, _ := filepath.Abs("testdata/allocfail/spawn.dx")
				bin := filepath.Join(dir, backend+"-spawn")
				allocBuild(t, cache, dir, "-DDX_TEST_ALLOC_FAIL", "-backend="+backend, "-o", bin, src)
				end := sweep(t, bin, "2415\n", 0, nil)
				t.Setenv("DEOX_TEST_ALLOC_ONLY", "1")
				launches := 0
				for n := 0; n < end; n++ {
					out, aborted, code := allocRun(t, bin, n)
					if code == 0 {
						if out != "2415\n" {
							t.Errorf("allocation %d alone refused: exit 0 and %q", n, out)
						}
						continue
					}
					if !aborted || strings.Count(out, "panic: ") != 1 {
						t.Errorf("allocation %d alone refused: aborted %v, exit %d; want its one panic, not the group's drop waiting for a task never made:\n%s", n, aborted, code, out)
					}
					if strings.Contains(out, "at task.Group.start") {
						launches++
					}
				}
				if launches == 0 {
					t.Errorf("no refusal fell in a launch")
				}
			})

			src, _ = filepath.Abs("testdata/allocfail/secret.dx")
			bin = filepath.Join(dir, backend+"-secret")
			allocBuild(t, cache, dir, "-fsanitize=address -g -DDX_TEST_ALLOC_FAIL", "-backend="+backend, "-o", bin, src)
			wiped := 0
			sweep(t, bin, "wiped\nheld 1000\n", 0, func(n int, out string) {
				if strings.Contains(out, "left\n") {
					t.Errorf("allocation %d refused in hold: the key is not zeros after the onexit's wipe:\n%s", n, out)
				}
				if strings.Contains(out, "wiped\n") {
					wiped++
				}
			})
			if wiped == 0 {
				t.Errorf("no refusal fell inside hold, with the key live")
			}

			// A function that panics under a Mutex's lock (#2105): the
			// panic copies its message into the mutex it poisons, and the
			// cleanup that locks it again panics with that copy. Each
			// allocation is refused alone, up to the first count past the
			// program's last: every run panics, "out of memory" or the
			// poisoned lock's message, and none waits for the lock. The
			// refusal of the copy leaves the fixed text, which the
			// cleanup's panic gives in place of the first panic's message.
			t.Run("poison", func(t *testing.T) {
				// One worker, so that the numbers stay put from run to run.
				t.Setenv("DEOX_WORKERS", "1")
				src, _ := filepath.Abs("testdata/allocfail/poison.dx")
				bin := filepath.Join(dir, backend+"-poison")
				allocBuild(t, cache, dir, "-DDX_TEST_ALLOC_FAIL", "-backend="+backend, "-o", bin, src)
				const kept = "panic: poisoned mutex: a function panicked holding its lock: f panics holding the lock\n"
				const fixed = "panic: poisoned mutex: a function panicked holding its lock, and its message could not be kept\n"
				end := -1
				for n := 0; n <= 5000; n++ {
					if out, _, _ := allocRun(t, bin, n); strings.Contains(out, kept) {
						end = n
						break
					}
				}
				if end < 0 {
					t.Fatalf("no run past the program's allocations")
				}
				t.Setenv("DEOX_TEST_ALLOC_ONLY", "1")
				fixedRuns := 0
				for n := 0; n <= end; n++ {
					out, aborted, code := allocRun(t, bin, n)
					switch {
					case !aborted:
						t.Errorf("allocation %d alone refused: exit %d, want a panic:\n%s", n, code, out)
					case strings.Contains(out, "deadlock") || strings.Contains(out, "took the lock"):
						t.Errorf("allocation %d alone refused: the cleanup waited for the lock, or took it:\n%s", n, out)
					case strings.Contains(out, fixed):
						fixedRuns++
						if !strings.Contains(out, "panic: f panics holding the lock\n") {
							t.Errorf("allocation %d alone refused: the fixed text without the first panic before it:\n%s", n, out)
						}
					case strings.Contains(out, kept), strings.Contains(out, "panic: out of memory\n"):
					default:
						t.Errorf("allocation %d alone refused: aborted, but with neither the poisoned lock's panic nor out of memory:\n%s", n, out)
					}
				}
				if fixedRuns != 1 {
					t.Errorf("%d refusals gave the fixed text, want 1: the copy of the panic's message", fixedRuns)
				}
			})

			// The fixed text passed on (#2105, asm's review): the first
			// copy refused alone, a waiter that holds a lock wakes to the
			// fixed text, and the lock it holds is poisoned with that
			// text as it is, which its cleanup's panic gives, with no
			// head before it. Before, the runtime took it for a message
			// of its own only by the head, which the fixed text lacks.
			t.Run("poisonchain", func(t *testing.T) {
				if runtime.GOOS != "linux" {
					t.Skip("a refusal by site is an ELF build's")
				}
				src, _ := filepath.Abs("testdata/allocfail/poisonchain.dx")
				bin := filepath.Join(dir, backend+"-poisonchain")
				allocBuild(t, cache, dir, "-DDX_TEST_ALLOC_FAIL", "-backend="+backend, "-o", bin, src)
				const fixed = "panic: poisoned mutex: a function panicked holding its lock, and its message could not be kept\n"
				out, aborted, _ := siteRun(t, bin, "dx_mutex_poison_keep@1!", "DEOX_WORKERS=4")
				body := stripAsites(out)
				switch {
				case !strings.Contains(out, "dx-asite refused "):
					t.Errorf("the copy was not refused:\n%s", out)
				case !aborted || !strings.Contains(body, "panic: f panics with a waiter that holds a lock\n"):
					t.Errorf("want the first panic and an abort:\n%s", out)
				case strings.Count(body, fixed) != 2 || strings.Contains(body, "holding its lock: poisoned mutex"):
					t.Errorf("want the fixed text twice, the waiter's and its cleanup's, with no head before it:\n%s", out)
				}
			})

			// ffi.Handle's table, grown twice while refused (#2102's
			// audit): the guard's drop releases every handle made, and
			// none may be missing or fault. One worker: the other
			// workers' start-up allocations are numbered too, and move
			// the growths' numbers from run to run, so that a sweep
			// can step over both (values' review).
			src, _ = filepath.Abs("testdata/allocfail/handles.dx")
			bin = filepath.Join(dir, backend+"-handles")
			allocBuild(t, cache, dir, "-fsanitize=address -g -DDX_TEST_ALLOC_FAIL", "-backend="+backend, "-o", bin, src)
			sweep(t, bin, "made 40 handles\n", 0, func(n int, out string) {
				if strings.Contains(out, "no handle") {
					t.Errorf("allocation %d refused: a live handle was lost:\n%s", n, out)
				}
			}, "DEOX_WORKERS=1")
		})
	}
}
