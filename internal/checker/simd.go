package checker

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Portable vectors (docs/simd.md): the prelude's Simd[T, N] and
// Mask[T, N]. Their operations are the prelude's builtin methods, and
// an operator on them is the call of one, recorded in OpCalls as a
// user type's is, so both backends compile a call they already know.
// What is checked here is what the methods' signatures cannot say:
// which lane types and widths exist, which operators a lane type has,
// and the conversions.

// laneName names a lane type for a message: the one to write instead
// of a type that is no lane.
func laneInstead(b *types.Basic) string {
	switch b.Kind {
	case types.Int, types.Offset:
		return "i64"
	case types.Uint, types.Size:
		return "u64"
	case types.I128:
		return "i64"
	case types.U128:
		return "u64"
	}
	return "f32"
}

// checkSimdShape refuses a Simd or a Mask whose lanes are no lane type,
// whose count is no power of two, or that is wider than 512 bits. An
// argument that is a type parameter is left to the instance.
func (c *Checker) checkSimdShape(t types.Type, pos token.Pos) bool {
	if !types.IsSimd(t) && !types.IsMask(t) {
		return true
	}
	n := t.(*types.Named)
	if len(n.Args) != 2 {
		return true
	}
	name := n.Obj.Name()
	if lt, ok := n.Args[0].(*types.Basic); ok && lt.IsHalf() {
		c.errorf(pos, "%s is not a lane type yet (docs/f16.md, step 3): write %s[f32, %s] and convert each lane, x as f32", lt, name, n.Args[1])
		return false
	} else if ok && !types.IsLaneType(lt) {
		c.errorf(pos, "%s is not a lane type: a lane is i8 to i64, u8 to u64, f32 or f64; write %s[%s, %s]", lt, name, laneInstead(lt), n.Args[1])
		return false
	} else if !ok {
		if _, isParam := n.Args[0].(*types.TypeParam); !isParam {
			c.errorf(pos, "%s is not a lane type: a lane is i8 to i64, u8 to u64, f32 or f64", n.Args[0])
			return false
		}
	}
	cv, ok := n.Args[1].(*types.ConstValue)
	if !ok {
		return true
	}
	if cv.Val <= 0 || cv.Val&(cv.Val-1) != 0 {
		next := int64(1)
		for next < cv.Val {
			next <<= 1
		}
		c.errorf(pos, "%s: a %s has a power of two lanes; write %s[%s, %d] and leave a lane unused", t, name, name, n.Args[0], next)
		return false
	}
	if lt, ok := n.Args[0].(*types.Basic); ok {
		if bits := types.LaneBits(lt) * cv.Val; bits > 512 {
			c.errorf(pos, "%s is %d bits, and a %s is at most 512: write %s[%s, %d], or two of them", t, bits, name, name, lt, 512/types.LaneBits(lt))
			return false
		}
	}
	return true
}

// simdLane is the lane type of a Simd or a Mask with concrete lanes.
func simdLane(t types.Type) *types.Basic {
	if n, ok := t.(*types.Named); ok && len(n.Args) == 2 {
		if b, ok := n.Args[0].(*types.Basic); ok {
			return b
		}
	}
	return nil
}

func isVec(t types.Type) bool { return types.IsSimd(t) || types.IsMask(t) }

// simdBinary checks an operator with a Simd or a Mask on either side,
// and returns false when neither is one. Arithmetic is the method the
// operator calls, on two operands of the one type: a number beside a
// vector is refused, since `v * k` would be an implicit splat, and the
// lane type decides which operators exist.
func (c *Checker) simdBinary(e *ast.BinaryExpr, x, y *operand, before moveState, want types.Type) (*operand, bool) {
	if !isVec(x.typ) && !isVec(y.typ) {
		return nil, false
	}
	vt := x.typ
	if !isVec(vt) {
		vt = y.typ
	}
	if !types.Identical(x.typ, y.typ) {
		other := y
		if !isVec(x.typ) {
			other = x
		}
		if types.IsSimd(vt) && (other.isUntyped() || types.IsNumeric(other.typ)) {
			c.errorf(e.At, "cannot apply %s to %s and %s; both operands of %s have one type: write v %s %s.splat(k)", e.Op, x.typ, y.typ, e.Op, e.Op, vt)
		} else {
			c.errorf(e.At, "mismatched types %s and %s; there are no implicit conversions, convert one side explicitly", x.typ, y.typ)
		}
		return c.invalidOp(e.At), true
	}
	lane := simdLane(vt)
	mask := types.IsMask(vt)
	switch e.Op {
	case token.EQL, token.NEQ:
		// The equals method: every lane, giving one bool.
		return nil, false
	case token.LSS, token.LEQ, token.GTR, token.GEQ:
		if mask {
			c.errorf(e.At, "%s has no order; compare masks with == and !=", vt)
		} else {
			c.errorf(e.At, "%s has no order, and %s gives a bool; compare the lanes with a.%s(b), a Mask, and use .any(), .all() or .choose()", vt, e.Op, map[token.Kind]string{token.LSS: "lt", token.LEQ: "le", token.GTR: "gt", token.GEQ: "ge"}[e.Op])
		}
		return c.invalidOp(e.At), true
	case token.AND, token.OR, token.XOR:
		if !mask && lane != nil && lane.IsFloat() {
			c.errorf(e.At, "%s needs integer lanes, not %s; reinterpret the bits as integers first", e.Op, vt)
			return c.invalidOp(e.At), true
		}
		name := map[token.Kind]string{token.AND: "bitand", token.OR: "bitor", token.XOR: "bitxor"}[e.Op]
		return c.vecCall(e, e.X, []ast.Expr{e.Y}, name, before, want), true
	}
	if mask {
		c.errorf(e.At, "%s has &, |, ^ and !, lane by lane, and no %s", vt, e.Op)
		return c.invalidOp(e.At), true
	}
	switch e.Op {
	case token.QUO:
		if lane != nil && !lane.IsFloat() {
			c.errorf(e.At, "%s has no /: no target divides integer lanes; divide lane by lane, q[i] = a[i] / b[i], or shift", vt)
			return c.invalidOp(e.At), true
		}
	case token.REM:
		c.errorf(e.At, "%s has no %%: no target has it on lanes; compute it lane by lane, r[i] = a[i] %% b[i]", vt)
		return c.invalidOp(e.At), true
	}
	return nil, false
}

// simdShift checks v << n and v >> n on a Simd: integer lanes, and a
// count that is one integer of any type, the same for every lane.
func (c *Checker) simdShift(e *ast.BinaryExpr, x, y *operand, before moveState, want types.Type) (*operand, bool) {
	if !isVec(x.typ) && !isVec(y.typ) {
		return nil, false
	}
	if types.IsMask(x.typ) || !types.IsSimd(x.typ) {
		c.errorf(e.At, "cannot shift %s", x.typ)
		return c.invalidOp(e.At), true
	}
	if lane := simdLane(x.typ); lane != nil && lane.IsFloat() {
		c.errorf(e.At, "%s needs integer lanes, not %s", e.Op, x.typ)
		return c.invalidOp(e.At), true
	}
	if isVec(y.typ) {
		c.errorf(y.pos, "a shift of a %s takes one count for every lane, an integer, not %s; shift lane by lane for a count each", x.typ, y.typ)
		return c.invalidOp(e.At), true
	}
	if !types.IsInteger(y.typ) {
		c.errorf(y.pos, "shift count must be an integer, not %s", y.typ)
		return c.invalidOp(e.At), true
	}
	name := "shl"
	if e.Op == token.SHR {
		name = "shr"
	}
	return c.vecCall(e, e.X, []ast.Expr{e.Y}, name, before, want), true
}

// simdUnary checks -v, ~v and !m.
func (c *Checker) simdUnary(e *ast.UnaryExpr, x *operand, before moveState, want types.Type) (*operand, bool) {
	if !isVec(x.typ) {
		return nil, false
	}
	lane := simdLane(x.typ)
	switch {
	case e.Op == token.SUB && types.IsSimd(x.typ):
		if lane != nil && lane.IsUnsigned() {
			c.errorf(e.At, "cannot negate %s, whose lanes are unsigned", x.typ)
			return c.invalidOp(e.At), true
		}
		return c.vecCall(e, e.X, nil, "neg", before, want), true
	case e.Op == token.TILDE && types.IsSimd(x.typ):
		if lane != nil && lane.IsFloat() {
			c.errorf(e.At, "~ needs integer lanes, not %s", x.typ)
			return c.invalidOp(e.At), true
		}
		return c.vecCall(e, e.X, nil, "bitnot", before, want), true
	case e.Op == token.NOT && types.IsMask(x.typ):
		return c.vecCall(e, e.X, nil, "bitnot", before, want), true
	case e.Op == token.NOT:
		c.errorf(e.At, "! needs a bool or a Mask, not %s", x.typ)
	default:
		c.errorf(e.At, "%s has no unary %s", x.typ, e.Op)
	}
	return c.invalidOp(e.At), true
}

// vecCall checks node as the call recv.name(args) of a vector's
// method, as userOperator does for a user type's operator.
func (c *Checker) vecCall(node, recv ast.Expr, args []ast.Expr, name string, before moveState, want types.Type) *operand {
	c.restore(before)
	call := &ast.CallExpr{At: node.Pos(), Fun: &ast.SelectorExpr{At: node.Pos(), X: recv, Sel: name}, End: node.Pos()}
	for _, a := range args {
		call.Args = append(call.Args, &ast.Arg{At: a.Pos(), Value: a})
	}
	c.info.OpCalls[node] = call
	return c.expr(call, want)
}

// simdConversion checks T(x) where T or x is a vector: a Simd from an
// array of its lanes and back, a Simd from one of another lane type
// with as many lanes, each lane converted as a number is (SPEC §4.4),
// and a Mask from one of another lane type of the same width. It
// returns false when neither side is a vector.
func (c *Checker) simdConversion(callee *operand, e *ast.CallExpr) (*operand, bool) {
	t := callee.typ
	if isVec(t) {
		var argWant types.Type
		if lane, n, ok := types.SimdShape(t); ok && types.IsSimd(t) {
			argWant = &types.Array{Len: n, Elem: lane}
		}
		x := c.valueExpr(e.Args[0].Value, argWant, "conversion")
		if x.mode == invalid {
			return x, true
		}
		c.consume(x, "convert")
		conv := c.vecConversion(t, x.typ)
		if conv == "" {
			c.errorf(x.pos, "cannot convert %s to %s: a %s converts from an array of its lanes, %s, or from a %s of as many lanes of another type, with as", x.typ, t, t.(*types.Named).Obj.Name(), argWant, t.(*types.Named).Obj.Name())
			return c.invalidOp(e.At), true
		}
		c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: t, Args: []ast.Expr{e.Args[0].Value}, Conv: conv}
		return &operand{mode: value, typ: t, pos: e.At}, true
	}
	if _, isArr := types.Underlying(t).(*types.Array); !isArr {
		return nil, false
	}
	before := c.snapshot()
	x := c.valueExpr(e.Args[0].Value, nil, "conversion")
	if x.mode == invalid || !types.IsSimd(x.typ) {
		c.restore(before)
		return nil, false
	}
	lane, n, _ := types.SimdShape(x.typ)
	at := t.(*types.Array)
	if lane == nil || at.Len != n || !types.Identical(at.Elem, lane) {
		c.errorf(x.pos, "cannot convert %s to %s: a %s converts to [%d]%s", x.typ, t, x.typ, n, lane)
		return c.invalidOp(e.At), true
	}
	c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: t, Args: []ast.Expr{e.Args[0].Value}, Conv: "bits"}
	return &operand{mode: value, typ: t, pos: e.At}, true
}

// vecConversion says how a value of type from becomes a vector of type
// to: "bits" when the representation is the same, "lanes" when each
// lane is converted, "" when it does not.
func (c *Checker) vecConversion(to, from types.Type) string {
	tl, tn, ok := types.SimdShape(to)
	if !ok {
		return ""
	}
	if a, ok := types.Underlying(from).(*types.Array); ok && types.IsSimd(to) {
		if a.Len == tn && types.Identical(a.Elem, tl) {
			return "bits"
		}
		return ""
	}
	fl, fn, ok := types.SimdShape(from)
	if !ok || fn != tn {
		return ""
	}
	switch {
	case types.IsSimd(to) && types.IsSimd(from):
		if types.Identical(fl, tl) {
			return "bits"
		}
		return "lanes"
	case types.IsMask(to) && types.IsMask(from):
		if types.LaneBits(fl) == types.LaneBits(tl) {
			return "bits"
		}
	}
	return ""
}

// simdArrayWant is what an array literal's elements are checked
// against where a Simd is wanted, [1.0, 2.0, 3.0, 4.0] for a
// Simd[f32, 4]: the array of its lanes.
func simdArrayWant(want types.Type) (*types.Array, bool) {
	if !types.IsSimd(want) {
		return nil, false
	}
	lane, n, ok := types.SimdShape(want)
	if !ok {
		return nil, false
	}
	return &types.Array{Len: n, Elem: lane}, true
}

// checkSimdCall holds a call of a vector's named arithmetic to the lane
// types it has meaning for: the wrapping, saturating and checked forms
// and truncate on integer lanes, saturate to integer lanes.
func (c *Checker) checkSimdCall(e *ast.CallExpr) {
	ci := c.info.Calls[e]
	if ci == nil || ci.Fn == nil || !ci.Fn.Builtin || ci.Fn.Recv == nil || ci.Fn.Pkg == nil || ci.Fn.Pkg.Name != "prelude" || ci.Fn.Recv.Obj.Name() != "Simd" || ci.Sig == nil {
		return
	}
	var vt types.Type = ci.Sig.Result
	if n, ok := vt.(*types.Named); ok && !types.IsSimd(n) && len(n.Args) == 1 {
		vt = n.Args[0] // Option[Simd[T, N]]
	}
	lane := simdLane(vt)
	if lane == nil {
		return
	}
	name := ci.Fn.Name()
	switch name {
	case "wrapping_add", "wrapping_sub", "wrapping_mul", "saturating_add", "saturating_sub", "checked_add", "checked_sub", "checked_mul", "truncate", "saturate":
		if lane.IsFloat() {
			c.errorf(e.At, "%s.%s is for integer lanes, and %s's are floats; %s", vt, name, vt, map[bool]string{true: "a float lane never traps", false: "convert with x as " + vt.String()}[name != "truncate" && name != "saturate"])
			return
		}
	}
	if name == "truncate" && len(ci.Sig.Params) == 1 {
		if from := simdLane(ci.Sig.Params[0].Type); from != nil && from.IsFloat() {
			c.errorf(e.At, "%s.truncate keeps the low bits of integer lanes, and %s's are floats; use %s.saturate(x) or x as %s", vt, ci.Sig.Params[0].Type, vt, vt)
		}
	}
}

// vecIndexElem is the element of v[i] on a Simd: one of its lanes.
func vecIndexElem(t types.Type) types.Type {
	if !types.IsSimd(t) {
		return nil
	}
	if lane := simdLane(t); lane != nil {
		return lane
	}
	return t.(*types.Named).Args[0]
}

// simdCompound reports whether a compound assignment on t is the plain
// assignment written out, as for a user type with operators: every
// compound operator a vector has.
func simdCompound(t types.Type, op token.Kind) bool {
	if !isVec(t) {
		return false
	}
	switch op {
	case token.ADD_ASSIGN, token.SUB_ASSIGN, token.MUL_ASSIGN, token.QUO_ASSIGN, token.REM_ASSIGN,
		token.AND_ASSIGN, token.OR_ASSIGN, token.XOR_ASSIGN, token.SHL_ASSIGN, token.SHR_ASSIGN:
		return true
	}
	return false
}

// maskCondition is the message for a Mask where a bool is wanted.
func maskCondition(t types.Type) string {
	return fmt.Sprintf("a %s is not a bool; write m.any() or m.all()", t)
}
