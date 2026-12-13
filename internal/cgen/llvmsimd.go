package cgen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Portable vectors in the IR (docs/simd.md, step 5). A Simd[T, N] lives
// in memory as every aggregate of the IR does, laid out as the C unit's
// struct (types.LayoutOf: N lanes aligned as one), and an operation
// loads it as an LLVM vector <N x T>, computes and stores the result.
// LLVM keeps the vectors in registers. The builtins whose semantics
// are the C backend's simd.go are open-coded here bit for bit; the
// rest (formatting, the Options of checked_* and first, the integer
// reductions and the narrowing conversions) are the C unit's builtins,
// reached through their bridges as any C instance is.

// vecShape is the IR of a Simd or a Mask: the vector type, the lane's
// IR type, the lane's basic type (a Mask's is its signed lanes'), the
// lane count and the lane's size in bytes.
type vecShape struct {
	vt, et string
	lane   *types.Basic
	n      int64
	size   int64
}

func (l *llGen) vecShape(t types.Type) vecShape {
	lane, n := l.g.simdShape(t)
	if types.IsMask(l.g.subst(t)) {
		lane = types.MaskLane(lane)
	}
	et := l.scalar(lane)
	return vecShape{vt: fmt.Sprintf("<%d x %s>", n, et), et: et, lane: lane, n: n, size: types.LaneBits(lane) / 8}
}

// vecAlloca is memory for a vector value: a plain alloca, not a slot
// of the frame (lanesOnly).
func (l *llGen) vecAlloca(t types.Type, what string) string {
	return l.allocaFor(t, what)
}

// lanesOnly reports whether t is a Simd, a Mask, or an array of them:
// lanes and nothing else, with nothing to drop and nothing the panic
// handler reads. A frame slot is reachable from the handler, which
// kept LLVM from holding a vector in a register.
func lanesOnly(t types.Type) bool {
	for {
		switch x := t.(type) {
		case *types.Array:
			t = x.Elem
			continue
		case *types.Named:
			return types.IsSimd(x) || types.IsMask(x)
		}
		return false
	}
}

// vload loads the vector at p.
func (l *llGen) vload(s vecShape, p string) string {
	v := l.tmp()
	l.emit("%s = load %s, ptr %s, align %d", v, s.vt, p, s.size)
	return v
}

// vresult stores v, a vector of shape s, in a new value of type t.
func (l *llGen) vresult(t types.Type, s vecShape, v string) llVal {
	out := l.vecAlloca(t, "vec")
	l.emit("store %s %s, ptr %s, align %d", s.vt, v, out, s.size)
	return llVal{t: t, v: out}
}

// vsplat is a vector of n lanes of the scalar v of IR type et.
func (l *llGen) vsplat(vt, et, v string, n int64) string {
	one := l.tmp()
	l.emit("%s = insertelement <%d x %s> poison, %s %s, i64 0", one, n, et, et, v)
	r := l.tmp()
	l.emit("%s = shufflevector <%d x %s> %s, <%d x %s> poison, <%d x i32> zeroinitializer", r, n, et, one, n, et, n)
	return r
}

// vconst is a vector of n lanes of the constant c.
func vconst(n int64, et, c string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = et + " " + c
	}
	return "<" + strings.Join(parts, ", ") + ">"
}

// vintr declares an overloaded intrinsic once and calls it.
func (l *llGen) vintr(ret, name string, args ...string) string {
	var tys []string
	for _, a := range args {
		ty, _ := splitArg(a)
		tys = append(tys, ty)
	}
	l.declare(name, fmt.Sprintf("declare %s @%s(%s)", ret, name, strings.Join(tys, ", ")))
	r := l.tmp()
	l.emit("%s = call %s @%s(%s)", r, ret, name, strings.Join(args, ", "))
	return r
}

// vsuffix is an intrinsic's suffix for a vector: v4f32, v16i8.
func (s vecShape) vsuffix() string {
	switch s.et {
	case "float":
		return fmt.Sprintf("v%df32", s.n)
	case "double":
		return fmt.Sprintf("v%df64", s.n)
	}
	return fmt.Sprintf("v%d%s", s.n, s.et)
}

// vany is the i1 that says whether a lane of the <N x i1> v is set.
func (l *llGen) vany(n int64, v string) string {
	return l.vintr("i1", fmt.Sprintf("llvm.vector.reduce.or.v%di1", n), fmt.Sprintf("<%d x i1> %s", n, v))
}

// vall is the i1 that says whether every lane of the <N x i1> v is set.
func (l *llGen) vall(n int64, v string) string {
	return l.vintr("i1", fmt.Sprintf("llvm.vector.reduce.and.v%di1", n), fmt.Sprintf("<%d x i1> %s", n, v))
}

// vbool is the <N x i1> of a mask's lanes, set where the lane is.
func (l *llGen) vbool(s vecShape, m string) string {
	r := l.tmp()
	l.emit("%s = icmp ne %s %s, zeroinitializer", r, s.vt, m)
	return r
}

// vmask is the mask lanes, all ones or zero, of the <N x i1> b.
func (l *llGen) vmask(s vecShape, b string) string {
	r := l.tmp()
	l.emit("%s = sext <%d x i1> %s to %s", r, s.n, b, s.vt)
	return r
}

// simdOp open-codes a builtin of the prelude's Simd or Mask, its
// arguments evaluated (args, as funcCall writes them: the receiver
// first, an aggregate as "ptr p"). It reports false for what goes
// through the C builtin's bridge instead.
func (l *llGen) simdOp(x *ast.CallExpr, inst *fnInst, args []string) (llVal, bool) {
	fn := inst.fn
	if fn == nil || !fn.Builtin || fn.Pkg == nil || fn.Pkg.Name != "prelude" || fn.Recv == nil {
		return llVal{}, false
	}
	recv := fn.Recv.Obj.Name()
	if recv != "Simd" && recv != "Mask" {
		return llVal{}, false
	}
	sig := inst.sig
	var vt types.Type
	switch {
	case sig.Recv != nil:
		vt = l.g.subst(sig.Recv.Type)
	case sig.Result != nil && (types.IsSimd(l.g.subst(sig.Result)) || types.IsMask(l.g.subst(sig.Result))):
		vt = l.g.subst(sig.Result)
	default:
		return llVal{}, false
	}
	s := l.vecShape(vt)
	arg := func(i int) string { _, v := splitArg(args[i]); return v }
	vec := func(i int) string { return l.vload(s, arg(i)) }
	rt := l.g.subst(sig.Result)
	name := fn.Name()
	if recv == "Mask" {
		return l.maskOp(name, s, rt, vec, arg)
	}
	if s.lane.IsHalf() {
		if v, ok := l.halfSimdOp(name, s, rt, vec); ok {
			return v, true
		}
		switch name {
		case "splat", "load", "store", "load_first", "store_first", "reverse":
		default:
			return llVal{}, false
		}
	}
	isFloat := s.lane.IsFloat()
	signed := isSignedKind(s.lane)
	binop := func(op string) llVal {
		a, b := vec(0), vec(1)
		r := l.tmp()
		l.emit("%s = %s %s %s, %s", r, op, s.vt, a, b)
		return l.vresult(rt, s, r)
	}
	// An integer operation that traps where a lane overflows, with the
	// scalar's message.
	trapping := func(op, sym string, a, b string) llVal {
		pre := "u"
		if signed {
			pre = "s"
		}
		pair := fmt.Sprintf("{ %s, <%d x i1> }", s.vt, s.n)
		intr := fmt.Sprintf("llvm.%s%s.with.overflow.%s", pre, op, s.vsuffix())
		p := l.vintr(pair, intr, s.vt+" "+a, s.vt+" "+b)
		r, ov := l.tmp(), l.tmp()
		l.emit("%s = extractvalue %s %s, 0", r, pair, p)
		l.emit("%s = extractvalue %s %s, 1", ov, pair, p)
		l.check(l.vany(s.n, ov), "integer overflow in "+sym)
		return l.vresult(rt, s, r)
	}
	switch name {
	case "splat":
		return l.vresult(rt, s, l.vsplat(s.vt, s.et, arg(0), s.n)), true
	case "load":
		return l.simdLoad(x, s, rt, arg(0), arg(1)), true
	case "store":
		l.simdStore(x, s, arg(0), arg(1), arg(2))
		return llVal{t: types.Unit, v: "undef"}, true
	case "load_first":
		return l.simdLoadFirst(x, s, rt, arg(0), arg(1), arg(2)), true
	case "store_first":
		l.simdStoreFirst(x, s, arg(0), arg(1), arg(2), arg(3))
		return llVal{t: types.Unit, v: "undef"}, true
	case "add", "sub", "mul":
		if isFloat {
			return binop("f" + name), true
		}
		sym := map[string]string{"add": "+", "sub": "-", "mul": "*"}[name]
		return trapping(name, sym, vec(0), vec(1)), true
	case "div":
		if !isFloat {
			return llVal{}, false
		}
		return binop("fdiv"), true
	case "neg":
		if isFloat {
			r := l.tmp()
			l.emit("%s = fneg %s %s", r, s.vt, vec(0))
			return l.vresult(rt, s, r), true
		}
		return trapping("sub", "-", "zeroinitializer", vec(0)), true
	case "bitand", "bitor", "bitxor":
		return binop(strings.TrimPrefix(name, "bit")), true
	case "bitnot":
		r := l.tmp()
		l.emit("%s = xor %s %s, %s", r, s.vt, vec(0), vconst(s.n, s.et, "-1"))
		return l.vresult(rt, s, r), true
	case "shl", "shr":
		return l.simdShift(name, s, rt, vec(0), args[1]), true
	case "wrapping_add", "wrapping_sub", "wrapping_mul":
		return binop(strings.TrimPrefix(name, "wrapping_")), true
	case "saturating_add", "saturating_sub":
		pre := "u"
		if signed {
			pre = "s"
		}
		op := strings.TrimPrefix(name, "saturating_")
		r := l.vintr(s.vt, fmt.Sprintf("llvm.%s%s.sat.%s", pre, op, s.vsuffix()), s.vt+" "+vec(0), s.vt+" "+vec(1))
		return l.vresult(rt, s, r), true
	case "equals":
		c := l.vcompare("eq", s, vec(0), vec(1))
		return llVal{t: types.Typ[types.Bool], v: l.vall(s.n, c)}, true
	case "eq", "ne", "lt", "le", "gt", "ge":
		c := l.vcompare(name, s, vec(0), vec(1))
		return l.vresult(rt, l.vecShape(rt), l.vmask(l.vecShape(rt), c)), true
	case "reverse":
		lanes := make([]int64, s.n)
		for i := range lanes {
			lanes[i] = s.n - 1 - int64(i)
		}
		return l.vresult(rt, s, l.vshuffle(s, vec(0), "poison", lanes, s.n)), true
	case "reduce_sum":
		if !isFloat {
			return llVal{}, false
		}
		// A tree of adjacent pairs, the order docs/simd.md fixes: the
		// even lanes plus the odd ones, until one is left.
		v, w := vec(0), s.n
		for w > 1 {
			half := w / 2
			ev, od := make([]int64, half), make([]int64, half)
			for i := range ev {
				ev[i], od[i] = int64(2*i), int64(2*i+1)
			}
			hs := vecShape{vt: fmt.Sprintf("<%d x %s>", w, s.et), et: s.et, n: w}
			a, b := l.vshuffle(hs, v, "poison", ev, half), l.vshuffle(hs, v, "poison", od, half)
			v = l.tmp()
			l.emit("%s = fadd <%d x %s> %s, %s", v, half, s.et, a, b)
			w = half
		}
		r := l.tmp()
		l.emit("%s = extractelement <1 x %s> %s, i64 0", r, s.et, v)
		return llVal{t: rt, v: r}, true
	case "min", "max":
		return l.vresult(rt, s, l.vminmax(s, vec(0), vec(1), name == "max")), true
	case "abs":
		v := vec(0)
		if isFloat {
			return l.vresult(rt, s, l.vintr(s.vt, "llvm.fabs."+s.vsuffix(), s.vt+" "+v)), true
		}
		if !signed {
			return l.vresult(rt, s, v), true
		}
		low := l.tmp()
		l.emit("%s = icmp eq %s %s, %s", low, s.vt, v, vconst(s.n, s.et, minLit(int(types.LaneBits(s.lane)))))
		l.check(l.vany(s.n, low), "integer overflow in -")
		return l.vresult(rt, s, l.vintr(s.vt, "llvm.abs."+s.vsuffix(), s.vt+" "+v, "i1 false")), true
	case "sqrt", "floor", "ceil", "trunc", "round":
		// Each is correctly rounded in the lane's own type, as C's is
		// through double (simd.go).
		return l.vresult(rt, s, l.vintr(s.vt, "llvm."+name+"."+s.vsuffix(), s.vt+" "+vec(0))), true
	case "fma":
		a, b, c := vec(0), vec(1), vec(2)
		return l.vresult(rt, s, l.vintr(s.vt, "llvm.fma."+s.vsuffix(), s.vt+" "+a, s.vt+" "+b, s.vt+" "+c)), true
	}
	return llVal{}, false
}

// maskOp open-codes a builtin of the prelude's Mask.
func (l *llGen) maskOp(name string, s vecShape, rt types.Type, vec func(int) string, arg func(int) string) (llVal, bool) {
	switch name {
	case "splat":
		b := l.vsplat(fmt.Sprintf("<%d x i1>", s.n), "i1", arg(0), s.n)
		return l.vresult(rt, s, l.vmask(s, b)), true
	case "prefix":
		// Lane k is set where k < n: the lane numbers against n.
		l.countCheck(arg(0), s.n)
		idx := make([]string, s.n)
		for k := range idx {
			idx[k] = fmt.Sprintf("i64 %d", k)
		}
		b := l.tmp()
		l.emit("%s = icmp ult <%d x i64> <%s>, %s", b, s.n, strings.Join(idx, ", "), l.vsplat(fmt.Sprintf("<%d x i64>", s.n), "i64", arg(0), s.n))
		return l.vresult(rt, s, l.vmask(s, b)), true
	case "bitand", "bitor", "bitxor":
		a, b := vec(0), vec(1)
		r := l.tmp()
		l.emit("%s = %s %s %s, %s", r, strings.TrimPrefix(name, "bit"), s.vt, a, b)
		return l.vresult(rt, s, r), true
	case "bitnot":
		r := l.tmp()
		l.emit("%s = xor %s %s, %s", r, s.vt, vec(0), vconst(s.n, s.et, "-1"))
		return l.vresult(rt, s, r), true
	case "equals":
		a, b := vec(0), vec(1)
		c := l.tmp()
		l.emit("%s = icmp eq %s %s, %s", c, s.vt, a, b)
		return llVal{t: types.Typ[types.Bool], v: l.vall(s.n, c)}, true
	case "any":
		return llVal{t: types.Typ[types.Bool], v: l.vany(s.n, l.vbool(s, vec(0)))}, true
	case "all":
		return llVal{t: types.Typ[types.Bool], v: l.vall(s.n, l.vbool(s, vec(0)))}, true
	case "count", "bits":
		bits := l.tmp()
		l.emit("%s = bitcast <%d x i1> %s to i%d", bits, s.n, l.vbool(s, vec(0)), s.n)
		if name == "count" {
			bits = l.vintr(fmt.Sprintf("i%d", s.n), fmt.Sprintf("llvm.ctpop.i%d", s.n), fmt.Sprintf("i%d %s", s.n, bits))
		}
		if s.n == 64 {
			return llVal{t: rt, v: bits}, true
		}
		r := l.tmp()
		l.emit("%s = zext i%d %s to i64", r, s.n, bits)
		return llVal{t: rt, v: r}, true
	case "choose":
		ds := l.vecShape(rt)
		c := l.vbool(s, vec(0))
		a, b := l.vload(ds, arg(1)), l.vload(ds, arg(2))
		r := l.tmp()
		l.emit("%s = select <%d x i1> %s, %s %s, %s %s", r, s.n, c, ds.vt, a, ds.vt, b)
		return l.vresult(rt, ds, r), true
	}
	return llVal{}, false
}

// vcompare compares the lanes of a and b: an <N x i1>. A float's !=
// holds of a NaN, as C's does; the other comparisons do not.
func (l *llGen) vcompare(op string, s vecShape, a, b string) string {
	var pred string
	switch {
	case s.lane.IsFloat():
		pred = map[string]string{"eq": "oeq", "ne": "une", "lt": "olt", "le": "ole", "gt": "ogt", "ge": "oge"}[op]
	case op == "eq" || op == "ne":
		pred = op
	case isSignedKind(s.lane):
		pred = "s" + op
	default:
		pred = "u" + op
	}
	r := l.tmp()
	if s.lane.IsFloat() {
		l.emit("%s = fcmp %s %s %s, %s", r, pred, s.vt, a, b)
	} else {
		l.emit("%s = icmp %s %s %s, %s", r, pred, s.vt, a, b)
	}
	return r
}

// vminmax is the lesser, or the greater, of each pair of lanes, as
// laneMinMax in simd.go: for floats math.fmin's and math.fmax's, a NaN
// giving way to the other lane and -0.0 below 0.0.
func (l *llGen) vminmax(s vecShape, a, b string, max bool) string {
	if !s.lane.IsFloat() {
		pre := "u"
		if isSignedKind(s.lane) {
			pre = "s"
		}
		op := map[bool]string{true: "max", false: "min"}[max]
		return l.vintr(s.vt, fmt.Sprintf("llvm.%s%s.%s", pre, op, s.vsuffix()), s.vt+" "+a, s.vt+" "+b)
	}
	sel := func(c, x, y string) string {
		r := l.tmp()
		l.emit("%s = select <%d x i1> %s, %s %s, %s %s", r, s.n, c, s.vt, x, s.vt, y)
		return r
	}
	cmp := func(pred, x, y string) string {
		r := l.tmp()
		l.emit("%s = fcmp %s %s %s, %s", r, pred, s.vt, x, y)
		return r
	}
	// Built from the last choice out: a NaN a gives b, a NaN b gives a,
	// then the order, then the sign of a zero.
	it := fmt.Sprintf("<%d x i%d>", s.n, s.size*8)
	ai := l.tmp()
	l.emit("%s = bitcast %s %s to %s", ai, s.vt, a, it)
	neg := l.tmp()
	l.emit("%s = icmp slt %s %s, zeroinitializer", neg, it, ai)
	var r string
	if max {
		r = sel(neg, b, a)
		r = sel(cmp("ogt", b, a), b, r)
		r = sel(cmp("ogt", a, b), a, r)
	} else {
		r = sel(neg, a, b)
		r = sel(cmp("olt", b, a), b, r)
		r = sel(cmp("olt", a, b), a, r)
	}
	r = sel(cmp("uno", b, b), a, r)
	return sel(cmp("uno", a, a), b, r)
}

// vshuffle is a shufflevector of a and b, both of shape s, taking the
// lanes named: the result has len(lanes) == n lanes.
func (l *llGen) vshuffle(s vecShape, a, b string, lanes []int64, n int64) string {
	parts := make([]string, len(lanes))
	for i, x := range lanes {
		parts[i] = "i32 " + strconv.FormatInt(x, 10)
	}
	r := l.tmp()
	l.emit("%s = shufflevector %s %s, %s %s, <%d x i32> <%s>", r, s.vt, a, s.vt, b, n, strings.Join(parts, ", "))
	return r
}

// simdShift shifts every lane by the scalar count n (an IR argument),
// which traps outside [0, lane bits).
func (l *llGen) simdShift(name string, s vecShape, rt types.Type, v, n string) llVal {
	ty, c := splitArg(n)
	bits := types.LaneBits(s.lane)
	// Unsigned, a negative count is past the width too.
	bad := l.tmp()
	l.emit("%s = icmp uge %s %s, %d", bad, ty, c, bits)
	l.check(bad, "shift count out of range")
	cnt := c
	if kb := irIntBits(ty); kb > int(bits) {
		cnt = l.tmp()
		l.emit("%s = trunc %s %s to %s", cnt, ty, c, s.et)
	} else if kb < int(bits) {
		cnt = l.tmp()
		l.emit("%s = zext %s %s to %s", cnt, ty, c, s.et)
	}
	sv := l.vsplat(s.vt, s.et, cnt, s.n)
	op := "shl"
	if name == "shr" {
		op = "lshr"
		if isSignedKind(s.lane) {
			op = "ashr"
		}
	}
	r := l.tmp()
	l.emit("%s = %s %s %s, %s", r, op, s.vt, v, sv)
	return l.vresult(rt, s, r)
}

// irIntBits is the width of an IR integer type: i32 is 32.
func irIntBits(ty string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(ty, "i"))
	return n
}

// lanesAt is the address of lane 0 of a load or a store of s.n lanes
// at i in the slice whose header is at hdr: checked, i + N <= len
// written so that it cannot wrap, unless the checker proved the call
// within the slice (Info.LanesInBounds).
func (l *llGen) lanesAt(x *ast.CallExpr, s vecShape, hdr, i string) string {
	items := l.tmp()
	l.emit("%s = load ptr, ptr %s%s", items, hdr, l.tbaa("header"))
	if !l.g.info.LanesInBounds[x] {
		n := l.tmp()
		l.emit("%s = load i64, ptr %s%s", n, l.gep(hdr, l.lenOff()), l.tbaa("header"))
		past := l.tmp()
		l.emit("%s = icmp ugt i64 %s, %s", past, i, n)
		room := l.tmp()
		l.emit("%s = sub i64 %s, %s", room, n, i)
		short := l.tmp()
		l.emit("%s = icmp ult i64 %s, %d", short, room, s.n)
		bad := l.tmp()
		l.emit("%s = or i1 %s, %s", bad, past, short)
		l.check(bad, "index out of range")
	}
	p := l.tmp()
	l.emit("%s = getelementptr inbounds [%d x i8], ptr %s, i64 %s", p, s.size, items, i)
	return p
}

// countCheck is the check of load_first's, store_first's and prefix's
// count n: 0 <= n <= N, as unsigned so that a negative n fails too.
func (l *llGen) countCheck(n string, lanes int64) {
	bad := l.tmp()
	l.emit("%s = icmp ugt i64 %s, %d", bad, n, lanes)
	l.check(bad, "lane count out of range")
}

// firstAt is the address of xs[i] for load_first or store_first of n
// lanes: the count checked, then i + n <= len unless the checker proved
// it (Info.LanesInBounds).
func (l *llGen) firstAt(x *ast.CallExpr, s vecShape, hdr, i, n string) string {
	l.countCheck(n, s.n)
	items := l.tmp()
	l.emit("%s = load ptr, ptr %s%s", items, hdr, l.tbaa("header"))
	if !l.g.info.LanesInBounds[x] {
		ln := l.tmp()
		l.emit("%s = load i64, ptr %s%s", ln, l.gep(hdr, l.lenOff()), l.tbaa("header"))
		past := l.tmp()
		l.emit("%s = icmp ugt i64 %s, %s", past, i, ln)
		room := l.tmp()
		l.emit("%s = sub i64 %s, %s", room, ln, i)
		short := l.tmp()
		l.emit("%s = icmp ult i64 %s, %s", short, room, n)
		bad := l.tmp()
		l.emit("%s = or i1 %s, %s", bad, past, short)
		l.check(bad, "index out of range")
	}
	p := l.tmp()
	l.emit("%s = getelementptr inbounds [%d x i8], ptr %s, i64 %s", p, s.size, items, i)
	return p
}

// firstBytes is n lanes' size in bytes.
func (l *llGen) firstBytes(s vecShape, n string) string {
	b := l.tmp()
	l.emit("%s = mul nuw i64 %s, %d", b, n, s.size)
	return b
}

// simdLoadFirst is load_first: a zeroed vector, then the n elements
// copied into its lanes, and nothing read past them. The IR is written
// before the program's -cpu is known, so it is a copy and not a masked
// load: LLVM would expand that one lane at a time where the target has
// no masked move. A @cpu("avx512") function is the C unit's, which has
// it (simd.go, docs/simd-masked.md).
func (l *llGen) simdLoadFirst(x *ast.CallExpr, s vecShape, rt types.Type, hdr, i, n string) llVal {
	p := l.firstAt(x, s, hdr, i, n)
	out := l.vecAlloca(rt, "vec")
	l.emit("store %s zeroinitializer, ptr %s, align %d", s.vt, out, s.size)
	l.declare("llvm.memcpy", "declare void @llvm.memcpy.p0.p0.i64(ptr, ptr, i64, i1)")
	l.emit("call void @llvm.memcpy.p0.p0.i64(ptr align %d %s, ptr align %d %s, i64 %s, i1 false)", s.size, out, s.size, p, l.firstBytes(s, n))
	return llVal{t: rt, v: out}
}

// simdStoreFirst is store_first: lanes 0..n copied to ys[i..i + n].
func (l *llGen) simdStoreFirst(x *ast.CallExpr, s vecShape, v, hdr, i, n string) {
	p := l.firstAt(x, s, hdr, i, n)
	l.declare("llvm.memcpy", "declare void @llvm.memcpy.p0.p0.i64(ptr, ptr, i64, i1)")
	l.emit("call void @llvm.memcpy.p0.p0.i64(ptr align %d %s, ptr align %d %s, i64 %s, i1 false)", s.size, p, s.size, v, l.firstBytes(s, n))
}

func (l *llGen) simdLoad(x *ast.CallExpr, s vecShape, rt types.Type, hdr, i string) llVal {
	return l.vresult(rt, s, l.vload(s, l.lanesAt(x, s, hdr, i)))
}

func (l *llGen) simdStore(x *ast.CallExpr, s vecShape, v, hdr, i string) {
	val := l.vload(s, v)
	p := l.lanesAt(x, s, hdr, i)
	l.emit("store %s %s, ptr %s, align %d", s.vt, val, p, s.size)
}

// simdLit is an array literal where a Simd is wanted: its lanes in
// order.
func (l *llGen) simdLit(x *ast.ArrayLit, t types.Type) llVal {
	lane, _ := l.g.simdShape(t)
	p := l.vecAlloca(t, "vec")
	size := types.LaneBits(lane) / 8
	for i, e := range x.Elems {
		v := l.coerce(l.expr(e, lane), lane)
		l.store(lane, l.gep(p, int64(i)*size), v.v)
	}
	return llVal{t: t, v: p}
}

// simdConvert is a conversion the checker marked "bits", the same
// bytes under another type, or "lanes", each lane converted as a
// number is (SPEC §4.4).
func (l *llGen) simdConvert(ci *checker.CallInfo, to types.Type, at token.Pos) llVal {
	from := l.g.subst(l.typeOf(ci.Args[0]))
	v := l.expr(ci.Args[0], from)
	out := l.allocaPlain(fmt.Sprintf("[%d x i8]", l.layoutOf(to).size), l.layoutOf(to).align, "conv")
	if ci.Conv == "bits" {
		l.memcpy(out, v.v, to)
		return llVal{t: to, v: out}
	}
	fl, n := l.g.simdShape(from)
	tl, _ := l.g.simdShape(to)
	fs, ts := types.LaneBits(fl)/8, types.LaneBits(tl)/8
	for i := int64(0); i < n; i++ {
		lv := llVal{t: fl, v: l.load(fl, l.gep(v.v, i*fs))}
		c := l.convert(lv, tl, "", at)
		l.store(tl, l.gep(out, i*ts), c.v)
	}
	return llVal{t: to, v: out}
}

// simdShuffle is a shuffle (CallInfo.Lanes): a shufflevector of the
// operands.
func (l *llGen) simdShuffle(ci *checker.CallInfo, to types.Type) llVal {
	from := l.g.subst(l.typeOf(ci.Args[0]))
	s := l.vecShape(from)
	a := l.vload(s, l.expr(ci.Args[0], from).v)
	b := "poison"
	if len(ci.Args) == 2 {
		b = l.vload(s, l.expr(ci.Args[1], from).v)
	}
	for _, x := range ci.Lanes {
		if x >= s.n*int64(len(ci.Args)) {
			l.errorf("a shuffle of %s takes lane %d, which is not there", from, x)
			return llVal{t: to, v: "undef"}
		}
	}
	ts := l.vecShape(to)
	return l.vresult(to, ts, l.vshuffle(s, a, b, ci.Lanes, int64(len(ci.Lanes))))
}
