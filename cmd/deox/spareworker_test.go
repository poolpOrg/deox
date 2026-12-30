package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// spareRefused is what a run says, once, when a thread to run tasks
// beside foreign calls could not be started (#2320).
const spareRefused = "no thread could be started to run tasks while the others are in foreign calls"

// TestSpareWorkerRefused: testdata/spareworker holds its one proc in a
// long foreign call while a second task waits; the monitor hands the
// proc to a new thread, and the second task runs beside the call. With
// the new thread's start refused once, by the allocation of its worker
// (dx_mon_hand) or by pthread_create (dx_mon_thread), refused by site
// (DEOX_TEST_ALLOC_SITE, not by counting allocations), the monitor tries
// again and the second task still runs beside the call, and the run
// says once why. Before, the proc waited for the call to return and the
// limit on threads came down for good, with nothing said, which in a
// library whose every thread waits in a foreign call was a hang. With
// every start refused, the second task waits for the call to return,
// said once, and the tries come less often each time.
func TestSpareWorkerRefused(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("refusal by site needs an ELF build (deox_core.h, DX_ASITES)")
	}
	cache := sharedCache(t)
	dir, _ := filepath.Abs("testdata/spareworker")
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(t.TempDir(), "spare-"+backend)
		allocBuild(t, cache, dir, "-DDX_TEST_ALLOC_FAIL", "-backend="+backend, "-o", bin, ".")
		for _, site := range []string{"dx_mon_hand@1!", "dx_mon_thread@1!"} {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			cmd := exec.CommandContext(ctx, bin)
			cmd.Env = append(os.Environ(), "DEOX_WORKERS=1", "DEOX_TEST_ALLOC_SITE="+site)
			out, err := cmd.CombinedOutput()
			cancel()
			got := string(out)
			// In this order, whatever the site's own line says between.
			a, b, c := strings.Index(got, "sleeping\n"), strings.Index(got, "ran beside it\n"), strings.Index(got, "slept\n")
			if err != nil || a < 0 || b < a || c < b {
				t.Errorf("%s, %s: %v, want the second task to run beside the call, the refused thread started again:\n%s", backend, site, err, got)
			}
			if strings.Count(got, spareRefused) != 1 {
				t.Errorf("%s, %s: want the run to say once %q:\n%s", backend, site, spareRefused, got)
			}
		}
		// Every start refused: the second task waits for the call to
		// return and its thread to take the proc, the run says so once
		// for all the tries, and the tries, less often each time, keep
		// the process off the processor while it waits.
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		cmd := exec.CommandContext(ctx, bin)
		cmd.Env = append(os.Environ(), "DEOX_WORKERS=1", "DEOX_TEST_ALLOC_SITE=dx_mon_thread")
		out, err := cmd.CombinedOutput()
		cancel()
		got := string(out)
		a, b, c := strings.Index(got, "sleeping\n"), strings.Index(got, "ran beside it\n"), strings.Index(got, "slept\n")
		if err != nil || a < 0 || b < a || c < a {
			t.Errorf("%s, every start refused: %v, want both tasks to end once the call returns:\n%s", backend, err, got)
		}
		if n := strings.Count(got, spareRefused); n != 1 {
			t.Errorf("%s, every start refused: said %d times, want once:\n%s", backend, n, got)
		}
		// The site says its 1st, 2nd, 4th... refusal. Over the 600 ms
		// call, tries at 1, 3, 7... ms and then every 64 ms are some
		// fifteen, five lines; a try at every look, each millisecond,
		// would be some six hundred, ten lines.
		if n := strings.Count(got, "dx-asite refused dx_mon_thread "); n < 1 || n > 6 {
			t.Errorf("%s, every start refused: %d refusal lines (the 1st, 2nd, 4th... said), want 1 to 6, the tries spaced out:\n%s", backend, n, got)
		}
	}
}

// TestSpareWorkerRefusedTwice: testdata/sparetwo makes the monitor take
// a proc twice while two others sleep in foreign calls; with the first
// three starts refused (dx_mon_thread@1-3) and the later ones made, the
// first take is tried until it starts and the second starts after it,
// both well within the 1.5 s calls (#2325's review). Each start is
// counted for its own proc: one that starts says nothing of another
// still refused.
func TestSpareWorkerRefusedTwice(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("refusal by site needs an ELF build (deox_core.h, DX_ASITES)")
	}
	cache := sharedCache(t)
	dir, _ := filepath.Abs("testdata/sparetwo")
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(t.TempDir(), "sparetwo-"+backend)
		allocBuild(t, cache, dir, "-DDX_TEST_ALLOC_FAIL", "-backend="+backend, "-o", bin, ".")
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		cmd := exec.CommandContext(ctx, bin)
		cmd.Env = append(os.Environ(), "DEOX_WORKERS=2", "DEOX_TEST_ALLOC_SITE=dx_mon_thread@1-3")
		out, err := cmd.CombinedOutput()
		cancel()
		got := string(out)
		first, second, slept := strings.Index(got, "first ran\n"), strings.Index(got, "second ran\n"), strings.Index(got, "slept\n")
		if err != nil || first < 0 || second < first || slept < second {
			t.Errorf("%s: %v, want both tasks to run while the two calls last, the refused starts tried again:\n%s", backend, err, got)
		}
		if !strings.Contains(got, "dx-asite refused dx_mon_thread ") {
			t.Errorf("%s: no start was refused, so the row shows nothing:\n%s", backend, got)
		}
		if n := strings.Count(got, spareRefused); n != 1 {
			t.Errorf("%s: said %d times, want once:\n%s", backend, n, got)
		}
	}
}
