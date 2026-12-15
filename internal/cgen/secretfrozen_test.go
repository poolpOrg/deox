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

// secretFrozenStages read a key, 60 Secret[u64] words in a sync.Frozen,
// the way the crypto packages read their key schedules (#608 step 12,
// part 9): reader takes a word of it into a local and gives the borrow
// to a callee, which reads it too; passer only gives the borrow on. Both
// hold a secret for the scrub (scrub.go): get()'s result is the key's
// type. A scrub that skipped the borrow, so that passer held none and
// only its callee's entry scrubbed, left two of the key's words in the
// dead stack under the LLVM backend, at -O0 and -O2: what this test was
// written to find.
const secretFrozenStages = `
fn arr_of(b: u64) -> [60]Secret[u64] {
    let mut a: [60]Secret[u64] = [60]Secret[u64]{}
    for i in 0..60 { a[i] = (b | (i as u64)) as Secret[u64] }
    return a
}

// Every word, xored: what it returns is 0 when it read them right.
@noinline fn fold(a: [60]Secret[u64], b: u64) -> u64 {
    let mut s = a[1]
    for i in 2..60 { s = s ^ a[i] }
    let mut want: u64 = b | 1
    for i in 2..60 { want = want ^ (b | (i as u64)) }
    return declassify(s) ^ want
}

@noinline fn reader(f: sync.Frozen[[60]Secret[u64]], b: u64) -> u64 {
    let w = f.get()[5]
    let x = declassify(w ^ f.get()[9])
    return (x ^ ((b | 5) ^ (b | 9))) + fold(f.get(), b)
}

@noinline fn passer(f: sync.Frozen[[60]Secret[u64]], b: u64) -> u64 => fold(f.get(), b)

// The box, made in a frame of its own, which holds the key while it
// builds it and is scrubbed on its way back: main holds only the box.
@noinline fn boxed(b: u64) -> sync.Frozen[[60]Secret[u64]] => sync.frozen(arr_of(b))

// note and left, which the probe gives bodies, instantiated.
@noinline fn uses(b: u64) -> u64 {
    let mut c = Cipher{ keys: Keys{ k: [60]u64{} }, id: 1 }
    discard note(&c)
    drop(c)
    return left(b)
}

fn main() {
    let b = seed(0xF0F0E5E5D2D20000 as u64)
    discard uses(b)
    let names = ["reader", "passer"]
    for k in 0..2 {
        let bk = b ^ ((k as u64 + 1) << 12)
        let f = boxed(bk)
        let x = if k == 0 { reader(f, bk) } else { passer(f, bk) }
        let s = scan(bk)
        println(f"{names[k]} {x} {s / 1000000} {s / 1000 % 1000}")
        drop(f)
    }
}
`

// TestSecretFrozenScrubbed holds a function that reads a key out of a
// sync.Frozen through get(), into a local and through a callee, and one
// that only passes the borrow on, to leaving none of the key's words in
// the stack once it has returned to a caller that holds no secret, live
// frames or dead: on both backends at -O0 and -O2 (#608 step 12, part
// 9). The box on the heap keeps them, as it should, until it is
// dropped; the scan's count of the rest of memory is not asserted.
func TestSecretFrozenScrubbed(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the scan needs Linux or macOS (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: memory is read whole (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	decls := secretMoveSource[:strings.Index(secretMoveSource, "@noinline fn stage(")]
	src := "import \"sync\"\n" + decls + secretFrozenStages
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretfrozen.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	row := regexp.MustCompile(`^(reader|passer) (\d+) (\d+) (\d+)$`)
	check := func(t *testing.T, bin string) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) != 2 {
			t.Fatalf("%d lines of 2:\n%s", len(lines), out)
		}
		for _, l := range lines {
			m := row.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("unexpected line %q in:\n%s", l, out)
			}
			if m[2] != "0" {
				t.Errorf("%s read the key wrong: %s", m[1], m[2])
			}
			if m[3] != "0" || m[4] != "0" {
				t.Errorf("%s: once it has returned, key words are left in the stack: %s live, %s dead", m[1], m[3], m[4])
			}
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
