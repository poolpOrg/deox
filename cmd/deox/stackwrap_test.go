package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/target"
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
// a fresh task and prints the deepest byte it touched: four over a 128
// KiB array (a local, a generic instance's, a parameter's, a result's),
// and two recursions of 64 KiB frames to a depth of 3, one by itself and
// one through another split function, which go through their wrappers.
// Each is held to what the same compiler makes of the same program
// unsplit, with 3% over it: a deox built with the deox_unsplit tag,
// which only this test builds, measures and splits nothing
// (internal/framesplit). Before the inline copies the split cost twice
// the frame on LLVM, four times through a generic instance's bridge, as
// each body was called rather than inlined into a split caller; the
// figures measured against gcc 16 alone held another compiler to its
// merge (gcc 13's, #2396's ready run). The task's stack is 1 MiB, so
// that every shape fits unsplit.
func TestStackUse(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program per backend, split and unsplit")
	}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/stackwrap/stackuse.dx")
	unsplit := unsplitDriver(t)
	shapes := []string{"local", "generic", "param", "ret", "rec", "mutual"}
	used := regexp.MustCompile(`^(\w+) -?\d+ used (\d+)\n$`)
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			measure := func(drv, name string) map[string]int {
				bin := filepath.Join(t.TempDir(), name)
				cmd := exec.Command(drv, "build", "-backend="+backend, "-o", bin, src)
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(t.TempDir(), "cache"), "DEOX_STD="+std, "DEOX_CFLAGS=")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s: build: %v\n%s", name, err, out)
				}
				got := map[string]int{}
				for _, shape := range shapes {
					run := exec.Command(bin, shape, "1048576")
					run.Env = append(os.Environ(), "DEOX_STACK=1048576")
					out, err := run.CombinedOutput()
					m := used.FindStringSubmatch(string(out))
					if err != nil || m == nil || m[1] != shape {
						t.Errorf("%s %s: %v\n%s", name, shape, err, out)
						continue
					}
					got[shape], _ = strconv.Atoi(m[2])
				}
				return got
			}
			split, plain := measure(driver(t), "split"), measure(unsplit, "unsplit")
			for _, shape := range shapes {
				n, was := split[shape], plain[shape]
				if n == 0 || was == 0 {
					continue
				}
				if limit := was + was*3/100; n > limit {
					t.Errorf("%s uses %d bytes of stack split, over the %d it uses unsplit and 3%% (%d)", shape, n, was, limit)
				}
				t.Logf("%s: %d split, %d unsplit", shape, n, was)
			}
		})
	}
}

// unsplitDriver builds deox with the deox_unsplit tag, which splits no
// frame (internal/framesplit's testUnsplit), for TestStackUse's
// comparison only.
func unsplitDriver(t *testing.T) string {
	t.Helper()
	driver(t) // its skips
	unsplitOnce.Do(func() {
		dir, err := os.MkdirTemp("", "deox-unsplit-")
		if err != nil {
			unsplitErr = err
			return
		}
		unsplitPath = filepath.Join(dir, "deox"+target.Host().ExeSuffix())
		if out, err := exec.Command("go", "build", "-tags", "deox_unsplit", "-o", unsplitPath, ".").CombinedOutput(); err != nil {
			unsplitErr = fmt.Errorf("%v\n%s", err, out)
		}
	})
	if unsplitErr != nil {
		t.Fatalf("building the unsplit driver: %v", unsplitErr)
	}
	return unsplitPath
}

var (
	unsplitOnce sync.Once
	unsplitPath string
	unsplitErr  error
)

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
