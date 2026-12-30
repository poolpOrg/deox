package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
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

// TestStackUse: splitting large frames does not make a program use
// more stack (#2358). testdata/stackwrap/stackuse.dx runs six shapes in
// a fresh task of a 512 KiB stack and prints the deepest byte it
// touched: four over a 128 KiB array (a local, a generic instance's, a
// parameter's, a result's), and two recursions of 64 KiB frames to a
// depth of 3, one by itself and one through another split function,
// which go through their wrappers. C's generic shape at the merge base
// (507,904 bytes, rename's figure) ends in a panic on a 512 KiB stack. Before the inline copies the split cost twice the
// frame on LLVM, four times through a generic instance's bridge, as each
// body was called rather than inlined into a split caller. The bounds
// are each shape's use at the merge base the split was measured against
// (eb3c470de), with 3% over it.
func TestStackUse(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program per backend")
	}
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("the bounds are those measured on Linux amd64")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/stackuse.dx")
	base := map[string]map[string]int{
		"c":    {"local": 262552, "generic": 507904, "param": 262552, "ret": 262552, "rec": 262632, "mutual": 262664},
		"llvm": {"local": 131544, "generic": 131560, "param": 131544, "ret": 131544, "rec": 262728, "mutual": 262728},
	}
	used := regexp.MustCompile(`^(\w+) -?\d+ used (\d+)\n$`)
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			bin := filepath.Join(t.TempDir(), "stackuse")
			cmd := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			for shape, was := range base[backend] {
				run := exec.Command(bin, shape)
				run.Env = append(os.Environ(), "DEOX_STACK=524288")
				out, err := run.CombinedOutput()
				m := used.FindStringSubmatch(string(out))
				if err != nil || m == nil || m[1] != shape {
					t.Errorf("%s: %v\n%s", shape, err, out)
					continue
				}
				n, _ := strconv.Atoi(m[2])
				if limit := was + was*3/100; n > limit {
					t.Errorf("%s uses %d bytes of stack, over the merge base's %d and 3%% (%d)", shape, n, was, limit)
				}
			}
		})
	}
}

// TestStackWide: a split function of many parameters builds and runs
// in either mode (#2396): at -O0 its wrapper makes no tail call and
// passes the parameters on in an area of its own, which its allowance
// (framesplit.WrapperAllowance) counts. 64 integer parameters once gave
// "internal: frame estimate" at -fast on x86-64, where 56 passed.
func TestStackWide(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program per backend and mode")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/wide.dx")
	for _, backend := range []string{"c", "llvm"} {
		for _, mode := range []string{"-fast", "-O"} {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			bin := filepath.Join(t.TempDir(), "wide")
			cmd := exec.Command(driver(t), "build", mode, "-backend="+backend, "-o", bin, src)
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s %s: build: %v\n%s", backend, mode, err, out)
				continue
			}
			if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != "2017\n" {
				t.Errorf("%s %s: %v, want 2017:\n%s", backend, mode, err, out)
			}
		}
	}
}
