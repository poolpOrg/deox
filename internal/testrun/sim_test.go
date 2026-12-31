package testrun

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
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
	// A copy, where the shrunk run is written (step 7).
	dir := filepath.Join(t.TempDir(), "lostupdate")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("testdata/lostupdate/bank_test.dx")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bank_test.dx"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	// Absolute: the test changes directory before its last runs.
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	run := func(sched []uint64) (*Result, string) {
		t.Helper()
		var out strings.Builder
		res, err := Run(Options{StdRoot: std, Timeout: 30 * time.Second, Sched: sched}, dir, &out)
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
	const panicked = "panic: assertion failed: two deposits of one left a balance of 1"
	rerun := "rerun: deox test -sched=seed:" + m[1] + " " + dir
	for _, want := range []string{panicked, rerun} {
		if !strings.Contains(out, want) {
			t.Errorf("under the seeds 1 to 200: the report lacks %q:\n%s", want, out)
		}
	}
	// Shrunk (step 7) to the switches that lose the update: at most
	// two that run another task than the one readied longest ago,
	// where the run that failed made seven switches in all.
	kept := filepath.Join("testdata", "sched", "keeps_every_deposit", m[1])
	sm := regexp.MustCompile(`(?m)^     shrunk to ([12]) switch(es)? and 0 faults: ` + regexp.QuoteMeta(kept) + `$`).FindStringSubmatch(out)
	if sm == nil {
		t.Errorf("under the seeds 1 to 200: the report lacks the shrunk run, %s:\n%s", kept, out)
	}
	// A failure the schedule decides is shrunk; only one on a thread of
	// C's own is not (TestSimForeignThread).
	if strings.Contains(out, notShrunkLine) {
		t.Errorf("under the seeds 1 to 200: a failure of the schedule's was not shrunk:\n%s", out)
	}
	file := filepath.Join(dir, kept)
	ds, err := readTrace(file)
	if sw, _ := counts(ds); err != nil || sm != nil && strconv.Itoa(sw) != sm[1] {
		t.Errorf("%s: %v, %d switches; want what the report says:\n%v", file, err, sw, ds)
	}
	// The shrunk run is replayed before the test runs, even without
	// -sched, and fails it the same way.
	res, again := run(nil)
	if res.Failed != 1 || !strings.Contains(again, "FAIL keeps_every_deposit (replaying "+kept+")\n") || !strings.Contains(again, panicked) {
		t.Errorf("with %s kept: want it replayed and failing:\n%s", kept, again)
	}
	// The same with the package named relative to another directory, as
	// `deox test std/net/quic` from the repository's root names it: the
	// test binary runs in the package, and the replay must still find
	// the file, not fail with "cannot read" it.
	t.Chdir(filepath.Dir(dir))
	var fromAbove strings.Builder
	res, err = Run(Options{StdRoot: std, Timeout: 30 * time.Second}, filepath.Base(dir), &fromAbove)
	if err != nil {
		t.Fatalf("%v\n%s", err, fromAbove.String())
	}
	if above := fromAbove.String(); res.Failed != 1 || strings.Contains(above, "cannot read") || !strings.Contains(above, "FAIL keeps_every_deposit (replaying "+kept+")\n") || !strings.Contains(above, panicked) {
		t.Errorf("with %s kept, run from %s as %s: want it replayed and failing:\n%s", kept, filepath.Dir(dir), filepath.Base(dir), above)
	}
	if err := os.RemoveAll(filepath.Join(dir, "testdata")); err != nil {
		t.Fatal(err)
	}
	seed, _ := strconv.ParseUint(m[1], 10, 64)
	res, again = run([]uint64{seed})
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
	t.Setenv("DEOX_SCHED_SAVE", "0")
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
	for v, want := range map[string]string{
		"seed:0": "[0]", "seed:4127": "[4127]", "seeds:3": "[1 2 3]",
		"strict": "[] strict", "seeds:2,strict": "[1 2] strict", "strict,seed:5": "[5] strict",
	} {
		got, strict, err := ParseSched(v)
		s := fmtSeeds(got)
		if strict {
			s += " strict"
		}
		if err != nil || s != want {
			t.Errorf("ParseSched(%q) = %v, %v, %v; want %s", v, got, strict, err, want)
		}
	}
	for v, want := range map[string]string{
		"":               "-sched takes seed:N, to run each test under the seed N, or seeds:K, to run it under the seeds 1 to K",
		"seed:x":         "-sched takes seed:N",
		"7":              "-sched takes seed:N",
		"seeds:0":        "-sched=seeds:K runs each test under the seeds 1 to K, K from 1 to 1048576",
		"seeds:-1":       "-sched=seeds:K runs each test under the seeds 1 to K",
		"seeds:2,seed:3": "-sched takes seed:N or seeds:K, strict, or one of each joined by a comma",
		"strict,strict":  "-sched takes seed:N",
		"strict,seeds:0": "-sched=seeds:K runs each test under the seeds 1 to K",
	} {
		if _, _, err := ParseSched(v); err == nil || !strings.Contains(err.Error(), want) {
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
	t.Setenv("DEOX_SCHED_SAVE", "0")
	// A $TMPDIR of this run's own: under the simulator a seed draws the
	// same temporary names on every run, so what one run left in the
	// system's directory would be in the way of the next.
	t.Setenv("TMPDIR", t.TempDir())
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

// TestSimForeign is docs/simulation.md's test of step 6 on C code that
// needs nothing installed: a simulated test that calls abs reports it,
// with how many times, and one that calls nothing does not; under
// strict the first call fails the test, whose rerun keeps strict.
func TestSimForeign(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("DEOX_SCHED_SAVE", "0")
	run := func(opts Options) (*Result, string) {
		t.Helper()
		var out strings.Builder
		opts.StdRoot, opts.Timeout = "../../std", 30*time.Second
		res, err := Run(opts, "testdata/foreign", &out)
		if err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		return res, out.String()
	}
	res, out := run(Options{Sched: seedRange(2)})
	want := "ok   calls_c (2 seeds, "
	i := strings.Index(out, want)
	reported := "\n     simulation: this run called foreign code (abs 41 times): the schedule of its tasks repeats, what the C code did need not\nok   calls_none (2 seeds, "
	if res.Passed != 2 || i < 0 || !strings.Contains(out[i:], reported) || strings.Count(out, "foreign code") != 1 {
		t.Errorf("under the seeds 1 and 2: want both passed, and calls_c alone reported:\n%s", out)
	}
	res, out = run(Options{SchedStrict: true})
	for _, w := range []string{
		"FAIL calls_c (seed 1, ",
		"     panic: this test called foreign code, abs, under -sched=strict: what C code does is outside the simulation, so a seed need not repeat it; run the test without strict, or keep the call out of it (DEOX_SCHED=1)\n",
		"     rerun: deox test -sched=seed:1,strict testdata/foreign\n",
		"ok   calls_none (seed 1, ",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("under strict: the output lacks %q:\n%s", w, out)
		}
	}
	if res.Passed != 1 || res.Failed != 1 {
		t.Errorf("under strict: want 1 passed, 1 failed; got %d, %d", res.Passed, res.Failed)
	}
}

// TestSimForeignThread holds a call into a simulated test from a thread
// of C's own (#2092). Under -sched such a call runs outside the
// simulation, with no task: the cycle it leaves is collected before the
// call returns, a wait in it is refused as a callback's, as without
// -sched, where the call runs as a guest, and a foreign call it makes
// runs; a task it would wake is refused under -sched, the simulator's
// queue being its thread's alone, and woken by a guest without. Before,
// the cycle's release read the running task and the process died
// without a word.
func TestSimForeignThread(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("DEOX_SCHED_SAVE", "0")
	legs := []struct {
		name string
		opts Options
	}{
		{"plain", Options{}},
		{"sched", Options{Sched: seedRange(2)}},
	}
	if runtime.GOOS == "linux" {
		// A C thread's calls and its panic run beside the simulator's
		// thread: neither may touch the simulator's state (its log of
		// foreign calls), which ThreadSanitizer would report.
		legs = append(legs, struct {
			name string
			opts Options
		}{"sched under tsan", Options{Sched: seedRange(2), CFlags: []string{"-fsanitize=thread", "-g"}}})
	}
	for _, leg := range legs {
		var out strings.Builder
		opts := leg.opts
		opts.StdRoot, opts.Timeout = "../../std", 2*time.Minute
		opts.Verbose = true
		res, err := Run(opts, "testdata/foreignthread", &out)
		if err != nil {
			if opts.CFlags != nil && (strings.Contains(err.Error(), "fsanitize") || strings.Contains(err.Error(), "libtsan")) {
				t.Logf("%s: no ThreadSanitizer runtime here: %v", leg.name, err)
				continue
			}
			t.Fatalf("%s: %v\n%s", leg.name, err, out.String())
		}
		got := out.String()
		want := []string{
			"ok   cycle_on_c_thread (",
			"     C's thread made a cycle\n     drop a cycle made on C's thread\n     joined\n",
			// The same on a thread whose stack lies where the prologue
			// check reads a task stack's end: the call's collection runs
			// on the call's task's stack, not the thread's.
			"ok   cycle_on_low_c_stack (",
			"FAIL wait_on_c_thread (",
			"     panic: a callback from C cannot wait: no channel, timer, socket, mutex or task group wait inside it, a mutex the call that made the callback holds among them\n",
			"FAIL offered_to_c_thread (",
			"FAIL start_on_c_thread (",
			"ok   foreign_call_on_c_thread (",
			"     C's thread called C: 42\n     joined\n",
		}
		passed, failed, waits := 3, 3, 2
		if opts.Sched == nil {
			// A guest wakes a task as any thread may, and reads the clock.
			want = append(want,
				"ok   wake_from_c_thread (", "     the parked task got 7\n",
				"ok   busy_c_thread (", "     C's thread: 1999 from C, a case of true\n     the parked task got 9\n",
				"ok   clock_on_c_thread (", "     C's thread read the clock: true\n     joined\n")
			passed += 3
			// A guest starts its task; its wait is a callback's, refused,
			// and its group's drop in the cleanup meets the same refusal,
			// which is not said again (#2334).
			waits++
		} else {
			// The simulator's queue and clock are its thread's alone.
			want = append(want,
				"FAIL wake_from_c_thread (", "     panic: a callback from a thread that is not the program's cannot wake a task under simulation\n",
				"FAIL busy_c_thread (", "     C's thread: 1999 from C, a case of true\n     panic: a callback from a thread that is not the program's cannot wake a task under simulation\n",
				"FAIL clock_on_c_thread (", "     panic: a callback from a thread that is not the program's cannot read the simulated clock under simulation\n",
				"     panic: a callback from a thread that is not the program's cannot start a task under simulation\n")
			failed += 3
			// The launch refused gave its count back: the group's drop
			// waits for nothing, and the row ends in its one panic (#2100).
			if n := strings.Count(got, "cannot start a task under simulation"); n != 1 {
				t.Errorf("%s: want the launch refused once; got %d:\n%s", leg.name, n, got)
			}
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: the output lacks %q:\n%s", leg.name, w, got)
			}
		}
		// The refused wait's waiter was never queued.
		if strings.Contains(got, "a task handed the call a value") || strings.Contains(got, "C's thread got") {
			t.Errorf("%s: a task handed a refused wait a value:\n%s", leg.name, got)
		}
		if n := strings.Count(got, "panic: a callback from C cannot wait"); n != waits {
			t.Errorf("%s: want the callback's wait refused %d times; got %d:\n%s", leg.name, waits, n, got)
		}
		if strings.Contains(got, "ThreadSanitizer") {
			t.Errorf("%s: ThreadSanitizer reports:\n%s", leg.name, got)
		}
		// A panic on a thread of C's own is no schedule's: it is not
		// shrunk, which replayed each such failure 300 times and took
		// minutes (#2104's run 51017271742).
		if opts.Sched != nil {
			if n := strings.Count(got, notShrunkLine); n != failed {
				t.Errorf("%s: want %d failures not shrunk, saying so; got %d:\n%s", leg.name, failed, n, got)
			}
		}
		if res.Passed != passed || res.Failed != failed {
			t.Errorf("%s: want %d passed, %d failed; got %d, %d:\n%s", leg.name, passed, failed, res.Passed, res.Failed, got)
		}
	}
}

// TestSimCThreadLine pins runSimulated's cThreadLine to the runtime
// that prints it (deox.c, dx_sim_report): reworded there, a panic on a
// thread of C's own would be shrunk again, replay after replay, as it
// was before (#2104's run 51017271742).
func TestSimCThreadLine(t *testing.T) {
	src, err := os.ReadFile("../cgen/runtime/deox.c")
	if err != nil {
		t.Fatal(err)
	}
	if want := cThreadPrefix + "%llu, " + cThreadLine + "\\n"; !strings.Contains(string(src), want) {
		t.Errorf("deox.c no longer prints %q: change cThreadPrefix and cThreadLine with it", want)
	}
}

// TestSimCThreadSentence: a failure the schedule decides is shrunk
// even when the test prints, itself, the sentence the runtime puts in
// a C thread's report: only the runtime's own line, which begins
// "simulation: DEOX_SCHED=", says the panic was on a thread of C's own.
// testdata/lostupdate's test, printing the sentence first.
func TestSimCThreadSentence(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("DEOX_WORKERS", "1")
	t.Setenv("DEOX_SCHED_SAVE", "0")
	dir := filepath.Join(t.TempDir(), "sentence")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("testdata/lostupdate/bank_test.dx")
	if err != nil {
		t.Fatal(err)
	}
	const head = "@test fn keeps_every_deposit() {\n"
	if !bytes.Contains(src, []byte(head)) {
		t.Fatalf("testdata/lostupdate/bank_test.dx has no %q", head)
	}
	src = bytes.Replace(src, []byte(head), []byte(head+"    println(\""+cThreadLine+"\")\n"), 1)
	if err := os.WriteFile(filepath.Join(dir, "bank_test.dx"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second, Sched: seedRange(200)}, dir, &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	got := out.String()
	if res.Failed != 1 || !strings.Contains(got, cThreadLine) {
		t.Fatalf("want the test failed under one seed, its output printing the sentence:\n%s", got)
	}
	if strings.Contains(got, notShrunkLine) {
		t.Errorf("a failure of the schedule's, which printed the sentence, was not shrunk:\n%s", got)
	}
}

// TestSimCoverClock: under -sched and -cover, a panic that reads the
// clock (testdata/coverclock, past the 10000 reads a task may make
// without parking) fails, saying why, and does not hang: the coverage
// flush names its profile by the system's clock, not the simulated one,
// whose read could panic again while the flush held its lock (#2113).
func TestSimCoverClock(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("DEOX_SCHED_SAVE", "0")
	var out strings.Builder
	res, err := Run(Options{StdRoot: "../../std", Timeout: 20 * time.Second, Sched: seedRange(1), Cover: true}, "testdata/coverclock", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	got := out.String()
	if strings.Contains(got, "timed out") {
		t.Fatalf("the panic's coverage flush hung:\n%s", got)
	}
	if res.Failed != 1 || !strings.Contains(got, "panic: this task reads the clock 10000 times without parking") {
		t.Errorf("want the test failed with the clock's refusal, once:\n%s", got)
	}
	if n := strings.Count(got, "panic: "); n != 1 {
		t.Errorf("want one panic, got %d:\n%s", n, got)
	}
}

// TestSimAtomicRace is docs/simulation.md's test of step 8: two tasks
// that increment an AtomicInt by a load and a store, with no park
// between them, pass on one worker of the hosted scheduler and lose an
// increment under some seed of 1 to 200, which a yield point between
// the load and the store makes possible; that seed fails again alone.
func TestSimAtomicRace(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("DEOX_WORKERS", "1")
	t.Setenv("DEOX_SCHED_SAVE", "0")
	const dir = "testdata/atomicrace"
	run := func(sched []uint64) (*Result, string) {
		t.Helper()
		var out strings.Builder
		res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second, Sched: sched}, dir, &out)
		if err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		return res, out.String()
	}
	if res, out := run(nil); res.Passed != 1 {
		t.Fatalf("without -sched: want the test passed:\n%s", out)
	}
	res, out := run(seedRange(200))
	m := regexp.MustCompile(`(?m)^FAIL keeps_every_increment \(seed ([0-9]+) of 200, `).FindStringSubmatch(out)
	if res.Failed != 1 || m == nil || !strings.Contains(out, "panic: assertion failed: two tasks of fifty increments left ") {
		t.Fatalf("under the seeds 1 to 200: want an increment lost under one, named:\n%s", out)
	}
	seed, _ := strconv.ParseUint(m[1], 10, 64)
	if res, again := run([]uint64{seed}); res.Failed != 1 || !strings.Contains(again, "FAIL keeps_every_increment (seed "+m[1]+", ") {
		t.Errorf("under the seed it reported, %d: want the same failure:\n%s", seed, again)
	}
}
