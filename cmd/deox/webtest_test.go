package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// nodeTests runs the tests of a directory deox web -test wrote with
// deox_test.js under node, as its page would: the report to the
// process's output, and a status of 1 when a test failed.
const nodeTests = `import { runTests } from "./deox_test.js";
import { readFileSync } from "node:fs";
const r = await runTests(readFileSync("tests.wasm"), { stdout: (t) => process.stdout.write(t) });
process.exitCode = r.failed > 0 ? 1 : 0;
`

var (
	// reportTime is the time on a test's line of a report.
	reportTime = regexp.MustCompile(`(?m)^(ok  |FAIL) (\S+) \([^)]*\)$`)
	// reportTrace is a line of a native panic's backtrace, which a
	// module in a page has no means to print.
	reportTrace = regexp.MustCompile(`(?m)^ {7}at .*\n`)
)

// sameReport is a report with its times and backtraces set aside.
func sameReport(s string) string {
	return reportTrace.ReplaceAllString(reportTime.ReplaceAllString(s, "$1 $2 (T)"), "")
}

// TestWebTests builds a package's tests with deox web -test and runs
// them under node with the deox_test.js it writes: each test in a fresh
// instance of the module, so a panic fails its own test alone, and the
// report is deox test's, times and backtraces aside (docs/course.md,
// step 3). The packages are the tutorial's textkit/slug, whose tests
// pass, and one with a failing test and one that panics after printing,
// and one whose tests panic holding a value with a drop, one of them a
// drop that panics too (#2254).
func TestWebTests(t *testing.T) {
	wasmReady(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	pkgs := map[string]string{
		"slug":     filepath.Join(wd, "..", "..", "docs", "tutorial", "code", "12_modules", "textkit", "slug"),
		"webtests": filepath.Join(wd, "testdata", "webtests"),
		// A panic's message is the first line, before its drops' output,
		// and a drop's panic comes after it, not in its place (#2254).
		"webdrops": filepath.Join(wd, "testdata", "webdrops"),
	}
	cache := t.TempDir()
	for name, pkg := range pkgs {
		want, errs, code := cli(t, cache, pkg, "", "test", ".")
		if code != 0 && code != 1 {
			t.Fatalf("deox test %s: exit %d\n%s%s", name, code, want, errs)
		}
		if name == "webtests" && !strings.Contains(want, "before the panic") {
			t.Fatalf("deox test %s does not show what its failing test printed:\n%s", name, want)
		}
		for _, backend := range wasmBackends {
			t.Run(name+"/"+backend, func(t *testing.T) {
				out := filepath.Join(t.TempDir(), "web")
				if o, errs, code := cli(t, cache, pkg, "", "web", "-test", "-backend="+backend, "-o", out, "."); code != 0 {
					t.Fatalf("deox web -test: exit %d\n%s%s", code, o, errs)
				}
				for _, f := range []string{"tests.wasm", "deox_host.js", "deox_test.js", "index.html"} {
					if _, err := os.Stat(filepath.Join(out, f)); err != nil {
						t.Fatalf("deox web -test wrote no %s", f)
					}
				}
				if err := os.WriteFile(filepath.Join(out, "run.mjs"), []byte(nodeTests), 0o644); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command("node", "run.mjs")
				cmd.Dir = out
				got, err := cmd.Output()
				if code := cmd.ProcessState.ExitCode(); code != map[bool]int{true: 1, false: 0}[strings.Contains(want, "FAIL")] {
					t.Errorf("node exited with %d (%v)", code, err)
				}
				if sameReport(string(got)) != sameReport(want) {
					t.Errorf("the page's report is not deox test's\n--- page\n%s--- deox test\n%s", got, want)
				}
			})
		}
	}
}

// TestWebTestsUsage checks that deox web -test takes a directory with tests.
func TestWebTestsUsage(t *testing.T) {
	wasmReady(t)
	dir, cache := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plain.dx"), []byte("fn one() -> int {\n    return 1\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, code := cli(t, cache, dir, "", "web", "-test", "plain.dx"); code != 2 || !strings.Contains(errs, "takes a package directory") {
		t.Errorf("deox web -test FILE: exit %d: %s", code, errs)
	}
	if _, errs, code := cli(t, cache, dir, "", "web", "-test", "-o", filepath.Join(dir, "web"), "."); code != 1 || !strings.Contains(errs, "no tests in") {
		t.Errorf("deox web -test on a package without tests: exit %d: %s", code, errs)
	}
}
