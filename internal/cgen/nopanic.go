package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// What a @nopanic function reaches has no stack check of its own
// (docs/effects.md, "Stacks"): the prologue's check panics, and nothing
// below a @nopanic function may. The checker lists those functions
// (Info.NoPanicCalls), which call no function value, recurse nowhere
// and are not generic, so that the frames below each have a bound,
// computed here from the source as leaf.go bounds a leaf's: twice every
// parameter and local, four times every aggregate an expression makes,
// leafPerNode bytes an expression, leafBase a call. Each such function
// is emitted twice over in both backends:
//
//   - its body, without the check and without a frame registration on
//     the pad stack, since nothing below it unwinds: NAME_np in C,
//     @ll_NAME in IR;
//   - an entry under the usual name, which checks that the bound fits
//     below the stack pointer with the margin under it (DX_STACK_NEED),
//     panicking if not, and calls the body.
//
// A function of the set calls another's body directly, its own bound
// covering the callee's; every other caller, a function value, an
// interface table and a drop go through the entry, which the C
// compiler inlines into its caller: the check moves to the caller.

// noPanicFn reports whether fn is emitted without a stack check, behind
// an entry that checks its bound.
func (g *Gen) noPanicFn(fn *types.Func) bool {
	if fn == nil {
		return false
	}
	_, ok := g.info.NoPanicCalls[fn]
	return ok && plainFunc(fn)
}

// noPanicNeed is the stack a function of the set, and the deepest chain
// of calls under it, may use: its own frame and the most any callee
// needs. Builtins run in the margin below the bound, as they do below
// a checked function.
func (g *Gen) noPanicNeed(fn *types.Func) int {
	if g.npNeeds == nil {
		g.npNeeds = map[*types.Func]int{}
	}
	if n, ok := g.npNeeds[fn]; ok {
		return n
	}
	g.npNeeds[fn] = 0 // no cycle: the checker refused recursion
	deepest := 0
	for _, callee := range g.info.NoPanicCalls[fn] {
		n := 0
		switch {
		case g.noPanicFn(callee):
			n = g.noPanicNeed(callee)
		default:
			if need, ok := g.leafNeed(callee); ok {
				n = need
			} else {
				n = leafBudget // not expected; as much as a leaf may take
			}
		}
		deepest = max(deepest, n)
	}
	need := g.noPanicFrame(fn) + deepest
	g.npNeeds[fn] = need
	return need
}

// noPanicFrame bounds fn's own frame from its source, as leafScan does.
func (g *Gen) noPanicFrame(fn *types.Func) int {
	own := leafBase
	if fn.Sig.Recv != nil {
		own += 2 * boundSize(fn.Sig.Recv.Type)
	}
	for _, p := range fn.Sig.Params {
		own += 2 * boundSize(p.Type)
	}
	if fn.Sig.Result != nil {
		own += 2 * boundSize(fn.Sig.Result)
	}
	walkNodes(fn.Decl.Body, func(n any) {
		switch x := n.(type) {
		case *ast.BindPat:
			if v := g.info.Defs[x]; v != nil {
				own += 2 * boundSize(v.Type)
			}
		case *ast.LetStmt:
			if v := g.info.Defs[x]; v != nil {
				own += 2 * boundSize(v.Type)
			}
		}
		if e, isExpr := n.(ast.Expr); isExpr {
			own += leafPerNode
			switch e.(type) {
			case *ast.CallExpr, *ast.StructLit, *ast.TupleLit, *ast.ArrayLit, *ast.IfExpr, *ast.MatchExpr, *ast.BlockExpr, *ast.IndexExpr:
				if t := g.info.Types[e]; t != nil {
					own += 4 * boundSize(t)
				}
			}
		}
	})
	return own
}

// boundSize bounds the bytes a value of t takes, generously: every
// scalar is 8 bytes (16 for a 128-bit integer), a handle 16, a
// collection's header 32.
func boundSize(t types.Type) int { return boundSize1(t, map[*types.Named]bool{}) }

func boundSize1(t types.Type, seen map[*types.Named]bool) int {
	switch u := t.(type) {
	case *types.Named:
		if seen[u] {
			return 16 // a recursive type reaches itself through a handle
		}
		seen[u] = true
		defer delete(seen, u)
		return boundSize1(u.Underlying(), seen)
	case *types.Basic:
		switch u.Kind {
		case types.String, types.Bytes:
			return 32
		case types.I128, types.U128:
			return 16
		}
		return 8
	case *types.Ptr:
		return 8
	case *types.Array:
		return int(u.Len)*boundSize1(u.Elem, seen) + 8
	case *types.Tuple:
		n := 0
		for _, e := range u.Elems {
			n += boundSize1(e, seen)
		}
		return n
	case *types.Struct:
		n := 0
		for _, f := range u.Fields {
			n += boundSize1(f.Type, seen)
		}
		return n
	case *types.Enum:
		widest := 0
		for _, v := range u.Variants {
			n := 0
			for _, f := range v.Fields {
				n += boundSize1(f.Type, seen)
			}
			widest = max(widest, n)
		}
		return widest + 8
	case *types.Slice, *types.Ref, *types.Weak, *types.Chan, *types.Signature, *types.Interface:
		return 16
	}
	return 32
}

// noPanicBody is the C header of the unchecked body: the entry's, under
// NAME_np, static whatever the entry is.
func noPanicBody(header string, inst *fnInst) string {
	h := strings.Replace(header, " "+inst.name+"(", " "+inst.name+"_np(", 1)
	if inst.external {
		h = "static " + h
	}
	return h
}

// noPanicEntryC writes the C entry of a @nopanic body: the check of its
// bound, then the call.
func (g *Gen) noPanicEntryC(inst *fnInst, header string) string {
	var args []string
	if inst.sig.Recv != nil {
		args = append(args, "self")
	}
	for _, p := range inst.sig.Params {
		args = append(args, "p_"+sanitize(p.Name))
	}
	call := fmt.Sprintf("%s_np(%s)", inst.name, strings.Join(args, ", "))
	switch {
	case isNever(inst.sig.Result):
		call += "; __builtin_unreachable();"
	case g.resultCType(inst.sig) == "void":
		call += ";"
	default:
		call = "return " + call + ";"
	}
	return fmt.Sprintf("%s {\n\tDX_STACK_NEED(%d);\n\t%s\n}\n\n", header, g.noPanicNeed(inst.fn), call)
}

// noPanicDirect reports whether the function being emitted calls inst's
// unchecked body directly: both are of the set, and the callee's body
// is in this unit and this backend.
func (g *Gen) noPanicDirect(inst *fnInst) bool {
	if g.fn == nil || !g.fn.noPanic || inst == nil || len(inst.binds) > 0 || !g.noPanicFn(inst.fn) {
		return false
	}
	if inst.external && inst.fn.Pkg != g.pkg {
		return false
	}
	return !(g.bridge && g.llEligible(inst.fn))
}

// noPanicCall checks, in IR, the bound of a @nopanic body before a
// function that is not one of them calls it directly: DX_STACK_NEED,
// with the mask and the margin of the prologue's check.
func (l *llGen) noPanicCall(fn *types.Func) {
	if l.fn.noPanic || !l.g.noPanicFn(fn) {
		return
	}
	need := l.g.noPanicNeed(fn)
	l.declare("dx_stack_mask", "@dx_stack_mask = external global i64")
	l.declare("dx_stack_remaining", "declare i64 @dx_stack_remaining()")
	l.declare("dx_stack_overflow", "declare void @dx_stack_overflow()")
	probe := l.allocaPlain("i8", 1, "np.probe")
	p, m, a, c := l.tmp(), l.tmp(), l.tmp(), l.tmp()
	slow, over, ok := l.label("np.slow"), l.label("np.over"), l.label("np.ok")
	l.emit("%s = ptrtoint ptr %s to i64", p, probe)
	l.emit("%s = load i64, ptr @dx_stack_mask", m)
	l.emit("%s = and i64 %s, %s", a, p, m)
	l.emit("%s = icmp ult i64 %s, %d", c, a, 65536+need)
	l.emit("br i1 %s, label %%%s, label %%%s", c, slow, ok)
	l.block(slow)
	r, short := l.tmp(), l.tmp()
	l.emit("%s = call i64 @dx_stack_remaining()", r)
	l.emit("%s = icmp ult i64 %s, %d", short, r, need)
	l.emit("br i1 %s, label %%%s, label %%%s", short, over, ok)
	l.block(over)
	l.emit("call void @dx_stack_overflow()")
	l.emit("unreachable")
	l.block(ok)
}
