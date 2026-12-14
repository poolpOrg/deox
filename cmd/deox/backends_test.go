package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// What differs from one run of a program to the next whatever built
// it: an address, and a duration.
var (
	runAddress  = regexp.MustCompile(`0x[0-9a-f]+`)
	runDuration = regexp.MustCompile(`[0-9.]+ *(?:ms|µs|ns|s)\b`)
)

// comparisonArgs are the arguments a program is compared with: a
// smaller run it already takes, for one that computes for long with
// none. examples/ray.dx renders 1200 by 675 at 64 samples by default,
// past ten seconds on one worker, and 160 by 90 at 8 in well under one;
// so its default render is not exercised here. scripts/backends.sh's
// args_for holds the same.
var comparisonArgs = map[string][]string{
	"examples/ray.dx": {"160", "90", "8"},
}

// comparisonWaits are the programs that wait by design (a server for a
// connection): stopped under both backends with the same output, they
// agree. Any other program stopped at the limit fails as timed out: two
// stopped runs print the same and compare nothing (examples/ray.dx
// passed so, #1635, #1674). scripts/backends.sh's waits holds the same.
// None today: run with no argument, every example that serves prints
// its usage and ends.
var comparisonWaits = map[string]bool{}

// runForComparison runs bin in dir with args and no input for at most
// ten seconds, and returns what it printed, both streams, cut to 200
// lines and without addresses and durations, and how it ended, and
// whether it was stopped at the limit.
func runForComparison(t *testing.T, bin, dir string, args ...string) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEOX_WORKERS=1")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	end, stopped := "exit 0", false
	if err := cmd.Run(); err != nil {
		end = err.Error()
		if ctx.Err() != nil {
			end, stopped = "stopped after ten seconds", true
		}
	}
	text := runDuration.ReplaceAllString(runAddress.ReplaceAllString(out.String(), "0x"), "T")
	lines := strings.SplitAfter(text, "\n")
	if len(lines) > 200 {
		lines = lines[:200]
	}
	return strings.Join(lines, "") + "\n" + end, stopped
}

// TestBackendsAgreeOnExamples builds every example and every program
// of the tutorial with both backends. One that builds under the C
// backend must build under LLVM, and the two programs, run with no
// arguments and no input, must print the same and end the same. A
// program the C backend refuses is one the tutorial shows for its
// error, and is passed over. It is the long comparison of the two
// backends: skipped under -short and without clang.
func TestBackendsAgreeOnExamples(t *testing.T) {
	if testing.Short() {
		t.Skip("builds every example twice")
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang")
	}
	driver(t) // skips where there is no C compiler
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var programs []string
	for _, pattern := range []string{"examples/*.dx", "examples/*/", "docs/tutorial/code/*.dx"} {
		found, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range found {
			if st, err := os.Stat(p); err != nil || (st.IsDir() != strings.HasSuffix(pattern, "/")) {
				continue
			}
			programs = append(programs, p)
		}
	}
	if len(programs) < 40 {
		t.Fatalf("only %d examples and tutorial programs found under %s", len(programs), root)
	}
	cache := t.TempDir()
	built, same := 0, 0
	for i, p := range programs {
		rel, _ := filepath.Rel(root, p)
		dir := t.TempDir()
		build := func(backend string) (string, string, bool) {
			out := filepath.Join(dir, fmt.Sprintf("p%d.%s", i, backend))
			_, errs, code := cli(t, cache, root, "", "build", "-backend="+backend, "-o", out, p)
			return out, errs, code == 0
		}
		cBin, _, ok := build("c")
		if !ok {
			continue
		}
		built++
		llBin, errs, ok := build("llvm")
		if !ok {
			t.Errorf("%s builds under the C backend and not under LLVM:\n%s", rel, errs)
			continue
		}
		args := comparisonArgs[filepath.ToSlash(rel)]
		c, cStopped := runForComparison(t, cBin, dir, args...)
		ll, llStopped := runForComparison(t, llBin, dir, args...)
		name := strings.TrimSuffix(filepath.Base(rel), ".dx")
		if (cStopped || llStopped) && !(cStopped && llStopped && comparisonWaits[name]) {
			which := map[[2]bool]string{{true, false}: "C", {false, true}: "LLVM", {true, true}: "C and the LLVM"}[[2]bool{cStopped, llStopped}]
			t.Errorf("%s: timed out after ten seconds under the %s backend", rel, which)
			continue
		}
		if c != ll {
			t.Errorf("%s: the two backends' programs differ.\nC:\n%s\nLLVM:\n%s", rel, c, ll)
			continue
		}
		same++
	}
	if built < 40 {
		t.Errorf("only %d of %d programs build under the C backend", built, len(programs))
	}
	t.Logf("%d programs, %d built by both backends, %d with the same output", len(programs), built, same)
}

// TestBackendsListsAgree holds scripts/backends.sh to the lists of the
// test above: its waits (the programs stopped under both that agree)
// and its args_for (the smaller runs) are comparisonWaits and
// comparisonArgs, so the two comparisons of the backends treat every
// program the same.
func TestBackendsListsAgree(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "scripts/backends.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	m := regexp.MustCompile(`(?m)^waits=\$\{BACKENDS_WAITS:-([^}]*)\}$`).FindStringSubmatch(script)
	if m == nil {
		t.Fatal("scripts/backends.sh has no waits=${BACKENDS_WAITS:-...} line")
	}
	waits := map[string]bool{}
	for _, name := range strings.Split(m[1], "|") {
		if name != "" {
			waits[name] = true
		}
	}
	if fmt.Sprint(waits) != fmt.Sprint(comparisonWaits) {
		t.Errorf("scripts/backends.sh waits %v, comparisonWaits %v", waits, comparisonWaits)
	}
	args := map[string][]string{}
	for _, c := range regexp.MustCompile(`(?m)^\t(\S+)\) echo "([^"]*)" ;;$`).FindAllStringSubmatch(script, -1) {
		args[c[1]] = strings.Fields(c[2])
	}
	if fmt.Sprint(args) != fmt.Sprint(comparisonArgs) {
		t.Errorf("scripts/backends.sh args_for %v, comparisonArgs %v", args, comparisonArgs)
	}
}
