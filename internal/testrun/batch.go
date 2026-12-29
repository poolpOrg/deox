package testrun

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/poolpOrg/deox/internal/checker"
)

// A batch (#2203) runs a package's plain tests in one process, one
// after another, where each used to be a process of its own: on a
// phone's simulator a launch costs half a second, far more than most
// tests. The test binary's --run-batch NAME... (dx_test_batch, deox.c)
// runs the names in order and writes a line on its standard error
// before and after each,
//
//	\x1edeox-test start NAME
//	\x1edeox-test end NAME RC NS
//
// RC the test's exit code and NS its own time in nanoseconds, and
// after a test whose end leaves the process unfit for the rest (one
// that made os.notify heard, which turns the deadlock check off),
//
//	\x1edeox-test break NAME WHY
//
// and stops. runBatch reads the lines as they come and gives each test
// the verdict a process of its own would give it; a test that ends the
// process (a panic, a signal, an exit, a timeout) has the process's
// verdict, and the names after it are run in another launch.

const batchMark = "\x1edeox-test "

// testBatch reads DEOX_TEST_BATCH: unset, empty or 0 is a process per
// test, as without it; 1 a batch in the tests' order; reverse a batch
// from the last test to the first, for a run that looks for a test that
// passes only after another.
func testBatch() (on, reverse bool, err error) {
	switch v := os.Getenv("DEOX_TEST_BATCH"); v {
	case "", "0":
		return false, false, nil
	case "1":
		return true, false, nil
	case "reverse":
		return true, true, nil
	default:
		return false, false, fmt.Errorf("DEOX_TEST_BATCH is 0, 1 or reverse, not %q", v)
	}
}

// batchRefusal says why a package's tests each keep a process of their
// own under DEOX_TEST_BATCH, or "" when they may share one: coverage,
// whose profile each process writes under its test's name, and a
// package-level let mut in the package's own files, which its tests
// may each assign and expect to find as its initialiser left it. A
// let mut of an imported package (std/log's) is not looked for: a run
// of the tests both ways and reversed (#2203's) is what shows a package
// that needs it.
func batchRefusal(opts Options, info *checker.Info) string {
	if opts.Cover {
		return "coverage"
	}
	if len(info.Packages) == 0 {
		return ""
	}
	pkg := info.Packages[len(info.Packages)-1]
	for _, d := range info.Decls[pkg] {
		if d.Var != nil && d.Var.Mutable {
			return "the package-level let mut " + d.Var.Name()
		}
	}
	return ""
}

// batchResult is one test's verdict in a batch.
type batchResult struct {
	name     string
	output   []byte // what it wrote, both streams, without the batch's lines
	elapsed  time.Duration
	failed   bool
	timedOut bool
	died     string // diedOf's line, for a test that ended the process by a signal
}

// runBatch runs names through argv (the test binary, after any of
// Options.Exec) with --run-batch, in dir with env, each test timed out
// after timeout from its start line, and returns a verdict per name in
// order.
func runBatch(argv []string, dir string, env []string, names []string, timeout time.Duration) []batchResult {
	var results []batchResult
	for len(names) > 0 {
		got := batchLaunch(argv, dir, env, names, timeout)
		results = append(results, got...)
		names = names[len(got):]
	}
	return results
}

// batchEvent is a line the test binary wrote, or the end of its
// output.
type batchEvent struct {
	line []byte
	eof  bool
}

// batchLaunch is one launch: the verdicts of the tests it ran, at
// least one, the first of names among them.
func batchLaunch(argv []string, dir string, env []string, names []string, timeout time.Duration) []batchResult {
	args := append(append(append([]string{}, argv[1:]...), "--run-batch"), names...)
	cmd := exec.Command(argv[0], args...)
	cmd.Dir = dir
	cmd.Env = env
	r, w, err := os.Pipe()
	if err != nil {
		return []batchResult{{name: names[0], failed: true, output: []byte(err.Error() + "\n")}}
	}
	// One pipe for both streams: a line on standard error is in order
	// with what the test wrote before it, once standard output is
	// flushed, which the runtime does before each of its lines.
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		r.Close()
		w.Close()
		return []batchResult{{name: names[0], failed: true, output: []byte(err.Error() + "\n")}}
	}
	w.Close()
	events := make(chan batchEvent, 64)
	go func() {
		br := bufio.NewReader(r)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 {
				events <- batchEvent{line: line}
			}
			if err != nil {
				events <- batchEvent{eof: true}
				r.Close()
				return
			}
		}
	}()

	var results []batchResult
	var output bytes.Buffer // the current test's, or before the first start line
	next := 0               // the index in names of the test expected to start next
	running := false
	var started time.Time
	var timer <-chan time.Time
	stopped := false // a break line: the process ends of its own accord
	timedOut := false
	for {
		var ev batchEvent
		select {
		case ev = <-events:
		case <-timer:
			timedOut = true
			cmd.Process.Kill()
			timer = nil
			continue
		}
		if ev.eof {
			break
		}
		f := strings.Fields(strings.TrimPrefix(string(ev.line), batchMark))
		switch {
		case !bytes.HasPrefix(ev.line, []byte(batchMark)):
			output.Write(ev.line)
		case !running && !stopped && next < len(names) && len(f) == 2 && f[0] == "start" && f[1] == names[next]:
			running, started = true, time.Now()
			timer = time.After(timeout)
			// What came before the first test's line (the inits') is
			// that test's, as it is in a process of its own.
			if next > 0 {
				output.Reset()
			}
		case running && len(f) == 4 && f[0] == "end" && f[1] == names[next]:
			rc, err1 := strconv.Atoi(f[2])
			ns, err2 := strconv.ParseInt(f[3], 10, 64)
			if err1 != nil || err2 != nil {
				output.Write(ev.line)
				continue
			}
			results = append(results, batchResult{
				name:    names[next],
				output:  append([]byte(nil), output.Bytes()...),
				elapsed: time.Duration(ns).Round(time.Millisecond),
				failed:  rc != 0,
			})
			output.Reset()
			running, timer = false, nil
			next++
		case !running && len(f) >= 2 && f[0] == "break" && next > 0 && f[1] == names[next-1]:
			stopped = true
		default:
			// A test that writes the marker itself: its own output.
			output.Write(ev.line)
		}
	}
	waitErr := cmd.Wait()
	if running || len(results) == 0 {
		// The test that was running, or the first that never started,
		// has the verdict of the process that ended under it.
		res := batchResult{name: names[next], output: output.Bytes(), timedOut: timedOut}
		if running {
			res.elapsed = time.Since(started).Round(time.Millisecond)
		}
		switch {
		case timedOut:
			res.failed = true
		case waitErr != nil:
			res.failed = true
			res.died = diedOf(waitErr, output.Bytes())
		case !running:
			// The binary exited 0 without starting the test.
			res.failed = true
		}
		results = append(results, res)
	} else if output.Len() > 0 {
		// Written after the last end line, before the process ended:
		// the last test's.
		last := &results[len(results)-1]
		last.output = append(last.output, output.Bytes()...)
	}
	return results
}

// reportBatch writes each verdict as Run writes a test's, and counts
// it.
func reportBatch(results []batchResult, timeout time.Duration, verbose bool, res *Result, out io.Writer) {
	for _, r := range results {
		switch {
		case r.timedOut:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (timed out after %s)\n", r.name, timeout)
		case r.failed:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (%s)\n", r.name, r.elapsed)
		default:
			res.Passed++
			fmt.Fprintf(out, "ok   %s (%s)\n", r.name, r.elapsed)
		}
		if r.failed || verbose {
			for _, line := range strings.Split(strings.TrimRight(string(r.output), "\n"), "\n") {
				if line != "" {
					fmt.Fprintf(out, "     %s\n", line)
				}
			}
		}
		if r.died != "" {
			fmt.Fprintf(out, "     %s\n", r.died)
		}
	}
}
