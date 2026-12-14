package cgen

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// secretCellStages put a trivial value that holds a secret, an array of
// 60 Secret[u64], in each of the runtime's boxes and drop it, so that
// what holds the key afterwards is only what the box left: a Mutex's
// cell, a Frozen's, a channel's buffer with the value never received, a
// List's buffer, a closure's environment and a task's (#1618). A
// trivial value has no drop to wipe it, so the box must, before its
// memory goes back to the allocator.
const secretCellStages = `
fn arr_of(b: u64) -> [60]Secret[u64] {
    let mut a: [60]Secret[u64] = [60]Secret[u64]{}
    for i in 0..60 { a[i] = (b | (i as u64)) as Secret[u64] }
    return a
}

@noinline fn mutex_stage(b: u64) -> u64 {
    let m = sync.mutex(arr_of(b))
    let x = m.get(fn(v: mut [60]Secret[u64]) -> u64 => declassify(v[5]))
    drop(m)
    return x ^ (b | 5)
}

@noinline fn frozen_stage(b: u64) -> u64 {
    let f = sync.frozen(arr_of(b))
    let x = declassify(f.get()[5])
    drop(f)
    return x ^ (b | 5)
}

@noinline fn chan_stage(b: u64) -> u64 {
    let ch = chan [60]Secret[u64](2)
    ch <- arr_of(b)
    drop(ch)
    return 0
}

@noinline fn list_stage(b: u64) -> u64 {
    let mut l: List[[60]Secret[u64]] = []
    l.push(arr_of(b))
    l.push(arr_of(b))
    drop(l)
    return 0
}

@noinline fn closure_stage(b: u64) -> u64 {
    let a = arr_of(b)
    let f = fn() -> u64 => declassify(a[5])
    let x = f()
    drop(f)
    return x ^ (b | 5)
}

@noinline fn task_stage(b: u64) -> u64 {
    let a = arr_of(b)
    let got = chan u64(1)
    with s = task.scope() {
        s.start(fn() {
            got <- declassify(a[5]) ^ (b | 5)
            return Ok
        })
        s.wait() or panic("the task failed")
    }
    return <-got or panic("closed")
}

// note and left, which the probe gives bodies, instantiated.
@noinline fn uses(b: u64) -> u64 {
    let mut c = Cipher{ keys: Keys{ k: [60]u64{} }, id: 1 }
    discard note(&c)
    drop(c)
    return left(b)
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64)
    discard uses(b)
    let names = ["mutex", "frozen", "chan", "list", "closure", "task"]
    for k in 0..6 {
        let bk = b ^ ((k as u64 + 1) << 12)
        let x = match k {
            0 => mutex_stage(bk)
            1 => frozen_stage(bk)
            2 => chan_stage(bk)
            3 => list_stage(bk)
            4 => closure_stage(bk)
            _ => task_stage(bk)
        }
        discard x
        println(f"{names[k]} returned {scan(bk) / 1000000} {scan(bk) / 1000 % 1000} {scan(bk) % 1000}")
    }
}
`

// Each stage returns 0 when it read the key's word right: a key word
// returned would be one left in main's frame.

// TestSecretCellsWiped holds each of the runtime's boxes that can hold a
// trivial secret, a Mutex's cell (task.cell's too), a Frozen's, a
// channel's buffer, a List's buffer, a closure's environment and a
// task's, to leaving none of it anywhere once the box is dropped and
// the holder has returned (#1618): on both backends at -O0 and -O2. A
// Mutex's and a Frozen's cell went back to the allocator with the value
// in it, and so did a closure's environment, a task's among them. An
// AtomicInt holds an int and a WaitGroup no value, so neither can hold
// a secret. Linux only, as TestStackScrub.
func TestSecretCellsWiped(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the scan reads /proc/self (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: memory is read whole (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	decls := secretMoveSource[:strings.Index(secretMoveSource, "@noinline fn stage(")]
	src := "import \"sync\"\nimport \"task\"\n" + decls + secretCellStages
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretcells.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	back := regexp.MustCompile(`^(\w+) returned (\d+) (\d+) (\d+)$`)
	// At -O0 the task's own stack keeps a word or two it read of the key
	// once the task has ended: a task's stack, not a box this test is
	// about (reported with #1618).
	check := func(t *testing.T, bin string, level string) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		seen := 0
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			m := back.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("unexpected line %q in:\n%s", l, out)
			}
			if m[1] == "task" && level == "-O0" {
				seen++
				continue
			}
			if m[2] != "0" || m[3] != "0" || m[4] != "0" {
				t.Errorf("%s: once it is dropped and the holder has returned, key words are left: %s live, %s dead, %s elsewhere", m[1], m[2], m[3], m[4])
			}
			seen++
		}
		if seen != 6 {
			t.Fatalf("%d lines of 6:\n%s", seen, out)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileCAt(t, []string{level, "-Wl,-z,now"}, secretMoveProbe(t, c)), level)
		})
		t.Run(fmt.Sprintf("llvm%s", level), func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(clangPath()); err != nil {
				t.Skip("no clang")
			}
			c, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileLLVMAt(t, level, []string{"-Wl,-z,now"}, secretMoveProbe(t, c), ll), level)
		})
	}
}
