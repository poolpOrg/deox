package cgen

import (
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// TestFaceKeptCycle: faceKept over a mutual recursion, which the
// @nopanic set refuses today and so is built here by hand (#2485,
// rename's and the leader's review). pa passes its parameter to pb and
// to other, a function out of the set, so it is not kept; pb only
// passes it back to pa. Asked of pa first, pb is walked while pa is
// under way, its answer taken from pa's provisional "kept": that must
// not be cached, or pb, asked next, answers kept, and a face passed to
// pb reaches other through pa.
func TestFaceKeptCycle(t *testing.T) {
	src := []byte(`fn other(f: fn(int) -> int) -> int => f(2)

fn pa(f: fn(int) -> int, n: int) -> int {
    if n <= 0 { return f(0) }
    return int.wrapping_add(pb(f, int.wrapping_sub(n, 1)), other(f))
}

fn pb(f: fn(int) -> int, n: int) -> int {
    if n <= 0 { return f(1) }
    return pa(f, int.wrapping_sub(n, 1))
}

fn one(x: int) -> int => x

fn main() { println(f"{pb(one, 3)}") }
`)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "cycle.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	fns := map[string]*types.Func{}
	for _, o := range info.Uses {
		if f, ok := o.(*types.Func); ok && f.Decl != nil {
			fns[f.Name()] = f
		}
	}
	pa, pb := fns["pa"], fns["pb"]
	if pa == nil || pb == nil || fns["other"] == nil {
		t.Fatalf("functions not found: %v", fns)
	}
	// The cycle in the set, as no checked program has it.
	info.NoPanicCalls[pa] = []*types.Func{pb}
	info.NoPanicCalls[pb] = []*types.Func{pa}
	g := newGen(info)
	if g.faceKept(pa, 0) {
		t.Errorf("pa passes f to other, out of the set: kept")
	}
	if g.faceKept(pb, 0) {
		t.Errorf("pb passes f to pa, which does not keep it: kept, from pa's provisional answer cached during pa's walk")
	}
	// Asked in the other order, on a fresh generator: the same answers.
	g = newGen(info)
	if g.faceKept(pb, 0) || g.faceKept(pa, 0) {
		t.Errorf("asked pb first: one of them kept")
	}
}
