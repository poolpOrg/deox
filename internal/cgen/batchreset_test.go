package cgen

import (
	"testing"

	"github.com/poolpOrg/deox/internal/types"
)

// TestSnapshotable: the batch copies aside and back only values that
// are their bytes: numbers, bools and runes, and arrays and structs of
// them. A string or bytes is a counted buffer, whose handle copied back
// would point at a buffer a test may have dropped (values' review of
// #2263); the checker refuses either as a package-level let mut today,
// and this does not lean on it. A value that holds a secret is left out
// too, so that no copy of it sits unwiped in the batch's storage (the
// leader's review).
func TestSnapshotable(t *testing.T) {
	basic := func(k types.BasicKind) types.Type { return &types.Basic{Kind: k} }
	for _, tc := range []struct {
		name string
		t    types.Type
		want bool
	}{
		{"i32", basic(types.I32), true},
		{"u64", basic(types.U64), true},
		{"f64", basic(types.F64), true},
		{"bool", basic(types.Bool), true},
		{"rune", basic(types.Rune), true},
		{"string", basic(types.String), false},
		{"bytes", basic(types.Bytes), false},
		{"[4]i32", &types.Array{Elem: basic(types.I32), Len: 4}, true},
		{"[4]bytes", &types.Array{Elem: basic(types.Bytes), Len: 4}, false},
	} {
		if got := snapshotable(tc.t); got != tc.want {
			t.Errorf("snapshotable(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
