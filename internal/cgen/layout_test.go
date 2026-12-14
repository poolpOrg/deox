package cgen

import (
	"strings"
	"testing"
)

// TestEnumLayoutAsserts: the C unit holds an enum with several payload
// variants to the layout both backends compute (types.LayoutForABI).
// Shape has a 16-aligned variant (u128), which aligns the union to 16
// on every target; Cell has a pointer and an i64, laid out three ways:
// 8-byte pointers (amd64), 4-byte pointers with an i64 aligned to 8
// (wasm32), and both aligned to 4 (i386, target.MaxScalarAlign). The
// wasm32 build compiles these asserts (TestWasm*); the 32-bit ones
// compile in CI's cross-target jobs.
func TestEnumLayoutAsserts(t *testing.T) {
	src := []byte(`enum Shape { Dot, Pair(u8, int), Named(string), Wide(u128) }

enum Cell { Empty, At(*u8, u32), Big(i64) }

fn make(n: int) -> Shape {
    if n == 0 { return Dot }
    if n == 1 { return Pair(1, n) }
    if n == 2 { return Wide(n as u128) }
    return Named("x")
}

fn cell(n: int) -> Cell {
    if n == 0 { return Empty }
    return Big(n as i64)
}

fn main() {
    match make(2) { Named(s) => println(s), _ => println("other") }
    match cell(2) { Big(c) => println(f"{c}"), _ => println("other") }
}
`)
	shape := func(pair1 int) []string {
		return []string{
			`_Static_assert(sizeof(dxt_Shape) == 48, "c layout: size of dxt_Shape");`,
			`_Static_assert(_Alignof(dxt_Shape) == 16, "c layout: alignment of dxt_Shape");`,
			`_Static_assert(offsetof(dxt_Shape, u) == 16, "c layout: dxt_Shape.u");`,
			`_Static_assert(offsetof(dxt_Shape, u.v_Named._0) == 16, "c layout: dxt_Shape.Named._0");`,
			`_Static_assert(offsetof(dxt_Shape, u.v_Pair._0) == 16, "c layout: dxt_Shape.Pair._0");`,
			`_Static_assert(offsetof(dxt_Shape, u.v_Pair._1) == ` + itoa(pair1) + `, "c layout: dxt_Shape.Pair._1");`,
			`_Static_assert(offsetof(dxt_Shape, u.v_Wide._0) == 16, "c layout: dxt_Shape.Wide._0");`,
		}
	}
	cellAt := func(size, align, u, at1 int) []string {
		return []string{
			`_Static_assert(sizeof(dxt_Cell) == ` + itoa(size) + `, "c layout: size of dxt_Cell");`,
			`_Static_assert(_Alignof(dxt_Cell) == ` + itoa(align) + `, "c layout: alignment of dxt_Cell");`,
			`_Static_assert(offsetof(dxt_Cell, u) == ` + itoa(u) + `, "c layout: dxt_Cell.u");`,
			`_Static_assert(offsetof(dxt_Cell, u.v_At._0) == ` + itoa(u) + `, "c layout: dxt_Cell.At._0");`,
			`_Static_assert(offsetof(dxt_Cell, u.v_At._1) == ` + itoa(at1) + `, "c layout: dxt_Cell.At._1");`,
			`_Static_assert(offsetof(dxt_Cell, u.v_Big._0) == ` + itoa(u) + `, "c layout: dxt_Cell.Big._0");`,
		}
	}
	for _, c := range []struct {
		target string
		want   []string
	}{
		{"linux/amd64", append(shape(24), cellAt(24, 8, 8, 16)...)},
		{"wasi/wasm32", append(shape(24), cellAt(16, 8, 8, 12)...)},
		{"linux/386", append(shape(20), cellAt(12, 4, 4, 8)...)},
	} {
		got := generateFile(t, "shape.dx", c.target, src)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: the C unit has no %s", c.target, w)
			}
		}
	}
}
