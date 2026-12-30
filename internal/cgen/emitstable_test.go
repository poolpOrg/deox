package cgen

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestEmitStable checks and emits each program of a fixed set more than
// once, C and LLVM IR, and compares the outputs byte for byte (#2248):
// the object cache keys on the emitted text, a diff of emitted code is
// how a change is shown to cost nothing, and a build that is the same
// every time needs it. A Go map ranged over where order shows in the
// output gives a different text on some run; Go varies a map's order
// from one range to the next, within one process, so two runs here
// find what two builds would. What two runs catch is a matter of odds:
// a map of eight entries or fewer is ranged from a random offset, so
// two captures out of order show on half the runs, and a larger one,
// as prof.dx's thirteen were, near surely. DEOX_EMIT_RUNS=8 is the
// sweep to run after a change near a map the output follows (gpu's
// review of #2252).
//
// The set: internal/cgen's programs, cmd/deox's and its cycledrop
// programs, and the examples written as one file, each that checks
// alone. DEOX_EMIT_RUNS raises the number of runs from 2.
func TestEmitStable(t *testing.T) {
	runs := 2
	if s := os.Getenv("DEOX_EMIT_RUNS"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 2 {
			t.Fatalf("DEOX_EMIT_RUNS=%s: want a number of at least 2", s)
		}
		runs = n
	}
	var files []string
	for _, g := range []string{"testdata/*.dx", "../../cmd/deox/testdata/*.dx", "../../cmd/deox/testdata/cycledrop/*.dx", "../../examples/*.dx"} {
		m, err := filepath.Glob(g)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	sort.Strings(files)
	emit := func(path string, src []byte) (c, cl, ll string, ok bool) {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, filepath.Base(path), src)
		if len(errs) > 0 {
			return "", "", "", false
		}
		c, err := Generate(info)
		if err != nil {
			return "", "", "", false
		}
		cl, ll, err = GenerateLLVM(info)
		if err != nil {
			return "", "", "", false
		}
		return c, cl, ll, true
	}
	// One subtest a program, in parallel: each checks and emits its
	// program on its own, and nothing is shared but the standard library
	// read from disk.
	var emitted atomic.Int64
	t.Run("programs", func(t *testing.T) {
		for _, f := range files {
			t.Run(filepath.ToSlash(f), func(t *testing.T) {
				t.Parallel()
				src, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				c0, cl0, ll0, ok := emit(f, src)
				if !ok {
					// A program of several files, one that needs a header
					// or a dependency, or an err fixture: not this test's.
					t.Skip("does not check alone")
				}
				emitted.Add(1)
				for i := 1; i < runs; i++ {
					c, cl, ll, _ := emit(f, src)
					if c != c0 {
						t.Errorf("the C differs from one emit to the next (run %d)", i+1)
					}
					if cl != cl0 || ll != ll0 {
						t.Errorf("the LLVM backend's C or IR differs from one emit to the next (run %d)", i+1)
					}
					if c != c0 || cl != cl0 || ll != ll0 {
						break
					}
				}
			})
		}
	})
	n := int(emitted.Load())
	if n < 150 {
		t.Errorf("only %d of %d programs checked and emitted; the set is meant to hold every single-file program there", n, len(files))
	}
	t.Logf("%d programs emitted %d times each, C and LLVM", n, runs)
}
