// Package bench holds the benchmark suite (suite.py) and its programs;
// its only Go is this test.
package bench

import (
	"os/exec"
	"testing"
)

// TestSuiteRounds runs suite_test.py: the suite's interleaved rounds and
// its rule for noisy benchmarks, the threshold and the extra rounds,
// with a fake runner, so that the rule is tested without a run of the
// suite.
func TestSuiteRounds(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	out, err := exec.Command(py, "-I", "suite_test.py", "-v").CombinedOutput()
	if err != nil {
		t.Fatalf("suite_test.py: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
