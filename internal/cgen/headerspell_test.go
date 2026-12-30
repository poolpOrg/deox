package cgen

import (
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// TestHeaderSpellAgrees holds the library header's spelling and the
// checker's rule for an export's types together (#2391): every basic
// kind and every name of ffi's that the header spells, the checker
// passes, and every one it does not, the checker refuses. A kind added
// to one table and not the other fails here, before a build refuses
// what the check passed.
func TestHeaderSpellAgrees(t *testing.T) {
	for k, b := range types.Typ {
		_, err := (&header{done: map[*types.Named]bool{}}).spell(b)
		if (err == nil) != (checker.SpeltInC(b) == nil) {
			t.Errorf("%s (kind %d): the header spells it: %v, the checker passes it: %v", b, k, err == nil, checker.SpeltInC(b) == nil)
		}
	}
	ffi := &types.Package{Path: "ffi", Name: "ffi"}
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
