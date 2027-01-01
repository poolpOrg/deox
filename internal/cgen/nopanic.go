package cgen

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// What a @nopanic function reaches has no stack check of its own
// (docs/effects.md, "Stacks"): the prologue's check panics, and nothing
// below a @nopanic function may. The checker lists those functions
// (Info.NoPanicCalls), which call no function value but a face (below)
// or one whose entry checks its own stack, recurse nowhere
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
	// A call that passes a function value to call: the callee's bound
	// and what the values need, since they run inside its chain.
	var passing []*checker.CallInfo
	walkNodes(fn.Decl.Body, func(n any) {
		if x, ok := n.(*ast.CallExpr); ok {
			ci := g.info.Calls[x]
			if ci != nil && ci.Fn != nil && len(ci.Binds) > 0 {
				sub := map[*types.TypeParam]types.Type{}
				for tp, t := range ci.Binds {
					sub[tp] = types.Subst(t, binds)
				}
				callBinds[ci.Fn] = sub
			}
			if ci != nil && (ci.Fn != nil && g.noPanicFn(ci.Fn) || ci.Kind == checker.CallValue) {
				passing = append(passing, ci)
			}
		}
	})
	deepest, depth, level := 0, 1, 0
	for _, ci := range passing {
		if ci.Fn == fn {
			continue // what it passes itself is in its callees
		}
		args, self := g.argsNeed(ci, binds, fn)
		callee := 0
		if ci.Fn != nil {
			callee = g.noPanicNeed(ci.Fn, callBinds[ci.Fn])
		}
		if self {
			// It passes itself, under @bound(n): the callee's chain is
			// on every level of the recursion.
			level = max(level, callee+args+2*leafBase)
		} else if args > 0 {
			deepest = max(deepest, callee+args)
		}
	}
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
	// A function or a closure the body names as a value, other than
	// one a call above counts: framesplit.MeasuredNeeds counts its tree
	// on top of the deepest callee's, its checked thunk's (dxfr_) or its
	// face's alike, and so does the bound.
	deepest += g.valuesNeed(fn.Decl.Body, binds, g.passedArgs(passing))
	need := depth*(g.noPanicFrame(fn, binds)+level) + deepest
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

// Function values in the tree (#2418). A @nopanic body that passes a
// function of the set to a parameter of a callee of the set, a borrowed
// plain fn or a type parameter bound by fn, passes it as a face: a
// thunk that calls the function's unchecked body (NAME_np), not the
// checked thunk (plainThunk) every other fn value is, whose entry's
// check can panic. The caller's bound counts it at the call, on top of
// the callee's (noPanicNeed): the face runs inside the callee's chain.
// A face is passed only where the callee does nothing with the
// parameter but call it, or pass it on to a callee that keeps the same
// rule, in its own body (faceable): it reaches no builtin, no closure
// and no C function, so the runtime's C never calls one (rename's
// review of #2478), and it runs only inside the bound that counted it.
// What a call passes is counted whether it is a face or not (argsNeed):
// the checked value's entry then checks a stack the bound already
// holds, and its check cannot fail.

// faceLit says whether lit, a closure written as the argument of a
// call in a @nopanic body, is a face itself: its code is its body
// without the check, which the call's bound counts (closureNeed).
func (g *Gen) faceLit(lit *ast.FuncLit) bool {
	g.faceFor(nil)
	_, ok := g.faceLits[lit]
	return ok
}

// litDirect says whether every call in lit's body is one whose callee
// the closure's bound can count: a function of the set, called
// directly, or a builtin, which runs in the margin. A call through a
// value, an interface or a bound, a C function's and a function's out
// of the set keep the closure checked.
func (g *Gen) litDirect(writer *types.Func, lit *ast.FuncLit) bool {
	ok := true
	walkNodes(lit, func(n any) {
		switch x := n.(type) {
		case *ast.FuncLit:
			if x != lit {
				ok = false // a closure in it: its own value
			}
		case *ast.CallExpr:
			ci := g.info.Calls[x]
			switch {
			case ci == nil || ci.Kind == checker.CallValue || ci.Kind == checker.CallDefault || ci.Dynamic || ci.Static != nil:
				ok = false
			case ci.Fn == nil || ci.Fn.Builtin:
				// An operation written inline, or a builtin's call.
			case !g.noPanicFn(ci.Fn) || !g.directIn(writer, ci.Fn):
				ok = false
			}
		}
	})
	return ok
}

// closureNeed bounds the stack a face closure, lit, takes: its own
// frame, as noPanicFrame bounds a function's, and the most a callee
// needs, with the type arguments of binds.
func (g *Gen) closureNeed(lit *ast.FuncLit, binds map[*types.TypeParam]types.Type) int {
	size := func(t types.Type) int { return boundSize(types.Subst(t, binds)) }
	own := leafBase
	if ci := g.info.Closures[lit]; ci != nil && ci.Sig != nil {
		for _, p := range ci.Sig.Params {
			own += 2 * size(p.Type)
		}
		if ci.Sig.Result != nil {
			own += 2 * size(ci.Sig.Result)
		}
	}
	deepest := 0
	var passing []*checker.CallInfo
	walkNodes(lit, func(n any) {
		switch x := n.(type) {
		case *ast.BindPat:
			if v := g.info.Defs[x]; v != nil {
				own += 2 * size(v.Type)
			}
		case *ast.LetStmt:
			if v := g.info.Defs[x]; v != nil {
				own += 2 * size(v.Type)
			}
		case *ast.CallExpr:
			if ci := g.info.Calls[x]; ci != nil && ci.Fn != nil && g.noPanicFn(ci.Fn) {
				sub := map[*types.TypeParam]types.Type{}
				for tp, t := range ci.Binds {
					sub[tp] = types.Subst(t, binds)
				}
				args, _ := g.argsNeed(ci, binds, nil)
				deepest = max(deepest, g.noPanicNeed(ci.Fn, sub)+args)
				passing = append(passing, ci)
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
	// What it names as a value, as noPanicNeed counts it: framesplit
	// holds a face closure's code to this need (its mark).
	return own + deepest + g.valuesNeed(lit, binds, g.passedArgs(passing))
}

// faceKey is a callee's parameter, by index.
type faceKey struct {
	fn *types.Func
	i  int
}

// faceFor is the function passed as a face at a, an argument written in
// a @nopanic body, or nil.
func (g *Gen) faceFor(a ast.Expr) *types.Func {
	if g.effects {
		return nil // every function is entered through its entry
	}
	if g.faces == nil {
		g.faces = map[ast.Expr]*types.Func{}
		g.faceLits = map[*ast.FuncLit]*types.Func{}
		for fn := range g.info.NoPanicCalls {
			if fn.Decl != nil && fn.Decl.Body != nil {
				g.markFaces(fn)
			}
		}
	}
	return g.faces[unparen(a)]
}

// markFaces records the faces fn's body passes.
func (g *Gen) markFaces(fn *types.Func) {
	walkNodes(fn.Decl.Body, func(n any) {
		x, ok := n.(*ast.CallExpr)
		if !ok {
			return
		}
		ci := g.info.Calls[x]
		if ci == nil || ci.Fn == nil || ci.Fn.Sig == nil || !g.noPanicFn(ci.Fn) || !g.directIn(fn, ci.Fn) {
			return
		}
		for i, prm := range ci.Fn.Sig.Params {
			if i >= len(ci.Args) || ci.Args[i] == nil || !faceParam(prm.Type, prm.Mode) {
				continue
			}
			if !g.faceKept(ci.Fn, i) {
				continue
			}
			if f := g.faceable(ci.Args[i]); f != nil {
				g.faces[unparen(ci.Args[i])] = f
			} else if lit, ok := unparen(ci.Args[i]).(*ast.FuncLit); ok && g.litDirect(fn, lit) {
				g.faceLits[lit] = fn
			}
		}
	})
}

// faceParam says whether a parameter of type t, passed as mode, takes a
// face: a borrowed plain fn, or a value of a type parameter (one bound
// by fn, since a function is passed for it).
func faceParam(t types.Type, mode ast.Mode) bool {
	if _, ok := t.(*types.TypeParam); ok {
		return true
	}
	s, ok := types.Underlying(t).(*types.Signature)
	return ok && s.Extern == "" && mode == ast.Borrow
}

// faceable is the function a names when it can be passed as a face: a
// plain function of the set, in this unit, whose entry and thunk are
// the plain ones (no secret to scrub or pass by address).
func (g *Gen) faceable(a ast.Expr) *types.Func {
	id, ok := unparen(a).(*ast.Ident)
	if !ok {
		return nil
	}
	f, ok := g.info.Uses[id].(*types.Func)
	if !ok || f.Extern != "" || f.Builtin || len(f.Sig.TypeParams) > 0 || !g.noPanicFn(f) {
		return nil
	}
	if f.Pkg != g.pkg && g.isExternal(f) {
		return nil
	}
	if f.Sig.Recv != nil {
		return nil // a method value is not passed by name
	}
	inst := g.instance(f, nil)
	if g.anyByPtr(inst) || g.resultByPtr(inst) || g.scrubs(inst) || g.fxMask(f) != 0 || g.fxBounded(f) {
		return nil
	}
	return f
}

// directIn says whether caller's body calls callee's unchecked body,
// as noPanicDirect decides it where the caller is emitted: in the same
// backend, and in this unit. In the LLVM backend an IR body calls an
// IR body directly, and a C body (a generic instance's) a C body; IR
// calls C through a bridge, which enters the callee checked.
func (g *Gen) directIn(caller, callee *types.Func) bool {
	if callee.Pkg != g.pkg && g.isExternal(callee) {
		return false
	}
	if g.bridge {
		return g.llEligible(caller) == g.llEligible(callee)
	}
	return true
}

// faceKept says whether fn's body does nothing with its parameter i but
// call it, or pass it to a parameter of a callee of the set that keeps
// the same rule, called directly. A use in a closure, a binding, a
// field, a builtin's argument or C's is not kept.
func (g *Gen) faceKept(fn *types.Func, i int) bool {
	if fn.Decl == nil || fn.Decl.Body == nil || i >= len(fn.Decl.Params) {
		return false
	}
	k := faceKey{fn, i}
	if ok, done := g.faceOK[k]; done {
		return ok
	}
	if g.faceOK == nil {
		g.faceOK = map[faceKey]bool{}
		g.faceBusy = map[faceKey]bool{}
	}
	if g.faceBusy[k] {
		// A recursion passes it on to itself: kept, if the rest of its
		// body keeps it, which the walk under way decides. Noted, so
		// that an answer resting on another key's walk is not cached
		// (rename's review: a mutual recursion would leave a stale
		// true behind a false, were the set to allow one).
		g.faceLean[k] = true
		return true
	}
	g.faceBusy[k] = true
	outer := g.faceLean
	g.faceLean = map[faceKey]bool{}
	defer func() {
		delete(g.faceBusy, k)
		delete(g.faceLean, k) // its own recursion: decided here
		if outer != nil {
			for o := range g.faceLean {
				outer[o] = true // an ancestor's walk, still under way
			}
		}
		g.faceLean = outer
	}()
	// The parameter by its variable: a closure's of the same name, or a
	// local that shadows it, is another (syntax's review).
	param := g.info.Defs[fn.Decl.Params[i]]
	if param == nil {
		return false
	}
	isParam := func(n any) bool {
		id, ok := n.(*ast.Ident)
		return ok && g.info.Uses[id] == types.Object(param)
	}
	kept := map[*ast.Ident]bool{}
	ok := true
	walkNodes(fn.Decl.Body, func(n any) {
		switch x := n.(type) {
		case *ast.FuncLit:
			walkNodes(x, func(m any) { // Body, or Expr for the => form
				if isParam(m) {
					ok = false
				}
			})
		case *ast.CallExpr:
			if id, isId := unparen(x.Fun).(*ast.Ident); isId && isParam(id) {
				kept[id] = true
			}
			ci := g.info.Calls[x]
			if ci == nil || ci.Fn == nil || ci.Fn.Sig == nil || !g.noPanicFn(ci.Fn) || !g.directIn(fn, ci.Fn) {
				return
			}
			for j, prm := range ci.Fn.Sig.Params {
				if j >= len(ci.Args) || ci.Args[j] == nil || !faceParam(prm.Type, prm.Mode) {
					continue
				}
				if id, isId := unparen(ci.Args[j]).(*ast.Ident); isId && isParam(id) && g.faceKept(ci.Fn, j) {
					kept[id] = true
				}
			}
		}
	})
	walkNodes(fn.Decl.Body, func(n any) {
		if id, isId := n.(*ast.Ident); isId && isParam(id) && !kept[id] {
			ok = false
		}
	})
	if !ok || len(g.faceLean) == 1 && g.faceLean[k] || len(g.faceLean) == 0 {
		// false is sound whatever it rested on; true only when it rests
		// on no walk but its own.
		g.faceOK[k] = ok
	}
	return ok
}

// passedArgs are the arguments argsNeed counts at the calls passing.
func (g *Gen) passedArgs(passing []*checker.CallInfo) map[ast.Expr]bool {
	out := map[ast.Expr]bool{}
	for _, ci := range passing {
		for _, a := range ci.Args {
			if a != nil {
				out[unparen(a)] = true
			}
		}
	}
	return out
}

// valuesNeed is the most a function or a closure that n names as a
// value, and not passed where argsNeed counts it (skip), may take when
// it is called: a function's bound and its thunk's frames, a closure's
// own (closureNeed).
func (g *Gen) valuesNeed(n any, binds map[*types.TypeParam]types.Type, skip map[ast.Expr]bool) int {
	called := map[ast.Expr]bool{}
	walkNodes(n, func(m any) {
		if x, ok := m.(*ast.CallExpr); ok {
			called[unparen(x.Fun)] = true
		}
	})
	most := 0
	walkNodes(n, func(m any) {
		switch x := m.(type) {
		case *ast.Ident:
			if called[x] || skip[x] {
				return
			}
			// A generic function never reaches here as a value: the
			// checker refuses one, "wrap it in a closure to pass it"
			// (testdata/err/nopanic.dx's passes_generic and
			// passes_instance), and the closure is a FuncLit, counted
			// below at the use's binds.
			f, ok := g.info.Uses[x].(*types.Func)
			if !ok || f.Builtin || f.Extern != "" || f.Decl == nil || f.Decl.Body == nil || len(f.Sig.TypeParams) > 0 {
				return
			}
			n := 0
			if g.noPanicFn(f) {
				n = g.noPanicNeed(f, nil)
			} else if need, ok := g.leafNeed(f); ok {
				n = need
			} else {
				n = g.leafLimit()
			}
			most = max(most, n+2*leafBase)
		case *ast.FuncLit:
			if x != n && !skip[x] {
				most = max(most, g.closureNeed(x, binds)+leafBase)
			}
		}
	})
	return most
}

// argsNeed is what the function values passed at a call to call need,
// summed, since one may run inside another: a function's bound and its
// face's or thunk's frames, a closure's (closureNeed). Each is counted
// whether it is passed as a face or as the checked value, whose entry's
// check then cannot fail: what it checks is in the bound. A parameter
// passed on is its caller's to count. self reports a value that is fn
// itself, a recursion through the argument, which the caller counts on
// every level.
func (g *Gen) argsNeed(ci *checker.CallInfo, binds map[*types.TypeParam]types.Type, fn *types.Func) (int, bool) {
	if ci.Sig == nil {
		return 0, false
	}
	n, self := 0, false
	for i, prm := range ci.Sig.Params {
		if i >= len(ci.Args) || ci.Args[i] == nil {
			continue
		}
		if _, ok := types.Underlying(types.Subst(prm.Type, binds)).(*types.Signature); !ok {
			if _, tp := prm.Type.(*types.TypeParam); !tp {
				continue
			}
		}
		switch a := unparen(ci.Args[i]).(type) {
		case *ast.Ident:
			f, ok := g.info.Uses[a].(*types.Func)
			if !ok || f.Extern != "" || f.Builtin || f.Decl == nil || f.Decl.Body == nil {
				continue
			}
			if f == fn {
				self = true
				continue
			}
			if g.noPanicFn(f) {
				n += g.noPanicNeed(f, nil) + 2*leafBase
			} else if need, ok := g.leafNeed(f); ok {
				n += need + 2*leafBase
			} else {
				n += g.leafLimit() + 2*leafBase
			}
		case *ast.FuncLit:
			n += g.closureNeed(a, binds) + leafBase
		}
	}
	return n, self
}

// faceThunk writes, once per function, the face: the closure code of a
// named function that calls its unchecked body. The LLVM backend's IR
// refers to it by name, so there it is not static, and its NAME_np is
// the C entry's body without the check (llvm.go).
func (g *Gen) faceThunk(f *types.Func, sig *types.Signature, static bool) string {
	inst := g.instance(f, nil)
	if name, ok := g.faceTh[inst]; ok {
		return name
	}
	if g.faceTh == nil {
		g.faceTh = map[*fnInst]string{}
	}
	name := g.uniqueName("dxfn_np_" + sanitize(f.Name()))
	g.faceTh[inst] = name
	if nb, ok := g.npBodies[inst]; ok {
		// The LLVM backend: NAME_np in C, over the IR body (llvm.go).
		fmt.Fprintf(&g.protos, "%s;\n", nb[0])
		fmt.Fprintf(&g.funcs, "%s { %s }\n", nb[0], nb[1])
	}
	params := []string{"void *env"}
	var args []string
	for i, p := range sig.Params {
		params = append(params, fmt.Sprintf("%s a%d", g.paramCType(p), i))
		args = append(args, fmt.Sprintf("a%d", i))
	}
	rt := g.resultCType(sig)
	ret := "return "
	if rt == "void" {
		ret = ""
	}
	linkage := "static "
	if !static {
		linkage = ""
	}
	fmt.Fprintf(&g.protos, "%s%s %s(%s);\n", linkage, rt, name, strings.Join(params, ", "))
	fmt.Fprintf(&g.funcs, "%s%s %s(%s) { (void)env; %s%s_np(%s); }\n", linkage, rt, name, strings.Join(params, ", "), ret, inst.name, strings.Join(args, ", "))
	return name
}
