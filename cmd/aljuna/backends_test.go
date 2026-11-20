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

// runForComparison runs bin in dir with no arguments and no input for
// at most ten seconds, and returns what it printed, both streams, cut
// to 200 lines and without addresses and durations, and how it ended.
func runForComparison(t *testing.T, bin, dir string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "ALJUNA_WORKERS=1")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	end := "exit 0"
	if err := cmd.Run(); err != nil {
		end = err.Error()
		if ctx.Err() != nil {
			// A server, or a program that waits for input: both builds
			// are stopped at the same point.
			end = "stopped after ten seconds"
		}
	}
	text := runDuration.ReplaceAllString(runAddress.ReplaceAllString(out.String(), "0x"), "T")
	lines := strings.SplitAfter(text, "\n")
	if len(lines) > 200 {
		lines = lines[:200]
	}
	return strings.Join(lines, "") + "\n" + end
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
	for _, pattern := range []string{"examples/*.aj", "examples/*/", "docs/tutorial/code/*.aj"} {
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
		if c, ll := runForComparison(t, cBin, dir), runForComparison(t, llBin, dir); c != ll {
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
