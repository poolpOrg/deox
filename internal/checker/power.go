package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// power checks x ** y (SPEC §4.3), which has three meanings: on an
// integer the power that traps, T.pow(x, y); on a float the library's
// pow, a call at run time; on a type of the program's own its method
// fn (x: T) pow(n: u64) -> T. Each is checked and compiled as that call,
// recorded in OpCalls, as userOperator does for a + b.
func (c *Checker) power(e *ast.BinaryExpr, want types.Type) *operand {
	before := c.snapshot()
	x := c.valueExpr(e.X, want, "base")
	y := c.valueExpr(e.Y, nil, "exponent")
	if x.mode == invalid || y.mode == invalid {
		return c.invalidOp(e.At)
	}
	written := secretText(e)
	xs, ys := secretText(e.X), secretText(e.Y)
	if _, ok := types.Underlying(y.typ).(*types.Ptr); ok {
		// a**p was a product with a dereference before ** was a token.
		c.errorf(e.At, "%s is a power, and %s is a pointer; for %s times what %s points to, write %s * *%s", written, ys, xs, ys, xs, ys)
		return c.invalidOp(e.At)
	}
	if types.IsSecret(x.typ) || types.IsSecret(y.typ) {
		c.errorf(e.At, "%s is a loop over the exponent's bits, a branch on a secret; multiply with wrapping_mul", written)
		return c.invalidOp(e.At)
	}
	t := powerType(x, y, want)
	if types.HasUnit(t) {
		c.errorf(e.At, "%s would keep the unit of %s, which a power changes; multiply, %s * %s", written, xs, xs, xs)
		return c.invalidOp(e.At)
	}
	switch {
	case types.IsInteger(t), isFloat(t):
		if b := types.Underlying(t).(*types.Basic); b.IsHalf() {
			c.errorf(e.At, "%s is not defined on %s, which computes through f32; convert, (%s as f32) ** (%s as f32)", written, t, xs, ys)
			return c.invalidOp(e.At)
		}
	case scaledType(x.typ):
		return c.userPower(e, x, y, before, want)
	default:
		c.errorf(e.At, "cannot raise %s to a power: ** is defined on integers, floats and a type with a method fn (x: T) pow(n: u64) -> T", x.typ)
		return c.invalidOp(e.At)
	}
	c.restore(before)
	call := &ast.CallExpr{At: e.At, Fun: &ast.TypeExpr{T: &ast.NamedType{At: e.At, Path: strings.Split(t.String(), ".")}}, End: e.At,
		Args: []*ast.Arg{{At: e.X.Pos(), Value: e.X}, {At: e.Y.Pos(), Value: e.Y}}}
	c.info.OpCalls[e] = call
	if types.IsInteger(t) {
		if !c.u64Exponent(e, y) {
			return c.invalidOp(e.At)
		}
		op := c.intOp(&operand{mode: convfn, typ: t, conv: "pow", pos: e.At}, call)
		c.info.Types[call] = op.typ
		return op
	}
	// A float: both of the one type, a constant taking it.
	for _, a := range []ast.Expr{e.X, e.Y} {
		o := c.valueExpr(a, t, "operand")
		if o.mode == invalid {
			return o
		}
		if !o.isUntyped() && !types.Identical(o.typ, t) {
			c.errorf(o.pos, "%s needs both operands of one float type, and %s is %s, not %s; convert it, %s as %s", written, secretText(a), o.typ, t, secretText(a), t)
			return c.invalidOp(e.At)
		}
		c.assignTo(o, t, "operand of "+written, o.pos)
		if o.isUntyped() {
			c.recordType(o, t)
		}
	}
	c.info.Calls[call] = &CallInfo{Kind: CallBuiltin, Builtin: "pow", ConvType: t, Args: []ast.Expr{e.X, e.Y}}
	c.info.Types[call] = t
	return &operand{mode: value, typ: t, pos: e.At}
}

// powerType is the type x ** y is computed in: the base's, or for a
// constant base the type wanted, or a float's when either is one.
func powerType(x, y *operand, want types.Type) types.Type {
	if !x.isUntyped() {
		return x.typ
	}
	if want != nil && types.IsNumeric(want) {
		if _, param := want.(*types.TypeParam); !param {
			return want
		}
	}
	xb := x.typ.(*types.Basic)
	switch {
	case !y.isUntyped() && isFloat(y.typ):
		return y.typ
	case xb.Kind == types.UntypedFloat || (y.isUntyped() && y.typ.(*types.Basic).Kind == types.UntypedFloat):
		return types.Typ[types.Float]
	}
	return types.Typ[types.Int]
}

func isFloat(t types.Type) bool {
	b, ok := types.Underlying(t).(*types.Basic)
	return ok && b.IsFloat() && !b.IsUntyped()
}

// u64Exponent requires the exponent of x ** n to be a u64, or a constant
// that is one, and says what to write for another integer.
func (c *Checker) u64Exponent(e *ast.BinaryExpr, y *operand) bool {
	if y.isUntyped() || types.Identical(y.typ, types.Typ[types.U64]) {
		return true
	}
	ys := secretText(e.Y)
	if _, bin := e.Y.(*ast.BinaryExpr); bin {
		ys = "(" + ys + ")"
	}
	if types.IsInteger(y.typ) {
		c.errorf(y.pos, "the exponent of %s is a u64, not %s; convert it, %s ** %s as u64, which traps on a negative %s", secretText(e), y.typ, secretText(e.X), ys, ys)
	} else {
		c.errorf(y.pos, "the exponent of %s is a u64, not %s", secretText(e), y.typ)
	}
	return false
}

// userPower checks x ** n on a type of the program's own as the call
// x.pow(n) of its method in the one shape: the receiver borrowed, n a
// u64, no type parameter, and a new value of the type returned.
func (c *Checker) userPower(e *ast.BinaryExpr, x, y *operand, before moveState, want types.Type) *operand {
	t := x.typ
	shape := fmt.Sprintf("fn (x: %s) pow(n: u64) -> %s", t, t)
	m := c.lookupMethod(t, "pow")
	if m == nil || m.fn == nil || m.dynamic || m.sig == nil {
		c.errorf(e.At, "%s has no pow(n: u64), which ** calls; a method %s defines x ** n on it", t, shape)
		return c.invalidOp(e.At)
	}
	sig := m.sig
	if sig.Recv == nil || sig.Recv.Mode != ast.Borrow || len(sig.TypeParams) != 0 || len(sig.Params) != 1 ||
		sig.Params[0].Mode != ast.Borrow || !types.Identical(sig.Params[0].Type, types.Typ[types.U64]) ||
		sig.Result == nil || sig.ResultBorrow || !types.Identical(sig.Result, t) {
		c.errorf(e.At, "%s has a method pow, declared at %s, that ** cannot call: the method behind x ** n is %s, its receiver borrowed, its result a new value; call this one by name", t, m.fn.Pos(), shape)
		return c.invalidOp(e.At)
	}
	if !c.u64Exponent(e, y) {
		return c.invalidOp(e.At)
	}
	c.restore(before)
	call := &ast.CallExpr{At: e.At, Fun: &ast.SelectorExpr{At: e.At, X: e.X, Sel: "pow"}, End: e.At,
		Args: []*ast.Arg{{At: e.Y.Pos(), Value: e.Y}}}
	c.info.OpCalls[e] = call
	return c.expr(call, want)
}
