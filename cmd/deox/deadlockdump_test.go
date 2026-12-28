package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestDeadlockDumpASan: the deadlock report's task dump walks a parked
// task's stack, every live frame of it, the redzones AddressSanitizer
// poisons between a frame's locals among them. The walk reads only the
// task's own stack, from its saved stack pointer to the task pointer at
// its top, and is not instrumented (deox.c, DX_STACK_WALK): under the
// sanitizer the report is the plain build's, with the parked task's
// frame, and no AddressSanitizer report (#2053, a stack-buffer-underflow
// in dx_dump_scan). Under both backends, and again built with -g, whose
// frame pointers the dump follows instead (dx_prof_chain).
func TestDeadlockDumpASan(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("the dump scans a stack without frame pointers on linux/amd64 only (DX_DUMP_SCAN)")
	}
	t.Parallel()
	src, err := filepath.Abs(filepath.Join("testdata", "deadlock_dump.dx"))
	if err != nil {
		t.Fatal(err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	backends := []string{"c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "llvm")
	}
	for _, mode := range []string{"", "-g"} {
		for _, backend := range backends {
			t.Run(backend+mode, func(t *testing.T) {
				bin := filepath.Join(t.TempDir(), "deadlock_dump")
				args := []string{"build", "-backend=" + backend, "-o", bin, src}
				if mode != "" {
					args = []string{"build", mode, "-backend=" + backend, "-o", bin, src}
				}
				build := exec.Command(driver(t), args...)
				build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address -g")
				if out, err := build.CombinedOutput(); err != nil {
					if strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize") {
						t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
					}
					t.Fatalf("build: %v\n%s", err, out)
				}
				cmd := exec.Command(bin)
				done := time.AfterFunc(60*time.Second, func() { cmd.Process.Kill() })
				defer done.Stop()
				out, err := cmd.CombinedOutput()
				s := string(out)
				if strings.Contains(s, "AddressSanitizer") {
					t.Fatalf("the sanitizer reported:\n%s", s)
				}
				if err == nil || !strings.Contains(s, deadlockReport) {
					t.Fatalf("no deadlock report: %v\n%s", err, s)
				}
				// The parked task was walked: its wait and its frame.
				if !strings.Contains(s, "[chan receive on ") || !strings.Contains(s, "  at <closure 1>") {
					t.Errorf("the parked task's frame is not in the dump:\n%s", s)
				}
			})
		}
	}
}
