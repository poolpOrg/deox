package cgen

import (
	"strings"
	"testing"
)

// TestEnumLayoutAsserts: the C unit holds an enum with several payload
// variants to the layout both backends compute (types.LayoutForABI),
// on a 64-bit target and on i386, which aligns an 8-byte number to 4
// inside a struct (target.MaxScalarAlign).
func TestEnumLayoutAsserts(t *testing.T) {
	src := []byte(`enum Shape { Dot, Pair(u8, int), Named(string) }

fn make(n: int) -> Shape {
    if n == 0 { return Dot }
    if n == 1 { return Pair(1, n) }
    return Named("x")
}

fn main() {
    match make(2) { Named(s) => println(s), _ => println("other") }
}
`)
	for _, c := range []struct {
		target string
		want   []string
	}{
		{"linux/amd64", []string{
			`_Static_assert(sizeof(dxt_Shape) == 32, "c layout: size of dxt_Shape");`,
			`_Static_assert(_Alignof(dxt_Shape) == 8, "c layout: alignment of dxt_Shape");`,
			`_Static_assert(offsetof(dxt_Shape, u) == 8, "c layout: dxt_Shape.u");`,
			`_Static_assert(offsetof(dxt_Shape, u.v_Named._0) == 8, "c layout: dxt_Shape.Named._0");`,
			`_Static_assert(offsetof(dxt_Shape, u.v_Pair._0) == 8, "c layout: dxt_Shape.Pair._0");`,
			`_Static_assert(offsetof(dxt_Shape, u.v_Pair._1) == 16, "c layout: dxt_Shape.Pair._1");`,
		}},
		{"linux/386", []string{
			`_Static_assert(sizeof(dxt_Shape) == 24, "c layout: size of dxt_Shape");`,
			`_Static_assert(_Alignof(dxt_Shape) == 4, "c layout: alignment of dxt_Shape");`,
			`_Static_assert(offsetof(dxt_Shape, u) == 4, "c layout: dxt_Shape.u");`,
			`_Static_assert(offsetof(dxt_Shape, u.v_Pair._1) == 8, "c layout: dxt_Shape.Pair._1");`,
		}},
	} {
		got := generateFile(t, "shape.dx", c.target, src)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: the C unit has no %s", c.target, w)
			}
		}
	}
}
