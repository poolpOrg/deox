package testrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// fakeBatchBinary is a stand-in test binary for runBatch: a shell
// script that answers --run-batch NAME... in the runtime's format
// (dx_test_batch), each name's prefix choosing what its test does, and
// logs each launch's arguments.
func fakeBatchBinary(t *testing.T, log string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "test")
	script := "#!/bin/sh\n" +
		"echo \"$*\" >> '" + log + "'\n" +
		"[ \"$1\" = --run-batch ] || exit 2\n" +
		"shift\n" +
		"case $1 in nostart*) echo 'usage: no --run-batch here' >&2; exit 2 ;; esac\n" +
		"for n in \"$@\"; do\n" +
		"  printf '\\036deox-test start %s\\n' \"$n\" >&2\n" +
		"  case $n in\n" +
		"  pass*) echo \"out of $n\" ;;\n" +
		"  fail*) echo \"error: $n failed\" >&2; printf '\\036deox-test end %s 1 2000000\\n' \"$n\" >&2; continue ;;\n" +
		"  dies*) echo \"panic: $n\" >&2; kill -SEGV $$ ;;\n" +
		"  hangs*) exec sleep 30 ;;\n" +
		"  exits0*) echo \"$n leaves\"; exit 0 ;;\n" +
		"  exits3*) exit 3 ;;\n" +
		"  noise*) printf '\\036deox-test end other 0 1\\n' >&2; echo \"after noise\" ;;\n" +
		"  breaks*) printf '\\036deox-test end %s 0 1000\\n\\036deox-test break %s os.notify\\n' \"$n\" \"$n\" >&2; exit 0 ;;\n" +
		"  esac\n" +
		"  printf '\\036deox-test end %s 0 1000000\\n' \"$n\" >&2\n" +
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
	names := []string{"pass_a", "fail_b", "dies_c", "pass_d", "hangs_e", "exits0_f", "pass_g", "exits3_h", "noise_i", "breaks_j", "nostart_l", "pass_k"}
	got := runBatch([]string{bin}, dir, nil, names, 2*time.Second)
	if len(got) != len(names) {
		t.Fatalf("%d verdicts for %d tests: %+v", len(got), len(names), got)
	}
	type want struct {
		failed, timedOut, died bool
		output                 []string // each in the test's output
		not                    []string // none of these
	}
	wants := map[string]want{
		"pass_a":    {output: []string{"out of pass_a\n"}, not: []string{"fail_b"}},
		"fail_b":    {failed: true, output: []string{"error: fail_b failed\n"}, not: []string{"pass_a", "dies_c"}},
		"dies_c":    {failed: true, died: true, output: []string{"panic: dies_c\n"}},
		"pass_d":    {output: []string{"out of pass_d\n"}},
		"hangs_e":   {failed: true, timedOut: true},
		"exits0_f":  {output: []string{"exits0_f leaves\n"}},
		"pass_g":    {output: []string{"out of pass_g\n"}},
		"exits3_h":  {failed: true},
		"noise_i":   {output: []string{"\x1edeox-test end other 0 1\n", "after noise\n"}},
		"breaks_j":  {},
		"nostart_l": {failed: true, output: []string{"usage: no --run-batch here\n"}},
		"pass_k":    {output: []string{"out of pass_k\n"}},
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
	if got[3].elapsed != time.Millisecond {
		t.Errorf("pass_d took %s, want its end line's 1ms", got[3].elapsed)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var firsts []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "--run-batch" {
			t.Fatalf("a launch without --run-batch: %q", line)
		}
		firsts = append(firsts, f[1])
	}
	if got, want := strings.Join(firsts, " "), "pass_a pass_d exits0_f pass_g noise_i nostart_l pass_k"; got != want {
		t.Errorf("launches began with %s, want %s", got, want)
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
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(log)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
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
