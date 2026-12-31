package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// winonceHarness starts eight threads at once on a load that
// dx_wt_once_begin and dx_wt_once_end make once-only, as the Windows
// half loads the executable's tables for a panic's trace, a profile
// written at exit and a task dump, which may all ask at once (#2444).
// The load fills three words with pauses between them and, inside
// itself, asks again, as a fault taken in it and traced would. A thread
// told the load is under way asks again until it is told it is done,
// then reads the words. It prints how many loads ran, how many threads
// were told to load on asking again, what the load's own second call
// was told (1: under way, 2: to load, 3: done), what a call after them
// all is told (1: done), how many were told the load was under way,
// how many read the words after it, and how many read them torn.
const winonceHarness = `
#include <pthread.h>
#include <sched.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>
#include "deox_os_wintext.h"

#define THREADS 8
static dx_wt_once once;
static int loads, a, b, c, self;
static _Atomic int torn, busy_seen, read_seen, again;
static pthread_barrier_t go;

static void load(void) {
	loads++;
	/* Every other thread told the load is under way before it writes,
	 * so that each reads the words after it: 10 s at most, for a once
	 * that lets more than one load, and long enough for a thread first
	 * scheduled late on a loaded runner (syntax's review). */
	for (int i = 0; i < 10000 && busy_seen < THREADS - 1; i++) usleep(1000);
	a = 1;
	usleep(2000);
	b = 2;
	usleep(2000);
	c = 3;
	bool done;
	self = dx_wt_once_begin(&once, &done) ? 2 : done ? 3 : 1;
}

static void *ask(void *arg) {
	(void)arg;
	pthread_barrier_wait(&go);
	bool done;
	if (dx_wt_once_begin(&once, &done)) {
		load();
		dx_wt_once_end(&once);
		return NULL;
	}
	if (!done) {
		/* Told it is under way: it goes on without the words, and
		 * here asks again until it is told they are written. */
		busy_seen++;
		while (!done) {
			sched_yield();
			if (dx_wt_once_begin(&once, &done)) {
				again++;
				return NULL;
			}
		}
	}
	if (a != 1 || b != 2 || c != 3) torn++;
	read_seen++;
	return NULL;
}

int main(void) {
	pthread_t th[THREADS];
	pthread_barrier_init(&go, NULL, THREADS);
	for (int i = 0; i < THREADS; i++) pthread_create(&th[i], NULL, ask, NULL);
	for (int i = 0; i < THREADS; i++) pthread_join(th[i], NULL);
	bool done;
	int late = dx_wt_once_begin(&once, &done) ? 2 : done ? 1 : 0;
	printf("loads %d again %d self %d late %d busy %d read %d torn %d\n", loads, (int)again, self, late, (int)busy_seen, (int)read_seen, (int)torn);
	return 0;
}
`

// TestWindowsImageOnce holds the once-only load of the Windows half's
// executable tables (#2444): of eight threads that ask at once, one
// loads and the others are told the load is under way or done, never
// to load again; each, told it is done, reads every word the load wrote;
// the load's own second call, a fault in it traced, is told it is
// under way rather than wait on itself; and a call after them all is
// told it is done. Under ThreadSanitizer, where this machine's
// compiler has it, a read of the words the release and acquire did not
// order is a report and a failure. The Windows build itself is
// compiled by CI's windows-cross job (TestWindowsRuntimeWarnings);
// nothing on a pull request runs it.
func TestWindowsImageOnce(t *testing.T) {
	cc := target.HostCCEnv(target.OnPath)
	if _, err := exec.LookPath(cc); err != nil {
		t.Skipf("no %s", cc)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "deox_os_wintext.h"), []byte(WindowsTextHeader()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "harness.c"), []byte(winonceHarness), 0o644); err != nil {
		t.Fatal(err)
	}
	base := []string{"-std=gnu11", "-O1", "-g", "-Wall", "-Wextra", "-Wno-unused-function", "-Werror", "-pthread"}
	builds := map[string][]string{"plain": nil, "tsan": {"-fsanitize=thread"}}
	for _, name := range []string{"plain", "tsan"} {
		bin := filepath.Join(dir, "once-"+name)
		args := append(append(append([]string{}, base...), builds[name]...), "-o", bin, filepath.Join(dir, "harness.c"))
		if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
			if name == "tsan" {
				t.Logf("%s has no ThreadSanitizer here, the plain build alone: %s", cc, strings.TrimSpace(string(out)))
				continue
			}
			t.Fatalf("the harness does not compile: %v\n%s", err, out)
		}
		// Twenty runs, each with its own start: the load's pauses keep
		// the others waiting at it in every one.
		for i := range 20 {
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil || strings.Contains(string(out), "ThreadSanitizer") {
				t.Fatalf("%s run %d: %v\n%s", name, i, err, out)
			}
			if got, want := strings.TrimSpace(string(out)), "loads 1 again 0 self 1 late 1 busy 7 read 7 torn 0"; got != want {
				t.Fatalf("%s run %d: %q, want %q", name, i, got, want)
			}
		}
	}
}
