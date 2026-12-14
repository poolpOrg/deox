package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// The calling convention of generated functions (SPEC §10).
//
// A parameter passed by `mut` is a pointer to the caller's place; one
// passed by `own` is the value, which the callee now holds. A borrowed
// parameter, the default mode, is the value too when it is small: a
// number, a handle, a slice, a string, a struct of a few words, which
// travel in registers or cost a copy of at most ptrThreshold bytes. A
// larger borrowed value is passed by address: the 968 bytes of an AES
// key schedule, a hash state, a block of 128 words were copied at
// every call, and the callee only reads them.
//
// That is sound because an argument is a borrow whatever its type
// (SPEC §2.9): from where it is evaluated until the call returns,
// nothing may change the place it was read from, not another operand,
// not the callee through a `mut` parameter of the same call, not a
// closure handed to it. So the address of the caller's own storage is
// as good as a copy, and the pointers of one call do not alias a
// place that the call writes: they are declared `restrict`. Where the
// argument has no storage of its own that is safe to point at, the
// result of a call, an element reached through a handle, a
// package-level `mut` (which the callee could assign by name), it is
// computed into a temporary and the temporary's address is passed,
// which costs what passing it by value did.
//
// The pointer form is the function itself. Everything that reaches a
// function without seeing the call, and so passes values, goes
// through its by-value entry (entryV), a wrapper the C compiler
// inlines into them: function values and the thunks around them,
// interface method tables, spawned calls, the equals, compare, hash
// and format helpers, C callbacks. C functions and closures keep
// parameters by value: their bodies are not generated from a
// declaration. Builtins keep them too, but for an owned one that holds
// a secret (byPtr, builtinBody). The LLVM backend passes every aggregate by address
// already, in its own functions and through its bridges, and in a
// bridged build the C functions keep the by-value form the bridges
// were written for.
const ptrThreshold = 32

// byPtr reports whether the instance takes the parameter p (its
// receiver or one of its parameters) by address. It is the one place
// that says so: the signature, the callee's binding of the parameter,
// a direct call's arguments and receiver, the by-value entry and the
// drop helpers all ask it, so that a caller and its callee never
// disagree.
//
// An owned parameter whose type holds a secret goes by address too
// (#1509): passed by value, the C compiler copies it into an
// argument's area in the caller's frame, which nothing wipes and which
// stays there until the holder returns. By address, the callee reads
// it from a temporary of the caller's that the caller wipes once the
// call has returned (ownArgAddr), and copies it into its own frame,
// which is dead once it returns and the scrub's.
//
// A builtin whose C body this unit writes from a template (emitBuiltin)
// takes such an owned parameter by address too (#1509 step 3): List's
// push, sync.frozen and sync.mutex, a Mutex's swap, drop. Its other
// parameters keep the by-value form the templates were written for.
func (g *Gen) byPtr(inst *fnInst, p *types.Param) bool {
	if p == nil {
		return false
	}
	if g.builtinBody(inst) {
		return p.Mode == ast.Own && builtinOwnByPtr(p.Type)
	}
	if !g.ptrImpl(inst) {
		return false
	}
	if p.Mode == ast.Own {
		return wipesMoveSource(p.Type)
	}
	if p.Mode != ast.Borrow {
		return false
	}
	return sizeAtLeast(p.Type) > ptrThreshold
}

// wipesPassedCopy reports whether a copy of a value of type t that the
// C compiler passes or keeps in memory is wiped once it has been used:
// t holds a secret in a trivial aggregate, a struct of @secret fields,
// an array of secrets or an Option of one, larger than the threshold
// under which a by-value aggregate travels in registers (ptrThreshold).
// A smaller one, a field element, is left to the scrub: wiping every
// such copy cost the curves' arithmetic up to 1.2 per cent (#1725).
func wipesPassedCopy(t types.Type) bool {
	return isTrivial(t) && wipesLentCopy(t) && sizeAtLeast(t) > ptrThreshold
}

// builtinOwnByPtr reports whether a builtin takes an owned parameter
// of type t by address (byPtr): t holds a secret in a value that is
// not trivial, which the caller's move wipes (wipesMoveSource), or in
// an aggregate that is, an array of secrets or a struct with a @secret
// field (wipesLentCopy; #1698). A Secret[T] of a number and secret
// lanes, which travel in registers, keep the by-value form. Passed by
// value, the C compiler copied such an aggregate into an argument's
// area of the caller's frame, and gcc 16 and clang 23 at -O2 kept it
// there for List.push (TestSecretByValue).
func builtinOwnByPtr(t types.Type) bool {
	return wipesMoveSource(t) || wipesLentCopy(t)
}

// builtinBody reports whether the instance is a builtin whose C body
// this unit writes from a template (emitBuiltin), with the parameter
// names of signatureC: not a vector's operation (simd.go) or a derived
// wire function (wire.go), whose bodies are written otherwise, and not
// in a bridged build, whose C keeps the by-value form its bridges call.
func (g *Gen) builtinBody(inst *fnInst) bool {
	if g.bridge || inst == nil || inst.fn == nil || inst.sig == nil {
		return false
	}
	fn := inst.fn
	if !fn.Builtin || inst.sig.Variadic || types.WireDerived(fn) != nil {
		return false
	}
	_, _, simd := isSimdKey(builtinKey(inst))
	return !simd
}

// ptrImpl reports whether the instance is a function generated from a
// declaration with a body in this C unit, the only kind that takes
// anything by address.
func (g *Gen) ptrImpl(inst *fnInst) bool {
	if g.bridge || inst == nil || inst.fn == nil || inst.sig == nil {
		return false
	}
	fn := inst.fn
	return !fn.Builtin && fn.Extern == "" && fn.Decl != nil && fn.Decl.Body != nil && !inst.sig.Variadic
}

// resultByPtr reports whether the instance writes its result into a
// slot of the caller's, whose address it takes as its first
// parameter, r_out, and returns nothing (#1624). It is so for a result
// that holds a secret and is an aggregate (an array, a struct, a
// tuple, an enum with such a payload; not a Secret[T] of a number,
// which returns in registers): returned by value, the C compiler
// builds it in a return temporary of the callee and copies it into a
// slot of the caller's that nothing wipes, which stays in the live
// frame of the holder until it returns. Through r_out, the caller
// owns the one slot: a let's own variable, which is wiped as the
// variable is, the caller's own r_out for a call it returns, or a
// temporary it wipes where the statement ends.
//
// Like byPtr, it is the one place that says so, and the C boundary
// keeps the C ABI: what reaches the function without seeing the call
// goes through its by-value entry (entryV), as for byPtr.
func (g *Gen) resultByPtr(inst *fnInst) bool {
	if !g.ptrImpl(inst) || g.repl != nil {
		return false
	}
	r := inst.sig.Result
	if r == nil || isNever(r) || inst.sig.ResultBorrow || !wipesLentCopy(g.subst(r)) {
		return false
	}
	fn := inst.fn
	// Called in forms of their own, with values: the function an asm
	// body is, the copies a function is cloned into per CPU level, a
	// CPU intrinsic.
	if isAsmFunc(fn) || len(g.info.Clones[fn]) > 0 || g.cpuIntrinsic(fn) {
		return false
	}
	return true
}

// resultCTypeOf is the C result type of the instance's functions: void
// when the result goes through r_out (resultByPtr).
func (g *Gen) resultCTypeOf(inst *fnInst) string {
	if g.resultByPtr(inst) {
		return "void"
	}
	return g.resultCType(inst.sig)
}

// anyByPtr reports whether the instance takes at least one parameter
// by address, or gives its result through r_out, and so has a by-value
// entry beside it.
func (g *Gen) anyByPtr(inst *fnInst) bool {
	if !g.ptrImpl(inst) && !g.builtinBody(inst) {
		return false
	}
	if g.resultByPtr(inst) {
		return true
	}
	if g.byPtr(inst, inst.sig.Recv) {
		return true
	}
	for _, p := range inst.sig.Params {
		if g.byPtr(inst, p) {
			return true
		}
	}
	return false
}

// entryV returns the name under which the instance is called with
// every borrowed parameter passed by value: the function itself when
// it takes nothing by address, else a wrapper emitted once per unit.
func (g *Gen) entryV(inst *fnInst) string {
	if !g.anyByPtr(inst) {
		return inst.name
	}
	key := "entryv:" + inst.name
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := inst.name + "__v"
	g.helpers[key] = name
	sig := inst.sig
	var params, args []string
	add := func(p *types.Param, cname string) {
		params = append(params, fmt.Sprintf("%s %s", g.paramCType(p), cname))
		if g.byPtr(inst, p) {
			args = append(args, "&"+cname)
		} else {
			args = append(args, cname)
		}
	}
	if sig.Recv != nil {
		add(sig.Recv, "self")
	}
	for i, p := range sig.Params {
		add(p, fmt.Sprintf("a%d", i))
	}
	// An owned parameter taken by address (one that holds a secret)
	// arrives here by value, a copy in this wrapper's frame, or in its
	// caller's once inlined: wiped once the call has taken it (#1509).
	// So is a borrowed one whose value holds a secret, the copy the C
	// ABI made of it for this wrapper, which the callee only read
	// (#1725).
	wiped := func(p *types.Param) bool {
		if !g.byPtr(inst, p) {
			return false
		}
		return p.Mode == ast.Own || (p.Mode == ast.Borrow && wipesLentCopy(g.subst(p.Type)))
	}
	var wipes []string
	if sig.Recv != nil && wiped(sig.Recv) {
		wipes = append(wipes, "self")
	}
	for i, p := range sig.Params {
		if wiped(p) {
			wipes = append(wipes, fmt.Sprintf("a%d", i))
		}
	}
	header := fmt.Sprintf("static inline %s %s(%s)", g.resultCType(sig), name, strings.Join(params, ", "))
	fmt.Fprintf(&g.protos, "%s;\n", header)
	var wipe strings.Builder
	for _, w := range wipes {
		fmt.Fprintf(&wipe, " dx_ct_wipe(&%s, sizeof %s);", w, w)
	}
	if g.resultByPtr(inst) {
		// The result through r_out, into this wrapper's r_, which it
		// returns by value: the C ABI of what calls it, whose copy
		// is past the boundary (docs/secrets.md).
		call := fmt.Sprintf("%s(%s)", inst.name, strings.Join(append([]string{"&r_"}, args...), ", "))
		fmt.Fprintf(&g.funcs, "%s { %s r_; %s;%s return r_; }\n\n", header, g.resultCType(sig), call, wipe.String())
		return name
	}
	call := fmt.Sprintf("%s(%s)", inst.name, strings.Join(args, ", "))
	switch {
	case len(wipes) == 0 && sig.Result == nil:
		fmt.Fprintf(&g.funcs, "%s { %s; }\n\n", header, call)
	case len(wipes) == 0:
		fmt.Fprintf(&g.funcs, "%s { return %s; }\n\n", header, call)
	case sig.Result == nil:
		fmt.Fprintf(&g.funcs, "%s { %s;%s }\n\n", header, call, wipe.String())
	default:
		fmt.Fprintf(&g.funcs, "%s { %s r_ = %s;%s return r_; }\n\n", header, g.resultCType(sig), call, wipe.String())
	}
	return name
}

// ownArgAddr renders an owned argument taken by address (byPtr): the
// address of a temporary the statement wipes once the call has
// returned, never the caller's own storage, since the callee takes
// the value. A move out of a place is one already (moveWiped); any
// other value, a call's result or a literal, is put in one here. Each
// argument has its own: two never share a temporary.
func (g *Gen) ownArgAddr(v string, t types.Type) string {
	for _, cv := range g.fn.temps {
		if cv.moveWipe && cv.name == v {
			return "&" + v
		}
	}
	mv := g.tmp("mv")
	g.w("%s %s = %s;", g.cType(t), mv, v)
	g.fn.temps = append(g.fn.temps, &cvar{name: mv, typ: t, moveWipe: true})
	return "&" + mv
}

// addrArg renders the argument e of a parameter taken by address: the
// address of the caller's own storage when e names a place that
// nothing can change during the call, else the address of a
// temporary holding the value (v is e already generated as a value,
// or "" to generate it here).
func (g *Gen) addrArg(e ast.Expr, t types.Type, coerced bool) string {
	if !coerced && g.stablePlace(e) {
		return "&" + g.readPlace(e)
	}
	if !coerced && g.frozenPlace(e) {
		// f.get(), or a field of it, lent to a borrowed parameter: its
		// address in the box, which f holds unchanged for as long as
		// the call runs. A copy would be a whole key schedule each
		// call, and its wipe another (#608 step 12, part 9).
		return "&" + g.genExpr(e, false)
	}
	v := g.lend(g.genExpr(e, false), g.typeOf(e), t)
	if !coerced && cName(v) && !g.rootedAtGlobalVar(e) {
		// Already in a C local of this function, a temporary the
		// expression was computed into: its address will do, and a
		// second copy of the value is not made.
		return "&" + v
	}
	tmp := g.tmp("a")
	g.w("%s %s = %s;", g.cType(t), tmp, v)
	if wipesLentCopy(t) {
		// A copy of what is lent, a value with a secret in it, which
		// nothing drops (f.get() through a handle, #1623): wiped where
		// the statement ends, as a moved value's temporary is.
		g.fn.temps = append(g.fn.temps, &cvar{name: tmp, typ: t, moveWipe: true})
	}
	return "&" + tmp
}

// frozenPlace reports whether e is f.get() on a sync.Frozen held by
// value, or a field of what it lends: storage in the box, which nothing
// changes, and which f keeps while the statement runs.
func (g *Gen) frozenPlace(e ast.Expr) bool {
	switch x := unparen(e).(type) {
	case *ast.CallExpr:
		ci := g.info.Calls[x]
		return isFrozenGet(ci) && ci.Derefs == 0
	case *ast.SelectorExpr:
		sel := g.info.Selections[x]
		return sel != nil && sel.Kind == checker.SelField && !sel.Raw && sel.Derefs == 0 && g.frozenPlace(x.X)
	}
	return false
}

// cName reports whether s is a plain C identifier.
func cName(s string) bool {
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '_' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// stablePlace reports whether e is a local variable, a parameter or a
// capture, a field path under one, or an element of one: storage of
// the calling function that stays put and unchanged while a call it
// is an operand of runs. A package-level value is left out, since any
// function may assign a `mut` by name, and so is anything reached
// through a handle or a raw pointer.
func (g *Gen) stablePlace(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.stablePlace(x.X)
	case *ast.Ident:
		v, ok := g.info.Uses[x].(*types.Var)
		return ok && v != nil && g.fn.vars[v] != nil
	case *ast.SelectorExpr:
		sel := g.info.Selections[x]
		return sel != nil && sel.Kind == checker.SelField && !sel.Raw && sel.Derefs == 0 && g.stablePlace(x.X)
	case *ast.IndexExpr:
		if _, slice := x.Index[0].(*ast.RangeExpr); slice {
			return false
		}
		switch types.Underlying(g.typeOf(x.X)).(type) {
		case *types.Array:
			return g.isPlace(x) && g.stablePlace(x.X)
		}
		return false
	}
	return false
}

// sizeAtLeast estimates the bytes of a value of type t as C lays it
// out. It is exact for numbers and close for aggregates of them; for
// the rest it is a floor. Only the comparison with ptrThreshold is
// made of it, and what matters there is that a type gives the same
// answer wherever it is asked.
func sizeAtLeast(t types.Type) int64 {
	n, _ := sizeAlign(t, 0)
	return n
}

func sizeAlign(t types.Type, depth int) (size, align int64) {
	return sizeAlignIn(t, depth, nil)
}

// sizeAlignIn is sizeAlign within the named types being sized,
// outermost first: a value type may contain itself (an enum Expr with a
// case Add(Expr, Expr)), and a type met again inside itself is not
// sized again. Without it the walk visited every path to the depth
// limit: two cases of two such fields each made four billion of them,
// and the compiler did not return.
func sizeAlignIn(t types.Type, depth int, within []*types.Named) (size, align int64) {
	if t == nil || depth > 32 {
		return 0, 1
	}
	switch u := t.(type) {
	case *types.Named:
		for _, w := range within {
			if w == u {
				// A value that contains itself is past the threshold,
				// as the walk to the depth limit found it to be.
				return ptrThreshold + 8, 8
			}
		}
		within = append(within[:len(within):len(within)], u)
		if u.Obj != nil {
			switch u.Obj.Name() {
			case "List":
				return 24, 8
			}
		}
		if len(u.Args) == 1 {
			if isHandle(u.Args[0]) && u.Obj != nil && u.Obj.Name() == "Option" {
				return 8, 8 // the niche: a null handle is None
			}
		}
		return sizeAlignIn(u.Underlying(), depth+1, within)
	case *types.Basic:
		switch u.Kind {
		case types.Bool, types.I8, types.U8:
			return 1, 1
		case types.I16, types.U16, types.F16, types.BF16:
			return 2, 2
		case types.I32, types.U32, types.F32, types.Rune:
			return 4, 4
		case types.I128, types.U128:
			return 16, 16
		case types.String, types.Bytes:
			return 24, 8
		}
		return 8, 8
	case *types.Ptr, *types.Ref, *types.Weak, *types.Chan:
		return 8, 8
	case *types.Signature:
		if u.Extern != "" {
			return 8, 8
		}
		return 24, 8
	case *types.Slice:
		return 16, 8
	case *types.Interface:
		return 16, 8
	case *types.Array:
		s, a := sizeAlignIn(u.Elem, depth+1, within)
		return s * u.Len, a
	case *types.Tuple:
		return recordSize(u.Elems, depth, within)
	case *types.Struct:
		ts := make([]types.Type, len(u.Fields))
		for i, f := range u.Fields {
			ts[i] = f.Type
		}
		return recordSize(ts, depth, within)
	case *types.Enum:
		var most, align int64 = 0, 4
		for _, v := range u.Variants {
			ts := make([]types.Type, len(v.Fields))
			for i, f := range v.Fields {
				ts[i] = f.Type
			}
			s, a := recordSize(ts, depth, within)
			if s > most {
				most = s
			}
			if a > align {
				align = a
			}
		}
		if most == 0 {
			return 4, 4
		}
		return (4+align-1)/align*align + most, align
	case *types.Opaque:
		return 24, 8
	}
	return 0, 1
}

func recordSize(ts []types.Type, depth int, within []*types.Named) (size, align int64) {
	align = 1
	for _, t := range ts {
		s, a := sizeAlignIn(t, depth+1, within)
		if a < 1 {
			a = 1
		}
		size = (size + a - 1) / a * a
		size += s
		if a > align {
			align = a
		}
	}
	return (size + align - 1) / align * align, align
}

func isHandle(t types.Type) bool {
	switch t.(type) {
	case *types.Ref, *types.Weak, *types.Chan:
		return true
	}
	return false
}

// rootedAtGlobalVar reports whether e reads a package-level `mut`, or
// a field or an element under one.
func (g *Gen) rootedAtGlobalVar(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.SelectorExpr:
			sel := g.info.Selections[x]
			if sel == nil {
				return false
			}
			if sel.Kind == checker.SelPkgMember {
				v, ok := sel.Obj.(*types.Var)
				return ok && v.Mutable
			}
			if sel.Kind != checker.SelField || sel.Derefs > 0 || sel.Raw {
				return false
			}
			e = x.X
		case *ast.Ident:
			v, ok := g.info.Uses[x].(*types.Var)
			return ok && v != nil && v.Pkg != nil && v.Mutable
		default:
			return false
		}
	}
}
