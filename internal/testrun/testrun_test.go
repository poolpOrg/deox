package testrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// needsLibrary names the packages whose test binaries link a library of
// the system, with the libraries to probe for: tls says `link "ssl"`,
// and https and wss import it; pkey says `link "crypto"`, and rsa,
// ecdsa, ecdh and x509 are written over it; sqlite says
// `link "sqlite3"`; gpu says `link "vulkan"`, and its tests need a
// driver as well, which CI installs (Mesa's lavapipe), and so do
// tensor/device's, which imports it; audio says
// `link "asound"` on Linux, and its tests open ALSA's null device. A
// package that is not here needs nothing but libc.
var needsLibrary = map[string][]string{
	"tls": {"ssl", "crypto"}, "https": {"ssl", "crypto"}, "wss": {"ssl", "crypto"},
	"pkey": {"ssl", "crypto"}, "rsa": {"ssl", "crypto"}, "ecdsa": {"ssl", "crypto"}, "ecdh": {"ssl", "crypto"}, "x509": {"ssl", "crypto"},
	"sqlite": {"sqlite3"}, "gpu": {"vulkan"}, "tensor/device": {"vulkan"}, "quantum/device": {"vulkan"},
}

func init() {
	// On macOS audio links frameworks, which are always there.
	if runtime.GOOS == "linux" {
		needsLibrary["audio"] = []string{"asound"}
	}
}

var (
	libraryMu    sync.Mutex
	libraryFound = map[string]bool{}
)

// haveLibraries reports whether the C compiler can link the libraries,
// by linking an empty program against them, once for each set.
func haveLibraries(libs []string) bool {
	key := strings.Join(libs, " ")
	libraryMu.Lock()
	defer libraryMu.Unlock()
	if found, ok := libraryFound[key]; ok {
		return found
	}
	found := func() bool {
		dir, err := os.MkdirTemp("", "deox-probe-")
		if err != nil {
			return false
		}
		defer os.RemoveAll(dir)
		src := filepath.Join(dir, "probe.c")
		if err := os.WriteFile(src, []byte("int main(void) { return 0; }\n"), 0o644); err != nil {
			return false
		}
		args := []string{"-o", filepath.Join(dir, "probe"+target.Host().ExeSuffix()), src}
		args = append(args, target.HostLibraryFlags(libs)...)
		for _, l := range libs {
			args = append(args, "-l"+l)
		}
		return exec.Command(hostCC(), args...).Run() == nil
	}()
	libraryFound[key] = found
	return found
}

// hostCC is the C compiler the runner uses on this machine.
func hostCC() string { return target.HostCCEnv(target.OnPath) }

// stdPackages lists the packages under root, split into those with at
// least one _test.dx file and those with none.
func stdPackages(t *testing.T, root string) (tested, untested []string) {
	t.Helper()
	for _, name := range stdDirs(t, root) {
		if !hostBuilds(t, filepath.Join(root, filepath.FromSlash(name))) {
			// Not built for this machine (std/runtime/switch, a
			// freestanding target's alone): tested by those that run
			// it, as TestStdPackagesSkipsUnbuilt says.
			continue
		}
		tests, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(name), "*_test.dx"))
		if err != nil {
			t.Fatal(err)
		}
		if len(tests) > 0 {
			tested = append(tested, name)
		} else {
			untested = append(untested, name)
		}
	}
	return tested, untested
}

// hostBuilds reports whether a file of dir that is not a test's is
// for this machine by its name (SPEC §8.5, the suffixes).
func hostBuilds(t *testing.T, dir string) bool {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		n := e.Name()
		if strings.HasSuffix(n, ".dx") && !strings.HasSuffix(n, "_test.dx") && checker.FileSelectedFor(target.Host(), n) {
			return true
		}
	}
	return false
}

// TestStdPackagesSkipsUnbuilt: a std package none of whose files is
// for this machine, std/runtime/switch on any hosted one, is left out
// of TestStdPackages, neither run nor counted as untested (#1455); one
// that is, std/strings, is in.
func TestStdPackagesSkipsUnbuilt(t *testing.T) {
	const root = "../../std"
	tested, untested := stdPackages(t, root)
	all := append(append([]string{}, tested...), untested...)
	if slices.Contains(all, "runtime/switch") {
		t.Errorf("runtime/switch, which no hosted target builds, is among the packages to test")
	}
	if !slices.Contains(tested, "strings") {
		t.Errorf("strings is not among the packages to test")
	}
}

// TestNotBuilt: a package none of whose files is for the target is no
// failure under std's root, as std/runtime/switch on a hosted machine,
// also when std is reached through a symbolic link, nor when a pattern
// found it (Options.Matched, `deox test ./...`); a package named on its
// own fails, and its output names each file left out and why (its
// @build line, or its name's suffix). The same on a hosted target and
// on a freestanding one, whose check comes first (Target.FreeRuntime).
func TestNotBuilt(t *testing.T) {
	const std = "../../std"
	var out strings.Builder
	link := filepath.Join(t.TempDir(), "std")
	abs, err := filepath.Abs(std)
	if err != nil {
		t.Fatal(err)
	}
	roots := []string{std, link}
	if err := os.Symlink(abs, link); err != nil {
		// Windows without the right to make links: std as it is.
		t.Logf("no symbolic link: %v", err)
		roots, link = roots[:1], abs
	}
	for _, root := range roots {
		out.Reset()
		res, err := Run(Options{StdRoot: root}, filepath.Join(root, "runtime", "switch"), &out)
		if err != nil || res == nil || !strings.Contains(out.String(), "no files for ") {
			t.Errorf("std/runtime/switch on this machine, std at %s: %v\n%s", root, err, out.String())
		}
	}
	// std named through the link, the package by its real path.
	out.Reset()
	if res, err := Run(Options{StdRoot: link}, filepath.Join(abs, "runtime", "switch"), &out); err != nil || res == nil {
		t.Errorf("std/runtime/switch by its own path, std through a link: %v\n%s", err, out.String())
	}

	board, err := target.Parse("none/arm")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		tg     target.Target
		cond   string // a condition false for tg
		suffix string // a name suffix not for tg
	}{
		{"hosted", target.Target{}, `os == "none"`, "_none_arm"},
		{"freestanding", board, `os == "linux"`, "_windows"},
	} {
		dir := t.TempDir()
		files := map[string]string{
			"only.dx":                   "@build(" + tc.cond + ")\n\npub fn f() -> int => 1\n",
			"only_test.dx":              "@build(" + tc.cond + ")\n\n@test fn t() { assert(f() == 1) }\n",
			"board" + tc.suffix + ".dx": "pub fn g() -> int => 2\n",
		}
		for name, src := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		out.Reset()
		res, err := Run(Options{StdRoot: std, Target: tc.tg}, dir, &out)
		if err == nil || res != nil {
			t.Errorf("%s: a package outside std named, with no file for the target, passed:\n%s", tc.name, out.String())
		}
		for _, want := range []string{
			"no .dx files in ",
			"\tonly.dx: @build(" + tc.cond + ")\n",
			"\tonly_test.dx: @build(" + tc.cond + ")\n",
			"\tboard" + tc.suffix + ".dx: its name ends in " + tc.suffix + "\n",
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: output lacks %q:\n%s", tc.name, want, out.String())
			}
		}
		out.Reset()
		res, err = Run(Options{StdRoot: std, Target: tc.tg, Matched: true}, dir, &out)
		if err != nil || res == nil || !strings.Contains(out.String(), "no files for ") {
			t.Errorf("%s: the same package found by a pattern: %v\n%s", tc.name, err, out.String())
		}
	}
}

// TestStdPackages runs the @test functions of every standard library
// package, found by listing std/, and fails for a package that has
// none: a package nobody tests is not even compiled by this suite.
//
// The packages run in parallel. A run shares nothing with another: the
// checker keeps no state between checks, the C sources and the binary
// go to a temporary directory of the run, and the tests run in their
// own package's directory.
// stdTestTimeout is how long one test of the standard library may run
// in TestStdPackages and TestStdPackagesEffects.
const stdTestTimeout = 6 * time.Minute

func TestStdPackages(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	const root = "../../std"
	tested, untested := stdPackages(t, root)
	if len(tested) < 9 {
		t.Fatalf("only %d packages with tests under %s: %v", len(tested), root, tested)
	}
	for _, pkg := range untested {
		t.Errorf("std/%s has no _test.dx file", pkg)
	}
	for _, pkg := range tested {
		t.Run(pkg, func(t *testing.T) {
			if libs := needsLibrary[pkg]; len(libs) > 0 && !haveLibraries(libs) {
				t.Skipf("std/%s binds a library of the system and this machine has no lib%s to link; nothing else in the standard library needs it", pkg, strings.Join(libs, " and lib"))
			}
			t.Parallel()
			var out strings.Builder
			// The time a test may take is there to end one that hangs.
			// It was thirty seconds, which the slowest test of the
			// library (bigint against python, eight seconds alone)
			// went over on four cores busy with the rest of the suite,
			// then three minutes, which the same test, twenty seconds
			// alone on amd64, went over on the arm64 runner.
			res, err := Run(Options{StdRoot: root, Timeout: stdTestTimeout}, filepath.Join(root, pkg), &out)
			if err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			if res.Failed != 0 || res.Passed == 0 {
				t.Errorf("%d passed, %d failed:\n%s", res.Passed, res.Failed, out.String())
			}
		})
	}
}

// TestFailures checks that a panicking test and a test returning an error
// are reported as failures with their output, without stopping the run.
func TestFailures(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	var out strings.Builder
	res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second}, "testdata/failing", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Passed != 2 || res.Failed != 8 {
		t.Errorf("want 2 passed, 8 failed; got %d, %d:\n%s", res.Passed, res.Failed, out.String())
	}
	for _, want := range []string{
		"ok   passes", "FAIL panics", "panic: index out of range", "FAIL returns_error", "error: wrapped: the error value",
		// An error that is not boxed says what it is too: a variant by
		// its name and payload, or through message() or format().
		"FAIL returns_variant", "error: ParseError.Empty\n",
		"FAIL returns_payload", "error: ParseError.Bad(7, a stray comma)",
		"FAIL returns_nested", "error: ParseError.Inner(denied)",
		"FAIL returns_message", "error: not found",
		"FAIL returns_formattable", "error: line 12",
		"FAIL returns_string", "error: plain text",
		"ok   returns_ok",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

// TestBench checks that -bench runs the @bench functions after the
// tests and reports a measurement for each.
func TestBench(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	var out strings.Builder
	res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second, Bench: true}, "testdata/benching", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Passed != 1 || res.Failed != 0 || len(res.Benches) != 1 {
		t.Fatalf("want 1 passed, 0 failed, 1 bench; got %d, %d, %d:\n%s", res.Passed, res.Failed, len(res.Benches), out.String())
	}
	b := res.Benches[0]
	if b.Name != "repeats" || b.Iters < 1 || b.NsPerOp < 1 {
		t.Errorf("bench result %+v:\n%s", b, out.String())
	}
	if !strings.Contains(out.String(), "bench repeats") || !strings.Contains(out.String(), "ns/op") {
		t.Errorf("output lacks the bench line:\n%s", out.String())
	}
}

// TestCtTest checks the @ct_test functions of testdata/timing: run as
// tests, once on each class of input, all four pass; timed with CT, at
// the release level, under both backends, a comparison by
// subtle.equal_secrets and a fold that does the same work on every
// input pass, with both classes' |t| under the bound; a walk taken
// only on zeros fails, naming zeros alone as the class that separated;
// and a walk taken only on the fixed pattern fails, naming the fixed
// class alone. The leaks are many times the bound and show within
// the first rounds; a pass takes the two seconds given it.
func TestCtTest(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	var out strings.Builder
	res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second}, "testdata/timing", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Passed != 4 || res.Failed != 0 || strings.Contains(out.String(), " ct ") {
		t.Errorf("as tests: want 4 passed and nothing timed; got %d, %d:\n%s", res.Passed, res.Failed, out.String())
	}
	backends := []string{"c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "llvm")
	}
	// Each timed test also says each class's mean and spread.
	t.Setenv("DEOX_CT_STATS", "1")
	for _, backend := range backends {
		out.Reset()
		res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second, Backend: backend, CT: true, CTTime: 2 * time.Second}, "testdata/timing", &out)
		if err != nil {
			t.Fatalf("%s: %v\n%s", backend, err, out.String())
		}
		if res.Passed != 6 || res.Failed != 2 {
			t.Errorf("%s: want 6 passed, 2 failed; got %d, %d:\n%s", backend, res.Passed, res.Failed, out.String())
		}
		// Each line, by its start, and what it must say of the classes.
		for _, want := range [][2]string{
			{"ok   ct compares_in_constant_time (|t| = ", "; zeros "},
			{"ok   ct does_the_same_work_whatever_the_input (|t| = ", "; zeros "},
			{"FAIL ct walks_only_on_zeros (|t| = ", ": zeros against random)"},
			{"FAIL ct walks_only_the_fixed_pattern (|t| = ", ": fixed against random)"},
		} {
			line := ""
			for _, l := range strings.Split(out.String(), "\n") {
				if strings.HasPrefix(l, want[0]) {
					line = l
				}
			}
			if line == "" || !strings.Contains(line, want[1]) {
				t.Errorf("%s: no line %q…%q:\n%s", backend, want[0], want[1], out.String())
				continue
			}
			// Which backend ran each case, for a CI log's count of them;
			// a test's figures, not a reading.
			t.Logf("%s: %s", backend, line)
		}
		// DEOX_CT_STATS: three lines under each of the four, zeros and
		// the fixed pattern each against random bytes.
		for _, class := range []string{"zeros ", "fixed ", "random"} {
			if n := strings.Count(out.String(), "\n     "+class+" "); n != 4 {
				t.Errorf("%s: %d lines of the class %s under DEOX_CT_STATS, want 4:\n%s", backend, n, strings.TrimSpace(class), out.String())
			}
		}
		if n := strings.Count(out.String(), "%) against random"); n != 8 {
			t.Errorf("%s: %d classes measured against random bytes, want 8:\n%s", backend, n, out.String())
		}
		// Each class's fraction cut, and each of the eight differences,
		// in ticks and in percent, with its interval.
		if n := strings.Count(out.String(), "% cut)"); n != 12 {
			t.Errorf("%s: %d classes with their fraction cut, want 12:\n%s", backend, n, out.String())
		}
		if n := strings.Count(out.String(), " ±"); n != 16 {
			t.Errorf("%s: %d intervals, want 16:\n%s", backend, n, out.String())
		}
	}
}

// TestCtTestFull runs testdata/timing's timing tests with DEOX_CT_FULL=1:
// each runs its whole budget, the leaks too, which still fail, each
// naming its own class alone: run for millions of calls, a fixture that
// told another class from random bytes too would show it here (#1941).
func TestCtTestFull(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("DEOX_CT_FULL", "1")
	var out strings.Builder
	res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second, CT: true, CTTime: 2 * time.Second}, "testdata/timing", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Passed != 6 || res.Failed != 2 {
		t.Errorf("want 6 passed, 2 failed; got %d, %d:\n%s", res.Passed, res.Failed, out.String())
	}
	took := regexp.MustCompile(`(?m)^(ok  |FAIL) ct (\S+) \(\|t\| = \S+ over \d+ calls, ([0-9.]+)s`)
	ran := 0
	for _, m := range took.FindAllStringSubmatch(out.String(), -1) {
		ran++
		if s, _ := strconv.ParseFloat(m[3], 64); s < 2 {
			t.Errorf("%s stopped at %ss, before its 2s budget:\n%s", m[2], m[3], out.String())
		}
	}
	if ran != 4 {
		t.Errorf("%d timing tests timed, want 4:\n%s", ran, out.String())
	}
	for _, want := range []string{"FAIL ct walks_only_on_zeros", ": zeros against random)", "FAIL ct walks_only_the_fixed_pattern", ": fixed against random)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

// TestCtCycles runs testdata/timing's timing tests with DEOX_CT_CYCLES
// (#1944). Forced unavailable, or set to a value other than 1, each test
// says so under its line and the verdicts are those without it. Where the counters can be read, each
// test has its cycles and instructions under its line: the fold that
// does the same work on every input runs the same instructions for
// every class, and each walk, a path taken by one class alone, has its
// instructions differ for that class. Where they cannot be read, every
// test says why under its line, and the test logs the reason and passes:
// the counting itself is what such a host cannot show. On a pull
// request no CI job runs the counting path: GitHub's hosted amd64
// runner refuses the perf event (Permission denied) and arm64 is not a
// target, and main's jobs on this repository's own runners do not run
// this test; it is tested by hand, as window 30 did. A host that must
// count says so with DEOX_CT_CYCLES_REQUIRED=1, and there an
// unavailable reason fails the test, so that a regression cannot hide
// behind "unavailable".
func TestCtCycles(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	// A CT run's output by timing test: each test's line and the lines
	// under it, by the test's name. A closure, so that this file's every
	// edit stays within a test func (scripts/ci-quick.sh's edited tests).
	ctBlocks := func(out string) map[string]string {
		blocks := map[string]string{}
		name := ""
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) >= 3 && (f[0] == "ok" || f[0] == "FAIL") && f[1] == "ct" {
				name = f[2]
			}
			if name != "" {
				blocks[name] += line + "\n"
			}
		}
		return blocks
	}
	run := func(mode string) string {
		t.Helper()
		t.Setenv("DEOX_CT_CYCLES", mode)
		var out strings.Builder
		res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second, CT: true, CTTime: 2 * time.Second}, "testdata/timing", &out)
		if err != nil {
			t.Fatalf("%s: %v\n%s", mode, err, out.String())
		}
		if res.Passed != 6 || res.Failed != 2 {
			t.Errorf("%s: want 6 passed, 2 failed, the verdicts without it; got %d, %d:\n%s", mode, res.Passed, res.Failed, out.String())
		}
		return out.String()
	}
	for mode, want := range map[string]string{
		"force-unavailable": "forced by DEOX_CT_CYCLES=force-unavailable",
		// Only 1 turns the mode on, and any other value is said.
		"yes": "DEOX_CT_CYCLES=yes is neither 1 nor force-unavailable",
	} {
		for name, block := range ctBlocks(run(mode)) {
			if !strings.Contains(block, "     cycles: unavailable: "+want+"\n") {
				t.Errorf("%s: %s does not say %q:\n%s", mode, name, want, block)
			}
		}
	}
	out := run("1")
	blocks := ctBlocks(out)
	// Every timing test, whichever path: none may be lost or untimed.
	if len(blocks) != 4 {
		t.Fatalf("%d timing tests, want 4:\n%s", len(blocks), out)
	}
	if i := strings.Index(out, "cycles: unavailable: "); i >= 0 {
		why, _, _ := strings.Cut(out[i:], "\n")
		for name, block := range blocks {
			if !strings.Contains(block, "     cycles: unavailable: ") {
				t.Errorf("the counters cannot be read here, and %s does not say so:\n%s", name, block)
			}
		}
		if os.Getenv("DEOX_CT_CYCLES_REQUIRED") == "1" {
			t.Fatalf("DEOX_CT_CYCLES_REQUIRED=1, and the counters cannot be read: %s", why)
		}
		t.Logf("the counters cannot be read here, which every test says; the counting is not shown on this host: %s", why)
		return
	}
	for name, block := range blocks {
		if !strings.Contains(block, "     cycles: zeros ") {
			t.Errorf("%s has no cycles under its line:\n%s", name, block)
		}
	}
	for name, want := range map[string]string{
		"does_the_same_work_whatever_the_input": "",
		"compares_in_constant_time":             "",
		"walks_only_on_zeros":                   "instructions differ, a different path: zeros against random",
		"walks_only_the_fixed_pattern":          "instructions differ, a different path: fixed against random",
	} {
		block := blocks[name]
		if want == "" && strings.Contains(block, "instructions differ") {
			t.Errorf("%s runs the same instructions for every class, and they differ:\n%s", name, block)
		}
		if want != "" && !strings.Contains(block, want) {
			t.Errorf("%s takes its walk in one class alone, and its instructions do not say so (%q):\n%s", name, want, block)
		}
	}
}

// TestCtStats holds ctStats's arithmetic: a class's difference from the
// random bytes, and its interval's half-width, 1.96 times Welch's
// standard error, in ticks and in percent; and the fraction cut, which a
// line of four fields, before it was printed, reads as none.
func TestCtStats(t *testing.T) {
	lines := ctStats("x 1.0 300 1.0 0.5\nclass zeros 100 1010.000 10.000 0.090000\nclass fixed 100 1000.000 10.000\nclass random 100 1000.000 10.000\nticks_per_ns 2.000000\n")
	if len(lines) != 3 {
		t.Fatalf("%d lines, want 3: %q", len(lines), lines)
	}
	// d = 10, se = sqrt(100/100 + 100/100) = 1.414…, 1.96·se = 2.77.
	for _, want := range []string{"100 calls (9.0% cut)", "mean 505.0 ns", "+10.0 ±2.8 ticks (+1.0000% ±0.2772%) against random"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("zeros: %q lacks %q", lines[0], want)
		}
	}
	if !strings.Contains(lines[1], "(0.0% cut)") || !strings.Contains(lines[1], "+0.0 ±2.8 ticks") || strings.Contains(lines[2], "against") {
		t.Errorf("fixed or random: %q", lines[1:])
	}
	// DEOX_CT_CYCLES's lines: the t's, an instruction count that differs,
	// and the classes of each quantity, cycles cut, instructions not.
	cyc := ctCycles("x 1.0 300 1.0 0.5\ncycles 0.40 1.20\ninstructions 25.00 0.00\ncycles_class zeros 90 500.000 5.000 0.100000\ncycles_class random 90 500.000 5.000 0.100000\ninstructions_class zeros 100 900.000 0.000\ninstructions_class random 100 890.000 0.000\n")
	want := []string{
		"cycles: zeros 0.4, fixed 1.2; instructions: zeros 25.0, fixed 0.0 (a diagnostic: the ticks are the verdict); instructions differ, a different path: zeros against random",
		"cycles zeros  90 calls (10.0% cut), mean 500.0 cycles, sd 5.0, +0.0 ±1.5 cycles (+0.0000% ±0.2922%) against random",
		"cycles random 90 calls (10.0% cut), mean 500.0 cycles, sd 5.0",
		"instructions zeros  100 calls, mean 900.0 instructions, sd 0.0, +10.0 ±0.0 instructions (+1.1236% ±0.0000%) against random",
		"instructions random 100 calls, mean 890.0 instructions, sd 0.0",
	}
	if strings.Join(cyc, "\n") != strings.Join(want, "\n") {
		t.Errorf("ctCycles:\n%s\nwant\n%s", strings.Join(cyc, "\n"), strings.Join(want, "\n"))
	}
	if got := ctCycles("x 1.0 300 1.0 0.5\ncycles unavailable not on this target: Linux on x86-64 only\n"); len(got) != 1 || got[0] != "cycles: unavailable: not on this target: Linux on x86-64 only" {
		t.Errorf("ctCycles, unavailable: %q", got)
	}
}

// ccWrapper is a C compiler that appends its arguments, on one line, to
// the file $DEOX_TEST_CC_LOG names and then runs $DEOX_TEST_CC with
// them.
const ccWrapper = `package main

import (
	"os"
	"os/exec"
	"strings"
)

func main() {
	f, err := os.OpenFile(os.Getenv("DEOX_TEST_CC_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		os.Exit(3)
	}
	f.WriteString(strings.Join(os.Args[1:], " ") + "\n")
	f.Close()
	cmd := exec.Command(os.Getenv("DEOX_TEST_CC"), os.Args[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		os.Exit(1)
	}
}
`

// TestBenchOptLevel checks that the binary whose benchmarks are timed
// is compiled as a release build is, and the binary of a plain test run
// at the level that compiles fastest: a figure from -bench is that of
// the code a built program runs.
func TestBenchOptLevel(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "cc.log")
	// The compiler is wrapped in a program that notes its arguments: a
	// program and not a shell script, which Windows would not run.
	src := filepath.Join(dir, "wrapper.go")
	if err := os.WriteFile(src, []byte(ccWrapper), 0o644); err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(dir, "ccwrap"+target.Host().ExeSuffix())
	build := exec.Command("go", "build", "-o", wrapper, src)
	build.Env = append(os.Environ(), "GO111MODULE=off", "GOFLAGS=")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the compiler's wrapper: %v\n%s", err, out)
	}
	t.Setenv("DEOX_TEST_CC", hostCC())
	t.Setenv("DEOX_TEST_CC_LOG", log)
	for _, tc := range []struct {
		bench     bool
		mode      string
		want, not string
	}{
		{mode: "fast", want: target.FastLevel, not: "-O2"},
		{mode: "release", want: "-O2", not: target.FastLevel},
		{bench: true, mode: "fast", want: "-O2", not: target.FastLevel},
	} {
		if err := os.RemoveAll(log); err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if _, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second, Bench: tc.bench, Mode: tc.mode, CC: wrapper}, "testdata/benching", &out); err != nil {
			t.Fatalf("bench=%v mode=%s: %v\n%s", tc.bench, tc.mode, err, out.String())
		}
		args, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		flags := " " + strings.ReplaceAll(string(args), "\n", " ") + " "
		if !strings.Contains(flags, " "+tc.want+" ") || strings.Contains(flags, " "+tc.not+" ") {
			t.Errorf("bench=%v mode=%s: the C compiler was run with %q; want %s and no %s", tc.bench, tc.mode, strings.TrimSpace(string(args)), tc.want, tc.not)
		}
	}
}

// stdDirs returns the packages under root, as paths relative to it
// written with slashes, crypto/sha256: the directories that hold .dx
// files, but testdata.
func stdDirs(t *testing.T, root string) []string {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir
		}
		if !d.IsDir() || path == root {
			return nil
		}
		if dx, _ := filepath.Glob(filepath.Join(path, "*.dx")); len(dx) > 0 {
			rel, _ := filepath.Rel(root, path)
			dirs = append(dirs, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reading the standard library: %v", err)
	}
	return dirs
}

// copyStd copies the standard library under dir, with the prelude's
// declaration of List.push given @noalloc, which it does not keep.
func copyStd(t *testing.T, dir string) string {
	t.Helper()
	root := filepath.Join(dir, "std")
	err := filepath.WalkDir("../../std", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("../../std", path)
		to := filepath.Join(root, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if rel == filepath.Join("prelude", "prelude.dx") {
			const push = "@noblock @builtin pub fn (l: mut List[T]) push(x: own T)"
			if !strings.Contains(string(b), push) {
				t.Fatalf("the prelude no longer declares %q", push)
			}
			b = []byte(strings.Replace(string(b), push, "@noalloc "+push, 1))
		}
		return os.WriteFile(to, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// TestEffectsSanitizer runs testdata/effects under deox test -effects,
// over a standard library whose List.push is wrongly declared @noalloc:
// the checker trusts it, and the sanitizer aborts the test that pushes,
// naming the builtin, while the one that keeps the promise passes, and a
// failing assert, declared @noalloc, is the panic it is. Both backends.
func TestEffectsSanitizer(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	std := copyStd(t, t.TempDir())
	backends := []string{"c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "llvm")
	} else {
		t.Log("no clang: the LLVM backend is not run")
	}
	for _, backend := range backends {
		var out strings.Builder
		res, err := Run(Options{StdRoot: std, Effects: true, Backend: backend, Timeout: time.Minute}, "testdata/effects", &out)
		if err != nil {
			t.Fatalf("%s: %v\n%s", backend, err, out.String())
		}
		if res.Passed != 2 || res.Failed != 2 {
			t.Errorf("%s: want 2 passed, 2 failed; got %d, %d:\n%s", backend, res.Passed, res.Failed, out.String())
		}
		for _, want := range []string{"FAIL a_lying_builtin_aborts", "effects: List.push is @noalloc, but it allocates", "ok   an_honest_one_runs",
			"FAIL a_failing_assert_is_a_panic", "panic: assertion failed: a plain failure", "ok   a_declared_c_function_runs"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: output lacks %q:\n%s", backend, want, out.String())
			}
		}
		if strings.Contains(out.String(), "assert is @noalloc") {
			t.Errorf("%s: a failing assert is reported as breaking its effect:\n%s", backend, out.String())
		}
	}
}

// TestBoundSanitizer runs testdata/bound under deox test -effects: the
// checker trusts @bound(n), and the sanitizer aborts the test whose
// loop runs a round past its bound and the one whose function calls
// itself deeper than its own, naming them, while the test within the
// bounds passes. Built without -effects, all three pass. Both backends.
func TestBoundSanitizer(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	backends := []string{"c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "llvm")
	} else {
		t.Log("no clang: the LLVM backend is not run")
	}
	for _, backend := range backends {
		var out strings.Builder
		res, err := Run(Options{StdRoot: "../../std", Effects: true, Backend: backend, Timeout: time.Minute}, "testdata/bound", &out)
		if err != nil {
			t.Fatalf("%s: %v\n%s", backend, err, out.String())
		}
		if res.Passed != 1 || res.Failed != 2 {
			t.Errorf("%s: want 1 passed, 2 failed; got %d, %d:\n%s", backend, res.Passed, res.Failed, out.String())
		}
		for _, want := range []string{"ok   within_their_bounds",
			"FAIL a_loop_past_its_bound", "effects: a loop of bound.settle, line 9, runs more than its @bound(8) rounds",
			"FAIL a_recursion_past_its_bound", "effects: bound.depth calls itself deeper than its @bound(4)"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: output lacks %q:\n%s", backend, want, out.String())
			}
		}
		out.Reset()
		res, err = Run(Options{StdRoot: "../../std", Backend: backend, Timeout: time.Minute}, "testdata/bound", &out)
		if err != nil {
			t.Fatalf("%s: %v\n%s", backend, err, out.String())
		}
		if res.Passed != 3 || res.Failed != 0 {
			t.Errorf("%s, without -effects: want 3 passed; got %d, %d:\n%s", backend, res.Passed, res.Failed, out.String())
		}
	}
}

// TestStdPackagesEffects runs the standard library's tests under the
// sanitizer: no builtin of it breaks what it declares on the paths its
// tests take. Every package under the C backend; under the LLVM backend
// the packages that declare effects.
func TestStdPackagesEffects(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	if testing.Short() {
		t.Skip("-short: the library's tests a second time, under the sanitizer of the effects")
	}
	const root = "../../std"
	tested, _ := stdPackages(t, root)
	declares := map[string]bool{"prelude": true, "math": true, "strings": true, "encoding/binary": true, "sync": true, "atomic": true, "math/complex": true, "math/random": true, "quantum": true, "quantum/owned": true}
	_, err := exec.LookPath("clang")
	for _, pkg := range tested {
		backends := []string{"c"}
		if declares[pkg] && err == nil {
			backends = append(backends, "llvm")
		}
		for _, backend := range backends {
			t.Run(backend+"/"+pkg, func(t *testing.T) {
				if libs := needsLibrary[pkg]; len(libs) > 0 && !haveLibraries(libs) {
					t.Skipf("std/%s binds a library of the system and this machine has no lib%s to link", pkg, strings.Join(libs, " and lib"))
				}
				t.Parallel()
				var out strings.Builder
				res, err := Run(Options{StdRoot: root, Effects: true, Backend: backend, Timeout: stdTestTimeout}, filepath.Join(root, pkg), &out)
				if err != nil {
					t.Fatalf("%v\n%s", err, out.String())
				}
				if res.Failed != 0 || res.Passed == 0 {
					t.Errorf("%d passed, %d failed:\n%s", res.Passed, res.Failed, out.String())
				}
			})
		}
	}
}
