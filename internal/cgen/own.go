package cgen

import (
	"sync"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// The ownership decisions a backend takes while it builds values, for
// the test that holds the two backends to the same ones (own_test.go,
// TestOwnershipAgrees): where a value taken where its source stays is
// copied, whether the result of an if, a match, a block, a ? or an or
// is owned, lent or decided at run time, how a match subject and a
// branch's value are held, a tuple that is a view, a for loop's copy of
// its collection. #2013, #2020 and #2021 were each a node one backend
// decided otherwise than the other, on a fact of the checker's.
//
// Also recorded: a call's result that a bound promised owned and the
// method lends (#608 step 11, 2b-ii), copied where the call is
// (result-lies); and how a closure's environment holds each capture,
// copied, by its bits or by reference (capture NAME). The LLVM
// backend's result-lies copy (callResult) is reached by no program in
// the tree: a call through a bound is made in a generic instance,
// which an LLVM build compiles through a C bridge, where the C
// backend's copy is the one taken and recorded.
//
// Not recorded, and why:
//   - an explicit .copy(), which the program writes, so both backends
//     copy where the source says;
//   - a package-level literal copied by value, which has no owner to
//     free it;
//   - letInPlace's binding in place, for trivial types only, so nothing
//     is dropped;
//   - the C backend's interface entries, which copy a lying method's
//     result (body.go, the wrapper of a vtable), and which an LLVM
//     build shares, being C.
//
// Nothing is recorded unless a test asks for it, for the one checked
// program it generates (recordOwnership); the generated code is the
// same either way.

// ownEvent is one decision: at node, for one of its parts (what), how.
type ownEvent struct {
	node ast.Node
	what string
	how  string
	// typ is the value's type in the instance generated.
	typ string
	// file is the file of the function being generated, for a report.
	file string
}

type ownRecorder struct {
	mu     sync.Mutex
	events []ownEvent
}

// ownRecorders maps a checked program to the recorder a test gave it.
var ownRecorders sync.Map // *checker.Info -> *ownRecorder

// recordOwnership has every generator made for info record its
// ownership decisions into the returned recorder, until stop is called.
func recordOwnership(info *checker.Info) (rec *ownRecorder, stop func()) {
	rec = &ownRecorder{}
	ownRecorders.Store(info, rec)
	return rec, func() { ownRecorders.Delete(info) }
}

// ownRecorderFor is the recorder of info, nil when no test asked.
func ownRecorderFor(info *checker.Info) *ownRecorder {
	if r, ok := ownRecorders.Load(info); ok {
		return r.(*ownRecorder)
	}
	return nil
}

// noteOwn records a decision of the C generator, when one is recorded.
func (g *Gen) noteOwn(n ast.Node, what, how string, t types.Type) {
	if g.own == nil {
		return
	}
	var inst *fnInst
	if g.fn != nil {
		inst = g.fn.inst
	}
	g.noteOwnIn(inst, n, what, how, t)
}

// noteOwn records a decision of the LLVM generator.
func (l *llGen) noteOwn(n ast.Node, what, how string, t types.Type) {
	if l.g.own == nil {
		return
	}
	var inst *fnInst
	if l.fn != nil {
		inst = l.fn.inst
	}
	l.g.noteOwnIn(inst, n, what, how, t)
}

func (g *Gen) noteOwnIn(inst *fnInst, n ast.Node, what, how string, t types.Type) {
	if n == nil {
		return
	}
	ts, file := "", ""
	if t != nil {
		ts = t.String()
	}
	if inst != nil && inst.fn != nil {
		file = g.info.FuncFiles[inst.fn]
	}
	g.own.mu.Lock()
	g.own.events = append(g.own.events, ownEvent{node: n, what: what, how: how, typ: ts, file: file})
	g.own.mu.Unlock()
}

// ownedOrLent names a decision.
func ownedOrLent(owned bool) string {
	if owned {
		return "owned"
	}
	return "lent"
}

// noteResult records how the result of an if, a match or a block is
// held, as the C backend's borrowedResult does.
func (l *llGen) noteResult(x ast.Expr, rt types.Type) {
	if isTrivial(rt) {
		return
	}
	how := "owned"
	if l.g.info.Borrowed[x] {
		how = "flag"
	}
	l.noteOwn(x, "result", how, rt)
}
