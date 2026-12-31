package cgen

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/types"
)

// What a @nopanic function reaches has no stack check of its own
// (docs/effects.md, "Stacks"): the prologue's check panics, and nothing
// below a @nopanic function may. The checker lists those functions
// (Info.NoPanicCalls), which call no function value, recurse nowhere
// but into themselves under @bound(n), n frames, and are not generic,
// so that the frames below each have a bound, computed here from the
// source as leaf.go bounds a leaf's: twice every parameter and local,
// four times every aggregate an expression makes, leafPerNode bytes an
// expression, leafBase a call. Each such function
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
// an entry that checks its bound: a function with a body that a
// @nopanic function reaches, generic or not.
func (g *Gen) noPanicFn(fn *types.Func) bool {
	if fn == nil || fn.Pkg == nil || fn.Builtin || fn.Extern != "" || fn.Decl == nil || fn.Decl.Body == nil {
		return false
	}
	_, ok := g.info.NoPanicCalls[fn]
	return ok
}

// noPanicNeed is the stack an instance of the set, and the deepest chain
// of calls under it, may use: its own frame and the most any callee
// needs, with the instance's type arguments in place of its type
// parameters. Builtins run in the margin below the bound, as they do
// below a checked function.
func (g *Gen) noPanicNeed(fn *types.Func, binds map[*types.TypeParam]types.Type) int {
	if g.npNeeds == nil {
		g.npNeeds = map[string]int{}
	}
	key := g.instKey(fn, binds)
	if n, ok := g.npNeeds[key]; ok {
		return n
	}
	g.npNeeds[key] = 0 // no cycle but a call of itself, counted below
	// The type arguments of each call of a generic function, as this
	// instance makes it.
	callBinds := map[*types.Func]map[*types.TypeParam]types.Type{}
	walkNodes(fn.Decl.Body, func(n any) {
		if x, ok := n.(*ast.CallExpr); ok {
			if ci := g.info.Calls[x]; ci != nil && ci.Fn != nil && len(ci.Binds) > 0 {
				sub := map[*types.TypeParam]types.Type{}
				for tp, t := range ci.Binds {
					sub[tp] = types.Subst(t, binds)
				}
				callBinds[ci.Fn] = sub
			}
		}
	})
	deepest, depth := 0, 1
	for _, callee := range g.info.NoPanicCalls[fn] {
		if callee == fn {
			// It calls itself under @bound(n): n of its frames, the
			// deepest chain under the innermost.
			if n, ok := checker.Bound(g.info, fn.Decl.Attrs); ok {
				depth = int(min(n, 1<<20))
			}
			continue
		}
		n := 0
		switch {
		case g.noPanicFn(callee):
			n = g.noPanicNeed(callee, callBinds[callee])
		default:
			if need, ok := g.leafNeed(callee); ok {
				n = need
			} else {
				n = g.leafLimit() // not expected; as much as a leaf may take
			}
		}
		deepest = max(deepest, n)
	}
	need := depth*g.noPanicFrame(fn, binds) + deepest
	g.npNeeds[key] = need
	return need
}

// noPanicFrame bounds an instance's own frame from its source, as
// leafScan does.
func (g *Gen) noPanicFrame(fn *types.Func, binds map[*types.TypeParam]types.Type) int {
	size := func(t types.Type) int { return boundSize(types.Subst(t, binds)) }
	own := leafBase
	if fn.Sig.Recv != nil {
		own += 2 * size(fn.Sig.Recv.Type)
	}
	for _, p := range fn.Sig.Params {
		own += 2 * size(p.Type)
	}
	if fn.Sig.Result != nil {
		own += 2 * size(fn.Sig.Result)
	}
	walkNodes(fn.Decl.Body, func(n any) {
		switch x := n.(type) {
		case *ast.BindPat:
			if v := g.info.Defs[x]; v != nil {
				own += 2 * size(v.Type)
			}
		case *ast.LetStmt:
			if v := g.info.Defs[x]; v != nil {
				own += 2 * size(v.Type)
			}
		}
		if e, isExpr := n.(ast.Expr); isExpr {
			own += leafPerNode
			switch e.(type) {
			case *ast.CallExpr, *ast.StructLit, *ast.TupleLit, *ast.ArrayLit, *ast.CollectionLit, *ast.IfExpr, *ast.MatchExpr, *ast.BlockExpr, *ast.IndexExpr:
				if t := g.info.Types[e]; t != nil {
					own += 4 * size(t)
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
	case *types.Slice, *types.Ref, *types.Chan, *types.Signature, *types.Interface:
		return 16
	case *types.TypeParam:
		// Not bound where the instance is not known: a drop of a
		// generic type, reached without its type arguments.
		return 4096
	}
	return 32
}

// noPanicRecursive reports whether fn, of the set, calls itself, which
// it does only under @bound(n).
func (g *Gen) noPanicRecursive(fn *types.Func) bool {
	for _, callee := range g.info.NoPanicCalls[fn] {
		if callee == fn {
			return true
		}
	}
	return false
}

// A recursive body's bound counts n of its own frames and the deepest
// callee's need once (noPanicNeed): a callee inlined into it would be
// paid at each of the n levels. gcc at -O2 and LLVM inlined a callee
// with a 16 KB frame, @inline or not, into a body under @bound(100),
// whose frames took 1.6 MB under a checked bound of 219 KB, and the
// program ran into the guard page (#2418). Its calls of other bodies
// of the set are never inlined: in C they call NAME_ni, an entry
// without a check that is noinline, around the body; in IR the call is
// noinline. Builtins, the set's other callees, are not held so.

// noPanicDepth is how many of fn's own frames its bound counts: n
// under @bound(n) when it calls itself, else one.
func (g *Gen) noPanicDepth(fn *types.Func) int {
	if !g.noPanicRecursive(fn) {
		return 1
	}
	if n, ok := checker.Bound(g.info, fn.Decl.Attrs); ok {
		return int(min(n, 1<<20))
	}
	return 1
}

// noPanicMark is what a body of the set says of its bound in its text,
// for framesplit.MeasuredNeeds: the need its entry checks, and how many
// of its own frames that counts. C writes it as a comment, IR after a
// ";", the text after the marker the same.
func noPanicMark(need, depth int) string {
	return fmt.Sprintf("/* %s need=%d depth=%d */", framesplit.NeedMark, need, depth)
}

// noPanicApart reports whether a recursive body of the set other than
// fn calls fn: fn's body has an NAME_ni beside it in C.
func (g *Gen) noPanicApart(fn *types.Func) bool {
	for caller, callees := range g.info.NoPanicCalls {
		if caller == fn || !g.noPanicRecursive(caller) {
			continue
		}
		for _, callee := range callees {
			if callee == fn {
				return true
			}
		}
	}
	return false
}

// noPanicOutOfLine reports whether the function being emitted calls the
// body of fn, of the set, out of line: it is recursive and fn is not
// itself.
func (g *Gen) noPanicOutOfLine(fn *types.Func) bool {
	return g.fn != nil && g.fn.inst != nil && g.fn.inst.fn != fn && g.noPanicRecursive(g.fn.inst.fn)
}

// noPanicDirect reports whether the function being emitted calls inst's
// unchecked body directly: both are of the set, and the callee's body
// is in this unit and this backend.
func (g *Gen) noPanicDirect(inst *fnInst) bool {
	if g.effects || g.fn == nil || !g.fn.noPanic || inst == nil || !g.noPanicFn(inst.fn) {
		return false
	}
	if inst.external && inst.fn.Pkg != g.pkg {
		return false
	}
	return !(g.bridge && g.llEligible(inst.fn))
}

// noPanicCall checks, in IR, the bound of a @nopanic body before a
// function that is not one of them calls it directly: DX_STACK_NEED,
// with the mask and the margin of the prologue's check. It returns what
// the call is written with: noinline when the bound is more than a
// leaf's, since the body inlined into its caller would take its frame
// in the caller's prologue, before either check, and step over the
// stack's end before it could panic. A smaller one runs in the margin,
// as a leaf does, inlined or not. A recursive body of the set calls the
// others noinline, and with no check.
func (l *llGen) noPanicCall(fn *types.Func) string {
	if !l.g.noPanicFn(fn) {
		return ""
	}
	if l.fn.noPanic {
		if l.fn.inst != nil && l.fn.inst.fn != fn && l.g.noPanicRecursive(l.fn.inst.fn) {
			return " noinline"
		}
		return ""
	}
	need := l.g.noPanicNeed(fn, nil)
	if l.g.info.Target.FreeRuntime() {
		// deox_free.h's DX_STACK_NEED: the limit the host set, with the
		// margin and the need above it.
		ip := l.intptr()
		l.declare("dx_stack_overflow", "declare void @dx_stack_overflow()")
		probe := l.allocaPlain("i8", 1, "np.probe")
		p, b, c := l.tmp(), l.tmp(), l.tmp()
		over, ok := l.label("np.over"), l.label("np.ok")
		l.emit("%s = ptrtoint ptr %s to %s", p, probe, ip)
		floor := l.freeStackFloor(l.emit)
		l.emit("%s = add %s %s, %d", b, ip, floor, need)
		l.emit("%s = icmp ult %s %s, %s", c, ip, p, b)
		l.emit("br i1 %s, label %%%s, label %%%s", c, over, ok)
		l.block(over)
		l.emit("call void @dx_stack_overflow()")
		l.emit("unreachable")
		l.block(ok)
		if need > l.g.leafLimit() {
			return " noinline"
		}
		return ""
	}
	ip := l.intptr()
	l.declare("dx_stack_mask", "@dx_stack_mask = external hidden global "+ip)
	l.declare("dx_stack_remaining", "declare i64 @dx_stack_remaining()")
	l.declare("dx_stack_overflow", "declare void @dx_stack_overflow()")
	probe := l.allocaPlain("i8", 1, "np.probe")
	p, m, a, c := l.tmp(), l.tmp(), l.tmp(), l.tmp()
	slow, over, ok := l.label("np.slow"), l.label("np.over"), l.label("np.ok")
	l.emit("%s = ptrtoint ptr %s to %s", p, probe, ip)
	l.emit("%s = load %s, ptr @dx_stack_mask", m, ip)
	l.emit("%s = and %s %s, %s", a, ip, p, m)
	l.emit("%s = icmp ult %s %s, %d", c, ip, a, 65536+need)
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
	if need > l.g.leafLimit() {
		return " noinline"
	}
	return ""
}

// StackBound is the stack an exported @nopanic function and every call
// under it may use: what its caller, C as an interrupt calls it, must
// leave below its frame, since nothing on the way checks.
type StackBound struct {
	Symbol string // the C symbol, @export's
	Bytes  int
}

// StackBounds lists the bounds of the program's exported @nopanic
// functions (docs/effects.md, "Stacks"), by symbol.
func StackBounds(info *checker.Info) []StackBound {
	g := newGen(info)
	var out []StackBound
	for _, fn := range info.Funcs {
		if !g.noPanicFn(fn) || len(fn.Sig.TypeParams) > 0 || (fn.Recv != nil && len(fn.Recv.TypeParams) > 0) {
			continue
		}
		for _, a := range fn.Decl.Attrs {
			if a.Name == "export" && len(a.Args) == 1 {
				if lit, ok := a.Args[0].(*ast.BasicLit); ok {
					sym := lit.Lit // the string's contents
					if u, err := strconv.Unquote(sym); err == nil {
						sym = u
					}
					out = append(out, StackBound{sym, g.noPanicNeed(fn, nil)})
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Symbol < out[j].Symbol })
	return out
}
