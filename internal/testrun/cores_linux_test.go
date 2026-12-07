package testrun

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestCoreLimit: the binary deox test runs sees a soft limit of one
// byte on core files, and the limit this process had when
// $DEOX_TEST_CORES is 1. The test of testdata/corelimit reads its own
// limit from /proc/self/limits and compares.
func TestCoreLimit(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	var lim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &lim); err != nil || lim.Max < 4096 {
		t.Skipf("the hard limit on core files leaves no room to tell the limits apart: %v, %v", lim.Max, err)
	}
	run := func(want string) {
		t.Helper()
		t.Setenv("DEOX_WANT_CORE_LIMIT", want)
		var out strings.Builder
		res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second}, "testdata/corelimit", &out)
		if err != nil || res.Passed != 1 || res.Failed != 0 {
			t.Errorf("want the soft limit %s: %v\n%s", want, err, out.String())
		}
	}
	t.Setenv("DEOX_TEST_CORES", "")
	run("1")
	// Asked to keep cores, deox test leaves the limit as it finds it.
	lim.Cur = 4096
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &lim); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEOX_TEST_CORES", "1")
	run(strconv.Itoa(4096))
	// And the tests after this one run as deox test runs them.
	t.Setenv("DEOX_TEST_CORES", "")
	limitCores()
}
