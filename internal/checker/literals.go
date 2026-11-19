package checker

import (
	"strconv"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/token"
	"github.com/poolpOrg/aljunalang/internal/types"
)

// A literal has no type of its own until context gives it one (SPEC
// §4.2). Where the context is the other branch of an if or a match, or
// the other operand of a comparison, the literal has already been
// checked alone and given its default type; these functions give it
// the type the other side turned out to have.

// intConst reads an integer literal as written: decimal, 0x, 0o or 0b,
// with _ separators.
func intConst(lit string) (int64, bool) {
	v, err := strconv.ParseInt(strings.ReplaceAll(lit, "_", ""), 0, 64)
	return v, err == nil
}

// numberLit returns the numeric literal under parentheses and minus
// signs, or nil.
func numberLit(e ast.Expr) *ast.BasicLit {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.UnaryExpr:
			if x.Op == token.SUB {
				e = x.X
				continue
			}
		case *ast.BasicLit:
			if x.Kind == token.INT || x.Kind == token.FLOAT {
				return x
			}
		}
		return nil
	}
}

// retypeLiteral reports whether e, an expression already checked, is a
// literal that can have the type to: a number, or an array or tuple
// literal whose elements can. With apply it records the new types, and
// reports a number that does not fit.
func (c *Checker) retypeLiteral(e ast.Expr, to types.Type, apply bool) bool {
	if e == nil || to == nil {
		return false
	}
	if lit := numberLit(e); lit != nil {
		b, ok := types.Underlying(to).(*types.Basic)
		if !ok || b.IsUntyped() || !b.IsNumeric() || (lit.Kind == token.FLOAT && !b.IsFloat()) {
			return false
		}
		if apply {
			c.checkLiteralFits(e, to)
			for {
				c.info.Types[e] = to
				switch x := e.(type) {
				case *ast.ParenExpr:
					e = x.X
					continue
				case *ast.UnaryExpr:
					e = x.X
					continue
				}
				break
			}
		}
		return true
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		if !c.retypeLiteral(x.X, to, apply) {
			return false
		}
	case *ast.ArrayLit:
		at, ok := types.Underlying(to).(*types.Array)
		if x.Type != nil || !ok || len(x.Elems) == 0 || at.Len != int64(len(x.Elems)) {
			return false
		}
		for _, el := range x.Elems {
			if !c.retypeLiteral(el, at.Elem, apply) {
				return false
			}
		}
	case *ast.TupleLit:
		tt, ok := types.Underlying(to).(*types.Tuple)
		if !ok || len(x.Elems) == 0 || len(tt.Elems) != len(x.Elems) {
			return false
		}
		for i, el := range x.Elems {
			if !c.retypeLiteral(el, tt.Elems[i], apply) {
				return false
			}
		}
	default:
		// Anything else keeps the type it has.
		cur := c.info.Types[e]
		return cur != nil && types.Identical(cur, to)
	}
	if apply {
		c.info.Types[e] = to
	}
	return true
}

// literalTakes reports whether op, one operand of a binary expression
// or one branch of a join, is a literal that takes the other side's
// type t, and gives it that type.
func (c *Checker) literalTakes(op *operand, t types.Type) bool {
	if op.mode != value || op.typ == nil || t == nil || types.Identical(op.typ, t) {
		return false
	}
	if literalAdapts(op, t) {
		op.typ = t
		return true
	}
	lits := c.branchLits(op)
	if len(lits) == 0 {
		return false
	}
	for _, e := range lits {
		if !c.retypeLiteral(e, t, false) {
			return false
		}
	}
	for _, e := range lits {
		c.retypeLiteral(e, t, true)
	}
	op.typ = t
	return true
}

// branchLits returns the expressions whose types op's type came from:
// op's own, or those of the branches joined into it when every one of
// them was a literal.
func (c *Checker) branchLits(op *operand) []ast.Expr {
	if lits, ok := c.joinLits[op]; ok {
		return lits
	}
	if op.expr != nil && isCompositeLit(op.expr) {
		return []ast.Expr{op.expr}
	}
	return nil
}

// isCompositeLit reports whether e is an array or tuple literal, which
// is what a join may still retype; a bare number is still untyped when
// branches are joined and needs no help.
func isCompositeLit(e ast.Expr) bool {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	switch x := e.(type) {
	case *ast.ArrayLit:
		return x.Type == nil
	case *ast.TupleLit:
		return len(x.Elems) > 0
	}
	return false
}

// joinedLits records on the result of a join the literals its type came
// from, so that a later branch with a type of its own can still give
// them that type: `[0, 0]` twice and then a `[2]u8`.
func (c *Checker) joinedLits(r, a, b *operand) {
	la, lb := c.branchLits(a), c.branchLits(b)
	delete(c.joinLits, a)
	delete(c.joinLits, b)
	// A branch that never yields, such as a return, decides nothing.
	if (len(la) == 0 && !isNever(a.typ)) || (len(lb) == 0 && !isNever(b.typ)) || len(la)+len(lb) == 0 {
		return
	}
	if c.joinLits == nil {
		c.joinLits = map[*operand][]ast.Expr{}
	}
	c.joinLits[r] = append(append([]ast.Expr{}, la...), lb...)
}
