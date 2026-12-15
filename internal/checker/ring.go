package checker

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// The ring and field markers (docs/operators.md): a body generic over a
// ring T has + - * and unary - on T, and T.zero() and T.one(); over a
// field, / as well. The built-in numbers are rings, the floats fields;
// a type of the program's own is one through its operator methods.

// ringOp reports whether op is an operator a ring or field t has.
func ringOp(t types.Type, op token.Kind) bool {
	switch op {
	case token.ADD, token.SUB, token.MUL:
		return types.IsRingParam(t, false)
	case token.QUO:
		return types.IsRingParam(t, true)
	}
	return false
}

// ringBinary checks x op y on a type parameter bounded by ring or field
// and not by numeric, which has the built-in operators: the call of the
// method an instance with a type of the program's own compiles.
func (c *Checker) ringBinary(e *ast.BinaryExpr, x, y *operand) (*operand, bool) {
	t := x.typ
	if !types.IsRingParam(t, false) {
		t = y.typ
	}
	if !types.IsRingParam(t, false) || types.IsNumeric(t) || OperatorMethod(e.Op) == "" {
		return nil, false
	}
	tp := t.(*types.TypeParam)
	if x.isUntyped() || y.isUntyped() {
		c.errorf(e.At, "%s may be a type of the program's own, which has no literals; write %s.zero() or %s.one(), or bound it by numeric for the constants", tp.Name, tp.Name, tp.Name)
		if c.infer.origins[tp]["ring"] != nil || c.infer.origins[tp]["field"] != nil {
			// A ring inferred, from T.one(), asks numeric of a constant
			// beside it as a bare T does (#608 step 14 Q4b). A written
			// ring or field stays as written: it may be a type of the
			// program's own.
			lit := x
			if !lit.isUntyped() {
				lit = y
			}
			c.needsLiteral(lit, tp)
		}
		return c.invalidOp(e.At), true
	}
	if !types.Identical(x.typ, y.typ) {
		return nil, false
	}
	switch {
	case ringOp(t, e.Op):
	case e.Op == token.QUO:
		c.errorf(e.At, "%s is a ring, which has no /: an integer's truncates, which is not the inverse of *; bound it by field, [%s: field]", tp.Name, tp.Name)
		if c.infer.origins[tp]["ring"] != nil {
			// A T whose ring was inferred, from T.one(), asks field of
			// / as a bare T does. A written ring stays as written:
			// whether / may widen it is #608 step 14's G3.
			c.needsBare(tp, "field")
		}
		return c.invalidOp(e.At), true
	default:
		c.errorf(e.At, "%s is a %s, which has + - * and unary -, and no %s", tp.Name, ringName(t), e.Op)
		return c.invalidOp(e.At), true
	}
	return c.ringCall(e, e.X, []ast.Expr{e.Y}, t, OperatorMethod(e.Op)), true
}

func ringName(t types.Type) string {
	if types.IsRingParam(t, true) {
		return "field"
	}
	return "ring"
}

// ringCall records node as recv.name(args), whose method an instance
// finds on the type T is bound to (Info.RingCalls).
func (c *Checker) ringCall(node, recv ast.Expr, args []ast.Expr, t types.Type, name string) *operand {
	call := &ast.CallExpr{At: node.Pos(), Fun: &ast.SelectorExpr{At: node.Pos(), X: recv, Sel: name}, End: node.Pos()}
	for _, a := range args {
		call.Args = append(call.Args, &ast.Arg{At: a.Pos(), Value: a})
	}
	c.info.Calls[call] = &CallInfo{Kind: CallMethod, Recv: recv, Args: args}
	c.info.Types[call] = t
	c.info.RingCalls[node] = call
	return &operand{mode: value, typ: t, pos: node.Pos()}
}

// numberUnit checks T.zero() and T.one() on a number type: the
// constant, which the call is compiled as (Info.Erased).
func (c *Checker) numberUnit(callee *operand, e *ast.CallExpr) *operand {
	t := callee.typ
	if len(e.Args) != 0 {
		c.errorf(e.At, "%s.%s takes no argument", t, callee.conv)
		for _, a := range e.Args {
			c.expr(a.Value, nil)
		}
		return c.invalidOp(e.At)
	}
	lit := &ast.BasicLit{At: e.At, Kind: token.INT, Lit: map[string]string{"zero": "0", "one": "1"}[callee.conv]}
	op := c.expr(lit, t)
	if op.mode == invalid {
		return op
	}
	c.recordType(op, t)
	c.info.Erased[e] = lit
	return &operand{mode: value, typ: t, pos: e.At}
}

// notRing says why t is not a ring, or a field, or "" when it is one.
func (c *Checker) notRing(t types.Type, field bool) string {
	what := map[bool]string{false: "ring", true: "field"}[field]
	switch {
	case types.IsSecret(t):
		return "a secret has no operator a bound could promise"
	case types.IsNumeric(t) && types.HasUnit(t):
		return fmt.Sprintf("a number with a unit is not a %s, as a product of two of them has another unit; strip the unit, x as %s", what, types.WithUnit(types.Underlying(t).(*types.Basic), nil))
	case types.IsNumericMarker(t):
		if _, isParam := t.(*types.TypeParam); isParam && types.IsRingParam(t, field) {
			// numeric + field: a parameter bounded by both, which only
			// the float types meet.
			return ""
		}
		if _, isParam := t.(*types.TypeParam); isParam && field && !types.IsFloatMarker(t) {
			return "it may be an integer, whose / truncates, which is not the inverse of *; bound it by floating"
		}
		if field && !types.IsFloatMarker(t) {
			return "an integer is no field: its / truncates, which is not the inverse of *; bound the parameter by ring, or convert to a float"
		}
		return ""
	}
	if _, ok := t.(*types.TypeParam); ok {
		if types.IsRingParam(t, field) {
			return ""
		}
		return "it is not " + what
	}
	n, ok := t.(*types.Named)
	if !ok {
		return fmt.Sprintf("a %s is a number, or a type of the program's own with the methods add, sub, mul and neg and the functions T.zero() and T.one()", what)
	}
	ops := []string{"add", "sub", "mul", "neg"}
	if field {
		ops = append(ops, "div")
	}
	for _, name := range ops {
		arity := 2
		shape := fmt.Sprintf("fn (a: %s) %s(b: %s) -> %s", t, name, t, t)
		if name == "neg" {
			arity = 1
			shape = fmt.Sprintf("fn (a: %s) neg() -> %s", t, t)
		}
		fn, ok := c.operatorMethod(t, name, arity)
		switch {
		case fn == nil && c.unmetMethod(t, name) != "":
			return fmt.Sprintf("it has no method %s here: %s", name, c.unmetMethod(t, name))
		case fn == nil && name == "div" && !c.sameOwner(n):
			// Every ring method is there: the type is a ring whose
			// package left out /, as bigint.Int's does, so a field
			// algorithm cannot run over it.
			msg := "it is a ring and no field, as it has no div"
			if alts := operationsByKind(n, t, "div"); alts != "" {
				msg += ": its quotients are named by how they round, " + alts
			}
			return msg + "; bound the parameter by ring"
		case fn == nil:
			return fmt.Sprintf("it has no method %s; a %s has the operators' methods, %s", name, what, shape)
		case !ok:
			if res := c.fallibleOperator(fn, t, arity-1); res != nil {
				call := "a." + name + "(b)?"
				if name == "neg" {
					call = "a.neg()?"
				}
				return fmt.Sprintf("its %s returns %s, and an operator returns the type itself, -> %s; call the method and handle the result, %s", name, res, t, call)
			}
			return fmt.Sprintf("its method %s, declared at %s, is not an operator's: the method behind it is %s", name, fn.Pos(), shape)
		}
	}
	for _, name := range []string{"zero", "one"} {
		fn := n.AssocFunc(name)
		if fn == nil || fn.Sig == nil || len(fn.Sig.Params) != 0 || len(fn.Sig.TypeParams) != len(n.Args) || fn.Sig.Result == nil || fn.Sig.ResultBorrow || (len(n.Args) == 0 && !types.Identical(fn.Sig.Result, t)) {
			return fmt.Sprintf("it has no function %s.%s() -> %s; declare fn %s.%s() -> %s", n.Obj.Name(), name, t, n.Obj.Name(), name, t)
		}
	}
	return ""
}
