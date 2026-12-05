package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// Compile-time reflection in the evaluator (docs/reflection.md): a
// fields loop and a variants loop run once per field or variant of the
// type bound in the frame, as cgen unrolls them, each round binding the
// field's type parameter in the frame; f.name, f.index, f.tag(KEY),
// f.get(v), v.name and v.index read the round at hand, and a match type
// f.type takes the arm the field's type is for.

// evalRound is the field or the variant a round of a loop is about.
type evalRound struct {
	field   *types.Field
	variant *types.Variant
	index   int
}

// fieldsFor runs `for f in fields[T]` over the struct T is bound to.
func (ev *evaluator) fieldsFor(s *ast.ForStmt, it *IterInfo) {
	h := it.Elem.(*types.FieldHandle)
	if h.Variant != nil {
		ev.fail(s, "a loop over the fields of a variant is not evaluated at build time yet")
		return
	}
	fields, ok := types.VisibleFields(ev.subst(h.Of), h.Of.FieldsBound().Pkg)
	if !ok {
		ev.fail(s, "a fields loop over a type that is not a struct")
		return
	}
	handle := ev.info.Defs[s.Pattern]
	fr := ev.frame()
	saved := fr.binds
	defer func() { fr.binds = saved; delete(ev.rounds, handle) }()
	for i, f := range fields {
		binds := map[*types.TypeParam]types.Type{}
		for tp, t := range saved {
			binds[tp] = t
		}
		types.Unify(h.Elem, f.Type, binds)
		fr.binds = binds
		ev.rounds[handle] = &evalRound{field: f, index: i}
		if !ev.step(s) {
			return
		}
		ev.block(s.Body)
		if ev.loopDone(s.Label) {
			return
		}
	}
}

// variantsFor runs `for v in variants[T]` over the enum T is bound to.
func (ev *evaluator) variantsFor(s *ast.ForStmt, it *IterInfo) {
	h := it.Elem.(*types.VariantHandle)
	vs, ok := types.EnumVariants(ev.subst(h.Of))
	if !ok {
		ev.fail(s, "a variants loop over a type that is not an enum")
		return
	}
	handle := ev.info.Defs[s.Pattern]
	defer delete(ev.rounds, handle)
	for i, v := range vs {
		ev.rounds[handle] = &evalRound{variant: v, index: i}
		if !ev.step(s) {
			return
		}
		ev.block(s.Body)
		if ev.loopDone(s.Label) {
			return
		}
	}
}

// round is the round of the loop whose handle is h.
func (ev *evaluator) round(n ast.Node, h *types.Var) *evalRound {
	r := ev.rounds[h]
	if r == nil {
		ev.fail(n, "%s outside the round of its loop", h.Name())
	}
	return r
}

// fieldOp is f.name, f.index, f.tag(KEY) or f.get(v).
func (ev *evaluator) fieldOp(e ast.Expr, op *FieldOp) *Value {
	r := ev.round(e, op.Handle)
	if r == nil {
		return nil
	}
	switch op.Op {
	case "name":
		return &Value{S: r.field.Name}
	case "index":
		return &Value{Bits: uint64(r.index)}
	case "tag":
		if t, ok := r.field.Tag(op.Key); ok {
			return ev.optValue(e, &Value{S: t})
		}
		return ev.optValue(e, nil)
	case "get":
		v := ev.expr(op.Arg, nil)
		if v == nil {
			return nil
		}
		if r.index >= len(v.Elems) {
			return ev.fail(e, "f.get of a value that is not the loop's struct")
		}
		return v.Elems[r.index]
	}
	return ev.fail(e, "f.%s is not evaluated at build time yet", op.Op)
}

// optValue is the Option that e is, Some(payload), or None when payload
// is nil, with the tag the prelude declares for that variant: no order
// of Option's variants is assumed.
func (ev *evaluator) optValue(e ast.Expr, payload *Value) *Value {
	name := "None"
	if payload != nil {
		name = "Some"
	}
	tag := map[string]int{"Some": 0, "None": 1}[name]
	if en, ok := types.Underlying(ev.typeOf(e, nil)).(*types.Enum); ok {
		for _, v := range en.Variants {
			if v.Name == name {
				tag = v.Index
			}
		}
	}
	if payload == nil {
		return &Value{Tag: tag}
	}
	return &Value{Tag: tag, Elems: []*Value{payload}}
}

// variantOp is v.name, v.index or v.tag(KEY).
func (ev *evaluator) variantOp(e ast.Expr, op *VariantOp) *Value {
	r := ev.round(e, op.Handle)
	if r == nil {
		return nil
	}
	switch op.Op {
	case "name":
		return &Value{S: r.variant.Name}
	case "index":
		return &Value{Bits: uint64(r.index)}
	case "tag":
		if t, ok := r.variant.Tag(op.Key); ok {
			return ev.optValue(e, &Value{S: t})
		}
		return ev.optValue(e, nil)
	}
	return ev.fail(e, "v.%s is not evaluated at build time yet", op.Op)
}

// matchType is `match type f.type`: the first arm whose types the field
// of the round is or satisfies, with the arm's type parameters bound.
func (ev *evaluator) matchType(x *ast.MatchExpr) *Value {
	mi := ev.info.MatchTypes[x]
	if mi == nil {
		return ev.fail(x, "this match type is not evaluated at build time yet")
	}
	r := ev.round(x, mi.Handle)
	if r == nil {
		return nil
	}
	if r.field == nil {
		return ev.fail(x, "a match type outside a fields loop")
	}
	ft := r.field.Type
	for i, arm := range mi.Arms {
		pick := arm.Types == nil
		for _, t := range arm.Types {
			pick = pick || types.Satisfies(ft, ev.subst(t))
		}
		if !pick {
			continue
		}
		fr := ev.frame()
		saved := fr.binds
		if arm.Elem != nil {
			binds := map[*types.TypeParam]types.Type{}
			for k, v := range saved {
				binds[k] = v
			}
			types.Unify(arm.Elem, ft, binds)
			fr.binds = binds
		}
		defer func() { fr.binds = saved }()
		body := x.Arms[i].Body
		if b, ok := body.(*ast.BlockExpr); ok {
			return ev.blockValue(b.Block)
		}
		return ev.expr(body, ev.typeOf(x, nil))
	}
	return ev.fail(x, "no arm of the match type is for %s", ft)
}
