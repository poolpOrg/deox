package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// treeModule writes a module of three packages, one whose tests pass,
// one with a test that fails, one with no tests, and directories that
// hold no package of the tree.
func treeModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"deox.mod":           "module example.com/tree\n",
		"good/good.dx":       "pub fn double(n: int) -> int {\n    if n < 0 {\n        return 0\n    }\n    return n * 2\n}\n",
		"good/good_test.dx":  "@test fn doubles() {\n    assert(double(2) == 4, \"double\")\n}\n\n@test fn again() {\n    assert(double(3) == 6, \"double\")\n}\n",
		"bad/deep/bad.dx":    "pub fn half(n: int) -> int {\n    return n / 2\n}\n",
		"bad/deep/b_test.dx": "@test fn halves() {\n    assert(half(4) == 3, \"half of four\")\n}\n",
		"plain/plain.dx":     "pub fn one() -> int {\n    return 1\n}\n",
		"testdata/x/x.dx":    "this is not a program\n",
		".hidden/h.dx":       "nor is this\n",
		"_old/o.dx":          "nor this\n",
		"vendor/v/v.dx":      "nor this\n",
		"docs/readme.txt":    "no package here\n",
	}
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestTreePattern checks which arguments name a tree, and which
// directories of one hold a package.
func TestTreePattern(t *testing.T) {
	for arg, want := range map[string]string{"...": ".", "./...": ".", "std/...": "std", "/abs/x/...": "/abs/x", "/...": "/"} {
		if root, ok := treePattern(arg); !ok || root != want {
			t.Errorf("treePattern(%q) = %q, %v, want %q", arg, root, ok, want)
		}
	}
	for _, arg := range []string{"std", "std/..", "a...", "....dx"} {
		if _, ok := treePattern(arg); ok {
			t.Errorf("treePattern(%q) says it is a tree", arg)
		}
	}
	root := treeModule(t)
	dirs, err := packageDirs(root)
	if err != nil {
		t.Fatal(err)
	}
	var rel []string
	for _, d := range dirs {
		r, _ := filepath.Rel(root, d)
		rel = append(rel, filepath.ToSlash(r))
	}
	if got := strings.Join(rel, " "); got != "bad/deep good plain" {
		t.Errorf("the packages of the tree: %s, want bad/deep good plain", got)
	}
}

// TestTestTree runs `deox test ./...` on the module: a line per
// package in order, the output of the one that failed, the count, the
// exit status, and with -cover the figure and the merged profile of
// the whole tree, which `deox cover` then reads from a directory
// inside the module.
func TestTestTree(t *testing.T) {
	t.Parallel()
	cache, root := t.TempDir(), treeModule(t)
	out, errs, code := cli(t, cache, root, "", "test", "./...")
	if code != 1 || errs != "" {
		t.Fatalf("deox test ./...: exit %d\n%s%s", code, out, errs)
	}
	for _, want := range []string{
		"FAIL halves",
		"panic: assertion failed: half of four",
		"\nFAIL  bad/deep  0 passed, 1 failed\n",
		"\nok    good      2 passed\n",
		"\n-     plain     no tests\n",
		"\nFAIL: 1 of 2 packages failed, 2 tests passed, 1 failed\n",
	} {
		if !strings.Contains("\n"+out, want) {
			t.Errorf("the output lacks %q", want)
		}
	}
	// A package that passed keeps its output to itself, and the lines
	// are in the order of the directories.
	if strings.Contains(out, "ok   doubles") || strings.Index(out, "FAIL  bad/deep") > strings.Index(out, "ok    good") {
		t.Errorf("the output shows a passing package's tests, or is out of order")
	}
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}
	for _, junk := range []string{"testdata", "hidden", "_old", "vendor", "docs"} {
		if strings.Contains(out, junk) {
			t.Errorf("the tree's tests went into %s:\n%s", junk, out)
		}
	}

	// With the failing test put right, and coverage, one at a time.
	if err := os.WriteFile(filepath.Join(root, "bad", "deep", "b_test.dx"), []byte("@test fn halves() {\n    assert(half(4) == 2, \"half of four\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(t.TempDir(), "tree.out")
	out, errs, code = cli(t, cache, root, "", "test", "-p", "1", "-cover", "-covermode=count", "-coverprofile="+profile, "...")
	if code != 0 || errs != "" {
		t.Fatalf("deox test -cover ...: exit %d\n%s%s", code, out, errs)
	}
	for _, want := range []string{
		"ok    bad/deep  1 passed, coverage: 100.0% of statements\n",
		"ok    good      2 passed, coverage: 66.7% of statements\n",
		"-     plain     no tests\n",
		// Three of the four statements of the two packages ran.
		"ok: 2 packages, 3 tests passed, coverage: 75.0% of statements\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	text, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mode: count\n", "bad/deep/bad.dx:2.5,2.17 1 1\n", "good/good.dx:5.5,5.17 1 2\n", "good/good.dx:3.9,3.17 1 0\n"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("the merged profile lacks %q:\n%s", want, text)
		}
	}
	// The report, from a directory two levels inside the module: the
	// sources are found from the module's root, and each package has
	// its line.
	report, errs, code := cli(t, cache, filepath.Join(root, "bad", "deep"), "", "cover", "-func="+profile)
	if code != 0 {
		t.Fatalf("deox cover -func from inside the module: exit %d: %s", code, errs)
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(report), "\n") {
		lines = append(lines, strings.Join(strings.Fields(l), " "))
	}
	want := "bad/deep/bad.dx:1: half 100.0%\nbad/deep: (package) 100.0%\ngood/good.dx:1: double 66.7%\ngood: (package) 66.7%\ntotal: (statements) 75.0%"
	if strings.Join(lines, "\n") != want {
		t.Errorf("deox cover -func prints\n%s\nwant\n%s", strings.Join(lines, "\n"), want)
	}

	if _, errs, code := cli(t, cache, root, "", "test", "docs/..."); code != 1 || !strings.Contains(errs, "no package under docs") {
		t.Errorf("deox test docs/...: exit %d: %s", code, errs)
	}
	if _, errs, code := cli(t, cache, root, "", "test", "-p", "0", "./..."); code != 2 || !strings.Contains(errs, "-p takes the number of packages") {
		t.Errorf("deox test -p 0: exit %d: %s", code, errs)
	}
}

// TestTestTreeTimes checks that -ct and -cttime reach each package's
// run under DIR/...: a timing test that stops at the first difference
// passes as a test and fails once timed.
func TestTestTreeTimes(t *testing.T) {
	t.Parallel()
	cache, root := t.TempDir(), t.TempDir()
	src := "@ct_test(256)\nfn stops_at_the_first_difference(input: string) {\n    let mut i: int = 0\n    while i < 256 && input[i] == 0 {\n        i += 1\n    }\n    assert(!(i == 255 && input[255] == 1), \"a difference in the last byte alone\")\n}\n"
	for name, text := range map[string]string{"deox.mod": "module example.com/timed\n", "early/early_test.dx": src, "early/early.dx": "pub fn one() -> int {\n    return 1\n}\n"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, errs, code := cli(t, cache, root, "", "test", "./..."); code != 0 {
		t.Fatalf("deox test ./..., untimed: exit %d\n%s%s", code, out, errs)
	}
	out, errs, code := cli(t, cache, root, "", "test", "-ct", "-cttime=2s", "./...")
	if code != 1 || !strings.Contains(out, "ct stops_at_the_first_difference") {
		t.Fatalf("deox test -ct ./...: exit %d, and the timing test was not timed and failed\n%s%s", code, out, errs)
	}
}

// TestTestTreeNotBuilt: a package with no file for this machine, a
// board's, is skipped when ./... finds it and fails when named, and
// the failure names its file and the condition that left it out. A
// run that ./... found does not pass that on: outer's test, itself
// found by ./..., names ../board to a deox test of its own, which
// fails (DEOX_TEST_MATCHED is gone once read).
func TestTestTreeNotBuilt(t *testing.T) {
	t.Parallel()
	cache, root := t.TempDir(), t.TempDir()
	files := map[string]string{
		"outer/outer.dx": "pub fn three() -> int => 3\n",
		"outer/outer_test.dx": "import \"os/process\"\nimport \"strings\"\n\n" +
			"@test fn named_board_fails() {\n" +
			"    let cmd = process.command(" + strconv.Quote(driver(t)) + ", [string][\"test\", \"../board\"])\n" +
			"    match cmd.run() {\n" +
			"        Ok(out) => assert(out.status != 0 && strings.contains(out.stdout, \"board.dx: \"), f\"deox test ../board: status {out.status}\\n{out.stdout}{out.stderr}\")\n" +
			"        Err(e)  => panic(f\"deox test ../board: {e.message()}\")\n" +
			"    }\n" +
			"}\n",
		"deox.mod":            "module example.com/mixed\n",
		"good/good.dx":        "pub fn one() -> int => 1\n",
		"hosted/h.dx":         "@build(os != \"none\")\n\npub fn h() -> int => 4\n",
		"hosted/h_test.dx":    "@build(os != \"none\")\n\n@test fn hs() { assert(h() == 4) }\n",
		"good/good_test.dx":   "@test fn ones() { assert(one() == 1) }\n",
		"board/board.dx":      "@build(os == \"none\")\n\npub fn two() -> int => 2\n",
		"board/board_test.dx": "@build(os == \"none\")\n\n@test fn twos() { assert(two() == 2) }\n",
	}
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, errs, code := cli(t, cache, root, "", "test", "./...")
	if code != 0 || !strings.Contains(out, "ok    good") || !strings.Contains(out, "ok    outer") || !strings.Contains(out, "ok    hosted") || !strings.Contains(out, "board") {
		t.Errorf("deox test ./...: exit %d\n%s%s", code, out, errs)
	}
	out, errs, code = cli(t, cache, root, "", "test", "./board")
	if code != 1 || !strings.Contains(out, "\tboard.dx: @build(os == \"none\")\n") {
		t.Errorf("deox test ./board: exit %d\n%s%s", code, out, errs)
	}
}

// TestTreeTargetArgs: a tree's packages are each run for the target the
// command was given (#1566). android and iossimulator are checked here
// alone: running their tests needs adb or simctl, which this test does
// not.
func TestTreeTargetArgs(t *testing.T) {
	for _, tc := range []struct {
		target, sysroot string
		want            string
	}{
		{"", "", ""},
		{"wasi/wasm32", "", "-target wasi/wasm32"},
		{"android/arm64", "", "-target android/arm64"},
		// Another C library on the same system and architecture is not
		// this machine: on a linux/amd64 host, musl's build is passed on.
		{"linux-musl/amd64", "", "-target linux-musl/amd64"},
		{"iossimulator/arm64", "/sdk", "-target iossimulator/arm64 -sysroot /sdk"},
		{"", "/sys", "-sysroot /sys"},
	} {
		tg := target.Host()
		if tc.target != "" {
			var err error
			if tg, err = target.Parse(tc.target); err != nil {
				t.Fatal(err)
			}
		}
		if got := strings.Join(treeTargetArgs(tg, tc.sysroot), " "); got != tc.want {
			t.Errorf("treeTargetArgs(%s, %q) = %q, want %q", tg, tc.sysroot, got, tc.want)
		}
	}
}

// TestRerunLines: under -ctrerun a passing package's output is left out
// of a tree run, as any pass is, but its reruns are kept, each under
// its test's line; a test without a rerun, and the figures under a
// test, are not.
func TestRerunLines(t *testing.T) {
	output := "ok   plain (1ms)\n" +
		"ok   ct grows (|t| = 3.7 over 1000 calls, 10s; zeros 3.7, fixed 0.4)\n" +
		"     zeros  1000 calls (10.0% cut), mean 100.0 ticks, sd 5.0\n" +
		"     rerun 1m0s: zeros |t| 9.1 (was 3.7), 1.00 of the √6 growth: grew\n" +
		"ok   ct low (|t| = 1.5 over 1000 calls, 10s; zeros 1.5, fixed 0.2)\n" +
		"ok   ct stays (|t| = 3.1 over 1000 calls, 10s; zeros 0.5, fixed 3.1)\n" +
		"     rerun 1m0s: fixed |t| 1.2 (was 3.1), 0.16 of the √6 growth: did not grow\n" +
		"ok   ct both (|t| = 3.2 over 1000 calls, 10s; zeros 3.2, fixed 3.1)\n" +
		"     rerun 1m0s: zeros |t| 3.3 (was 3.2), 0.42 of the √6 growth: did not grow\n" +
		"     rerun 1m0s: fixed |t| 8.0 (was 3.1), 1.05 of the √6 growth: grew\n" +
		"ok: 5 passed\n"
	got := strings.Join(rerunLines([]byte(output)), "\n")
	want := "ok   ct grows (|t| = 3.7 over 1000 calls, 10s; zeros 3.7, fixed 0.4)\n" +
		"     rerun 1m0s: zeros |t| 9.1 (was 3.7), 1.00 of the √6 growth: grew\n" +
		"ok   ct stays (|t| = 3.1 over 1000 calls, 10s; zeros 0.5, fixed 3.1)\n" +
		"     rerun 1m0s: fixed |t| 1.2 (was 3.1), 0.16 of the √6 growth: did not grow\n" +
		"ok   ct both (|t| = 3.2 over 1000 calls, 10s; zeros 3.2, fixed 3.1)\n" +
		"     rerun 1m0s: zeros |t| 3.3 (was 3.2), 0.42 of the √6 growth: did not grow\n" +
		"     rerun 1m0s: fixed |t| 8.0 (was 3.1), 1.05 of the √6 growth: grew"
	if got != want {
		t.Errorf("rerun lines:\n%s\nwant:\n%s", got, want)
	}
	if lines := rerunLines([]byte("ok   ct low (|t| = 1.5)\nok: 1 passed\n")); len(lines) != 0 {
		t.Errorf("no rerun, yet %q", lines)
	}
}
