package checker

import (
	"math/big"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/token"
	"github.com/poolpOrg/aljunalang/internal/types"
)

// Enum ordinals (SPEC §3.2): a payload-free enum numbers its variants in
// declaration order. int(e) reads the number, E.from_ordinal(n) goes
// back, E.count() is how many there are.

// EnumOp reports whether name is one of the operations a payload-free
// enum type carries: from_ordinal or count.
func EnumOp(name string) bool {
	return name == "from_ordinal" || name == "count"
}

// ordinalEnum checks that t may be used for its ordinals at pos and
// returns its enum: every variant payload-free, and not another
// package's @nonexhaustive enum, whose owner has promised no numbering.
func (c *Checker) ordinalEnum(t types.Type, pos token.Pos) (*types.Enum, bool) {
	en, ok := types.Underlying(t).(*types.Enum)
	if !ok {
		return nil, false
	}
	for _, v := range en.Variants {
		if len(v.Fields) > 0 {
			c.errorf(pos, "%s has no ordinals: its variant %s carries a payload, and ordinals are for payload-free enums; match on it instead", t, v.Name)
			return nil, false
		}
	}
	if n, ok := t.(*types.Named); ok {
		if len(n.TypeParams) > 0 && len(n.Args) == 0 {
			c.errorf(pos, "%s is generic; write its type arguments to use its ordinals", t)
			return nil, false
		}
		if n.Origin().Attrs["nonexhaustive"] && !c.sameOwner(n) {
			c.errorf(pos, "%s is @nonexhaustive and its ordinals belong to its package, which may renumber them; use a function that package exports, or match on it", t)
			return nil, false
		}
	}
	return en, true
}

// isEnumType reports whether t is an enum.
func isEnumType(t types.Type) bool {
	_, ok := types.Underlying(t).(*types.Enum)
	return ok
}

// ordinalConversion checks to(x) for an enum x: to must be an integer
// type that holds every ordinal, which is known here, so nothing is
// left to trap.
func (c *Checker) ordinalConversion(x *operand, to types.Type, e *ast.CallExpr) bool {
	en, ok := c.ordinalEnum(x.typ, x.pos)
	if !ok {
		return false
	}
	b, isBasic := types.Underlying(to).(*types.Basic)
	if !isBasic || !b.IsInteger() {
		c.errorf(x.pos, "cannot convert %s to %s; an enum's ordinal is an integer", x.typ, to)
		return false
	}
	if max := intMax(b); len(en.Variants) > 0 && big.NewInt(int64(len(en.Variants)-1)).Cmp(max) > 0 {
		c.errorf(x.pos, "%s has %d variants and its ordinals do not fit in %s, which holds up to %s; convert to a wider type", x.typ, len(en.Variants), to, max)
		return false
	}
	c.info.Calls[e] = &CallInfo{Kind: CallEnumOp, ConvType: to, Args: []ast.Expr{e.Args[0].Value}, Conv: "ordinal"}
	return true
}

// intMax is the largest value of an integer type.
func intMax(b *types.Basic) *big.Int {
	bits := uint(64)
	switch b.Kind {
	case types.I8, types.U8:
		bits = 8
	case types.I16, types.U16:
		bits = 16
	case types.I32, types.U32:
		bits = 32
	case types.I128, types.U128:
		bits = 128
	}
	if !b.IsUnsigned() {
		bits--
	}
	max := new(big.Int).Lsh(big.NewInt(1), bits)
	return max.Sub(max, big.NewInt(1))
}

// enumOp handles E.from_ordinal(n) and E.count().
func (c *Checker) enumOp(callee *operand, e *ast.CallExpr) *operand {
	t := callee.typ
	bad := func(format string, args ...any) *operand {
		c.errorf(e.At, format, args...)
		for _, a := range e.Args {
			c.expr(a.Value, nil)
		}
		return c.invalidOp(e.At)
	}
	for _, a := range e.Args {
		if a.Name != "" {
			return bad("%s.%s takes no named arguments", t, callee.conv)
		}
	}
	if callee.conv == "count" {
		if len(e.Args) != 0 {
			return bad("%s.count takes no arguments", t)
		}
		c.info.Calls[e] = &CallInfo{Kind: CallEnumOp, ConvType: t, Conv: "count"}
		return &operand{mode: value, typ: types.Typ[types.Int], pos: e.At}
	}
	if len(e.Args) != 1 {
		return bad("%s.from_ordinal takes one integer", t)
	}
	x := c.valueExpr(e.Args[0].Value, nil, "ordinal")
	if x.mode == invalid {
		return x
	}
	if x.isUntyped() && x.typ.(*types.Basic).Kind == types.UntypedInt {
		c.recordType(x, types.Typ[types.Int])
	}
	if b, ok := types.Underlying(x.typ).(*types.Basic); !ok || !b.IsInteger() || b.IsUntyped() {
		c.errorf(x.pos, "%s.from_ordinal takes an integer, not %s", t, c.describe(x))
		return c.invalidOp(e.At)
	}
	c.info.Calls[e] = &CallInfo{Kind: CallEnumOp, ConvType: t, Args: []ast.Expr{e.Args[0].Value}, Conv: "from_ordinal"}
	return &operand{mode: value, typ: c.optionType.Instantiate([]types.Type{t}), pos: e.At}
}
