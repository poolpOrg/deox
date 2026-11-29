package checker

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Literals of library types, converted when the program is built
// (docs/literals.md, step 3). Where a constant stands and a type with
// from_literal is wanted, the checker hands the constant to the type's
// from_literal in its shape, and the evaluator of docs/consteval.md
// runs it: an Ok is the literal's value, recorded in Info.Literals for
// the backends; an Err is a compile error with the library's message.

// Literal is a constant that becomes a value of a type through the
// type's from_literal.
type Literal struct {
	// Type is the type the literal becomes, and Fn its from_literal.
	Type *types.Named
	Fn   *types.Func
	// Arg is the constant in the shape Fn takes.
	Arg *Value
	// Text spells the constant as written, for a message.
	Text string
	// Value is what Fn returned in its Ok, once the conversion ran.
	Value *Value

	file string
	pos  token.Pos
}

// Pos is where the literal is, in its file.
func (l *Literal) Pos() string { return l.file + ":" + l.pos.String() }

// evalLiteralSteps bounds one conversion: a from_literal parses a
// constant's digits, a few thousand steps, so a tenth of a second is
// spent before one that does not end is refused.
var evalLiteralSteps int64 = 1_000_000

// literalOf records that the constant op takes the type n through fn,
// whose parameter has the shape: the constant is put in that shape now,
// and converted after the check.
func (c *Checker) literalOf(op *operand, n *types.Named, fn *types.Func, shape string) bool {
	errs := len(c.errors)
	arg, ok := c.literalArg(op.expr, n, shape)
	if !ok {
		if len(c.errors) == errs {
			c.errorf(op.expr.Pos(), "%s is not a constant the compiler can hand to %s.from_literal; write a literal", constString(op.expr), n)
		}
		return false
	}
	lit := &Literal{Type: n, Fn: fn, Arg: arg, Text: constString(op.expr), file: c.file, pos: op.expr.Pos()}
	c.info.Literals[op.expr] = lit
	c.literals = append(c.literals, lit)
	c.info.Types[op.expr] = n
	op.typ = n
	return true
}

// literalArg is the constant e in the shape: a literal.Integer, a
// literal.Decimal or a literal.Rational, each a struct of its fields in
// declaration order, or a string. A constant that has no value in the
// shape is reported, and has none.
func (c *Checker) literalArg(e ast.Expr, n *types.Named, shape string) (*Value, bool) {
	if shape == "string" {
		lit, ok := unparenExpr(e).(*ast.BasicLit)
		if !ok {
			return nil, false
		}
		return stringLitValue(lit), true
	}
	if shape == "literal.Integer" {
		v, st := c.fold(e, false, types.Typ[types.Int])
		if st != folded {
			return nil, false
		}
		return &Value{Elems: []*Value{boolValue(v.i.Sign() < 0), {S: new(big.Int).Abs(v.i).String()}}}, true
	}
	v, st := c.fold(e, true, types.Typ[types.F64])
	if st != folded {
		if st == notConst {
			c.errorf(e.Pos(), "%s has no exact value: a division by zero, or a constant too large to hold exactly", constString(e))
		}
		return nil, false
	}
	neg := v.r.Sign() < 0
	if shape == "literal.Rational" {
		num := new(big.Int).Abs(v.r.Num())
		return &Value{Elems: []*Value{boolValue(neg), {S: num.String()}, {S: v.r.Denom().String()}}}, true
	}
	if !finiteDecimal(v.r) {
		// The rational kind: 1 / 3 is a third here, whatever an int
		// would make of it, and a third has no ending expansion.
		c.errorf(e.Pos(), "%s has no exact decimal, and %s takes decimal literals (its from_literal takes a literal.Decimal); write the digits you mean, or divide at run time", constString(e), n)
		return nil, false
	}
	digits, scale, ok := writtenDecimal(e)
	if !ok {
		digits, scale = exactDecimal(v.r)
	}
	return &Value{Elems: []*Value{boolValue(neg), {S: digits}, {Bits: uint64(scale)}}}, true
}

// writtenDecimal reads a lone decimal literal, under parentheses and
// minus signs, as written: 1.50 is the digits 150 at scale 2, and
// 1.5e3 the digits 1500 at scale 0.
func writtenDecimal(e ast.Expr) (string, int, bool) {
	lit := numberLit(e)
	if lit == nil {
		return "", 0, false
	}
	s := strings.ReplaceAll(lit.Lit, "_", "")
	if len(s) > 1 && s[0] == '0' && strings.ContainsAny(s[1:2], "xXoObB") {
		return "", 0, false
	}
	exp := 0
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		n, ok := new(big.Int).SetString(strings.TrimPrefix(s[i+1:], "+"), 10)
		if !ok || !n.IsInt64() || n.Int64() > maxConstExp || n.Int64() < -maxConstExp {
			return "", 0, false
		}
		exp = int(n.Int64())
		s = s[:i]
	}
	frac := ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		s, frac = s[:i], s[i+1:]
	}
	digits := strings.TrimLeft(s+frac, "0")
	scale := len(frac) - exp
	if digits == "" {
		digits = "0"
	} else if scale < 0 {
		digits += strings.Repeat("0", -scale)
	}
	if scale < 0 {
		scale = 0
	}
	return digits, scale, true
}

// exactDecimal spells r, which has an ending decimal expansion, with
// the smallest scale that holds it exactly.
func exactDecimal(r *big.Rat) (string, int) {
	ten := big.NewInt(10)
	n := new(big.Int).Abs(r.Num())
	d := new(big.Int).Set(r.Denom())
	scale := 0
	for d.Cmp(big.NewInt(1)) != 0 {
		// d has no prime factor but 2 and 5, so one of them goes.
		n.Mul(n, ten)
		g := new(big.Int).GCD(nil, nil, n, d)
		n.Quo(n, g)
		d.Quo(d, g)
		scale++
	}
	return n.String(), scale
}

// convertLiterals runs the from_literal of every literal the check
// recorded, and reports each the type refused or that could not be
// converted.
func (c *Checker) convertLiterals(ev *evaluator) {
	refused := map[*types.Func]bool{}
	for _, lit := range c.literals {
		v, err := ev.literal(lit)
		if v != nil || err == nil {
			continue
		}
		c.file = lit.file
		switch err.Kind {
		case EvalRefused:
			c.errorf(lit.pos, "%s is not a %s: %s; %s.from_literal converts the literal when the program is built, so change the literal, or parse the text at run time, where the error is a value", lit.Text, lit.Type, err.Msg, lit.Type)
		case EvalImpure, EvalNotYet:
			// What the function does, not what the literal is: said
			// once, where it is declared.
			if refused[lit.Fn] {
				continue
			}
			refused[lit.Fn] = true
			c.file = ev.files[lit.Fn.Decl]
			c.errorf(lit.Fn.Decl.At, "%s.from_literal cannot convert a literal when the program is built: %s; a from_literal runs in the compiler, so it may only compute (docs/literals.md)%s", lit.Type, err.Msg, err.chain())
		case EvalSteps:
			c.errorf(lit.pos, "%s is not a %s: %s.from_literal took more than %d steps to convert it when the program is built; it should parse the constant's digits and return, so look for a loop that does not end%s", lit.Text, lit.Type, lit.Type, evalLiteralSteps, err.chain())
		case EvalTrap:
			c.errorf(lit.pos, "%s is not a %s: %s.from_literal traps on it when the program is built: %s; it should return an Err for a constant it refuses%s", lit.Text, lit.Type, lit.Type, err.Msg, err.chain())
		default:
			c.errorf(lit.pos, "%s is not a %s: %s.from_literal cannot convert it when the program is built: %s%s", lit.Text, lit.Type, lit.Type, err.Msg, err.chain())
		}
	}
}

// literal converts lit, once, on a budget of its own: the value in the
// Ok of its from_literal, or why there is none. A refusal, an Err, is
// an error of the kind EvalRefused, whose message is the library's.
func (ev *evaluator) literal(lit *Literal) (*Value, *EvalError) {
	if g := ev.conv[lit]; g != nil {
		if g.busy {
			return nil, &EvalError{Pos: lit.pos, Msg: fmt.Sprintf("%s.from_literal reads a literal of %s, which it is converting", lit.Type, lit.Type)}
		}
		return g.val, g.err
	}
	g := &evalGlobal{busy: true}
	ev.conv[lit] = g
	saved := *ev
	ev.maxSteps = evalLiteralSteps
	ev.steps, ev.mem, ev.err, ev.ctl, ev.ret, ev.frames = 0, 0, nil, ctlNone, nil, []*evalFrame{{vars: map[*types.Var]*Value{}, at: lit.pos}}
	val := ev.literal1(lit)
	g.err, g.steps = ev.err, ev.steps
	if g.err == nil {
		g.val = val
		lit.Value = val
	}
	g.busy = false
	globals, conv := ev.globals, ev.conv
	*ev = saved
	ev.globals, ev.conv = globals, conv
	return g.val, g.err
}

func (ev *evaluator) literal1(lit *Literal) *Value {
	binds := typeBinds(lit.Type)
	// A from_literal of a generic type, fn Complex[T].from_literal, is
	// generic in parameters of its own, the type's under the names it
	// writes: they are bound to the type's arguments too.
	if lit.Fn.Sig != nil {
		for i, tp := range lit.Fn.Sig.TypeParams {
			if i < len(lit.Type.Args) {
				if binds == nil {
					binds = map[*types.TypeParam]types.Type{}
				}
				binds[tp] = lit.Type.Args[i]
			}
		}
	}
	r := ev.invoke(lit.pos, lit.Fn, binds, nil, lit.Arg)
	if r == nil {
		return nil
	}
	rn, _ := lit.Fn.Sig.Result.(*types.Named)
	en, _ := types.Underlying(rn).(*types.Enum)
	if en == nil || r.Tag < 0 || r.Tag >= len(en.Variants) || len(r.Elems) != 1 {
		return ev.fail(nil, "from_literal returned no Result")
	}
	if en.Variants[r.Tag].Name == "Ok" {
		if why := heapFree(lit.Type); why != "" {
			return ev.failAs(EvalImpure, nil, "%s", why)
		}
		return r.Elems[0]
	}
	// Refused: the message is the error's own, computed here too.
	et := types.Subst(rn.Args[1], binds)
	en2, ok := et.(*types.Named)
	var m *types.Func
	if ok {
		m = en2.Method("message")
	}
	if m == nil {
		return ev.fail(nil, "the error %s has no message() the evaluator can call", et)
	}
	msg := ev.invoke(lit.pos, m, typeBinds(en2), r.Elems[0])
	if msg == nil {
		return nil
	}
	ev.err = &EvalError{Pos: lit.pos, Msg: msg.S, Kind: EvalRefused}
	return nil
}

// typeBinds binds the type parameters of n's declaration to n's
// arguments.
func typeBinds(n *types.Named) map[*types.TypeParam]types.Type {
	var binds map[*types.TypeParam]types.Type
	for i, tp := range n.Origin().TypeParams {
		if i < len(n.Args) {
			if binds == nil {
				binds = map[*types.TypeParam]types.Type{}
			}
			binds[tp] = n.Args[i]
		}
	}
	return binds
}

// invoke calls fn, a function or a method with a body, on values the
// evaluator already holds: recv for a method's receiver, args for its
// borrowed parameters.
func (ev *evaluator) invoke(at token.Pos, fn *types.Func, binds map[*types.TypeParam]types.Type, recv *Value, args ...*Value) *Value {
	d := fn.Decl
	if fn.Builtin || fn.Extern != "" || d == nil || d.Body == nil || len(d.Params) != len(args) || (d.Receiver == nil) != (recv == nil) {
		return ev.failAs(EvalImpure, nil, "%s has no body the evaluator can run", funcDisplay(fn))
	}
	f := &evalFrame{fn: fn, binds: binds, vars: make(map[*types.Var]*Value, len(args)+8), at: d.Pos()}
	if recv != nil {
		f.vars[ev.info.Defs[d.Receiver]] = recv
	}
	for i, p := range d.Params {
		f.vars[ev.info.Defs[p]] = args[i]
	}
	ev.frames = append(ev.frames, f)
	ev.block(d.Body)
	ev.frames = ev.frames[:len(ev.frames)-1]
	if ev.err != nil {
		return nil
	}
	if ev.ctl != ctlReturn {
		return ev.fail(nil, "%s ends without a return", funcDisplay(fn))
	}
	ev.ctl = ctlNone
	r := ev.ret
	ev.ret = nil
	return r
}

// try is x?: the payload of an Ok or a Some, or a return from the
// function with the None, or the Err its result takes.
func (ev *evaluator) try(x *ast.TryExpr) *Value {
	v := ev.expr(x.X, nil)
	if v == nil {
		return nil
	}
	xe, _ := types.Underlying(ev.typeOf(x.X, nil)).(*types.Enum)
	if xe == nil || v.Tag < 0 || v.Tag >= len(xe.Variants) {
		return ev.fail(x, "this ? is not evaluated at build time yet")
	}
	switch xe.Variants[v.Tag].Name {
	case "Ok", "Some":
		return v.Elems[0]
	}
	f := ev.frame().fn
	if f == nil || f.Sig == nil {
		return ev.fail(x, "a ? outside a function")
	}
	re, _ := types.Underlying(ev.subst(f.Sig.Result)).(*types.Enum)
	if re == nil {
		return ev.fail(x, "this ? is not evaluated at build time yet")
	}
	r := &Value{Tag: -1}
	for i, vr := range re.Variants {
		if vr.Name == xe.Variants[v.Tag].Name {
			r.Tag = i
		}
	}
	if r.Tag < 0 {
		return ev.fail(x, "this ? is not evaluated at build time yet")
	}
	if len(v.Elems) == 1 {
		// An Err: its error as the function's result takes it.
		e := v.Elems[0]
		switch conv := ev.info.Conversions[x]; {
		case conv == nil || conv.Kind == ConvNone:
		case conv.Kind == ConvLift:
			e = &Value{Tag: conv.Variant.Index, Elems: []*Value{e}}
		default:
			return ev.fail(x, "an error boxed into an interface is not evaluated at build time yet")
		}
		r.Elems = []*Value{e}
	}
	ev.ctl, ev.ret = ctlReturn, r
	return nil
}

// orExpr is x or fallback: the payload of an Ok or a Some, or else
// the fallback, a value of the payload's type or a return, break or
// continue that leaves.
func (ev *evaluator) orExpr(x *ast.OrExpr) *Value {
	v := ev.expr(x.X, nil)
	if v == nil {
		return nil
	}
	xe, _ := types.Underlying(ev.typeOf(x.X, nil)).(*types.Enum)
	if xe == nil || v.Tag < 0 || v.Tag >= len(xe.Variants) {
		return ev.fail(x, "this or is not evaluated at build time yet")
	}
	switch xe.Variants[v.Tag].Name {
	case "Ok", "Some":
		return v.Elems[0]
	}
	var inner types.Type
	if n, ok := ev.typeOf(x.X, nil).(*types.Named); ok && len(n.Args) > 0 {
		inner = n.Args[0]
	}
	return ev.expr(x.Fallback, inner)
}

// evalSeq reports whether t holds its elements in Value.Elems, in
// order: an array, a List or a slice. A slice is a view of the
// elements of what it slices, the same values, so that what is written
// through a mut slice is written there.
func evalSeq(t types.Type) bool {
	switch types.Underlying(t).(type) {
	case *types.Array, *types.Slice:
		return true
	}
	return opaqueName(t) == "List"
}

// sliceOf is base[r], a view of its elements lo to hi.
func (ev *evaluator) sliceOf(x *ast.IndexExpr, base *Value, r *ast.RangeExpr) *Value {
	lo, hi := uint64(0), uint64(len(base.Elems))
	if r.Lo != nil {
		v := ev.expr(r.Lo, types.Typ[types.Size])
		if v == nil {
			return nil
		}
		lo = v.Bits
	}
	if r.Hi != nil {
		v := ev.expr(r.Hi, types.Typ[types.Size])
		if v == nil {
			return nil
		}
		hi = v.Bits
		if r.Inclusive {
			hi++
		}
	}
	if lo > hi || hi > uint64(len(base.Elems)) {
		return ev.failAs(EvalTrap, x, "a slice out of bounds")
	}
	return &Value{Elems: base.Elems[lo:hi:hi]}
}
