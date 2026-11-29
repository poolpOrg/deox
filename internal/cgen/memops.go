package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// The volatile and atomic packages are open-coded at each call, in
// both backends: a volatile access is one load or store through a
// volatile pointer, and an atomic's order, which the checker has made
// a variant written at the call, is the instruction's. A call of a C
// instance would hide the access from nothing, but it would take the
// order as a value, and C and LLVM both want it constant.

// cOrders are C11's memory orders by the variant's name.
var cOrders = map[string]string{
	"Relaxed": "__ATOMIC_RELAXED",
	"Acquire": "__ATOMIC_ACQUIRE",
	"Release": "__ATOMIC_RELEASE",
	"AcqRel":  "__ATOMIC_ACQ_REL",
	"SeqCst":  "__ATOMIC_SEQ_CST",
}

// failOrder is the order of a compare_swap that fails, which only
// reads: C11 and LLVM both refuse one that releases.
func failOrder(o string) string {
	switch o {
	case "Release":
		return "Relaxed"
	case "AcqRel":
		return "Acquire"
	}
	return o
}

// memElem is the pointee of a memory operation's first parameter.
func memElem(sig *types.Signature) types.Type {
	if len(sig.Params) == 0 {
		return nil
	}
	if p, ok := sig.Params[0].Type.(*types.Ptr); ok {
		return p.Elem
	}
	return nil
}

func (g *Gen) genMemOp(op string, ci *checker.CallInfo) string {
	sig := types.Subst(ci.Sig, g.currentBinds()).(*types.Signature)
	order := ""
	args := g.inOrder(ci.Args[:len(sig.Params)], func(i int) string {
		p := sig.Params[i]
		if p.Name == "order" {
			order = g.info.MemOrder(ci.Args[i])
			return ""
		}
		return g.lend(g.genExpr(ci.Args[i], false), g.typeOf(ci.Args[i]), p.Type)
	})
	co := cOrders[order]
	var ct string
	if el := memElem(sig); el != nil {
		ct = g.cType(el)
	}
	if strings.HasPrefix(op, "atomic.") && op != "atomic.fence" {
		// Another task may run here under the simulator (deox.h).
		g.w("DX_SIM_YIELD_POINT();")
	}
	switch op {
	case "volatile.read":
		return fmt.Sprintf("(*(const volatile %s *)(%s))", ct, args[0])
	case "volatile.write":
		g.w("*(volatile %s *)(%s) = %s;", ct, args[0], args[1])
		return ""
	case "atomic.load":
		return fmt.Sprintf("__atomic_load_n((const %s *)(%s), %s)", ct, args[0], co)
	case "atomic.store":
		g.w("__atomic_store_n((%s *)(%s), %s, %s);", ct, args[0], args[1], co)
		return ""
	case "atomic.swap":
		return fmt.Sprintf("__atomic_exchange_n((%s *)(%s), %s, %s)", ct, args[0], args[1], co)
	case "atomic.fetch_add":
		return fmt.Sprintf("__atomic_fetch_add((%s *)(%s), %s, %s)", ct, args[0], args[1], co)
	case "atomic.compare_swap":
		// The expected value is C's to overwrite with what it found.
		e := g.tmp("cas")
		g.w("%s %s = %s;", ct, e, args[1])
		return fmt.Sprintf("__atomic_compare_exchange_n((%s *)(%s), &%s, %s, 0, %s, %s)", ct, args[0], e, args[2], co, cOrders[failOrder(order)])
	case "atomic.fence":
		g.w("__atomic_thread_fence(%s);", co)
		return ""
	}
	g.errorf("internal: no code for %s", op)
	return "0"
}

// genMemOpCall is the call site's hook: the code of a volatile or
// atomic operation, and whether x was one.
func (g *Gen) genMemOpCall(x *ast.CallExpr, ci *checker.CallInfo) (string, bool) {
	if ci.Kind != checker.CallFunc {
		return "", false
	}
	op := checker.MemOp(ci.Fn)
	if op == "" {
		return "", false
	}
	return g.genMemOp(op, ci), true
}

// llOrders are LLVM's names of the memory orders.
var llOrders = map[string]string{
	"Relaxed": "monotonic",
	"Acquire": "acquire",
	"Release": "release",
	"AcqRel":  "acq_rel",
	"SeqCst":  "seq_cst",
}

// memOp is the IR of a volatile or atomic operation, as the C
// backend's: volatile loads and stores, atomic ones and atomicrmw,
// cmpxchg and fence, each with the order written at the call.
func (l *llGen) memOp(op string, ci *checker.CallInfo) llVal {
	sig := types.Subst(ci.Sig, l.g.currentBinds()).(*types.Signature)
	order := ""
	vals := make([]string, len(sig.Params))
	for _, i := range writtenOrder(ci.Args[:len(sig.Params)]) {
		p := sig.Params[i]
		if p.Name == "order" {
			order = l.g.info.MemOrder(ci.Args[i])
			continue
		}
		vals[i] = l.coerce(l.expr(ci.Args[i], p.Type), p.Type).v
	}
	lo := llOrders[order]
	var ty string
	var align int64
	el := memElem(sig)
	if el != nil {
		ty = l.mem(el)
		_, align = l.scalarLayout(el)
	}
	unit := llVal{t: types.Unit, v: "undef"}
	r := l.tmp()
	switch op {
	case "volatile.read":
		l.emit("%s = load volatile %s, ptr %s, align %d", r, ty, vals[0], align)
		return llVal{t: el, v: r}
	case "volatile.write":
		l.emit("store volatile %s %s, ptr %s, align %d", ty, vals[1], vals[0], align)
		return unit
	case "atomic.load":
		l.emit("%s = load atomic %s, ptr %s %s, align %d", r, ty, vals[0], lo, align)
		return llVal{t: el, v: r}
	case "atomic.store":
		l.emit("store atomic %s %s, ptr %s %s, align %d", ty, vals[1], vals[0], lo, align)
		return unit
	case "atomic.swap":
		l.emit("%s = atomicrmw xchg ptr %s, %s %s %s, align %d", r, vals[0], ty, vals[1], lo, align)
		return llVal{t: el, v: r}
	case "atomic.fetch_add":
		l.emit("%s = atomicrmw add ptr %s, %s %s %s, align %d", r, vals[0], ty, vals[1], lo, align)
		return llVal{t: el, v: r}
	case "atomic.compare_swap":
		l.emit("%s = cmpxchg ptr %s, %s %s, %s %s %s %s, align %d", r, vals[0], ty, vals[1], ty, vals[2], lo, llOrders[failOrder(order)], align)
		ok := l.tmp()
		l.emit("%s = extractvalue { %s, i1 } %s, 1", ok, ty, r)
		return llVal{t: types.Typ[types.Bool], v: ok}
	case "atomic.fence":
		l.emit("fence %s", lo)
		return unit
	}
	l.errorf("internal: no IR for %s", op)
	return llVal{t: types.Typ[types.Invalid], v: "undef"}
}
