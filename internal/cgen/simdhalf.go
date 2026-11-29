package cgen

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/types"
)

// Lanes of f16 and bf16 (docs/f16.md, step 3). A lane is its 16 bits,
// and each operation is the scalar's, lane by lane: widened to f32,
// computed there and rounded back, which is the correctly rounded
// 16-bit result. In C a Simd of them is a union of a vector of u16,
// v, and the array a of dx_f16 or dx_bf16 every other path reads its
// lanes through; the vector form widens into a vector of f32, operates
// on it and rounds each lane back, and the portable form calls the
// scalar's helpers. In the IR it is <N x i16>, widened to <N x float>.

// halfSimdDef is the C struct of a Simd of 16-bit float lanes.
func halfSimdDef(lt, name string, count int64) string {
	return fmt.Sprintf("\n#if DX_SIMD_VECTORS\ntypedef dx_u16 %s_v __attribute__((vector_size(%d), aligned(2)));\nstruct %s { union { %s_v v; %s a[%d]; }; };\n#else\nstruct %s { %s a[%d]; };\n#endif\n",
		name, 2*count, name, name, lt, count, name, lt, count)
}

// simdHalfBuiltin is the body of a Simd builtin on 16-bit float lanes,
// or false for one whose generic body serves (splat, load, store,
// reverse), which only moves lanes.
func (g *Gen) simdHalfBuiltin(lane *types.Basic, n int64, st, name string, resultC func() string) (string, bool) {
	h := g.cType(lane)
	nn := fmt.Sprint(n)
	loop := func(stmt string) string { return "for (dx_size i = 0; i < " + nn + "; i++) " + stmt }
	ret := func(code string) string { return st + " r;\n\t" + code + "\n\treturn r;" }
	to := func(x string) string { return h + "_to_f32(" + x + ")" }
	from := func(x string) string { return h + "_from_f32(" + x + ")" }
	// The vector form's lanes widened: x_ from self, y_ from p_b.
	widen := fmt.Sprintf("typedef dx_f32 wf_ __attribute__((vector_size(%d))); wf_ x_, y_; %s ", 4*n, loop("{ x_[i] = "+to("self.a[i]")+"; y_[i] = "+to("p_b.a[i]")+"; }"))
	switch name {
	case "add", "sub", "mul", "div":
		op := map[string]string{"add": "+", "sub": "-", "mul": "*", "div": "/"}[name]
		vec := widen + "wf_ z_ = x_ " + op + " y_; " + loop("r.a[i] = "+from("z_[i]")+";")
		return ret(vecLoop(vec, loop(fmt.Sprintf("r.a[i] = %s_%s(self.a[i], p_b.a[i]);", h, name)))), true
	case "neg":
		return ret(loop(fmt.Sprintf("r.a[i] = %s_neg(self.a[i]);", h))), true
	case "abs":
		return ret(loop(fmt.Sprintf("r.a[i] = (%s){ (uint16_t)(self.a[i].bits & 0x7fff) };", h))), true
	case "equals":
		return loop("if (!("+to("self.a[i]")+" == "+to("p_b.a[i]")+")) return false;") + "\n\treturn true;", true
	case "eq", "ne", "lt", "le", "gt", "ge":
		op := map[string]string{"eq": "==", "ne": "!=", "lt": "<", "le": "<=", "gt": ">", "ge": ">="}[name]
		vec := widen + fmt.Sprintf("typedef dx_i32 wi_ __attribute__((vector_size(%d))); wi_ c_ = x_ %s y_; ", 4*n, op) + loop("m.a[i] = (dx_i16)c_[i];")
		portable := loop(fmt.Sprintf("m.a[i] = (%s %s %s) ? (dx_i16)-1 : 0;", to("self.a[i]"), op, to("p_b.a[i]")))
		return resultC() + " m;\n\t" + vecLoop(vec, portable) + "\n\treturn m;", true
	case "format":
		return "dx_sb sb = dx_sb_new();\n\tdx_sb_push_byte(&sb, '[');\n\t" +
			loop("{ if (i > 0) dx_sb_push_cstr(&sb, \", \"); dx_sb_push_f64(&sb, "+toF64(lane, "self.a[i]")+"); }") +
			"\n\tdx_sb_push_byte(&sb, ']');\n\treturn dx_sb_into_string(&sb);", true
	case "reduce_sum":
		// The tree of adjacent pairs, each sum rounded into the lane.
		return fmt.Sprintf("%s t_[%d];\n\t", h, n) + loop("t_[i] = self.a[i];") +
			fmt.Sprintf("\n\tfor (dx_size w = %s; w > 1; w /= 2) for (dx_size i = 0; i < w / 2; i++) t_[i] = %s_add(t_[2 * i], t_[2 * i + 1]);\n\treturn t_[0];", nn, h), true
	case "reduce_min", "reduce_max":
		// In f32, where every lane is exact, and back, which is exact.
		mm := laneMinMax(types.Typ[types.F32], name == "reduce_max")
		return h + " m_ = self.a[0];\n\tfor (dx_size i = 1; i < " + nn + "; i++) " +
			"{ dx_f32 x_ = " + to("m_") + ", y_ = " + to("self.a[i]") + "; m_ = " + from(mm) + "; }\n\treturn m_;", true
	case "min", "max":
		mm := laneMinMax(types.Typ[types.F32], name == "max")
		return ret(loop("{ dx_f32 x_ = " + to("self.a[i]") + ", y_ = " + to("p_b.a[i]") + "; r.a[i] = " + from(mm) + "; }")), true
	case "sqrt", "floor", "ceil", "trunc", "round":
		// Correctly rounded in f32, which has more than twice the
		// lane's precision, and so once more into the lane.
		return ret(loop("r.a[i] = " + from("(dx_f32)"+name+"((double)"+to("self.a[i]")+")") + ";")), true
	}
	return "", false
}

// halfVecShape is the <N x float> a vector of 16-bit lanes widens to.
func halfVecShape(n int64) vecShape {
	return vecShape{vt: fmt.Sprintf("<%d x float>", n), et: "float", lane: types.Typ[types.F32], n: n, size: 4}
}

// vhalfToF32 widens v, a <N x i16> of lanes of b, to <N x float>:
// bf16's shift on every target, f16 through the IR's half on arm64,
// and elsewhere the runtime's conversion lane by lane.
func (l *llGen) vhalfToF32(b *types.Basic, n int64, v string) string {
	r := l.tmp()
	switch {
	case b.Kind == types.BF16:
		w, s := l.tmp(), l.tmp()
		l.emit("%s = zext <%d x i16> %s to <%d x i32>", w, n, v, n)
		l.emit("%s = shl <%d x i32> %s, %s", s, n, w, vconst(n, "i32", "16"))
		l.emit("%s = bitcast <%d x i32> %s to <%d x float>", r, n, s, n)
	case l.halfNative():
		h := l.tmp()
		l.emit("%s = bitcast <%d x i16> %s to <%d x half>", h, n, v, n)
		l.emit("%s = fpext <%d x half> %s to <%d x float>", r, n, h, n)
	default:
		return l.vlanes(n, v, "i16", "float", func(x string) string { return l.halfToF32(b, x) })
	}
	return r
}

// vhalfFromF32 rounds f, a <N x float>, to nearest even into lanes of
// b: deox_core.h's integer code for bf16, arm64's fcvtn for f16, and
// elsewhere the runtime's conversion lane by lane.
func (l *llGen) vhalfFromF32(b *types.Basic, n int64, f string) string {
	r := l.tmp()
	switch {
	case b.Kind == types.BF16:
		vt := fmt.Sprintf("<%d x i32>", n)
		c := func(k string) string { return vconst(n, "i32", k) }
		u, a, nan, hi, odd, s1, s2, rr, q, sel := l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp()
		l.emit("%s = bitcast <%d x float> %s to %s", u, n, f, vt)
		l.emit("%s = and %s %s, %s", a, vt, u, c("2147483647"))
		l.emit("%s = icmp ugt %s %s, %s", nan, vt, a, c("2139095040"))
		l.emit("%s = lshr %s %s, %s", hi, vt, u, c("16"))
		l.emit("%s = and %s %s, %s", odd, vt, hi, c("1"))
		l.emit("%s = add %s %s, %s", s1, vt, u, c("32767"))
		l.emit("%s = add %s %s, %s", s2, vt, s1, odd)
		l.emit("%s = lshr %s %s, %s", rr, vt, s2, c("16"))
		l.emit("%s = or %s %s, %s", q, vt, hi, c("64"))
		l.emit("%s = select <%d x i1> %s, %s %s, %s %s", sel, n, nan, vt, q, vt, rr)
		l.emit("%s = trunc %s %s to <%d x i16>", r, vt, sel, n)
	case l.halfNative():
		h := l.tmp()
		l.emit("%s = fptrunc <%d x float> %s to <%d x half>", h, n, f, n)
		l.emit("%s = bitcast <%d x half> %s to <%d x i16>", r, n, h, n)
	default:
		return l.vlanes(n, f, "float", "i16", func(x string) string { return l.halfFromF32(b, x) })
	}
	return r
}

// vlanes applies conv to each lane of v, a <N x from>, into a <N x to>.
func (l *llGen) vlanes(n int64, v, from, to string, conv func(string) string) string {
	acc := "poison"
	for i := int64(0); i < n; i++ {
		e := l.tmp()
		l.emit("%s = extractelement <%d x %s> %s, i64 %d", e, n, from, v, i)
		c := conv(e)
		next := l.tmp()
		l.emit("%s = insertelement <%d x %s> %s, %s %s, i64 %d", next, n, to, acc, to, c, i)
		acc = next
	}
	return acc
}

// halfSimdOp open-codes a Simd builtin on lanes of f16 or bf16, as
// simdHalfBuiltin writes it in C; false sends the rest (splat, load,
// store, reverse, which move lanes) to simdOp's generic code, or to
// the C builtin's bridge (format, reduce_min, reduce_max).
func (l *llGen) halfSimdOp(name string, s vecShape, rt types.Type, vec func(int) string) (llVal, bool) {
	b, n := s.lane, s.n
	fs := halfVecShape(n)
	wide := func(i int) string { return l.vhalfToF32(b, n, vec(i)) }
	back := func(f string) llVal { return l.vresult(rt, s, l.vhalfFromF32(b, n, f)) }
	bits := func(op string, k int) llVal {
		mask := vconst(n, "i16", fmt.Sprint(int16(k)))
		if l.halfNative() {
			mask = l.vsplat(s.vt, "i16", l.halfMask(k), n)
		}
		r := l.tmp()
		l.emit("%s = %s %s %s, %s", r, op, s.vt, vec(0), mask)
		return l.vresult(rt, s, r)
	}
	switch name {
	case "add", "sub", "mul", "div":
		x, y := wide(0), wide(1)
		r := l.tmp()
		l.emit("%s = f%s %s %s, %s", r, name, fs.vt, x, y)
		return back(r), true
	case "neg":
		return bits("xor", 0x8000), true
	case "abs":
		return bits("and", 0x7fff), true
	case "equals":
		c := l.vcompare("eq", fs, wide(0), wide(1))
		return llVal{t: types.Typ[types.Bool], v: l.vall(n, c)}, true
	case "eq", "ne", "lt", "le", "gt", "ge":
		c := l.vcompare(name, fs, wide(0), wide(1))
		ms := l.vecShape(rt)
		return l.vresult(rt, ms, l.vmask(ms, c)), true
	case "min", "max":
		return back(l.vminmax(fs, wide(0), wide(1), name == "max")), true
	case "sqrt", "floor", "ceil", "trunc", "round":
		return back(l.vintr(fs.vt, "llvm."+name+"."+fs.vsuffix(), fs.vt+" "+wide(0))), true
	case "reduce_sum":
		// The tree of adjacent pairs, each level's sums rounded into
		// the lane before the next adds them.
		v, w := wide(0), n
		for w > 1 {
			half := w / 2
			ev, od := make([]int64, half), make([]int64, half)
			for i := range ev {
				ev[i], od[i] = int64(2*i), int64(2*i+1)
			}
			hs := halfVecShape(w)
			x, y := l.vshuffle(hs, v, "poison", ev, half), l.vshuffle(hs, v, "poison", od, half)
			sum := l.tmp()
			l.emit("%s = fadd <%d x float> %s, %s", sum, half, x, y)
			if half > 1 {
				v = l.vhalfToF32(b, half, l.vhalfFromF32(b, half, sum))
			} else {
				v = sum
			}
			w = half
		}
		f := l.tmp()
		l.emit("%s = extractelement <1 x float> %s, i64 0", f, v)
		return llVal{t: rt, v: l.halfFromF32(b, f)}, true
	}
	return llVal{}, false
}
