package cgen

import (
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestUnits checks that units are erased (docs/units.md): a program
// with units and the same program without them generate the same C
// and the same IR, byte for byte, so that a unit costs nothing and
// changes nothing at run time.
func TestUnits(t *testing.T) {
	withUnits := `unit m
unit s
unit kg
unit N = kg * m / s**2

type Speed = f64[m / s]

struct Body {
    mass: f64[kg]
    pos: f64[m]
    vel: f64[m / s]
}

fn speed(d: f64[m], t: f64[s]) -> f64[m / s] {
    return d / t
}

fn step(b: mut Body, dt: f64[s], force: f64[N]) {
    let acc = force / b.mass
    b.vel += acc * dt
    b.pos += b.vel * dt
}

fn total(xs: []i64[m]) -> i64[m] {
    let mut sum: i64[m] = 0
    for x in xs {
        sum += x
    }
    return sum
}

fn main() {
    let d: f64[m] = 100.0
    let t: f64[s] = 9.58
    let v: Speed = speed(d, t) as Speed
    let mut b = Body{ mass: 2.0, pos: 0.0, vel: 1.0 }
    step(&b, 0.5, 4.0)
    let g = 9.81 * m / (s * s)
    let h: f64[m] = 0.5 * g * (t * t)
    let x: f64 = 2.5
    let dist = x * m
    print(f"{v > 10.0} {b.pos} {h} {(dist / m) as f64 + h as f64} {3.0 as f64[m] + d} {total([1, 2, 3])}")
}
`
	// The same program with every unit taken out: a type is its number,
	// a unit's name is gone, and the conversions that attached one are
	// the number itself.
	withoutUnits := `type Speed = f64

struct Body {
    mass: f64
    pos: f64
    vel: f64
}

fn speed(d: f64, t: f64) -> f64 {
    return d / t
}

fn step(b: mut Body, dt: f64, force: f64) {
    let acc = force / b.mass
    b.vel += acc * dt
    b.pos += b.vel * dt
}

fn total(xs: []i64) -> i64 {
    let mut sum: i64 = 0
    for x in xs {
        sum += x
    }
    return sum
}

fn main() {
    let d: f64 = 100.0
    let t: f64 = 9.58
    let v: Speed = speed(d, t) as Speed
    let mut b = Body{ mass: 2.0, pos: 0.0, vel: 1.0 }
    step(&b, 0.5, 4.0)
    let g = 9.81
    let h: f64 = 0.5 * g * (t * t)
    let x: f64 = 2.5
    let dist = x
    print(f"{v > 10.0} {b.pos} {h} {dist as f64 + h as f64} {3.0 as f64 + d} {total([1, 2, 3])}")
}
`
	gen := func(name, src string) (string, string) {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, name, []byte(src))
		if len(errs) > 0 {
			t.Fatalf("%s: check: %v", name, errs[0])
		}
		c, err := Generate(info)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return c, ll
	}
	// Both are checked under one file name: the name is in the output.
	cWith, llWith := gen("units.dx", withUnits)
	cWithout, llWithout := gen("units.dx", withoutUnits)
	if cWith != cWithout {
		t.Errorf("the C differs with and without units:\n%s", firstDiff(cWith, cWithout))
	}
	if llWith != llWithout {
		t.Errorf("the IR differs with and without units:\n%s", firstDiff(llWith, llWithout))
	}
	if !strings.Contains(cWith, "dx_f64") && !strings.Contains(cWith, "double") {
		t.Errorf("no double in the generated C?")
	}
}

// firstDiff shows the first line where two texts differ.
func firstDiff(a, b string) string {
	la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(la) && i < len(lb); i++ {
		if la[i] != lb[i] {
			return "line " + itoa(i+1) + ":\n  with:    " + la[i] + "\n  without: " + lb[i]
		}
	}
	return "one text is a prefix of the other: " + itoa(len(la)) + " lines against " + itoa(len(lb))
}

func itoa(n int) string {
	return strings.TrimSpace(strings.Repeat(" ", 0) + fmtInt(n))
}

func fmtInt(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	if neg {
		return "-" + string(digits)
	}
	return string(digits)
}
