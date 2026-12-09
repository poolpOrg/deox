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
// fails with how its process died under its FAIL line; a panic's abort
// is not repeated under its message (testdata/diesignal).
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
			if res.Failed != 2 || res.Passed != 1 ||
				!strings.Contains(out, "the test's process died: signal: segmentation fault") ||
				strings.Contains(out, "signal: aborted") || !strings.Contains(out, "panic: on purpose") {
				t.Errorf("want faults to say it died of a segmentation fault, and panics its message only:\n%s", out)
			}
		})
	}
}
