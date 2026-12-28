package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// siteRun runs bin with the runtime's allocations at site refused
// (deox_core.h, DX_ASITES: FUNC[:LINE][@K], or list): its output, and
// whether it ended by SIGABRT, as a panic does, or exited, and with
// what status. A run still going after the timeout, a task parked on
// what a refusal left, is killed and reads as neither, exit -1.
func siteRun(t *testing.T, bin, site string, env ...string) (out string, aborted bool, code int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(append(os.Environ(), "DEOX_TEST_ALLOC_SITE="+site), env...)
	var b bytes.Buffer
	cmd.Stdout, cmd.Stderr = &b, &b
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return b.String(), ws.Signal() == syscall.SIGABRT, -1
		}
		return b.String(), false, ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return b.String(), false, 0
}

// siteBackends are the backends a refusal by site is tried under: the
// runtime is the same C under both, its sites the same.
func siteBackends(t *testing.T) []string {
	t.Helper()
	if runtime.GOOS != "linux" {
		// The table is an ELF section's (deox_core.h, DX_ASITES).
		t.Skip("the sites' table is an ELF section's: Linux only")
	}
	backends := []string{"c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "llvm")
	} else {
		t.Logf("no clang: the LLVM backend is not tried")
	}
	return backends
}

// siteRow is a row of TestAllocSiteRows or TestAllocSiteRowsSim: a
// program of testdata/allocsites, the site refused in it, and what its
// run must and must not print.
type siteRow struct {
	src, site, kind string
	asan            bool     // built under ASan (box.dx cannot be: ASan's boxes are the C library's)
	sim             bool     // built with -DDX_SIM and run under DEOX_SCHED=1 (TestAllocSiteRowsSim)
	absent          string   // in no run's output
	want            []string // lines the output has, in order
}

var siteRows = []siteRow{
	{src: "timer.dx", site: "dx_timer_try_push@1", kind: "a lock held"},
	{src: "sleepor.dx", site: "dx_timer_try_push@1", kind: "a channel's lock held, its waiter queued", asan: true, absent: "slept", want: []string{"closed\n"}},
	{src: "pollwait.dx", site: "dx_fd_grow@1", kind: "the poller's lock held", asan: true, absent: "accepted"},
	{src: "box.dx", site: "dx_box_mem@2", kind: "a pointer left NULL"},
	// ffi.Handle's table at its second growth, that refusal alone
	// (a get's re-put on the way out may grow it again): #2107's fix
	// held by name, as TestAllocFailure's handles.dx holds it by
	// number. Every handle made is found, naming its own value.
	{src: "handles.dx", site: "dx_ffi_handle_put@2!", kind: "a capacity claimed, the handle table's", asan: true, want: []string{"found 12 of 12\n"}},
	// The simulator's run queue: refused when full, a readied task was
	// on no queue, and the group counted it waited for it, a second
	// panic, "a deadlock". Its room is now taken at the task's making.
	{src: "simqueue.dx", site: "dx_sim_reserve@2", kind: "a task readied on no queue", asan: true, sim: true, absent: "a deadlock"},
	// The simulated network's events in flight: refused where the heap
	// grows, it claimed room it had not, and the cleanup's events went
	// past its end (heap-buffer-overflow).
	{src: "simnet.dx", site: "dx_simev_reserve@2!", kind: "a capacity claimed, the network's", asan: true, sim: true, want: []string{"served "}},
	{src: "roots.dx", site: "dx_roots_push@1", kind: "a capacity claimed"},
	{src: "roots.dx", site: "dx_roots_push@2", kind: "a capacity claimed, on growth"},
	{src: "scanheld.dx", site: "dx_scan@1", kind: "counts left decremented", asan: true, absent: "drop g"},
	// Every allocation of a select too wide for its frame, each
	// refused alone in turn (FUNC@each): before, its waiters and the
	// list of its locks were allocated with every channel locked, and
	// the closer's drop waited for ever on the lock.
	{src: "selectwide.dx", site: "dx_select_in@each", kind: "locks held", want: []string{"closed\n"}},
	// The K-th call alone refused: the report's collection, in the
	// panic's cleanup, runs, and finds the graph as one with no
	// refusal would after the same panic (a panic inside the upsert's
	// function keeps its hold of t, and t and u with it: live 4; SPEC
	// §11.14, #2118, TestPanicKeepsHolds).
	{src: "scanheld.dx", site: "dx_scan@1!", kind: "a collection after the panic", asan: true, absent: "drop g",
		want: []string{"report: keep is g2\n", "report: after a collection, keep is g2, live 4\n"}},
}

// runSiteRows builds each row's program once for backend and refuses
// its site: every run panics "out of memory" and aborts, prints what
// the row wants in order and nothing it must not, and ASan reports
// nothing. It returns the binaries it built, by program.
func runSiteRows(t *testing.T, cache, dir, backend string, rows []siteRow) map[string]string {
	t.Helper()
	built := map[string]string{}
	for _, r := range rows {
		bin, ok := built[r.src]
		if !ok {
			src, _ := filepath.Abs(filepath.Join("testdata/allocsites", r.src))
			bin = filepath.Join(dir, backend+"-"+strings.TrimSuffix(r.src, ".dx"))
			cflags := "-DDX_TEST_ALLOC_FAIL"
			if r.sim {
				cflags = "-DDX_SIM " + cflags
			}
			if r.asan {
				cflags = "-fsanitize=address -g " + cflags
			}
			allocBuild(t, cache, dir, cflags, "-backend="+backend, "-o", bin, src)
			built[r.src] = bin
		}
		env := []string{"ASAN_OPTIONS=detect_leaks=0"}
		if r.sim {
			env = append(env, "DEOX_SCHED=1")
		}
		sites := []string{r.site}
		if fn, ok := strings.CutSuffix(r.site, "@each"); ok {
			// Every site of fn the program reaches, each
			// refused alone at its first call.
			list, _, _ := siteRun(t, bin, "list", env...)
			sites = nil
			for _, l := range parseAsites(list) {
				if l.what == "hit" && l.fn == fn && l.k == 1 && l.file == "deox.c" {
					sites = append(sites, fmt.Sprintf("%s:%d@1!", fn, l.line))
				}
			}
			if len(sites) == 0 {
				t.Errorf("%s: no site of %s reached:\n%s", r.src, fn, list)
			}
		}
		for _, site := range sites {
			out, aborted, code := siteRun(t, bin, site, env...)
			if strings.Contains(out, "AddressSanitizer") || r.absent != "" && strings.Contains(out, r.absent) {
				t.Errorf("%s at %s (%s): a sanitizer reports, or %q is printed:\n%s", r.src, site, r.kind, r.absent, out)
			}
			if !strings.Contains(out, "dx-asite refused ") {
				t.Errorf("%s at %s (%s): the site was not reached:\n%s", r.src, site, r.kind, out)
				continue
			}
			if !aborted || !strings.Contains(out, "panic: out of memory\n") {
				t.Errorf("%s at %s (%s): aborted %v, exit %d, want a panic \"out of memory\":\n%s", r.src, site, r.kind, aborted, code, out)
			}
			rest := out
			for _, w := range r.want {
				i := strings.Index(rest, w)
				if i < 0 {
					t.Errorf("%s at %s (%s): want %q, in order:\n%s", r.src, site, r.kind, w, out)
					break
				}
				rest = rest[i+len(w):]
			}
		}
	}

	return built
}

// TestAllocSiteRowsSim is TestAllocSiteRows' rows under simulation
// (-DDX_SIM, DEOX_SCHED=1): the simulator's run queue and the simulated
// network's events in flight (#2103). They test runtime C alone, which a
// change to the code generator cannot move, so CI runs them for the
// runtime's changes and not the code generator's (scripts/ci-quick.sh).
func TestAllocSiteRowsSim(t *testing.T) {
	var rows []siteRow
	for _, r := range siteRows {
		if r.sim {
			rows = append(rows, r)
		}
	}
	cache, dir := t.TempDir(), t.TempDir()
	for _, backend := range siteBackends(t) {
		t.Run(backend, func(t *testing.T) {
			runSiteRows(t, cache, dir, backend, rows)
		})
	}
}

// TestAllocSiteRows refuses one runtime allocation in a program whose
// way out of the panic uses what that allocation was for again (#2103):
// a kind of state a refusal could leave behind each. Every run panics
// "out of memory" and aborts; before the fixes, timer.dx waited for
// ever on dx_timer_mu, box.dx boxed at NULL, roots.dx stored through
// the NULL its root buffer's realloc gave, and scanheld.dx, under ASan,
// dropped two live boxes on the way out and read one after it was
// freed: the collection left trial decrements behind.
func TestAllocSiteRows(t *testing.T) {
	var rows []siteRow
	for _, r := range siteRows {
		if !r.sim {
			rows = append(rows, r)
		}
	}
	cache, dir := t.TempDir(), t.TempDir()
	for _, backend := range siteBackends(t) {
		t.Run(backend, func(t *testing.T) {
			built := runSiteRows(t, cache, dir, backend, rows)

			// The collector's two lists refused at every call the program
			// makes of them, from it on and alone (#2112): every run panics
			// "out of memory", or ends as the program does, and no live box
			// is dropped before the report has read it.
			bin := built["scanheld.dx"]
			plain, _, _ := siteRun(t, bin, "", "ASAN_OPTIONS=detect_leaks=0")
			runs := 0
			for _, fn := range []string{"dx_scan", "dx_collect_white"} {
				for k := 1; k <= 64; k++ {
					reached := false
					for _, only := range []string{"", "!"} {
						site := fmt.Sprintf("%s@%d%s", fn, k, only)
						out, aborted, code := siteRun(t, bin, site, "ASAN_OPTIONS=detect_leaks=0")
						if !strings.Contains(out, "dx-asite refused ") {
							continue
						}
						reached = true
						runs++
						body := stripAsites(out)
						early, read := strings.Index(body, "drop g"), strings.Index(body, "report: keep is g2\n")
						if early >= 0 && (read < 0 || early < read) {
							t.Errorf("scanheld.dx at %s: a live box dropped before the report read it:\n%s", site, out)
						}
						switch {
						case strings.Contains(out, "AddressSanitizer"):
							t.Errorf("scanheld.dx at %s: ASan reports:\n%s", site, out)
						case aborted && strings.Contains(body, "panic: out of memory\n"):
						case code == 0 && body == plain:
						default:
							t.Errorf("scanheld.dx at %s: aborted %v, exit %d:\n%s", site, aborted, code, out)
						}
					}
					if !reached {
						break
					}
				}
			}
			if runs == 0 {
				t.Errorf("scanheld.dx: no run refused dx_scan or dx_collect_white")
			}
			t.Logf("scanheld.dx: %d refusals of dx_scan and dx_collect_white, from K on and K alone", runs)
		})
	}
}

// asiteLine is a line of a list run: "dx-asite site|hit FUNC FILE:LINE K".
type asiteLine struct {
	what, fn, file string
	line, k        int
}

func parseAsites(out string) []asiteLine {
	var ls []asiteLine
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) != 5 || f[0] != "dx-asite" {
			continue
		}
		file, ln, ok := strings.Cut(f[3], ":")
		if !ok {
			continue
		}
		n, err1 := strconv.Atoi(ln)
		k, err2 := strconv.Atoi(f[4])
		if err1 != nil || err2 != nil {
			continue
		}
		ls = append(ls, asiteLine{f[1], f[2], file, n, k})
	}
	return ls
}

// TestAllocSites refuses the runtime's allocations one site at a time
// (#2103) in a program that runs tasks, channels and a select, timers,
// a cycle collection and ffi.Handle's table (testdata/allocsites/
// sweep.dx), under ASan and UBSan. The sites come from the build itself,
// the table DX_ASITES keeps in the binary, so a call added to the
// runtime is in the next sweep without being named. Each site the
// program reaches is refused from its 1st, 2nd, 4th... call on, where
// a table that doubles grows: the run panics "out of memory" and aborts,
// or ends as the program does, having done without; it never hangs,
// faults or trips a sanitizer. The sites the program does not reach are
// listed in the log.
func TestAllocSites(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src, _ := filepath.Abs("testdata/allocsites/sweep.dx")
	noLeaks := "ASAN_OPTIONS=detect_leaks=0"
	for _, backend := range siteBackends(t) {
		t.Run(backend, func(t *testing.T) {
			start := time.Now()
			bin := filepath.Join(dir, backend+"-sweep")
			allocBuild(t, cache, dir, "-fsanitize=address,undefined -fno-sanitize-recover=undefined -g -DDX_TEST_ALLOC_FAIL", "-backend="+backend, "-o", bin, src)
			want, aborted, code := siteRun(t, bin, "", noLeaks)
			if aborted || code != 0 {
				t.Fatalf("unrefused: aborted %v, exit %d:\n%s", aborted, code, want)
			}
			out, _, code := siteRun(t, bin, "list", noLeaks)
			if code != 0 || stripAsites(out) != want {
				t.Fatalf("list run: exit %d:\n%s", code, out)
			}
			sites := map[string]bool{}
			reached := map[string]bool{}
			var runs []string
			for _, l := range parseAsites(out) {
				if l.file != "deox.c" {
					continue // generated code's: TestAllocFailure refuses those
				}
				at := l.fn + ":" + strconv.Itoa(l.line)
				switch l.what {
				case "site":
					sites[at] = true
				case "hit":
					reached[at] = true
					runs = append(runs, at+"@"+strconv.Itoa(l.k))
				}
			}
			if len(sites) == 0 || len(runs) == 0 {
				t.Fatalf("list run names no runtime site:\n%s", out)
			}
			sort.Strings(runs)
			oom, ended, missed := 0, 0, 0
			for _, site := range runs {
				out, aborted, code := siteRun(t, bin, site, noLeaks)
				body := stripAsites(out)
				switch {
				case strings.Contains(out, "Sanitizer") || strings.Contains(out, "runtime error:"):
					t.Errorf("%s refused: a sanitizer reports:\n%s", site, out)
				case !strings.Contains(out, "dx-asite refused "):
					// A count that tasks' timing moves: this run's
					// site took fewer calls than the list run's.
					missed++
				case aborted && (strings.Contains(body, "panic: out of memory\n") || strings.Contains(body, "panic: cannot allocate a task stack\n")):
					// A task stack's map refused (dx_os_stack_map, a site
					// since #2103) panics with the stack's own words.
					oom++
				case code == 0 && body == want:
					ended++
				default:
					t.Errorf("%s refused: aborted %v, exit %d, want a panic \"out of memory\" (or \"cannot allocate a task stack\") or the program's end:\n%s", site, aborted, code, out)
				}
			}
			if oom+ended == 0 {
				t.Errorf("no run refused a site: every count moved from the list run's")
			}
			var unreached []string
			for at := range sites {
				if !reached[at] {
					unreached = append(unreached, at)
				}
			}
			sort.Strings(unreached)
			t.Logf("%d sites in the build, %d reached; %d runs: %d panicked out of memory, %d ended as the program does, %d not refused (a count timing moved); %s",
				len(sites), len(reached), len(runs), oom, ended, missed, time.Since(start).Round(time.Millisecond))
			t.Logf("not reached by sweep.dx: %s", strings.Join(unreached, " "))
		})
	}
}

// stripAsites is out without the list's and the refusal's own lines.
func stripAsites(out string) string {
	var b strings.Builder
	for _, l := range strings.SplitAfter(out, "\n") {
		if !strings.HasPrefix(l, "dx-asite ") {
			b.WriteString(l)
		}
	}
	return b.String()
}
