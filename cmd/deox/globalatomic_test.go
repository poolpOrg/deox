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

// TestGlobalsAtomic: a package-level let mut is read and written per
// machine word atomically, with no ordering, as SPEC §11.18 says
// (#2189), on both backends.
//   - testdata/globalatomic/direct.dx: tasks on several threads race on
//     every shape, and ThreadSanitizer reports nothing. Before, the
//     variable was an ordinary C global, and it reported their race,
//     which was undefined behaviour for the C compiler.
//   - lend.dx: the variable lent to a mut parameter while another task
//     stores to it. The callee reaches it through a plain pointer for
//     the call, so that store is a data race, as SPEC says, and the
//     sanitizer must report it. The program makes the store fall between
//     two of the callee's writes on every run, through flags that order
//     nothing, so the report does not depend on timing.
//   - spin.dx, built -O: a task that waits on a flag another task sets
//     ends. Before, the optimiser could hoist the load out of the loop.
func TestGlobalsAtomic(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	std, _ := filepath.Abs("../../std")
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			dir := t.TempDir()
			build := func(name, cflags string, flags ...string) string {
				src, _ := filepath.Abs(filepath.Join("testdata", "globalatomic", name+".dx"))
				bin := filepath.Join(dir, name)
				args := append(append([]string{"build", "-backend=" + backend}, flags...), "-o", bin, src)
				cmd := exec.Command(driver(t), args...)
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS="+cflags)
				if out, err := cmd.CombinedOutput(); err != nil {
					if cflags != "" && (strings.Contains(string(out), "tsan") || strings.Contains(string(out), "sanitize")) {
						t.Skipf("this C compiler has no ThreadSanitizer to link:\n%s", out)
					}
					t.Fatalf("build %s: %v\n%s", name, err, out)
				}
				return bin
			}
			run := func(bin string) (string, error) {
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, bin)
				// lend.dx's handshake needs two workers: with one, its
				// spinning tasks never let the other run, and it hangs.
				cmd.Env = append(os.Environ(), "DEOX_WORKERS=4")
				out, err := cmd.CombinedOutput()
				if ctx.Err() != nil {
					return string(out), ctx.Err()
				}
				return string(out), err
			}
			direct := build("direct", "-fsanitize=thread -g")
			for i := 0; i < 3; i++ {
				out, err := run(direct)
				if err != nil || strings.Contains(out, "ThreadSanitizer") || !strings.Contains(out, "done") {
					t.Errorf("direct.dx, run %d: %v\n%s", i+1, err, atomicTail(out, 30))
					break
				}
			}
			lend := build("lend", "-fsanitize=thread -g")
			if out, _ := run(lend); !strings.Contains(out, "WARNING: ThreadSanitizer: data race") {
				t.Errorf("lend.dx: no race reported for a store to a lent global, which SPEC calls one:\n%s", atomicTail(out, 20))
			}
			spin := build("spin", "", "-O")
			if out, err := run(spin); err != nil || !strings.Contains(out, "done") {
				t.Errorf("spin.dx: %v, a wait on a global another task sets did not end:\n%s", err, atomicTail(out, 10))
			}
		})
	}
}

// atomicTail is the end of s, n lines at most.
func atomicTail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
