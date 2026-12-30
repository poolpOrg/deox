package testrun

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// A batch (#2203) runs a package's plain tests in one process, one
// after another, where each used to be a process of its own: on a
// phone's simulator a launch costs half a second, far more than most
// tests. The test binary's --run-batch KEY NAME... (dx_test_batch,
// deox.c) runs the names in order and writes a line on its standard
// error before and after each,
//
//	\x1edeox-test KEY start NAME
//	\x1edeox-test KEY end NAME RC NS
//
// RC the test's exit code and NS its own time in nanoseconds, and
// after a test whose end leaves the process unfit for the rest (one
// that made os.notify heard, which turns the deadlock check off),
//
//	\x1edeox-test KEY break NAME WHY
//
// and stops. KEY is made at random for each launch (batchLaunch), and
// the binary takes it out of its arguments before any of the package's
// code runs (dx_test_batch_key): a test cannot write a line of the
// runtime's, and one it writes, its end line forged to pass, is its
// output (#2219). The key is an argument, not a descriptor of its own
// or a variable: simctl and adb carry a process's arguments and its two
// streams to the device and back, and nothing else this needs. runBatch reads the lines as they come and gives each test
// the verdict a process of its own would give it; a test that ends the
// process (a panic, a signal, an exit, a timeout) has the process's
// verdict, and the names after it are run in another launch.

const batchMark = "\x1edeox-test "

// newBatchKey is a launch's key: 128 random bits in hex.
func newBatchKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// batchGrace is how long the pipe is read after the process ended:
// what is left in it, unless a child the test started holds it open.
var batchGrace = 2 * time.Second

// testBatch reads DEOX_TEST_BATCH: 0 is a process per test; 1 a batch
// in the tests' order; reverse a batch from the last test to the first,
// for a run that looks for a test that passes only after another; unset
// or empty, def: a batch on a phone's simulator or device, a process per
// test on this machine.
func testBatch(def bool) (on, reverse bool, err error) {
	switch v := os.Getenv("DEOX_TEST_BATCH"); v {
	case "":
		return def, false, nil
	case "0":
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
// own under DEOX_TEST_BATCH, or "" when they may share one:
//
//   - coverage, whose profile each process writes under its test's name;
//   - a sanitizer in the C flags: LeakSanitizer reports at the end of
//     the process, which in a batch is after the last test, and a
//     report there cannot be pinned on one test;
//   - a package-level binding in the package's own files whose value
//     can change while the tests run (bindingMayChange), which a test
//     may change and the next find changed, where each test of a
//     process of its own finds it as the initialiser left it;
//   - one of a package the tests import that the batch cannot set back
//     before each test to what the initialisers left in it
//     (importedRefusal): a let mut that is no number, bool or rune or an
//     array or struct of them, or that @export or @section gives a host
//     (cgen.BatchResets, which the test main copies aside and back), or
//     a let that holds state that changes (#2263). std/log's level and
//     stamps and internal/frames' buffer are set back (TestStdBatchState).
func batchRefusal(opts Options, info *checker.Info) string {
	if opts.Cover {
		return "coverage"
	}
	for _, f := range opts.CFlags {
		if strings.HasPrefix(f, "-fsanitize") {
			return "the sanitizer " + f
		}
	}
	if len(info.Packages) == 0 {
		return ""
	}
	pkg := info.Packages[len(info.Packages)-1]
	for _, d := range info.Decls[pkg] {
		if d.Var == nil {
			continue
		}
		if d.Var.Mutable {
			return "the package-level let mut " + d.Var.Name()
		}
		if what := bindingMayChange(d.Var.Type); what != "" {
			return "the package-level let " + d.Var.Name() + ", which holds " + what
		}
	}
	return importedRefusal(info)
}

// importedRefusal is batchRefusal's reading of the packages the tests
// import, the package under test left out: "" when each binding of
// theirs that can change is one the batch sets back before each test
// (cgen.BatchResets).
func importedRefusal(info *checker.Info) string {
	if len(info.Packages) == 0 {
		return ""
	}
	own := info.Packages[len(info.Packages)-1]
	reset := map[*types.Var]bool{}
	for _, v := range cgen.BatchResets(info) {
		reset[v] = true
	}
	for _, p := range info.Packages {
		if p == own {
			continue
		}
		for _, d := range info.Decls[p] {
			if d.Var == nil {
				continue
			}
			if d.Var.Mutable && !reset[d.Var] {
				return "the package-level let mut " + d.Var.Name() + " of " + p.Path + ", which the batch cannot set back"
			}
			if what := bindingMayChange(d.Var.Type); !d.Var.Mutable && what != "" {
				return "the package-level let " + d.Var.Name() + " of " + p.Path + ", which holds " + what
			}
		}
	}
	return ""
}

// bindingMayChange says what a package-level let of type t holds that
// can change through it, "" when nothing can. It reads t through its
// arrays, tuples, struct and enum fields, named types and their type
// arguments (constants and units left out), ref T, an immutable handle
// to its T, and Secret[T], which is its T; and finds:
//
//   - a channel, which a send or a receive changes;
//   - a builtin handle (a @builtin type, opaque to the language) to
//     state that changes: sync's Mutex, AtomicInt and WaitGroup, an
//     os.File, a net Conn, Listener or Udp socket, a child process, a
//     reader, the simulator's network, and any builtin not known to be
//     a plain value (List, Map, Simd, Mask and sync.Frozen are: a
//     package-level one is frozen at its initialiser);
//   - a closure, whose captures this cannot see;
//   - a shared T, whose object any holder may change, a raw pointer, a
//     slice or a borrow, and an interface value, whose box this cannot
//     see into: the checker refuses each at package level, where every
//     task can reach the value (SPEC §6.3), and they are read here for
//     a type that holds one all the same.
//
// A type with a destructor of its own is read by its fields: its drop
// runs at the end of the process, after every test, in a batch as
// alone.
func bindingMayChange(t types.Type) string {
	return mayChange(t, map[*types.Named]bool{})
}

// plainBuiltins are the builtin types whose values do not change once
// made, by package and name.
var plainBuiltins = map[string]bool{
	"prelude.List": true, "prelude.Map": true, "prelude.Simd": true, "prelude.Mask": true,
	"sync.Frozen": true,
}

func mayChange(t types.Type, seen map[*types.Named]bool) string {
	switch x := t.(type) {
	case *types.Chan:
		return "a channel, " + x.String()
	case *types.Ref:
		if x.Mut {
			return "a shared handle, " + x.String()
		}
		return mayChange(x.Elem, seen)
	case *types.Ptr, *types.Slice:
		return "a pointer, " + t.String()
	case *types.Interface:
		return "an interface value, " + t.String()
	case *types.Signature:
		if !x.Plain {
			return "a closure, " + x.String()
		}
		return ""
	case *types.Array:
		return mayChange(x.Elem, seen)
	case *types.Tuple:
		for _, e := range x.Elems {
			if w := mayChange(e, seen); w != "" {
				return w
			}
		}
		return ""
	case *types.Struct:
		for _, f := range x.Fields {
			if w := mayChange(f.Type, seen); w != "" {
				return w
			}
		}
		return ""
	case *types.Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if w := mayChange(f.Type, seen); w != "" {
					return w
				}
			}
		}
		return ""
	case *types.Named:
		if seen[x] {
			return ""
		}
		seen[x] = true
		for _, a := range x.Args {
			switch a.(type) {
			case *types.ConstValue, *types.UnitArg:
				continue
			}
			if w := mayChange(a, seen); w != "" {
				return w
			}
		}
		if x.Attrs["builtin"] {
			key := x.Obj.Name()
			if x.Obj.Pkg != nil {
				key = x.Obj.Pkg.Name + "." + key
			}
			if plainBuiltins[key] {
				return ""
			}
			return x.String() + ", a handle to state that changes"
		}
		return mayChange(x.Underlying(), seen)
	}
	return ""
}

// chunkNames splits names, in their order, into runs whose names take
// at most most bytes with a space after each, for a launch that cannot
// carry more (adb); a name longer than most is a run of its own; most 0
// is one run.
func chunkNames(names []string, most int) [][]string {
	if most <= 0 || len(names) == 0 {
		return [][]string{names}
	}
	var chunks [][]string
	var cur []string
	size := 0
	for _, n := range names {
		if len(cur) > 0 && size+len(n)+1 > most {
			chunks = append(chunks, cur)
			cur, size = nil, 0
		}
		cur = append(cur, n)
		size += len(n) + 1
	}
	return append(chunks, cur)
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
// Options.Exec) with --run-batch and a key, in dir with env, each test timed out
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
	key, err := newBatchKey()
	if err != nil {
		return []batchResult{{name: names[0], failed: true, output: []byte(err.Error() + "\n")}}
	}
	mark := []byte(batchMark + key + " ")
	args := append(append(append([]string{}, argv[1:]...), "--run-batch", key), names...)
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
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer r.Close()
		br := bufio.NewReader(r)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 {
				select {
				case events <- batchEvent{line: line}:
				case <-done:
					return
				}
			}
			if err != nil {
				select {
				case events <- batchEvent{eof: true}:
				case <-done:
				}
				return
			}
		}
	}()
	// The process's end, apart from the pipe's: a child it started may
	// hold the pipe open after it, and the pipe is then read for
	// batchGrace more and no longer (values' review of #2206).
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	var waitErr error
	waited := false
	var grace <-chan time.Time

	var results []batchResult
	var output bytes.Buffer // the current test's, or before the first start line
	next := 0               // the index in names of the test expected to start next
	running := false
	var started time.Time
	// The launch is timed out of a test as in one: the package's
	// initialisers before the first start line, and the end of the
	// process after an end line, are what a process of its own spends
	// under --run's timeout too (main's and values' reviews of #2206).
	timer := time.After(timeout)
	stopped := false // a break line: the process ends of its own accord
	// rearm times the launch out from now, but once the process has
	// ended: nothing is left to time out then, and the pipe is read for
	// batchGrace alone. Its end and a line it wrote may be ready at
	// once, and the end may be seen first; the line armed the timeout
	// again, and a test whose child held the pipe read as timed out
	// when the timeout came before the grace (main's arm64 job on
	// e3ee9e758, childexit_t).
	rearm := func() {
		if !waited {
			timer = time.After(timeout)
		}
	}
	timedOut := false
read:
	for {
		var ev batchEvent
		select {
		case ev = <-events:
		case <-timer:
			timedOut = true
			cmd.Process.Kill()
			timer = nil
			continue
		case waitErr = <-exited:
			// The process has ended: nothing is left to time out, and
			// what is left in the pipe is read until its end or for
			// batchGrace.
			waited, exited, timer = true, nil, nil
			grace = time.After(batchGrace)
			continue
		case <-grace:
			break read
		}
		if ev.eof {
			break
		}
		line := ev.line
		// The runtime writes its lines after what the test wrote, which
		// may not end in a newline: a print("x") puts the mark in the
		// middle of the line, after the test's own bytes (main's and
		// values' reviews of #2206).
		if k := bytes.Index(line, mark); k > 0 {
			output.Write(line[:k])
			line = line[k:]
		}
		f := strings.Fields(string(bytes.TrimPrefix(line, mark)))
		switch {
		case !bytes.HasPrefix(line, mark):
			output.Write(line)
		case !running && !stopped && next < len(names) && len(f) == 2 && f[0] == "start" && f[1] == names[next]:
			running, started = true, time.Now()
			rearm()
			// What came before the first test's line (the inits') is
			// that test's, as it is in a process of its own; what came
			// between an end line and this start is the test that ended,
			// written to standard output before its end line but carried
			// after it (simctl and adb pass the two streams apart).
			if next > 0 {
				if output.Len() > 0 {
					last := &results[len(results)-1]
					last.output = append(last.output, output.Bytes()...)
				}
				output.Reset()
			}
		case running && len(f) == 4 && f[0] == "end" && f[1] == names[next]:
			rc, err1 := strconv.Atoi(f[2])
			ns, err2 := strconv.ParseInt(f[3], 10, 64)
			if err1 != nil || err2 != nil {
				output.Write(line)
				continue
			}
			results = append(results, batchResult{
				name:    names[next],
				output:  append([]byte(nil), output.Bytes()...),
				elapsed: time.Duration(ns).Round(time.Millisecond),
				failed:  rc != 0,
			})
			output.Reset()
			running = false
			rearm()
			next++
		case !running && len(f) >= 2 && f[0] == "break" && next > 0 && f[1] == names[next-1]:
			stopped = true
		default:
			// A line with the key that is none of the above: kept, as
			// the test's.
			output.Write(line)
		}
	}
	// The reader may still wait on a pipe that a child holds: closing
	// it here ends that read, the pipe going through the poller (main's
	// review of #2209).
	r.Close()
	if !waited {
		waitErr = <-exited
	}
	switch {
	case running || len(results) == 0:
		// The test that was running, or the first that never started,
		// has the verdict of the process that ended under it: the
		// initialisers' timeout is the first test's, as under --run.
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
	default:
		last := &results[len(results)-1]
		// Written after the last end line, before the process ended:
		// the last test's.
		last.output = append(last.output, output.Bytes()...)
		switch {
		case timedOut:
			// The process did not end after the test's end line, nor
			// start the next: under --run, that test's process would
			// not have ended either.
			last.failed, last.timedOut = true, true
		case waitErr != nil:
			// The process failed after the test's end line: at its end,
			// as LeakSanitizer's exit does, or between two tests. Under
			// --run that is the test's own process failing (values'
			// review of #2206).
			last.failed = true
			last.died = diedOf(waitErr, last.output)
		}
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
