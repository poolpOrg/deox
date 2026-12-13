package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// Portable vectors (docs/simd.md). A Simd[T, N] is a struct whose one
// member a holds the lanes: a GNU C vector of T, aligned as T, where
// the compiler has vectors (DX_SIMD_VECTORS in deox_core.h), and an
// array of N T where it has none. Both are subscripted as v.a[i] and
// built as (S){ .a = { ... } }, so lane access and literals need no
// case of their own. A Mask[T, N] is the same over signed lanes of T's
// width, all ones for true. Every operation is a builtin of the prelude
// whose body is written here twice, as vector code and as a loop over
// the lanes, which the C preprocessor chooses between; the loop is the
// reference the vector code is tested against.

// simdShape is the lane type and count of a vector type.
func (g *Gen) simdShape(t types.Type) (*types.Basic, int64) {
	lane, n, ok := types.SimdShape(g.subst(t))
	if !ok {
		g.errorf("internal: %s has no concrete lanes", t)
		return types.Typ[types.I32], 4
	}
	return lane, n
}

// simdDef defines the C struct of a Simd or a Mask instance.
func (g *Gen) simdDef(n *types.Named, name string) string {
	lane, count := g.simdShape(n)
	if types.IsMask(n) {
		lane = types.MaskLane(lane)
	}
	lt := g.cType(lane)
	if lane.IsHalf() {
		return halfSimdDef(lt, name, count)
	}
	ls := types.LaneBits(lane) / 8
	member := name + "_v a;"
	if ls*count > 16 {
		// gcc passes a struct of one vector wider than 16 bytes in a
		// register where the target has them (AVX, AVX-512) and in
		// memory elsewhere, so a @clones copy and the baseline helper
		// it calls would disagree; with the lanes beside it, it is in
		// memory under every target.
		member = fmt.Sprintf("union { %s_v a; %s lanes_[%d]; };", name, lt, count)
	}
	return fmt.Sprintf("\n#if DX_SIMD_VECTORS\ntypedef %s %s_v __attribute__((vector_size(%d), aligned(%d)));\nstruct %s { %s };\n#else\nstruct %s { %s a[%d]; };\n#endif\n",
		lt, name, ls*count, ls, name, member, name, lt, count)
}

// laneSuffix is the name the runtime's arithmetic helpers carry for a
// lane type: dx_add_i32.
func laneSuffix(b *types.Basic) string { return b.Name }

// unsignedLane is the unsigned integer of a lane's width, in C.
func unsignedLane(b *types.Basic) string {
	return fmt.Sprintf("dx_u%d", types.LaneBits(b))
}

// signedLane is the signed integer of a lane's width, in C.
func signedLane(b *types.Basic) string {
	return fmt.Sprintf("dx_i%d", types.LaneBits(b))
}

// laneLimits is the smallest and the largest value of an integer lane,
// as C expressions.
func laneLimits(b *types.Basic) (lo, hi string) {
	bits := types.LaneBits(b)
	u := unsignedLane(b)
	if b.IsUnsigned() {
		return "0", fmt.Sprintf("((%s)-1)", u)
	}
	s := signedLane(b)
	return fmt.Sprintf("((%s)((%s)1 << %d))", s, u, bits-1), fmt.Sprintf("((%s)(((%s)1 << %d) - 1))", s, u, bits-1)
}

// vecLoop is the C of a body written twice: vector code, and a loop
// over the lanes for the portable form.
func vecLoop(vector, portable string) string {
	return "\n#if DX_SIMD_VECTORS\n\t" + vector + "\n#else\n\t" + portable + "\n#endif\n\t"
}

// simdBuiltin writes the body of a builtin of the prelude's Simd or
// Mask: self is the receiver, p_b, p_x and the like the parameters, as
// emitBuiltin names them.
func (g *Gen) simdBuiltin(inst *fnInst, recv, name string) string {
	sig := inst.sig
	// The vector type the operation is about: the receiver's, or for a
	// function on the type its result's or its first parameter's.
	var vt types.Type
	switch {
	case sig.Recv != nil:
		vt = sig.Recv.Type
	case sig.Result != nil && (types.IsSimd(g.subst(sig.Result)) || types.IsMask(g.subst(sig.Result))):
		vt = sig.Result
	case sig.Result != nil:
		if on, ok := g.subst(sig.Result).(*types.Named); ok && len(on.Args) == 1 {
			vt = on.Args[0] // Option[Simd[T, N]]
		}
	}
	if vt == nil {
		g.errorf("internal: no vector in %s.%s", recv, name)
		return "abort();"
	}
	vt = g.subst(vt)
	lane, n := g.simdShape(vt)
	st := g.cType(vt)
	lt := g.cType(lane)
	nn := fmt.Sprint(n)
	loop := func(stmt string) string {
		return "for (dx_size i = 0; i < " + nn + "; i++) " + stmt
	}
	ret := func(code string) string { return st + " r;\n\t" + code + "\n\treturn r;" }
	isFloat := lane.IsFloat()
	u := unsignedLane(lane)
	s := signedLane(lane)
	bytes := types.LaneBits(lane) / 8 * n
	vtypes := fmt.Sprintf("typedef %s uv_ __attribute__((vector_size(%d))); typedef %s sv_ __attribute__((vector_size(%d)));", u, bytes, s, bytes)
	if recv == "Mask" {
		mlane := types.MaskLane(lane)
		ml := g.cType(mlane)
		switch name {
		case "splat":
			return ret(loop(fmt.Sprintf("r.a[i] = p_x ? (%s)-1 : 0;", ml)))
		case "prefix":
			return countCheck(nn) + ret(loop(fmt.Sprintf("r.a[i] = (int64_t)i < p_n ? (%s)-1 : 0;", ml)))
		case "bitand", "bitor", "bitxor":
			op := map[string]string{"bitand": "&", "bitor": "|", "bitxor": "^"}[name]
			return ret(vecLoop("r.a = self.a "+op+" p_n.a;", loop("r.a[i] = self.a[i] "+op+" p_n.a[i];")))
		case "bitnot":
			return ret(vecLoop("r.a = ~self.a;", loop("r.a[i] = ~self.a[i];")))
		case "equals":
			return loop("if (self.a[i] != p_n.a[i]) return false;") + "\n\treturn true;"
		case "any":
			return loop("if (self.a[i]) return true;") + "\n\treturn false;"
		case "all":
			return loop("if (!self.a[i]) return false;") + "\n\treturn true;"
		case "count":
			return "dx_size c = 0;\n\t" + loop("c += self.a[i] != 0;") + "\n\treturn c;"
		case "bits":
			return "dx_u64 b = 0;\n\t" + loop("if (self.a[i]) b |= (dx_u64)1 << i;") + "\n\treturn b;"
		case "first":
			rt := g.subst(sig.Result)
			return loop(fmt.Sprintf("if (self.a[i]) return %s;", g.optSome(rt, "i"))) + fmt.Sprintf("\n\treturn %s;", g.optNone(rt))
		case "choose":
			rst := g.cType(g.subst(sig.Result))
			// A Simd of 16-bit floats is its vector of bits as v.
			f := "a"
			if lane.IsHalf() {
				f = "v"
			}
			vec := fmt.Sprintf("%s sv_ m_ = (sv_)self.a; r.%s = (__typeof__(r.%s))(((sv_)p_a.%s & m_) | ((sv_)p_b.%s & ~m_));", vtypes, f, f, f, f)
			return rst + " r;\n\t" + vecLoop(vec, loop("r.a[i] = self.a[i] ? p_a.a[i] : p_b.a[i];")) + "\n\treturn r;"
		case "format":
			return "dx_sb sb = dx_sb_new();\n\tdx_sb_push_byte(&sb, '[');\n\t" +
				loop("{ if (i > 0) dx_sb_push_cstr(&sb, \", \"); dx_sb_push_bool(&sb, self.a[i] != 0); }") +
				"\n\tdx_sb_push_byte(&sb, ']');\n\treturn dx_sb_into_string(&sb);"
		}
		g.unsupported("the builtin Mask." + name)
		return "abort();"
	}
	if lane.IsHalf() {
		if body, ok := g.simdHalfBuiltin(lane, n, st, name, func() string { return g.cType(g.subst(sig.Result)) }); ok {
			return body
		}
	}
	arith := func(op, helper string) string {
		if isFloat {
			return ret(vecLoop("r.a = self.a "+op+" p_b.a;", loop("r.a[i] = self.a[i] "+op+" p_b.a[i];")))
		}
		portable := loop(fmt.Sprintf("r.a[i] = dx_%s_%s(self.a[i], p_b.a[i]);", helper, laneSuffix(lane)))
		if op == "*" {
			// No target has an overflowing multiply of lanes: each lane
			// is checked as a scalar's is, in both forms.
			return ret(portable)
		}
		// The sum in unsigned lanes, where it wraps, and the lanes that
		// overflowed: for unsigned lanes a sum below an operand, or a
		// difference above the minuend; for signed ones a result whose
		// sign neither operand's explains. One test for all of them.
		var over string
		switch {
		case op == "+" && lane.IsUnsigned():
			over = "z_ < x_"
		case op == "+":
			over = "(sv_)((x_ ^ z_) & (y_ ^ z_)) < 0"
		case lane.IsUnsigned():
			over = "x_ < y_"
		default:
			over = "(sv_)((x_ ^ y_) & (x_ ^ z_)) < 0"
		}
		vec := fmt.Sprintf("%s uv_ x_ = (uv_)self.a, y_ = (uv_)p_b.a, z_ = x_ %s y_; sv_ o_ = (sv_)(%s); dx_i64 any_ = 0; %s if (any_) dx_panic_cstr(\"integer overflow in %s\"); r.a = (__typeof__(r.a))z_;",
			vtypes, op, over, loop("any_ |= o_[i];"), op)
		return ret(vecLoop(vec, portable))
	}
	wide := func(op string) string {
		// Modulo 2^n: in unsigned lanes, promoted to no narrower than
		// unsigned int so that a product of two u16 cannot overflow int.
		w := u
		if types.LaneBits(lane) < 32 {
			w = "unsigned"
		}
		vec := fmt.Sprintf("%s r.a = (__typeof__(r.a))((uv_)p_a.a %s (uv_)p_b.a);", vtypes, op)
		return ret(vecLoop(vec, loop(fmt.Sprintf("r.a[i] = (%s)(%s)((%s)p_a.a[i] %s (%s)p_b.a[i]);", lt, u, w, op, w))))
	}
	switch name {
	case "splat":
		return ret(loop("r.a[i] = p_x;"))
	case "add":
		return arith("+", "add")
	case "sub":
		return arith("-", "sub")
	case "mul":
		return arith("*", "mul")
	case "div":
		return ret(vecLoop("r.a = self.a / p_b.a;", loop("r.a[i] = self.a[i] / p_b.a[i];")))
	case "neg":
		if isFloat {
			return ret(vecLoop("r.a = -self.a;", loop("r.a[i] = -self.a[i];")))
		}
		return ret(loop(fmt.Sprintf("r.a[i] = dx_sub_%s(0, self.a[i]);", laneSuffix(lane))))
	case "bitand", "bitor", "bitxor":
		op := map[string]string{"bitand": "&", "bitor": "|", "bitxor": "^"}[name]
		return ret(vecLoop("r.a = self.a "+op+" p_b.a;", loop("r.a[i] = self.a[i] "+op+" p_b.a[i];")))
	case "bitnot":
		return ret(vecLoop("r.a = ~self.a;", loop("r.a[i] = ~self.a[i];")))
	case "shl", "shr":
		// Negative or past the lane, whatever the count's type.
		check := fmt.Sprintf("if (p_n > 0 ? (dx_u64)p_n >= %d : p_n != 0) dx_panic_cstr(\"shift count out of range\");\n\tdx_uint n_ = (dx_uint)p_n;\n\t", types.LaneBits(lane))
		if name == "shl" {
			// In unsigned lanes, where no bit shifted out is undefined.
			vec := fmt.Sprintf("%s r.a = (__typeof__(r.a))((uv_)self.a << (%s)n_);", vtypes, u)
			return st + " r;\n\t" + check + vecLoop(vec, loop(fmt.Sprintf("r.a[i] = (%s)((%s)self.a[i] << n_);", lt, u))) + "\n\treturn r;"
		}
		return st + " r;\n\t" + check + vecLoop(fmt.Sprintf("r.a = self.a >> (%s)n_;", lt), loop("r.a[i] = self.a[i] >> n_;")) + "\n\treturn r;"
	case "equals":
		return loop("if (!(self.a[i] == p_b.a[i])) return false;") + "\n\treturn true;"
	case "eq", "ne", "lt", "le", "gt", "ge":
		op := map[string]string{"eq": "==", "ne": "!=", "lt": "<", "le": "<=", "gt": ">", "ge": ">="}[name]
		mt := g.cType(g.subst(sig.Result))
		ml := g.cType(types.MaskLane(lane))
		vec := fmt.Sprintf("m.a = (__typeof__(m.a))(self.a %s p_b.a);", op)
		return mt + " m;\n\t" + vecLoop(vec, loop(fmt.Sprintf("m.a[i] = (self.a[i] %s p_b.a[i]) ? (%s)-1 : 0;", op, ml))) + "\n\treturn m;"
	case "format":
		push := "dx_sb_push_int(&sb, (dx_int)self.a[i]);"
		switch {
		case isFloat:
			push = "dx_sb_push_f64(&sb, (dx_f64)self.a[i]);"
		case lane.IsUnsigned():
			push = "dx_sb_push_uint(&sb, (dx_uint)self.a[i]);"
		}
		return "dx_sb sb = dx_sb_new();\n\tdx_sb_push_byte(&sb, '[');\n\t" +
			loop("{ if (i > 0) dx_sb_push_cstr(&sb, \", \"); "+push+" }") +
			"\n\tdx_sb_push_byte(&sb, ']');\n\treturn dx_sb_into_string(&sb);"
	case "wrapping_add":
		return wide("+")
	case "wrapping_sub":
		return wide("-")
	case "wrapping_mul":
		return wide("*")
	case "saturating_add", "saturating_sub":
		lo, hi := laneLimits(lane)
		b := "__builtin_add_overflow"
		pos := "p_b.a[i] > 0"
		if name == "saturating_sub" {
			b = "__builtin_sub_overflow"
			pos = "p_b.a[i] < 0"
		}
		if lane.IsUnsigned() {
			pos = map[bool]string{true: "1", false: "0"}[name == "saturating_add"]
		}
		return ret(loop(fmt.Sprintf("{ %s v_; if (%s(p_a.a[i], p_b.a[i], &v_)) v_ = (%s) ? %s : %s; r.a[i] = v_; }", lt, b, pos, hi, lo)))
	case "checked_add", "checked_sub", "checked_mul":
		b := map[string]string{"checked_add": "__builtin_add_overflow", "checked_sub": "__builtin_sub_overflow", "checked_mul": "__builtin_mul_overflow"}[name]
		rt := g.subst(sig.Result)
		return st + " r;\n\t" + loop(fmt.Sprintf("{ %s v_; if (%s(p_a.a[i], p_b.a[i], &v_)) return %s; r.a[i] = v_; }", lt, b, g.optNone(rt))) + fmt.Sprintf("\n\treturn %s;", g.optSome(rt, "r"))
	case "load":
		// One check for the N elements, written so that i + N cannot
		// wrap; a call the source proves is simdLanesProven instead.
		return st + " r;\n\t" + lanesCheck("p_xs.len", nn) + "__builtin_memcpy(&r.a, p_xs.ptr + p_i, sizeof r.a);\n\treturn r;"
	case "store":
		return lanesCheck("p_ys->len", nn) + "__builtin_memcpy(p_ys->ptr + p_i, &self.a, sizeof self.a);"
	case "load_first", "store_first":
		// The count, then i + n <= len; then the n elements alone, by a
		// masked move where the whole program has AVX-512 (a @cpu
		// function's calls are simdFirstCall), else by memcpy.
		load := name == "load_first"
		hdr, ptr := "p_ys->", "p_ys->ptr + p_i"
		if load {
			hdr, ptr = "p_xs.", "p_xs.ptr + p_i"
		}
		body := countCheck(nn) + lanesCheck(hdr+"len", "p_n")
		plain := "__builtin_memcpy(" + ptr + ", &self.a, (size_t)p_n * sizeof(" + lt + "));"
		if load {
			body = st + " r;\n\t" + body + "__builtin_memset(&r, 0, sizeof r);\n\t"
			plain = "__builtin_memcpy(&r.a, " + ptr + ", (size_t)p_n * sizeof(" + lt + "));"
		}
		if mv := maskedMoveC(load, bytes, ptr, "r.a", "self.a", fmt.Sprintf("(uint64_t)p_n * %d", types.LaneBits(lane)/8)); mv != "" {
			guard := "defined(__x86_64__) && defined(__AVX512BW__) && DX_SIMD_VECTORS"
			if bytes < 64 {
				guard += " && defined(__AVX512VL__)"
			}
			body += "\n#if " + guard + "\n\t" + mv + "\n#else\n\t" + plain + "\n#endif\n\t"
		} else {
			body += plain
		}
		if load {
			body += "\n\treturn r;"
		}
		return body
	case "reverse":
		return ret(loop(fmt.Sprintf("r.a[i] = self.a[%d - i];", n-1)))
	case "reduce_sum":
		if isFloat {
			// A tree of adjacent pairs, the order docs/simd.md fixes.
			return fmt.Sprintf("%s t_[%d];\n\t", lt, n) + loop("t_[i] = self.a[i];") +
				"\n\tfor (dx_size w = " + nn + "; w > 1; w /= 2) for (dx_size i = 0; i < w / 2; i++) t_[i] = t_[2 * i] + t_[2 * i + 1];\n\treturn t_[0];"
		}
		// The sum of at most 64 lanes of 32 bits fits 64, of 64 bits
		// 128: it traps when the sum does not fit T, whatever the order.
		lo, hi := laneLimits(lane)
		if types.LaneBits(lane) == 64 {
			k, w := "i128", "i64"
			if lane.IsUnsigned() {
				k, w = "u128", "u64"
			}
			return fmt.Sprintf("dx_%s s_ = %s;\n\t", k, wideZero(k)) + loop(fmt.Sprintf("s_ = dx_%s_wadd(s_, dx_%s_of_%s(self.a[i]));", k, k, w)) +
				fmt.Sprintf("\n\tif (dx_%s_cmp(s_, dx_%s_of_%s(%s)) < 0 || dx_%s_cmp(s_, dx_%s_of_%s(%s)) > 0) dx_panic_cstr(\"integer overflow in reduce_sum\");\n\treturn (%s)dx_%s_lo(s_);", k, k, w, lo, k, k, w, hi, lt, k)
		}
		acc := "int64_t"
		if lane.IsUnsigned() {
			acc = "uint64_t"
		}
		return acc + " s_ = 0;\n\t" + loop("s_ += self.a[i];") +
			fmt.Sprintf("\n\tif (s_ < (%s)%s || s_ > (%s)%s) dx_panic_cstr(\"integer overflow in reduce_sum\");\n\treturn (%s)s_;", acc, lo, acc, hi, lt)
	case "reduce_min", "reduce_max":
		return lt + " m_ = self.a[0];\n\tfor (dx_size i = 1; i < " + nn + "; i++) " +
			fmt.Sprintf("{ %s x_ = m_, y_ = self.a[i]; m_ = %s; }", lt, laneMinMax(lane, name == "reduce_max")) + "\n\treturn m_;"
	case "min", "max":
		return ret(loop(fmt.Sprintf("{ %s x_ = self.a[i], y_ = p_b.a[i]; r.a[i] = %s; }", lt, laneMinMax(lane, name == "max"))))
	case "abs":
		if isFloat {
			return ret(loop(fmt.Sprintf("r.a[i] = (%s)fabs((double)self.a[i]);", lt)))
		}
		return ret(loop(fmt.Sprintf("r.a[i] = self.a[i] < 0 ? dx_sub_%s(0, self.a[i]) : self.a[i];", laneSuffix(lane))))
	case "sqrt", "floor", "ceil", "trunc", "round":
		// Through double, which is exact for an f32 lane: each is
		// correctly rounded in double, and double has more than twice
		// f32's precision.
		return ret(loop(fmt.Sprintf("r.a[i] = (%s)%s((double)self.a[i]);", lt, name)))
	case "fma":
		f := "__builtin_fma"
		if lane.Kind == types.F32 {
			f = "__builtin_fmaf"
		}
		return ret(loop(fmt.Sprintf("r.a[i] = %s(self.a[i], p_b.a[i], p_c.a[i]);", f)))
	case "truncate", "saturate":
		from := g.subst(sig.Params[0].Type)
		flane, _ := g.simdShape(from)
		return ret(loop(fmt.Sprintf("r.a[i] = %s;", g.convExprMode(flane, lane, "p_x.a[i]", name))))
	}
	g.unsupported("the builtin Simd." + name)
	return "abort();"
}

// laneMinMax is the C of the lesser, or the greater, of the lanes x_
// and y_. For floats it is math.fmin's and math.fmax's: a NaN gives
// way to the other lane, and of two zeros -0.0 is the lesser, so that
// the result depends on neither the target nor the order of operands.
func laneMinMax(lane *types.Basic, max bool) string {
	if !lane.IsFloat() {
		if max {
			return "x_ > y_ ? x_ : y_"
		}
		return "x_ < y_ ? x_ : y_"
	}
	neg := fmt.Sprintf("({ %s s_; __builtin_memcpy(&s_, &x_, sizeof s_); (s_ >> %d) != 0; })", unsignedLane(lane), types.LaneBits(lane)-1)
	if max {
		return "x_ != x_ ? y_ : y_ != y_ ? x_ : x_ > y_ ? x_ : y_ > x_ ? y_ : " + neg + " ? y_ : x_"
	}
	return "x_ != x_ ? y_ : y_ != y_ ? x_ : x_ < y_ ? x_ : y_ < x_ ? y_ : " + neg + " ? x_ : y_"
}

// simdShuffle is the C of a shuffle: a vector built of the operands'
// lanes, which the C compiler makes the target's shuffle.
func (g *Gen) simdShuffle(t types.Type, ci *checker.CallInfo) string {
	from := g.subst(g.typeOf(ci.Args[0]))
	st := g.cType(from)
	_, n := g.simdShape(from)
	var b strings.Builder
	fmt.Fprintf(&b, "({ %s a_ = %s; ", st, g.genExpr(ci.Args[0], false))
	if len(ci.Args) == 2 {
		fmt.Fprintf(&b, "%s b_ = %s; ", st, g.genExpr(ci.Args[1], false))
	}
	var lanes, idx strings.Builder
	fmt.Fprintf(&lanes, "(%s){ .a = { ", g.cType(t))
	for i, l := range ci.Lanes {
		if i > 0 {
			lanes.WriteString(", ")
			idx.WriteString(", ")
		}
		if l >= n*int64(len(ci.Args)) {
			// Generic in N, the checker could not see it.
			g.errorf("a shuffle of %s takes lane %d, which is not there", from, l)
		}
		if l < n {
			fmt.Fprintf(&lanes, "a_.a[%d]", l)
		} else {
			fmt.Fprintf(&lanes, "b_.a[%d]", l-n)
		}
		fmt.Fprintf(&idx, "%d", l)
	}
	lanes.WriteString(" } }")
	lane, _ := g.simdShape(from)
	if lane.IsHalf() || types.IsMask(from) || int64(len(ci.Lanes)) != n {
		// Half-float lanes and masks are not a vector of the compiler's
		// (halfSimdDef). A shuffle to another number of lanes stays lane
		// by lane: gcc built a 512-bit vector from a 128-bit one through
		// the stack, a store of 16 bytes into one of 64 that the load
		// after waited on, on AES-GCM's chain from one group to the
		// next.
		fmt.Fprintf(&b, "%s; })", lanes.String())
		return b.String()
	}
	second := "a_.a"
	if len(ci.Args) == 2 {
		second = "b_.a"
	}
	fmt.Fprintf(&b, "DX_SHUF((%s), ((%s){ .a = __builtin_shufflevector(a_.a, %s, %s) })); })", lanes.String(), g.cType(t), second, idx.String())
	return b.String()
}

// lanesCheck is the bounds check of a load or a store of n lanes at
// p_i in a slice of length len, i + n <= len, written so that i + n
// cannot wrap, and failing with an index's message (SPEC §2.6). It
// compares as unsigned, so that an i below zero fails as one past the
// end does.
func lanesCheck(length, n string) string {
	return fmt.Sprintf("if (__builtin_expect((uint64_t)p_i > (uint64_t)%s || (uint64_t)(%s - p_i) < (uint64_t)%s, 0)) dx_panic_cstr(\"index out of range\");\n\t", length, length, n)
}

// countCheck is the check of load_first's, store_first's and prefix's
// count, 0 <= n <= N, as unsigned so that a negative n fails too.
func countCheck(n string) string {
	return fmt.Sprintf("if (__builtin_expect((uint64_t)p_n > (uint64_t)%s, 0)) dx_panic_cstr(\"lane count out of range\");\n\t", n)
}

// maskedMoveC is AVX-512BW's byte-masked move of a vector of size bytes
// as C, "" for a size it has none for: the first count bytes between
// ptr and the vector's lanes, the rest of a load zero ({k}{z}) and the
// memory past them untouched, no fault from it either (docs/simd-masked.md).
// A vector of any lane is moved as bytes. dst is a load's lanes, src a
// store's.
func maskedMoveC(load bool, size int64, ptr, dst, src, count string) string {
	var mask string
	switch size {
	case 16:
		mask = fmt.Sprintf("(unsigned short)((1ull << (%s)) - 1)", count)
	case 32:
		mask = fmt.Sprintf("(unsigned)((1ull << (%s)) - 1)", count)
	case 64:
		mask = fmt.Sprintf("((%s) >= 64 ? ~0ull : (1ull << (%s)) - 1)", count, count)
	default:
		return ""
	}
	bits := size * 8
	q := fmt.Sprintf("typedef char q_ __attribute__((vector_size(%d)));", size)
	if load {
		return fmt.Sprintf("{ %s q_ t_ = __builtin_ia32_loaddquqi%d_mask((const void *)(%s), (q_){0}, %s); __builtin_memcpy(&%s, &t_, %d); }", q, bits, ptr, mask, dst, size)
	}
	return fmt.Sprintf("{ %s q_ t_; __builtin_memcpy(&t_, &%s, %d); __builtin_ia32_storedquqi%d_mask((void *)(%s), t_, %s); }", q, src, size, bits, ptr, mask)
}

// simdFirstCall is the C of a call of load_first or store_first in a
// function compiled for AVX-512 (@cpu("avx512")): the checks and the
// masked move, inline, since the builtin's own body is compiled
// without it. proven drops the i + n <= len check (Info.LanesInBounds);
// the count's stays. args are the call's C arguments, the receiver
// first.
func (g *Gen) simdFirstCall(inst *fnInst, args []string, proven bool) (string, bool) {
	if inst.fn == nil || inst.fn.Recv == nil || inst.fn.Recv.Obj.Name() != "Simd" || g.fn == nil || g.fn.inst == nil {
		return "", false
	}
	name := inst.fn.Name()
	if name != "load_first" && name != "store_first" {
		return "", false
	}
	avx512 := false
	for _, n := range checker.CpuNames(g.cpuFeatures(g.fn.inst.fn)) {
		avx512 = avx512 || n == "avx512"
	}
	if !avx512 || g.info.Target.Resolve().Arch != "amd64" {
		return "", false
	}
	load := name == "load_first"
	vt := inst.sig.Result
	if !load {
		vt = inst.sig.Recv.Type
	}
	vt = g.subst(vt)
	lane, n := g.simdShape(vt)
	size := types.LaneBits(lane) / 8 * n
	var b strings.Builder
	b.WriteString("({ ")
	if load {
		fmt.Fprintf(&b, "__typeof__(%s) s_ = %s; int64_t i_ = %s, n_ = %s; ", args[0], args[0], args[1], args[2])
	} else {
		fmt.Fprintf(&b, "%s v_ = %s; __typeof__(%s) s_ = %s; int64_t i_ = %s, n_ = %s; ", g.cType(vt), args[0], args[1], args[1], args[2], args[3])
	}
	sp := "s_."
	if !load {
		sp = "s_->"
	}
	fmt.Fprintf(&b, "if (__builtin_expect((uint64_t)n_ > %dull, 0)) dx_panic_cstr(\"lane count out of range\"); ", n)
	if !proven {
		fmt.Fprintf(&b, "if (__builtin_expect((uint64_t)i_ > (uint64_t)%slen || (uint64_t)(%slen - i_) < (uint64_t)n_, 0)) dx_panic_cstr(\"index out of range\"); ", sp, sp)
	}
	count := fmt.Sprintf("(uint64_t)n_ * %d", types.LaneBits(lane)/8)
	mv := maskedMoveC(load, size, sp+"ptr + i_", "r_.a", "v_.a", count)
	if mv == "" {
		return "", false
	}
	if load {
		fmt.Fprintf(&b, "%s r_; %s r_; })", g.cType(vt), mv)
	} else {
		fmt.Fprintf(&b, "%s })", mv)
	}
	return b.String(), true
}

// simdLanesProven is the C of a call of a Simd's load or store that
// the checker proved within its slice (Info.LanesInBounds): the copy,
// inline, with no check. args are the call's C arguments, the receiver
// first.
func (g *Gen) simdLanesProven(inst *fnInst, args []string) (string, bool) {
	if inst.fn == nil || inst.fn.Recv == nil || inst.fn.Recv.Obj.Name() != "Simd" {
		return "", false
	}
	switch {
	case inst.fn.Name() == "load" && len(args) == 2:
		return fmt.Sprintf("({ %s s_ = %s; %s r_; __builtin_memcpy(&r_.a, s_.ptr + (%s), sizeof r_.a); r_; })",
			g.cType(inst.sig.Params[0].Type), args[0], g.cType(inst.sig.Result), args[1]), true
	case inst.fn.Name() == "store" && len(args) == 3:
		return fmt.Sprintf("({ %s v_ = %s; __builtin_memcpy((%s)->ptr + (%s), &v_.a, sizeof v_.a); })",
			g.cType(inst.sig.Recv.Type), args[0], args[1], args[2]), true
	}
	return "", false
}

// simdConvert is the C of a conversion the checker marked "bits", the
// same bytes under another type, or "lanes", each lane converted as a
// number is (SPEC §4.4).
func (g *Gen) simdConvert(to, from types.Type, val, conv string) string {
	ct := g.cType(to)
	if conv == "bits" {
		return fmt.Sprintf("({ %s s_ = %s; %s r_; __builtin_memcpy(&r_, &s_, sizeof r_); r_; })", g.cType(from), val, ct)
	}
	tl, n := g.simdShape(to)
	fl, _ := g.simdShape(from)
	return fmt.Sprintf("({ %s s_ = %s; %s r_; for (dx_size i_ = 0; i_ < %d; i_++) r_.a[i_] = %s; r_; })",
		g.cType(from), val, ct, n, g.convExprMode(fl, tl, "s_.a[i_]", ""))
}

// indexValueChecked is the index of a lane, checked against the lanes
// unless the source proves it.
func (g *Gen) indexValueChecked(ix *ast.IndexExpr) string {
	idx := g.indexValue(ix.Index[0])
	if g.indexProven(ix) {
		return idx
	}
	_, n := g.simdShape(g.typeOf(ix.X))
	return fmt.Sprintf("({ dx_size i_ = %s; dx_bounds(i_, %d); i_; })", idx, n)
}

// isSimdKey reports whether a builtin's key is one of the prelude's
// vectors', and gives the type's name and the operation's.
func isSimdKey(key string) (recv, name string, ok bool) {
	for _, r := range []string{"Simd", "Mask"} {
		if rest, found := strings.CutPrefix(key, "prelude."+r+"."); found {
			return r, rest, true
		}
	}
	return "", "", false
}
