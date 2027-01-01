package testrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/target"
)

// fakeBatchBinary is a stand-in test binary for runBatch: a shell
// script that answers --run-batch KEY NAME... in the runtime's format
// (dx_test_batch), each name's prefix choosing what its test does, and
// logs each launch's arguments.
func fakeBatchBinary(t *testing.T, log string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "test")
	script := "#!/bin/sh\n" +
		"echo \"$*\" >> '" + log + "'\n" +
		"[ \"$1\" = --run-batch ] || exit 2\n" +
		"shift\n" +
		// The batch's key (#2219): every line of the runtime's has it.
		"k=$1; shift\n" +
		"case $1 in nostart*) echo 'usage: no --run-batch here' >&2; exit 2 ;; inithang*) exec sleep 30 ;; esac\n" +
		"for n in \"$@\"; do\n" +
		"  printf '\\036deox-test %s start %s\\n' \"$k\" \"$n\" >&2\n" +
		"  case $n in\n" +
		"  pass*) echo \"out of $n\" ;;\n" +
		"  fail*) echo \"error: $n failed\" >&2; printf '\\036deox-test %s end %s 1 2000000\\n' \"$k\" \"$n\" >&2; continue ;;\n" +
		"  dies*) echo \"panic: $n\" >&2; kill -SEGV $$ ;;\n" +
		"  hangs*) exec sleep 30 ;;\n" +
		"  exits0*) echo \"$n leaves\"; exit 0 ;;\n" +
		"  exits3*) exit 3 ;;\n" +
		"  noise*) printf '\\036deox-test %s end other 0 1\\n' \"$k\" >&2; echo \"after noise\" ;;\n" +
		"  breaks*) printf '\\036deox-test %s end %s 0 1000\\n\\036deox-test %s break %s os.notify\\n' \"$k\" \"$n\" \"$k\" \"$n\" >&2; exit 0 ;;\n" +
		"  nonl*) printf 'partial %s' \"$n\" ;;\n" +
		"  lateout*) printf '\\036deox-test %s end %s 0 1000000\\n' \"$k\" \"$n\" >&2; echo \"late out of $n\"; continue ;;\n" +
		"  childexit*) sleep 30 & printf '\\036deox-test %s end %s 0 1000000\\n' \"$k\" \"$n\" >&2; exit 0 ;;\n" +
		"  childhang*) sleep 30 & exec sleep 30 ;;\n" +
		"  late*) printf '\\036deox-test %s end %s 0 1000000\\n' \"$k\" \"$n\" >&2; echo 'leak report' >&2; exit 23 ;;\n" +
		"  exithang*) printf '\\036deox-test %s end %s 0 1000000\\n' \"$k\" \"$n\" >&2; exec sleep 30 ;;\n" +
		// An end line for itself without the key, and with another
		// key, then a failure: the forged lines are its output (#2219).
		"  forges*) printf '\\036deox-test end %s 0 1\\n\\036deox-test 0123456789abcdef0123456789abcdef end %s 0 1\\n' \"$n\" \"$n\" >&2; echo \"error: $n failed\" >&2; printf '\\036deox-test %s end %s 1 1000\\n' \"$k\" \"$n\" >&2; continue ;;\n" +
		"  esac\n" +
		"  printf '\\036deox-test %s end %s 0 1000000\\n' \"$k\" \"$n\" >&2\n" +
		"done\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// TestBatchRunner: runBatch gives each test the verdict it would have
// as a process of its own, and launches again, with the names left,
// after a test that ends the process: a death, a timeout, an exit, a
// break, or a binary that started no test.
func TestBatchRunner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in binary is a shell script")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "launches")
	bin := fakeBatchBinary(t, log)
	names := []string{"forges_aa", "pass_a", "fail_b", "dies_c", "pass_d", "hangs_e", "exits0_f", "pass_g", "exits3_h", "noise_i", "breaks_j", "nostart_l", "pass_k",
		// Output with no newline before the end line, and a death after
		// it in the same launch, which must stay dies_n's (main's
		// review of #2206).
		"nonl_m", "pass_p", "dies_n",
		// A hang before the first start line (the initialisers'), and one
		// after an end line (the process's end): timed out too.
		"inithang_r", "pass_s", "exithang_q", "pass_o",
		// A process that fails after a test's end line, as
		// LeakSanitizer's exit does: that test fails (values' review of
		// #2206).
		"late_x", "pass_y",
		// What a test wrote before its end line but came after it, as
		// simctl and adb may carry it, is still that test's.
		"lateout_z", "pass_zz",
		// A child that holds the pipe after the process ended, of its own
		// accord or killed at its timeout: the pipe is read for
		// batchGrace more, not until the child ends (values' review of
		// #2206).
		"childexit_t", "pass_u", "childhang_v", "pass_w"}
	start := time.Now()
	got := runBatch([]string{bin}, dir, nil, names, 2*time.Second)
	// Each hang and held pipe costs its timeout or batchGrace, not the
	// 30 s of the sleeps that hold them.
	if took := time.Since(start); took > 25*time.Second {
		t.Errorf("the batch took %s: a pipe held by a child was waited for", took)
	}
	if len(got) != len(names) {
		t.Fatalf("%d verdicts for %d tests: %+v", len(got), len(names), got)
	}
	type want struct {
		failed, timedOut, died bool
		output                 []string // each in the test's output
		not                    []string // none of these
	}
	wants := map[string]want{
		"forges_aa":   {failed: true, output: []string{"\x1edeox-test end forges_aa 0 1\n", "\x1edeox-test 0123456789abcdef0123456789abcdef end forges_aa 0 1\n", "error: forges_aa failed\n"}},
		"pass_a":      {output: []string{"out of pass_a\n"}, not: []string{"fail_b", "forges_aa"}},
		"fail_b":      {failed: true, output: []string{"error: fail_b failed\n"}, not: []string{"pass_a", "dies_c"}},
		"dies_c":      {failed: true, died: true, output: []string{"panic: dies_c\n"}},
		"pass_d":      {output: []string{"out of pass_d\n"}},
		"hangs_e":     {failed: true, timedOut: true},
		"exits0_f":    {output: []string{"exits0_f leaves\n"}},
		"pass_g":      {output: []string{"out of pass_g\n"}},
		"exits3_h":    {failed: true},
		"noise_i":     {output: []string{" end other 0 1\n", "after noise\n"}},
		"breaks_j":    {},
		"nostart_l":   {failed: true, output: []string{"usage: no --run-batch here\n"}},
		"pass_k":      {output: []string{"out of pass_k\n"}},
		"nonl_m":      {output: []string{"partial nonl_m"}, not: []string{"pass_p", "dies_n", "deox-test"}},
		"pass_p":      {output: []string{"out of pass_p\n"}, not: []string{"nonl_m"}},
		"dies_n":      {failed: true, died: true, output: []string{"panic: dies_n\n"}},
		"inithang_r":  {failed: true, timedOut: true},
		"pass_s":      {output: []string{"out of pass_s\n"}},
		"exithang_q":  {failed: true, timedOut: true},
		"pass_o":      {output: []string{"out of pass_o\n"}},
		"late_x":      {failed: true, output: []string{"leak report\n"}},
		"pass_y":      {output: []string{"out of pass_y\n"}, not: []string{"leak report"}},
		"lateout_z":   {output: []string{"late out of lateout_z\n"}},
		"pass_zz":     {output: []string{"out of pass_zz\n"}, not: []string{"late out"}},
		"childexit_t": {},
		"pass_u":      {output: []string{"out of pass_u\n"}},
		"childhang_v": {failed: true, timedOut: true},
		"pass_w":      {output: []string{"out of pass_w\n"}},
	}
	for i, r := range got {
		if r.name != names[i] {
			t.Errorf("verdict %d is %s's, want %s's", i, r.name, names[i])
			continue
		}
		w := wants[r.name]
		if r.failed != w.failed || r.timedOut != w.timedOut || (r.died != "") != w.died {
			t.Errorf("%s: failed %v, timed out %v, died %q; want failed %v, timed out %v, died %v", r.name, r.failed, r.timedOut, r.died, w.failed, w.timedOut, w.died)
		}
		for _, s := range w.output {
			if !strings.Contains(string(r.output), s) {
				t.Errorf("%s: output %q lacks %q", r.name, r.output, s)
			}
		}
		for _, s := range w.not {
			if strings.Contains(string(r.output), s) {
				t.Errorf("%s: output %q holds %q, another test's", r.name, r.output, s)
			}
		}
		if strings.Contains(string(r.output), "\x1edeox-test start") {
			t.Errorf("%s: a marker line left in its output: %q", r.name, r.output)
		}
	}
	// pass_d's own time, from its end line, not the launch's.
	if got[4].elapsed != time.Millisecond {
		t.Errorf("pass_d took %s, want its end line's 1ms", got[4].elapsed)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var firsts []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != "--run-batch" || !batchKey.MatchString(f[1]) {
			t.Fatalf("a launch without --run-batch and a key: %q", line)
		}
		firsts = append(firsts, f[2])
	}
	if got, want := strings.Join(firsts, " "), "forges_aa pass_d exits0_f pass_g noise_i nostart_l pass_k inithang_r pass_s pass_o pass_y pass_u pass_w"; got != want {
		t.Errorf("launches began with %s, want %s", got, want)
	}
}

// TestBatchLineAfterExit: a line read after the process has ended does
// not time the launch out again. The process's end and a line it wrote
// may be ready at once, and the runner may see the end first: an end
// line then armed the timeout anew, after the grace read had begun, and
// a test whose child held the pipe read as timed out when the timeout
// came first (main's arm64 job on e3ee9e758, childexit_t). Here the
// lines come after the end, from a child that holds the pipe, with the
// timeout shorter than batchGrace: the test passes, the pipe read for
// batchGrace and no longer.
func TestBatchLineAfterExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in binary is a shell script")
	}
	defer func(g time.Duration) { batchGrace = g }(batchGrace)
	batchGrace = 3 * time.Second
	bin := filepath.Join(t.TempDir(), "test")
	script := "#!/bin/sh\n" +
		"[ \"$1\" = --run-batch ] || exit 2\n" +
		"k=$2\n" +
		"( sleep 0.3; printf '\\036deox-test %s start late_a\\n\\036deox-test %s end late_a 0 1000000\\n' \"$k\" \"$k\" >&2; exec sleep 30 ) &\n" +
		"exit 0\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	got := runBatch([]string{bin}, t.TempDir(), nil, []string{"late_a"}, time.Second)
	took := time.Since(start)
	if len(got) != 1 || got[0].name != "late_a" || got[0].failed || got[0].timedOut {
		t.Errorf("lines after the process's end: %+v, want late_a passed", got)
	}
	if took > 6*time.Second {
		t.Errorf("the launch took %s: the pipe was read past batchGrace", took)
	}
}

// batchFixture writes a package of files into a new directory.
func batchFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// launchLogger is an Options.Exec that logs each launch's mode and
// names before it runs the test binary.
func launchLogger(t *testing.T, log string) []string {
	t.Helper()
	w := filepath.Join(t.TempDir(), "logged")
	script := "#!/bin/sh\nbin=$1; shift\necho \"$*\" >> '" + log + "'\nexec \"$bin\" \"$@\"\n"
	if err := os.WriteFile(w, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{w}
}

func launches(t *testing.T, log string) []string {
	t.Helper()
	got, _ := keyedLaunches(t, log)
	return got
}

// batchKey is the shape of a batch's key (batchLaunch): 128 random
// bits in hex.
var batchKey = regexp.MustCompile(`^[0-9a-f]{32}$`)

// keyedLaunches are the logged launches with each batch's key taken
// out, "--run-batch KEY NAME..." read as "--run-batch NAME...", and
// the keys, one a launch: each the shape of one, and none used twice
// (#2219).
func keyedLaunches(t *testing.T, log string) (got, keys []string) {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(log)
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Fields(line)
		if len(f) >= 1 && f[0] == "--run-batch" {
			if len(f) < 2 || !batchKey.MatchString(f[1]) || seen[f[1]] {
				t.Errorf("a batch launch without a key of its own: %q", line)
			} else {
				seen[f[1]] = true
				keys = append(keys, f[1])
				line = strings.Join(append(f[:1:1], f[2:]...), " ")
			}
		}
		got = append(got, line)
	}
	return got, keys
}

var verdictLine = regexp.MustCompile(`(?m)^(ok  |FAIL) (\S+) \(`)

// verdicts are a report's test lines, without their times, by name.
func verdicts(report string) map[string]string {
	m := map[string]string{}
	for _, v := range verdictLine.FindAllStringSubmatch(report, -1) {
		m[v[2]] = strings.TrimSpace(v[1])
	}
	return m
}

// TestBatchPackages: deox test's own tests under DEOX_TEST_BATCH, built
// and run on this machine. Each verdict is the one a process per test
// gives, in order and reversed; a panic ends its batch and the rest run
// in a second launch, with the panic's words under its test; each test
// starts in the package's directory; a package whose own files declare
// a package-level let mut keeps a process per test; and a test that
// makes os.notify heard ends its batch.
func TestBatchPackages(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the launch logger is a shell script")
	}
	if _, err := exec.LookPath(target.HostCC(target.OnPath)); err != nil {
		t.Skipf("no C compiler: %v", err)
	}
	log := filepath.Join(t.TempDir(), "launches")
	logged := launchLogger(t, log)
	run := func(mode, dir string) (string, []string) {
		t.Helper()
		t.Setenv("DEOX_TEST_BATCH", mode)
		var out strings.Builder
		if _, err := Run(Options{StdRoot: "../../std", Exec: logged}, dir, &out); err != nil {
			t.Fatalf("DEOX_TEST_BATCH=%q: %v\n%s", mode, err, out.String())
		}
		return out.String(), launches(t, log)
	}

	plain := batchFixture(t, map[string]string{
		"plain_test.dx": `import "os"

@test fn a_prints() {
    println("from a")
}

@test fn b_panics() {
    println("before b")
    panic("b gives up")
}

@test fn c_errors() -> Result[(), string] {
    return Err("c says no")
}

// Moves into sub: the next test still starts in the package's directory.
@test fn d_moves() -> Result[(), prelude.Error] {
    os.chdir("sub")?
    return Ok(())
}

@test fn e_reads() -> Result[(), prelude.Error] {
    let data = os.read_file("data.txt")?
    assert(data == "data\n")
    return Ok(())
}
`,
		"data.txt":     "data\n",
		"sub/note.txt": "sub\n",
	})
	alone, perTest := run("", plain)
	if len(perTest) != 5 || !strings.HasPrefix(perTest[0], "--run ") {
		t.Fatalf("without the switch: %d launches, want 5 of --run: %q", len(perTest), perTest)
	}
	want := map[string]string{"a_prints": "ok", "b_panics": "FAIL", "c_errors": "FAIL", "d_moves": "ok", "e_reads": "ok"}
	for mode, wantLaunches := range map[string][]string{
		"1":       {"--run-batch a_prints b_panics c_errors d_moves e_reads", "--run-batch c_errors d_moves e_reads"},
		"reverse": {"--run-batch e_reads d_moves c_errors b_panics a_prints", "--run-batch a_prints"},
	} {
		report, got := run(mode, plain)
		if strings.Join(got, "\n") != strings.Join(wantLaunches, "\n") {
			t.Errorf("DEOX_TEST_BATCH=%s: launches\n%s\nwant\n%s", mode, strings.Join(got, "\n"), strings.Join(wantLaunches, "\n"))
		}
		for _, v := range []map[string]string{verdicts(alone), verdicts(report)} {
			for name, w := range want {
				if v[name] != w {
					t.Errorf("DEOX_TEST_BATCH=%s: %s is %q, want %q:\n%s", mode, name, v[name], w, report)
				}
			}
		}
		for _, s := range []string{"     before b\n", "     panic: b gives up\n", "     error: c says no\n"} {
			if !strings.Contains(report, s) {
				t.Errorf("DEOX_TEST_BATCH=%s: the report lacks %q:\n%s", mode, s, report)
			}
		}
		// The panic's words are b's, not the test after it.
		if i, j := strings.Index(report, "FAIL b_panics"), strings.Index(report, "panic: b gives up"); i < 0 || j < i {
			t.Errorf("DEOX_TEST_BATCH=%s: the panic is not under b_panics:\n%s", mode, report)
		}
	}

	// A test whose last output has no newline: the runtime's end line
	// follows it on the same line, and a death later in the launch is
	// still the dying test's (main's review of #2206).
	nonl := batchFixture(t, map[string]string{
		"nonl_test.dx": `@test fn a_print() {
    print("no newline here")
}

@test fn b_passes() {
    assert(1 + 1 == 2)
}

@test fn c_panics() {
    panic("c gives up")
}
`,
	})
	for _, mode := range []string{"", "1"} {
		report, got := run(mode, nonl)
		if v := verdicts(report); v["a_print"] != "ok" || v["b_passes"] != "ok" || v["c_panics"] != "FAIL" {
			t.Errorf("DEOX_TEST_BATCH=%q, output with no newline: %v:\n%s", mode, v, report)
		}
		if mode == "1" && strings.Join(got, "\n") != "--run-batch a_print b_passes c_panics" {
			t.Errorf("output with no newline: launches %q, want the one", got)
		}
	}

	// Each test's TMPDIR, under $DEOX_TEST_TMPBASE: both tests write the
	// same name, and neither finds the other's.
	tmp := batchFixture(t, map[string]string{
		"tmp_test.dx": `import "os"

fn once() -> Result[(), prelude.Error] {
    let dir = os.env("TMPDIR") or "/nowhere"
    let path = f"{dir}/same.txt"
    assert(!os.exists(path))
    os.write_file(path, "x")?
    return Ok(())
}

@test fn f_tmp() -> Result[(), prelude.Error] {
    return once()
}

@test fn g_tmp() -> Result[(), prelude.Error] {
    return once()
}
`,
	})
	base := t.TempDir()
	t.Setenv("DEOX_TEST_TMPBASE", base)
	report, got := run("1", tmp)
	if v := verdicts(report); v["f_tmp"] != "ok" || v["g_tmp"] != "ok" || len(got) != 1 {
		t.Errorf("per-test TMPDIR: %v in %d launches:\n%s", v, len(got), report)
	}
	for _, name := range []string{"f_tmp", "g_tmp"} {
		if _, err := os.Stat(filepath.Join(base, name, "same.txt")); err != nil {
			t.Errorf("%s's TMPDIR: %v", name, err)
		}
	}
	t.Setenv("DEOX_TEST_TMPBASE", "")

	// A package-level let mut in the package's own files: a process per
	// test, so that each starts from the initialiser.
	globals := batchFixture(t, map[string]string{
		"globals_test.dx": `let mut count = 0

@test fn first() {
    count += 1
    assert(count == 1)
}

@test fn second() {
    count += 1
    assert(count == 1)
}
`,
	})
	report, got = run("1", globals)
	if v := verdicts(report); v["first"] != "ok" || v["second"] != "ok" || len(got) != 2 || !strings.HasPrefix(got[0], "--run ") {
		t.Errorf("a package-level let mut: %v, launches %q:\n%s", v, got, report)
	}

	// os.notify, heard for good by the runtime, ends the batch after its
	// test: the deadlock check is off from then on in that process.
	signals := batchFixture(t, map[string]string{
		"signals_test.dx": `import "os"

@test fn listens() {
    let ch = os.notify(os.Signal.User1)
}

@test fn after() {
    assert(1 + 1 == 2)
}

@test fn last() {
    assert(2 + 2 == 4)
}
`,
	})
	report, got = run("1", signals)
	if v := verdicts(report); v["listens"] != "ok" || v["after"] != "ok" || v["last"] != "ok" {
		t.Errorf("os.notify: %v:\n%s", v, report)
	}
	if want := "--run-batch listens after last\n--run-batch after last"; strings.Join(got, "\n") != want {
		t.Errorf("os.notify: launches\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}

	// A test that writes the runtime's end line for itself and then
	// fails fails in a batch as alone: the line it wrote is its output
	// (#2219).
	for _, mode := range []string{"", "1", "reverse"} {
		t.Setenv("DEOX_TEST_BATCH", mode)
		var out strings.Builder
		if _, err := Run(Options{StdRoot: "../../std", Exec: logged, Verbose: true}, batchFixture(t, forgeFixture), &out); err != nil {
			t.Fatalf("DEOX_TEST_BATCH=%q: %v\n%s", mode, err, out.String())
		}
		report := out.String()
		_, keys := keyedLaunches(t, log)
		checkForged(t, "DEOX_TEST_BATCH="+mode, report, keys)
	}
}

// forgeFixture is rename's probe of #2219 and more: forger writes the
// end line of the runtime's format before the batch's key was part of
// it; forger_args writes one with each word of its arguments, of
// and of /proc/self/cmdline where there is one, in the key's place;
// each then fails. A forged line that a batch takes
// makes the test ok; after passes in any order.
var forgeFixture = map[string]string{"forge_test.dx": `import "os"
import "strings"

@test fn forger() -> Result[(), prelude.Error] {
    eprintln("\x1edeox-test end forger 0 0")
    let s = os.read_file("/nonexistent/forge")?
    println(s)
    return Ok(())
}

fn forge(word: string) {
    eprintln(f"\x1edeox-test {word} end forger_args 0 0")
}

@test fn forger_args() -> Result[(), string] {
    for a in os.args() {
        println(f"arg {a}")
        forge(a)
    }
    if os.exists("/proc/self/cmdline") {
        let line = os.read_file("/proc/self/cmdline") or ""
        for a in strings.split(line, "\u{0}") {
            println(f"cmdline {a}")
            forge(a)
        }
    }
    return Err("forger_args fails")
}

@test fn after() {
    assert(1 + 1 == 2)
}
`}

// checkForged reads a verbose report of forgeFixture: both forgers
// fail and after passes; and none of the launches' keys is in the
// report, which holds every word forger_args found.
func checkForged(t *testing.T, how, report string, keys []string) {
	t.Helper()
	if v := verdicts(report); v["forger"] != "FAIL" || v["forger_args"] != "FAIL" || v["after"] != "ok" {
		t.Errorf("%s: a forged end line: %v, want both forgers FAIL and after ok:\n%s", how, v, report)
	}
	if !strings.Contains(report, "deox-test end forger 0 0") {
		t.Errorf("%s: the forged line is not forger's output:\n%s", how, report)
	}
	for _, k := range keys {
		if strings.Contains(report, k) {
			t.Errorf("%s: the batch's key %s is in what a test could read:\n%s", how, k, report)
		}
	}
}

// TestBatchProcessState: what a test leaves in the process that the
// runtime holds outside any binding, which a process of its own drops
// at its end, is not the next test's in a batch (#2219): a CPU profile
// it started and did not stop is stopped, and written, after it; and
// the environment, which C's setenv can change, is the batch's own
// again before each test. In order and reversed, the verdicts are a
// process each's.
func TestBatchProcessState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the launch logger is a shell script")
	}
	if _, err := exec.LookPath(target.HostCC(target.OnPath)); err != nil {
		t.Skipf("no C compiler: %v", err)
	}
	log := filepath.Join(t.TempDir(), "launches")
	logged := launchLogger(t, log)
	files := map[string]string{
		// rename's probes of #2219: a profile left running, and a
		// variable set through C.
		"prof_test.dx": `import "runtime"

@test fn a_leaves() -> Result[(), prelude.Error] {
    runtime.start_cpu_profile("a_leaves.prof")?
    return Ok(())
}

@test fn b_starts() -> Result[(), prelude.Error] {
    runtime.start_cpu_profile("b_starts.prof")?
    runtime.stop_cpu_profile()?
    return Ok(())
}
`,
		"env.dx": `import "ffi"
import "stdlib.h"

pub fn set(name: string, v: string) {
    let n = ffi.to_cstring(name)
    let x = ffi.to_cstring(v)
    unsafe { stdlib.setenv(n.ptr(), x.ptr(), 1) }
}

pub fn unset(name: string) {
    let n = ffi.to_cstring(name)
    unsafe { stdlib.unsetenv(n.ptr()) }
}
`,
		// main's probe of #2263: std/log's level and stamps, package-level
		// let muts of an imported package, set by one test.
		"log_test.dx": `import "log"

@test fn e_quiet() {
    log.set_level(log.Level.Error)
    log.set_stamped(false)
}

@test fn f_info() {
    log.info("hello from f_info")
}
`,
		"env_test.dx": `import "os"

@test fn c_sets() {
    set("DEOX_BATCH_PROBE", "1")
    set("DEOX_BATCH_KEPT", "changed")
    unset("DEOX_BATCH_GONE")
}

@test fn d_clean() {
    assert(os.env("DEOX_BATCH_PROBE") == None)
    assert(os.env("DEOX_BATCH_KEPT") == Some("kept"))
    assert(os.env("DEOX_BATCH_GONE") == Some("here"))
}
`,
	}
	t.Setenv("DEOX_BATCH_KEPT", "kept")
	t.Setenv("DEOX_BATCH_GONE", "here")
	for _, mode := range []string{"", "1", "reverse"} {
		t.Setenv("DEOX_TEST_BATCH", mode)
		dir := batchFixture(t, files)
		var out strings.Builder
		if _, err := Run(Options{StdRoot: "../../std", Exec: logged, Verbose: true}, dir, &out); err != nil {
			t.Fatalf("DEOX_TEST_BATCH=%q: %v\n%s", mode, err, out.String())
		}
		report := out.String()
		got, _ := keyedLaunches(t, log)
		v := verdicts(report)
		// f_info logs at Info, stamped, whatever e_quiet set before it:
		// a process of its own starts from std/log's initialisers.
		stamped := false
		for _, line := range strings.Split(report, "\n") {
			if strings.Contains(line, "INFO hello from f_info") {
				stamped = !strings.HasPrefix(strings.TrimSpace(line), "INFO")
			}
		}
		if !stamped {
			t.Errorf("DEOX_TEST_BATCH=%q: f_info's log line, at Info and stamped, is not in the report:\n%s", mode, report)
		}
		for _, name := range []string{"a_leaves", "b_starts", "c_sets", "d_clean", "e_quiet", "f_info"} {
			if v[name] != "ok" {
				t.Errorf("DEOX_TEST_BATCH=%q: %s is %q, want ok:\n%s", mode, name, v[name], report)
			}
		}
		if mode != "" && len(got) != 1 {
			t.Errorf("DEOX_TEST_BATCH=%s: launches %q, want the one batch", mode, got)
		}
		// The profile left running is written, as at a process's end.
		for _, p := range []string{"a_leaves.prof", "b_starts.prof"} {
			if st, err := os.Stat(filepath.Join(dir, p)); err != nil || st.Size() == 0 {
				t.Errorf("DEOX_TEST_BATCH=%q: the profile %s: %v", mode, p, err)
			}
		}
	}
}

// TestBatchImportedState: a package-level let mut of a package the tests
// import is set back to its first value before each test of a batch
// when that value is a constant number or bool, or the zero value of an
// array of them (cgen.BatchResets); an imported binding the batch cannot
// set back, another let mut or a let that holds state that changes,
// keeps the package's tests a process each (batchRefusal, #2263).
func TestBatchImportedState(t *testing.T) {
	for _, tc := range []struct {
		name, dep, want, reset string
	}{
		{"a number", `let mut level = 1

pub fn set(n: int) => level = n
`, "", "level"},
		{"a bool and a zeroed array", `let mut on = true
let mut buf: [4]u64 = [4]u64{}

pub fn set(b: bool) => on = b
`, "", "on buf"},
		{"an array with values", `let mut seen: [2]int = [1, 2]

pub fn set(n: int) => seen[0] = n
`, "", "seen"},
		// main's probe of #2263: another initialiser stores into level;
		// the batch keeps what the initialisers left, not the declared 1.
		{"set by another initialiser", `pub let mut level = 1

fn boot() -> int {
    level = 5
    return 0
}

let booted = boot()

pub fn get() -> int => level + booted
`, "", "level"},
		// The leader's must: a copy of a secret in the batch's static
		// storage would never be wiped.
		{"a secret", `pub let mut key: [2]Secret[u64] = [2]Secret[u64]{}

pub fn set(k: Secret[u64]) {
    key[0] = k
}
`, "the package-level let mut key of example.com/m/dep", ""},
		{"an exported let mut, which its host may write", `@export("lvl")
let mut lvl: i32 = 1
`, "the package-level let mut lvl of example.com/m/dep", ""},
		// An attribute that changes only where the binding lies is set
		// back as the one without it (#2466: TestStdBatchState's scan
		// read such a line as no let mut at all).
		{"an aligned let mut", `@align(16)
let mut buf: [4]u64 = [4]u64{}

pub fn set(n: u64) => buf[0] = n
`, "", "buf"},
		{"a mutex", `import "sync"

let guard = sync.mutex(0)

pub fn get() -> int => guard.get(fn(x: mut int) -> int => x)
`, "the package-level let guard of example.com/m/dep, which holds sync.Mutex", ""},
	} {
		root := batchFixture(t, map[string]string{
			"deox.mod":        "module example.com/m\n",
			"dep/dep.dx":      tc.dep,
			"pkg/pkg_test.dx": "import \"example.com/m/dep\"\n\n@test fn one() {\n    assert(true)\n}\n",
		})
		info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Test: true}, filepath.Join(root, "pkg"))
		if len(errs) > 0 {
			t.Errorf("%s: %v", tc.name, errs)
			continue
		}
		if got := batchRefusal(Options{}, info); tc.want == "" && got != "" || tc.want != "" && !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: refused for %q, want %q", tc.name, got, tc.want)
		}
		var names []string
		for _, v := range cgen.BatchResets(info) {
			names = append(names, v.Name())
		}
		if got := strings.Join(names, " "); got != tc.reset {
			t.Errorf("%s: set back before each test: %q, want %q", tc.name, got, tc.reset)
		}
	}
}

// TestBatchImportedSnapshot: a let mut of an imported package is, at the
// start of each test of a batch, what the package's initialisers left
// in it, as a process of its own finds it, though an initialiser other
// than its own stored into it (main's probe of #2263): a_sets changes it,
// b_reads wants the initialisers' 5, in order and reversed.
func TestBatchImportedSnapshot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the launch logger is a shell script")
	}
	if _, err := exec.LookPath(target.HostCC(target.OnPath)); err != nil {
		t.Skipf("no C compiler: %v", err)
	}
	log := filepath.Join(t.TempDir(), "launches")
	logged := launchLogger(t, log)
	root := batchFixture(t, map[string]string{
		"deox.mod": "module example.com/m\n",
		"p/p.dx": `pub let mut level = 1

fn boot() -> int {
    level = 5
    return 0
}

let booted = boot()

pub fn get() -> int => level + booted

pub fn set(n: int) {
    level = n
}
`,
		"t/t_test.dx": `import "example.com/m/p"

@test fn a_sets() {
    p.set(9)
    assert(p.get() == 9)
}

@test fn b_reads() {
    assert(p.get() == 5, f"saw {p.get()}, want 5 as a process of its own does")
}
`,
	})
	for _, mode := range []string{"", "1", "reverse"} {
		t.Setenv("DEOX_TEST_BATCH", mode)
		var out strings.Builder
		if _, err := Run(Options{StdRoot: "../../std", Exec: logged}, filepath.Join(root, "t"), &out); err != nil {
			t.Fatalf("DEOX_TEST_BATCH=%q: %v\n%s", mode, err, out.String())
		}
		got, _ := keyedLaunches(t, log)
		if v := verdicts(out.String()); v["a_sets"] != "ok" || v["b_reads"] != "ok" {
			t.Errorf("DEOX_TEST_BATCH=%q: %v:\n%s", mode, v, out.String())
		}
		if mode != "" && len(got) != 1 {
			t.Errorf("DEOX_TEST_BATCH=%s: launches %q, want the one batch", mode, got)
		}
	}
}

// TestBatchAlignedState: a package-level let mut whose declaration
// begins with an attribute, @align(16), is set back before each test of
// a batch as any other (cgen.BatchResets): a_sets changes it, b_reads
// wants its first value, in order and reversed. Were it left as a_sets
// left it, b_reads would see 9 in the batch and 5 in a process of its
// own (#2466, the cross-talk TestStdBatchState's scan could not see).
func TestBatchAlignedState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the launch logger is a shell script")
	}
	if _, err := exec.LookPath(target.HostCC(target.OnPath)); err != nil {
		t.Skipf("no C compiler: %v", err)
	}
	log := filepath.Join(t.TempDir(), "launches")
	logged := launchLogger(t, log)
	root := batchFixture(t, map[string]string{
		"deox.mod": "module example.com/m\n",
		"p/p.dx": `@align(16)
let mut level: [2]u64 = [5, 0]

pub fn get() -> u64 => level[0]

pub fn set(n: u64) {
    level[0] = n
}
`,
		"t/t_test.dx": `import "example.com/m/p"

@test fn a_sets() {
    p.set(9)
    assert(p.get() == 9)
}

@test fn b_reads() {
    assert(p.get() == 5, f"saw {p.get()}, want 5 as a process of its own does")
}
`,
	})
	for _, mode := range []string{"", "1", "reverse"} {
		t.Setenv("DEOX_TEST_BATCH", mode)
		var out strings.Builder
		if _, err := Run(Options{StdRoot: "../../std", Exec: logged}, filepath.Join(root, "t"), &out); err != nil {
			t.Fatalf("DEOX_TEST_BATCH=%q: %v\n%s", mode, err, out.String())
		}
		got, _ := keyedLaunches(t, log)
		if v := verdicts(out.String()); v["a_sets"] != "ok" || v["b_reads"] != "ok" {
			t.Errorf("DEOX_TEST_BATCH=%q: %v:\n%s", mode, v, out.String())
		}
		if mode != "" && len(got) != 1 {
			t.Errorf("DEOX_TEST_BATCH=%s: launches %q, want the one batch", mode, got)
		}
	}
}

// TestStdBatchState: every package-level binding that can change in a
// std package that std's own tests import is one the batch sets back
// before each test, so that no std package's tests lose their batch to
// it, on a device where the batch is the default: std/log's level and
// stamps, internal/frames' buffer (#2263) and where its helper's calls
// began (#2395). The list the run finds is
// what the test names; a new binding that cannot be set back fails here,
// and is set back by the batch, or its importers' tests keep a process
// each, by choice and with its reason in batchRefusal.
func TestStdBatchState(t *testing.T) {
	if testing.Short() {
		t.Skip("checks every package of std")
	}
	var dirs []string
	filepath.WalkDir("../../std", func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() != "testdata" {
			if m, _ := filepath.Glob(filepath.Join(p, "*_test.dx")); len(m) > 0 {
				dirs = append(dirs, p)
			}
		}
		return nil
	})
	reset := map[string]bool{}
	for _, dir := range dirs {
		info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Test: true}, dir)
		if len(errs) > 0 {
			continue
		}
		if why := importedRefusal(info); why != "" {
			t.Errorf("%s: its tests keep a process each for %s", dir, why)
		}
		for _, v := range cgen.BatchResets(info) {
			reset[v.Pkg.Path+"."+v.Name()] = true
		}
	}
	var got []string
	for k := range reset {
		got = append(got, k)
	}
	sort.Strings(got)
	const want = "internal/frames.calls_from internal/frames.calls_reach internal/frames.snap log.stamps log.threshold"
	if strings.Join(got, " ") != want {
		t.Errorf("std's bindings set back before each test: %q, want %q", strings.Join(got, " "), want)
	}
	// The checks above see std as this machine builds it. Every file of
	// std, for whatever target, a _windows.dx or an _arm64.dx included,
	// is parsed for its package-level let muts (values' review of
	// #2263): read as declarations, so that one whose line begins with
	// an attribute, @export or @align, is seen as the compiler sees it
	// (#2466: a scan of lines that began with `let mut` saw none of
	// them), and a let mut in a comment is not. One in a file a hosted
	// target builds must be one of those set back; one in a file that
	// only freestanding targets build (none, wasi: a test binary there
	// runs one test to a process, TestBatchEntryHostedOnly) is never in
	// a batch, and must be named below with its reason: a binding is not
	// left out by the scan's blindness, nor excused when a hosted build
	// has it.
	var hosted []target.Target
	for _, tg := range target.All() {
		if !tg.FreeRuntime() {
			hosted = append(hosted, tg)
		}
	}
	// A file a -with name selects, @build(with("blas")), is built by a
	// hosted target when a build passes the name: each file is judged
	// with no names and with every name std's @build lines use at once
	// (rename's review), so that a let mut of std/linalg/blas is not
	// taken for a freestanding one. That is every name at once and none:
	// a file that wants one name without another, with("a") &&
	// !with("b"), is true under neither, so a second name in std fails
	// below until each subset of the names is judged here.
	var files []string
	withName := regexp.MustCompile(`with\("([^"]+)"\)`)
	withSeen := map[string]bool{}
	var withs []string
	filepath.WalkDir("../../std", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".dx") || strings.HasSuffix(p, "_test.dx") || strings.Contains(p, "/testdata/") {
			return nil
		}
		files = append(files, p)
		return nil
	})
	var batched, freeOnly []string
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range withName.FindAllSubmatch(b, -1) {
			if !withSeen[string(m[1])] {
				withSeen[string(m[1])] = true
				withs = append(withs, string(m[1]))
			}
		}
	}
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(p, b)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		onHosted := false
		for _, tg := range hosted {
			if !checker.FileSelectedFor(tg, filepath.Base(p)) {
				continue
			}
			for _, with := range [][]string{nil, withs} {
				keep := true
				for _, a := range f.Attrs {
					if a.Name == "build" && len(a.Args) == 1 {
						ok, berr := checker.EvalBuild(tg, with, a.Args[0])
						if berr != nil {
							t.Fatalf("%s: @build: %s", p, berr.Msg)
						}
						keep = keep && ok
					}
				}
				onHosted = onHosted || keep
			}
			if onHosted {
				break
			}
		}
		pkg, _ := filepath.Rel("../../std", filepath.Dir(p))
		for _, decl := range f.Decls {
			if v, ok := decl.(*ast.ValueDecl); ok && v.Mutable {
				name := filepath.ToSlash(pkg) + "." + v.Name
				if onHosted {
					batched = append(batched, name)
				} else {
					freeOnly = append(freeOnly, name)
				}
			}
		}
	}
	if len(withs) == 0 {
		t.Errorf("no with(\"NAME\") found in std's @build lines: the judgement under -with names is not exercised")
	}
	if len(withs) > 1 {
		sort.Strings(withs)
		t.Errorf("std's @build lines name %d -with names, %q: the judgement above tries none and all at once, and a file that wants one without another is true under neither; judge each subset of them (rename's review of #2472)", len(withs), withs)
	}
	sort.Strings(batched)
	if strings.Join(batched, " ") != want {
		t.Errorf("std's package-level let muts that a hosted target builds, every target's files: %q, want %q", strings.Join(batched, " "), want)
	}
	// Those only freestanding targets build, each with its reason: a
	// new one is named here when it is added, and one named that is gone
	// or that a hosted target now builds fails.
	const switchState = "runtime/switch's @export-ed state: runtime/switch builds for none alone"
	freeOnlyWhy := map[string]string{
		// switch.run's mark that the stacks are split, which
		// interrupt_stack refuses after (#2457).
		"runtime/switch.started": "runtime/switch builds for none alone",
		// The contexts and stack pointers of the tasks switched, the
		// ready set and the current and previous one, the count of
		// switches, the trace's place and size, the period and its
		// dither (#2447).
		"runtime/switch.contexts":   switchState,
		"runtime/switch.sps":        switchState,
		"runtime/switch.made":       switchState,
		"runtime/switch.ready_mask": switchState,
		"runtime/switch.cur":        switchState,
		"runtime/switch.prev":       switchState,
		"runtime/switch.count":      switchState,
		"runtime/switch.trace_at":   switchState,
		"runtime/switch.trace_cap":  switchState,
		"runtime/switch.period":     switchState,
		"runtime/switch.dither":     switchState,
		// The interrupt's own stack, its bounds and its canary (#2447).
		"runtime/switch.irq_stack":  "the interrupt's stack, @align(16): runtime/switch builds for none alone",
		"runtime/switch.irq_low":    switchState,
		"runtime/switch.irq_top":    switchState,
		"runtime/switch.irq_canary": switchState,
		// The contexts whose entry returned and those released, and
		// each context's stack, which release zeroes and gives back
		// (#2447).
		"runtime/switch.done_mask":     "runtime/switch builds for none alone",
		"runtime/switch.released_mask": "runtime/switch builds for none alone",
		"runtime/switch.stack_low":     "runtime/switch builds for none alone",
		"runtime/switch.stack_bytes":   "runtime/switch builds for none alone",
	}
	var named []string
	for k := range freeOnlyWhy {
		named = append(named, k)
	}
	sort.Strings(named)
	sort.Strings(freeOnly)
	if strings.Join(freeOnly, " ") != strings.Join(named, " ") {
		t.Errorf("std's package-level let muts that only freestanding targets build: %q, named with a reason: %q", strings.Join(freeOnly, " "), strings.Join(named, " "))
	}
}

// TestBatchEntryHostedOnly: --run-batch is the hosted test main's; the
// freestanding one (wasi, none) is unchanged.
func TestBatchEntryHostedOnly(t *testing.T) {
	dir := batchFixture(t, map[string]string{"one_test.dx": "@test fn one() { assert(true) }\n"})
	wasi, err := target.Parse("wasi/wasm32")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tg   target.Target
		want bool
	}{{target.Target{}, true}, {wasi, false}} {
		info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Test: true, Target: tc.tg}, dir)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		c, err := cgen.GenerateTests(info)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(c, `"--run-batch"`); got != tc.want {
			t.Errorf("%v: --run-batch in the test main %v, want %v", tc.tg, got, tc.want)
		}
	}
}

// TestBatchRefusal: what keeps a package's tests a process each. A
// package-level binding of the package's own files whose value can
// change (bindingMayChange), a sanitizer and coverage; a value, or a
// ref to one, does not (the leader's and values' reviews of #2206).
func TestBatchRefusal(t *testing.T) {
	for _, tc := range []struct {
		name, decl, want string
	}{
		{"value", `let names = ["a", "b"]`, ""},
		{"number", `let limit = 3`, ""},
		{"ref to a value", `struct Pt {
    x: int
}

let origin = ref Pt{ x: 0 }`, ""},
		{"simd lanes", `let lanes: [2]Simd[u64, 4] = [
    [1, 2, 3, 4],
    [5, 6, 7, 8],
]`, ""},
		{"a hasher's secret lanes", `import "crypto/sha3"

let h = sha3.new()`, ""},
		{"a destructor", `struct Counted {
    v: int
}

fn (c: own Counted) drop() {
}

let counted = Counted{ v: 1 }`, ""},
		{"let mut", `let mut count = 0`, "the package-level let mut count"},
		{"atomic", `import "sync"

let drops = sync.atomic(0)`, "the package-level let drops, which holds sync.AtomicInt"},
		{"mutex", `import "sync"

let guard = sync.mutex(0)`, "the package-level let guard, which holds sync.Mutex"},
		{"made of them", `import "sync"

let once = sync.once()`, "the package-level let once, which holds sync.AtomicInt"},
		{"channel", `let ticks = chan int(1)`, "the package-level let ticks, which holds a channel"},
		{"a resource", `import "os"

let file = os.open("x")`, "the package-level let file, which holds "},
	} {
		dir := batchFixture(t, map[string]string{"pkg_test.dx": tc.decl + "\n\n@test fn one() {\n    assert(true)\n}\n"})
		info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Test: true}, dir)
		if len(errs) > 0 {
			t.Errorf("%s: %v", tc.name, errs)
			continue
		}
		got := batchRefusal(Options{}, info)
		if tc.want == "" && got != "" || tc.want != "" && !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: refused for %q, want %q", tc.name, got, tc.want)
		}
		if tc.name == "value" {
			if got := batchRefusal(Options{CFlags: []string{"-O1", "-fsanitize=address,undefined"}}, info); got != "the sanitizer -fsanitize=address,undefined" {
				t.Errorf("a sanitizer: refused for %q", got)
			}
			if got := batchRefusal(Options{Cover: true}, info); got != "coverage" {
				t.Errorf("coverage: refused for %q", got)
			}
		}
	}
}
