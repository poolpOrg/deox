package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Compile-time reflection over enums, step 6 (docs/reflection.md):
// variants[B] bounds an enum whose variants' payloads meet B, as
// fields[B] bounds a struct, and `for v in variants[T]` is unrolled per
// variant. A variant handle has v.name, v.index and v.is(x); fields[v]
// walks its payload, each field read with p.get(x), which panics when
// x is another variant; and v{ for p in fields[v] { p: value } } makes
// the variant, as a literal a loop fills makes a struct.

// VariantOp is a use of a variant handle: v.name, v.index, v.is(x) or
// v.tag(KEY).
type VariantOp struct {
	Op     string     // "name", "index", "is" or "tag"
	Handle *types.Var // v
	Arg    ast.Expr   // x, for is
	Key    string     // KEY, for tag
	Type   types.Type // Option[string], for tag
}

// checkVariantsArg checks a type argument against a variants[...] bound:
// an enum each of whose variants' fields meets an alternative.
func (c *Checker) checkVariantsArg(tp *types.TypeParam, fb *types.FieldsBound, arg types.Type, pos token.Pos) {
	vs, ok := types.EnumVariants(arg)
	if !ok {
		c.errorf(pos, "%s is not an enum, and %s asks %s to be one", arg, fb, tp.Name)
		return
	}
	for _, v := range vs {
		for _, f := range types.PayloadFields(v) {
			why := ""
			met := false
			for _, alt := range fb.Alts {
				missing, ok := c.meets(f.Type, alt)
				if ok {
					met = true
					break
				}
				if why == "" {
					why = missing
				}
			}
			if !met && len(fb.Alts) > 0 {
				if len(fb.Alts) > 1 {
					why = "it is none of them"
				}
				c.errorf(pos, "%s does not satisfy %s, which %s asks of it: variant %s holds %s, a %s, and %s", arg, fb, tp.Name, v.Name, f.Name, f.Type, why)
			}
		}
	}
}

// variantsFor checks `for v in variants[T]`.
func (c *Checker) variantsFor(s *ast.ForStmt, ix *ast.IndexExpr) {
	var handle *types.VariantHandle
	if len(ix.Index) != 1 {
		c.errorf(ix.At, "variants[...] takes one type: for v in variants[T]")
	} else if t := c.typeArg(ix.Index[0]); t != types.Typ[types.Invalid] {
		tp, ok := t.(*types.TypeParam)
		switch {
		case !ok:
			c.errorf(ix.Index[0].Pos(), "for v in variants[T] walks the variants of a type parameter, and %s is not one; match on an enum you know", t)
		case tp.FieldsBound() == nil || !tp.FieldsBound().Enum:
			c.errorf(ix.Index[0].Pos(), "%s has no variants[...] bound, which says it is an enum and what its variants hold; bound it: [%s: variants[formattable]]", tp.Name, tp.Name)
		default:
			handle = &types.VariantHandle{Of: tp}
		}
	}
	loop := c.enterLoop(s.Label)
	c.pushScope()
	bp, isBind := s.Pattern.(*ast.BindPat)
	switch {
	case handle == nil:
		c.declarePatternInvalid(s.Pattern)
	case !isBind:
		c.errorf(s.Pattern.Pos(), "for ... in variants[T] binds one name, the variant: for v in variants[T]")
		c.declarePatternInvalid(s.Pattern)
	default:
		c.info.Iters[s] = &IterInfo{Kind: IterVariants, Elem: handle}
		c.pattern(bp, handle, false, nil)
	}
	c.block(s.Body, c.fn.scope)
	c.popScope()
	c.exitLoop(loop, true)
}

// variantHandle returns the handle variable e names, when it is one.
func (c *Checker) variantHandle(e ast.Node) (*types.Var, *types.VariantHandle) {
	var name string
	var id *ast.Ident
	switch x := e.(type) {
	case *ast.Ident:
		name, id = x.Name, x
	case *ast.NamedType:
		if len(x.Path) != 1 || len(x.Args) > 0 {
			return nil, nil
		}
		name = x.Path[0]
	default:
		return nil, nil
	}
	if c.fn == nil {
		return nil, nil
	}
	v, ok := c.fn.scope.Lookup(name).(*types.Var)
	if !ok {
		return nil, nil
	}
	h, ok := v.Type.(*types.VariantHandle)
	if !ok {
		return nil, nil
	}
	if id != nil {
		c.info.Uses[id] = v
		c.noteUse(v)
	}
	return v, h
}

// variantSelector checks v.name and v.index.
func (c *Checker) variantSelector(e *ast.SelectorExpr) (*operand, bool) {
	v, _ := c.variantHandle(e.X)
	if v == nil {
		return nil, false
	}
	if !c.handleHere(v, e.At) {
		return c.invalidOp(e.At), true
	}
	switch e.Sel {
	case "name":
		c.info.VariantOps[e] = &VariantOp{Op: "name", Handle: v}
		return &operand{mode: value, typ: types.Typ[types.String], pos: e.At}, true
	case "index":
		c.info.VariantOps[e] = &VariantOp{Op: "index", Handle: v}
		return &operand{mode: value, typ: types.Typ[types.Size], pos: e.At}, true
	case "is":
		c.errorf(e.At, "%s.is is called: %s.is(x) is whether x is that variant", v.Name(), v.Name())
	case "tag":
		c.errorf(e.At, "%s.tag is called: %s.tag(\"proto\") is the variant's proto tag, if it has one", v.Name(), v.Name())
	default:
		c.errorf(e.At, "a variant handle has name, index, is(x) and tag(key), not %s; its fields are walked with for p in fields[%s]", e.Sel, v.Name())
	}
	return c.invalidOp(e.At), true
}

// variantIs checks v.is(x): whether x, a T, is the round's variant;
// and v.tag(KEY).
func (c *Checker) variantIs(e *ast.CallExpr) (*operand, bool) {
	sel, ok := e.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel != "is" && sel.Sel != "tag" {
		return nil, false
	}
	v, h := c.variantHandle(sel.X)
	if v == nil {
		return nil, false
	}
	if !c.handleHere(v, e.At) {
		return c.invalidOp(e.At), true
	}
	if sel.Sel == "tag" {
		return c.variantTag(e, v), true
	}
	if len(e.Args) != 1 || e.Args[0].Name != "" {
		c.errorf(e.At, "%s.is takes the value it tests: %s.is(x)", v.Name(), v.Name())
		return c.invalidOp(e.At), true
	}
	x := c.valueExpr(e.Args[0].Value, nil, "argument")
	if x.mode == invalid {
		return x, true
	}
	if !types.Identical(x.typ, h.Of) {
		c.errorf(x.pos, "%s is a variant of %s, and this is %s", v.Name(), h.Of.Name, x.typ)
		return c.invalidOp(e.At), true
	}
	c.info.VariantOps[e] = &VariantOp{Op: "is", Handle: v, Arg: e.Args[0].Value}
	return &operand{mode: value, typ: types.Typ[types.Bool], pos: e.At}, true
}

// variantTag checks v.tag(KEY): the value of the round's variant's KEY
// tag, an Option[string] the build fixes, as f.tag(KEY) is a field's.
func (c *Checker) variantTag(e *ast.CallExpr, v *types.Var) *operand {
	key, ok := "", len(e.Args) == 1 && e.Args[0].Name == ""
	if ok {
		key, ok = stringLit(e.Args[0].Value)
	}
	if !ok {
		c.errorf(e.At, "%s.tag takes the key of the tag, a string literal: %s.tag(\"proto\")", v.Name(), v.Name())
		return c.invalidOp(e.At)
	}
	t := c.optionType.Instantiate([]types.Type{types.Typ[types.String]})
	c.info.VariantOps[e] = &VariantOp{Op: "tag", Handle: v, Key: key, Type: t}
	return &operand{mode: value, typ: t, pos: e.At}
}

// variantFillLit checks v{ for p in fields[v] { p: value } }: the round's
// variant, its payload given field by field. A variant without one is
// made by a loop of no rounds.
func (c *Checker) variantFillLit(e *ast.StructLit, v *types.Var, h *types.VariantHandle) *operand {
	s := e.Fill
	if !c.handleHere(v, e.At) {
		return c.invalidOp(e.At)
	}
	ix, ok := c.fieldsLoop(s)
	if !ok || len(ix.Index) != 1 || ix.X.(*ast.Ident).Name != "fields" {
		c.errorf(s.Iter.Pos(), "the loop that makes %s walks its fields: for p in fields[%s]", v.Name(), v.Name())
		return c.invalidOp(e.At)
	}
	if wv, _ := c.variantHandle(ix.Index[0]); wv != v {
		c.errorf(ix.Index[0].Pos(), "the literal makes the variant %s, and the loop walks another; walk fields[%s]", v.Name(), v.Name())
		return c.invalidOp(e.At)
	}
	fill := c.fillCtxOf(s)
	c.fieldsLoop1(s, ix, fill)
	c.info.VariantLits[e] = v
	return &operand{mode: value, typ: h.Of, pos: e.At}
}
