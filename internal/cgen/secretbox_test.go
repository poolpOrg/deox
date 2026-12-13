package cgen

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// secretBoxStages move secretMoveSource's Cipher, 480 bytes of @secret
// words, into what the standard library boxes and hands across tasks
// (#1618): a sync.Frozen read through get, a sync.Mutex read through
// get (task.cell is the same builtin), a Mutex's swap, and a channel's
// send and receive. Each stage notes where the value was, moves it, and
// asks how many of the key's words are left there, whether it arrived
// whole, and, once what held it is dropped, how many are left in the
// live frames of the stack.
const secretBoxStages = `
@noinline fn frozen_stage(b: u64) -> (u64, int, u64) {
    let mut c = mk(b)
    discard note(&c)
    let mut src: u64 = 0
    let mut bad = 0
    {
        let f = sync.frozen(c)
        src = left(b)
        bad = wrong(f.get(), b)
    }
    return (src, bad, scan(b))
}

@noinline fn mutex_stage(b: u64) -> (u64, int, u64) {
    let mut c = mk(b)
    discard note(&c)
    let mut src: u64 = 0
    let mut bad = 0
    {
        let m = sync.mutex(c)
        src = left(b)
        bad = m.get(fn(x: mut Cipher) -> int => wrong(x, b))
    }
    return (src, bad, scan(b))
}

@noinline fn swap_stage(b: u64) -> (u64, int, u64) {
    let mut c = mk(b)
    discard note(&c)
    let mut src: u64 = 0
    let mut bad = 0
    {
        let m = sync.mutex(mk(b ^ 1))
        let old = m.swap(c)
        src = left(b)
        drop(old)
        bad = m.get(fn(x: mut Cipher) -> int => wrong(x, b))
    }
    return (src, bad, scan(b))
}

@noinline fn chan_stage(b: u64) -> (u64, int, u64) {
    let mut c = mk(b)
    discard note(&c)
    let mut src: u64 = 0
    let mut bad = 0
    {
        let ch = chan Cipher(1)
        ch <- c
        src = left(b)
        let d = <-ch or panic("closed")
        bad = wrong(d, b)
        drop(d)
    }
    return (src, bad, scan(b))
}

fn mk(b: u64) -> Cipher {
    let mut c = Cipher{ keys: Keys{ k: [60]u64{} }, id: 1 }
    fill(&c, b)
    return c
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64)
    let names = ["frozen", "mutex", "swap", "chan"]
    for k in 0..4 {
        let bk = b ^ ((k as u64 + 1) << 12)
        let (src, bad, live) = match k {
            0 => frozen_stage(bk)
            1 => mutex_stage(bk)
            2 => swap_stage(bk)
            _ => chan_stage(bk)
        }
        println(f"{names[k]} source {src} wrong {bad} live {live / 1000000}")
        println(f"{names[k]} returned {scan(bk) / 1000000} {scan(bk) / 1000 % 1000} {scan(bk) % 1000}")
    }
}
`

// TestSecretBoxMoves holds a move of a value that holds secrets into a
// Frozen, a Mutex (and swap's), and a channel to what
// TestSecretMoveLeavesNothing holds the language's own moves to
// (#1618, #1509): right after the move nothing of the key is left where
// the value was and it arrives whole, at -O0 and -O2 on both backends;
// once the holder has returned nothing is left anywhere; and under LLVM
// at -O2 nothing is left in the live frames once what held it is
// dropped. A Frozen's get gave a copy of the whole value back by value,
// and the builtins' parameter was a copy nothing wiped: both left the
// key in the holder's live frames on every build. Linux only, as
// TestStackScrub.
func TestSecretBoxMoves(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the scan reads /proc/self (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the stack is not read (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	decls := secretMoveSource[:strings.Index(secretMoveSource, "@noinline fn stage(")]
	src := "import \"sync\"\n" + decls + secretBoxStages
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretbox.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	line := regexp.MustCompile(`^(\w+) source (\d+) wrong (\d+) live (\d+)$`)
	back := regexp.MustCompile(`^(\w+) returned (\d+) (\d+) (\d+)$`)
	check := func(t *testing.T, bin string, framesClean bool) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		seen := 0
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if m := line.FindStringSubmatch(l); m != nil {
				src, _ := strconv.Atoi(m[2])
				bad, _ := strconv.Atoi(m[3])
				live, _ := strconv.Atoi(m[4])
				if src != 0 {
					t.Errorf("%s: right after the move, %d of the key's words are left where the value was", m[1], src)
				}
				if bad != 0 {
					t.Errorf("%s: %d of the key's words arrived wrong", m[1], bad)
				}
				if framesClean && live != 0 {
					t.Errorf("%s: once what held it is dropped, %d of the key's words are left in the live frames", m[1], live)
				}
				seen++
				continue
			}
			if m := back.FindStringSubmatch(l); m != nil {
				if m[2] != "0" || m[3] != "0" || m[4] != "0" {
					t.Errorf("%s: after the holder returned, key words are left: %s live, %s dead, %s elsewhere", m[1], m[2], m[3], m[4])
				}
				seen++
				continue
			}
			t.Fatalf("unexpected line %q in:\n%s", l, out)
		}
		if seen != 8 {
			t.Fatalf("%d lines of 8:\n%s", seen, out)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileCAt(t, []string{level, "-Wl,-z,now"}, secretMoveProbe(t, c)), false)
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
			check(t, compileLLVMAt(t, level, []string{"-Wl,-z,now"}, secretMoveProbe(t, c), ll), level == "-O2")
		})
	}
}
