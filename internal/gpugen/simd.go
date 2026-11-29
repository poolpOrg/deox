package gpugen

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Vectors (docs/gpu.md, step 6): a Simd[T, N] is a SPIR-V vector of N
// lanes of T, a Mask[T, N] one of N bools, for N of 2 or 4, which a
// buffer holds at the stride C gives them. An operation is done lane by
// lane through the scalar code, so that each lane keeps the scalar's
// check and rounding, and the lanes are put back together: a device's
// compiler makes vector instructions of them where it has them. And
// the atomics, on the elements of a mut []u32 or mut []i32.

// SPIR-V's vector instructions this file writes.
const (
	opVectorExtractDynamic = 77
	opVectorShuffle        = 79
	opCompositeConstruct   = 80
	opAny                  = 154
	opAll                  = 155

	opAtomicLoad     = 227
	opAtomicStore    = 228
	opAtomicExchange = 229
	opAtomicIAdd     = 234
	opAtomicISub     = 235
	opAtomicSMin     = 236
	opAtomicUMin     = 237
	opAtomicSMax     = 238
	opAtomicUMax     = 239
	opAtomicAnd      = 240
	opAtomicOr       = 241
	opAtomicXor      = 242
)

func isVec(t types.Type) bool { return types.IsSimd(t) || types.IsMask(t) }

// vecShape is a vector's lane type and lane count, refused where the
// device has no vector of them.
func vecShape(t types.Type) (*types.Basic, int) {
	lane, n, ok := types.SimdShape(t)
	if !ok {
		refuse("internal: the vector %s", t)
	}
	if n != 2 && n != 4 {
		refuse("%s does not run on a GPU yet: a device's vectors have 2, 3 or 4 lanes, and 2 and 4 are written so far", t)
	}
	return lane, int(n)
}

// vector is the SPIR-V type of a Simd or a Mask: its id, and its lanes'
// width, 1 for a Mask's.
func (g *gen) vector(t types.Type) (uint32, int, bool) {
	lane, n := vecShape(t)
	if types.IsMask(t) {
		return g.m.typ(fmt.Sprintf("bvec%d", n), opTypeVector, g.boolT, uint32(n)), 1, false
	}
	id, bits, signed := g.scalar(lane)
	if bits < 32 {
		refuse("%s does not run on a GPU yet: lanes of 32 and 64 bits do", t)
	}
	return g.m.typ(fmt.Sprintf("vec%d.%d", n, id), opTypeVector, id, uint32(n)), bits, signed
}

// sizeOf is the bytes of a scalar or a vector in a buffer: a bool's
// u32 is 4.
func (g *gen) sizeOf(t types.Type) int {
	if isVec(t) {
		lane, n := vecShape(t)
		_, bits, _ := g.scalar(lane)
		return n * bits / 8
	}
	_, bits, _ := g.scalar(t)
	if bits == 1 {
		return 4
	}
	return bits / 8
}

// lanes splits a vector of type t into its lanes.
func (g *gen) lanes(v uint32, t types.Type) []uint32 {
	lane, n := vecShape(t)
	var id uint32
	if types.IsMask(t) {
		id = g.boolT
	} else {
		id, _, _ = g.scalar(lane)
	}
	out := make([]uint32, n)
	for k := range out {
		out[k] = g.value(opCompositeExtract, id, v, uint32(k))
	}
	return out
}

// build puts lanes together into a vector of type t.
func (g *gen) build(t types.Type, lanes []uint32) uint32 {
	id, _, _ := g.vector(t)
	return g.value(opCompositeConstruct, id, lanes...)
}

// laneType is a vector's lane type, bool for a Mask.
func laneType(t types.Type) types.Type {
	if types.IsMask(t) {
		return types.Typ[types.Bool]
	}
	lane, _, _ := types.SimdShape(t)
	return lane
}

// laneWise applies f to the lanes of a and b, of the vector type t, into
// a vector of type rt.
func (g *gen) laneWise(t, rt types.Type, a, b uint32, f func(x, y uint32) uint32) uint32 {
	xs := g.lanes(a, t)
	var ys []uint32
	if b != 0 {
		ys = g.lanes(b, t)
	}
	out := make([]uint32, len(xs))
	for k := range xs {
		y := uint32(0)
		if ys != nil {
			y = ys[k]
		}
		out[k] = f(xs[k], y)
	}
	return g.build(rt, out)
}

// compare is a lane's comparison, a bool.
func (g *gen) compare(op token.Kind, lane types.Type, a, b uint32) uint32 {
	if isFloat(lane) {
		return g.floatBinary(op, lane, a, b)
	}
	_, _, signed := g.scalar(lane)
	cmp := map[token.Kind][2]uint32{
		token.EQL: {opIEqual, opIEqual}, token.NEQ: {opINotEqual, opINotEqual},
		token.LSS: {opULessThan, opSLessThan}, token.LEQ: {opULessThanEqual, opSLessThanEqual},
		token.GTR: {opUGreaterThan, opSGreaterThan}, token.GEQ: {opUGreaterThanEqual, opSGreaterThanEqual},
	}[op]
	o := cmp[0]
	if signed {
		o = cmp[1]
	}
	return g.value(o, g.boolT, a, b)
}

// minMax is the C backend's min or max of two lanes (laneMinMax): a NaN
// loses to a number, and of two zeros max is +0 and min -0.
func (g *gen) minMax(lane types.Type, x, y uint32, max bool) uint32 {
	id, bits, _ := g.scalar(lane)
	gt := token.GTR
	if !max {
		gt = token.LSS
	}
	if !isFloat(lane) {
		return g.value(opSelect, id, g.compare(gt, lane, x, y), x, y)
	}
	word := g.u32
	if bits == 64 {
		word = g.u64
	}
	sign := g.value(opShiftRightLogical, word, g.value(opBitcast, word, x), g.m.constInt(word, bits, uint64(bits-1)))
	neg := g.value(opINotEqual, g.boolT, sign, g.m.constInt(word, bits, 0))
	var r uint32
	if max {
		r = g.value(opSelect, id, neg, y, x)
	} else {
		r = g.value(opSelect, id, neg, x, y)
	}
	r = g.value(opSelect, id, g.compare(gt, lane, y, x), y, r)
	r = g.value(opSelect, id, g.compare(gt, lane, x, y), x, r)
	r = g.value(opSelect, id, g.value(opFUnordNotEqual, g.boolT, y, y), x, r)
	return g.value(opSelect, id, g.value(opFUnordNotEqual, g.boolT, x, x), y, r)
}

// vecCall emits a call of a builtin of the prelude's Simd or Mask, or
// reports that fn is not one.
func (g *gen) vecCall(x *ast.CallExpr, ci *checker.CallInfo) (uint32, bool) {
	fn := ci.Fn
	if fn == nil || !fn.Builtin || fn.Pkg == nil || fn.Pkg.Name != "prelude" || fn.Recv == nil {
		return 0, false
	}
	owner := fn.Recv.Obj.Name()
	if owner != "Simd" && owner != "Mask" {
		return 0, false
	}
	rt := g.info.Types[x]
	name := fn.Name()
	if ci.Recv == nil {
		// Simd[T, N].splat(x) and its kin, on the type.
		switch name {
		case "splat":
			lane := laneType(rt)
			_, n := vecShape(rt)
			v := g.exprAs(ci.Args[0], lane)
			ls := make([]uint32, n)
			for k := range ls {
				ls[k] = v
			}
			return g.build(rt, ls), true
		case "load":
			return g.load(ci, rt, x.At), true
		case "wrapping_add", "wrapping_sub", "wrapping_mul":
			id, _, _ := g.vector(rt)
			o := map[string]uint32{"wrapping_add": opIAdd, "wrapping_sub": opISub, "wrapping_mul": opIMul}[name]
			return g.value(o, id, g.expr(ci.Args[0]), g.expr(ci.Args[1])), true
		}
		refuse("Simd's %s does not run on a GPU yet", name)
	}
	t := g.typeOf(ci.Recv)
	lane := laneType(t)
	a := g.expr(ci.Recv)
	arg := func(i int) uint32 { return g.exprAs(ci.Args[i], t) }
	cmps := map[string]token.Kind{"eq": token.EQL, "ne": token.NEQ, "lt": token.LSS, "le": token.LEQ, "gt": token.GTR, "ge": token.GEQ}
	ops := map[string]token.Kind{"add": token.ADD, "sub": token.SUB, "mul": token.MUL, "div": token.QUO}
	if owner == "Mask" {
		switch name {
		case "choose":
			sid, _, _ := g.vector(g.typeOf(ci.Args[0]))
			return g.value(opSelect, sid, a, g.expr(ci.Args[0]), g.expr(ci.Args[1])), true
		case "any":
			return g.value(opAny, g.boolT, a), true
		case "all":
			return g.value(opAll, g.boolT, a), true
		case "count":
			sum := g.m.constInt(g.u64, 64, 0)
			for _, l := range g.lanes(a, t) {
				sum = g.value(opIAdd, g.u64, sum, g.value(opSelect, g.u64, l, g.m.constInt(g.u64, 64, 1), g.m.constInt(g.u64, 64, 0)))
			}
			return sum, true
		case "bitand", "bitor", "bitxor":
			id, _, _ := g.vector(t)
			o := map[string]uint32{"bitand": opLogicalAnd, "bitor": opLogicalOr, "bitxor": opLogicalNotEqual}[name]
			return g.value(o, id, a, arg(0)), true
		case "bitnot":
			id, _, _ := g.vector(t)
			return g.value(opLogicalNot, id, a), true
		case "equals":
			id, _, _ := g.vector(t)
			return g.value(opAll, g.boolT, g.value(opLogicalEqual, id, a, arg(0))), true
		}
		refuse("Mask's %s does not run on a GPU yet", name)
	}
	if op, ok := ops[name]; ok {
		b := arg(0)
		return g.laneWise(t, rt, a, b, func(p, q uint32) uint32 {
			if isFloat(lane) {
				return g.floatBinary(op, lane, p, q)
			}
			return g.arith(op, lane, p, q, lane, nil, x.At)
		}), true
	}
	if op, ok := cmps[name]; ok {
		return g.laneWise(t, rt, a, arg(0), func(p, q uint32) uint32 { return g.compare(op, lane, p, q) }), true
	}
	id, bits, signed := g.vector(t)
	lid, _, _ := g.scalar(lane)
	switch name {
	case "neg":
		return g.laneWise(t, rt, a, 0, func(p, _ uint32) uint32 {
			if isFloat(lane) {
				return g.precise(opFNegate, lid, p)
			}
			if signed {
				min := g.m.constInt(lid, bits, uint64(1)<<(bits-1))
				g.check(g.value(opIEqual, g.boolT, p, min), "integer overflow in negation", x.At)
			}
			return g.value(opSNegate, lid, p)
		}), true
	case "bitand", "bitor", "bitxor":
		o := map[string]uint32{"bitand": opBitwiseAnd, "bitor": opBitwiseOr, "bitxor": opBitwiseXor}[name]
		return g.value(o, id, a, arg(0)), true
	case "bitnot":
		return g.value(opNot, id, a), true
	case "equals":
		m := g.laneWise(t, maskOf(t), a, arg(0), func(p, q uint32) uint32 { return g.compare(token.EQL, lane, p, q) })
		return g.value(opAll, g.boolT, m), true
	case "reverse":
		_, n := vecShape(t)
		idx := []uint32{id, 0, a, a}
		for k := n - 1; k >= 0; k-- {
			idx = append(idx, uint32(k))
		}
		r := g.m.id()
		idx[1] = r
		g.emit(opVectorShuffle, idx...)
		return r, true
	case "min", "max":
		return g.laneWise(t, rt, a, arg(0), func(p, q uint32) uint32 { return g.minMax(lane, p, q, name == "max") }), true
	case "reduce_min", "reduce_max":
		ls := g.lanes(a, t)
		m := ls[0]
		for _, l := range ls[1:] {
			m = g.minMax(lane, m, l, name == "reduce_max")
		}
		return m, true
	case "reduce_sum":
		ls := g.lanes(a, t)
		if isFloat(lane) {
			// A tree of adjacent pairs, as the C backend adds them.
			for len(ls) > 1 {
				var next []uint32
				for k := 0; k < len(ls); k += 2 {
					next = append(next, g.exact(opFAdd, lid, ls[k], ls[k+1]))
				}
				ls = next
			}
			return ls[0], true
		}
		if bits == 64 {
			refuse("reduce_sum of 64-bit lanes does not run on a GPU yet: sum them one by one")
		}
		conv := uint32(opUConvert)
		if signed {
			conv = opSConvert
		}
		sum := g.m.constInt(g.u64, 64, 0)
		for _, l := range ls {
			sum = g.value(opIAdd, g.u64, sum, g.value(conv, g.u64, l))
		}
		var bad uint32
		if signed {
			lo := g.m.constInt(g.u64, 64, uint64(0xFFFF_FFFF_8000_0000))
			hi := g.m.constInt(g.u64, 64, 1<<31-1)
			bad = g.value(opLogicalOr, g.boolT, g.value(opSLessThan, g.boolT, sum, lo), g.value(opSGreaterThan, g.boolT, sum, hi))
		} else {
			bad = g.value(opUGreaterThan, g.boolT, sum, g.m.constInt(g.u64, 64, 1<<32-1))
		}
		g.check(bad, "integer overflow in reduce_sum", x.At)
		return g.value(opUConvert, lid, sum), true
	case "abs":
		return g.laneWise(t, rt, a, 0, func(p, _ uint32) uint32 {
			if isFloat(lane) {
				word := g.u32
				if bits == 64 {
					word = g.u64
				}
				mask := g.m.constInt(word, bits, ^uint64(0)>>(65-bits))
				return g.value(opBitcast, lid, g.value(opBitwiseAnd, word, g.value(opBitcast, word, p), mask))
			}
			if !signed {
				return p
			}
			n := g.arith(token.SUB, lane, g.m.constInt(lid, bits, 0), p, lane, nil, x.At)
			return g.value(opSelect, lid, g.compare(token.LSS, lane, p, g.m.constInt(lid, bits, 0)), n, p)
		}), true
	case "sqrt":
		return g.laneWise(t, rt, a, 0, func(p, _ uint32) uint32 { return g.soft("sqrt", lane, p) }), true
	}
	refuse("Simd's %s does not run on a GPU yet (docs/gpu.md): run the kernel on gpu.cpu()", name)
	return 0, false
}

// maskOf is the Mask of a Simd's shape.
func maskOf(t types.Type) types.Type {
	n := t.(*types.Named)
	for _, p := range []*types.Package{n.Obj.Pkg} {
		if tn, ok := p.Scope.LookupLocal("Mask").(*types.TypeName); ok {
			return tn.Type.(*types.Named).Instantiate(n.Args)
		}
	}
	refuse("internal: no Mask")
	return nil
}

// load emits Simd[T, N].load(xs, i): N elements of a buffer from i,
// the N checked at once as the C backend does.
func (g *gen) load(ci *checker.CallInfo, rt types.Type, pos token.Pos) uint32 {
	id, ok := unparen(ci.Args[0]).(*ast.Ident)
	var b *buffer
	if ok {
		v, _ := g.info.Uses[id].(*types.Var)
		b = g.bufs[v]
	}
	if b == nil {
		refuse("Simd's load reads a kernel's buffer on a GPU: Simd[T, N].load(xs, i)")
	}
	_, n := vecShape(rt)
	i := g.toU64(ci.Args[1])
	length := g.length(b)
	nn := g.m.constInt(g.u64, 64, uint64(n))
	past := g.value(opUGreaterThan, g.boolT, i, length)
	short := g.value(opULessThan, g.boolT, g.value(opISub, g.u64, length, i), nn)
	g.check(g.value(opLogicalOr, g.boolT, past, short), "index out of range", pos)
	ls := make([]uint32, n)
	for k := range ls {
		at := g.value(opIAdd, g.u64, i, g.m.constInt(g.u64, 64, uint64(k)))
		ls[k] = g.value(opLoad, g.elemType(b), g.value(opAccessChain, b.ptr, b.v, g.c32(0), at))
	}
	return g.build(rt, ls)
}

// vecConvert emits a conversion of a vector: its bits, a shuffle, or
// each lane as a number is converted.
func (g *gen) vecConvert(ci *checker.CallInfo, pos token.Pos) uint32 {
	to := ci.ConvType
	switch ci.Conv {
	case "bits":
		from := g.typeOf(ci.Args[0])
		if !isVec(from) {
			refuse("a Simd of an array does not run on a GPU yet: splat or load it")
		}
		if types.IsMask(from) {
			// Bools, whatever the width of the lanes they stand for.
			return g.expr(ci.Args[0])
		}
		id, _, _ := g.vector(to)
		return g.value(opBitcast, id, g.expr(ci.Args[0]))
	case "shuffle":
		id, _, _ := g.vector(to)
		a := g.expr(ci.Args[0])
		b := a
		if len(ci.Args) > 1 {
			b = g.expr(ci.Args[1])
		}
		r := g.m.id()
		ops := []uint32{id, r, a, b}
		for _, l := range ci.Lanes {
			ops = append(ops, uint32(l))
		}
		g.emit(opVectorShuffle, ops...)
		return r
	case "lanes":
		from := g.typeOf(ci.Args[0])
		fl, tl := laneType(from), laneType(to)
		return g.laneWise(from, to, g.expr(ci.Args[0]), 0, func(p, _ uint32) uint32 {
			return g.convertValue(p, fl, tl, false, pos)
		})
	}
	refuse("this conversion of a vector does not run on a GPU yet")
	return 0
}

// atomic emits gpu.atomic_*(&xs, k, v) on an element of a buffer: the
// index checked, the operation one of the device's, at device scope
// with no order, as the CPU's are plain.
func (g *gen) atomic(name string, ci *checker.CallInfo, pos token.Pos) uint32 {
	u, ok := unparen(ci.Args[0]).(*ast.UnaryExpr)
	var b *buffer
	if ok {
		if id, isID := unparen(u.X).(*ast.Ident); isID {
			v, _ := g.info.Uses[id].(*types.Var)
			b = g.bufs[v]
		}
	}
	if b == nil {
		refuse("gpu.%s takes a kernel's buffer on a GPU: gpu.%s(&xs, k, v)", name, name)
	}
	_, _, signed := g.scalar(b.elem)
	i := g.toU64(ci.Args[1])
	g.check(g.value(opUGreaterThanEqual, g.boolT, i, g.length(b)), "index out of range", pos)
	p := g.value(opAccessChain, b.ptr, b.v, g.c32(0), i)
	t := g.elemType(b)
	scope, sem := g.c32(scopeDevice), g.c32(0)
	switch name {
	case "atomic_load":
		return g.value(opAtomicLoad, t, p, scope, sem)
	case "atomic_store":
		g.emit(opAtomicStore, p, scope, sem, g.exprAs(ci.Args[2], b.elem))
		return 0
	}
	v := g.exprAs(ci.Args[2], b.elem)
	op := map[string]uint32{
		"atomic_add": opAtomicIAdd, "atomic_sub": opAtomicISub, "atomic_and": opAtomicAnd,
		"atomic_or": opAtomicOr, "atomic_xor": opAtomicXor, "atomic_exchange": opAtomicExchange,
		"atomic_min": opAtomicUMin, "atomic_max": opAtomicUMax,
	}[name]
	if signed && name == "atomic_min" {
		op = opAtomicSMin
	}
	if signed && name == "atomic_max" {
		op = opAtomicSMax
	}
	if op == 0 {
		refuse("internal: gpu.%s", name)
	}
	return g.value(op, t, p, scope, sem, v)
}
