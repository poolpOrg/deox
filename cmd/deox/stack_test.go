package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// buildStack runs `deox build` on testdata/stack.dx with the given
// flags and returns the executable.
func buildStack(t *testing.T, cache string, flags ...string) string {
	t.Helper()
	src, err := filepath.Abs("testdata/stack.dx")
	if err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "stack")
	args := append([]string{"build"}, flags...)
	args = append(args, "-o", bin, src)
	cmd := exec.Command(driver(t), args...)
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("deox %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return bin
}

// stackBuilds are the builds every stack test runs under: both
// backends, and the C backend's debug build, whose frames are larger.
// The LLVM backend has no debug build.
func stackBuilds(t *testing.T) map[string]string {
	t.Helper()
	cache := sharedCache(t)
	bins := map[string]string{
		"release": buildStack(t, cache),
		"debug":   buildStack(t, cache, "-g"),
	}
	if _, err := llvmClang(); err == nil || os.Getenv("DEOX_CLANG") != "" {
		bins["llvm"] = buildStack(t, cache, "-backend=llvm")
	}
	return bins
}

// runStack runs the program and returns what it printed, what it wrote
// to stderr, and how it ended.
func runStack(bin string, env []string, args ...string) (stdout, stderr string, err error) {
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	return out.String(), errb.String(), err
}

// TestStackSizes checks the stack a task gets (SPEC §6.1): the main
// task's large one, the default of a spawned task, and the larger one
// runtime.with_stack hands out, each deep enough to cross many of the
// stride boundaries the prologue check sees inside a large stack.
func TestStackSizes(t *testing.T) {
	const big = "DEOX_MAIN_STACK=268435456"
	cases := []struct {
		name string
		env  []string
		args []string
		want string
	}{
		{"main, 100000 deep", nil, []string{"main", "100000"}, "100000\n"},
		// Arguments in registers, integer and float, survive every
		// boundary on the way down: 15.75 at the bottom, 16.75 a level.
		{"main, eight arguments", []string{big}, []string{"args", "200000"}, "3350015.75\n"},
		{"main, raised", []string{big}, []string{"main", "1500000"}, "1500000\n"},
		{"spawned, shallow", nil, []string{"spawn", "1000"}, "1000\n"},
		{"spawned, default raised", []string{"DEOX_STACK=16777216"}, []string{"spawn", "150000"}, "150000\n"},
		{"spawned, with_stack", nil, []string{"big", "400000"}, "400000\n"},
		{"with_stack borrows", nil, []string{"borrow", "200000"}, "200000 100\n"},
		{"with_stack below the default", nil, []string{"small", "1000"}, "1000\n"},
		{"parks on the larger stack", []string{"DEOX_WORKERS=4"}, []string{"park", "20000"}, "4019900\n"},
	}
	for name, bin := range stackBuilds(t) {
		for _, tc := range cases {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				out, stderr, err := runStack(bin, tc.env, tc.args...)
				if err != nil {
					t.Fatalf("%v: %v\n%s", tc.args, err, stderr)
				}
				if out != tc.want {
					t.Errorf("%v printed %q, want %q", tc.args, out, tc.want)
				}
			})
		}
	}
}

// TestStackOverflow checks that running out of a stack of any size is
// the panic with its message and a bounded trace, never a fault: in the
// main task, in a spawned one at a few thousand frames, on a stack from
// runtime.with_stack, and with the main stack set down to the default.
func TestStackOverflow(t *testing.T) {
	cases := []struct {
		name string
		env  []string
		args []string
	}{
		{"main", nil, []string{"main", "50000000"}},
		{"main, lowered to the default", []string{"DEOX_MAIN_STACK=1"}, []string{"main", "20000"}},
		{"spawned", nil, []string{"spawn", "20000"}},
		{"with_stack, 64 MiB", nil, []string{"big", "50000000"}},
		{"with_stack below the default", nil, []string{"small", "20000"}},
		{"parked on the larger stack", nil, []string{"park", "50000000"}},
	}
	for name, bin := range stackBuilds(t) {
		for _, tc := range cases {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				out, stderr, err := runStack(bin, tc.env, tc.args...)
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatalf("%v: expected the process to abort, got %v and %q", tc.args, err, out)
				}
				if ws, ok := exit.Sys().(syscall.WaitStatus); ok {
					if !ws.Signaled() || ws.Signal() != syscall.SIGABRT {
						t.Errorf("%v ended with %v, want the abort of a panic", tc.args, exit)
					}
				}
				const msg = "panic: stack overflow\n"
				if !strings.HasPrefix(stderr, msg+"  at ") {
					t.Fatalf("stderr does not open with the message and a frame:\n%.400s", stderr)
				}
				lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
				if len(lines) > 80 {
					t.Errorf("a trace of %d lines is not bounded", len(lines))
				}
				if !strings.Contains(lines[1], "down") {
					t.Errorf("the innermost frame is not the recursing function: %q\n%s", lines[1], strings.Join(lines[:min(len(lines), 6)], "\n"))
				}
			})
		}
	}
}

// TestStackPools spawns rounds of tasks of mixed stack sizes and checks
// that the address space mapped once the pools are warm is what is
// still mapped two hundred rounds later: stacks of every size are
// reused, not mapped afresh. A round takes 32 larger stacks, 176 MiB
// between them, so a leak would be gigabytes; the allowance is for a
// later round running more tasks at once than any before it.
func TestStackPools(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc/self/statm")
	}
	for name, bin := range stackBuilds(t) {
		t.Run(name, func(t *testing.T) {
			out, stderr, err := runStack(bin, []string{"DEOX_WORKERS=4", "MALLOC_ARENA_MAX=1"}, "mixed", "200")
			if err != nil {
				t.Fatalf("%v\n%s", err, stderr)
			}
			f := strings.Fields(out)
			if len(f) != 3 {
				t.Fatalf("printed %q, want a sum and two page counts", out)
			}
			// 208 rounds of 40 tasks that count to 1000 and 24 to 8000.
			if want := strconv.Itoa(208 * (40*1000 + 24*8000)); f[0] != want {
				t.Errorf("sum %s, want %s", f[0], want)
			}
			warm, _ := strconv.Atoi(f[1])
			end, _ := strconv.Atoi(f[2])
			if warm <= 0 || end <= 0 {
				t.Fatalf("page counts %q %q", f[1], f[2])
			}
			const allowance = 128 << 20
			if grown := (end - warm) * os.Getpagesize(); grown > allowance {
				t.Errorf("mapped memory grew by %d MiB over 200 rounds (%d to %d pages)", grown>>20, warm, end)
			}
		})
	}
}

// TestStackTrim: the stacks of a burst of tasks are given back. 20,000
// tasks are alive at once, each on a stack it has used; half a second
// after the last has ended, at least half of the pages the program had
// in memory at the peak have been released to the system (Linux counts
// them as LazyFree until it takes them). A task's end no longer gives
// its stack's pages back (that was a system call a task, and a third
// of the time a storm's tasks took to end): a worker with nothing to
// do does, which is what this holds.
func TestStackTrim(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc/self/statm and smaps_rollup")
	}
	for name, bin := range stackBuilds(t) {
		t.Run(name, func(t *testing.T) {
			for _, workers := range []string{"1", "4"} {
				out, stderr, err := runStack(bin, []string{"DEOX_WORKERS=" + workers}, "storm", "20000")
				if err != nil {
					t.Fatalf("%v\n%s", err, stderr)
				}
				f := strings.Fields(out)
				if len(f) != 3 || f[0] != strconv.Itoa(20000*64) {
					t.Fatalf("printed %q, want %d, a page count and a size", out, 20000*64)
				}
				peak, _ := strconv.Atoi(f[1])
				freed, _ := strconv.Atoi(f[2])
				// Each task's stack is a page or more at the peak.
				if peak < 20000 {
					t.Fatalf("%s workers: %d pages at the peak of 20000 tasks", workers, peak)
				}
				if peakKiB := peak * os.Getpagesize() / 1024; freed < peakKiB/2 {
					t.Errorf("%s workers: %d KiB given back after the storm, of %d KiB in memory at its peak: the stacks' pages were kept", workers, freed, peakKiB)
				}
			}
		})
	}
}
