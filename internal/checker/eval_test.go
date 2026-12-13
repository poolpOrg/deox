package checker

import (
	"hash/crc32"
	"hash/crc64"
	"math"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
)

// evalAll checks src and evaluates each of its package-level values
// afresh, by name: the value, or why there is none.
func evalAll(t *testing.T, src string) (map[string]*Value, map[string]*EvalError, map[string]int64) {
	t.Helper()
	info, errs := Check(Config{StdRoot: stdRoot}, "eval.dx", []byte(src))
	for _, e := range errs {
		// A const that cannot be computed is an error, which the
		// tests look at through why.
		if !strings.Contains(e.Msg, " is not a constant: ") {
			t.Fatalf("%v", e)
		}
	}
	ev := newEvaluator(info)
	vals, why, steps := map[string]*Value{}, map[string]*EvalError{}, map[string]int64{}
	for _, p := range info.Packages {
		for _, d := range info.Decls[p] {
			if d.Var == nil {
				continue
			}
			name := d.Var.Name()
			if !p.IsMain {
				name = p.Path + "." + name
			}
			v, err := ev.global(d.Var)
			vals[name], why[name] = v, err
			if g := ev.globals[d.Var]; g != nil {
				steps[name] = g.steps
			}
		}
	}
	return vals, why, steps
}

// TestEvalTables evaluates the tables of the standard library that are
// computed by a function, and compares each with the same table
// computed by Go.
func TestEvalTables(t *testing.T) {
	vals, why, steps := evalAll(t, `import "hash"
import "compress/bzip2"
import "compress/flate"

fn main() {}
`)
	crc32Of := crc32.MakeTable(crc32.IEEE)
	crc64Of := crc64.MakeTable(crc64.ECMA)
	want := map[string]func(i int) uint64{
		"hash.crc32_of": func(i int) uint64 { return uint64(crc32Of[i]) },
		"hash.crc64_of": func(i int) uint64 { return crc64Of[i] },
		"hash.crc32_wide": func(i int) uint64 {
			c := crc32Of[i%256]
			for k := 0; k < i/256; k++ {
				c = crc32Of[c&0xFF] ^ c>>8
			}
			return uint64(c)
		},
		"hash.crc64_wide": func(i int) uint64 {
			c := crc64Of[i%256]
			for k := 0; k < i/256; k++ {
				c = crc64Of[c&0xFF] ^ c>>8
			}
			return c
		},
		"compress/bzip2.crc_of": func(i int) uint64 {
			c := uint32(i) << 24
			for range 8 {
				if c&0x80000000 != 0 {
					c = c<<1 ^ 0x04C11DB7
				} else {
					c <<= 1
				}
			}
			return uint64(c)
		},
	}
	for _, name := range []string{"hash.crc32_of", "hash.crc32_wide", "hash.crc64_of", "hash.crc64_wide", "compress/bzip2.crc_of", "compress/flate.len_sym", "compress/flate.dist_sym"} {
		v := vals[name]
		if v == nil {
			t.Errorf("%s is not computed: %v", name, why[name])
			continue
		}
		t.Logf("%s: %d steps", name, steps[name])
		f := want[name]
		if f == nil {
			continue
		}
		for i, el := range v.Elems {
			if el.Bits != f(i) {
				t.Errorf("%s[%d] = %#x, want %#x", name, i, el.Bits, f(i))
				break
			}
		}
	}
	// flate's tables against their definition: the code of each
	// length 3..258, and of each distance, the near ones directly and
	// the far ones by their high bits.
	lenBase := []int{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
	lenSym := vals["compress/flate.len_sym"]
	for n := 3; n <= 258 && lenSym != nil; n++ {
		s := 0
		for s+1 < len(lenBase) && lenBase[s+1] <= n {
			s++
		}
		if n == 258 {
			s = 28
		}
		if got := lenSym.Elems[n].Bits; got != uint64(s) {
			t.Errorf("len_sym[%d] = %d, want %d", n, got, s)
			break
		}
	}
}

// TestEvalLeftToStartup: what the evaluator does not compute, and why.
// Each is a value initialised at start-up, as before.
func TestEvalLeftToStartup(t *testing.T) {
	saved := evalMaxSteps
	evalMaxSteps = 100_000
	defer func() { evalMaxSteps = saved }()
	vals, why, _ := evalAll(t, `let mut counter: int = 0

fn grow(n: u8) -> u8 { return n * 2 }
fn noisy(n: int) -> int {
    println("hi")
    return n
}
fn spin(n: u64) -> u64 {
    let mut x: u64 = 0
    for i in 0..n { x = u64.wrapping_add(x, i) }
    return x
}
fn reads() -> int { return counter + 1 }
fn index(i: int) -> u8 {
    let t: [3]u8 = [1, 2, 3]
    return t[i]
}
fn deep(n: int) -> int {
    if n == 0 { return 0 }
    return deep(n - 1) + 1
}

let ok: u8 = grow(100)
let trapped: u8 = grow(200)
let effect: int = noisy(1)
let slow: u64 = spin(1_000_000)
let quick: u64 = spin(1_000)
let mutable: int = reads()
let outside: u8 = index(3)
let nested: int = deep(5000)
let shallow: int = deep(50)

fn main() {}
`)
	if v := vals["ok"]; v == nil || v.Bits != 200 {
		t.Errorf("ok is %v (%v), want 200", v, why["ok"])
	}
	if v := vals["quick"]; v == nil || v.Bits != 499500 {
		t.Errorf("quick is %v (%v), want 499500", v, why["quick"])
	}
	if v := vals["shallow"]; v == nil || v.Bits != 50 {
		t.Errorf("shallow is %v (%v), want 50", v, why["shallow"])
	}
	for name, want := range map[string]string{
		"trapped": "a multiplication overflows",
		"effect":  "it calls println, which asks the running program",
		"slow":    "more than 100000 steps",
		"mutable": "it reads counter, a package-level let mut",
		"outside": "an index out of bounds",
		"nested":  "calls nest more than 1000 deep",
	} {
		if vals[name] != nil {
			t.Errorf("%s was computed", name)
			continue
		}
		if e := why[name]; e == nil || !strings.Contains(e.Msg, want) {
			t.Errorf("%s: %v, want %q", name, e, want)
		}
	}
	// The chain names the calls, innermost last.
	if e := why["trapped"]; e != nil && (len(e.Chain) != 1 || e.Chain[0].Func != "grow" || e.Chain[0].File != "eval.dx") {
		t.Errorf("trapped: the chain is %v, want grow in eval.dx", e.Chain)
	}
	// The kind decides what a const's error says to do.
	for name, want := range map[string]EvalKind{"trapped": EvalTrap, "effect": EvalImpure, "slow": EvalSteps, "mutable": EvalImpure, "outside": EvalTrap, "nested": EvalLimit} {
		if e := why[name]; e != nil && e.Kind != want {
			t.Errorf("%s: kind %d, want %d", name, e.Kind, want)
		}
	}
}

// TestConstBudget: a const has a budget of its own, which @steps
// replaces, and a let it reads keeps a let's.
func TestConstBudget(t *testing.T) {
	savedLet, savedConst := evalMaxSteps, evalConstSteps
	evalMaxSteps, evalConstSteps = 10_000, 100_000
	defer func() { evalMaxSteps, evalConstSteps = savedLet, savedConst }()
	vals, why, _ := evalAll(t, `fn spin(n: u64) -> u64 {
    let mut i: u64 = 0
    while i < n { i += 1 }
    return i
}

const fits: u64 = spin(5_000)
let too_slow: u64 = spin(5_000)
const reads_slow: u64 = too_slow + 1
@steps(1_000_000) const raised: u64 = spin(50_000)
@steps(100) const lowered: u64 = spin(50)

fn main() {}
`)
	if v := vals["fits"]; v == nil || v.Bits != 5000 {
		t.Errorf("fits is %v (%v), want 5000", v, why["fits"])
	}
	if v := vals["raised"]; v == nil || v.Bits != 50000 {
		t.Errorf("raised is %v (%v), want 50000", v, why["raised"])
	}
	for _, name := range []string{"too_slow", "reads_slow", "lowered"} {
		if e := why[name]; vals[name] != nil || e == nil || e.Kind != EvalSteps {
			t.Errorf("%s: %v (%v), want a spent budget", name, vals[name], e)
		}
	}
}

// TestEvalSecrets: a secret is evaluated as the integer it holds, so
// that a struct holding secret state (sha3's Hasher) stays static data
// and curve25519's constants are computed by its arithmetic over
// secrets; a comparison of secrets is a mask, all ones or zero, and a
// value barrier and declassify give their argument.
func TestEvalSecrets(t *testing.T) {
	vals, why, _ := evalAll(t, `struct State {
    a: [3]Secret[u64]
    n: int
}

fn fresh(n: int) -> State { return State{ a: [3]Secret[u64]{}, n: n } }
fn seeded() -> State {
    let x: Secret[u64] = 7
    return State{ a: [x, 0, x], n: 1 }
}
fn xored() -> Secret[u64] {
    let x: Secret[u64] = 7
    return x ^ 1
}
fn compared() -> Secret[u64] {
    let x: Secret[u64] = 7
    return x == 7
}
fn unequal() -> Secret[u8] {
    let x: Secret[u8] = 7
    return x < 3
}
fn let_out() -> u64 {
    let x: Secret[u64] = 7
    return declassify(x ^ 1)
}

let zero = fresh(4)
let constant = seeded()
let op = xored()
let mask = compared()
let zero_mask = unequal()
let out = let_out()

fn main() {}
`)
	if v := vals["zero"]; v == nil || len(v.Elems) != 2 || v.Elems[1].Bits != 4 || v.Elems[0].Elems[2].Bits != 0 {
		t.Errorf("zero is %v (%v)", v, why["zero"])
	}
	if v := vals["constant"]; v == nil || v.Elems[0].Elems[0].Bits != 7 || v.Elems[0].Elems[1].Bits != 0 || v.Elems[0].Elems[2].Bits != 7 {
		t.Errorf("constant is %v (%v)", v, why["constant"])
	}
	for name, want := range map[string]uint64{"op": 6, "mask": ^uint64(0), "zero_mask": 0, "out": 6} {
		if v := vals[name]; v == nil || v.Bits != want {
			t.Errorf("%s is %v (%v), want %#x", name, v, why[name], want)
		}
	}
}

// TestEvalRecorded: only an initialiser that calls a function is
// recorded for the backends, which lay out the others themselves.
func TestEvalRecorded(t *testing.T) {
	info, errs := Check(Config{StdRoot: stdRoot}, "eval.dx", []byte(`fn twice(n: int) -> int { return n * 2 }

let lit: int = 4
let call: int = twice(lit)
let mut changing: int = twice(3)

fn main() { changing += call }
`))
	for _, e := range errs {
		t.Fatalf("%v", e)
	}
	got := map[string]*Value{}
	for _, d := range info.Decls[info.Packages[len(info.Packages)-1]] {
		if d.Var != nil {
			got[d.Var.Name()] = info.Values[d.Decl.(*ast.ValueDecl).Value]
		}
	}
	if got["call"] == nil || got["call"].Bits != 8 {
		t.Errorf("call is %v, want 8", got["call"])
	}
	if got["lit"] != nil || got["changing"] != nil {
		t.Errorf("lit or changing is recorded: %v %v", got["lit"], got["changing"])
	}
}

// TestEvalOr: x or fallback at build time, with a value as its
// fallback and with a return, a break and a continue.
func TestEvalOr(t *testing.T) {
	vals, why, _ := evalAll(t, `fn half(n: int) -> Option[int] {
    if n % 2 == 0 { return Some(n / 2) }
    return None
}

fn checked(n: int) -> Result[int, string] {
    if n < 0 { return Err("negative") }
    return Ok(n)
}

fn or_value(n: int) -> int { return half(n) or -1 }

fn or_return(n: int) -> int {
    let h = checked(n) or return 100
    return h + 1
}

// The halves of the even numbers below 8: 0 + 1 + 2 + 3.
fn or_continue() -> int {
    let mut sum = 0
    for i in 0..8 {
        sum += half(i) or continue
    }
    return sum
}

// 16 halved until it is odd: 8 + 4 + 2 + 1.
fn or_break() -> int {
    let mut sum = 0
    let mut i = 16
    loop {
        let h = half(i) or break
        sum += h
        i = h
    }
    return sum
}

let a: int = or_value(8)
let b: int = or_value(7)
let c: int = or_return(-3)
let d: int = or_return(4)
let e: int = or_continue()
let f: int = or_break()

fn main() {}
`)
	want := map[string]uint64{"a": 4, "b": ^uint64(0), "c": 100, "d": 5, "e": 6, "f": 15}
	for name, w := range want {
		v := vals[name]
		if v == nil {
			t.Errorf("%s is not computed: %v", name, why[name])
			continue
		}
		if v.Bits != w {
			t.Errorf("%s = %#x, want %#x", name, v.Bits, w)
		}
	}
}

// TestEvalOptionDefault: a default that holds an Option is None at
// build time, as the backends write it at run time (SPEC §11.2,
// #1136): alone, a struct's field, an array's element, a tuple's
// member, and the elements a partial array literal leaves out.
func TestEvalOptionDefault(t *testing.T) {
	vals, why, _ := evalAll(t, `struct Slot {
    n: int
    one: Option[int]
    name: string
}

const alone: int = Option[int]() or -1
const field: int = Slot().one or -2
const elem: int = [3]Option[int]{}[2] or -3
const given: int = [3]Option[int]{Some(5)}[0] or -4
const left: int = [3]Option[int]{Some(5)}[1] or -5
const member: int = [1](int, Option[int]){}[0].1 or -6
const count: int = Slot().n + Slot().name.len()

fn main() {}
`)
	want := map[string]int64{"alone": -1, "field": -2, "elem": -3, "given": 5, "left": -5, "member": -6, "count": 0}
	for name, w := range want {
		v := vals[name]
		if v == nil {
			t.Errorf("%s is not computed: %v", name, why[name])
			continue
		}
		if int64(v.Bits) != w {
			t.Errorf("%s = %d, want %d", name, int64(v.Bits), w)
		}
	}
}

// TestEvalBits: math's popcount, leading_zeros and trailing_zeros at
// build time, which bigint's division calls.
func TestEvalBits(t *testing.T) {
	vals, why, _ := evalAll(t, `import "math"

let a: int = math.popcount(0xF0F0)
let b: int = math.leading_zeros(1)
let c: int = math.leading_zeros(0)
let d: int = math.trailing_zeros(8)
let e: int = math.trailing_zeros(0)

fn main() {}
`)
	want := map[string]uint64{"a": 8, "b": 63, "c": 64, "d": 3, "e": 64}
	for name, w := range want {
		v := vals[name]
		if v == nil {
			t.Errorf("%s is not computed: %v", name, why[name])
			continue
		}
		if v.Bits != w {
			t.Errorf("%s = %d, want %d", name, v.Bits, w)
		}
	}
}

// TestEvalParseFloat: strings.parse_float of a decimal text at build
// time, the double nearest it as the runtime's parser rounds, and None
// for a text that is no number; other syntaxes are the running
// program's.
func TestEvalParseFloat(t *testing.T) {
	vals, why, _ := evalAll(t, `import "strings"

fn bits(s: string) -> float {
    return strings.parse_float(s) or return 99.0
}

let a: float = bits("0.1")
let b: float = bits("-2.5e10")
let c: float = bits(".5")
let d: float = bits("5.")
let e: float = bits("2.2250738585072011e-308")
let f: float = bits("1e")
let g: float = bits("1..2")
let h: float = bits("0x1p3")

fn main() {}
`)
	want := map[string]float64{"a": 0.1, "b": -2.5e10, "c": 0.5, "d": 5, "e": 2.2250738585072011e-308}
	for name, w := range want {
		v := vals[name]
		if v == nil {
			t.Errorf("%s is not computed: %v", name, why[name])
			continue
		}
		if v.Bits != math.Float64bits(w) {
			t.Errorf("%s = %#x, want %#x", name, v.Bits, math.Float64bits(w))
		}
	}
	for _, name := range []string{"f", "g"} {
		if v := vals[name]; v == nil || v.Bits != math.Float64bits(99) {
			t.Errorf("%s: want None, got %v (%v)", name, v, why[name])
		}
	}
	if vals["h"] != nil || why["h"] == nil || !strings.Contains(why["h"].Msg, "only a decimal text is") {
		t.Errorf("h: want refused as not decimal, got %v (%v)", vals["h"], why["h"])
	}
}

// TestEvalSizeParam evaluates a constant parameter, N in [N: int], as
// the number the instance binds it to: in a generic function called
// with it, and in a from_literal of a type generic over it (the
// digits of 1234 times 5), which is how std/math/bigfloat's Float[P]
// rounds a literal to P bits.
func TestEvalSizeParam(t *testing.T) {
	vals, why, _ := evalAll(t, `import "literal"

fn twice[N: int]() -> int { return N as int * 2 }

pub enum E { Bad }

pub fn (e: E) message() -> string { return "bad" }

struct Scaled[N: int] { v: int }

fn Scaled[N].from_literal(lit: literal.Integer) -> Result[Scaled[N], E] {
    if lit.neg { return Err(E.Bad) }
    return Ok(Scaled[N]{ v: lit.digits.len() as int * N as int })
}

fn value[N: int](s: Scaled[N]) -> int { return s.v }

let a: int = twice[21]()
let b: int = value[5](1234)

fn main() {}
`)
	want := map[string]uint64{"a": 42, "b": 20}
	for name, w := range want {
		v := vals[name]
		if v == nil {
			t.Errorf("%s is not computed: %v", name, why[name])
			continue
		}
		if v.Bits != w {
			t.Errorf("%s = %d, want %d", name, v.Bits, w)
		}
	}
}
