package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// resultSlotStages return a value that holds a secret, an array of
// Secret[u64] and a struct with a @secret field, through each shape a
// caller takes it in (#1624): a let, an assignment, an assignment whose
// place is also an argument, a nested argument, an index, a receiver, a
// function that returns another's result, an Option's payload taken by
// `or`, a tuple let, an if let, a Result's payload taken by `?`, and
// through a function value. Each stage checks the words
// arrived whole and asks how many of the key's words are left in the
// live frames once the value's last holder is gone.
const resultSlotStages = `
struct Words {
    @secret k: [60]u64
}

// Out of line, so that a stage's live frames hold what the stage
// leaves, not the spills of this check's reads where the C compiler
// inlines it into the stage (a tuple let's stage showed 47 such words
// under gcc 16 at -O2, which a hardware watchpoint put here, #1624).
@noinline fn (w: Words) bad(b: u64) -> int {
    let mut n = 0
    for i in 0..60 { if (w.k[i] ^ b) != (i as u64) { n += 1 } }
    return n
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

// Writes the first half of its result before it reads the second half
// of w: were the result's slot w's place, it would read what it wrote.
@noinline fn shift(w: Words, by: u64) -> Words {
    let mut r = Words{ k: [60]u64{} }
    for i in 0..30 { r.k[i] = w.k[i + 30] - by }
    for i in 30..60 { r.k[i] = w.k[i - 30] + by }
    return r
}

@noinline fn passed(b: u64) -> Words {
    return words(b)
}

@noinline fn maybe(b: u64) -> Option[Words] {
    return Some(words(b))
}

@noinline fn sbad(s: [60]Secret[u64], b: u64) -> int {
    let mut n = 0
    for i in 0..60 { if (declassify(s[i]) ^ b) != (i as u64) { n += 1 } }
    return n
}

@noinline fn let_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let w = words(b)
        bad = w.bad(b)
    }
    return (bad, scan(b))
}

@noinline fn assign_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let mut w = Words{ k: [60]u64{} }
        w = words(b)
        bad = w.bad(b)
    }
    return (bad, scan(b))
}

@noinline fn alias_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let mut w = words(b)
        w = shift(w, 7)
        w = shift(w, 7)
        bad = w.bad(b)
    }
    return (bad, scan(b))
}

@noinline fn nested_stage(b: u64) -> (int, u64) {
    let bad = sbad(secrets(b), b)
    return (bad, scan(b))
}

// The check compares the word with b by xor, not with b | i: that is
// a key word itself, which clang computed in the stage's frame and
// spilled there, one word the scan counted as left (a hardware
// watchpoint put it there, #1624).
@noinline fn index_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    for i in 1..60 {
        if (declassify(secrets(b)[i]) ^ b) != (i as u64) { bad += 1 }
    }
    return (bad, scan(b))
}

@noinline fn receiver_stage(b: u64) -> (int, u64) {
    let bad = words(b).bad(b)
    return (bad, scan(b))
}

@noinline fn passed_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let w = passed(b)
        bad = w.bad(b)
    }
    return (bad, scan(b))
}

@noinline fn or_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let w = maybe(b) or panic("none")
        bad = w.bad(b)
    }
    return (bad, scan(b))
}

@noinline fn pair(b: u64) -> (Words, Words) {
    return (words(b), words(b))
}

// The parts of a tuple let read the call's slot where they lie, until
// their scope ends: under LLVM a wipe at the statement's end gave them
// zeros (#1624, PR A's first try, which broke curve25519's ladder).
// Under C the tuple let copies the value and its parts, wiped where
// the scope ends (#1624).
@noinline fn tuple_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let (x, y) = pair(b)
        bad = x.bad(b) + y.bad(b)
    }
    return (bad, scan(b))
}

@noinline fn iflet_stage(b: u64) -> (int, u64) {
    let mut bad = 60
    if let Some(w) = maybe(b) {
        bad = w.bad(b)
    }
    return (bad, scan(b))
}

@noinline fn checked(b: u64) -> Result[Words, int] {
    return Ok(words(b))
}

@noinline fn tried(b: u64) -> Result[int, int] {
    let w = checked(b)?
    return Ok(w.bad(b))
}

@noinline fn try_stage(b: u64) -> (int, u64) {
    let bad = tried(b) or 60
    return (bad, scan(b))
}

@noinline fn closure_stage(b: u64) -> (int, u64) {
    let f = fn(x: u64) -> Words => words(x)
    let mut bad = 0
    {
        let w = f(b)
        bad = w.bad(b)
    }
    return (bad, scan(b))
}

@noinline fn mutex_get_stage(b: u64) -> (int, u64) {
    let m = sync.mutex(b)
    let mut bad = 0
    {
        let w = m.get(fn(v: mut u64) -> Words => words(v))
        bad = w.bad(b)
    }
    return (bad, scan(b))
}

interface Source {
    fn get(b: u64) -> Words
}

struct Maker {
    n: int
}

fn (m: Maker) get(b: u64) -> Words => words(b)

@noinline fn source(n: int) -> Source => Maker{ n: n }

@noinline fn iface_stage(b: u64) -> (int, u64) {
    let s = source(1)
    let mut bad = 0
    {
        let w = s.get(b)
        bad = w.bad(b)
    }
    return (bad, scan(b))
}

@noinline fn value_stage(b: u64) -> (int, u64) {
    let f = words
    let mut bad = 0
    {
        let w = f(b)
        bad = w.bad(b)
    }
    return (bad, scan(b))
}

// The probe's note and left, which the stages do not need, on a value
// of the base b, which no stage's scan counts; in a function of its
// own, so that main holds no secret and each stage is scrubbed.
@noinline fn probe(b: u64) {
    let mut w = words(b)
    discard note(&w)
    discard left(b)
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64)
    probe(b)
    let names = ["let", "assign", "alias", "nested", "index", "receiver", "passed", "or", "tuple", "iflet", "try", "closure", "mutexget", "iface", "value"]
    for k in 0..15 {
        let bk = b ^ ((k as u64 + 1) << 12)
        let (bad, live) = match k {
            0 => let_stage(bk)
            1 => assign_stage(bk)
            2 => alias_stage(bk)
            3 => nested_stage(bk)
            4 => index_stage(bk)
            5 => receiver_stage(bk)
            6 => passed_stage(bk)
            7 => or_stage(bk)
            8 => tuple_stage(bk)
            9 => iflet_stage(bk)
            10 => try_stage(bk)
            11 => closure_stage(bk)
            12 => mutex_get_stage(bk)
            13 => iface_stage(bk)
            _ => value_stage(bk)
        }
        println(f"{names[k]} wrong {bad} live {live / 1000000}")
        println(f"{names[k]} returned {scan(bk) / 1000000} {scan(bk) / 1000 % 1000} {scan(bk) % 1000}")
    }
}
`

// TestSecretResultSlot holds a result that holds a secret to the slot
// its caller owns (#1624): at -O0 and -O2 on both backends each caller
// shape gets the value whole, the assignment whose place is also an
// argument and the parts of a tuple let included, and nothing of it is
// left anywhere once the holder has returned. At -O2 on both backends
// nothing is left in the live frames once the value's last holder is
// gone. Under C the callee writes into the let's variable or a
// temporary of the statement's (conv.go, resultByPtr); under LLVM into
// the let's adopted slot or a slot of the statement's (resultVal); the
// statement's is wiped where the statement ends, or where the scope
// does when bindings read it in place; under C a tuple let's copy and
// its parts are wiped where the scope ends. A call through a function
// value, a closure, an interface method or a builtin takes its result
// into a temporary of the statement's, wiped where the statement ends;
// that the C compiler builds the result there and keeps no copy of its
// own is held by this test under the compilers it runs with, not by
// construction (#1624). Every stage is held at every level on both
// backends but one: under C at -O0 the index stage leaves one word that
// is no result's, key word 59, the last its check read, in a scalar
// temporary of the check's own (a Secret of a number is not wiped copy
// by copy; its frame is, once the stage returns, which is held). Found
// at rbp-0x440 of index_stage's body under gcc 16 and clang 23: the
// value declassify returned; with the xor declassified instead, the
// element's copy, which C at -O0 still makes. Under LLVM, the word -O0
// left lay in the frame of the C bridge the IR calls scan through, a
// slot it never writes, which the scan counts as its own since #1771.
// Linux and macOS, as TestStackScrub.
func TestSecretResultSlot(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the scan needs Linux or macOS (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the stack is not read (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	decls := secretMoveSource[:strings.Index(secretMoveSource, "struct Keys")]
	src := "import \"sync\"\n" + decls + resultSlotStages
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "resultslot.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	line := regexp.MustCompile(`^(\w+) wrong (\d+) live (\d+)$`)
	back := regexp.MustCompile(`^(\w+) returned (\d+) (\d+) (\d+)$`)
	// held says which stages' live frames must be clean at the stage's
	// end: every one, but the index stage under C at -O0 (above).
	check := func(t *testing.T, bin string, held func(stage string) bool) {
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
				if held(m[1]) && live != 0 {
					t.Errorf("%s: once the value's holder is gone, %d of the key's words are left in the live frames", m[1], live)
				} else if live != 0 {
					t.Logf("%s: %d of the key's words left in the live frames, in a scalar temporary of the check (not wiped copy by copy; held once returned)", m[1], live)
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
		if seen != 30 {
			t.Fatalf("%d lines of 30:\n%s", seen, out)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileCAt(t, secretScanFlags(level), secretMoveProbe(t, c)), func(stage string) bool { return level == "-O2" || stage != "index" })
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
			check(t, compileLLVMAt(t, level, secretScanFlags(), secretMoveProbe(t, c), ll), func(string) bool { return true })
		})
	}
}

// secretResultABISource returns values that hold a secret (a struct of
// @secret words, an array of Secret[u64], a resource with a drop, an
// Option and a Result of one) through every kind of call the generator
// emits, each of which must agree with the callee on where the result
// goes (#1624: through the caller's slot, conv.go's resultByPtr): a
// direct call, a method, a call returned by its caller, an interface
// method's table, a function value, a closure, a generic function at
// that type and at a plain one, a generic type that holds the secret
// only through its parameter, ? and or on a Result
// and an Option, and a resource's result read in place and dropped.
// Each call checks what arrived and prints it; an ABI split between a
// caller and its callee reads garbage or crashes.
const secretResultABISource = `
struct Keys {
    @secret k: [60]u64
}

struct Cipher {
    keys: Keys
    name: string
}

fn (c: own Cipher) drop() {
    if c.name == "" { println("never") }
}

fn keys(b: u64) -> Keys {
    let mut w = Keys{ k: [60]u64{} }
    for i in 0..60 { w.k[i] = b | (i as u64) }
    return w
}

fn ok(w: Keys, b: u64) -> bool {
    for i in 0..60 { if w.k[i] != (b | (i as u64)) { return false } }
    return true
}

fn words(b: u64) -> [8]Secret[u64] {
    let mut s = [8]Secret[u64]{}
    for i in 0..8 { s[i] = (b | (i as u64)) as Secret[u64] }
    return s
}

fn mk(b: u64, name: string) -> Cipher => Cipher{ keys: keys(b), name: name }

fn again(b: u64) -> Keys => keys(b)

fn (w: Keys) flipped() -> Keys {
    let mut r = w
    for i in 0..60 { r.k[i] = r.k[i] ^ (1 << 40) }
    return r
}

fn maybe(b: u64, some: bool) -> Keys? {
    if some { return Some(keys(b)) }
    return None
}

enum Fail { Bad }

fn (e: Fail) message() -> string => "bad"

fn checked(b: u64, good: bool) -> Keys! {
    if !good { return Err(Fail.Bad) }
    return Ok(keys(b))
}

fn tried(b: u64) -> Keys! {
    let w = checked(b, true)?
    return Ok(w.flipped().flipped())
}

interface Source {
    fn get(b: u64) -> Keys
}

struct Plain {
    n: int
}

fn (p: Plain) get(b: u64) -> Keys => keys(b)

fn pass[T](x: T) -> T => x

struct Wrap[T] {
    v: T
}

fn unwrap[T](w: Wrap[T]) -> T {
    let Wrap{ v } = w
    return v
}

fn main() {
    let b = 0xC0FFEE5E5EC00000 as u64
    println(f"direct {ok(keys(b), b)}")
    println(f"array {declassify(words(b)[7]) == (b | 7)}")
    println(f"method {ok(keys(b ^ (1 << 40)).flipped(), b)}")
    println(f"returned {ok(again(b), b)}")
    let s: Source = Plain{ n: 1 }
    println(f"table {ok(s.get(b), b)}")
    let f = keys
    println(f"fn value {ok(f(b), b)}")
    let g = fn(x: u64) -> Keys => keys(x)
    println(f"closure {ok(g(b), b)}")
    println(f"generic {ok(pass(keys(b)), b)}")
    println(f"generic plain {pass(41) + 1}")
    println(f"generic field {ok(unwrap(Wrap{ v: keys(b) }), b)}")
    let w = tried(b) or panic("tried")
    println(f"try {ok(w, b)}")
    let e = checked(b, false)
    let bad = match e {
        Ok(_) => false
        Err(_) => true
    }
    println(f"err {bad}")
    let m = maybe(b, true) or keys(0)
    println(f"or {ok(m, b)} {maybe(b, false).is_none()}")
    println(f"resource {mk(b, "c").name} {ok(mk(b, "d").keys, b)}")
    println("end")
}
`

const secretResultABIWant = "direct true\n" +
	"array true\n" +
	"method true\n" +
	"returned true\n" +
	"table true\n" +
	"fn value true\n" +
	"closure true\n" +
	"generic true\n" +
	"generic plain 42\n" +
	"generic field true\n" +
	"try true\n" +
	"err true\n" +
	"or true true\n" +
	"resource c true\n" +
	"end\n"

// TestSecretResultABI holds every kind of call to agreeing with its
// callee on a result that holds a secret (#1624): the program's output,
// on both backends at -O0 and -O2, and under AddressSanitizer and UBSan
// when the test run is (a split ABI reads garbage or out of bounds).
func TestSecretResultABI(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretresultabi.dx", []byte(secretResultABISource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c, "dxt_Keys *restrict r_out") {
		t.Errorf("no Keys result goes through the caller's slot in the C")
	}
	run := func(t *testing.T, bin string) {
		t.Helper()
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if string(got) != secretResultABIWant {
			t.Errorf("got:\n%s\nwant:\n%s", got, secretResultABIWant)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		extra := []string{level}
		if f := os.Getenv("DEOX_CFLAGS"); f != "" {
			extra = append(extra, strings.Fields(f)...)
		}
		t.Run("c"+level, func(t *testing.T) {
			t.Parallel()
			run(t, compileCAt(t, extra, c))
		})
		t.Run("llvm"+level, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(clangPath()); err != nil {
				t.Skip("no clang")
			}
			c2, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			run(t, compileLLVMAt(t, level, nil, c2, ll))
		})
	}
}

// secretResultEffectsSource declares a function that returns a value
// holding a secret with every effect a caller may ask for, and leaves
// another's effects to inference.
const secretResultEffectsSource = `
struct Keys {
    @secret k: [8]u64
}

@noalloc @nopanic @realtime
fn keys(b: u64) -> Keys {
    let mut w = Keys{ k: [8]u64{} }
    for i in 0..8 { w.k[i] = b | (i as u64) }
    return w
}

fn inferred(b: u64) -> Keys => keys(b ^ 1)

@noalloc @nopanic @realtime
fn sum(b: u64) -> u64 {
    let w = inferred(b)
    let mut s: u64 = 0
    for i in 0..8 { s = u64.wrapping_add(s, w.k[i] & 0xff) }
    return s
}

fn main() {
    println(f"{sum(0x100)}")
}
`

// TestSecretResultEffects holds the result's slot to the backend's own
// (#1624): a function whose result goes through the caller's slot keeps
// the effects it declares and those inferred for it, the same before
// and after either backend has generated it, and its callers' are
// checked as before. deox doc prints the signature the source wrote
// (internal/doc, TestSecretResultSignature).
func TestSecretResultEffects(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secreteffects.dx", []byte(secretResultEffectsSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	effects := map[string]checker.Effect{}
	for fn, e := range info.Effects {
		if fn.Pkg != nil && fn.Pkg.IsMain {
			effects[fn.Name()] = e
		}
	}
	// Inferred for each: the declared @nopanic and @realtime are held
	// by the check itself, which passed.
	const want = checker.NoBlock | checker.NoAlloc
	for _, name := range []string{"keys", "inferred", "sum"} {
		if effects[name]&want != want {
			t.Errorf("%s: effects %b, want %b among them", name, effects[name], want)
		}
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c, "dxt_Keys *restrict r_out") {
		t.Errorf("no Keys result goes through the caller's slot in the C")
	}
	c2, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for fn, e := range info.Effects {
		if fn.Pkg != nil && fn.Pkg.IsMain && effects[fn.Name()] != e {
			t.Errorf("%s: effects %b after generating, %b before", fn.Name(), e, effects[fn.Name()])
		}
	}
	run := func(t *testing.T, bin string) {
		t.Helper()
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil || string(got) != "32\n" {
			t.Errorf("run: %v\n%s\nwant 32", err, got)
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		run(t, compileCAt(t, []string{"-O2"}, c))
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		run(t, compileLLVMAt(t, "-O2", nil, c2, ll))
	})
}
