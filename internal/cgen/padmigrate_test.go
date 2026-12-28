package cgen

import (
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// padMigrateSource has tasks that each push a pad, park in the middle of
// the function that pushed it, resume on whatever worker the scheduler
// gives them, and pop it: hold's onexit needs a pad, since its index
// comes from the channel and may be out of range. After each call the
// task asks the head of its stack of pads, as its thread now holds it,
// whether it is what it was before the call (mark, whose C body the
// test writes). A pop that went to the thread the push ran on, where
// the task no longer is, leaves the head on the pad of a frame that has
// returned, and clobbers another task's.
//
// Whether a task moved is seen, not assumed: hold reads the thread it
// is on before the park and after it (thread, whose C body the test
// writes too), and the program says how many calls came back on
// another thread. Four feeder tasks wake the sixteen, so that a wake
// comes from more than one worker: a task woken by main alone tends to
// resume on main's worker, and on a loaded machine none may move.
const padMigrateSource = `import "crypto/subtle"
import "task"

pub fn mark[T: numeric](x: T) -> T {
    return x
}

pub fn thread[T: numeric](x: T) -> T {
    return x
}

// 1 when the C took the inline push and pop, 0 for the calls.
pub fn form[T: numeric](x: T) -> T {
    return x
}

// 1 when the task came back from its park on another thread.
@noinline fn hold(c: chan int, i: int) -> int {
    let mut a = [8]u64{}
    onexit subtle.wipe(&a)
    a[i & 7] = i as u64
    let t0 = thread(0 as u64)
    let v = <-c or 0
    let mut moved = 0
    if thread(0 as u64) != t0 { moved = 1 }
    return moved + 0 * (a[v] as int)
}

// What a worker saw: wrong heads in the millions, moves below.
fn worker(c: chan int, n: int) -> int {
    let mut bad = 0
    let mut moves = 0
    for i in 0..n {
        let before = mark(0 as u64)
        moves += hold(c, i)
        if mark(0 as u64) != before { bad += 1 }
    }
    return bad * 1000000 + moves
}

fn main() {
    let k = 16
    let feeders = 4
    let n = 400
    let tasks = task.group()
    let results = chan int(k)
    let mut feeds: List[chan int] = []
    for t in 0..k {
        let c = chan int(0)
        feeds.push(c)
        let out = results
        tasks.start(fn() { out <- worker(c, n) })
    }
    for f in 0..feeders {
        let mut mine: List[chan int] = []
        for t in 0..k {
            if t % feeders == f { mine.push(feeds[t]) }
        }
        tasks.start(fn() {
            for i in 0..n {
                for j in 0..mine.len() { mine[j] <- (i + j) % 8 }
            }
        })
    }
    let mut bad = 0
    let mut moves = 0
    for t in 0..k {
        let r = <-results or 0
        bad += r / 1000000
        moves += r % 1000000
    }
    println(f"pads left wrong after a park: {bad}, moves: {moves}, inline: {form(0 as u64)}")
}
`

// padMarkC is mark's body, the head of the running task's stack of
// pads, and thread's, the thread the task is on: each read through a
// call the compiler cannot see into, so on the thread the task is on
// now. form's says which push and pop deox.h gave the C: inline, or
// the calls that DX_PADS_CALLS asks for.
const padMarkC = `
extern __thread dx_pad *dx_pads;
__attribute__((noinline)) static uint64_t pad_mark_now(void) {
	__asm__ __volatile__("" ::: "memory");
	return (uint64_t)(uintptr_t)dx_pads;
}
__attribute__((noinline)) static uint64_t pad_form_now(void) {
#ifdef DX_PADS_INLINE
	return 1;
#else
	return 0;
#endif
}
__attribute__((noinline)) static uint64_t pad_thread_now(void) {
	__asm__ __volatile__("" ::: "memory");
	return (uint64_t)(uintptr_t)pthread_self();
}
`

// padMigrateProbe puts mark's body in, and, for the hazard, reads the
// slot of the head once at the push and keeps it to the pop
// (DX_PADS_HAZARD, deox.h): what a thread pointer the compiler kept
// across the park would do.
func padMigrateProbe(t *testing.T, c string, hazard bool) string {
	t.Helper()
	re := regexp.MustCompile(`(?m)^(static [^\n;]*\bdxf_mark__[^\n;]*\(dx_u64 p_x\)) \{\n(?:[^\n]*\n)*?\}\n`)
	if !re.MatchString(c) {
		t.Fatalf("no C function for mark")
	}
	c = re.ReplaceAllString(c, "$1 { (void)p_x; return pad_mark_now(); }\n")
	tre := regexp.MustCompile(`(?m)^(static [^\n;]*\bdxf_thread__[^\n;]*\(dx_u64 p_x\)) \{\n(?:[^\n]*\n)*?\}\n`)
	if !tre.MatchString(c) {
		t.Fatalf("no C function for thread")
	}
	c = tre.ReplaceAllString(c, "$1 { (void)p_x; return pad_thread_now(); }\n")
	fre := regexp.MustCompile(`(?m)^(static [^\n;]*\bdxf_form__[^\n;]*\(dx_u64 p_x\)) \{\n(?:[^\n]*\n)*?\}\n`)
	if !fre.MatchString(c) {
		t.Fatalf("no C function for form")
	}
	c = fre.ReplaceAllString(c, "$1 { (void)p_x; return pad_form_now(); }\n")
	at := strings.Index(c, "\nstatic ")
	c = c[:at] + "\n" + padMarkC + c[at:]
	if hazard {
		c = "#define DX_PADS_HAZARD 1\n" + c
	}
	return c
}

// TestPadMigration holds the inline push and pop of a frame's pad
// (deox.h, DX_PAD_PUSH) to the task, not to the thread the push ran
// on: sixteen tasks on four workers park inside a function with a pad
// and resume wherever the scheduler puts them, 400 times each, and
// every task's head is as it was after each call, on both backends.
// The hazard, the slot read once and kept across the park, must leave
// heads wrong, so that the test is seen to catch what it guards
// against. Run under ThreadSanitizer and AddressSanitizer by
// DEOX_CFLAGS as well. Linux x86-64 and aarch64, where the push is
// inline; elsewhere the calls are what they were. Under
// -DDX_PADS_CALLS (DEOX_CFLAGS) both backends take the calls, as
// Android does, and the test holds the C's form and the IR's to them:
// so a run meant for the calls is seen to have them.
func TestPadMigration(t *testing.T) {
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("the pad's head is inline on Linux x86-64 and aarch64 only")
	}
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "padmigrate.dx", []byte(padMigrateSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	exec4 := func(bin string) (string, error) {
		cmd := exec.Command(bin)
		cmd.Env = append(os.Environ(), "DEOX_WORKERS=4")
		got, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(got)), err
	}
	// counts reads "pads left wrong after a park: B, moves: M, inline: I".
	counts := func(out string) (bad, moves int, ok bool) {
		m := regexp.MustCompile(`^pads left wrong after a park: (\d+), moves: (\d+), inline: [01]$`).FindStringSubmatch(out)
		if m == nil {
			return 0, 0, false
		}
		bad, _ = strconv.Atoi(m[1])
		moves, _ = strconv.Atoi(m[2])
		return bad, moves, true
	}
	// The form the C took, which DEOX_CFLAGS chooses: the calls under
	// -DDX_PADS_CALLS (scripts/test.sh, job_pads_calls), so that a run
	// meant for them is seen to have them.
	calls := PadsCallsIn(envCFlags())
	wantForm := ", inline: 1"
	if calls {
		wantForm = ", inline: 0"
	}
	right := func(t *testing.T, bin string) {
		t.Helper()
		got, err := exec4(bin)
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		bad, moves, ok := counts(got)
		if !ok || bad != 0 {
			t.Errorf("got %q, want no pad left wrong", got)
		}
		if !strings.HasSuffix(got, wantForm) {
			t.Errorf("got %q, want the C's pads to say%s (DEOX_CFLAGS %q)", got, wantForm, os.Getenv("DEOX_CFLAGS"))
		}
		t.Logf("%d calls came back on another thread", moves)
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		if body := funcText(c, " dxe_main_f_hold"); !strings.Contains(body, "DX_PAD_PUSH(&pad_)") || !strings.Contains(body, "DX_PAD_POP()") {
			t.Fatalf("hold has no inline pad:\n%s", body)
		}
		right(t, compileC(t, padMigrateProbe(t, c, false), Links(info)...))
		if calls {
			return // the calls, which have no slot to keep
		}
		// The hazard, the slot kept across the park: a task that came
		// back on another thread pops the first thread's head and
		// leaves its own wrong, so one move is enough for it to show,
		// as heads left wrong or as a crash through a returned frame's
		// pad. The test needs a move to see it, and a move is the
		// scheduler's to make: the program is run again until one is
		// seen. A run with moves and nothing wrong is the test failing
		// to see the hazard; runs with no move at all are no test of
		// it, and say so.
		hazard := compileC(t, padMigrateProbe(t, c, true), Links(info)...)
		const tries = 30
		for try := 1; try <= tries; try++ {
			got, err := exec4(hazard)
			if err != nil {
				// The program ran and died or exited non-zero: a crash
				// through a returned frame's pad, or the sanitizer's
				// report. Anything else is the run failing to happen,
				// which sees nothing.
				var ee *exec.ExitError
				if !errors.As(err, &ee) {
					t.Fatalf("with the slot kept across the park, run %d did not run: %v", try, err)
				}
				t.Logf("with the slot kept across the park, run %d: %v", try, err)
				return
			}
			bad, moves, ok := counts(got)
			switch {
			case !ok:
				t.Fatalf("with the slot kept across the park, run %d: %q", try, got)
			case bad > 0:
				t.Logf("with the slot kept across the park, run %d: %d heads left wrong in %d moves", try, bad, moves)
				return
			case moves > 0:
				t.Fatalf("hazard not detected: with the slot kept across the park, %d calls came back on another thread and every head is still right", moves)
			}
		}
		t.Skipf("no migration observed: in %d runs no task came back from its park on another thread, so the hazard was not exercised (the inline form itself passed above)", tries)
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		// The driver sets PadsCalls from DEOX_CFLAGS (PadsCallsIn); a
		// copy of the info here, since the c half reads it at once.
		li := *info
		li.PadsCalls = calls
		c, ll, err := GenerateLLVM(&li)
		if err != nil {
			t.Fatal(err)
		}
		hold := funcText(ll, "@ll_dxe_main_f_hold")
		if calls {
			if strings.Contains(hold, "asm sideeffect") || !strings.Contains(hold, "call void @dx_pad_push") || !strings.Contains(hold, "call void @dx_pad_pop") {
				t.Fatalf("with DX_PADS_CALLS, hold's IR does not call dx_pad_push and dx_pad_pop:\n%s", hold)
			}
			right(t, compileLLVM(t, padMigrateProbe(t, c, false), ll))
			return // the calls, which have no slot to keep
		}
		if !strings.Contains(hold, "asm sideeffect") || strings.Contains(hold, "@dx_pad_push") {
			t.Fatalf("hold's IR has no inline pad (#1399, part C)")
		}
		right(t, compileLLVM(t, padMigrateProbe(t, c, false), ll))
		// The hazard in IR: each pop's slot taken from the push's, as a
		// thread pointer kept across the park would give it.
		hazardLL := padLLHazard.ReplaceAllString(padLLTLS.ReplaceAllString(ll, ""), "$1 = getelementptr i8, ptr %pad.slot, i64 0")
		if hazardLL == ll {
			t.Fatalf("no pop's slot to keep in the IR")
		}
		hazard := compileLLVM(t, padMigrateProbe(t, c, false), hazardLL)
		const tries = 30
		for try := 1; try <= tries; try++ {
			got, err := exec4(hazard)
			if err != nil {
				var ee *exec.ExitError
				if !errors.As(err, &ee) {
					t.Fatalf("with the slot kept across the park, run %d did not run: %v", try, err)
				}
				t.Logf("with the slot kept across the park, run %d: %v", try, err)
				return
			}
			bad, moves, ok := counts(got)
			switch {
			case !ok:
				t.Fatalf("with the slot kept across the park, run %d: %q", try, got)
			case bad > 0:
				t.Logf("with the slot kept across the park, run %d: %d heads left wrong in %d moves", try, bad, moves)
				return
			case moves > 0:
				t.Fatalf("hazard not detected: with the slot kept across the park, %d calls came back on another thread and every head is still right", moves)
			}
		}
		t.Skipf("no migration observed: in %d runs no task came back from its park on another thread, so the hazard was not exercised (the inline form itself passed above)", tries)
	})
}

// padLLHazard finds each pop's read of the slot in the IR (llvm3.go,
// padSlot), on x86-64 a call and on aarch64 an extractvalue of one,
// and padLLTLS the aarch64 call itself.
var (
	padLLHazard = regexp.MustCompile(`(?m)^\t(%pop\.\d+\.slot) = (?:call ptr asm sideeffect|extractvalue \{ ptr, i64 \}) .*$`)
	padLLTLS    = regexp.MustCompile(`(?m)^\t%pop\.\d+\.slot\.tls = .*\n`)
)
