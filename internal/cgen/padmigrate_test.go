package cgen

import (
	"os"
	"os/exec"
	"regexp"
	"runtime"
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
const padMigrateSource = `import "crypto/subtle"
import "task"

fn mark[T: numeric](x: T) -> T {
    return x
}

@noinline fn hold(c: chan int, i: int) -> int {
    let mut a = [8]u64{}
    onexit subtle.wipe(&a)
    a[i & 7] = i as u64
    let v = <-c or 0
    return v + a[v] as int
}

fn worker(c: chan int, n: int) -> int {
    let mut bad = 0
    for i in 0..n {
        let before = mark(0 as u64)
        discard hold(c, i)
        if mark(0 as u64) != before { bad += 1 }
    }
    return bad
}

fn main() {
    let k = 16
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
    // One feeder: each send wakes a worker that parked, on whichever
    // thread is free.
    for i in 0..n {
        for t in 0..k { feeds[t] <- (i + t) % 8 }
    }
    let mut bad = 0
    for t in 0..k { bad += <-results or 0 }
    println(f"pads left wrong after a park: {bad}")
}
`

// padMarkC is mark's body: the head of the running task's stack of pads,
// read through a call the compiler cannot see into, so on the thread
// the task is on now.
const padMarkC = `
extern __thread dx_pad *dx_pads;
__attribute__((noinline)) static uint64_t pad_mark_now(void) {
	__asm__ __volatile__("" ::: "memory");
	return (uint64_t)(uintptr_t)dx_pads;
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
// inline; elsewhere the calls are what they were.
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
	run := func(t *testing.T, bin string) string {
		t.Helper()
		got, err := exec4(bin)
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		return got
	}
	const ok = "pads left wrong after a park: 0"
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		if body := funcText(c, " dxe_main_f_hold"); !strings.Contains(body, "DX_PAD_PUSH(&pad_)") || !strings.Contains(body, "DX_PAD_POP()") {
			t.Fatalf("hold has no inline pad:\n%s", body)
		}
		if got := run(t, compileC(t, padMigrateProbe(t, c, false), Links(info)...)); got != ok {
			t.Errorf("got %q, want %q", got, ok)
		}
		if strings.Contains(os.Getenv("DEOX_CFLAGS"), "DX_PADS_CALLS") {
			return // the calls, which have no slot to keep
		}
		// The hazard: heads left wrong, or a pad's handler or a pop
		// reached through the pad of a frame that has returned, which
		// crashes as often as not. Either is the test seeing it.
		if got, err := exec4(compileC(t, padMigrateProbe(t, c, true), Links(info)...)); err == nil && got == ok {
			t.Errorf("with the slot kept across the park, every head is still right: the test does not see a task move between threads")
		} else {
			t.Logf("with the slot kept across the park: %v %s", err, got)
		}
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		c, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		if got := run(t, compileLLVM(t, padMigrateProbe(t, c, false), ll)); got != ok {
			t.Errorf("got %q, want %q", got, ok)
		}
	})
}
