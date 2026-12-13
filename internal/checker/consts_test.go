package checker

import (
	"math"
	"strings"
	"testing"
)

// TestExactConstants checks that an untyped constant expression is
// folded exactly, in the arithmetic of the type it takes, and that only
// the final value is checked against that type (SPEC §4.2).
func TestExactConstants(t *testing.T) {
	src := `fn main() {
    let a: int = 1 + 2
    let b: int = 10 - 12
    let c: int = 6 * 7
    let d: int = 7 / 2
    let e: f64 = 7 / 2
    let f: int = -7 % 3
    let g: int = (1 << 70) >> 68
    let h: u8 = 200 + 100 - 100
    let i: f64 = 0.1 + 0.2
    let j: f64 = 1.5 * 2 + 7 / 2
    let k: u8 = ~0
    let l: i8 = ~0
    let m: int = (0xff & 0x0f) | (0x100 ^ 1)
    let n: f32 = 1.0 / 3
    let o: i64 = -(1 << 63)
    let p: u128 = (1 << 127) + 1
    let q = 3 * 4 + 1
    let r: f64 = 1 << 3
    let s = ((1 << 70) >> 68) as int
    let u = (7 / 2) as f64
    println(f"{a}{b}{c}{d}{e}{f}{g}{h}{i}{j}{k}{l}{m}{n}{o}{p}{q}{r}{s}{u}")
}
`
	ints := map[int]string{
		2: "3", 3: "-2", 4: "42", 5: "3", 7: "-1", 8: "4", 9: "200",
		12: "255", 13: "-1", 14: "271", 16: "-9223372036854775808",
		17: "170141183460469231731687303715884105729", 18: "13", 20: "4",
	}
	floats := map[int]float64{
		6: 3.5, 10: 0.3, 11: 6.5, 15: float64(float32(1.0 / 3.0)), 19: 8, 21: 3.5,
	}
	info, errs := Check(Config{StdRoot: stdRoot}, "consts.dx", []byte(src))
	for _, e := range errs {
		t.Fatalf("%v", e)
	}
	got := map[int]*Folded{}
	for e, f := range info.Consts {
		got[e.Pos().Line] = f
	}
	for line, want := range ints {
		f := got[line]
		switch {
		case f == nil:
			t.Errorf("line %d: not folded", line)
		case f.IsFloat || f.Int.String() != want:
			t.Errorf("line %d: folded to %+v, want %s", line, f, want)
		}
	}
	for line, want := range floats {
		f := got[line]
		switch {
		case f == nil:
			t.Errorf("line %d: not folded", line)
		case !f.IsFloat || math.Float64bits(f.Float) != math.Float64bits(want):
			t.Errorf("line %d: folded to %+v, want %v", line, f, want)
		}
	}

	bad := []struct{ expr, want string }{
		{"let a: u8 = 200 + 100", "the constant 300 does not fit in u8, which holds 0 to 255; use u16"},
		{"let a: i8 = -100 - 29", "the constant -129 does not fit in i8, which holds -128 to 127; use i16"},
		{"let a: u8 = 1 - 2", "the constant -1 does not fit in u8, which holds 0 to 255; use i8"},
		{"let a: int = 1 << 64", "the constant 18446744073709551616 does not fit in int"},
		{"let a = 1 << 100000000", "at most 512 bits"},
		{"let a: int = 1 / 0", "division by zero"},
		{"let a: int = 5 % (2 - 2)", "division by zero"},
		{"let a = 300 as u8", "the constant 300 does not fit in u8"},
		{"let a = (200 + 100) as u8", "the constant 300 does not fit in u8"},
		{"let a: u8 = 9\n    let b = a == 200 + 100", "the constant 300 does not fit in u8"},
	}
	// Floats never trap (SPEC §4.3): what exact folding cannot give is
	// left to run time, which gives an infinity or a NaN.
	for _, expr := range []string{"let a: f64 = 0.0 / 0.0", "let a: f64 = 1.0e308 * 10.0", "let a: f32 = 1e39 * 1", "let a: f64 = 1e20000 / 1e19999"} {
		src := "fn main() {\n    " + expr + "\n    println(f\"{a}\")\n}\n"
		if _, errs := Check(Config{StdRoot: stdRoot}, "inf.dx", []byte(src)); len(errs) > 0 {
			t.Errorf("%s: %v", expr, errs[0])
		}
	}
	for _, tc := range bad {
		src := "fn main() {\n    " + tc.expr + "\n}\n"
		_, errs := Check(Config{StdRoot: stdRoot}, "bad.dx", []byte(src))
		found := false
		for _, e := range errs {
			if strings.Contains(e.Msg, tc.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: want an error containing %q, got %v", tc.expr, tc.want, errs)
		}
	}
}
