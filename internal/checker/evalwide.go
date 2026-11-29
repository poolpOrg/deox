package checker

import (
	"math/big"
	"math/bits"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// The 128-bit integers at build time (docs/consteval.md, step 4): the
// products of curve25519's limbs are u128. A value of i128 or u128 is
// its two's complement bits, the low word in Value.Bits and the high
// one in Value.Hi. Each operation that has a 128-bit operand is
// computed exactly, in big.Int, and the result checked against the
// kind as the narrower ones are: the same traps, the same wrapping,
// saturating and checked forms.

var two128 = new(big.Int).Lsh(big.NewInt(1), 128)

// wideKindOf is the kind of i128 and u128.
func wideKindOf(t types.Type) (intKind, bool) {
	if e := types.SecretElem(t); e != nil {
		t = e
	}
	if t == nil {
		return intKind{}, false
	}
	b, ok := types.Underlying(t).(*types.Basic)
	if !ok {
		return intKind{}, false
	}
	switch b.Kind {
	case types.I128:
		return intKind{128, true}, true
	case types.U128:
		return intKind{128, false}, true
	}
	return intKind{}, false
}

// anyIntKindOf is the kind of any integer type, 128 bits included.
func anyIntKindOf(t types.Type) (intKind, bool) {
	if k, ok := intKindOf(t); ok {
		return k, true
	}
	return wideKindOf(t)
}

// toBig is the number v holds as a value of the kind.
func (k intKind) toBig(v *Value) *big.Int {
	if k.bits < 128 {
		return k.big(v.Bits)
	}
	n := new(big.Int).SetUint64(v.Hi)
	n.Lsh(n, 64).Or(n, new(big.Int).SetUint64(v.Bits))
	if k.signed && v.Hi>>63 == 1 {
		n.Sub(n, two128)
	}
	return n
}

// bounds are the smallest and the largest number of the kind.
func (k intKind) bounds() (lo, hi *big.Int) {
	hi = new(big.Int).Lsh(big.NewInt(1), k.bits)
	lo = new(big.Int)
	if k.signed {
		hi.Rsh(hi, 1)
		lo.Neg(hi)
	}
	return lo, hi.Sub(hi, big.NewInt(1))
}

func (k intKind) inRange(n *big.Int) bool {
	lo, hi := k.bounds()
	return n.Cmp(lo) >= 0 && n.Cmp(hi) <= 0
}

// wrap is n modulo 2^bits, as a value of the kind.
func (k intKind) wrap(n *big.Int) *Value {
	m := new(big.Int).Mod(n, two128)
	lo := new(big.Int).And(m, new(big.Int).SetUint64(^uint64(0))).Uint64()
	if k.bits < 128 {
		return &Value{Bits: k.norm(lo)}
	}
	return &Value{Bits: lo, Hi: new(big.Int).Rsh(m, 64).Uint64()}
}

// bigValue is n as a value of the kind, false when it does not fit.
func (k intKind) bigValue(n *big.Int) (*Value, bool) {
	if !k.inRange(n) {
		return nil, false
	}
	return k.wrap(n), true
}

// saturateBig is n clamped to the kind.
func (k intKind) saturateBig(n *big.Int) *Value {
	lo, hi := k.bounds()
	if n.Cmp(lo) < 0 {
		n = lo
	} else if n.Cmp(hi) > 0 {
		n = hi
	}
	return k.wrap(n)
}

// wideArith is a op b, exact, in the kind: what arith is for the
// narrower kinds.
func (k intKind) wideArith(op token.Kind, a, b *big.Int) (*Value, string) {
	n := new(big.Int)
	var trap string
	switch op {
	case token.ADD:
		n.Add(a, b)
		trap = "an addition overflows"
	case token.SUB:
		n.Sub(a, b)
		trap = "a subtraction overflows"
	case token.MUL:
		n.Mul(a, b)
		trap = "a multiplication overflows"
	case token.QUO, token.REM:
		if b.Sign() == 0 {
			return nil, "a division by zero"
		}
		// Truncated toward zero, the remainder taking the dividend's
		// sign (SPEC §11.10), as big.Int's Quo and Rem are.
		if op == token.QUO {
			n.Quo(a, b)
		} else {
			n.Rem(a, b)
		}
		trap = "a division overflows"
	case token.AND:
		return k.wrap(n.And(a, b)), ""
	case token.OR:
		return k.wrap(n.Or(a, b)), ""
	case token.XOR:
		return k.wrap(n.Xor(a, b)), ""
	default:
		return nil, "an operator the evaluator does not hold"
	}
	if v, ok := k.bigValue(n); ok {
		return v, ""
	}
	return nil, trap
}

// wideShift is a << c or a >> c, the count checked as for the narrower
// kinds; >> of a signed value is arithmetic.
func (k intKind) wideShift(op token.Kind, a, c *big.Int) (*Value, string) {
	if c.Sign() < 0 || c.Cmp(big.NewInt(int64(k.bits))) >= 0 {
		return nil, "a shift count out of range"
	}
	n := uint(c.Uint64())
	if op == token.SHL {
		return k.wrap(new(big.Int).Lsh(a, n)), ""
	}
	return k.wrap(new(big.Int).Rsh(a, n)), ""
}

// wrapping128 is a op b modulo 2^128 on the two words, the same for
// either signedness: the fast form of the wrapping arithmetic that
// field elements are made of.
func wrapping128(op string, a, b *Value) (*Value, bool) {
	switch op {
	case "add":
		lo, c := bits.Add64(a.Bits, b.Bits, 0)
		hi, _ := bits.Add64(a.Hi, b.Hi, c)
		return &Value{Bits: lo, Hi: hi}, true
	case "sub":
		lo, c := bits.Sub64(a.Bits, b.Bits, 0)
		hi, _ := bits.Sub64(a.Hi, b.Hi, c)
		return &Value{Bits: lo, Hi: hi}, true
	case "mul":
		hi, lo := bits.Mul64(a.Bits, b.Bits)
		hi += a.Bits*b.Hi + a.Hi*b.Bits
		return &Value{Bits: lo, Hi: hi}, true
	}
	return nil, false
}

// shift128 is v << c or v >> c on the two words, for c below 128.
func shift128(op token.Kind, signed bool, v *Value, c uint) *Value {
	lo, hi := v.Bits, v.Hi
	if op == token.SHL {
		switch {
		case c == 0:
		case c < 64:
			hi, lo = hi<<c|lo>>(64-c), lo<<c
		default:
			hi, lo = lo<<(c-64), 0
		}
		return &Value{Bits: lo, Hi: hi}
	}
	fill := uint64(0)
	if signed && hi>>63 == 1 {
		fill = ^uint64(0)
	}
	switch {
	case c == 0:
	case c < 64:
		lo, hi = lo>>c|hi<<(64-c), uint64(int64(hi)>>c)
		if !signed {
			hi = v.Hi >> c
		}
	default:
		lo, hi = hi>>(c-64), fill
		if signed {
			lo = uint64(int64(v.Hi) >> (c - 64))
		}
	}
	return &Value{Bits: lo, Hi: hi}
}

// wideIntOp is T.wrapping_add(a, b) and its kin, exact: false for a
// checked or a trapping one that does not fit.
func (k intKind) wideIntOp(name string, a, b *big.Int) (*Value, bool) {
	mode, op, _ := IntOp(name)
	n := new(big.Int)
	switch op {
	case "add":
		n.Add(a, b)
	case "sub":
		n.Sub(a, b)
	case "mul":
		n.Mul(a, b)
	case "pow":
		if a.CmpAbs(big.NewInt(1)) > 0 && b.Cmp(big.NewInt(int64(k.bits))) > 0 {
			// Past the width, the true power fits no kind.
			switch mode {
			case "wrapping":
				return k.wrap(new(big.Int).Exp(new(big.Int).Mod(a, two128), b, two128)), true
			case "saturating":
				lo, hi := k.bounds()
				if a.Sign() < 0 && b.Bit(0) == 1 {
					return k.wrap(lo), true
				}
				return k.wrap(hi), true
			}
			return nil, false
		}
		n.Exp(a, b, nil)
	}
	if v, ok := k.bigValue(n); ok {
		return v, true
	}
	switch mode {
	case "wrapping":
		return k.wrap(n), true
	case "saturating":
		return k.saturateBig(n), true
	}
	return nil, false
}

// wideUnary is -v or ~v of a 128-bit kind.
func (ev *evaluator) wideUnary(x *ast.UnaryExpr, k intKind, t types.Type) *Value {
	v := ev.expr(x.X, t)
	if v == nil {
		return nil
	}
	a := k.toBig(v)
	if x.Op == token.TILDE {
		return k.wrap(new(big.Int).Not(a))
	}
	if !k.signed {
		return ev.fail(x, "the operator - on %s is not evaluated at build time yet", t)
	}
	r, ok := k.bigValue(new(big.Int).Neg(a))
	if !ok {
		return ev.failAs(EvalTrap, x, "a negation overflows")
	}
	return r
}

// wideBinary is a binary operator on a 128-bit kind.
func (ev *evaluator) wideBinary(x *ast.BinaryExpr, k intKind, t types.Type) *Value {
	a := ev.expr(x.X, t)
	if a == nil {
		return nil
	}
	var r *Value
	var trap string
	if x.Op == token.SHL || x.Op == token.SHR {
		ct := ev.typeOf(x.Y, types.Typ[types.Int])
		ck, ok := anyIntKindOf(ct)
		if !ok {
			return ev.fail(x, "a shift count of type %s", ct)
		}
		c := ev.expr(x.Y, ct)
		if c == nil {
			return nil
		}
		if n := ck.toBig(c); n.Sign() >= 0 && n.Cmp(big.NewInt(128)) < 0 {
			return shift128(x.Op, k.signed, a, uint(n.Uint64()))
		}
		return ev.failAs(EvalTrap, x, "a shift count out of range")
	} else {
		b := ev.expr(x.Y, t)
		if b == nil {
			return nil
		}
		switch x.Op {
		case token.AND:
			return &Value{Bits: a.Bits & b.Bits, Hi: a.Hi & b.Hi}
		case token.OR:
			return &Value{Bits: a.Bits | b.Bits, Hi: a.Hi | b.Hi}
		case token.XOR:
			return &Value{Bits: a.Bits ^ b.Bits, Hi: a.Hi ^ b.Hi}
		}
		r, trap = k.wideArith(x.Op, k.toBig(a), k.toBig(b))
	}
	if trap != "" {
		return ev.failAs(EvalTrap, x, "%s", trap)
	}
	return r
}

// wideConversion is a conversion from or to a 128-bit kind, done false
// for one between narrower integers.
func (ev *evaluator) wideConversion(x *ast.CallExpr, ci *CallInfo, k intKind, at types.Type) (*Value, bool) {
	t := ev.subst(ci.ConvType)
	ak, ok := anyIntKindOf(at)
	if !ok {
		return ev.fail(x, "a conversion from %s is not evaluated at build time yet", at), true
	}
	if k.bits < 128 && ak.bits < 128 {
		return nil, false
	}
	v := ev.expr(ci.Args[0], at)
	if v == nil {
		return nil, true
	}
	switch {
	case ak.bits == 128 && k.bits < 128 && ci.Conv == "truncate":
		return &Value{Bits: k.norm(v.Bits)}, true
	case ak.bits < 128 && k.bits == 128 && (ci.Conv == "" || ci.Conv == "truncate") && (!ak.signed || int64(v.Bits) >= 0 || k.signed):
		// Widening: the high word is the sign's.
		hi := uint64(0)
		if ak.signed && int64(v.Bits) < 0 {
			hi = ^uint64(0)
		}
		return &Value{Bits: v.Bits, Hi: hi}, true
	}
	n := ak.toBig(v)
	switch ci.Conv {
	case "truncate":
		return k.wrap(n), true
	case "saturate":
		return k.saturateBig(n), true
	case "":
		if r, ok := k.bigValue(n); ok {
			return r, true
		}
		return ev.failAs(EvalTrap, x, "a conversion to %s does not fit", t), true
	}
	return ev.fail(x, "a conversion to %s is not evaluated at build time yet", t), true
}

// wideIntOpCall is T.wrapping_mul(a, b) and its kin for a 128-bit T.
func (ev *evaluator) wideIntOpCall(x *ast.CallExpr, ci *CallInfo, k intKind, t types.Type) *Value {
	mode, op, _ := IntOp(ci.Conv)
	bt, bk := t, k
	if op == "pow" {
		bt, bk = types.Typ[types.U64], intKind{64, false}
	}
	a, b := ev.expr(ci.Args[0], t), ev.expr(ci.Args[1], bt)
	if a == nil || b == nil {
		return nil
	}
	if mode == "wrapping" {
		if r, ok := wrapping128(op, a, b); ok {
			return r
		}
	}
	r, fits := k.wideIntOp(ci.Conv, k.toBig(a), bk.toBig(b))
	if mode == "" && !fits {
		return ev.failAs(EvalTrap, x, "a power overflows")
	}
	if mode != "checked" {
		return r
	}
	return ev.checkedOption(x, r, fits)
}

// wideCompare compares two integers by value when either is 128 bits.
func wideCompare(op token.Kind, a, b *big.Int) bool {
	c := a.Cmp(b)
	switch op {
	case token.EQL:
		return c == 0
	case token.NEQ:
		return c != 0
	case token.LSS:
		return c < 0
	case token.LEQ:
		return c <= 0
	case token.GTR:
		return c > 0
	case token.GEQ:
		return c >= 0
	}
	return false
}

// wideAssign is a compound assignment to a 128-bit place.
func (ev *evaluator) wideAssign(s *ast.AssignStmt, op token.Kind, k intKind, t types.Type, dst *Value) {
	var r *Value
	var trap string
	if op == token.SHL || op == token.SHR {
		ct := ev.typeOf(s.RHS, types.Typ[types.Int])
		ck, ok := anyIntKindOf(ct)
		if !ok {
			ev.fail(s, "a shift count of type %s", ct)
			return
		}
		c := ev.expr(s.RHS, ct)
		if c == nil {
			return
		}
		r, trap = k.wideShift(op, k.toBig(dst), ck.toBig(c))
	} else {
		v := ev.expr(s.RHS, t)
		if v == nil {
			return
		}
		r, trap = k.wideArith(op, k.toBig(dst), k.toBig(v))
	}
	if trap != "" {
		ev.failAs(EvalTrap, s, "%s", trap)
		return
	}
	dst.Bits, dst.Hi = r.Bits, r.Hi
}

// assertCall is assert(cond, msg) or panic(msg): a check the program
// makes, which at build time stops the evaluation as a trap when it
// fails, with the message when it is a literal.
func (ev *evaluator) assertCall(x *ast.CallExpr, ci *CallInfo, name string) *Value {
	args := ci.Args
	if name == "assert" {
		if len(args) == 0 {
			return ev.fail(x, "an assert without its condition")
		}
		c := ev.expr(args[0], types.Typ[types.Bool])
		if c == nil {
			return nil
		}
		if c.Bits != 0 {
			return &Value{}
		}
		args = args[1:]
	}
	msg := "assertion failed"
	if name == "panic" {
		msg = "a panic"
	}
	if len(args) > 0 {
		if lit, ok := unparen(args[0]).(*ast.BasicLit); ok {
			switch lit.Kind {
			case token.STRING:
				msg = lexer.Unescape(lit.Lit)
			case token.RAWSTRING:
				msg = lit.Lit
			}
		} else if s := ev.expr(args[0], types.Typ[types.String]); s != nil {
			// A message the program computes, f"..." or e.message().
			msg = s.S
		} else {
			return nil
		}
	}
	if name == "panic" {
		return ev.failAs(EvalTrap, x, "it panics: %s", msg)
	}
	return ev.failAs(EvalTrap, x, "an assertion fails: %s", msg)
}
