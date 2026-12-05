package cgen

// The 16-bit floats in IR (docs/f16.md): a value is its bits, an i16,
// and every operation widens to f32, computes there and rounds back,
// which is the correctly rounded 16-bit result. The widening and the
// rounding are the processor's on arm64, where the IR's half converts
// with fcvt as the C unit's _Float16 does; for bf16 they are a few
// integer instructions written here; for f16 elsewhere they are the C
// runtime's, through a bridge, so that both backends give the same
// bits. A conversion from more than 24 bits, an f64 or an integer,
// rounds once in the runtime (round to odd at 24 bits first).

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// halfBasic is t's basic type when it is a 16-bit float, or nil.
func halfBasic(t types.Type) *types.Basic {
	if b := basicOf(t); b != nil && b.IsHalf() {
		return b
	}
	return nil
}

// halfNative reports whether the target converts f16 in an instruction
// the IR's half reaches: arm64's fcvt.
func (l *llGen) halfNative() bool {
	return l.g.info.Target.Resolve().Arch == "arm64"
}

// halfBits spells the constant f, rounded once into b, as its bits.
func halfBits(b *types.Basic, f float64) string {
	return strconv.Itoa(int(types.HalfBits(b.Kind, types.RoundHalfFloat64(b.Kind, f))))
}

// halfToF32 widens v, the bits of a b, to its f32, which is exact.
func (l *llGen) halfToF32(b *types.Basic, v string) string {
	r := l.tmp()
	switch {
	case b.Kind == types.BF16:
		w, s := l.tmp(), l.tmp()
		l.emit("%s = zext i16 %s to i32", w, v)
		l.emit("%s = shl i32 %s, 16", s, w)
		l.emit("%s = bitcast i32 %s to float", r, s)
	case l.halfNative():
		h := l.tmp()
		l.emit("%s = bitcast i16 %s to half", h, v)
		l.emit("%s = fpext half %s to float", r, h)
	default:
		fn := l.rtBridge("dxb_rt_f16_to_f32", "double dxb_rt_f16_to_f32(uint64_t b) { return dx_f16_to_f32((dx_f16){ (uint16_t)b }); }", "declare double @dxb_rt_f16_to_f32(i64)")
		w, d := l.tmp(), l.tmp()
		l.emit("%s = zext i16 %s to i64", w, v)
		l.emit("%s = call double @%s(i64 %s)", d, fn, w)
		l.emit("%s = fptrunc double %s to float", r, d)
	}
	return r
}

// halfToF64 widens v, the bits of a b, to its f64.
func (l *llGen) halfToF64(b *types.Basic, v string) string {
	f := l.halfToF32(b, v)
	r := l.tmp()
	l.emit("%s = fpext float %s to double", r, f)
	return r
}

// halfFromF32 rounds f, an f32, to nearest even into b.
func (l *llGen) halfFromF32(b *types.Basic, f string) string {
	r := l.tmp()
	switch {
	case b.Kind == types.BF16:
		// deox_core.h's dx_bf16_from_f32: a NaN made quiet, anything
		// else rounded on bit 16.
		u, a, nan, hi, odd, s1, s2, rr, q, sel := l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp()
		l.emit("%s = bitcast float %s to i32", u, f)
		l.emit("%s = and i32 %s, 2147483647", a, u)
		l.emit("%s = icmp ugt i32 %s, 2139095040", nan, a)
		l.emit("%s = lshr i32 %s, 16", hi, u)
		l.emit("%s = and i32 %s, 1", odd, hi)
		l.emit("%s = add i32 %s, 32767", s1, u)
		l.emit("%s = add i32 %s, %s", s2, s1, odd)
		l.emit("%s = lshr i32 %s, 16", rr, s2)
		l.emit("%s = or i32 %s, 64", q, hi)
		l.emit("%s = select i1 %s, i32 %s, i32 %s", sel, nan, q, rr)
		l.emit("%s = trunc i32 %s to i16", r, sel)
	case l.halfNative():
		h := l.tmp()
		l.emit("%s = fptrunc float %s to half", h, f)
		l.emit("%s = bitcast half %s to i16", r, h)
	default:
		fn := l.rtBridge("dxb_rt_f16_from_f32", "uint64_t dxb_rt_f16_from_f32(double f) { return dx_f16_from_f32((dx_f32)f).bits; }", "declare i64 @dxb_rt_f16_from_f32(double)")
		d, w := l.tmp(), l.tmp()
		l.emit("%s = fpext float %s to double", d, f)
		l.emit("%s = call i64 @%s(double %s)", w, fn, d)
		l.emit("%s = trunc i64 %s to i16", r, w)
	}
	return r
}

// halfFromWide rounds v, an f64 or an integer of any width, once into
// b, in the runtime.
func (l *llGen) halfFromWide(b *types.Basic, v llVal) string {
	fb := basicOf(v.t)
	var fn, cT, irT, arg string
	switch {
	case fb.IsFloat() || fb.Kind == types.UntypedFloat:
		fn, cT, irT, arg = "f64", "double", "double", v.v
	case isSignedKind(fb):
		fn, cT, irT, arg = "i128", "__int128", "i128", l.toI128(v, "sext")
	default:
		fn, cT, irT, arg = "u128", "unsigned __int128", "i128", l.toI128(v, "zext")
	}
	name := "dxb_rt_" + b.Name + "_from_" + fn
	if irT == "i128" && !l.hasInt128() {
		// By address, where C's 128-bit integer is a struct (i128ByAddr).
		name += "_p"
		l.rtBridge(name, "uint64_t "+name+"(dx_"+fn+" const *v) { return dx_"+b.Name+"_from_"+fn+"(*v).bits; }", "declare i64 @"+name+"(ptr)")
		irT, arg = "ptr", l.i128ByAddr(arg)
	} else {
		l.rtBridge(name, "uint64_t "+name+"("+cT+" v) { return dx_"+b.Name+"_from_"+fn+"(v).bits; }", "declare i64 @"+name+"("+irT+")")
	}
	w, r := l.tmp(), l.tmp()
	l.emit("%s = call i64 @%s(%s %s)", w, name, irT, arg)
	l.emit("%s = trunc i64 %s to i16", r, w)
	return r
}

// toI128 extends v, an integer, to 128 bits.
func (l *llGen) toI128(v llVal, ext string) string {
	ty := l.scalar(v.t)
	if ty == "i128" {
		return v.v
	}
	r := l.tmp()
	l.emit("%s = %s %s %s to i128", r, ext, ty, v.v)
	return r
}

// halfConvert converts v where the source or the target, tb, is a
// 16-bit float, each rounding once. A 16-bit float to an integer is
// not one: it is reported false, for the caller to convert its f64.
func (l *llGen) halfConvert(v llVal, to types.Type) (llVal, bool) {
	fb, tb := basicOf(v.t), basicOf(to)
	switch {
	case fb.IsHalf() && tb.IsHalf() && fb.Kind == tb.Kind:
		return llVal{t: to, v: v.v}, true
	case fb.IsHalf() && tb.IsHalf():
		// Neither holds the other; the source is exact in an f32.
		return llVal{t: to, v: l.halfFromF32(tb, l.halfToF32(fb, v.v))}, true
	case fb.IsHalf() && tb.Kind == types.F32:
		return llVal{t: to, v: l.halfToF32(fb, v.v)}, true
	case fb.IsHalf() && tb.Kind == types.F64:
		return llVal{t: to, v: l.halfToF64(fb, v.v)}, true
	case fb.IsHalf():
		return llVal{}, false
	case fb.IsUntyped():
		if c, ok := halfConst(tb, v.v); ok {
			return llVal{t: to, v: c}, true
		}
		return llVal{t: to, v: l.halfFromWide(tb, v)}, true
	case fb.Kind == types.F32:
		return llVal{t: to, v: l.halfFromF32(tb, v.v)}, true
	}
	return llVal{t: to, v: l.halfFromWide(tb, v)}, true
}

// halfConst rounds an immediate, a float as floatLit spells it or a
// decimal integer, into b's bits.
func halfConst(b *types.Basic, v string) (string, bool) {
	if strings.HasPrefix(v, "0x") && len(v) == 18 {
		u, err := strconv.ParseUint(v[2:], 16, 64)
		if err != nil {
			return "", false
		}
		return halfBits(b, math.Float64frombits(u)), true
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || strings.ContainsAny(v, ".eExX") {
		return "", false
	}
	// An integer constant: exact as a double up to 2^53, and rounded
	// once from there into 8 or 11 bits only when that is exact too.
	if f > 1<<53 || f < -(1<<53) {
		return "", false
	}
	return halfBits(b, f), true
}

// halfBinary is a op b on two values of b, a 16-bit float: computed in
// f32 and rounded back, or compared there.
func (l *llGen) halfBinary(op token.Kind, x, y llVal, bt *types.Basic, t types.Type, pos token.Pos) llVal {
	fx, fy := l.halfToF32(bt, x.v), l.halfToF32(bt, y.v)
	r := l.tmp()
	switch op {
	case token.ADD, token.SUB, token.MUL, token.QUO:
		ins := map[token.Kind]string{token.ADD: "fadd", token.SUB: "fsub", token.MUL: "fmul", token.QUO: "fdiv"}[op]
		l.emit("%s = %s float %s, %s", r, ins, fx, fy)
		return llVal{t: t, v: l.halfFromF32(bt, r)}
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		cmp := map[token.Kind]string{token.EQL: "oeq", token.NEQ: "une", token.LSS: "olt", token.LEQ: "ole", token.GTR: "ogt", token.GEQ: "oge"}[op]
		l.emit("%s = fcmp %s float %s, %s", r, cmp, fx, fy)
		return llVal{t: types.Typ[types.Bool], v: r}
	}
	l.errorf("%s: the llvm backend does not support this operator on %s", pos, t)
	return llVal{t: t, v: "undef"}
}

// halfNeg is -v: the sign bit flipped, as for any float.
func (l *llGen) halfNeg(v llVal, t types.Type) llVal {
	r := l.tmp()
	l.emit("%s = xor i16 %s, %s", r, v.v, l.halfMask(0x8000))
	return llVal{t: t, v: r}
}

// halfMask is k, a mask of the sign bits of an i16. On arm64 it is
// hidden from the optimiser, which would make the mask of bits that
// are also a half into fneg or fabs, and arm64 without fullfp16
// computes those in f32, quieting a signaling NaN.
func (l *llGen) halfMask(k int) string {
	if !l.halfNative() {
		return fmt.Sprint(int16(k))
	}
	c, r := l.tmp(), l.tmp()
	l.emit("%s = call i32 asm \"\", \"=r,0\"(i32 %d)", c, k)
	l.emit("%s = trunc i32 %s to i16", r, c)
	return r
}
