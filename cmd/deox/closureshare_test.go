package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestClosureSharesUnderSanitizers: a closure whose captures are
// shareable, and which changes none of them, crosses tasks (SPEC §6.3,
// #2222), and tasks that call it at once move the counts of what it
// captured, a string and a list, atomically. Each call copies both and
// drops its copies, on both threads. The environment's descriptor shares
// them as it crosses. The programs:
//   - closureshare_bound.dx: given at a generic `F: shareable` bound
//     where it is written; it borrows its caller's frame, and its
//     descriptor has a share alone;
//   - closureshare_letbound.dx: kept in a let first; it owns its
//     environment;
//   - closureshare_task.dx: captured by a task of a group, while main
//     copies the same values;
//   - closureshare_join.dx: an if that joins two such closures, given at
//     the bound (main's review of #2247);
//   - closureshare_boxseq.dx, closureshare_optseq.dx: a Box, and an
//     Option, of such a closure, made after one of a closure with no
//     captures: an instance of its own (#2249's key, with Shares).
//
// Each runs three times under ThreadSanitizer and once under
// AddressSanitizer with UndefinedBehaviorSanitizer, on both backends,
// with nothing reported: no race on a count, and each buffer freed once
// when its count reaches zero. Without the share, every one reported
// races on the list's count under ThreadSanitizer.
func TestClosureSharesUnderSanitizers(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under sanitizers")
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			for _, tc := range []struct{ name, want string }{
				{"bound", "2200000\n"},
				{"letbound", "2200000\n"},
				{"task", "task 1100000\nmain 1100000\n"},
				{"join", "2200000\n"},
				{"boxseq", "3\n2200000\n"},
				{"optseq", "2200000\n"},
			} {
				for _, san := range []struct {
					name, flags string
					runs        int
				}{
					{"tsan", "-fsanitize=thread -g", 3},
					{"asan", "-fsanitize=address,undefined -fno-sanitize-recover=undefined -g", 1},
				} {
					bin := buildFile(t, sharedCache(t), "closureshare_"+tc.name+".dx", []string{"DEOX_CFLAGS=" + san.flags}, "-backend="+backend)
					for i := 0; i < san.runs; i++ {
						cmd := exec.Command(bin)
						cmd.Env = append(os.Environ(), "DEOX_WORKERS=2")
						out, err := cmd.CombinedOutput()
						if err != nil || strings.Contains(string(out), "Sanitizer") || strings.Contains(string(out), "runtime error") || string(out) != tc.want {
							t.Fatalf("%s under %s, run %d: %v\n%s", tc.name, san.name, i+1, err, out)
						}
					}
				}
			}
		})
	}
}
