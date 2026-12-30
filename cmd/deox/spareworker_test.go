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
// library whose every thread waits in a foreign call was a hang.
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
	}
}
