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

// secretClosureStages call a closure that captures 60 Secret[u64] from
// code that holds no secret (#1699): through a function value passed to
// a plain function, and as a task's body (#1659). make_f, which builds
// the key, holds it and is scrubbed where it returns; the closure's own
// frames, where it read the key, are under run's, which holds none.
// main asks, once each has returned, how many of the key's words are
// left: in the live frames, below the stack pointer, and elsewhere.
const secretClosureStages = `
fn arr_of(b: u64) -> [60]Secret[u64] {
    let mut a: [60]Secret[u64] = [60]Secret[u64]{}
    for i in 0..60 { a[i] = (b | (i as u64)) as Secret[u64] }
    return a
}

// The closure mixes every word of the key, as a cipher's round does,
// so that its frame holds them.
@noinline fn make_f(b: u64) -> fn() -> u64 {
    let a = arr_of(b)
    return fn() -> u64 {
        let mut acc: Secret[u64] = 0 as Secret[u64]
        for i in 0..60 {
            let w = a[i]
            acc = u64.wrapping_add(u64.wrapping_mul(acc ^ w, a[(i * 7) % 60]), fold(a[(i * 13) % 60]))
        }
        return declassify(acc) & 1
    }
}

// A word of the key passed by value, as a cipher's helpers take them.
@noinline fn fold(x: Secret[u64]) -> Secret[u64] => x ^ (x >> 7)

// Calls f under n frames of 256 bytes each, so that its frames lie
// below where main's own later calls reach: the scan then sees them.
// The same key mixed with no local of its own, the shape that left ten
// words on a task's stack at C -O2 under gcc 16 (#1659, #1699).
@noinline fn make_g(b: u64) -> fn() -> u64 {
    let a = arr_of(b)
    return fn() -> u64 {
        let mut acc: Secret[u64] = 0 as Secret[u64]
        for i in 0..60 { acc = u64.wrapping_add(u64.wrapping_mul(acc ^ a[i], a[(i * 7) % 60]), a[(i * 13) % 60]) }
        return declassify(acc) & 1
    }
}

@noinline fn run(f: fn() -> u64, n: int) -> u64 {
    let mut pad = [32]u64{}
    pad[n % 32] = n as u64
    if n > 0 { return run(f, n - 1) + (pad[0] & 0) }
    return f()
}

@noinline fn value_stage(b: u64) -> u64 {
    let f = make_f(b)
    let x = run(f, 64)
    drop(f)
    return x
}

// The task's body holds no secret: it makes the closure and calls it,
// on the task's own stack.
@noinline fn task_stage(b: u64) -> u64 {
    let got = chan u64(1)
    with s = task.scope() {
        s.start(fn() {
            let f = make_f(b)
            got <- f()
            drop(f)
            return Ok
        })
        s.wait() or panic("the task failed")
    }
    return <-got or panic("closed")
}

@noinline fn task_mix_stage(b: u64) -> u64 {
    let got = chan u64(1)
    with s = task.scope() {
        s.start(fn() {
            let f = make_g(b)
            got <- f()
            drop(f)
            return Ok
        })
        s.wait() or panic("the task failed")
    }
    return <-got or panic("closed")
}

// A function that holds a secret calls the closure 64 frames down,
// through run, which holds none: the closure's entry finds the holder's
// active and calls its body, which marks, without a scrub of its own
// (DX_SCRUB_HELD); the holder's scrub, where it returns to main, reaches
// the closure's frames.
@noinline fn held_stage(b: u64) -> u64 {
    let k: Secret[u64] = 7 as Secret[u64]
    let f = make_f(b)
    let x = run(f, 64)
    drop(f)
    return x ^ (declassify(k) & 0)
}

// A function that holds a secret starts a task whose body calls the
// closure: the task's mark starts at 0, so the closure's entry there
// scrubs for itself, the holder's scrub being on another stack.
@noinline fn spawned_stage(b: u64) -> u64 {
    let k: Secret[u64] = 7 as Secret[u64]
    let got = chan u64(1)
    with s = task.scope() {
        s.start(fn() {
            let f = make_f(b)
            got <- run(f, 16)
            drop(f)
            return Ok
        })
        s.wait() or panic("the task failed")
    }
    return (<-got or panic("closed")) ^ (declassify(k) & 0)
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
    let names = ["value", "task", "taskmix", "held", "spawned"]
    for k in 0..5 {
        let bk = b ^ ((k as u64 + 1) << 12)
        let x = match k {
            0 => value_stage(bk)
            1 => task_stage(bk)
            2 => task_mix_stage(bk)
            3 => held_stage(bk)
            _ => spawned_stage(bk)
        }
        discard x
        println(f"{names[k]} returned {scan(bk) / 1000000} {scan(bk) / 1000 % 1000} {scan(bk) % 1000}")
    }
}
`

// TestSecretClosureScrubbed holds a closure that holds a secret to
// leaving none of it once it has returned to code that holds none
// (#1699): through a function value, and as a task's body, two shapes
// (#1659), on both backends at -O0 and -O2; and under a function that
// holds one, which scrubs for it (DX_SCRUB_HELD), or that starts the
// task it runs in, which does not. Without its scrub, one left
// 2 key words in dead stack at -O0, and a task's body 1 to 2 at -O0 and
// one shape 10 at C -O2 under gcc 16. Linux and macOS, as TestStackScrub.
func TestSecretClosureScrubbed(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the scan needs Linux or macOS (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: memory is read whole (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	decls := secretMoveSource[:strings.Index(secretMoveSource, "@noinline fn stage(")]
	src := "import \"task\"\n" + decls + secretClosureStages
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretclosure.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	back := regexp.MustCompile(`^(\w+) returned (\d+) (\d+) (\d+)$`)
	check := func(t *testing.T, bin string) {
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
			if m[2] != "0" || m[3] != "0" || m[4] != "0" {
				t.Errorf("%s: once the closure has returned, key words are left: %s live, %s dead, %s elsewhere", m[1], m[2], m[3], m[4])
			}
			seen++
		}
		if seen != 5 {
			t.Fatalf("%d lines of 5:\n%s", seen, out)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileCAt(t, secretScanFlags(level), secretMoveProbe(t, c)))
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
			check(t, compileLLVMAt(t, level, secretScanFlags(), secretMoveProbe(t, c), ll))
		})
	}
}
