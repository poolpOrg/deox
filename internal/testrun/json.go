package testrun

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"time"
)

// Event is one line of `deox test -json`: what became of a test, or,
// with no Test, of the package as a whole. The names and the values of
// Action are those of `go test -json`, so that what reads the one reads
// the other; a test gets one event, when it has ended.
type Event struct {
	// Action is "pass" or "fail"; for a package also "skip", when it
	// has no tests or none that this target can run.
	Action string
	// Package is the directory the tests were run in, as it was given.
	Package string
	// Test is the test's name, as the report writes it; empty in the
	// package's own event, which is the last.
	Test string `json:",omitempty"`
	// Elapsed is the time the test took, in seconds; for the package,
	// the time of the whole run, its build included.
	Elapsed float64
	// Output is what a test that failed printed, a line each, and
	// what any test printed under -v. For the package it is what the
	// run said that belongs to no test: the compiler's errors when the
	// package does not build, a warning, a coverage figure.
	Output string `json:",omitempty"`
}

// JSONWriter turns the report Run writes into events: pass it to Run
// as its writer, then Close it with the error Run returned. Every path
// of Run reports in the same lines (`ok   NAME (TIME)`, `FAIL NAME
// (TIME)`, a test's output indented under it, and a last line that
// counts), so the events are read from those lines rather than
// raised in each path.
type JSONWriter struct {
	enc   *json.Encoder
	pkg   string
	start time.Time
	line  bytes.Buffer // what was written since the last newline
	cur   *Event       // the test whose output lines may follow
	rest  strings.Builder
	tests int
	fail  bool
}

// NewJSONWriter returns a writer that reports the tests of pkg on w.
func NewJSONWriter(w io.Writer, pkg string) *JSONWriter {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return &JSONWriter{enc: enc, pkg: pkg, start: time.Now()}
}

var (
	jsonResult  = regexp.MustCompile(`^(ok  |FAIL) (.+) \(([^()]*)\)$`)
	jsonSummary = regexp.MustCompile(`^(?:ok|FAIL): [^,]*passed(?:, [0-9]+ failed)?(?:, (.*))?$`)
)

func (j *JSONWriter) Write(p []byte) (int, error) {
	for _, b := range p {
		if b != '\n' {
			j.line.WriteByte(b)
			continue
		}
		j.take(j.line.String())
		j.line.Reset()
	}
	return len(p), nil
}

// take reads one line of the report.
func (j *JSONWriter) take(line string) {
	if m := jsonResult.FindStringSubmatch(line); m != nil {
		j.flush()
		ev := &Event{Action: "pass", Package: j.pkg, Test: m[2]}
		if m[1] == "FAIL" {
			ev.Action, j.fail = "fail", true
		}
		// The time is the last thing in the parentheses: after the
		// count of a fuzz function's inputs, or after "timed out
		// after", which is said in the output as well.
		last := m[3]
		if i := strings.LastIndex(last, ", "); i >= 0 {
			last = last[i+2:]
		}
		if d, ok := strings.CutPrefix(last, "timed out after "); ok {
			last = d
			ev.Output = m[3] + "\n"
		}
		if d, err := time.ParseDuration(last); err == nil {
			ev.Elapsed = d.Seconds()
		}
		j.cur = ev
		j.tests++
		return
	}
	if out, ok := strings.CutPrefix(line, "     "); ok && j.cur != nil {
		j.cur.Output += out + "\n"
		return
	}
	j.flush()
	if m := jsonSummary.FindStringSubmatch(line); m != nil {
		// The count is in the events; a figure after it is kept.
		if m[1] != "" {
			j.rest.WriteString(m[1] + "\n")
		}
		return
	}
	if strings.HasPrefix(line, "FAIL") {
		j.fail = true
	}
	if line != "" {
		j.rest.WriteString(line + "\n")
	}
}

// flush writes the event of the test whose output has ended.
func (j *JSONWriter) flush() {
	if j.cur != nil {
		j.enc.Encode(j.cur)
		j.cur = nil
	}
}

// Close writes the package's event, the last: "fail" when a test
// failed or err, the error Run returned, is not nil, "skip" when no
// test was run, "pass" otherwise.
func (j *JSONWriter) Close(err error) {
	if j.line.Len() > 0 {
		j.take(j.line.String())
		j.line.Reset()
	}
	j.flush()
	ev := Event{Action: "pass", Package: j.pkg, Elapsed: time.Since(j.start).Round(time.Millisecond).Seconds(), Output: j.rest.String()}
	switch {
	case err != nil:
		ev.Action = "fail"
		ev.Output += err.Error() + "\n"
	case j.fail:
		ev.Action = "fail"
	case j.tests == 0:
		ev.Action = "skip"
	}
	j.enc.Encode(ev)
}
