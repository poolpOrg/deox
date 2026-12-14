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

// secretLetStages bind by let what a container lends of secretMoveSource's
// Cipher, 480 bytes of @secret words in a resource (#1623): a List's get,
// a Map's get, a Frozen's get, and a Frozen's get through a handle to it
// (#1618's other path). The binding borrows, but its local is a copy of
// the value, which nothing drops; at the end of the binding's scope that
// copy is to be wiped as any local that holds a secret is. Each stage
// keeps the container alive past the binding's scope and asks how many of
// the key's words are left in the live frames of the stack: the
// container's own are on the heap, where the scan counts them elsewhere.
// Each value is moved into its container from a local, whose move wipes
// it: a call's result consumed straight into one is #1624's.
const secretLetStages = `
@noinline fn control_stage(b: u64) -> (int, u64) {
    let mut l: List[Cipher] = []
    let c = mk(b)
    l.push(c)
    let live = scan(b)
    drop(l)
    return (0, live)
}

@noinline fn list_stage(b: u64) -> (int, u64) {
    let mut l: List[Cipher] = []
    let c = mk(b)
    l.push(c)
    let mut bad = 0
    {
        let x = l.get(0) or panic("none")
        bad = wrong(x, b)
    }
    let live = scan(b)
    drop(l)
    return (bad, live)
}

@noinline fn map_stage(b: u64) -> (int, u64) {
    let mut m = [int, Cipher]{}
    let c = mk(b)
    m.insert(1, c)
    let mut bad = 0
    {
        let x = m.get(1) or panic("none")
        bad = wrong(x, b)
    }
    let live = scan(b)
    drop(m)
    return (bad, live)
}

@noinline fn frozen_stage(b: u64) -> (int, u64) {
    let c = mk(b)
    let f = sync.frozen(c)
    let mut bad = 0
    {
        let x = f.get()
        bad = wrong(x, b)
    }
    let live = scan(b)
    drop(f)
    return (bad, live)
}

@noinline fn handle_stage(b: u64) -> (int, u64) {
    let c = mk(b)
    let r = ref sync.frozen(c)
    let mut bad = 0
    {
        bad = wrong(r.get(), b)
    }
    let live = scan(b)
    drop(r)
    return (bad, live)
}

@noinline fn handle_let_stage(b: u64) -> (int, u64) {
    let c = mk(b)
    let r = ref sync.frozen(c)
    let mut bad = 0
    {
        let x = r.get()
        bad = wrong(x, b)
    }
    let live = scan(b)
    drop(r)
    return (bad, live)
}

@noinline fn loop_stage(b: u64) -> (int, u64) {
    let mut l: List[Cipher] = []
    for i in 0..4 {
        let c = mk(b)
        l.push(c)
    }
    let mut bad = 0
    for i in 0..4 {
        let x = l.get(i) or panic("none")
        bad += wrong(x, b)
    }
    let live = scan(b)
    drop(l)
    return (bad, live)
}

@noinline fn iflet_stage(b: u64) -> (int, u64) {
    let mut l: List[Cipher] = []
    let c = mk(b)
    l.push(c)
    let mut bad = 0
    if let Some(x) = l.get(0) {
        bad = wrong(x, b)
    }
    let live = scan(b)
    drop(l)
    return (bad, live)
}

@noinline fn match_stage(b: u64) -> (int, u64) {
    let mut l: List[Cipher] = []
    let c = mk(b)
    l.push(c)
    let mut bad = 0
    match l.get(0) {
        Some(x) => {
            bad = wrong(x, b)
        }
        None => {
            bad = 60
        }
    }
    let live = scan(b)
    drop(l)
    return (bad, live)
}

@noinline fn for_stage(b: u64) -> (int, u64) {
    let mut l: List[Cipher] = []
    for i in 0..2 {
        let c = mk(b)
        l.push(c)
    }
    let mut bad = 0
    for x in l {
        bad += wrong(x, b)
    }
    let live = scan(b)
    drop(l)
    return (bad, live)
}

struct Two {
    c: Cipher
    n: int
}

@noinline fn destructure_stage(b: u64) -> (int, u64) {
    let mut l: List[Two] = []
    let c = mk(b)
    let t = Two{ c: c, n: 1 }
    l.push(t)
    let mut bad = 0
    {
        let Two{ c: x, n } = l.get(0) or panic("none")
        bad = wrong(x, b) + n - 1
    }
    let live = scan(b)
    drop(l)
    return (bad, live)
}

// Keys, a trivial struct whose one field is @secret, and an array of
// Secret[u64]: values with nothing to drop, wiped as locals already,
// whose lent copies are the same gap.
fn keys_of(b: u64) -> Keys {
    let mut k = Keys{ k: [60]u64{} }
    for i in 0..60 { k.k[i] = b | (i as u64) }
    return k
}

@noinline fn wrong_keys(k: Keys, b: u64) -> int {
    let mut bad = 0
    for i in 0..60 { if (k.k[i] ^ b) != (i as u64) { bad += 1 } }
    return bad
}

fn arr_of(b: u64) -> [60]Secret[u64] {
    let mut a: [60]Secret[u64] = [60]Secret[u64]{}
    for i in 0..60 { a[i] = (b | (i as u64)) as Secret[u64] }
    return a
}

@noinline fn wrong_arr(a: [60]Secret[u64], b: u64) -> int {
    let mut bad = 0
    for i in 0..60 { if (declassify(a[i]) ^ b) != (i as u64) { bad += 1 } }
    return bad
}

@noinline fn keys_stage(b: u64) -> (int, u64) {
    let mut l: List[Keys] = []
    {
        // A trivial value is copied, not moved: its source is wiped
        // where its own scope ends.
        let k = keys_of(b)
        l.push(k)
    }
    let mut bad = 0
    {
        let x = l.get(0) or panic("none")
        bad = wrong_keys(x, b)
    }
    if let Some(y) = l.get(0) {
        bad += wrong_keys(y, b)
    }
    for z in l {
        bad += wrong_keys(z, b)
    }
    let live = scan(b)
    drop(l)
    return (bad, live)
}

// frozen_first freezes a copy of the list's first array, in a frame of
// its own: the or's result it copies is wiped where its scope ends.
@noinline fn frozen_first(l: List[[60]Secret[u64]]) -> sync.Frozen[[60]Secret[u64]] {
    return sync.frozen(l.get(0) or panic("none"))
}

// mutex_first locks a copy of the list's first array in a Mutex: its
// cell, freed with the Mutex, is wiped first (#1618).
@noinline fn mutex_first(l: List[[60]Secret[u64]]) -> sync.Mutex[[60]Secret[u64]] {
    return sync.mutex(l.get(0) or panic("none"))
}

@noinline fn array_stage(b: u64) -> (int, u64) {
    let mut l: List[[60]Secret[u64]] = []
    {
        let a = arr_of(b)
        l.push(a)
    }
    let f = frozen_first(l)
    let m = mutex_first(l)
    let mut bad = 0
    {
        let x = l.get(0) or panic("none")
        bad = wrong_arr(x, b)
        let y = f.get()
        bad += wrong_arr(y, b)
    }
    match l.get(0) {
        Some(w) => {
            bad += wrong_arr(w, b)
        }
        None => {
            bad += 60
        }
    }
    let live = scan(b)
    drop(l)
    drop(f)
    drop(m)
    return (bad, live)
}

// note and left, which the probe gives bodies, instantiated, out of
// main: main holds no secret, so that each stage's return is scrubbed.
@noinline fn uses(b: u64) -> u64 {
    let mut c = mk(b)
    discard note(&c)
    drop(c)
    return left(b)
}

fn mk(b: u64) -> Cipher {
    let mut c = Cipher{ keys: Keys{ k: [60]u64{} }, id: 1 }
    fill(&c, b)
    return c
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64)
    discard uses(b)
    let names = ["control", "list", "map", "frozen", "handle", "handle let", "loop", "if let", "match", "for", "destructure", "keys", "array"]
    for k in 0..13 {
        let bk = b ^ ((k as u64 + 1) << 12)
        let (bad, live) = match k {
            0 => control_stage(bk)
            1 => list_stage(bk)
            2 => map_stage(bk)
            3 => frozen_stage(bk)
            4 => handle_stage(bk)
            5 => handle_let_stage(bk)
            6 => loop_stage(bk)
            7 => iflet_stage(bk)
            8 => match_stage(bk)
            9 => for_stage(bk)
            10 => destructure_stage(bk)
            11 => keys_stage(bk)
            _ => array_stage(bk)
        }
        println(f"{names[k]}: wrong {bad} live {live / 1000000}")
        println(f"{names[k]}: returned {scan(bk) / 1000000} {scan(bk) / 1000 % 1000} {scan(bk) % 1000}")
    }
}
`

// TestSecretLentLets holds a let bound to what a container lends, a value
// that holds secrets, to leaving nothing in the live frames once the
// binding's scope has ended (#1623): its local is a copy nothing drops,
// wiped at the scope's end as any local that holds a secret is. Also a
// Frozen's get through a handle, which read the value where it lies only
// when the Frozen was named directly (#1618). On both backends at -O0
// and -O2 the value arrives whole and, once the holder has returned,
// nothing is left anywhere; under LLVM at -O2 nothing is left in the live
// frames once the binding's scope has ended, and under C at -O2 for the
// stages whose only copy was the binding's (the C compiler's own copies
// are #1509's). Linux only, as TestStackScrub.
func TestSecretLentLets(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the scan reads /proc/self (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the stack is not read (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	decls := secretMoveSource[:strings.Index(secretMoveSource, "@noinline fn stage(")]
	src := "import \"sync\"\n" + decls + secretLetStages
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretlet.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	line := regexp.MustCompile(`^([\w ]+): wrong (\d+) live (\d+)$`)
	back := regexp.MustCompile(`^([\w ]+): returned (\d+) (\d+) (\d+)$`)
	// The trivial values, Keys and the array, are copied into the List,
	// by push's by-value parameter: under C the compiler's copy of that
	// argument stays in the frame (#1509's remainder), so the C build
	// at -O2 holds only the other stages' frames clean.
	cClean := func(name string) bool { return name != "keys" && name != "array" }
	check := func(t *testing.T, bin string, framesClean func(string) bool) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		seen := 0
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if m := line.FindStringSubmatch(l); m != nil {
				bad, _ := strconv.Atoi(m[2])
				live, _ := strconv.Atoi(m[3])
				if bad != 0 {
					t.Errorf("%s: %d of the key's words arrived wrong", m[1], bad)
				}
				if framesClean(m[1]) && live != 0 {
					t.Errorf("%s: once the binding's scope has ended, %d of the key's words are left in the live frames", m[1], live)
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
		if seen != 26 {
			t.Fatalf("%d lines of 26:\n%s", seen, out)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			clean := func(string) bool { return false }
			if level == "-O2" {
				clean = cClean
			}
			check(t, compileCAt(t, []string{level, "-Wl,-z,now"}, secretMoveProbe(t, c)), clean)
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
			check(t, compileLLVMAt(t, level, []string{"-Wl,-z,now"}, secretMoveProbe(t, c), ll), func(string) bool { return level == "-O2" })
		})
	}
}
