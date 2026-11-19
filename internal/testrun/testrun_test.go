package testrun

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestStdPackages(t *testing.T) {
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	for _, pkg := range []string{"prelude", "strings", "unicode", "os", "time", "hash", "flate", "gzip", "zlib"} {
		t.Run(pkg, func(t *testing.T) {
			var out strings.Builder
			res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second}, "../../std/"+pkg, &out)
			if err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			if res.Failed != 0 || res.Passed == 0 {
				t.Errorf("%d passed, %d failed:\n%s", res.Passed, res.Failed, out.String())
			}
		})
	}
}

// TestFailures checks that a panicking test and a test returning an error
// are reported as failures with their output, without stopping the run.
func TestFailures(t *testing.T) {
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	var out strings.Builder
	res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second}, "testdata/failing", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Passed != 1 || res.Failed != 2 {
		t.Errorf("want 1 passed, 2 failed; got %d, %d:\n%s", res.Passed, res.Failed, out.String())
	}
	for _, want := range []string{"ok   passes", "FAIL panics", "panic: index out of range", "FAIL returns_error", "error: wrapped: the error value"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

// TestBench checks that -bench runs the @bench functions after the
// tests and reports a measurement for each.
func TestBench(t *testing.T) {
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	var out strings.Builder
	res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second, Bench: true}, "testdata/benching", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Passed != 1 || res.Failed != 0 || len(res.Benches) != 1 {
		t.Fatalf("want 1 passed, 0 failed, 1 bench; got %d, %d, %d:\n%s", res.Passed, res.Failed, len(res.Benches), out.String())
	}
	b := res.Benches[0]
	if b.Name != "repeats" || b.Iters < 1 || b.NsPerOp < 1 {
		t.Errorf("bench result %+v:\n%s", b, out.String())
	}
	if !strings.Contains(out.String(), "bench repeats") || !strings.Contains(out.String(), "ns/op") {
		t.Errorf("output lacks the bench line:\n%s", out.String())
	}
}
