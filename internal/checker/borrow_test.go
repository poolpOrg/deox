package checker

import (
	"testing"

	"github.com/poolpOrg/aljunalang/internal/token"
	"github.com/poolpOrg/aljunalang/internal/types"
)

// TestPlaceConflicts pins the prefix rule of SPEC §2.9: two places
// conflict when they share a root and one path is a prefix of the other.
func TestPlaceConflicts(t *testing.T) {
	x := types.NewVar("x", token.Pos{}, nil)
	y := types.NewVar("y", token.Pos{}, nil)
	at := func(v *types.Var, path ...string) borrowPlace { return borrowPlace{root: v, path: path} }
	cases := []struct {
		p, q borrowPlace
		want bool
	}{
		{at(x), at(x), true},
		{at(x, "a"), at(x, "a"), true},
		{at(x, "a"), at(x), true},
		{at(x, "a"), at(x, "a", "b"), true},
		{at(x, "a"), at(x, "b"), false},
		{at(x, "a", "b"), at(x, "a", "c"), false},
		{at(x, "a", "b"), at(x, "b"), false},
		{at(x), at(y), false},
		{at(x, "a"), at(y, "a"), false},
	}
	for _, c := range cases {
		if got := c.p.conflicts(c.q); got != c.want {
			t.Errorf("%s conflicts %s = %v, want %v", c.p, c.q, got, c.want)
		}
		if got := c.q.conflicts(c.p); got != c.want {
			t.Errorf("%s conflicts %s = %v, want %v", c.q, c.p, got, c.want)
		}
	}
}

// TestPlacePathEnds checks that a field selected after the static path
// ended still names the same place, and that extending one place leaves
// the place it came from alone.
func TestPlacePathEnds(t *testing.T) {
	x := types.NewVar("x", token.Pos{}, nil)
	list := borrowPlace{root: x}.field("list")
	elem := list.end().field("name")
	if got := elem.String(); got != "x.list" {
		t.Errorf("a field of an element is %s, want x.list", got)
	}
	a := list.field("a")
	b := list.field("b")
	if a.String() != "x.list.a" || b.String() != "x.list.b" || list.String() != "x.list" {
		t.Errorf("fields share storage: %s %s %s", a, b, list)
	}
	if a.conflicts(b) {
		t.Errorf("%s and %s are siblings and must not conflict", a, b)
	}
}
