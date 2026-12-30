package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestStackWrap: a frame larger than the stack check's margin, near the
// size of a whole task stack, must end in the overflow's panic and never
// write over what lies below the stack (#2358). testdata/stackwrap's
// scenarios: a task just above a victim task in a slab of stacks, which
// has no guard page between them, calls a 256, 300 or 512 KiB local; the
// first task of a slab calls the 300 KiB one; the main task calls a
// 9 MiB one on its 8 MiB. The check masked the stack pointer to find the
// stack's base, and a frame that took it into the neighbouring stack,
// above that stack's margin, passed and wrote over the neighbour. Under
// both backends, and under ASan, whose frames the C backend's check read
// at their top; and a debug build (-g, -O0), whose units are compiled
// by the names their #line directives use, in the debug directory, where
// a split unit must be written and nowhere else. The task stack is
// pinned to 256 KiB (DEOX_STACK), which ASan would make four times
// larger.
func TestStackWrap(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs a program per backend and sanitizer")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/stackwrap.dx")
	scenarios := []string{"victim256", "victim300", "victim512", "lowest300", "main9m"}
	for _, backend := range []string{"c", "llvm"} {
		for _, variant := range []string{"plain", "asan", "debug"} {
			t.Run(backend+"/"+variant, func(t *testing.T) {
				if backend == "llvm" {
					if _, err := exec.LookPath("clang"); err != nil {
						t.Skip("no clang")
					}
				}
				cflags := ""
				if variant == "asan" {
					cflags = "-fsanitize=address -g"
				}
				bin := filepath.Join(t.TempDir(), "stackwrap")
				args := []string{"build", "-backend=" + backend, "-o", bin, src}
				if variant == "debug" {
					args = append([]string{"build", "-g"}, args[1:]...)
				}
				cwd := t.TempDir()
				cmd := exec.Command(driver(t), args...)
				cmd.Dir = cwd
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS="+cflags)
				if out, err := cmd.CombinedOutput(); err != nil {
					if cflags != "" && strings.Contains(string(out), "sanitize") {
						t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
					}
					t.Fatalf("build: %v\n%s", err, out)
				}
				if left, _ := os.ReadDir(cwd); len(left) > 0 {
					t.Errorf("the build wrote %s and more in the directory it ran in", left[0].Name())
				}
				for _, s := range scenarios {
					ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
					run := exec.CommandContext(ctx, bin, s)
					run.Env = append(os.Environ(), "DEOX_STACK=262144", "ASAN_OPTIONS=detect_leaks=0")
					out, _ := run.CombinedOutput()
					cancel()
					text := string(out)
					if !strings.Contains(text, "panic: stack overflow\n") || strings.Contains(text, "returned ") || strings.Contains(text, "OVERWRITTEN") {
						t.Errorf("%s: want the overflow's panic, and no frame returning over another stack:\n%s", s, atomicTail(text, 12))
					}
				}
			})
		}
	}
}
