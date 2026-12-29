package testrun

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestSanitizersReachTheIR holds both backends' test binaries to the
// sanitizers in $DEOX_CFLAGS: a write one byte past a local and a write
// after free under -fsanitize=address, and two tasks writing one word
// with no lock under -fsanitize=thread, at the same time on two threads
// (testdata/sanrace waits until both run), each in the package's own code,
// are reported on the C backend and on the LLVM one. The LLVM
// backend's functions are IR, which clang instruments only where their
// attributes ask for it; without internal/irharden's attributes on it
// and the sanitizer's flag on its compile, the three passed there.
func TestSanitizersReachTheIR(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the sanitizers' runtimes are checked on Linux")
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, for the IR")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	cases := []struct{ dir, flags, want string }{
		{"testdata/sanoob", "-fsanitize=address -g", "AddressSanitizer: stack-buffer-overflow"},
		{"testdata/sanuaf", "-fsanitize=address -g", "AddressSanitizer: heap-use-after-free"},
		{"testdata/sanrace", "-fsanitize=thread -g", "ThreadSanitizer: data race"},
	}
	for _, c := range cases {
		for _, backend := range []string{"c", "llvm"} {
			t.Run(strings.TrimPrefix(c.dir, "testdata/")+"/"+backend, func(t *testing.T) {
				t.Setenv("ASAN_OPTIONS", "detect_leaks=0")
				var out strings.Builder
				res, err := Run(Options{StdRoot: "../../std", Timeout: 60 * time.Second, Backend: backend, CFlags: strings.Fields(c.flags)}, c.dir, &out)
				if err != nil {
					if strings.Contains(err.Error(), "fsanitize") || strings.Contains(err.Error(), "libasan") || strings.Contains(err.Error(), "libtsan") {
						t.Skipf("no runtime for %s here: %v", c.flags, err)
					}
					t.Fatalf("%v\n%s", err, out.String())
				}
				if strings.Contains(out.String(), "never ran at the same time") {
					t.Fatalf("under %s on %s: the two tasks ran in turn, on one worker, and in turn they cannot race; the test needs two:\n%s", c.flags, backend, out.String())
				}
				if res.Failed != 1 || !strings.Contains(out.String(), c.want) {
					t.Errorf("under %s on %s: want the test failed with %q:\n%s", c.flags, backend, c.want, out.String())
				}
			})
		}
	}
}

// TestSanitizerProbeRequired: under a sanitizer's flag, a clang whose
// probe gives no sanitizer attribute fails the run, with why, rather
// than build a test binary whose IR is not instrumented and passes.
func TestSanitizerProbeRequired(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	if _, err := exec.LookPath("false"); err != nil {
		t.Skip("no false, the clang that answers nothing")
	}
	var out strings.Builder
	_, err := Run(Options{StdRoot: "../../std", Timeout: 60 * time.Second, Backend: "llvm", Clang: "false", CFlags: []string{"-fsanitize=address"}}, "testdata/sanoob", &out)
	if err == nil || !strings.Contains(err.Error(), "uninstrumented") {
		t.Errorf("a clang with no answer under -fsanitize=address: got %v, want the run refused as uninstrumented\n%s", err, out.String())
	}
}

// TestDiedOfSignal: a test a signal kills, having written nothing,
// fails with how its process died under its FAIL line, a SIGKILL with
// "(out of memory?)" since the runner sends one only at a timeout; a
// panic's abort is not repeated under its message (testdata/diesignal).
func TestDiedOfSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("signals are Unix's")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			var b strings.Builder
			res, err := Run(Options{StdRoot: "../../std", Timeout: 60 * time.Second, Backend: backend}, "testdata/diesignal", &b)
			if err != nil {
				t.Fatalf("%v\n%s", err, b.String())
			}
			out := b.String()
			// Two deaths said, the fault's and the kill's, and not the
			// panic's abort, whatever the system calls SIGABRT: Linux
			// "aborted", darwin "abort trap" (#2197).
			if res.Failed != 3 || res.Passed != 1 ||
				!strings.Contains(out, "the test's process died: signal: segmentation fault") ||
				!strings.Contains(out, "the test's process died: signal: killed (out of memory?)") ||
				strings.Count(out, "the test's process died") != 2 || !strings.Contains(out, "panic: on purpose") {
				t.Errorf("want faults to say it died of a segmentation fault, killed that it was killed (out of memory?), and panics its message only:\n%s", out)
			}
		})
	}
}

// TestDiedHow: what a test's process ended by says under its FAIL line,
// by the signal the wait status gives and not by how the system spells
// it. darwin's Go spells SIGABRT "abort trap", where Linux's says
// "aborted", and every panicking test on macOS had its abort repeated
// under its message, which TestDropPanics refused (#2197).
func TestDiedHow(t *testing.T) {
	for _, c := range []struct {
		how     string
		aborted bool
		wrote   string
		want    string
	}{
		{"signal: aborted", true, "panic: boom\n", ""},
		{"signal: abort trap", true, "panic: boom\n", ""},
		{"signal: abort trap", true, "", "the test's process died: signal: abort trap"},
		// The signal decides, not the spelling: Linux's word with no
		// SIGABRT behind it is said (main's review).
		{"signal: aborted", false, "x\n", "the test's process died: signal: aborted"},
		{"signal: segmentation fault", false, "partial\n", "the test's process died: signal: segmentation fault"},
		{"signal: killed", false, "", "the test's process died: signal: killed (out of memory?)"},
	} {
		if got := diedHow(c.how, c.aborted, []byte(c.wrote)); got != c.want {
			t.Errorf("diedHow(%q, %v, %q) = %q, want %q", c.how, c.aborted, c.wrote, got, c.want)
		}
	}
}

// TestDeepDrops drops structures a million deep on a task and on main
// (testdata/deepdrop, #1377), on both backends, plainly and under
// AddressSanitizer: every test passes. A drop's helpers and the
// runtime's releases have no stack check of their own, and a task's
// stack no guard page; each heap object's drop defers the next where
// the stack is low (deox_core.h, DX_DROP_JOB) rather than recurse past
// it.
func TestDeepDrops(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	for _, backend := range []string{"c", "llvm"} {
		if backend == "llvm" {
			if _, err := exec.LookPath("clang"); err != nil {
				continue
			}
		}
		for _, flags := range []string{"", "-fsanitize=address -g"} {
			name := backend
			if flags != "" {
				if runtime.GOOS != "linux" {
					continue
				}
				name += "/asan"
			}
			t.Run(name, func(t *testing.T) {
				t.Setenv("ASAN_OPTIONS", "detect_leaks=0")
				var out strings.Builder
				res, err := Run(Options{StdRoot: "../../std", Timeout: 120 * time.Second, Backend: backend, CFlags: strings.Fields(flags)}, "testdata/deepdrop", &out)
				if err != nil {
					t.Fatalf("%v\n%s", err, out.String())
				}
				if res.Failed != 0 || res.Passed != 14 {
					t.Errorf("want the 14 drops passed:\n%s", out.String())
				}
			})
		}
	}
}

// runPackage runs the tests of dir on each backend there is a compiler
// for, and gives each run's result and report to check.
func runPackage(t *testing.T, dir string, check func(t *testing.T, res *Result, out string)) {
	t.Helper()
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	for _, backend := range []string{"c", "llvm"} {
		if backend == "llvm" {
			if _, err := exec.LookPath("clang"); err != nil {
				continue
			}
		}
		t.Run(backend, func(t *testing.T) {
			var out strings.Builder
			res, err := Run(Options{StdRoot: "../../std", Timeout: 120 * time.Second, Backend: backend}, dir, &out)
			if err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			check(t, res, out.String())
		})
	}
}

// TestDropOrder holds what a program sees of the order of drops where
// the stack has room (testdata/droporder, #1377) to what it was before
// drops could be deferred: guards last first, fields, List elements,
// boxes, enum fields, captures, lists of boxes.
func TestDropOrder(t *testing.T) {
	runPackage(t, "testdata/droporder", func(t *testing.T, res *Result, out string) {
		if res.Failed != 0 || res.Passed != 1 {
			t.Errorf("want the order unchanged:\n%s", out)
		}
	})
}

// TestDropsInDrops: a drop method that drops a chain deeper than the
// stack while the deferred drops are running drops every link of both
// once, on a task and on main (testdata/dropnested, #1377).
func TestDropsInDrops(t *testing.T) {
	runPackage(t, "testdata/dropnested", func(t *testing.T, res *Result, out string) {
		if res.Failed != 0 || res.Passed != 2 {
			t.Errorf("want every link dropped once:\n%s", out)
		}
	})
}

// TestDropPanics: a drop method that panics in the middle of a chain
// deeper than the stack fails its test with its own message, which
// counts the drops before it: every link up to it dropped once, none
// twice and none after, and no fault, on a task and on main. A deep
// value the panicking frame holds is dropped whole by the panic's
// cleanup, which runs deep in the stack (testdata/droppanic, #1377).
//
// Under AddressSanitizer too, with a frame's stack kept apart once it
// returns: the jobs waiting when the drop panics are on the stack of the
// dx_drop_low that started the list, and the panic's cleanup drains them
// from a second dx_drop_low above it (#1677); a read of a frame gone
// would be reported.
func TestDropPanics(t *testing.T) {
	check := func(t *testing.T, res *Result, out string) {
		const want = "panic: the drop of 50000 panics, after 50001 drops"
		const kept = "the kept chain's deepest link is dropped"
		if res.Failed != 4 || strings.Count(out, want) != 4 || strings.Count(out, kept) != 2 || strings.Contains(out, "signal") || strings.Contains(out, "AddressSanitizer") {
			t.Errorf("want the four tests failed with %q, and the kept chains dropped by the cleanup (%q twice):\n%s", want, kept, out)
		}
	}
	runPackage(t, "testdata/droppanic", check)
	if runtime.GOOS != "linux" {
		return
	}
	for _, backend := range []string{"c", "llvm"} {
		if backend == "llvm" {
			if _, err := exec.LookPath("clang"); err != nil {
				continue
			}
		}
		t.Run(backend+"/asan", func(t *testing.T) {
			t.Setenv("ASAN_OPTIONS", "detect_leaks=0:detect_stack_use_after_return=1")
			var out strings.Builder
			res, err := Run(Options{StdRoot: "../../std", Timeout: 120 * time.Second, Backend: backend, CFlags: []string{"-fsanitize=address", "-g"}}, "testdata/droppanic", &out)
			if err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			check(t, res, out.String())
		})
	}
}

// TestDropCompletes: a chain a million long, dropped by one statement,
// is gone when the statement is done, every link's drop run and the
// lock a guard in its deepest link held released, on a task and on
// main; its drop allocates nothing, where a tree as deep grows the
// list of drops that wait (testdata/dropdone, #1377). And a task is no
// larger than it was made again by #1677: the list's own jobs are on
// the stack of the drop that drains it, not in every task.
func TestDropCompletes(t *testing.T) {
	runPackage(t, "testdata/dropdone", func(t *testing.T, res *Result, out string) {
		if res.Failed != 0 || res.Passed != 5 {
			t.Errorf("want the five passed:\n%s", out)
		}
	})
}
