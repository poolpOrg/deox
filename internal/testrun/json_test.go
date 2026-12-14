package testrun

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// events decodes what a JSONWriter wrote, a line an event.
func events(t *testing.T, out []byte) []Event {
	t.Helper()
	var evs []Event
	for _, line := range bytes.Split(bytes.TrimSpace(out), []byte("\n")) {
		var ev Event
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&ev); err != nil {
			t.Fatalf("not an event: %s: %v", line, err)
		}
		evs = append(evs, ev)
	}
	return evs
}

// TestJSON holds what `deox test -json` writes for a test that passes,
// one that fails and one that panics to testdata/json.golden, but for
// what differs from a run or a platform to the next: a time, which is
// 0 there, and the lines of a backtrace, which follow an Output's
// first line and are left out.
func TestJSON(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	var out bytes.Buffer
	jw := NewJSONWriter(&out, "testdata/json")
	res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second}, "testdata/json", jw)
	jw.Close(err)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Passed != 1 || res.Failed != 2 {
		t.Errorf("want 1 passed, 2 failed; got %d, %d", res.Passed, res.Failed)
	}
	var got bytes.Buffer
	enc := json.NewEncoder(&got)
	enc.SetEscapeHTML(false)
	for _, ev := range events(t, out.Bytes()) {
		if ev.Elapsed < 0 || ev.Elapsed > 60 {
			t.Errorf("%s %s: Elapsed is %v seconds", ev.Action, ev.Test, ev.Elapsed)
		}
		ev.Elapsed = 0
		if i := strings.Index(ev.Output, "\n"); i >= 0 {
			ev.Output = ev.Output[:i+1]
		}
		enc.Encode(ev)
	}
	want, err := os.ReadFile("testdata/json.golden")
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != string(want) {
		t.Errorf("deox test -json wrote:\n%s\nwant, from testdata/json.golden:\n%s", got.String(), want)
	}
}

// TestJSONLines reads reports as Run's other paths write them: a fuzz
// function's corpus, a timeout, -v, -bench, -cover, a package with no
// tests, and one that does not build.
func TestJSONLines(t *testing.T) {
	for _, tc := range []struct {
		name   string
		report string
		err    error
		want   []Event
	}{
		{"a fuzz function's corpus and a coverage figure",
			"ok   decodes (3 inputs, 12ms)\nok: 1 passed, coverage: 96.5% of statements\n", nil,
			[]Event{{Action: "pass", Test: "decodes", Elapsed: 0.012}, {Action: "pass", Output: "coverage: 96.5% of statements\n"}}},
		{"a timeout",
			"FAIL spins (timed out after 1m0s)\nFAIL: 0 passed, 1 failed\n", nil,
			[]Event{{Action: "fail", Test: "spins", Elapsed: 60, Output: "timed out after 1m0s\n"}, {Action: "fail"}}},
		{"-v, where a test that passes has output",
			"ok   greets (1ms)\n     hello\n     world\nok: 1 passed\n", nil,
			[]Event{{Action: "pass", Test: "greets", Elapsed: 0.001, Output: "hello\nworld\n"}, {Action: "pass"}}},
		{"a benchmark, which is no test",
			"ok   adds (2ms)\nok: 1 passed\nbench sum                              12 ns/op  (1000 iterations)\n", nil,
			[]Event{{Action: "pass", Test: "adds", Elapsed: 0.002}, {Action: "pass", Output: "bench sum                              12 ns/op  (1000 iterations)\n"}}},
		{"no tests",
			"no tests in answers/ada\n", nil,
			[]Event{{Action: "skip", Output: "no tests in answers/ada\n"}}},
		{"a package that does not build",
			"greet.dx:2:5: undefined: nam\n", errors.New("1 error(s)"),
			[]Event{{Action: "fail", Output: "greet.dx:2:5: undefined: nam\n1 error(s)\n"}}},
		{"a failing fuzz run, which has no time",
			"FAIL decodes: an input makes it fail, kept in testdata/fuzz/decodes/1; deox test . now runs it\n", nil,
			[]Event{{Action: "fail", Output: "FAIL decodes: an input makes it fail, kept in testdata/fuzz/decodes/1; deox test . now runs it\n"}}},
	} {
		var out bytes.Buffer
		jw := NewJSONWriter(&out, "pkg")
		// In pieces that do not end on a line, as a writer may be given them.
		for _, piece := range strings.SplitAfter(tc.report, " ") {
			jw.Write([]byte(piece))
		}
		jw.Close(tc.err)
		got := events(t, out.Bytes())
		if len(got) != len(tc.want) {
			t.Errorf("%s: %d events, want %d:\n%s", tc.name, len(got), len(tc.want), out.String())
			continue
		}
		for i, ev := range got {
			want := tc.want[i]
			want.Package = "pkg"
			if ev.Test == "" {
				ev.Elapsed = 0 // the run's own time
			}
			if ev != want {
				t.Errorf("%s: event %d is %+v, want %+v", tc.name, i, ev, want)
			}
		}
	}
}
