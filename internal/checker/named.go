package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// Named types over something other than a number (SPEC §3.3): T(x)
// converts between a named type and the type it is declared over, in
// both directions, and a tuple or array literal takes a named type
// wanted of it the way a numeric literal takes a named number.

// literalType is the type of a tuple or array literal of type got where
// want is wanted: want itself when it is a named type over got. Only a
// literal adapts; a value that already has the unnamed type is
// converted explicitly.
func literalType(want, got types.Type) types.Type {
	if n, ok := want.(*types.Named); ok && types.Identical(types.Underlying(n), got) {
		return want
	}
	return got
}

// literalAdapts reports whether op is a string, bool or function literal that
// may stand where the named type want is wanted, as a numeric literal
// may: want is declared over the literal's type.
func literalAdapts(op *operand, want types.Type) bool {
	e := op.expr
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	switch e.(type) {
	case *ast.BasicLit, *ast.FString, *ast.FuncLit:
	default:
		return false
	}
	_, named := want.(*types.Named)
	return named && op.typ != nil && types.Identical(types.Underlying(want), op.typ)
}

// literalForNamed reports whether op, an argument of an inferred
// generic call, is a literal written for a parameter whose type pt is a
// named type: it is of that type (SPEC §3.3, "a literal adapts") as in
// a call whose type arguments are written, and the argument check gives
// it the type once they are known (#2169); what such a literal says of
// a KT[T]'s T, and when the type wanted of the result says it, is
// callSig's. A value that has a type already does not adapt, inferred
// or not.
func literalForNamed(pt types.Type, op *operand) bool {
	return declaredOver(pt) != nil && op.mode == value && op.typ != nil && adaptingLit(op.expr)
}

// adaptingLit reports whether e is written as a literal that takes a
// named type wanted of it (SPEC §3.3): a number, a string, an f-string,
// a bool, a closure, or a tuple or array literal.
func adaptingLit(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.UnaryExpr:
			if numberLit(x) != nil {
				return true
			}
			return false
		case *ast.BasicLit, *ast.FString, *ast.FuncLit:
			return true
		case *ast.TupleLit, *ast.ArrayLit:
			return isCompositeLit(x)
		}
		return false
	}
}

// declaredOver is the type a `type T = U` declaration names: U, or nil
// for a struct, an enum, an interface or anything that is not such a
// named type.
func declaredOver(t types.Type) types.Type {
	n, ok := t.(*types.Named)
	if !ok {
		return nil
	}
	u := n.Underlying()
	switch u.(type) {
	case nil, *types.Struct, *types.Enum, *types.Interface, *types.Opaque:
		return nil
	}
	return u
}

// convertible reports whether T(x) is a conversion between a named
// type and the type it is declared over, or between two named types
// declared over the same one: nothing changes but the name.
func convertible(to, from types.Type) bool {
	dt, df := declaredOver(to), declaredOver(from)
	switch {
	case dt != nil && (types.Identical(dt, from) || types.Identical(to, from)):
		return true
	case dt != nil && df != nil && types.Identical(dt, df):
		return true
	case df != nil && types.Identical(df, to):
		return true
	}
	return false
}

// sliceView reports whether x as T views a slice as a slice of its
// elements' other name: a []float as a []f64 or a []int as a []i64,
// either way, the elements with one unit or none (SPEC §4.4). The two
// are one layout, so nothing is copied.
func sliceView(to, from types.Type) bool {
	ts, ok1 := to.(*types.Slice)
	fs, ok2 := from.(*types.Slice)
	if !ok1 || !ok2 {
		return false
	}
	tb, ok1 := narrowed(ts.Elem).(*types.Basic)
	fb, ok2 := narrowed(fs.Elem).(*types.Basic)
	if !ok1 || !ok2 || !tb.Unit.Equal(fb.Unit) {
		return false
	}
	pair := func(a, b types.BasicKind) bool {
		return (tb.Kind == a && fb.Kind == b) || (tb.Kind == b && fb.Kind == a)
	}
	return pair(types.Float, types.F64) || pair(types.Int, types.I64)
}

// narrowed is t, or the type an arm of a match type fixes it as when
// t is the type parameter matched: in the arm `float =>` of a match
// type T, a []T is a []float, and is viewed as one.
func narrowed(t types.Type) types.Type {
	if p, ok := t.(*types.TypeParam); ok && p.Narrow != nil {
		return p.Narrow
	}
	return t
}

// sliceViewHint says why x as T, between two slices, is not a view,
// and what is; "" when either is not a slice.
func sliceViewHint(to, from types.Type) string {
	ts, ok1 := to.(*types.Slice)
	fs, ok2 := from.(*types.Slice)
	if ok1 && !ok2 {
		if n, ok := from.(*types.Named); ok && len(n.Args) == 1 && sliceView(to, &types.Slice{Elem: n.Args[0]}) {
			return "a view is taken of a slice; view the whole of it first, x[..] as " + to.String()
		}
	}
	if !ok1 || !ok2 {
		return ""
	}
	for _, side := range []types.Type{fs.Elem, ts.Elem} {
		if p, ok := side.(*types.TypeParam); ok && p.Narrow == nil {
			return "a []" + p.Name + " is viewed where " + p.Name + " is one type: in an arm of match type " + p.Name + " that names it alone, float => ... x as []f64"
		}
	}
	if tb, ok := narrowed(ts.Elem).(*types.Basic); ok {
		if fb, ok := narrowed(fs.Elem).(*types.Basic); ok && (tb.Kind == fb.Kind || sliceView(&types.Slice{Elem: types.Typ[tb.Kind]}, &types.Slice{Elem: types.Typ[fb.Kind]})) {
			return "the elements' units differ, and a view changes no element; convert the elements one by one"
		}
	}
	return "a slice is viewed as another only between []float and []f64 and between []int and []i64, which are one layout; convert the elements one by one into a new list"
}

// namedConversion handles T(x) for a T that is not a number: the value
// keeps its representation and takes the other name. It moves x.
func (c *Checker) namedConversion(callee *operand, e *ast.CallExpr) *operand {
	t := callee.typ
	// A literal argument is typed as what T is declared over.
	hint := declaredOver(t)
	x := c.valueExpr(e.Args[0].Value, hint, "conversion")
	if x.mode == invalid {
		return x
	}
	if t == types.Typ[types.Invalid] {
		// The type is refused already, as x as size is: once is enough.
		return c.invalidOp(e.At)
	}
	if x.isUntyped() {
		x.typ = c.assignTo(x, hint, "conversion", x.pos)
	}
	if sliceView(t, x.typ) {
		// The same elements under their other name: x is not moved,
		// and the view is as mutable as x is, so that &(x as []f64)
		// is to x what &x[..] is.
		c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: t, Args: []ast.Expr{e.Args[0].Value}, Conv: "view"}
		v := *x
		v.typ = t
		v.pos = e.At
		if _, ok := unparen(e.Args[0].Value).(*ast.Ident); !ok {
			// &(x as []f64) is taken of a slice that has a name: a
			// view of a view, xs[a..b] as []f64, is read only.
			v.place = false
		}
		return &v
	}
	if !convertible(t, x.typ) {
		switch {
		case sliceViewHint(t, x.typ) != "":
			c.errorf(e.At, "cannot convert %s to %s: %s", x.typ, t, sliceViewHint(t, x.typ))
		case isEnumType(t) && types.IsInteger(x.typ):
			c.errorf(e.At, "cannot convert to %s; write %s.from_ordinal(n), which is None when n is not a variant's ordinal, or name the variant", t, t)
		case isBool(t) && hint == nil && (types.IsNumeric(x.typ) || isRuneType(x.typ)):
			c.errorf(e.At, "cannot convert %s to bool: a number is not a truth value; write the comparison, x != 0", x.typ)
		case hint != nil:
			c.errorf(e.At, "cannot convert %s to %s: x as %s takes a value of the type %s is declared over, %s", x.typ, t, t, t, hint)
		case isStructType(t):
			c.errorf(e.At, "cannot convert %s to %s; a struct is built from its fields: %s{ ... }", x.typ, t, t)
		default:
			c.errorf(e.At, "cannot convert %s to %s; x as %s converts a number, or a named type declared over %s", x.typ, t, t, t)
			c.needsConversion(t, x.typ)
		}
		return c.invalidOp(e.At)
	}
	c.consume(x, "convert")
	c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: t, Args: []ast.Expr{e.Args[0].Value}, Conv: "rename"}
	return &operand{mode: value, typ: t, pos: e.At}
}

// tupleType reads a parenthesised list of types written where an
// expression is parsed, as in (int, string)(p); nil when an element is
// not a type.
func (c *Checker) tupleType(e ast.Expr) types.Type {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	tl, ok := e.(*ast.TupleLit)
	if !ok || len(tl.Elems) < 2 {
		return nil
	}
	for _, el := range tl.Elems {
		if !c.namesType(el) {
			return nil
		}
	}
	return c.typeArg(tl)
}

// namesType reports whether an expression is a type, without checking
// it: a type's name, a generic type with its arguments, or a tuple of
// such.
func (c *Checker) namesType(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.TypeExpr:
		return true
	case *ast.ParenExpr:
		return c.namesType(x.X)
	case *ast.TryExpr:
		return c.namesType(x.X)
	case *ast.TupleLit:
		for _, el := range x.Elems {
			if !c.namesType(el) {
				return false
			}
		}
		return len(x.Elems) > 0
	case *ast.Ident:
		_, ok := c.fn.scope.Lookup(x.Name).(*types.TypeName)
		return ok
	case *ast.IndexExpr:
		return c.namesType(x.X)
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		if !ok {
			return false
		}
		pn, ok := c.fn.scope.Lookup(id.Name).(*types.PkgName)
		if !ok || pn.Pkg == nil || pn.Pkg.Scope == nil {
			return false
		}
		_, ok = pn.Pkg.Scope.LookupLocal(x.Sel).(*types.TypeName)
		return ok
	}
	return false
}

// isStructType reports whether t is a struct.
func isStructType(t types.Type) bool {
	_, ok := types.Underlying(t).(*types.Struct)
	return ok
}

// literalBinds binds, from op, a literal written for a parameter of the
// named type pt (literalForNamed), the type parameters pt's declared-
// over type mentions that are still open: (7, 8) for a PairOf[T]
// declared over (T, int) binds T to int, as it does for a parameter
// (T, int) (#2169). Nothing is bound when the two do not unify, (1, 2)
// for a (T, u8) among them, nor to a type that still has a parameter
// in it, which an untyped closure's T is: the call cannot infer T then.
func (c *Checker) literalBinds(pt types.Type, op *operand, binds map[*types.TypeParam]types.Type) {
	over := declaredOver(pt)
	if over == nil || op.isUntyped() {
		return
	}
	// A bind that still has a parameter in it, T to T from an untyped
	// closure typed before T was known, is left out: it says nothing,
	// and Unify would chase it for ever (#2172).
	try := map[*types.TypeParam]types.Type{}
	for k, v := range binds {
		if !c.hasFreeParam(v) {
			try[k] = v
		}
	}
	if !types.Unify(over, op.typ, try) {
		return
	}
	for k, v := range try {
		if _, had := binds[k]; !had && !c.hasFreeParam(v) {
			binds[k] = v
		}
	}
}
