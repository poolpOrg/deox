package checker

import (
	"os"
	"strings"
	"testing"
)

// TestTripwire runs ok/earlycheck.dx with the early checks left as they
// were before probes (keepProbes): name's body, checked while the
// package's declarations are resolved, reads shut as lending its
// receiver and stays checked; shut then learns that it keeps it. The
// tripwire (probe.go) must say so, once, naming both: a test fails
// where the program would free a value twice. With the probes, the
// program checks.
func TestTripwire(t *testing.T) {
	const name = "testdata/ok/earlycheck.dx"
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, errs := Check(Config{StdRoot: stdRoot}, name, src); len(errs) != 0 {
		t.Fatalf("with the probes: %v", errs)
	}
	_, errs := Check(Config{StdRoot: stdRoot, keepProbes: true}, name, src)
	n := 0
	for _, e := range errs {
		if strings.HasPrefix(e.Msg, "internal: ") {
			n++
			if e.Msg != "internal: the mode of shut was learned after name read it; please report this (#608 step 10)" {
				t.Errorf("the tripwire says %q", e.Msg)
			}
			continue
		}
		t.Errorf("another error: %v", e)
	}
	if n != 1 {
		t.Errorf("the tripwire said it %d times, want once: %v", n, errs)
	}
}
