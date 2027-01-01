package cgen

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// TestConstConversions' 128-bit integers and floats (#2490's box on
// them): the same properties as the integers', over the same pipeline.
//
// i128 and u128 join the integers: the three conversions to and from
// them, the operators and unary minus over their edges, literals past
// int64's range as untyped constants, and depth 2 through the narrower
// types, as int and a shift's mask. The big.Int oracle is the same one;
// a value is printed as its two 64-bit halves, u64.truncate(x) and
// u64.truncate(x >> 64), so no 128-bit printing is relied on.
//
// Floats, f64 and f32: x as f64 and x as f32 of an integer, every width;
// x as T and T.saturate(x) of a float to each integer type, over the
// edges of each range, the halves past them, the infinities and NaN;
// f64 as f32 and f32 as f64; T.truncate(x) of a float, which the checker
// refuses (SPEC §4.4: a float has no bits to keep); and depth 2, an
// integer through a float and back, a float through the other width, an
// operation over the integer a float gave. Go's IEEE conversions are the
// oracle, rounded to nearest, ties to even, once; SPEC §11.11's rule for
// the trapping form, the value truncated toward zero in [min, max]. A float is
// printed as its bits, a NaN as all ones of its width.

var (
	ti128   = &cint{"i128", 128, true, false}
	tu128   = &cint{"u128", 128, false, false}
	tf64    = &cint{"f64", 64, false, true}
	tf32    = &cint{"f32", 32, false, true}
	cwide   = []*cint{ti128, tu128}
	cfloats = []*cint{tf64, tf32}
	// cintsAll are the integer types, the 128-bit ones with them.
	cintsAll = append(append([]*cint{}, cints...), cwide...)
	// callTypes are every type the program declares helpers for.
	callTypes = append(append([]*cint{}, cintsAll...), cfloats...)
)

// cshow is the f-string piece that prints call, of type t: a 128-bit
// value's two halves, a float's bits, else the value.
func cshow(t *cint, call string) string {
	switch {
	case t.float:
		return "{b_" + t.name + "(" + call + ")}"
	case t.bits == 128:
		return "{u64.truncate(" + call + ")}:{u64.truncate((" + call + ") >> 64)}"
	}
	return "{" + call + "}"
}

// cwant is what cshow prints of the oracle's value of e.
func cwant(e *cexpr) string {
	switch {
	case e.t.float:
		return cfbits(e.t, e.f)
	case e.v == nil:
		return "<no value>"
	case e.t.bits == 128:
		w := new(big.Int).Mod(e.v, new(big.Int).Lsh(big.NewInt(1), 128))
		mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(1))
		return new(big.Int).And(w, mask).String() + ":" + new(big.Int).Rsh(w, 64).String()
	}
	return e.v.String()
}

// cfbits are the bits of the float x of type t, a NaN's all ones.
func cfbits(t *cint, x float64) string {
	if math.IsNaN(x) {
		if t.bits == 32 {
			return strconv.FormatUint(math.MaxUint32, 10)
		}
		return strconv.FormatUint(math.MaxUint64, 10)
	}
	if t.bits == 32 {
		return strconv.FormatUint(uint64(math.Float32bits(float32(x))), 10)
	}
	return strconv.FormatUint(math.Float64bits(x), 10)
}

// cround is x rounded to the float type t once, an f32's widened.
func cround(t *cint, x float64) float64 {
	if t.bits != 32 {
		return x
	}
	if math.IsNaN(x) || math.IsInf(x, 0) || x == 0 {
		return float64(float32(x))
	}
	// big.Float's rounding, IEEE's, ties to even, an overflow to the
	// infinity, rather than the host's conversion.
	f, _ := new(big.Float).SetFloat64(x).Float32()
	return float64(f)
}

// cflit is the float x of type t: a decimal literal where one spells it
// (the constant path the checker folds), else its bits, T.from_bits(u);
// on the run-time path its bits through a function.
func cflit(t *cint, x float64) *cexpr {
	x = cround(t, x)
	var bits uint64
	if t.bits == 32 {
		bits = uint64(math.Float32bits(float32(x)))
	} else {
		bits = math.Float64bits(x)
	}
	e := &cexpr{t: t, f: x, b: fmt.Sprintf("%s.from_bits(id_u%d(%d))", t.name, t.bits, bits)}
	if math.IsNaN(x) || math.IsInf(x, 0) || (x == 0 && math.Signbit(x)) {
		e.a = fmt.Sprintf("%s.from_bits(%d)", t.name, bits)
		return e
	}
	s := strings.Replace(strconv.FormatFloat(x, 'e', -1, int(t.bits)), "e+", "e", 1)
	e.a = "(" + s + " as " + t.name + ")"
	return e
}

// cfromInt is x as ft, x an integer: correctly rounded, never a trap.
func cfromInt(ft *cint, x *cexpr) *cexpr {
	e := &cexpr{t: ft, kids: []*cexpr{x}, form: "as", a: "(" + x.a + ") as " + ft.name, b: "(" + x.b + ") as " + ft.name}
	if ctrapped(e) {
		return e
	}
	bf := new(big.Float).SetInt(x.v)
	if ft.bits == 32 {
		f, _ := bf.Float32()
		e.f = float64(f)
	} else {
		e.f, _ = bf.Float64()
	}
	return e
}

// cftof is x as ft, x a float of the other width: f64 to f32 rounded
// once, f32 to f64 exact.
func cftof(ft *cint, x *cexpr) *cexpr {
	e := &cexpr{t: ft, kids: []*cexpr{x}, form: "as", a: "(" + x.a + ") as " + ft.name, b: "(" + x.b + ") as " + ft.name}
	if ctrapped(e) {
		return e
	}
	e.f = cround(ft, x.f)
	return e
}

// ctoInt is a float x to the integer type t by form: as, which traps
// outside [min, max + 1) and on NaN, then truncates toward zero;
// saturate, NaN to 0 and the bounds past them; truncate, which the
// checker refuses.
func ctoInt(form string, t *cint, x *cexpr) *cexpr {
	e := &cexpr{t: t, kids: []*cexpr{x}, form: form}
	if form == "as" {
		e.a, e.b = "("+x.a+") as "+t.name, "("+x.b+") as "+t.name
	} else {
		e.a, e.b = t.name+"."+form+"("+x.a+")", t.name+"."+form+"("+x.b+")"
	}
	if ctrapped(e) {
		return e
	}
	if form == "truncate" {
		e.v, e.refuse = nil, fmt.Sprintf("%s.truncate takes an integer, not %s", t.name, x.t.name)
		return e
	}
	lo := new(big.Float).SetInt(t.min())
	hi := new(big.Float).SetInt(new(big.Int).Add(t.max(), big.NewInt(1)))
	f := x.f
	if math.IsNaN(f) {
		if form == "as" {
			return cfail(e, fmt.Sprintf("NaN as %s", t.name))
		}
		e.v = big.NewInt(0)
		return e
	}
	bf := new(big.Float).SetFloat64(f) // ±Inf included
	if form == "as" {
		// SPEC §11.11: truncated toward zero, then a trap where that
		// does not fit, so x in (min - 1, max + 1); -0.9 as u8 is 0.
		lo1 := new(big.Float).SetInt(new(big.Int).Sub(t.min(), big.NewInt(1)))
		if bf.Cmp(lo1) <= 0 || bf.Cmp(hi) >= 0 {
			return cfail(e, fmt.Sprintf("%s does not fit %s", strconv.FormatFloat(f, 'g', -1, 64), t.name))
		}
		e.v, _ = bf.Int(nil) // toward zero
		return e
	}
	switch {
	case bf.Cmp(lo) < 0:
		e.v = t.min()
	case bf.Cmp(hi) >= 0:
		e.v = t.max()
	default:
		e.v, _ = bf.Int(nil) // toward zero
	}
	return e
}

// cfloatEdges are the floats a conversion to an integer turns on: each
// type's bounds, the halves on either side of them, the largest float
// below a power of two, the infinities, NaN, the signed zeros and the
// smallest subnormal.
func cfloatEdges(ft *cint) []float64 {
	var out []float64
	seen := map[uint64]bool{}
	add := func(x float64) {
		x = cround(ft, x)
		k := math.Float64bits(x)
		if math.IsNaN(x) {
			k = 1
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, x)
		}
	}
	for _, x := range []float64{0, math.Copysign(0, -1), 0.5, -0.5, 0.9999, 1, -1, 1.5, -1.5, 2.5, -2.5, math.SmallestNonzeroFloat64, -math.SmallestNonzeroFloat64} {
		add(x)
	}
	for _, b := range []int{7, 8, 15, 16, 31, 32, 63, 64, 127, 128} {
		p := math.Ldexp(1, b)
		for _, x := range []float64{p, -p, p - 0.5, -p - 0.5, p - 1, -p + 1, math.Nextafter(p, 0), -math.Nextafter(p, 0), math.Nextafter(p, math.Inf(1)), -math.Nextafter(p, math.Inf(1))} {
			add(x)
		}
		if ft.bits == 32 {
			p32 := float64(float32(p))
			add(float64(math.Nextafter32(float32(p32), 0)))
			add(-float64(math.Nextafter32(float32(p32), 0)))
		}
	}
	for _, x := range []float64{1e30, -1e30, 1e300, -1e300, math.MaxFloat64, -math.MaxFloat64, math.MaxFloat32, -math.MaxFloat32, math.Inf(1), math.Inf(-1), math.NaN()} {
		add(x)
	}
	return out
}

// cevery is every nth of cases, the first among them: -short's share
// of a group's depth 1, which the edited-tests step of CI's quick tier
// runs.
func cevery(cases []ccase, n int) []ccase {
	var out []ccase
	for i := 0; i < len(cases); i += n {
		out = append(out, cases[i])
	}
	return out
}

// cwideLits are literals past int64's range: around 2^63, 2^64, 2^100,
// 2^127 and 2^128, each sign.
func cwideLits() []*big.Int {
	var out []*big.Int
	for _, b := range []uint{63, 64, 100, 126, 127, 128} {
		p := new(big.Int).Lsh(big.NewInt(1), b)
		for _, d := range []int64{-1, 0, 1} {
			v := new(big.Int).Add(p, big.NewInt(d))
			out = append(out, v, new(big.Int).Neg(v))
		}
	}
	return out
}

// cwideLit is the untyped literal v with the 128-bit type that holds
// it, for its run-time path, or nil for one neither holds.
func cwideLit(v *big.Int) *cexpr {
	for _, t := range cwide {
		if t.fits(v) {
			return clit(t, v)
		}
	}
	return nil
}

// constWideCases are the 128-bit integers' expressions, a sequence of
// their own so that the narrower types' draws stay as they were.
func constWideCases(short bool) []ccase {
	var out []ccase
	add := func(e *cexpr) { out = append(out, ccase{e: e, probe: e.t == cintInt}) }
	forms := []string{"as", "truncate", "saturate"}
	lits := clits()
	wide := cwideLits()
	for _, f := range forms {
		// Wide literals to every integer type; int's literals to the
		// wide types.
		for _, t := range cintsAll {
			for _, v := range wide {
				if x := cwideLit(v); x != nil {
					add(cconv(f, t, x))
				}
			}
		}
		for _, t := range cwide {
			for _, v := range lits {
				add(cconv(f, t, clit(cintInt, v)))
			}
		}
	}
	var seed uint64 = 24902
	next := func(n int) int {
		seed = seed*6364136223846793005 + 1442695040888963407
		return int((seed >> 33) % uint64(n))
	}
	for _, t := range cwide {
		edges := cedges(t)
		for _, op := range cops {
			for k := 0; k < 12; k++ {
				x, y := edges[next(len(edges))], edges[next(len(edges))]
				add(cbin(op, clit(t, x), clit(t, y)))
				add(cbin(op, clitT(t, x), clitT(t, y)))
			}
		}
		if t.signed {
			for _, v := range edges {
				add(cneg(clit(t, v)))
				add(cneg(clitT(t, v)))
			}
			for _, op := range []string{"/", "%"} {
				add(cbin(op, clit(t, t.min()), clit(t, big.NewInt(-1))))
				add(cbin(op, clitT(t, t.min()), clitT(t, big.NewInt(-1))))
			}
		}
	}
	if short {
		return cevery(out, 5)
	}
	// Depth 2: a wide value through a narrow type and back, a narrow
	// one through a wide type, an operation over either, as int (an
	// index), and a shift whose count is a masked conversion.
	inner := func() *cexpr {
		switch next(4) {
		case 0:
			return cconv(forms[next(3)], cwide[next(2)], clit(cintInt, lits[next(len(lits))]))
		case 1:
			if x := cwideLit(wide[next(len(wide))]); x != nil {
				return cconv(forms[next(3)], cintsAll[next(len(cintsAll))], x)
			}
			return cconv(forms[next(3)], cwide[next(2)], clit(cintInt, lits[next(len(lits))]))
		case 2:
			t := cwide[next(2)]
			e := cedges(t)
			return cbin(cops[next(len(cops))], clitT(t, e[next(len(e))]), clitT(t, e[next(len(e))]))
		}
		return cneg(cconv("truncate", ti128, clit(cintInt, lits[next(len(lits))])))
	}
	for k := 0; k < 600; k++ {
		switch next(4) {
		case 0:
			add(cconv(forms[next(3)], cintsAll[next(len(cintsAll))], inner()))
		case 1:
			x := inner()
			e := cedges(x.t)
			if next(2) == 0 {
				add(cbin(cops[next(len(cops))], x, clitT(x.t, e[next(len(e))])))
			} else {
				add(cbin(cops[next(len(cops))], clitT(x.t, e[next(len(e))]), x))
			}
		case 2:
			add(cconv("as", cintInt, inner()))
		default:
			t := cwide[next(2)]
			masked := cbin("&", cconv(forms[next(3)], t, clit(cintInt, lits[next(len(lits))])), clitT(t, big.NewInt(int64([]int{127, 128}[next(2)]))))
			add(cbin([]string{"<<", ">>"}[next(2)], clitT(t, cedges(t)[next(len(cedges(t)))]), masked))
		}
	}
	return out
}

// constFloatCases are the floats' expressions.
func constFloatCases(short bool) []ccase {
	var out []ccase
	add := func(e *cexpr) { out = append(out, ccase{e: e, probe: e.t == cintInt}) }
	lits := clits()
	wide := cwideLits()
	// An integer to each float: int's literals, each type's edges, the
	// wide literals.
	for _, ft := range cfloats {
		for _, v := range lits {
			add(cfromInt(ft, clit(cintInt, v)))
		}
		for _, t := range cintsAll {
			for _, v := range cedges(t) {
				add(cfromInt(ft, clitT(t, v)))
			}
		}
		for _, v := range wide {
			if x := cwideLit(v); x != nil {
				add(cfromInt(ft, x))
			}
		}
	}
	// A float to each integer type, trapping and saturating; truncate
	// refused, one per pair.
	for _, ft := range cfloats {
		edges := cfloatEdges(ft)
		for _, t := range cintsAll {
			for _, x := range edges {
				add(ctoInt("as", t, cflit(ft, x)))
				add(ctoInt("saturate", t, cflit(ft, x)))
			}
			add(ctoInt("truncate", t, cflit(ft, 1.5)))
		}
		// The other width.
		other := tf32
		if ft == tf32 {
			other = tf64
		}
		for _, x := range edges {
			add(cftof(other, cflit(ft, x)))
		}
	}
	// f64 as f32 where the rounding is a tie or just past one.
	for _, x := range []float64{1 + math.Ldexp(1, -24), 1 + math.Ldexp(1, -24) + math.Ldexp(1, -52), 1 + 3*math.Ldexp(1, -24), math.MaxFloat32 * (1 + math.Ldexp(1, -25)), math.Ldexp(1, -149), math.Ldexp(1, -150), math.Ldexp(3, -151)} {
		add(cftof(tf32, cflit(tf64, x)))
		add(cftof(tf32, cflit(tf64, -x)))
	}
	if short {
		return cevery(out, 5)
	}
	var seed uint64 = 24903
	next := func(n int) int {
		seed = seed*6364136223846793005 + 1442695040888963407
		return int((seed >> 33) % uint64(n))
	}
	intLeaf := func() *cexpr {
		t := cintsAll[next(len(cintsAll))]
		e := cedges(t)
		if next(3) == 0 {
			if x := cwideLit(wide[next(len(wide))]); x != nil {
				return x
			}
		}
		return clitT(t, e[next(len(e))])
	}
	floatLeaf := func() *cexpr {
		ft := cfloats[next(2)]
		e := cfloatEdges(ft)
		return cflit(ft, e[next(len(e))])
	}
	forms := []string{"as", "saturate"}
	for k := 0; k < 600; k++ {
		switch next(5) {
		case 0:
			// An integer through a float and back.
			add(ctoInt(forms[next(2)], cintsAll[next(len(cintsAll))], cfromInt(cfloats[next(2)], intLeaf())))
		case 1:
			// A float through the other width, then to an integer.
			x := floatLeaf()
			other := tf32
			if x.t == tf32 {
				other = tf64
			}
			add(ctoInt(forms[next(2)], cintsAll[next(len(cintsAll))], cftof(other, x)))
		case 2:
			// An operation over the integer a float gave.
			x := ctoInt(forms[next(2)], cintsAll[next(len(cintsAll))], floatLeaf())
			e := cedges(x.t)
			add(cbin(cops[next(len(cops))], x, clitT(x.t, e[next(len(e))])))
		case 3:
			// The integer a float gave, converted on.
			add(cconv([]string{"as", "truncate", "saturate"}[next(3)], cintsAll[next(len(cintsAll))], ctoInt(forms[next(2)], cintsAll[next(len(cintsAll))], floatLeaf())))
		default:
			// A float of a conversion of an integer, as an index.
			add(ctoInt(forms[next(2)], cintInt, cfromInt(cfloats[next(2)], cconv([]string{"as", "truncate", "saturate"}[next(3)], cintsAll[next(len(cintsAll))], clit(cintInt, lits[next(len(lits))])))))
		}
	}
	return out
}

// cknown is a class of wrong results main still gives, each its
// issue's: shape says whether e on backend has the class's form; cols
// are the printed columns it may hold wrong (the constant path, the
// run-time path, the initialiser; a probe's a[constant] and
// a[run-time]); panics the panics it may hold, by message; refuses,
// that it may hold the checker's refusal of what the oracle evaluates.
// Anything else fails, and a class whose shape runs must still hold one
// (TestConstConversions): a fix deletes its class.
type cknown struct {
	issue, what string
	shape       func(e *cexpr, backend string) bool
	cols        []int
	panics      []cpanic
	refuses     bool
	// initTraps marks a class whose package-level initialiser traps at
	// start-up: none is written for a case of its shape (constRun).
	initTraps bool
	// hits are what the class held, by backend ("check" for the
	// checker's refusals); spare the lines of its shape that printed
	// right.
	hits, spare map[string]int
}

// cpanic is a panic a class holds: its message, on a probe alone, and
// within a narrower shape than the class's.
type cpanic struct {
	msg   *regexp.Regexp
	probe bool
	shape func(e *cexpr, backend string) bool
}

// holdsLine says whether k holds a print of e on backend whose wrong
// columns are wrong.
func (k *cknown) holdsLine(e *cexpr, backend string, wrong []bool) bool {
	return k.cols != nil && k.shape(e, backend) && cwrongOnly(wrong, k.cols...)
}

// holdsPanic says whether k holds the panic msg of e's print on backend,
// a probe's or not.
func (k *cknown) holdsPanic(e *cexpr, backend string, probe bool, msg string) bool {
	if !k.shape(e, backend) {
		return false
	}
	for _, p := range k.panics {
		if p.msg.MatchString(msg) && (!p.probe || probe) && (p.shape == nil || p.shape(e, backend)) {
			return true
		}
	}
	return false
}

// cwalk calls f on e and each node under it.
func cwalk(e *cexpr, f func(*cexpr) bool) bool {
	if f(e) {
		return true
	}
	for _, k := range e.kids {
		if cwalk(k, f) {
			return true
		}
	}
	return false
}

// cpast64 says whether v is outside int64's range, or its minimum.
func cpast64(v *big.Int) bool {
	return v != nil && (!v.IsInt64() || v.Int64() == math.MinInt64)
}

// cwrongOnly says whether every wrong column is one of ok's.
func cwrongOnly(wrong []bool, ok ...int) bool {
	for i, w := range wrong {
		if !w {
			continue
		}
		in := false
		for _, o := range ok {
			in = in || o == i
		}
		if !in {
			return false
		}
	}
	return true
}

// cwideConv is n's untyped literal where n converts one outside int64's
// range (its minimum with min), else nil.
func cwideConv(n *cexpr, min bool) *big.Int {
	if n.form == "" || len(n.kids) != 1 || !n.kids[0].untyped || len(n.kids[0].kids) != 0 {
		return nil
	}
	v := n.kids[0].v
	if v == nil || v.IsInt64() && !(min && v.Int64() == math.MinInt64) {
		return nil
	}
	return v
}

// cneg128Lit says whether n is a negative 128-bit literal past int64's
// range, (v as i128).
func cneg128Lit(n *cexpr) bool {
	return n.typedLit && n.t.bits == 128 && cpast64(n.v) && n.v.Sign() < 0
}

// cwideAsUnsigned says whether e holds an untyped constant past int64's
// range as u64 or u128.
func cwideAsUnsigned(e *cexpr, backend string) bool {
	return cwalk(e, func(n *cexpr) bool {
		return n.form == "as" && (n.t == tu128 || n.t.name == "u64") && cwideConv(n, false) != nil
	})
}

// constKnown are main's classes of wrong results, at 602d256cd, each as
// narrow as the generator's lists let it be: the form, the target, the
// backend, the columns and the panics.
func constKnown() []*cknown {
	valueOutOfRange := regexp.MustCompile(`^panic: conversion to [a-z0-9]+: value out of range`)
	indexOutOfRange := regexp.MustCompile(`^panic: index out of range`)
	return []*cknown{
		{
			issue: "#2520",
			what: "the checker folds an untyped constant outside int64's range from its low 64 bits: as a float, as i128 or u128, " +
				"T.saturate to a type of 64 bits or fewer, and to a 128-bit one it does not fit; on C, -2^63 saturated to a type it does not fit; " +
				"the constant path and the initialiser wrong, both backends, and as an index the folded value, panicking as out of range " +
				"(T.truncate to 64 bits or fewer keeps the low bits, rightly)",
			shape: func(e *cexpr, backend string) bool {
				return cwalk(e, func(n *cexpr) bool {
					if v := cwideConv(n, false); v != nil {
						switch n.form {
						case "as":
							return n.t.float || n.t.bits == 128
						case "saturate":
							return n.t.bits <= 64 || !n.t.fits(v)
						}
						return false
					}
					return backend == "c" && n.form == "saturate" && cwideConv(n, true) != nil && !n.t.fits(cwideConv(n, true))
				})
			},
			cols:   []int{0, 2},
			panics: []cpanic{{msg: indexOutOfRange, probe: true}},
		},
		{
			issue: "#2523",
			what: "the LLVM backend spells a constant past int64's range from its low word: a negative 128-bit literal, (v as i128); " +
				"T.truncate, and T.saturate where it fits, of an untyped one to i128 or u128; the constant path wrong, " +
				"an untyped one as u64 or u128 panicking as out of range, a division by such a literal panicking as by zero, " +
				"and as an index the wrong value, panicking as out of range",
			shape: func(e *cexpr, backend string) bool {
				return backend == "llvm" && (cwideAsUnsigned(e, backend) || cwalk(e, func(n *cexpr) bool {
					if cneg128Lit(n) {
						return true
					}
					v := cwideConv(n, false)
					return v != nil && n.t.bits == 128 && (n.form == "truncate" || n.form == "saturate" && n.t.fits(v))
				}))
			},
			cols: []int{0},
			panics: []cpanic{
				{msg: regexp.MustCompile(`^panic: conversion to u(64|128): value out of range`), shape: cwideAsUnsigned},
				{msg: regexp.MustCompile(`^panic: division by zero`), shape: func(e *cexpr, backend string) bool {
					return cwalk(e, func(n *cexpr) bool {
						return (n.op == "/" || n.op == "%") && cwalk(n.kids[1], func(m *cexpr) bool { return cneg128Lit(m) })
					})
				}},
				{msg: indexOutOfRange, probe: true},
			},
		},
		{
			issue: "#2521",
			what: "the LLVM backend's 128-bit saturate is wrong at run time: u128.saturate(x) of a signed integer at or above 0, of a float at or past 2^64, " +
				"and i128.saturate(x) of a float at or past 2^127, which clamps to i64's maximum; the constant and the run-time paths wrong, " +
				"and the wrong value's own traps where it is used: a conversion out of range, an overflow, a shift count out of range, an index out of range",
			shape: func(e *cexpr, backend string) bool {
				return backend == "llvm" && cwalk(e, func(n *cexpr) bool {
					if n.form != "saturate" || len(n.kids) != 1 {
						return false
					}
					x := n.kids[0]
					switch {
					case n.t == tu128 && x.t.signed:
						return x.v != nil && x.v.Sign() >= 0
					case n.t == tu128 && x.t.float:
						return x.f >= math.Ldexp(1, 64)
					}
					return n.t == ti128 && x.t.float && x.f >= math.Ldexp(1, 127)
				})
			},
			cols: []int{0, 1},
			panics: []cpanic{
				{msg: valueOutOfRange},
				{msg: regexp.MustCompile(`^panic: integer overflow in `)},
				{msg: regexp.MustCompile(`^panic: shift count out of range`)},
				{msg: indexOutOfRange, probe: true},
			},
		},
		{
			issue: "#2527",
			what: "x as T of a float in (T.min - 1, T.min), whose truncation fits (SPEC §11.11: -0.9 as u8 is 0), traps on both backends, " +
				"is refused by the checker as a constant or left to run, and as a package-level initialiser traps at start-up, so none is written for it: -0.5 as u8, -128.5 as i8",
			shape: func(e *cexpr, backend string) bool {
				return cwalk(e, func(n *cexpr) bool {
					if n.form != "as" || n.t.float || len(n.kids) != 1 || !n.kids[0].t.float || math.IsNaN(n.kids[0].f) {
						return false
					}
					x := new(big.Float).SetFloat64(n.kids[0].f)
					return x.Cmp(new(big.Float).SetInt(n.t.min())) < 0 && x.Cmp(new(big.Float).SetInt(new(big.Int).Sub(n.t.min(), big.NewInt(1)))) > 0
				})
			},
			panics:    []cpanic{{msg: valueOutOfRange}},
			refuses:   true,
			initTraps: true,
		},
	}
}
