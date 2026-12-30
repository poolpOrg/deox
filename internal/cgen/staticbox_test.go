package cgen

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// staticBoxSrc converts a value of each kind of type into an interface:
// three with no data, a fieldless enum, an empty struct and a fieldless
// error through ?, and three that keep the heap box, a type with a drop
// of its own, an enum with a payload and a struct holding a secret.
const staticBoxSrc = `
enum Color { Red, Green, Blue }
struct Never { }
enum Fail { Bad, Worse }
struct Loud { }
enum Shape { Dot, Line(int) }
struct Key { @secret k: u64 }

interface Named {
    fn name() -> string
}

interface Ender {
    fn finish(own) -> int
}

enum Done { Yes, No }
fn (d: Done) finish() -> int => match d { Yes => 1, No => 2 }

fn (c: Color) name() -> string => match c { Red => "red", Green => "green", Blue => "blue" }
fn (n: Never) name() -> string => "never"
fn (l: Loud) name() -> string => "loud"
fn (l: own Loud) drop() { println("dropped") }
fn (s: Shape) name() -> string => match s { Dot => "dot", Line(n) => f"line {n}" }
fn (k: Key) name() -> string => "key"
fn (f: Fail) message() -> string => match f { Bad => "bad", Worse => "worse" }

fn check(i: int) -> Result[int, Fail] {
    if i < 0 { return Err(Fail.Bad) }
    return Ok(i)
}

fn twice(i: int) -> Result[int, Error] {
    let v = check(i)?
    return Ok(v * 2)
}

fn pick(i: int) -> Color => match i % 3 { 0 => Color.Red, 1 => Color.Green, _ => Color.Blue }

fn main() {
    let a: Named = Color.Green
    let b: Named = pick(2)
    let c: Named = Never{}
    let l: Named = Loud{}
    let s: Named = Shape.Dot
    let k: Named = Key{ k: 7 }
    let d: Ender = Done.No
    println(f"{d.finish()}")
    println(f"{a.name()} {b.name()} {c.name()} {l.name()} {s.name()} {k.name()}")
    match twice(-1) {
        Ok(n)  => println(f"{n}")
        Err(e) => println(e.message())
    }
}
`

// TestStaticBoxSites (#1476 (2)): a conversion into an interface of a
// value whose type has no data, a fieldless enum or an empty struct,
// with no drop of its own, takes one of the type's static boxes, one per
// value, immortal: never counted, so never dropped, never a collector's
// candidate and never freed, and copied by a mut method as any shared
// box is. A conversion of any other type allocates its box as before:
// one with a drop of its own (the drop runs per box), a payload, or a
// secret, which a static box would leave unwiped in the image; and any
// value boxed into an interface with an own method, whose table frees
// the box the method takes the value out of (main's review of #2307). On the C
// backend and in the LLVM backend's C half, whose bridges box.
// cmd/deox's TestStaticBox runs the same shapes, ASan and WASI included.
func TestStaticBoxSites(t *testing.T) {
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "staticbox.dx", []byte(staticBoxSrc))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	half, _, err := GenerateLLVM(info)
	if err != nil {
		t.Fatalf("generate llvm: %v", err)
	}
	heapSite := func(ty string) *regexp.Regexp {
		return regexp.MustCompile(`dxt_box_` + ty + ` \*(bx\d+|b) = \(dxt_box_` + ty + ` \*\)dx_box_raw\(`)
	}
	table := func(ty string, n int) *regexp.Regexp {
		return regexp.MustCompile(`(?m)^static dxt_box_` + ty + ` \w+\[` + strconv.Itoa(n) + `\] = \{ \{ \.hdr = \{ \.count = 1, \.flags = DX_IMMORTAL \}`)
	}
	rows := []struct {
		ty     string
		values int // the static boxes, 0 for the heap
	}{
		{"Color", 3},
		{"Never", 1},
		{"Fail", 2},
		{"Loud", 0},
		{"Shape", 0},
		{"Key", 0},
		{"Done", 0},
	}
	for _, unit := range []struct{ backend, c string }{{"c", c}, {"llvm", half}} {
		for _, r := range rows {
			heap := heapSite(r.ty).MatchString(unit.c)
			if r.values > 0 {
				if heap {
					t.Errorf("%s: a %s is boxed on the heap", unit.backend, r.ty)
				}
				if !table(r.ty, r.values).MatchString(unit.c) {
					t.Errorf("%s: no table of %d immortal boxes of %s", unit.backend, r.values, r.ty)
				}
				continue
			}
			if !heap {
				t.Errorf("%s: a %s is not boxed on the heap", unit.backend, r.ty)
			}
			if regexp.MustCompile(`(?m)^static dxt_box_` + r.ty + ` \w+\[`).MatchString(unit.c) {
				t.Errorf("%s: a %s has static boxes", unit.backend, r.ty)
			}
		}
	}
}

// TestStaticBoxIdentity: two conversions of the same value with no
// data now share one static box, which a program could tell only by
// the box's identity, and deox gives none. An interface value has no
// == and cannot be hashed, so it is neither compared nor a Map's key;
// there is no weak handle (internal/parser's TestWeakRefused); a
// value read through as? is a borrow whose address no deox code can
// take, & being a mut argument; and a mut method copies a shared box
// before it writes (cmd/deox's TestStaticBox: "fresh red"). Each
// probe here must be refused, with the words that say why.
func TestStaticBoxIdentity(t *testing.T) {
	const decls = `import "ffi"
enum Color { Red, Green }
interface Named { fn name() -> string }
fn (c: Color) name() -> string => "c"
`
	probes := []struct{ name, body, want string }{
		{"equality", `let a: Named = Color.Red
    let b: Named = Color.Red
    println(f"{a == b}")`, "an interface value has no =="},
		{"map key", `let a: Named = Color.Red
    let mut m: Map[Named, int] = {}
    m.insert(a, 1)`, "Named cannot be hashed, so it cannot be a key of a Map"},
		{"address through as?", `let a: Named = Color.Red
    match a as? Color {
        Some(k) => println(f"{ffi.address[Color](&k)}")
        None    => { }
    }`, "cannot borrow k mutably: it is immutable"},
	}
	for _, p := range probes {
		t.Run(p.name, func(t *testing.T) {
			src := decls + "fn main() {\n    " + p.body + "\n}\n"
			_, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "identity.dx", []byte(src))
			for _, e := range errs {
				if strings.Contains(e.Error(), p.want) {
					return
				}
			}
			t.Errorf("want an error containing %q, got %v", p.want, errs)
		})
	}
}
