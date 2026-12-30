package cgen

import (
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// TestHeaderSpellAgrees holds the library header's spelling and the
// checker's rule for an export's types together (#2391). The header asks
// the checker whether a type is spelt (spellExport), so the decision is
// one table; this holds the writing to it: every basic kind, every name
// of ffi's, and composites each side reaches by a recursion of its own
// (pointers, an arena's borrow, @c structs and their array fields, nested
// too, generic ones, named types, extern fns and what they take), spelt
// where the checker passes them and refused where it does not.
func TestHeaderSpellAgrees(t *testing.T) {
	for k, b := range types.Typ {
		_, err := (&header{done: map[*types.Named]bool{}}).spell(b)
		if (err == nil) != (checker.SpeltInC(b) == nil) {
			t.Errorf("%s (kind %d): the header spells it: %v, the checker passes it: %v", b, k, err == nil, checker.SpeltInC(b) == nil)
		}
	}
	ffi := &types.Package{Path: "ffi", Name: "ffi"}
	main := &types.Package{Path: "main", Name: "main"}
	named := func(pkg *types.Package, name string, u types.Type, c bool, args ...types.Type) *types.Named {
		n := types.NewNamed(types.NewTypeName(name, token.Pos{}, pkg), nil)
		n.SetUnderlying(u)
		n.Attrs = map[string]bool{"c": c}
		n.Args = args
		return n
	}
	i32, f64 := types.Typ[types.I32], types.Typ[types.F64]
	cUint := named(ffi, "c_uint", types.Typ[types.U32], false)
	point := named(main, "Point", &types.Struct{Fields: []*types.Field{{Name: "x", Type: f64}, {Name: "y", Type: f64}}}, true)
	grid := named(main, "Grid", &types.Struct{Fields: []*types.Field{{Name: "cells", Type: &types.Array{Elem: i32, Len: 4}}, {Name: "at", Type: point}}}, true)
	pair := &types.Tuple{Elems: []types.Type{i32, i32}}
	// The composites, which each side reaches through a recursion of its
	// own (asm's and syntax's reviews): spelt and not, in one table.
	for _, c := range []struct {
		name string
		t    types.Type
	}{
		{"*i32", &types.Ptr{Elem: i32}},
		{"*mut Point", &types.Ptr{Mut: true, Elem: point}},
		{"*string", &types.Ptr{Elem: types.Typ[types.String]}},
		{"borrow i32", &types.Ptr{Elem: i32, Arena: true}},
		{"Point", point},
		{"Grid, an array field", grid},
		{"a @c struct with a tuple field", named(main, "HasPair", &types.Struct{Fields: []*types.Field{{Name: "p", Type: pair}}}, true)},
		{"Wrap[i32], a generic @c struct", named(main, "Wrap", &types.Struct{Fields: []*types.Field{{Name: "v", Type: i32}}}, true, i32)},
		{"Count, a named u32", named(main, "Count", types.Typ[types.U32], false)},
		{"Flags, a named ffi.c_uint", named(main, "Flags", cUint, false)},
		{"Plain, a struct that is not @c", named(main, "Plain", &types.Struct{Fields: []*types.Field{{Name: "a", Type: i32}}}, false)},
		{"[4]i32", &types.Array{Elem: i32, Len: 4}},
		{"(i32, i32)", pair},
		{"extern fn(Point) -> i32", &types.Signature{Extern: "c", Params: []*types.Param{{Name: "p", Type: point}}, Result: i32}},
		{"extern fn((i32, i32)) -> i32", &types.Signature{Extern: "c", Params: []*types.Param{{Name: "p", Type: pair}}, Result: i32}},
		{"extern fn() -> [2]i32", &types.Signature{Extern: "c", Result: &types.Array{Elem: i32, Len: 2}}},
		{"extern fn(i32?) -> i32", &types.Signature{Extern: "c", Params: []*types.Param{{Name: "o", Type: named(main, "Option", &types.Struct{Fields: []*types.Field{{Name: "v", Type: i32}}}, false, i32)}}, Result: i32}},
		{"a @c struct with a [2][3]i32 field", named(main, "Nested", &types.Struct{Fields: []*types.Field{{Name: "m", Type: &types.Array{Elem: &types.Array{Elem: i32, Len: 3}, Len: 2}}}}, true)},
		{"a @c struct with a [2]Plain field", named(main, "Nested2", &types.Struct{Fields: []*types.Field{{Name: "m", Type: &types.Array{Elem: named(main, "Plain2", &types.Struct{Fields: []*types.Field{{Name: "a", Type: i32}}}, false), Len: 2}}}}, true)},
		{"fn(i32) -> i32, not extern", &types.Signature{Params: []*types.Param{{Name: "x", Type: i32}}, Result: i32}},
	} {
		_, err := (&header{done: map[*types.Named]bool{}}).spell(c.t)
		if (err == nil) != (checker.SpeltInC(c.t) == nil) {
			t.Errorf("%s: the header spells it: %v, the checker passes it: %v", c.name, err == nil, checker.SpeltInC(c.t) == nil)
		}
	}
	for _, name := range []string{"c_char", "c_uchar", "c_short", "c_ushort", "c_int", "c_uint", "c_long", "c_ulong",
		"c_longlong", "c_ulonglong", "c_float", "c_double", "c_size_t", "c_ssize_t", "c_void", "c_time_t", "c_bool", "cstring"} {
		n := types.NewNamed(types.NewTypeName(name, token.Pos{}, ffi), nil)
		n.SetUnderlying(types.Typ[types.I32])
		_, err := (&header{done: map[*types.Named]bool{}}).spell(n)
		if (err == nil) != (checker.SpeltInC(n) == nil) {
			t.Errorf("ffi.%s: the header spells it: %v, the checker passes it: %v", name, err == nil, checker.SpeltInC(n) == nil)
		}
	}
}
