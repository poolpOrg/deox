package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// The one implicit conversion (SPEC §3): an array or a List passed to a
// borrowed slice parameter is borrowed as the slice of all of it. A
// slice is a borrow that ends with the call, so the argument only has
// to live that long, which a place and a temporary both do. Nothing
// else converts: not a stored value, not a return, not a mut or own
// parameter. A spawn refuses the slice itself, converted or written.

// sliceElem returns the element type of a value that can be borrowed
// whole as a slice: an array or a List. It is nil for anything else.
func (c *Checker) sliceElem(t types.Type) types.Type {
	if a, ok := types.Underlying(t).(*types.Array); ok {
		return a.Elem
	}
	if c.isList(t) {
		return t.(*types.Named).Args[0]
	}
	return nil
}

// unifyArg unifies a parameter's type with an argument's during
// inference, letting an array or a List stand for a borrowed slice,
// and a mutable raw pointer for an immutable one.
func (c *Checker) unifyArg(p *types.Param, pt, at types.Type, binds map[*types.TypeParam]types.Type) bool {
	if st, ok := pt.(*types.Slice); ok && p.Mode == ast.Borrow {
		if el := c.sliceElem(at); el != nil {
			return types.Unify(st.Elem, el, binds)
		}
	}
	if pp, ok := pt.(*types.Ptr); ok && !pp.Mut {
		// A *mut T is used where a *T is wanted.
		if ap, ok := at.(*types.Ptr); ok && ap.Mut {
			return types.Unify(pp.Elem, ap.Elem, binds)
		}
	}
	if b, ok := at.(*types.Basic); ok && b.Kind == types.UntypedInt && types.IsSecret(pt) {
		// A constant where a Secret[T] is wanted binds nothing: T comes
		// from the other arguments, and the constant takes the secret's
		// type, as a constant takes a T's.
		return true
	}
	return types.Unify(pt, at, binds)
}

// sliceArg reports whether op, the argument of a borrowed parameter of
// type want, is an array or a List where a slice of its elements is
// wanted. It returns the argument as the backends see it, x[..], which
// is what the call would have had to spell, or nil.
func (c *Checker) sliceArg(op *operand, want types.Type) ast.Expr {
	st, ok := want.(*types.Slice)
	if !ok || op.mode != value || op.expr == nil {
		return nil
	}
	el := c.sliceElem(op.typ)
	if el == nil || !types.Identical(el, st.Elem) {
		return nil
	}
	whole := &ast.IndexExpr{At: op.pos, X: op.expr, Index: []ast.Expr{&ast.RangeExpr{At: op.pos}}}
	c.info.Types[whole] = st
	c.info.Borrowed[whole] = true
	c.info.Lent[whole] = LentYes
	return whole
}

// sliceHint completes the error for an array or a List used as a slice
// where nothing converts it: the slice is written out.
func (c *Checker) sliceHint(op *operand, want types.Type) string {
	st, ok := want.(*types.Slice)
	if !ok || op.typ == nil {
		return ""
	}
	if el := c.sliceElem(op.typ); el == nil || !types.Identical(el, st.Elem) {
		return ""
	}
	return "; only an argument to a borrowed parameter becomes a slice by itself: write x[..] to borrow one here"
}
