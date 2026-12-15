package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestScrubMarkKeptByForeignCall holds the stack scrub's mark of a task
// that holds a key across a C call whose result holds a secret, whose
// thunk scrubs on the system stack (#1811): the mark after the call is
// the one before, in 32 tasks, on one worker and on four, where a
// worker's system stack lies below the task's.
func TestScrubMarkKeptByForeignCall(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("testdata", "scrubforeign.dx"))
	if err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, b := range []string{"c", "llvm"} {
		t.Run(b, func(t *testing.T) {
			if b == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			bin := filepath.Join(dir, "scrubforeign-"+b)
			cmd := exec.Command(driver(t), "build", "-backend="+b, "-o", bin, src)
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			for _, w := range []string{"1", "4"} {
				run := exec.Command(bin)
				run.Env = append(os.Environ(), "DEOX_WORKERS="+w)
				out, err := run.CombinedOutput()
				if err != nil {
					t.Fatalf("%s workers: %v\n%s", w, err, out)
				}
				if got := strings.Count(string(out), "same 1\n"); got != 32 {
					t.Errorf("%s workers: the mark was the task's own after the C call in %d tasks of 32:\n%s", w, got, out)
				}
			}
		})
	}
}
