package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestScrubMarkFollowsTask runs testdata/scrubpark.dx: a task that holds
// a key parks inside its function and resumes, 32 times, and finds
// the scrub's mark it left (#1699). The mark is the task's, switched
// with it at every switch, so it holds on four workers too, where the
// task comes back on another thread: with the mark the thread's, all
// eight there found another. A closure that holds the key, called from
// a function that holds it, parks too, 32 times: its entry did not
// scrub (DX_SCRUB_HELD), and the mark it finds is set and its own. A
// task a holder starts finds no mark, 32 times, so a closure's entry
// there scrubs for itself. Both backends, and under ThreadSanitizer,
// where the switch's two loads and two stores must race with nothing.
func TestScrubMarkFollowsTask(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("testdata", "scrubpark.dx"))
	if err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, b := range []string{"c", "llvm"} {
		for _, tsan := range []bool{false, true} {
			name := b
			if tsan {
				name += "-tsan"
			}
			t.Run(name, func(t *testing.T) {
				if b == "llvm" {
					if _, err := exec.LookPath("clang"); err != nil {
						t.Skip("no clang")
					}
				}
				if tsan && testing.Short() {
					t.Skip("builds the runtime under a sanitizer")
				}
				bin := filepath.Join(dir, "scrubpark-"+name)
				cmd := exec.Command(driver(t), "build", "-backend="+b, "-o", bin, src)
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
				if tsan {
					cmd.Env = append(cmd.Env, "DEOX_CFLAGS=-fsanitize=thread -g")
				}
				if out, err := cmd.CombinedOutput(); err != nil {
					if tsan && (strings.Contains(string(out), "tsan") || strings.Contains(string(out), "sanitize")) {
						t.Skipf("this C compiler has no ThreadSanitizer to link:\n%s", out)
					}
					t.Fatalf("build: %v\n%s", err, out)
				}
				for _, w := range []string{"1", "4"} {
					run := exec.Command(bin)
					run.Env = append(os.Environ(), "DEOX_WORKERS="+w)
					out, err := run.CombinedOutput()
					if err != nil || strings.Contains(string(out), "ThreadSanitizer") {
						t.Fatalf("%s workers: %v\n%s", w, err, out)
					}
					lines := map[string]int{}
					for _, l := range strings.Split(string(out), "\n") {
						lines[l]++
					}
					if got := lines["same 1"]; got != 32 {
						t.Errorf("%s workers: the mark was the task's own after %d parks of 32:\n%s", w, got, out)
					}
					if got := lines["closure same 1"]; got != 32 {
						t.Errorf("%s workers: in a closure under a holder, the mark was the task's own and set after %d parks of 32:\n%s", w, got, out)
					}
					if got := lines["fresh 1"]; got != 32 {
						t.Errorf("%s workers: a task a holder started began with no mark %d times of 32:\n%s", w, got, out)
					}
				}
			})
		}
	}
}
