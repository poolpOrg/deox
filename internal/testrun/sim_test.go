package testrun

import (
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestSimLostUpdate is docs/simulation.md's test of step 3: a test
// that loses an update across a park passes under the hosted
// scheduler, fails under one of the seeds 1 to 200, and fails again
// under the seed it reports. The hosted run is on one worker, where the
// deposits take turns: on several, two of them can run at once, and the
// race is there to be lost, a run in five on a desk.
func TestSimLostUpdate(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("DEOX_WORKERS", "1")
	const dir = "testdata/lostupdate"
	run := func(sched []uint64) (*Result, string) {
		t.Helper()
		var out strings.Builder
		res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second, Sched: sched}, dir, &out)
		if err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		return res, out.String()
	}
	if res, out := run(nil); res.Passed != 1 || res.Failed != 0 {
		t.Fatalf("without -sched: want the test passed:\n%s", out)
	}
	res, out := run(seedRange(200))
	m := regexp.MustCompile(`(?m)^FAIL keeps_every_deposit \(seed ([0-9]+) of 200, `).FindStringSubmatch(out)
	if res.Failed != 1 || m == nil {
		t.Fatalf("under the seeds 1 to 200: want the test failed under one, named:\n%s", out)
	}
	const panicked = "panic: two deposits of one left a balance of 1"
	rerun := "rerun: deox test -sched=seed:" + m[1] + " " + dir
	for _, want := range []string{panicked, rerun} {
		if !strings.Contains(out, want) {
			t.Errorf("under the seeds 1 to 200: the report lacks %q:\n%s", want, out)
		}
	}
	seed, _ := strconv.ParseUint(m[1], 10, 64)
	res, again := run([]uint64{seed})
	if res.Failed != 1 || !strings.Contains(again, "FAIL keeps_every_deposit (seed "+m[1]+", ") || !strings.Contains(again, panicked) {
		t.Errorf("under the seed it reported, %d: want the same failure:\n%s", seed, again)
	}
}

// TestSimSeedsAttr runs a package whose tests are written
// @test(seeds: N): they run under the simulator without -sched, under
// the seeds 1 to N, beside a test that runs once as it always did.
func TestSimSeedsAttr(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	var out strings.Builder
	res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second}, "testdata/seeded", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Passed != 2 || res.Failed != 1 {
		t.Errorf("want 2 passed, 1 failed; got %d, %d:\n%s", res.Passed, res.Failed, out.String())
	}
	for _, want := range []*regexp.Regexp{
		regexp.MustCompile(`(?m)^FAIL loses_a_deposit \(seed [0-9]+ of 50, `),
		regexp.MustCompile(`(?m)^     rerun: deox test -sched=seed:[0-9]+ testdata/seeded$`),
		regexp.MustCompile(`(?m)^ok   keeps_every_deposit \(50 seeds, `),
		regexp.MustCompile(`(?m)^ok   plain \([0-9]+ms\)$`),
	} {
		if !want.MatchString(out.String()) {
			t.Errorf("output lacks %s:\n%s", want, out.String())
		}
	}
}

// TestParseSched holds -sched's values and its errors to their words.
func TestParseSched(t *testing.T) {
	for v, want := range map[string]string{"seed:0": "[0]", "seed:4127": "[4127]", "seeds:3": "[1 2 3]"} {
		got, err := ParseSched(v)
		if err != nil || fmtSeeds(got) != want {
			t.Errorf("ParseSched(%q) = %v, %v; want %s", v, got, err, want)
		}
	}
	for v, want := range map[string]string{
		"":         "-sched takes seed:N, to run each test under the seed N, or seeds:K, to run it under the seeds 1 to K",
		"seed:x":   "-sched takes seed:N",
		"7":        "-sched takes seed:N",
		"seeds:0":  "-sched=seeds:K runs each test under the seeds 1 to K, K from 1 to 1048576",
		"seeds:-1": "-sched=seeds:K runs each test under the seeds 1 to K",
	} {
		if _, err := ParseSched(v); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseSched(%q): error %v, want one containing %q", v, err, want)
		}
	}
}

func fmtSeeds(s []uint64) string {
	parts := make([]string, len(s))
	for i, n := range s {
		parts[i] = strconv.FormatUint(n, 10)
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// TestSimDiskFaults is docs/simulation.md's test of step 5: a
// write-ahead log that syncs what it acknowledges and recovers after
// every error keeps every acknowledged record under the disk's faults,
// under the seeds 1 to 100, and reports each injected error as the
// io.Error a failing disk gives; a test that trusts the disk fails, and
// its run lists the fault that failed it.
func TestSimDiskFaults(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	var out strings.Builder
	res, err := Run(Options{StdRoot: "../../std", Timeout: 60 * time.Second}, "testdata/wal", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Passed != 1 || res.Failed != 1 {
		t.Errorf("want 1 passed, 1 failed; got %d, %d:\n%s", res.Passed, res.Failed, out.String())
	}
	for _, want := range []*regexp.Regexp{
		regexp.MustCompile(`(?m)^ok   every_acknowledged_record_survives \(100 seeds, `),
		regexp.MustCompile(`(?m)^FAIL trusts_the_disk \(seed 1 of 3, `),
		regexp.MustCompile(`(?m)^     simulation: DEOX_SCHED=1, [0-9]+ switch(es)?, 1 fault, 0\.000 s virtual$`),
		regexp.MustCompile(`(?m)^       fault at 0\.000000 s: an open failed with EIO$`),
	} {
		if !want.MatchString(out.String()) {
			t.Errorf("output lacks %s:\n%s", want, out.String())
		}
	}
}
