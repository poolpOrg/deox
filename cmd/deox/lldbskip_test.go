package main

import (
	"fmt"
	"strings"
	"testing"
)

// skipRecorder is a skipper that records which of Skipf and Fatalf a
// decision called, and with what.
type skipRecorder struct {
	skipped, failed string
}

func (r *skipRecorder) Helper() {}

func (r *skipRecorder) Skipf(format string, args ...any) { r.skipped = fmt.Sprintf(format, args...) }

func (r *skipRecorder) Fatalf(format string, args ...any) { r.failed = fmt.Sprintf(format, args...) }

// TestLLDBDecisions: an lldb test skips only where lldb cannot run a
// process at all, and fails where it can and the program does not stop
// where it should (#2504). Each case is lldbDecide's, with what lldb
// said planted: the program stopped; it did not, and the probe did not
// either; it did not, and the probe did; the probe could not be built;
// there is no C compiler to build it with.
func TestLLDBDecisions(t *testing.T) {
	stopped := "Process 1 stopped\n* thread #1, stop reason = breakpoint 1.1\n"
	missed := "error: no locations (pending) for the breakpoint\nProcess 1 exited with status = 0\n"
	noLaunch := "error: process launch failed: unable to locate lldb-server\n"
	cases := []struct {
		name       string
		out        string
		runs       bool
		probe, err string
		missing    string
		goOn       bool
		skip, fail string
	}{
		{"the program stopped", stopped, true, stopped, "", "", true, "", ""},
		{"lldb cannot launch here", noLaunch, false, noLaunch, "", "", false, "lldb cannot run a process here", ""},
		{"lldb launches, the program missed its breakpoint", missed, true, stopped, "", "", false, "", "lldb runs a process here, and did not run this program to its breakpoint"},
		{"the probe did not build", missed, false, "", "cc -g of an empty program: exit status 1", "", false, "", "lldb's probe: cc -g"},
		{"no C compiler for the probe", missed, false, "", "", "cc-not-here", false, "no cc-not-here", ""},
	}
	for _, c := range cases {
		var r skipRecorder
		goOn := lldbDecide(&r, c.out, c.runs, c.probe, c.err, c.missing)
		switch {
		case goOn != c.goOn:
			t.Errorf("%s: goes on %v, want %v", c.name, goOn, c.goOn)
		case c.skip != "" && !strings.HasPrefix(r.skipped, c.skip):
			t.Errorf("%s: skipped %q, failed %q; want a skip %q", c.name, r.skipped, r.failed, c.skip)
		case c.fail != "" && !strings.HasPrefix(r.failed, c.fail):
			t.Errorf("%s: skipped %q, failed %q; want a failure %q", c.name, r.skipped, r.failed, c.fail)
		case c.skip == "" && r.skipped != "", c.fail == "" && r.failed != "":
			t.Errorf("%s: skipped %q, failed %q; want neither", c.name, r.skipped, r.failed)
		}
	}
}
