package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
// (testdata/allocfail/hosted.dx), and a group of tasks with channels
// and a select (tasks.dx), and ffi.Handle's table growing (handles.dx).
// Every run either ends as the program does, or panics "out of memory"
// and aborts: none writes through the NULL a refused allocation gives,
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
	sweep := func(t *testing.T, bin, want string, from int, each func(n int, out string), env ...string) {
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
				return
			}
			if !aborted || !strings.Contains(out, "panic: out of memory\n") {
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
