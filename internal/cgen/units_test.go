package cgen

import (
	"math"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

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

type Speed = float[m / s]

struct Body {
    mass: float[kg]
    pos: float[m]
    vel: float[m / s]
}

fn speed(d: float[m], t: float[s]) -> float[m / s] {
    return d / t
}

fn step(b: mut Body, dt: float[s], force: float[N]) {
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
    let d: float[m] = 100.0
    let t: float[s] = 9.58
    let v: Speed = speed(d, t) as Speed
    let mut b = Body{ mass: 2.0, pos: 0.0, vel: 1.0 }
    step(&b, 0.5, 4.0)
    let g = 9.81 * m / (s * s)
    let h: float[m] = 0.5 * g * (t * t)
    let x: float = 2.5
    let dist = x * m
    println(f"{v > 10.0} {b.pos} {h} {(dist / m) as float + h as float} {3.0 as float[m] + d} {total([1, 2, 3])}")
}
`
	// The same program with every unit taken out: a type is its number,
	// a unit's name is gone, and the conversions that attached one are
	// the number itself.
	withoutUnits := `type Speed = float

struct Body {
    mass: float
    pos: float
    vel: float
}

fn speed(d: float, t: float) -> float {
    return d / t
}

fn step(b: mut Body, dt: float, force: float) {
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
    let d: float = 100.0
    let t: float = 9.58
    let v: Speed = speed(d, t) as Speed
    let mut b = Body{ mass: 2.0, pos: 0.0, vel: 1.0 }
    step(&b, 0.5, 4.0)
    let g = 9.81
    let h: float = 0.5 * g * (t * t)
    let x: float = 2.5
    let dist = x
    println(f"{v > 10.0} {b.pos} {h} {dist as float + h as float} {3.0 as float + d} {total([1, 2, 3])}")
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
		return noSites(c), ll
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

// TestUnitParams checks that a function generic only in units is
// compiled once (docs/units.md): mean over metres and over seconds,
// and math.sqrt of an area and of a plain f64, generate the same C and
// the same IR as the program with plain functions in their place.
func TestUnitParams(t *testing.T) {
	withUnits := `import "math"

unit m
unit s

fn mean[U: unit](xs: []float[U]) -> float[U] {
    let mut sum: float[U] = 0.0
    for x in xs {
        sum += x
    }
    return sum / xs.len() as float
}

fn main() {
    let ds: [3]float[m] = [1.0, 2.0, 6.0]
    let ts: [2]float[s] = [0.5, 1.5]
    let d = mean(ds)
    let t = mean[s](ts)
    let area: float[m**2] = d * d
    println(f"{d} {t} {math.sqrt(area)} {math.sqrt(2.0)}")
}
`
	withoutUnits := `import "math"

fn mean(xs: []float) -> float {
    let mut sum: float = 0.0
    for x in xs {
        sum += x
    }
    return sum / xs.len() as float
}

fn main() {
    let ds: [3]float = [1.0, 2.0, 6.0]
    let ts: [2]float = [0.5, 1.5]
    let d = mean(ds)
    let t = mean(ts)
    let area: float = d * d
    println(f"{d} {t} {math.sqrt(area)} {math.sqrt(2.0)}")
}
`
	gen := func(src string) (string, string) {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "unitparams.dx", []byte(src))
		if len(errs) > 0 {
			t.Fatalf("check: %v", errs[0])
		}
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		_, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		return c, ll
	}
	cWith, llWith := gen(withUnits)
	cWithout, llWithout := gen(withoutUnits)
	cWith, cWithout = noSites(cWith), noSites(cWithout)
	// One definition, under the name a plain function has.
	if n := strings.Count(cWith, "static dx_float dxe_main_f_mean(dxt_slice_float p_xs) {"); n != 1 {
		t.Errorf("mean is defined %d times in the C, want once", n)
	}
	if n := strings.Count(llWith, "define internal double @ll_dxe_main_f_mean("); n != 1 {
		t.Errorf("mean is defined %d times in the IR, want once", n)
	}
	if cWith != cWithout {
		t.Errorf("the C differs with and without units:\n%s", firstDiff(cWith, cWithout))
	}
	if llWith != llWithout {
		t.Errorf("the IR differs with and without units:\n%s", firstDiff(llWith, llWithout))
	}
}

// TestUnitTypes checks that a type generic only in units is one type to
// both backends (docs/units.md): Vec3[m] and Vec3[s], and the methods
// of Vec3[U], generate the same C and the same IR as a Vec3 without
// units, with one definition of the struct and of each method.
func TestUnitTypes(t *testing.T) {
	withUnits := `unit m
unit s

struct Vec3[U: unit] {
    x: f64[U]
    y: f64[U]
}

fn (a: Vec3[U]) add(b: Vec3[U]) -> Vec3[U] {
    return Vec3[U]{x: a.x + b.x, y: a.y + b.y}
}

fn (a: Vec3[U]) dot(b: Vec3[U]) -> f64[U**2] {
    return a.x * b.x + a.y * b.y
}

fn main() {
    let p = Vec3[m]{x: 1.0, y: 2.0}
    let v = Vec3[s]{x: 3.0, y: 4.0}
    let q = p.add(p)
    let w: Vec3[s] = v.add(v)
    println(f"{q.dot(p)} {w.dot(v)}")
}
`
	withoutUnits := `struct Vec3 {
    x: f64
    y: f64
}

fn (a: Vec3) add(b: Vec3) -> Vec3 {
    return Vec3{x: a.x + b.x, y: a.y + b.y}
}

fn (a: Vec3) dot(b: Vec3) -> f64 {
    return a.x * b.x + a.y * b.y
}

fn main() {
    let p = Vec3{x: 1.0, y: 2.0}
    let v = Vec3{x: 3.0, y: 4.0}
    let q = p.add(p)
    let w: Vec3 = v.add(v)
    println(f"{q.dot(p)} {w.dot(v)}")
}
`
	gen := func(src string) (string, string) {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "unittypes.dx", []byte(src))
		if len(errs) > 0 {
			t.Fatalf("check: %v", errs[0])
		}
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		_, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		return c, ll
	}
	cWith, llWith := gen(withUnits)
	cWithout, llWithout := gen(withoutUnits)
	if n := strings.Count(cWith, "struct dxt_Vec3 {"); n != 1 {
		t.Errorf("Vec3 is defined %d times in the C, want once", n)
	}
	if cWith != cWithout {
		t.Errorf("the C differs with and without units:\n%s", firstDiff(cWith, cWithout))
	}
	if llWith != llWithout {
		t.Errorf("the IR differs with and without units:\n%s", firstDiff(llWith, llWithout))
	}
}

// TestUnitDebug checks what a debug build says of a number with a unit
// (docs/units.md): the C declares it under a typedef of the number,
// dxu_f64_m_per_s, the description names that typedef f64[m/s], and the
// IR's debug information is that typedef over the number; a build
// without -g has none of it.
func TestUnitDebug(t *testing.T) {
	src := `unit m
unit s

@c struct Reading {
    v: f64[m / s]
    n: u32
}

fn main() {
    let speed: f64[m / s] = 2.5
    let r = Reading{ v: speed, n: 1 }
    println(f"{speed} {r.v}")
}
`
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "unitdebug.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	plain, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	_, plainLL, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "dxu_") || strings.Contains(plainLL, "dxu_") {
		t.Errorf("a build without -g names a unit")
	}
	u, c := debugOfSource(t, src)
	for _, want := range []string{"typedef dx_f64 dxu_f64_m_per_s;", "dxu_f64_m_per_s m_v;"} {
		if !strings.Contains(c, want) {
			t.Errorf("the debug unit lacks %q", want)
		}
	}
	if d := u.Types["dxu_f64_m_per_s"]; d.Name != "f64[m/s]" || d.Kind != "unit" || d.Elem != "f64" {
		t.Errorf("dxu_f64_m_per_s is described as %+v, want f64[m/s], a unit over f64", d)
	}
	_, ll, _, err := GenerateLLVMDebug(info)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`!DIDerivedType\(tag: DW_TAG_typedef, name: "dxu_f64_m_per_s", baseType: ![0-9]+\)`).MatchString(ll) {
		t.Errorf("the IR's debug information has no typedef dxu_f64_m_per_s")
	}
}

// orbitWant is what examples/orbit.dx prints, and what its twin
// without units, testdata/orbit_plain.dx, prints too.
const orbitWant = "orbit at 408 km: 7668.1 m/s, once every 92.58 min\n  after 5555 steps: back within 18.2 m of the start, never more than 4.3 m off the circle\n  energy -2.9400e+07 m**2/s**2, kept to a part in a billion\nthrow at 20 m/s, 45 deg: lands 40.80 m away after 2.885 s, 10.20 m at the top\n  the formula says 40.79 m\n"

// TestUnitsCompileTime compares the compile time of examples/orbit.dx
// with that of the same program without units (docs/units.md): checking
// units is a merge of short vectors per operation, and what it costs is
// lost in the rest of a compilation. The best of a few runs of each is
// compared, generously, since the machine may be busy; the twin is held
// to print what the example prints by TestPrograms.
func TestUnitsCompileTime(t *testing.T) {
	compile := func(path string) time.Duration {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		best := time.Duration(math.MaxInt64)
		for range 5 {
			start := time.Now()
			info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, path, src)
			if len(errs) > 0 {
				t.Fatalf("%s: %v", path, errs[0])
			}
			if _, err := Generate(info); err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	with := compile("../../examples/orbit.dx")
	without := compile("testdata/orbit_plain.dx")
	t.Logf("orbit.dx compiles in %v, without its units in %v", with, without)
	if with > 2*without+50*time.Millisecond {
		t.Errorf("orbit.dx takes %v to compile and the same program without units %v: units are to cost next to nothing", with, without)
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

// siteRecord is the record of where a check stands (body.go, site),
// whose line and column move with the units written around it.
var siteRecord = regexp.MustCompile(`\(\{ static const dx_site s_ = \{ "[^"]*", \d+, \d+ \}; &s_; \}\)`)

// noSites is the C with the sites of its checks taken out.
func noSites(c string) string { return siteRecord.ReplaceAllString(c, "SITE") }
