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
	"github.com/poolpOrg/deox/internal/target"
)

// byValueStages pass a trivial secret by value, 480 bytes of key words
// with nothing to drop (#1698): an array of Secret[u64] and a struct of
// @secret words, each to a function of the program and to a builtin
// (List.push, which takes its element by value), then ask how many of
// the key's words are left in the caller's live frames once the
// holder's scope is gone. Every function that reads the words is
// @noinline, so that its copies are in a frame that is dead by then and
// not in the one measured: a method inlined into the stage spills the
// words it compares into the stage's own frame (47 phantom words in
// TestSecretResultSlot's tuple stage). The control leaves the key's
// words in a plain array whose address escapes before the scan, so a
// scan that finds nothing there finds nothing anywhere.
const byValueStages = `
struct Words {
    @secret k: [60]u64
}

@noinline fn words(b: u64) -> Words {
    let mut w = Words{ k: [60]u64{} }
    for i in 0..60 { w.k[i] = b | (i as u64) }
    return w
}

@noinline fn secrets(b: u64) -> [60]Secret[u64] {
    let mut s = [60]Secret[u64]{}
    for i in 0..60 { s[i] = (b | (i as u64)) as Secret[u64] }
    return s
}

@noinline fn wbad(w: Words, b: u64) -> int {
    let mut n = 0
    for i in 0..60 { if w.k[i] != (b | (i as u64)) { n += 1 } }
    return n
}

@noinline fn sbad(s: [60]Secret[u64], b: u64) -> int {
    let mut n = 0
    for i in 0..60 { if declassify(s[i]) != (b | (i as u64)) { n += 1 } }
    return n
}

@noinline fn wlbad(l: List[Words], b: u64) -> int => wbad(l[0], b)

@noinline fn slbad(l: List[[60]Secret[u64]], b: u64) -> int => sbad(l[0], b)

@noinline fn arr_fn_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let s = secrets(b)
        bad = sbad(s, b)
    }
    return (bad, scan(b))
}

@noinline fn words_fn_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let w = words(b)
        bad = wbad(w, b)
    }
    return (bad, scan(b))
}

@noinline fn arr_push_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let s = secrets(b)
        let mut l = [[60]Secret[u64]][]
        l.push(s)
        bad = slbad(l, b)
    }
    return (bad, scan(b))
}

@noinline fn words_push_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let w = words(b)
        let mut l = [Words][]
        l.push(w)
        bad = wlbad(l, b)
    }
    return (bad, scan(b))
}

// The control: the key's words in a plain array, which nothing wipes,
// whose address escapes to the probe's global (note) before the scan,
// so that no compiler drops a store the scan might read. An escape the
// compiler can see through (a function that reads one word) lets it
// drop the rest of the stores at -O2, and the scan finds nothing.
@noinline fn control_stage(b: u64) -> (int, u64) {
    let mut plain = [60]u64{}
    for i in 0..60 { plain[i] = b | (i as u64) }
    discard note(&plain)
    let live = scan(b)
    discard note(&plain)
    return (0, live)
}

// The probe's note and left, which the stages do not need, on a value
// of the base b, which no stage's scan counts (TestSecretResultSlot's).
@noinline fn probe(b: u64) {
    let mut w = words(b)
    discard note(&w)
    discard left(b)
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64)
    probe(b)
    let names = ["control", "arr_fn", "words_fn", "arr_push", "words_push"]
    for k in 0..5 {
        let bk = b ^ ((k as u64 + 1) << 12)
        let (bad, live) = match k {
            0 => control_stage(bk)
            1 => arr_fn_stage(bk)
            2 => words_fn_stage(bk)
            3 => arr_push_stage(bk)
            _ => words_push_stage(bk)
        }
        println(f"{names[k]} wrong {bad} live {live / 1000000}")
    }
}
`

// TestSecretByValue measures what a trivial secret passed by value
// leaves in its caller's live frames (#1698, step 1): on both backends
// at -O0 and -O2, under the C compiler the run has. It holds that the
// words arrived whole and that the control's scan finds the words left
// there on purpose, and that List.push, a builtin, which takes such an
// aggregate by address since step 2, leaves none of it (it left 59 at
// -O2 under gcc 13 and 16 and clang 18 and 23, and 57 at -O0 under both
// clangs); what a function of the program's leaves is logged. Linux and macOS,
// as TestStackScrub.
func TestSecretByValue(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the scan needs Linux or macOS (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the stack is not read (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	decls := secretMoveSource[:strings.Index(secretMoveSource, "struct Keys")]
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "byvalue.dx", []byte(decls+byValueStages))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	line := regexp.MustCompile(`^(\w+) wrong (-?\d+) live (\d+)$`)
	// The compilers, logged with the rows: the harness builds with "cc"
	// from PATH and ignores $CC (#1708), and the LLVM half's IR with
	// clangPath().
	version := func(name string) string {
		out, err := exec.Command(name, "--version").Output()
		if err != nil {
			return name + ": " + err.Error()
		}
		return strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
	}
	t.Logf("cc is %s; clang is %s", version(target.HostCC(target.OnPath)), version(clangPath()))
	check := func(t *testing.T, bin string) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		seen := 0
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			m := line.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("unexpected line %q in:\n%s", l, out)
			}
			bad, _ := strconv.Atoi(m[2])
			live, _ := strconv.Atoi(m[3])
			seen++
			if m[1] == "control" {
				// 59 at most: a word whose low byte is 0, the key's first,
				// is not counted (sm_key).
				if live < 50 {
					t.Errorf("%s: control: the scan found %d of the 59 words left in the live frames on purpose", t.Name(), live)
				}
				continue
			}
			if bad != 0 {
				t.Errorf("%s: %d of the key's words arrived wrong", m[1], bad)
			}
			if strings.HasSuffix(m[1], "_push") && live != 0 {
				// A builtin takes such an aggregate by address since
				// #1698's step 2 (builtinOwnByPtr): its argument's area
				// is gone.
				t.Errorf("%s: %s: %d of the key's words left in the live frames", t.Name(), m[1], live)
				continue
			}
			t.Logf("%s: %s: %d of the key's words left in the live frames", t.Name(), m[1], live)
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
