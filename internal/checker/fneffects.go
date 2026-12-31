package checker

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Effects through generics, function values and interfaces
// (docs/effects.md, step 6). A generic function is checked once, where
// it is written, so what it does with a T keeps an effect only when T's
// bounds say so:
//
//   - an effect is a marker bound, T: copyable + noalloc, and a fn bound
//     takes one too, F: fn(f32) -> f32 + realtime: copying and dropping
//     a T, comparing two, and calling an F keep the effects the bounds
//     name, and each instance is checked for them where it is made;
//   - a method of an interface keeps what the interface declares on it,
//     @realtime fn run(...), and a type converted to the interface must
//     keep it in its own method;
//   - a borrowed parameter of a plain fn type is transparent, as Swift's
//     rethrows is: calling it keeps every effect, and each call of the
//     function is checked with the argument it passes, which cannot have
//     been stored (SPEC §2.2) and so runs only during the call.

// markerNames are the effect markers, in the order of checked.
var markerNames = map[Effect]string{NoBlock: "noblock", NoAlloc: "noalloc", NoPanic: "nopanic", Realtime: "realtime"}

// markerEffects is what the bounds of a type parameter promise of its
// operations; every effect for a type that is no parameter but a
// number, a bool or an aggregate of them, which have no operation that
// could break one.
func markerEffects(t types.Type) Effect {
	tp, ok := t.(*types.TypeParam)
	if !ok {
		return 0
	}
	var e Effect
	for eff, name := range markerNames {
		if types.HasMarker(tp, name) {
			e |= eff
		}
	}
	return e
}

// effectMarkerType says why t cannot satisfy the effect marker by its
// type alone, or "": a type parameter must have the marker, and a type
// whose drop may free memory satisfies no effect but @noblock. A fn
// type is checked at the value passed (instantiation), and what the
// type's own methods do where the instance is made.
func effectMarkerType(t types.Type, marker string) string {
	if tp, ok := t.(*types.TypeParam); ok {
		if !types.HasMarker(tp, marker) {
			return fmt.Sprintf("it is not bounded by %s", marker)
		}
		return ""
	}
	if _, ok := types.Underlying(t).(*types.Signature); ok {
		return ""
	}
	if marker != "noblock" && mayFree(t) {
		return fmt.Sprintf("dropping a %s may free memory, which %s refuses", t, marker)
	}
	return ""
}

// typeEffects is what the attributes written on a C function pointer
// type promise, `@noblock extern "c" fn(...)`: effects only, each
// once, without arguments.
func (c *Checker) typeEffects(attrs []*ast.Attr) Effect {
	seen := map[string]bool{}
	for _, a := range attrs {
		if _, ok := effectAttrs[a.Name]; !ok {
			c.errorf(a.At, "@%s is not an effect: a C function pointer type takes @noblock, @noalloc, @nopanic or @realtime", a.Name)
			continue
		}
		if seen[a.Name] {
			c.errorf(a.At, "@%s is written twice: remove one", a.Name)
		}
		seen[a.Name] = true
	}
	c.checkEffectAttrs(attrs)
	return DeclaredEffects(attrs)
}

// methodEffects is what the interface or the bounds behind recv declare
// of the method name; 0 when nothing does.
func methodEffects(recv types.Type, name string, static bool) Effect {
	// Through a handle to the receiver, shared F among them, the bound
	// or the interface is the handle's object's (#2474).
	for {
		if r, ok := recv.(*types.Ref); ok {
			recv = r.Elem
			continue
		}
		break
	}
	look := func(it *types.Interface) *types.Method {
		if static {
			return it.Static(name)
		}
		return it.Lookup(name)
	}
	switch t := recv.(type) {
	case *types.TypeParam:
		for _, b := range t.InterfaceBounds() {
			if it, ok := b.Underlying().(*types.Interface); ok {
				if m := look(it); m != nil {
					return Effect(m.Effects)
				}
			}
		}
	default:
		if n, ok := derefNamed(recv); ok {
			if it, ok := n.Underlying().(*types.Interface); ok {
				if m := look(it); m != nil {
					return Effect(m.Effects)
				}
			}
		}
	}
	return 0
}

// keepOnly records that an operation keeps the effects kept and breaks
// the others, saying what it is and how to keep them.
func (ef *effectFunc) keepOnly(pos token.Pos, kept Effect, what, fix string) {
	if broken := allChecked &^ kept; broken != 0 {
		ef.sources = append(ef.sources, effectSource{pos: pos, breaks: broken, what: what, fix: fix})
	}
}

// transparent reports whether v is a borrowed parameter of a plain fn
// type, which a call of the function is checked with (step 6). A named
// fn type is the fn type it names (#2153).
func transparent(v *types.Var) bool {
	if v == nil || !v.IsParam || v.Mode != ast.Borrow {
		return false
	}
	_, ok := types.Underlying(v.Type).(*types.Signature)
	return ok
}

// valueCall adds what calling a function value at x reaches: nothing
// for a transparent parameter, what the bounds promise for a value of a
// type parameter, nothing kept otherwise.
func (e *effectsPass) valueCall(ef *effectFunc, x *ast.CallExpr) {
	if id, ok := unparenExpr(x.Fun).(*ast.Ident); ok {
		if v, ok := e.c.info.Uses[id].(*types.Var); ok && transparent(v) {
			return // checked at each call with what is passed
		}
	}
	t := e.c.info.Types[x.Fun]
	if _, ok := t.(*types.TypeParam); ok {
		ef.keepOnly(x.At, markerEffects(t), fmt.Sprintf("calls a %s, whose bound does not promise it", t),
			fmt.Sprintf("bound %s by the effect: fn(...) + realtime", t))
		return
	}
	if s, ok := types.Underlying(t).(*types.Signature); ok && s.Extern != "" {
		// A C function pointer keeps what its type declares.
		ef.keepOnly(x.At, Effect(s.Effects), fmt.Sprintf("calls a value of %s, whose type does not declare it", t),
			"write the effect on the C function pointer type, @noblock extern \"c\" fn(...), if every function it points at keeps it")
		return
	}
	ef.add(x.At, allChecked, "calls a function value, whose effects are not known",
		"call a named function, a borrowed fn parameter, or a value of a type parameter bounded by fn(...) + the effect")
}

// staticCall adds what calling T.name on a type parameter keeps: what
// T's interface bound declares on it.
func (e *effectsPass) staticCall(ef *effectFunc, x *ast.CallExpr, s *StaticRef) {
	ef.keepOnly(x.At, methodEffects(s.Of, s.Name, true), fmt.Sprintf("calls %s.%s on a type parameter, whose bound does not declare it", s.Of, s.Name),
		fmt.Sprintf("declare the effect on %s in the interface", s.Name))
}

// dynamicCall adds what calling a method through an interface or a
// bound keeps: what the interface declares on the method.
func (e *effectsPass) dynamicCall(ef *effectFunc, x *ast.CallExpr, ci *CallInfo) {
	name := "a method"
	if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
		name = sel.Sel
	}
	// On a type parameter, or a handle to one (shared F), the call is
	// made per instance, of the type's own method: not through a
	// pointer (rename's review). A dynamic call always has a receiver,
	// the value or the bound's; without one it is refused as through
	// an interface, the case that is left.
	recv := types.Type(nil)
	if ci.Recv != nil {
		recv = e.c.info.Types[ci.Recv]
	}
	for {
		if r, ok := recv.(*types.Ref); ok {
			recv = r.Elem
			continue
		}
		break
	}
	if _, onParam := recv.(*types.TypeParam); !onParam {
		e.indirectTrap(ef, x, name+" through an interface")
	}
	var kept Effect
	if ci.Recv != nil {
		kept = methodEffects(e.c.info.Types[ci.Recv], name, false)
	}
	ef.keepOnly(x.At, kept, fmt.Sprintf("calls %s through an interface or a bound, which does not declare it", name),
		fmt.Sprintf("declare the effect on %s in the interface", name))
}

// passes checks the arguments a call passes to the transparent
// parameters of the callee: each is called during the call.
func (e *effectsPass) passes(ef *effectFunc, x *ast.CallExpr, ci *CallInfo) {
	if ci.Sig == nil {
		return
	}
	for i, prm := range ci.Sig.Params {
		if i >= len(ci.Args) || ci.Args[i] == nil || prm.Mode != ast.Borrow {
			continue
		}
		if _, ok := types.Underlying(prm.Type).(*types.Signature); !ok {
			continue
		}
		e.fnArg(ef, ci.Args[i], "passes %s, which it calls")
	}
}

// fnArg adds what calling the function value a reaches: a closure
// written here is in the reach already, a named function is a call of
// it, a transparent parameter is checked by this function's callers, a
// value of a type parameter keeps what its bound says, and a value of
// a C function pointer type what the type declares, as a call of it
// does (valueCall).
func (e *effectsPass) fnArg(ef *effectFunc, a ast.Expr, verb string) {
	switch x := unparenExpr(a).(type) {
	case *ast.FuncLit:
		return
	case *ast.Ident:
		switch o := e.c.info.Uses[x].(type) {
		case *types.Func:
			e.callee(ef, a.Pos(), o, verb)
			return
		case *types.Var:
			if transparent(o) {
				return
			}
			if _, ok := o.Type.(*types.TypeParam); ok {
				ef.keepOnly(a.Pos(), markerEffects(o.Type), fmt.Sprintf(verb, o.Name()), fmt.Sprintf("bound %s by the effect", o.Type))
				return
			}
		}
	}
	if t := e.c.info.Types[a]; t != nil {
		if s, ok := types.Underlying(t).(*types.Signature); ok && s.Extern != "" {
			ef.keepOnly(a.Pos(), Effect(s.Effects), fmt.Sprintf(verb, "a value of "+t.String())+", whose type does not declare it",
				"write the effect on the C function pointer type, @noblock extern \"c\" fn(...), if every function it points at keeps it")
			return
		}
	}
	// The value by its name, h.f, where it has one.
	what := "a function value"
	if name := operandText(a); name != "the operand" {
		what = name + ", a function value"
	}
	ef.add(a.Pos(), allChecked, fmt.Sprintf(verb, what)+", whose effects are not known", "pass a named function, or a closure written here")
}

// compares adds a comparison of two values of a type parameter, which
// runs the equality or the order its instance has: it keeps what the
// bounds promise.
func (e *effectsPass) compares(ef *effectFunc, x *ast.BinaryExpr) {
	switch x.Op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
	default:
		return
	}
	t := e.c.info.Types[x.X]
	if _, ok := t.(*types.TypeParam); !ok {
		return
	}
	ef.keepOnly(x.At, markerEffects(t), fmt.Sprintf("compares two %s, whose equality or order may do what it refuses", t),
		fmt.Sprintf("bound %s by the effect: %s: equatable + noalloc", t, t))
}

// instantiation is a call that binds a type parameter with effect
// markers, checked once the effects of the package are known.
type instantiation struct {
	ef   *effectFunc
	call *ast.CallExpr
	ci   *CallInfo
}

// instances checks each recorded instantiation: a type argument keeps
// the markers of its parameter in what its drop, equality, order and
// hash run, and a function passed for a parameter bounded by
// fn(...) + effect keeps the effect.
func (e *effectsPass) instances() {
	for _, in := range e.insts {
		fn := in.ci.Fn
		if fn == nil || fn.Sig == nil {
			continue
		}
		for tp, arg := range in.ci.Binds {
			want := markerEffects(tp)
			if want == 0 {
				continue
			}
			e.c.file = in.ef.fileOf()
			if _, isFn := types.Underlying(arg).(*types.Signature); isFn {
				passed := false
				for i, prm := range fn.Sig.Params {
					if prm.Type == types.Type(tp) && i < len(in.ci.Args) && in.ci.Args[i] != nil {
						passed = true
						// Only a parameter the instance keeps is dropped by
						// it; one it borrows stays the caller's (rename's
						// review of #2236).
						if e.fnValue(in.ci.Args[i], want, tp, e.name(fn)) && prm.Mode == ast.Own {
							e.fnDrop(in.ci.Args[i], want, tp, e.name(fn))
						}
					}
				}
				if passed {
					continue
				}
				// Bound by a value the instance does not see bare, as
				// Some(f) for an Option[T]: what its environment drops
				// is not known here, as for any other type (#2228). The
				// bound type's Plain is not the value's to trust: calls
				// share the instance, and one of a named function marks
				// T Plain for a later call of a closure.
				if sig, ok := arg.(*types.Signature); ok && sig.Plain && sig.Extern == "" {
					opaque := *sig
					opaque.Plain = false
					arg = &opaque
				}
			}
			withWhere(in.ef.fd.obj, func() { e.typeArg(in.call, arg, want, tp, e.name(fn)) })
		}
	}
}

// fnValue refuses the function value a passed for tp, which must keep
// want, when it does not, and says whether it kept it.
func (e *effectsPass) fnValue(a ast.Expr, want Effect, tp *types.TypeParam, callee string) bool {
	var kept Effect
	what := "the value passed"
	switch x := unparenExpr(a).(type) {
	case *ast.FuncLit:
		what = "the closure"
		if cl := e.closures[x]; cl != nil {
			kept = cl.keeps
		}
	case *ast.Ident:
		what = x.Name
		switch o := e.c.info.Uses[x].(type) {
		case *types.Func:
			kept = e.keepsOf(o)
		case *types.Var:
			kept = markerEffects(o.Type)
		}
	}
	if missing := want &^ kept; missing != 0 {
		e.c.errorf(a.Pos(), "%s is passed to %s for %s, which is bounded by %s, and it does not keep @%s; pass a function that keeps it, or take the bound off %s",
			what, callee, tp, markerNames[highest(want)], markerNames[highest(missing)], tp)
		return false
	}
	// A function that lends a parameter the bound's fn type keeps is
	// stood for by a closure that drops the value after the call
	// (fnadapt.go, #608 step 10): that drop is part of the call, and
	// keeps the effect or the function is not passed.
	lit := e.c.info.FnAdapts[a]
	if lit == nil {
		return true
	}
	cl := e.c.info.Closures[lit]
	sb := tp.SignatureBound()
	if cl == nil || cl.Sig == nil || sb == nil {
		return true
	}
	for i, p := range cl.Sig.Params {
		if p.Mode != ast.Own || i >= len(sb.Params) || !adaptedParam(e.c.info, a, i) {
			continue
		}
		missing := Effect(0)
		if mayFree(p.Type) {
			missing |= want & (NoAlloc | NoPanic | Realtime)
		}
		for _, d := range e.dropsOf(p.Type) {
			missing |= want &^ e.keepsOf(d)
		}
		if part, _, breaks := opaqueDrop(p.Type); part != nil {
			missing |= want & breaks
		}
		if missing != 0 {
			e.c.errorf(a.Pos(), "%s is passed to %s for %s, which is bounded by %s and keeps its %s: %s only borrows it, so the %s is dropped after the call, which does not keep @%s; pass a function that keeps it, or take the bound off %s",
				what, callee, tp, markerNames[highest(want)], p.Type, what, p.Type, markerNames[highest(missing)], tp)
			return false
		}
	}
	return true
}

// fnDrop refuses the function value a passed for tp, to a parameter
// the generic function keeps, when dropping it does not keep want: the
// function drops what it keeps, and a closure's drop drops its
// environment (#2228). A named function and a closure that captures
// nothing have none, and one that does not outlive the call points at
// the caller's variables; a closure that outlives the call frees the
// box that holds its captures, which only @noblock allows, and drops
// each capture; any other value's environment is not known here.
func (e *effectsPass) fnDrop(a ast.Expr, want Effect, tp *types.TypeParam, callee string) {
	bad := func(what, how string, missing Effect) {
		e.c.errorf(a.Pos(), "%s is passed to %s for %s, which is bounded by %s, and dropping it does not keep @%s: %s; capture what keeps it, or take the bound off %s",
			what, callee, tp, markerNames[highest(want)], markerNames[highest(missing)], how, tp)
	}
	switch x := unparenExpr(a).(type) {
	case *ast.Ident:
		if _, ok := e.c.info.Uses[x].(*types.Func); ok {
			return
		}
	case *ast.FuncLit:
		cl := e.c.info.Closures[x]
		if cl == nil || len(cl.Captures) == 0 || !cl.Escapes {
			// A closure that does not outlive the call holds its
			// captures by pointer: its drop drops none of them.
			return
		}
		const frees = NoAlloc | NoPanic | Realtime
		if cl.Escapes && want&frees != 0 {
			bad("the closure", "it frees the box that holds its captures", want&frees)
			return
		}
		for _, v := range cl.Captures {
			if cl.ByRef[v] {
				continue
			}
			if part, what, breaks := opaqueDrop(v.Type); part != nil && want&breaks != 0 {
				bad("the closure", fmt.Sprintf("it drops its capture %s, %s", v.Name(), opaqueWhat(v.Type, part, what)), want&breaks)
				return
			}
			if mayFree(v.Type) && want&frees != 0 {
				bad("the closure", fmt.Sprintf("it drops its capture %s, a %s, which may free memory", v.Name(), v.Type), want&frees)
				return
			}
			for _, d := range e.dropsOf(v.Type) {
				if missing := want &^ e.keepsOf(d); missing != 0 {
					bad("the closure", fmt.Sprintf("it drops its capture %s, a %s, which calls %s", v.Name(), v.Type, e.name(d)), missing)
					return
				}
			}
		}
		return
	}
	t := e.c.info.Types[a]
	if part, what, breaks := opaqueDrop(t); part != nil && want&breaks != 0 {
		bad("the value passed", "it drops "+opaqueWhat(t, part, what), want&breaks)
	}
}

// adaptedParam reports whether parameter i of the function a names is
// one it only borrows: the one its adapter drops.
func adaptedParam(info *Info, a ast.Expr, i int) bool {
	var have *types.Signature
	if id, ok := unparenExpr(a).(*ast.Ident); ok {
		switch o := info.Uses[id].(type) {
		case *types.Func:
			have = o.Sig
		case *types.Var:
			have, _ = types.Underlying(o.Type).(*types.Signature)
		}
	}
	if have == nil {
		return true // a function of another package: every kept parameter is dropped by the adapter or by it
	}
	return i < len(have.Params) && have.Params[i].Mode == ast.Borrow
}

// typeArg refuses the type arg bound to tp at call, which must keep
// want, when its drop or the methods behind equality, order and hash
// do not.
func (e *effectsPass) typeArg(call *ast.CallExpr, arg types.Type, want Effect, tp *types.TypeParam, callee string) {
	var fns []*types.Func
	fns = append(fns, e.dropsOf(arg)...)
	if n, ok := arg.(*types.Named); ok {
		for _, m := range []string{"equals", "compare", "hash"} {
			if f := n.Method(m); f != nil {
				fns = append(fns, f)
			}
		}
	}
	if part, what, breaks := opaqueDrop(arg); part != nil && want&breaks != 0 {
		e.c.errorf(call.At, "%s is bound to %s for %s, which is bounded by %s, and its drop does not keep @%s: it drops %s; bind a type whose drop is known, or take the bound off %s",
			arg, tp, callee, markerNames[highest(want)], markerNames[highest(want&breaks)], opaqueWhat(arg, part, what), tp)
		return
	}
	for _, f := range fns {
		if missing := want &^ e.keepsOf(f); missing != 0 {
			e.c.errorf(call.At, "%s is bound to %s for %s, which is bounded by %s, and %s does not keep @%s; make it keep it, or take the bound off %s",
				arg, tp, callee, markerNames[highest(want)], e.name(f), markerNames[highest(missing)], tp)
			return
		}
	}
}

// keepsOf is what a function keeps: inferred within the package,
// declared across packages.
func (e *effectsPass) keepsOf(fn *types.Func) Effect {
	if ef := e.funcs[fn]; ef != nil {
		return ef.keeps
	}
	if fn.Decl == nil {
		return 0
	}
	if fn.Pkg != e.p.Package || fn.Decl.Body == nil {
		return DeclaredEffects(fn.Decl.Attrs)
	}
	return e.c.info.Effects[fn]
}

// highest is the strongest effect of a set, as an error names it.
func highest(e Effect) Effect {
	for _, x := range []Effect{Realtime, NoPanic, NoAlloc, NoBlock} {
		if e&x != 0 {
			return x
		}
	}
	return NoBlock
}

// conversion is a value of type from used where the interface to is
// wanted, checked once the effects of the package are known.
type conversion struct {
	ef   *effectFunc
	at   token.Pos
	from types.Type
	to   *types.Named
}

// conversions refuses a type converted to an interface whose method
// declares an effect that the type's method does not keep.
func (e *effectsPass) conversions() {
	for _, cv := range e.convs {
		it, ok := cv.to.Underlying().(*types.Interface)
		if !ok {
			continue
		}
		n, ok := derefNamed(cv.from)
		if !ok {
			continue
		}
		for _, m := range it.Methods {
			want := Effect(m.Effects)
			if want == 0 {
				continue
			}
			f := n.Method(m.Name)
			if f == nil {
				continue
			}
			if missing := want &^ e.keepsOf(f); missing != 0 {
				e.c.file = cv.ef.fileOf()
				e.c.errorf(cv.at, "%s is used as %s, whose %s is @%s, and %s.%s does not keep @%s; make it keep it, or take the effect off the interface",
					n, cv.to, m.Name, markerNames[highest(want)], n.Obj.Name(), m.Name, markerNames[highest(missing)])
			}
			// A parameter the interface keeps and the method only
			// borrows is dropped after the call, by the interface
			// value's method table (#608 step 10, the adapter): that
			// drop is part of the call, and keeps the effect or the
			// conversion is refused.
			if f.Sig == nil || m.Sig == nil {
				continue
			}
			// So is a receiver the interface gives up and the method
			// only borrows: the value is dropped after the call.
			if m.Sig.Recv != nil && f.Sig.Recv != nil && m.Sig.Recv.Mode == ast.Own && f.Sig.Recv.Mode == ast.Borrow {
				missing := Effect(0)
				if mayFree(n) {
					missing |= want & (NoAlloc | NoPanic | Realtime)
				}
				for _, d := range e.dropsOf(n) {
					missing |= want &^ e.keepsOf(d)
				}
				if part, _, breaks := opaqueDrop(n); part != nil {
					missing |= want & breaks
				}
				if missing != 0 {
					e.c.file = cv.ef.fileOf()
					e.c.errorf(cv.at, "%s is used as %s, whose %s is @%s and takes the %s: %s.%s only borrows it, so the %s is dropped after the call, which does not keep @%s; make the method keep it, or take the effect off the interface",
						n, cv.to, m.Name, markerNames[highest(want)], n, n.Obj.Name(), m.Name, n, markerNames[highest(missing)])
				}
			}
			for i, wp := range m.Sig.Params {
				if i >= len(f.Sig.Params) || wp.Mode != ast.Own || f.Sig.Params[i].Mode != ast.Borrow {
					continue
				}
				pt := f.Sig.Params[i].Type
				missing := Effect(0)
				if mayFree(pt) {
					missing |= want & (NoAlloc | NoPanic | Realtime)
				}
				for _, d := range e.dropsOf(pt) {
					missing |= want &^ e.keepsOf(d)
				}
				if part, _, breaks := opaqueDrop(pt); part != nil {
					missing |= want & breaks
				}
				if missing != 0 {
					e.c.file = cv.ef.fileOf()
					e.c.errorf(cv.at, "%s is used as %s, whose %s is @%s and keeps its %s: %s.%s only borrows it, so the %s is dropped after the call, which does not keep @%s; make the method keep it, or take the effect off the interface",
						n, cv.to, m.Name, markerNames[highest(want)], wp.Type, n.Obj.Name(), m.Name, wp.Type, markerNames[highest(missing)])
				}
			}
		}
	}
}

// fnPtrConv is a function converted to a C function pointer type that
// declares effects: a call through the pointer is taken to keep them,
// so the function must.
type fnPtrConv struct {
	file    string
	at      token.Pos
	fn      *types.Func
	to      types.Type
	effects Effect
}

// fnPtrConversions refuses each function converted to a C function
// pointer type whose effects it does not keep, now that the package's
// are known, and forgets them.
func (e *effectsPass) fnPtrConversions() {
	for _, cv := range e.c.fnPtrConvs {
		if missing := cv.effects &^ e.keepsOf(cv.fn); missing != 0 {
			e.c.file = cv.file
			e.c.errorf(cv.at, "%s is converted to %s, which is @%s, and %s does not keep @%s; make it keep it, or take the effect off the type",
				cv.fn.Name(), cv.to, markerNames[highest(cv.effects&missing)], cv.fn.Name(), markerNames[highest(missing)])
		}
	}
	e.c.fnPtrConvs = nil
}

// derefNamed is the named type t is, or the one a ref t points to.
func derefNamed(t types.Type) (*types.Named, bool) {
	if r, ok := t.(*types.Ref); ok {
		t = r.Elem
	}
	n, ok := t.(*types.Named)
	return n, ok
}

// indirectTrap refuses, under @nopanic and so @realtime, a method
// called through an interface value: the vtable reaches the method's
// own prologue, whose stack check can panic, and the caller's bound,
// counted from the calls it names, does not hold the method's tree
// (#2418). The same call through a type parameter's bound is made per
// instance, of the type's own method, and is not refused. A function
// value is not refused either, though the same holds for it: a
// borrowed fn parameter is transparent (docs/effects.md) and the
// real-time callbacks are built on it, and the function it is given is
// to join the tree at the call that names it (#2418's next step).
func (e *effectsPass) indirectTrap(ef *effectFunc, x *ast.CallExpr, what string) {
	ef.trap(x.At, "calls "+what+", whose stack it does not bound and whose method checks the stack, which can panic",
		"take the value as a type parameter bounded by the interface, [T: I](v: mut T), so that the call is the type's own method, which joins the tree")
}
