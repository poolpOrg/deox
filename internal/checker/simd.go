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
	case types.Float:
		return "f64"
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
	if el := types.SecretElem(n.Args[0]); el != nil {
		// Secret lanes (docs/secrets.md, "Secrets in vectors"): a
		// secret of an integer lane type. Secret[T] holds integers
		// only, so the lane is one when it is 8 to 64 bits.
		if lt, ok := el.(*types.Basic); ok && !types.IsLaneType(lt) {
			c.chapterf(chapterSimd, pos, "%s is not a lane type: a secret lane is Secret of i8 to i64 or u8 to u64; write %s[Secret[%s], %s]", n.Args[0], name, laneInstead(lt), n.Args[1])
			return false
		}
	} else if lt, ok := n.Args[0].(*types.Basic); ok && !types.IsLaneType(lt) {
		c.chapterf(chapterSimd, pos, "%s is not a lane type: a lane is i8 to i64, u8 to u64, f16, bf16, f32 or f64; write %s[%s, %s]", lt, name, laneInstead(lt), n.Args[1])
		return false
	} else if !ok {
		if _, isParam := n.Args[0].(*types.TypeParam); !isParam {
			c.chapterf(chapterSimd, pos, "%s is not a lane type: a lane is i8 to i64, u8 to u64, f16, bf16, f32 or f64", n.Args[0])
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
		c.chapterf(chapterSimd, pos, "%s: a %s has a power of two lanes; write %s[%s, %d] and leave a lane unused", t, name, name, n.Args[0], next)
		return false
	}
	if lt, ok := n.Args[0].(*types.Basic); ok {
		if bits := types.LaneBits(lt) * cv.Val; bits > 512 {
			c.chapterf(chapterSimd, pos, "%s is %d bits, and a %s is at most 512: write %s[%s, %d], or two of them", t, bits, name, name, lt, 512/types.LaneBits(lt))
			return false
		}
	}
	return true
}

// simdLane is the lane type of a Simd or a Mask with concrete lanes,
// the number a secret lane wraps for Secret lanes.
func simdLane(t types.Type) *types.Basic {
	if n, ok := t.(*types.Named); ok && len(n.Args) == 2 {
		arg := n.Args[0]
		if el := types.SecretElem(arg); el != nil {
			arg = el
		}
		if b, ok := arg.(*types.Basic); ok {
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
	// A public vector beside one of secret lanes is taken as secret, as
	// a public number is beside a secret (docs/secrets.md); & | ^ are
	// the operators secret lanes have, and they commute, so the call is
	// made on the secret side with the public one evaluated first when
	// it is written first.
	mixed := false
	switch {
	case types.SecretLanes(x.typ) && types.Identical(y.typ, types.PublicLanes(x.typ)):
		mixed = true
	case types.SecretLanes(y.typ) && types.Identical(x.typ, types.PublicLanes(y.typ)):
		mixed, vt = true, y.typ
	}
	if mixed && (e.Op == token.AND || e.Op == token.OR || e.Op == token.XOR) {
		name := map[token.Kind]string{token.AND: "bitand", token.OR: "bitor", token.XOR: "bitxor"}[e.Op]
		if types.SecretLanes(x.typ) {
			return c.vecCall(e, e.X, []ast.Expr{e.Y}, name, before, want), true
		}
		op := c.vecCall(e, e.Y, []ast.Expr{e.X}, name, before, want)
		if ci := c.info.Calls[c.info.OpCalls[e]]; ci != nil {
			ci.ArgsFirst = true
		}
		return op, true
	}
	if !mixed && !types.Identical(x.typ, y.typ) {
		other := y
		if !isVec(x.typ) {
			other = x
		}
		if types.IsSimd(vt) && (other.isUntyped() || types.IsNumeric(other.typ)) {
			c.chapterf(chapterSimd, e.At, "cannot apply %s to %s and %s; both operands of %s have one type: write v %s %s.splat(k)", e.Op, x.typ, y.typ, e.Op, e.Op, vt)
		} else {
			c.chapterf(chapterSimd, e.At, "mismatched types %s and %s; there are no implicit conversions, convert one side explicitly", x.typ, y.typ)
		}
		return c.invalidOp(e.At), true
	}
	lane := simdLane(vt)
	mask := types.IsMask(vt)
	switch e.Op {
	case token.EQL, token.NEQ:
		if types.SecretLanes(vt) {
			c.chapterf(chapterSimd, e.At, "%s compares secret lanes and gives a bool, which shows in the time taken; XOR them and declassify where the answer is meant to be known", secretText(e))
			return c.invalidOp(e.At), true
		}
		// The equals method: every lane, giving one bool.
		return nil, false
	case token.LSS, token.LEQ, token.GTR, token.GEQ:
		if mask {
			c.chapterf(chapterSimd, e.At, "%s has no order; compare masks with == and !=", vt)
		} else {
			c.chapterf(chapterSimd, e.At, "%s has no order, and %s gives a bool; compare the lanes with a.%s(b), a Mask, and use .any(), .all() or .choose()", vt, e.Op, map[token.Kind]string{token.LSS: "lt", token.LEQ: "le", token.GTR: "gt", token.GEQ: "ge"}[e.Op])
		}
		return c.invalidOp(e.At), true
	case token.AND, token.OR, token.XOR:
		if !mask && lane != nil && lane.IsFloat() {
			c.chapterf(chapterSimd, e.At, "%s needs integer lanes, not %s; reinterpret the bits as integers first", e.Op, vt)
			return c.invalidOp(e.At), true
		}
		name := map[token.Kind]string{token.AND: "bitand", token.OR: "bitor", token.XOR: "bitxor"}[e.Op]
		return c.vecCall(e, e.X, []ast.Expr{e.Y}, name, before, want), true
	}
	if mask {
		c.chapterf(chapterSimd, e.At, "%s has &, |, ^ and !, lane by lane, and no %s", vt, e.Op)
		return c.invalidOp(e.At), true
	}
	switch e.Op {
	case token.QUO:
		if lane != nil && !lane.IsFloat() {
			c.chapterf(chapterSimd, e.At, "%s has no /: no target divides integer lanes; divide lane by lane, q[i] = a[i] / b[i], or shift", vt)
			return c.invalidOp(e.At), true
		}
	case token.REM:
		c.chapterf(chapterSimd, e.At, "%s has no %%: no target has it on lanes; compute it lane by lane, r[i] = a[i] %% b[i]", vt)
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
		c.chapterf(chapterSimd, e.At, "cannot shift %s", x.typ)
		return c.invalidOp(e.At), true
	}
	if lane := simdLane(x.typ); lane != nil && lane.IsFloat() {
		c.chapterf(chapterSimd, e.At, "%s needs integer lanes, not %s", e.Op, x.typ)
		return c.invalidOp(e.At), true
	}
	if isVec(y.typ) {
		c.chapterf(chapterSimd, y.pos, "a shift of a %s takes one count for every lane, an integer, not %s; shift lane by lane for a count each", x.typ, y.typ)
		return c.invalidOp(e.At), true
	}
	if !types.IsInteger(y.typ) {
		c.chapterf(chapterSimd, y.pos, "shift count must be an integer, not %s", y.typ)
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
			c.chapterf(chapterSimd, e.At, "cannot negate %s, whose lanes are unsigned", x.typ)
			return c.invalidOp(e.At), true
		}
		return c.vecCall(e, e.X, nil, "neg", before, want), true
	case e.Op == token.TILDE && types.IsSimd(x.typ):
		if lane != nil && lane.IsFloat() {
			c.chapterf(chapterSimd, e.At, "~ needs integer lanes, not %s", x.typ)
			return c.invalidOp(e.At), true
		}
		return c.vecCall(e, e.X, nil, "bitnot", before, want), true
	case e.Op == token.NOT && types.IsMask(x.typ):
		return c.vecCall(e, e.X, nil, "bitnot", before, want), true
	case e.Op == token.NOT:
		c.chapterf(chapterSimd, e.At, "! needs a bool or a Mask, not %s", x.typ)
	default:
		c.chapterf(chapterSimd, e.At, "%s has no unary %s", x.typ, e.Op)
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
		if _, n, ok := types.SimdShape(t); ok && types.IsSimd(t) {
			argWant = &types.Array{Len: n, Elem: types.LaneType(t)}
		}
		x := c.valueExpr(e.Args[0].Value, argWant, "conversion")
		if x.mode == invalid {
			return x, true
		}
		c.consume(x, "convert")
		conv := c.vecConversion(t, x.typ)
		if conv == "" && types.HoldsSecret(x.typ) {
			if types.HoldsSecret(t) {
				c.chapterf(chapterSimd, x.pos, "cannot convert %s to %s: a lane converted as a number is checked, a branch on each secret; truncate with %s.truncate(%s), or widen lane by lane", x.typ, t, t, secretText(e.Args[0].Value))
			} else {
				c.chapterf(chapterSimd, x.pos, "cannot convert %s to %s: its lanes are secret; declassify(%s) gives them, where they are meant to be seen", x.typ, t, secretText(e.Args[0].Value))
			}
			return c.invalidOp(e.At), true
		}
		if conv == "" {
			c.chapterf(chapterSimd, x.pos, "cannot convert %s to %s: a %s converts from an array of its lanes, %s, or from a %s of as many lanes of another type, with as", x.typ, t, t.(*types.Named).Obj.Name(), argWant, t.(*types.Named).Obj.Name())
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
	_, n, ok := types.SimdShape(x.typ)
	lane := types.LaneType(x.typ)
	at := t.(*types.Array)
	if !ok || at.Len != n || !types.Identical(at.Elem, lane) {
		c.chapterf(chapterSimd, x.pos, "cannot convert %s to %s: a %s converts to [%d]%s", x.typ, t, x.typ, n, lane)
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
	// Secrecy goes up with no conversion written and never comes down
	// but through declassify (docs/secrets.md).
	secretTo := types.SecretLanes(to)
	if a, ok := types.Underlying(from).(*types.Array); ok && types.IsSimd(to) {
		el := a.Elem
		if e := types.SecretElem(el); e != nil {
			if !secretTo {
				return ""
			}
			el = e
		}
		if a.Len == tn && types.Identical(el, tl) {
			return "bits"
		}
		return ""
	}
	fl, fn, ok := types.SimdShape(from)
	if !ok || fn != tn || types.SecretLanes(from) && !secretTo {
		return ""
	}
	switch {
	case types.IsSimd(to) && types.IsSimd(from):
		if types.Identical(fl, tl) {
			return "bits"
		}
		if types.SecretLanes(from) {
			// Each lane converted as a number is, under §4.4, traps
			// when it does not fit: a branch on every lane.
			return ""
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
	_, n, ok := types.SimdShape(want)
	if !ok {
		return nil, false
	}
	return &types.Array{Len: n, Elem: types.LaneType(want)}, true
}

// checkSimdCall holds a call of a vector's named arithmetic to the lane
// types it has meaning for: the wrapping, saturating and checked forms
// and truncate on integer lanes, saturate to integer lanes.
func (c *Checker) checkSimdCall(e *ast.CallExpr) {
	if c.secretLanesCall(e) {
		return
	}
	ci := c.info.Calls[e]
	if ci == nil || ci.Fn == nil || !ci.Fn.Builtin || ci.Fn.Recv == nil || ci.Fn.Pkg == nil || ci.Fn.Pkg.Name != "prelude" || ci.Fn.Recv.Obj.Name() != "Simd" || ci.Sig == nil {
		return
	}
	var vt types.Type = ci.Sig.Result
	if ci.Sig.Recv != nil {
		vt = ci.Sig.Recv.Type
	} else if n, ok := vt.(*types.Named); ok && !types.IsSimd(n) && len(n.Args) == 1 {
		vt = n.Args[0] // Option[Simd[T, N]]
	}
	lane := simdLane(vt)
	if lane == nil {
		return
	}
	name := ci.Fn.Name()
	switch name {
	case "sqrt", "floor", "ceil", "trunc", "round", "fma":
		if !lane.IsFloat() {
			_, n, _ := types.SimdShape(vt)
			to := "f64"
			if n > 8 {
				to = "f32"
			}
			c.chapterf(chapterSimd, e.At, "%s is for float lanes, and %s's are integers; convert first, x as Simd[%s, %d]", name, vt, to, n)
		} else if name == "fma" && lane.IsHalf() {
			// x * y + z rounded to f32 and then to 16 bits rounds twice
			// (docs/f16.md, open questions).
			_, n, _ := types.SimdShape(vt)
			c.chapterf(chapterSimd, e.At, "%s has no fma, which would round twice in %s (docs/f16.md, open questions); write a * b + c, which rounds each step, or compute in Simd[f32, %d]", vt, lane, n)
		}
		return
	case "abs":
		if lane.IsUnsigned() {
			c.chapterf(chapterSimd, e.At, "abs of %s, whose lanes are unsigned and have no sign: the vector is its own abs", vt)
		}
		return
	}
	switch name {
	case "wrapping_add", "wrapping_sub", "wrapping_mul", "saturating_add", "saturating_sub", "checked_add", "checked_sub", "checked_mul", "truncate", "saturate":
		if lane.IsFloat() {
			c.chapterf(chapterSimd, e.At, "%s.%s is for integer lanes, and %s's are floats; %s", vt, name, vt, map[bool]string{true: "a float lane never traps", false: "convert with x as " + vt.String()}[name != "truncate" && name != "saturate"])
			return
		}
	}
	if name == "truncate" && len(ci.Sig.Params) == 1 {
		if from := simdLane(ci.Sig.Params[0].Type); from != nil && from.IsFloat() {
			c.chapterf(chapterSimd, e.At, "%s.truncate keeps the low bits of integer lanes, and %s's are floats; use %s.saturate(x) or x as %s", vt, ci.Sig.Params[0].Type, vt, vt)
		}
	}
}

// secretLaneOps are the operations of a Simd or a Mask of secret lanes
// (docs/secrets.md, "Secrets in vectors"): what is straight-line code
// on every target, as the scalar rules allow on a Secret[T]. Each lane
// is a secret, so the rest is refused for the reason it is on one.
var secretLaneOps = map[string]bool{
	"splat": true, "load": true, "store": true, "load_first": true, "store_first": true, "prefix": true,
	"bitand": true, "bitor": true, "bitxor": true, "bitnot": true,
	"shl": true, "shr": true,
	"wrapping_add": true, "wrapping_sub": true, "wrapping_mul": true,
	"truncate": true, "reverse": true, "choose": true,
}

// secretLanesCall refuses a builtin method of a Simd or a Mask that is
// not among secretLaneOps where a vector of secret lanes is its
// receiver, an operand or its result, and a shift by a secret count.
// It reports whether it found an error.
func (c *Checker) secretLanesCall(e *ast.CallExpr) bool {
	ci := c.info.Calls[e]
	if ci == nil || ci.Fn == nil || !ci.Fn.Builtin || ci.Fn.Recv == nil || ci.Fn.Pkg == nil || ci.Fn.Pkg.Name != "prelude" || ci.Sig == nil {
		return false
	}
	if on := ci.Fn.Recv.Obj.Name(); on != "Simd" && on != "Mask" {
		return false
	}
	var vt types.Type
	for _, t := range append(sigTypes(ci.Sig), ci.Sig.Result) {
		if n, ok := t.(*types.Named); ok && !isVec(n) && len(n.Args) == 1 {
			t = n.Args[0] // Option[Simd[T, N]]
		}
		if types.SecretLanes(t) || mayBeSecretLanes(t) {
			vt = t
			break
		}
	}
	if vt == nil {
		return false
	}
	name := ci.Fn.Name()
	text := secretText(e)
	if tp, ok := types.LaneType(vt).(*types.TypeParam); ok {
		// Generic code over Simd[T, N] is compiled for every T it is
		// called with, Secret[u32] among them, unless a bound says T is
		// a number.
		if !secretLaneOps[name] {
			c.chapterf(chapterSimd, e.At, "%s may run on secret lanes, since %s is any type and Secret[u32] among them; bound it, %s: numeric, for a public number", text, tp.Name, tp.Name)
			return true
		}
		return false
	}
	if (name == "shl" || name == "shr") && len(ci.Sig.Params) == 1 && types.IsSecret(ci.Sig.Params[0].Type) {
		c.chapterf(chapterSimd, e.At, "%s shifts by a secret count, which may take time that depends on it; shift by a public amount", text)
		return true
	}
	if secretLaneOps[name] {
		return false
	}
	vn := fmt.Sprintf("Simd[%s, %s]", types.LaneType(vt), vt.(*types.Named).Args[1])
	operand := "v"
	if ci.Recv != nil {
		operand = secretText(ci.Recv)
	} else if len(ci.Args) > 0 {
		operand = secretText(ci.Args[0])
	}
	switch name {
	case "add", "sub", "mul":
		c.chapterf(chapterSimd, e.At, "%s traps when a lane overflows, a branch on a secret; write %s.wrapping_%s(%s, %s)", text, vn, name, operand, secretText(ci.Args[0]))
	case "neg":
		c.chapterf(chapterSimd, e.At, "%s traps on the smallest value, a branch on a secret; write %s.wrapping_sub(%s.splat(0), %s)", text, vn, vn, operand)
	case "equals", "eq", "ne", "lt", "le", "gt", "ge":
		c.chapterf(chapterSimd, e.At, "%s compares secret lanes, which is not built yet (docs/secrets.md, \"Secrets in vectors\"); XOR them, and declassify where the answer is meant to be known", text)
	case "saturating_add", "saturating_sub", "checked_add", "checked_sub", "checked_mul", "min", "max", "abs":
		c.chapterf(chapterSimd, e.At, "%s picks by the value of a secret lane, which a compiler may do with a branch; use the wrapping forms and masks", text)
	default:
		c.chapterf(chapterSimd, e.At, "%s lets out what the secret lanes of %s hold; declassify(%s) gives them, where they are meant to be seen", text, operand, operand)
	}
	return true
}

// mayBeSecretLanes reports whether t is a Simd or a Mask whose lane is
// a type parameter that a secret satisfies: one with no bound that
// Secret[T] does not satisfy, numeric, equatable, ordered or hashable.
func mayBeSecretLanes(t types.Type) bool {
	tp, ok := types.LaneType(t).(*types.TypeParam)
	if !ok {
		return false
	}
	return !types.IsNumeric(tp) && !types.IsEquatable(tp) && !types.IsOrdered(tp) && !types.IsHashable(tp)
}

// sigTypes is the receiver's type and the parameters' of sig.
func sigTypes(sig *types.Signature) []types.Type {
	var ts []types.Type
	if sig.Recv != nil {
		ts = append(ts, sig.Recv.Type)
	}
	for _, p := range sig.Params {
		ts = append(ts, p.Type)
	}
	return ts
}

// vecIndexElem is the element of v[i] on a Simd: one of its lanes.
func vecIndexElem(t types.Type) types.Type {
	if !types.IsSimd(t) {
		return nil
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

// simdLaneOp reports whether name is an operation of a Simd that the
// checker types itself, since its result is not the receiver's type
// and no signature can say what it is: a shuffle has as many lanes as
// its literal, and to_bits gives the unsigned integers of the lanes'
// width.
func simdLaneOp(name string) bool {
	switch name {
	case "shuffle", "shuffle_with", "to_bits":
		return true
	}
	return false
}

// simdBits is the Simd of unsigned integers as wide as t's lanes, when
// they are floats.
func simdBits(t types.Type) (types.Type, bool) {
	lane, n, ok := types.SimdShape(t)
	if !ok || !lane.IsFloat() {
		return nil, false
	}
	word := types.Typ[types.U64]
	switch {
	case lane.IsHalf():
		word = types.Typ[types.U16]
	case lane.Kind == types.F32:
		word = types.Typ[types.U32]
	}
	return t.(*types.Named).Origin().Instantiate([]types.Type{word, &types.ConstValue{Val: n}}), true
}

// simdLaneCall checks v.shuffle(lanes), a.shuffle_with(b, lanes),
// v.to_bits() and Simd[T, N].from_bits(u). The first three are called
// on a value, the receiver of callee; each is recorded as a conversion
// of its operands, Conv "shuffle" with the lanes in Lanes, or "bits".
func (c *Checker) simdLaneCall(callee *operand, e *ast.CallExpr) *operand {
	name := callee.conv[len("simd_"):]
	t := callee.typ
	if name == "from_bits" {
		return c.simdFromBits(t, e)
	}
	recv := e.Fun.(*ast.SelectorExpr).X
	if name == "to_bits" {
		bits, ok := simdBits(t)
		if !ok && simdLane(t) == nil {
			c.chapterf(chapterSimd, e.At, "to_bits gives the encodings of float lanes, and %s's are a type parameter's; call it where the lanes are floats", t)
			c.checkArgs(e)
			return c.invalidOp(e.At)
		}
		if !ok {
			c.chapterf(chapterSimd, e.At, "to_bits gives the encodings of float lanes, and %s's are integers, which are their own", t)
			c.checkArgs(e)
			return c.invalidOp(e.At)
		}
		if len(e.Args) != 0 {
			c.chapterf(chapterSimd, e.At, "to_bits takes no arguments: v.to_bits()")
			c.checkArgs(e)
			return c.invalidOp(e.At)
		}
		c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: bits, Args: []ast.Expr{recv}, Conv: "bits"}
		return &operand{mode: value, typ: bits, pos: e.At}
	}
	// A shuffle: the lanes are the last argument, a literal of integer
	// literals, and for shuffle_with the other vector comes first.
	want := 1
	usage := "v.shuffle([3, 2, 1, 0])"
	if name == "shuffle_with" {
		want, usage = 2, "a.shuffle_with(b, [0, 4, 1, 5])"
	}
	if len(e.Args) != want {
		c.chapterf(chapterSimd, e.At, "%s takes %s: %s", name, map[bool]string{true: "the lanes", false: "the other vector and the lanes"}[want == 1], usage)
		c.checkArgs(e)
		return c.invalidOp(e.At)
	}
	args := []ast.Expr{recv}
	ok := true
	if want == 2 {
		other := e.Args[0].Value
		x := c.expr(other, t)
		if x.mode == invalid {
			ok = false
		} else if !types.Identical(x.typ, t) {
			c.chapterf(chapterSimd, x.pos, "%s shuffles two vectors of one type, and this is %s, not %s", name, x.typ, t)
			ok = false
		}
		args = append(args, other)
	}
	lanesArg := e.Args[want-1].Value
	lit, isLit := unparenExpr(lanesArg).(*ast.ArrayLit)
	var lanes []int64
	if isLit && lit.Type == nil {
		for _, el := range lit.Elems {
			bl, isInt := unparenExpr(el).(*ast.BasicLit)
			v, good := int64(0), false
			if isInt && bl.Kind == token.INT {
				v, good = intConst(bl.Lit)
			}
			if !good {
				isLit = false
				break
			}
			lanes = append(lanes, v)
		}
	} else {
		isLit = false
	}
	// The lanes are checked as an array of sizes, so that every
	// expression has its type, whatever is said of them below.
	var lanesWant types.Type = types.Typ[types.Size]
	if isLit {
		lanesWant = &types.Array{Len: int64(len(lanes)), Elem: types.Typ[types.Size]}
	}
	if isLit {
		c.expr(lanesArg, lanesWant)
	} else {
		c.expr(lanesArg, nil)
		c.chapterf(chapterSimd, lanesArg.Pos(), "the lanes of a shuffle are a literal, [3, 2, 1, 0]: the instruction is chosen when the program is compiled")
		return c.invalidOp(e.At)
	}
	lane, n, concrete := types.SimdShape(t)
	have := n * int64(want)
	for i, v := range lanes {
		if concrete && (v < 0 || v >= have) {
			from := fmt.Sprintf("a %s has lanes 0 to %d", t, have-1)
			if want == 2 {
				from = fmt.Sprintf("the lanes of two %s are 0 to %d, a's and then b's", t, have-1)
			}
			c.chapterf(chapterSimd, lit.Elems[i].Pos(), "lane %d is not there: %s", v, from)
			ok = false
		}
	}
	elem := t.(*types.Named).Args[0]
	if lane != nil {
		elem = lane
	}
	res := t.(*types.Named).Origin().Instantiate([]types.Type{elem, &types.ConstValue{Val: int64(len(lanes))}})
	if !c.checkSimdShape(res, lanesArg.Pos()) || !ok {
		return c.invalidOp(e.At)
	}
	c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: res, Args: args, Conv: "shuffle", Lanes: lanes}
	return &operand{mode: value, typ: res, pos: e.At}
}

// simdFromBits checks Simd[T, N].from_bits(v): the bits of v, a Simd
// of the same width, under t's lanes. Lane i of the result is what a
// little-endian target's memory holds at its bytes, as on every target
// deox has, so a Simd[u8, 16] is a Simd[u32, 4] of four
// little-endian words. Float lanes are the common case, from the
// unsigned integers of their width, which is what an untyped argument
// is taken as.
func (c *Checker) simdFromBits(t types.Type, e *ast.CallExpr) *operand {
	tl, tn, ok := types.SimdShape(t)
	if !ok {
		c.chapterf(chapterSimd, e.At, "from_bits needs the lanes known; call %s.from_bits where they are a lane type", t)
		c.checkArgs(e)
		return c.invalidOp(e.At)
	}
	width := types.LaneBits(tl) * tn
	if len(e.Args) != 1 || e.Args[0].Name != "" {
		c.chapterf(chapterSimd, e.At, "%s.from_bits takes one Simd of %d bits", t, width)
		c.checkArgs(e)
		return c.invalidOp(e.At)
	}
	want := t
	if bits, ok := simdBits(t); ok {
		want = bits
	}
	x := c.expr(e.Args[0].Value, want)
	if x.mode == invalid {
		return x
	}
	if x.isUntyped() {
		c.assignTo(x, want, t.String()+".from_bits", x.pos)
		x.typ = want
	}
	fl, fn, ok := types.SimdShape(x.typ)
	if !ok || !types.IsSimd(x.typ) || types.LaneBits(fl)*fn != width {
		c.chapterf(chapterSimd, x.pos, "%s.from_bits takes a Simd of %d bits, the same bits under other lanes, and %s is not one; write %s.from_bits(v) with v a %s", t, width, x.typ, t, sameWidth(t, tl, width))
		return c.invalidOp(e.At)
	}
	c.consume(x, "convert")
	c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: t, Args: []ast.Expr{e.Args[0].Value}, Conv: "bits"}
	return &operand{mode: value, typ: t, pos: e.At}
}

// sameWidth names a Simd of width bits other than t, for a message.
func sameWidth(t types.Type, tl *types.Basic, width int64) string {
	lane := types.Typ[types.U8]
	if tl.Kind == types.U8 {
		lane = types.Typ[types.U32]
	}
	return t.(*types.Named).Origin().Instantiate([]types.Type{lane, &types.ConstValue{Val: width / types.LaneBits(lane)}}).String()
}

// checkArgs checks a call's arguments for their own errors, when the
// call itself is refused.
func (c *Checker) checkArgs(e *ast.CallExpr) {
	for _, a := range e.Args {
		c.expr(a.Value, nil)
	}
}

// declassifyLanes checks declassify(v) of a vector of secret lanes,
// which gives the vector of the numbers they wrap, Simd[u32, 4] for a
// Simd[Secret[u32], 4]: a conversion of the bits, since the two have
// one representation. It returns false when the argument is no such
// vector, and declassify is then the prelude's function of a secret.
func (c *Checker) declassifyLanes(e *ast.CallExpr) (*operand, bool) {
	if len(e.Args) != 1 || e.Args[0].Name != "" {
		return nil, false
	}
	before := c.snapshot()
	x := c.valueExpr(e.Args[0].Value, nil, "argument")
	if x.mode == invalid || !types.SecretLanes(x.typ) {
		c.restore(before)
		return nil, false
	}
	c.consume(x, "declassify")
	t := types.PublicLanes(x.typ)
	c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: t, Args: []ast.Expr{e.Args[0].Value}, Conv: "bits"}
	return &operand{mode: value, typ: t, pos: e.At}, true
}
