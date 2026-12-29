package types

import "testing"

// TestUnifyBoundToItself: a type parameter bound to itself, directly or
// through another parameter, is no step closer to a type, so Unify
// compares it as it stands instead of chasing the bind again (#2172).
// Each of these overflowed the Go stack.
func TestUnifyBoundToItself(t *testing.T) {
	T := &TypeParam{Name: "T"}
	U := &TypeParam{Name: "U"}
	V := &TypeParam{Name: "V"}
	pair := func(e Type) Type { return &Tuple{Elems: []Type{e, Typ[Int]}} }
	for _, c := range []struct {
		name    string
		binds   map[*TypeParam]Type
		pattern Type
		actual  Type
		want    bool
	}{
		{"T is T, against int", map[*TypeParam]Type{T: T}, T, Typ[Int], false},
		{"T is T, against T", map[*TypeParam]Type{T: T}, T, T, true},
		{"U is T, T is T, against int", map[*TypeParam]Type{U: T, T: T}, U, Typ[Int], false},
		{"T is U, U is T, against int", map[*TypeParam]Type{T: U, U: T}, T, Typ[Int], false},
		{"T is U, U is V, V is T, against bool", map[*TypeParam]Type{T: U, U: V, V: T}, T, Typ[Bool], false},
		{"T is T, through a tuple", map[*TypeParam]Type{T: T}, pair(T), pair(Typ[Int]), false},
		{"T is T, through a tuple, against itself", map[*TypeParam]Type{T: T}, pair(T), pair(T), true},
		{"U is int through T", map[*TypeParam]Type{U: T, T: Typ[Int]}, U, Typ[Int], true},
	} {
		if got := Unify(c.pattern, c.actual, c.binds); got != c.want {
			t.Errorf("%s: Unify = %v, want %v", c.name, got, c.want)
		}
	}
}
