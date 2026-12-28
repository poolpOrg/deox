package checker

import (
	"strings"
	"testing"
)

// TestFloatMarker holds the checker to the floating marker
// (docs/rational-complex.md, step 3): the float types and the types
// declared over them meet it, a float parameter has what numeric gives,
// and anything else is refused with what to write instead.
func TestFloatMarker(t *testing.T) {
	const head = `type Ratio = f64
type Count = int
unit m
pub fn half[T: floating](x: T) -> T {
    let h: T = 0.5
    let mut acc = T()
    acc += x * h
    if acc < x { acc = acc + (x as f64 * 0.25) as T }
    println(f"{acc}")
    return acc
}
pub fn sum[T: numeric](a: T, b: T) -> T { return a + b }
pub fn via[T: floating](x: T) -> T { return sum(x, x) }
pub fn widen[T: numeric](x: T) -> T { return half(x) }
fn f(a: f32, b: f64, c: f16, d: bf16, r: Ratio, n: int, k: Count, m: f64[m], g: float) {
`
	cases := []struct {
		name, body, want string
	}{
		{"the float types", `let w = half(a) as f64 + half(b) + half(c) as f64 + half(d) as f64`, ""},
		{"the everyday float", `let w = half(g) + 1.0`, ""},
		{"a type declared over one", `let w = half(r)`, ""},
		{"a float constant", `let w = half(1.5)`, ""},
		{"float implies numeric", `let w = via(b)`, ""},
		{"an integer", `let w = half(n)`, "int does not satisfy floating: floating is float, f16, bf16, f32, f64 and the types declared over them; convert the argument, x as float, or write a constant with a point, 3.0"},
		{"a type declared over an integer", `let w = half(k)`, "Count does not satisfy floating: floating is float, f16, bf16, f32, f64 and the types declared over them; convert the argument, x as float, or write a constant with a point, 3.0"},
		{"an integer constant", `let w = half(3)`, "int does not satisfy floating: floating is float, f16, bf16, f32, f64 and the types declared over them; convert the argument, x as float, or write a constant with a point, 3.0"},
		{"a unit", `let w = half(m)`, "f64[m] does not satisfy floating: a number with a unit is not floating, as it is not numeric; strip the unit, x as f64"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := head + "    " + tc.body + "\n}\n"
			_, errs := Check(Config{StdRoot: stdRoot}, "float.dx", []byte(src))
			var msgs []string
			for _, e := range errs {
				msgs = append(msgs, e.Msg)
			}
			// widen, a pub function, passes a numeric T where float is
			// asked: the one error every case shares, said once.
			want := []string{"T may be any type here, and this needs it to be floating; bound it: [T: floating]"}
			if tc.want != "" {
				want = append(want, tc.want)
			}
			if strings.Join(msgs, "\n") != strings.Join(want, "\n") {
				t.Errorf("want\n%s\ngot:\n%s", strings.Join(want, "\n"), strings.Join(msgs, "\n"))
			}
		})
	}
}
