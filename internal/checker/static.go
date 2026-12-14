package checker

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// Functions an interface asks a type to declare on itself:
//
//	interface Decode { fn Self.decode(raw: json.Value) -> Result[Self, Error] }
//
// A type satisfies it with fn T.decode(...), and generic code calls it on
// a type parameter, T.decode(raw), or on a field's type in a fields loop,
// f.type.decode(raw). Nothing is dispatched at run time: the call is to
// the function of the type T is bound to in each instance.

// interfaceStatic reads `fn Self.name(...)` in an interface.
func (c *Checker) interfaceStatic(it *types.Interface, m *ast.FuncDecl, scope *types.Scope) {
	if it.Self == nil {
		it.Self = &types.TypeParam{Name: "Self", Index: -1}
	}
	if m.Receiver != nil {
		c.errorf(m.Receiver.At, "fn Self.%s is declared on the type and takes no receiver; remove %s, or make it a method: fn %s(%s, ...)", m.Name, m.Receiver.Mode, m.Name, m.Receiver.Mode)
	}
	inner := types.NewScope(scope)
	tn := types.NewTypeName("Self", m.At, nil)
	tn.Type = it.Self
	inner.Insert("Self", tn)
	sig := c.signatureOf(m, inner, nil)
	c.paramForms(nil, nil, m, sig, "an interface function")
	if it.Static(m.Name) != nil || it.Lookup(m.Name) != nil {
		c.errorf(m.At, "%s is declared twice in the interface", m.Name)
		return
	}
	it.Statics = append(it.Statics, &types.Method{Name: m.Name, Sig: sig})
}

// hasStatic reports whether t declares the function m of it, with the
// signature m has once Self is t.
func (c *Checker) hasStatic(t types.Type, it *types.Interface, m *types.Method) (string, bool) {
	n, ok := t.(*types.Named)
	if !ok {
		return fmt.Sprintf("it is not a declared type, and so has no function %s", m.Name), false
	}
	fn := n.AssocFunc(m.Name)
	if fn == nil {
		return fmt.Sprintf("it has no function %s; declare fn %s.%s", m.Name, n.Obj.Name(), m.Name), false
	}
	if fn.Sig == nil {
		return "", true // its declaration has its own error
	}
	c.ensureModes(fn)
	have := fn.Sig
	if len(have.TypeParams) != len(n.Args) {
		return fmt.Sprintf("its function %s has type parameters of its own, and the interface's has none", m.Name), false
	}
	if len(n.Args) > 0 {
		binds := map[*types.TypeParam]types.Type{}
		for i, a := range n.Args {
			binds[have.TypeParams[i]] = a
		}
		have = types.Subst(have, binds).(*types.Signature)
	}
	want := types.Subst(m.Sig, map[*types.TypeParam]types.Type{it.Self: t}).(*types.Signature)
	wrong := fmt.Sprintf("its function %s.%s has the wrong type: %s, the interface wants %s", n.Obj.Name(), m.Name, have, want)
	if len(want.Params) != len(have.Params) {
		return wrong, false
	}
	binds := map[*types.TypeParam]types.Type{}
	for i := range want.Params {
		if !types.Unify(want.Params[i].Type, have.Params[i].Type, binds) {
			return wrong, false
		}
		if why := modeFits(want.Params[i], have.Params[i], "function"); why != "" {
			return wrong + "; " + why, false
		}
	}
	if (want.Result == nil) != (have.Result == nil) || (want.Result != nil && !types.Unify(want.Result, have.Result, binds)) || want.ResultBorrow != have.ResultBorrow {
		return wrong, false
	}
	return "", true
}

// staticRef resolves T.name, T a type parameter one of whose interface
// bounds asks for fn Self.name: the function, Self being T.
func (c *Checker) staticRef(tp *types.TypeParam, e *ast.SelectorExpr) *operand {
	for _, b := range tp.InterfaceBounds() {
		it, ok := b.Underlying().(*types.Interface)
		if !ok {
			continue
		}
		m := it.Static(e.Sel)
		if m == nil {
			continue
		}
		sig := types.Subst(m.Sig, map[*types.TypeParam]types.Type{it.Self: tp}).(*types.Signature)
		return &operand{mode: funcref, sig: sig, typ: sig, pos: e.At, static: &StaticRef{Of: tp, Name: e.Sel}}
	}
	if (e.Sel == "zero" || e.Sel == "one") && types.IsRingParam(tp, false) {
		// A ring's T.zero() and T.one(): a number's are the constants,
		// a type of the program's own declares them (ring.go).
		sig := &types.Signature{Result: tp}
		return &operand{mode: funcref, sig: sig, typ: sig, pos: e.At, static: &StaticRef{Of: tp, Name: e.Sel}}
	}
	return nil
}
