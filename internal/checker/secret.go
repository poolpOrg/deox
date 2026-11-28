package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// The rules of Secret[T] (docs/secrets.md): a secret's bits must not
// reach the timing of the program, nor its output, except through
// declassify. What takes the same time whatever the bits are is
// allowed on a secret and gives a secret: & | ^ ~, the wrapping forms,
// shifts by a public count, widening and truncation. A comparison of
// secrets is a mask, computed by arithmetic. Everything else is refused
// here, with the form that keeps the rule: the trapping + - * (the trap
// is a branch), division (its time depends on the operands), a branch,
// an index (which entry is read shows in the cache), formatting, and a
// conversion to a public type.

// secretOf is Secret[t].
func (c *Checker) secretOf(t types.Type) types.Type {
	return c.secretType.Instantiate([]types.Type{t})
}

// checkSecretArg holds the argument of Secret[...] to an integer type:
// a secret is a number, made of bits the hardware handles in constant
// time. A type parameter is allowed, for the generic functions that
// take secrets of any width, declassify among them.
func (c *Checker) checkSecretArg(arg types.Type, pos token.Pos) {
	switch a := arg.(type) {
	case *types.TypeParam:
		return
	case *types.Basic:
		if a.IsInteger() && !a.IsUntyped() {
			return
		}
	}
	c.errorf(pos, "Secret takes an integer type, not %s: a secret is a number whose bits the checker keeps out of the program's timing; hold other secret data in an array of them, as [32]Secret[u8]", arg)
}

// wideningOf reports whether every value of the integer type from is a
// value of the integer type to: the conversions that
// cannot trap, and so do not branch on what they convert.
func wideningOf(from, to *types.Basic) bool {
	bits := func(b *types.Basic) int {
		switch b.Kind {
		case types.I8, types.U8:
			return 8
		case types.I16, types.U16:
			return 16
		case types.I32, types.U32:
			return 32
		case types.I128, types.U128:
			return 128
		}
		return 64 // int, uint, size and offset are 64 bits on every target
	}
	fb, tb := bits(from), bits(to)
	switch {
	case from.IsUnsigned() == to.IsUnsigned():
		return fb <= tb
	case from.IsUnsigned():
		return fb < tb
	}
	return false // a negative value fits no unsigned type
}

// unifySecretArg unifies a parameter of type Secret[X] with a public
// argument during inference, as assignable takes a public T where a
// Secret[T] is wanted: X is unified with the argument's type, and an
// untyped constant says nothing, leaving X to the other arguments, so
// that subtle.pick(m, a, 0) takes its T from m and a. done is false
// where the rule has nothing to say.
func unifySecretArg(pt, at types.Type, binds map[*types.TypeParam]types.Type) (ok, done bool) {
	elem := types.SecretElem(pt)
	if elem == nil || at == nil || types.IsSecret(at) {
		return false, false
	}
	if b, isBasic := at.(*types.Basic); isBasic && b.IsUntyped() {
		if tp, isParam := elem.(*types.TypeParam); isParam {
			if bound, has := binds[tp]; has {
				return types.Unify(bound, at, binds), true
			}
			return true, true
		}
	}
	return types.Unify(elem, at, binds), true
}

// secretOperands finds the type of a binary operation with a secret on
// one side at least: the secret's. The other side is the same secret, a
// public value of the type the secret holds, which is taken as secret,
// or an untyped constant.
func (c *Checker) secretOperands(x, y *operand, e *ast.BinaryExpr) (types.Type, bool) {
	st, other := x.typ, y
	if !types.IsSecret(st) {
		st, other = y.typ, x
	}
	elem := types.SecretElem(st)
	switch {
	case other.isUntyped():
		b := other.typ.(*types.Basic)
		if !types.Representable(b, st) {
			c.errorf(other.pos, "%s constant cannot be used as %s", b, st)
			return nil, false
		}
		c.recordType(other, st)
	case types.Identical(other.typ, st), types.Identical(other.typ, elem):
	default:
		c.errorf(e.At, "mismatched types %s and %s; beside a %s only another one, a %s, which is taken as secret, or a constant can stand", x.typ, y.typ, st, elem)
		return nil, false
	}
	return st, true
}

// secretBinary checks an operator other than a shift, && and || with a
// secret operand.
func (c *Checker) secretBinary(e *ast.BinaryExpr, x, y *operand) *operand {
	st, ok := c.secretOperands(x, y, e)
	if !ok {
		return c.invalidOp(e.At)
	}
	elem := types.SecretElem(st)
	text := secretText(e)
	switch e.Op {
	case token.AND, token.OR, token.XOR:
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		// A mask, all ones when true and zero when false, computed by
		// arithmetic in the backends; not a bool, which is what a branch
		// takes.
	case token.ADD, token.SUB, token.MUL:
		name := map[token.Kind]string{token.ADD: "add", token.SUB: "sub", token.MUL: "mul"}[e.Op]
		c.errorf(e.At, "%s traps on overflow, and the trap is a branch on secrets; write %s.wrapping_%s(%s, %s)", text, elem, name, secretText(e.X), secretText(e.Y))
		return c.invalidOp(e.At)
	case token.QUO, token.REM:
		c.errorf(e.At, "%s divides a secret, and a division takes a time that depends on its operands on most processors, which is how KyberSlash read keys; a division by a constant power of two is a shift and its remainder a mask, and anything else is computed by multiplication", text)
		return c.invalidOp(e.At)
	default:
		c.errorf(e.At, "%s cannot be applied to a secret", e.Op)
		return c.invalidOp(e.At)
	}
	return &operand{mode: value, typ: st, pos: e.At}
}

// secretShift checks x << n and x >> n with a secret on either side.
func (c *Checker) secretShift(e *ast.BinaryExpr, x, y *operand) *operand {
	if types.IsSecret(y.typ) {
		c.errorf(y.pos, "%s shifts by a secret count, and the check of the count is a branch on it; shift by a public count, or select between the shifts by a mask", secretText(e))
		return c.invalidOp(e.At)
	}
	if !types.IsInteger(y.typ) {
		c.errorf(y.pos, "shift count must be an integer, not %s", y.typ)
	}
	return &operand{mode: value, typ: x.typ, pos: e.At}
}

// secretUnary checks -x and !x on a secret; ~x is a secret, as on any
// integer.
func (c *Checker) secretUnary(e *ast.UnaryExpr, x *operand) *operand {
	switch e.Op {
	case token.SUB:
		c.errorf(e.At, "-%s traps on the smallest value, and the trap is a branch on a secret; write %s.wrapping_sub(0, %s)", secretText(e.X), types.SecretElem(x.typ), secretText(e.X))
		return c.invalidOp(e.At)
	case token.NOT:
		c.secretBranch(x, "!")
		return c.invalidOp(e.At)
	}
	return &operand{mode: value, typ: x.typ, pos: e.At}
}

// secretBranch reports op, a secret where a bool is wanted to branch
// on, and says why there is no bool to be had: the branch would show
// the secret in the time taken. It reports nothing, and returns false,
// for a value that is not a secret.
func (c *Checker) secretBranch(op *operand, what string) bool {
	if op == nil || op.mode != value || !types.IsSecret(op.typ) {
		return false
	}
	text := secretText(op.expr)
	if text == "" {
		text = "the condition"
	}
	c.errorf(op.pos, "%s takes a bool, and %s is a %s: a branch on a secret shows in the time taken. Keep both results and pick one by a mask, subtle.pick(m, a, b), where m is the comparison itself; or declassify(%s) != 0, where the outcome is public", what, text, op.typ, text)
	return true
}

// secretPattern refuses a pattern that tests a secret: a literal or a
// range compared with it, which is a branch on the secret.
func (c *Checker) secretPattern(pos token.Pos, t types.Type) bool {
	if !types.IsSecret(t) {
		return false
	}
	c.errorf(pos, "this pattern compares a %s, and which arm runs shows in the time taken; compute a mask with == and pick by it, or match on declassify(...) where the outcome is public", t)
	return true
}

// secretIndex refuses a secret index or slice bound into a value of
// type of. The fix names subtle.lookup where it applies: a table of
// integers, which a public table is once declared as one of secrets.
func (c *Checker) secretIndex(e *ast.IndexExpr, of types.Type, ix *operand) bool {
	secret := types.IsSecret(ix.typ)
	if r, ok := ix.typ.(*types.Range); ok {
		secret = types.IsSecret(r.Elem)
	}
	if !secret {
		return false
	}
	text := secretText(e)
	var elem types.Type
	switch x := types.Underlying(of).(type) {
	case *types.Array:
		elem = x.Elem
	case *types.Slice:
		elem = x.Elem
	default:
		elem = c.sliceElem(of)
	}
	_, isRange := ix.typ.(*types.Range)
	switch {
	case !isRange && types.IsSecret(elem):
		c.errorf(ix.pos, "%s is indexed by a secret, and which entry is read shows in the cache; read every entry and keep one with a mask: subtle.lookup(%s, %s)", text, secretText(e.X), secretText(e.Index[0]))
	case !isRange && types.IsInteger(elem):
		c.errorf(ix.pos, "%s is indexed by a secret, and which entry is read shows in the cache; read every entry and keep one with a mask: declare the table of Secret[%s], public as it may be, and write subtle.lookup(%s, %s)", text, elem, secretText(e.X), secretText(e.Index[0]))
	default:
		c.errorf(ix.pos, "%s is indexed by a secret, and which entry is read shows in the cache; read every entry and keep one with a mask, (m & e) | (~m & acc), where m is the comparison i == k", text)
	}
	return true
}

// secretRangeBound refuses a secret bound of a range: a for over it
// branches on the secret at each step.
func (c *Checker) secretRangeBound(b *operand) bool {
	if !types.IsSecret(b.typ) {
		return false
	}
	c.errorf(b.pos, "a range bound of %s is a branch on a secret at every step, which shows in the time taken; loop to a public bound and keep what each step gives by a mask", b.typ)
	return true
}

// secretCompare refuses == and < on values that hold secrets and are
// not secrets themselves: arrays, tuples, structs. Their comparison
// stops at the first difference.
func (c *Checker) secretCompare(e *ast.BinaryExpr, t types.Type) bool {
	if types.IsSecret(t) || !types.HoldsSecret(t) {
		return false
	}
	if _, isArray := types.Underlying(t).(*types.Array); isArray {
		c.errorf(e.At, "%s compares secrets and stops at the first difference, which shows in the time taken; write subtle.equal_secrets(%s, %s), a mask, and declassify it where the outcome is public", secretText(e), secretText(e.X), secretText(e.Y))
		return true
	}
	c.errorf(e.At, "%s compares secrets and stops at the first difference, which shows in the time taken; fold the difference over the fields, d = d | (a.f ^ b.f), and compare d with 0 as a mask", secretText(e))
	return true
}

// secretOutOf reports a value that holds a secret, given where a public
// value is wanted, which is what declassify is for.
func (c *Checker) secretOutOf(op *operand, want types.Type, what string, pos token.Pos) bool {
	if !types.HoldsSecret(op.typ) || types.HoldsSecret(want) {
		return false
	}
	text := secretText(op.expr)
	if text == "" {
		text = "the value"
	}
	if elem := types.SecretElem(op.typ); elem != nil && types.Identical(elem, want) {
		c.errorf(pos, "%s is a %s, and a secret is not given where a public %s is wanted (%s); declassify(%s) lets it out, where that is meant", text, op.typ, want, what, text)
		return true
	}
	c.errorf(pos, "cannot use %s, which holds secrets, as %s in %s; a secret becomes public only through declassify", text, want, what)
	return true
}

// secretConversion checks T(s), T.truncate(s) and T.saturate(s) of a
// secret s. A widening and a truncation give a secret of the new type;
// the trapping narrowing and the clamping saturation branch on the
// value and are refused, and so is the conversion to a public type of
// the same width, which is declassify spelled otherwise.
func (c *Checker) secretConversion(callee *operand, e *ast.CallExpr, x *operand) *operand {
	t := callee.typ
	target := t
	if el := types.SecretElem(t); el != nil {
		target = el
	}
	from, _ := types.SecretElem(x.typ).(*types.Basic)
	to, ok := target.(*types.Basic)
	text := secretText(e.Args[0].Value)
	if !ok || !to.IsInteger() || from == nil {
		c.errorf(x.pos, "cannot convert %s to %s; a secret converts to the integer types only, and stays secret", x.typ, t)
		return c.invalidOp(e.At)
	}
	switch callee.conv {
	case "saturate":
		c.errorf(x.pos, "%s.saturate(%s) clamps by comparing, a branch on a secret; write %s.truncate(%s), or pick by a mask", t, text, t, text)
		return c.invalidOp(e.At)
	case "truncate":
	default:
		if !types.IsSecret(t) && types.Identical(from, to) {
			c.errorf(x.pos, "%s as %s would make a public %s of a secret; declassify(%s) lets a secret out, where that is meant", text, t, to, text)
			return c.invalidOp(e.At)
		}
		if !wideningOf(from, to) {
			c.errorf(x.pos, "%s as %s traps when the value does not fit, and the trap is a branch on a secret; write %s.truncate(%s), which keeps the low bits", text, t, to, text)
			return c.invalidOp(e.At)
		}
	}
	c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: to, Args: []ast.Expr{e.Args[0].Value}, Conv: callee.conv}
	return &operand{mode: value, typ: c.secretOf(to), pos: e.At}
}

// secretIntOp checks the operands of T.wrapping_add(a, b) and its kin
// when one of them is a secret: they are straight-line code, and give a
// secret. The checked and saturating forms compare the result, which is
// a branch.
func (c *Checker) secretIntOp(callee *operand, e *ast.CallExpr, mode string, x *operand) bool {
	if !types.IsSecret(x.typ) {
		return true
	}
	t := callee.typ
	if mode != "wrapping" {
		c.errorf(x.pos, "%s.%s tests the result, a branch on a secret; write %s.wrapping_%s", t, callee.conv, t, callee.conv[len(mode)+1:])
		return false
	}
	if !types.Identical(types.SecretElem(x.typ), t) {
		c.errorf(x.pos, "cannot use %s as an operand of %s.%s: both operands are %s, or %s", x.typ, t, callee.conv, t, c.secretOf(t))
		return false
	}
	return true
}

// secretAssignOp checks a compound assignment with a secret target or
// operand: &= |= ^= and the shifts by a public count are allowed, as
// their operators are.
func (c *Checker) secretAssignOp(s *ast.AssignStmt, lhs, rhs *operand) {
	target := secretText(s.LHS)
	op := opOfAssign(s.Op)
	switch s.Op {
	case token.ADD_ASSIGN, token.SUB_ASSIGN, token.MUL_ASSIGN:
		elem := types.SecretElem(lhs.typ)
		if elem == nil {
			elem = types.SecretElem(rhs.typ)
		}
		name := map[token.Kind]string{token.ADD: "add", token.SUB: "sub", token.MUL: "mul"}[op]
		c.errorf(s.At, "%s %s %s traps on overflow, and the trap is a branch on secrets; write %s = %s.wrapping_%s(%s, %s)", target, s.Op, secretText(s.RHS), target, elem, name, target, secretText(s.RHS))
	case token.QUO_ASSIGN, token.REM_ASSIGN:
		c.errorf(s.At, "%s %s %s divides a secret, and a division takes a time that depends on its operands on most processors; a division by a constant power of two is a shift and its remainder a mask", target, s.Op, secretText(s.RHS))
	case token.SHL_ASSIGN, token.SHR_ASSIGN:
		if types.IsSecret(rhs.typ) {
			c.errorf(rhs.pos, "%s %s %s shifts by a secret count, and the check of the count is a branch on it; shift by a public count", target, s.Op, secretText(s.RHS))
		} else if !types.IsSecret(lhs.typ) {
			c.secretOutOf(rhs, lhs.typ, "a compound assignment", rhs.pos)
		}
	default:
		if !types.IsSecret(lhs.typ) {
			c.secretOutOf(rhs, lhs.typ, "a compound assignment", rhs.pos)
		} else if !c.assignable(rhs, lhs.typ) {
			c.errorf(rhs.pos, "cannot use %s with %s of type %s", c.describe(rhs), s.Op, lhs.typ)
		} else if rhs.isUntyped() {
			c.recordType(rhs, lhs.typ)
		}
	}
}

// secretMatch refuses a match whose subject is a secret: which arm runs
// is a branch on it.
func (c *Checker) secretMatch(subj *operand) bool {
	if !types.IsSecret(subj.typ) {
		return false
	}
	c.errorf(subj.pos, "match on %s, a %s, is a branch on a secret, and which arm runs shows in the time taken; compute each result and pick by a mask", fmt.Sprint(secretText(subj.expr)), subj.typ)
	return true
}

// secretText spells e as it is written, near enough for the fix an
// error about a secret gives: names, fields, literals, indices, calls
// and operators.
// namedTypeText spells a named type as it is written, Secret[size],
// for a message; any other type is spelled T.
func namedTypeText(t ast.Type) string {
	n, ok := t.(*ast.NamedType)
	if !ok {
		return "T"
	}
	s := strings.Join(n.Path, ".")
	if len(n.Args) > 0 {
		args := make([]string, len(n.Args))
		for i, a := range n.Args {
			args[i] = namedTypeText(a)
		}
		s += "[" + strings.Join(args, ", ") + "]"
	}
	return s
}

func secretText(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.BasicLit:
		return x.Lit
	case *ast.SelectorExpr:
		return secretText(x.X) + "." + x.Sel
	case *ast.ParenExpr:
		return "(" + secretText(x.X) + ")"
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			return "&" + secretText(x.X)
		}
		return x.Op.String() + secretText(x.X)
	case *ast.BinaryExpr:
		return secretText(x.X) + " " + x.Op.String() + " " + secretText(x.Y)
	case *ast.IndexExpr:
		s := secretText(x.X) + "["
		for i, ix := range x.Index {
			if i > 0 {
				s += ", "
			}
			s += secretText(ix)
		}
		return s + "]"
	case *ast.CallExpr:
		if te, ok := x.Fun.(*ast.TypeExpr); ok && x.As {
			return secretText(x.Args[0].Value) + " as " + namedTypeText(te.T)
		}
		s := secretText(x.Fun) + "("
		for i, a := range x.Args {
			if i > 0 {
				s += ", "
			}
			if a.Name != "" {
				s += a.Name + ": "
			}
			s += secretText(a.Value)
		}
		return s + ")"
	}
	return exprString(e)
}
