package main

import (
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestBackendsAgree holds the C backend, the LLVM backend, wasi/wasm32
// and the build-time evaluator to one arithmetic (SPEC §4.3, §4.4,
// §11.10): every integer operation of every integer type on its edge
// values, the float conversions and comparisons, and f16 and bf16
// rounding, against an exact oracle written here. A value that differs,
// or a trap that does not panic, fails it.
//
// A run takes a sample of the cases, the same every time;
// DEOX_AGREEMENT_FULL=1 takes them all, for a local run after a change
// to the backends or the evaluator.
func TestBackendsAgree(t *testing.T) {
	if testing.Short() {
		t.Skip("builds four programs with each backend")
	}
	full := os.Getenv("DEOX_AGREEMENT_FULL") != ""
	cache, dir := sharedCache(t), t.TempDir()
	ints := intProbe(full)
	floats := floatProbe()
	write := func(name, src string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	intSrc, intConst := write("ints.dx", ints.program), write("ints_const.dx", ints.consts)
	floatSrc, floatConst := write("floats.dx", floats.program), write("floats_const.dx", floats.consts)

	type execution struct {
		name  string
		flags []string
		wasm  bool
	}
	execs := []execution{{name: "c", flags: []string{"-fast"}}}
	if _, err := llvmClang(); err == nil {
		execs = append(execs, execution{name: "llvm", flags: []string{"-backend=llvm"}})
	} else {
		t.Log("no clang: the LLVM backend is not compared")
	}
	if why := wasmMissing(); why == "" {
		execs = append(execs, execution{name: "wasm32", flags: []string{"-target", "wasi/wasm32"}, wasm: true})
	} else {
		t.Logf("%s: wasi/wasm32 is not compared", why)
	}
	build := func(t *testing.T, src string, e execution) string {
		t.Helper()
		out := strings.TrimSuffix(src, ".dx") + "." + e.name
		if e.wasm {
			out += ".wasm"
		}
		args := append(append([]string{"build"}, e.flags...), "-o", out, src)
		if so, se, code := cli(t, cache, dir, "", args...); code != 0 {
			t.Fatalf("deox %s: exit %d\n%s%s", strings.Join(args, " "), code, so, se)
		}
		return out
	}
	run := func(bin string, wasm bool, args ...string) (string, string, error) {
		var cmd *exec.Cmd
		if wasm {
			cmd = exec.Command("wasmtime", append([]string{"run", bin}, args...)...)
		} else {
			cmd = exec.Command(bin, args...)
		}
		var out, errs strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errs
		err := cmd.Run()
		return out.String(), errs.String(), err
	}
	check := func(t *testing.T, what, got, want string) {
		t.Helper()
		if got == want {
			return
		}
		g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
		n := 0
		for i := 0; i < len(g) || i < len(w); i++ {
			var a, b string
			if i < len(g) {
				a = g[i]
			}
			if i < len(w) {
				b = w[i]
			}
			if a != b {
				if n++; n <= 8 {
					t.Errorf("%s line %d: got %q, want %q", what, i+1, a, b)
				}
			}
		}
		if n > 8 {
			t.Errorf("%s: %d lines differ", what, n)
		}
	}

	for _, e := range execs {
		e := e
		t.Run(e.name, func(t *testing.T) {
			for _, p := range []struct {
				src   string
				probe probe
			}{{intSrc, ints}, {floatSrc, floats}} {
				bin := build(t, p.src, e)
				out, errs, err := run(bin, e.wasm)
				if err != nil {
					t.Fatalf("%s: %v\n%s", filepath.Base(p.src), err, errs)
				}
				check(t, filepath.Base(p.src), out, p.probe.want)
				for _, tr := range p.probe.traps {
					_, errs, err := run(bin, e.wasm, tr.args...)
					if err == nil || !strings.Contains(errs, "panic: ") {
						t.Errorf("%s %s: does not trap (exit %v)\n%s", filepath.Base(p.src), tr.what, err, errs)
					}
				}
			}
		})
	}
	// The evaluator: the same values computed as consts, printed by a
	// program the C backend builds.
	t.Run("const", func(t *testing.T) {
		for _, p := range []struct {
			src  string
			want string
		}{{intConst, ints.want}, {floatConst, floats.constWant}} {
			bin := build(t, p.src, execs[0])
			out, errs, err := run(bin, false)
			if err != nil {
				t.Fatalf("%s: %v\n%s", filepath.Base(p.src), err, errs)
			}
			check(t, filepath.Base(p.src), out, p.want)
		}
	})
}

// wasmMissing says why wasi/wasm32 cannot be compared here, as
// wasmReady would skip, or "" when it can.
func wasmMissing() string {
	if _, err := exec.LookPath("wasmtime"); err != nil {
		return "no wasmtime"
	}
	probe := exec.Command("clang", "--target=wasm32-wasip1", "-c", "-o", os.DevNull, "-x", "c", "-")
	probe.Stdin = strings.NewReader("int x;\n")
	if probe.Run() != nil {
		return "no clang for wasm32 or no wasi-libc"
	}
	return ""
}

// probe is a generated program, its consts twin, the output the oracle
// expects of each, and the cases that must trap, by their arguments.
type probe struct {
	program, consts string
	want, constWant string
	traps           []trapCase
}

type trapCase struct {
	what string
	args []string
}

// ---------------------------------------------------------------------------
// Integers

type intType struct {
	name   string
	width  int
	signed bool
}

var intTypes = []intType{
	{"i8", 8, true}, {"i16", 16, true}, {"i32", 32, true}, {"i64", 64, true}, {"i128", 128, true},
	{"u8", 8, false}, {"u16", 16, false}, {"u32", 32, false}, {"u64", 64, false}, {"u128", 128, false},
	{"int", 64, true},
}

var intOps = []string{"+", "-", "*", "neg", "/", "%", "<<", ">>"}

func (it intType) bounds() (lo, hi *big.Int) {
	one := big.NewInt(1)
	if it.signed {
		hi = new(big.Int).Sub(new(big.Int).Lsh(one, uint(it.width-1)), one)
		lo = new(big.Int).Neg(new(big.Int).Lsh(one, uint(it.width-1)))
		return lo, hi
	}
	return big.NewInt(0), new(big.Int).Sub(new(big.Int).Lsh(one, uint(it.width)), one)
}

// values are the operands: the bounds, the small numbers, a middle
// power of two, and their negatives for a signed type.
func (it intType) values() []*big.Int {
	lo, hi := it.bounds()
	one := big.NewInt(1)
	cand := []*big.Int{lo, new(big.Int).Add(lo, one), big.NewInt(0), big.NewInt(1), big.NewInt(2), big.NewInt(3), big.NewInt(100),
		new(big.Int).Sub(hi, one), hi, new(big.Int).Lsh(one, uint(it.width/2))}
	if it.signed {
		cand = append(cand, big.NewInt(-1), big.NewInt(-2), big.NewInt(-3), big.NewInt(-100), new(big.Int).Neg(new(big.Int).Lsh(one, uint(it.width/2))))
	}
	var out []*big.Int
	for _, v := range cand {
		if v.Cmp(lo) < 0 || v.Cmp(hi) > 0 {
			continue
		}
		dup := false
		for _, o := range out {
			dup = dup || o.Cmp(v) == 0
		}
		if !dup {
			out = append(out, v)
		}
	}
	return out
}

func (it intType) counts() []int {
	return []int{-1, 0, 1, 2, it.width - 1, it.width, it.width + 1, 200}
}

// oracle is the result of a case, or nil when it traps.
func (it intType) oracle(op string, a, b *big.Int, s int) *big.Int {
	lo, hi := it.bounds()
	fit := func(r *big.Int) *big.Int {
		if r.Cmp(lo) < 0 || r.Cmp(hi) > 0 {
			return nil
		}
		return r
	}
	switch op {
	case "+":
		return fit(new(big.Int).Add(a, b))
	case "-":
		return fit(new(big.Int).Sub(a, b))
	case "*":
		return fit(new(big.Int).Mul(a, b))
	case "neg":
		return fit(new(big.Int).Neg(a))
	case "/":
		if b.Sign() == 0 {
			return nil
		}
		return fit(new(big.Int).Quo(a, b)) // Quo truncates toward zero
	case "%":
		if b.Sign() == 0 {
			return nil
		}
		return new(big.Int).Rem(a, b) // the sign of the dividend; MIN % -1 is 0
	case "<<", ">>":
		if s < 0 || s >= it.width {
			return nil
		}
		if op == ">>" {
			return new(big.Int).Rsh(a, uint(s)) // arithmetic for a negative a
		}
		m := new(big.Int).Lsh(a, uint(s))
		mod := new(big.Int).Lsh(big.NewInt(1), uint(it.width))
		m.Mod(m, mod)
		if it.signed && m.Cmp(hi) > 0 {
			m.Sub(m, mod)
		}
		return m
	}
	panic(op)
}

func (it intType) literal(v *big.Int) string {
	lo, hi := it.bounds()
	switch {
	case v.Cmp(lo) == 0 && lo.Sign() < 0:
		return it.name + ".min"
	case v.Cmp(hi) == 0:
		return it.name + ".max"
	case v.Sign() < 0:
		return fmt.Sprintf("(0 as %s - %s as %s)", it.name, new(big.Int).Neg(v), it.name)
	}
	return fmt.Sprintf("(%s as %s)", v, it.name)
}

type intCase struct{ op, i, j int }

func intProbe(full bool) probe {
	rng := rand.New(rand.NewSource(1))
	var prog, consts, want strings.Builder
	var traps []trapCase
	prog.WriteString("import \"os\"\nimport \"strings\"\n\n")
	prog.WriteString("fn c(k: int) -> int {\n    return match k {\n")
	consts.WriteString("fn c(k: int) -> int {\n    return match k {\n")
	for k, n := range []int{-1, 0, 1, 2} {
		fmt.Fprintf(&prog, "        %d => %d\n", k, n)
		fmt.Fprintf(&consts, "        %d => %d\n", k, n)
	}
	// The counts that depend on the width come from w(t, k).
	prog.WriteString("        _ => 200\n    }\n}\n\n")
	consts.WriteString("        _ => 200\n    }\n}\n\n")
	type sampled struct {
		it    intType
		cases []intCase
	}
	var all []sampled
	var dispatch strings.Builder
	var constLines, constMain strings.Builder
	for ti, it := range intTypes {
		vs, cs := it.values(), it.counts()
		var fn strings.Builder
		fmt.Fprintf(&fn, "fn v_%s(k: int) -> %s {\n    return match k {\n", it.name, it.name)
		for k, v := range vs {
			fmt.Fprintf(&fn, "        %d => %s\n", k, it.literal(v))
		}
		fmt.Fprintf(&fn, "        _ => 0\n    }\n}\n\n")
		fmt.Fprintf(&fn, "fn s_%s(k: int) -> int {\n    return match k {\n", it.name)
		for k, s := range cs {
			fmt.Fprintf(&fn, "        %d => %d\n", k, s)
		}
		fmt.Fprintf(&fn, "        _ => 0\n    }\n}\n\n")
		neg := "a"
		if it.signed {
			neg = "-a"
		}
		fmt.Fprintf(&fn, "fn op_%s(o: int, a: %s, b: %s, s: int) -> %s {\n    return match o {\n        0 => a + b\n        1 => a - b\n        2 => a * b\n        3 => %s\n        4 => a / b\n        5 => a %% b\n        6 => a << s\n        7 => a >> s\n        _ => a\n    }\n}\n\n", it.name, it.name, it.name, it.name, neg)
		prog.WriteString(fn.String())
		consts.WriteString(fn.String())
		var values []intCase
		trapsBy := map[int][]intCase{}
		for oi, op := range intOps {
			if op == "neg" && !it.signed {
				continue
			}
			n := len(vs)
			if op == "<<" || op == ">>" {
				n = len(cs)
			}
			for i := range vs {
				for j := 0; j < n; j++ {
					if op == "neg" && j > 0 {
						continue
					}
					var b *big.Int
					s := 0
					if op == "<<" || op == ">>" {
						s, b = cs[j], big.NewInt(0)
					} else {
						b = vs[j]
					}
					if it.oracle(op, vs[i], b, s) == nil {
						trapsBy[oi] = append(trapsBy[oi], intCase{oi, i, j})
					} else {
						values = append(values, intCase{oi, i, j})
					}
				}
			}
		}
		if !full {
			rng.Shuffle(len(values), func(a, b int) { values[a], values[b] = values[b], values[a] })
			if len(values) > 48 {
				values = values[:48]
			}
			sort.Slice(values, func(a, b int) bool {
				x, y := values[a], values[b]
				if x.op != y.op {
					return x.op < y.op
				}
				if x.i != y.i {
					return x.i < y.i
				}
				return x.j < y.j
			})
		}
		all = append(all, sampled{it, values})
		var ops []int
		for oi := range trapsBy {
			ops = append(ops, oi)
		}
		sort.Ints(ops)
		for _, oi := range ops {
			cs := trapsBy[oi]
			if !full {
				cs = []intCase{cs[rng.Intn(len(cs))]}
			}
			for _, tc := range cs {
				traps = append(traps, trapCase{
					what: fmt.Sprintf("%s %s with operands %d %d", it.name, intOps[tc.op], tc.i, tc.j),
					args: []string{fmt.Sprint(ti), fmt.Sprint(tc.op), fmt.Sprint(tc.i), fmt.Sprint(tc.j)},
				})
			}
		}
		fmt.Fprintf(&dispatch, "            %d => println(f\"{op_%s(o, v_%s(i), v_%s(j), s_%s(j))}\")\n", ti, it.name, it.name, it.name, it.name)
		for n, tc := range values {
			fmt.Fprintf(&constLines, "const k_%s_%d: %s = op_%s(%d, v_%s(%d), v_%s(%d), s_%s(%d))\n", it.name, n, it.name, it.name, tc.op, it.name, tc.i, it.name, tc.j, it.name, tc.j)
			fmt.Fprintf(&constMain, "    println(f\"%s %d %d %d {k_%s_%d}\")\n", it.name, tc.op, tc.i, tc.j, it.name, n)
			var b *big.Int
			s := 0
			if intOps[tc.op] == "<<" || intOps[tc.op] == ">>" {
				s, b = cs[tc.j], big.NewInt(0)
			} else {
				b = vs[tc.j]
			}
			fmt.Fprintf(&want, "%s %d %d %d %s\n", it.name, tc.op, tc.i, tc.j, it.oracle(intOps[tc.op], vs[tc.i], b, s))
		}
	}
	prog.WriteString("fn main() {\n    let args = os.args()\n    if args.len() > 4 {\n")
	prog.WriteString("        let t = strings.parse_int(args[1]) or 0\n        let o = strings.parse_int(args[2]) or 0\n        let i = strings.parse_int(args[3]) or 0\n        let j = strings.parse_int(args[4]) or 0\n")
	prog.WriteString("        match t {\n" + dispatch.String() + "            _ => {}\n        }\n        return\n    }\n")
	prog.WriteString("    let base = args.len() - 1\n")
	for _, s := range all {
		var tuples []string
		for _, tc := range s.cases {
			tuples = append(tuples, fmt.Sprintf("(%d, %d, %d)", tc.op, tc.i, tc.j))
		}
		fmt.Fprintf(&prog, "    let cases_%s: List[(int, int, int)] = [%s]\n", s.it.name, strings.Join(tuples, ", "))
		fmt.Fprintf(&prog, "    for k in 0..cases_%s.len() {\n        let (o, i, j) = cases_%s[k]\n        println(f\"%s {o} {i} {j} {op_%s(o, v_%s(i + base), v_%s(j + base), s_%s(j + base))}\")\n    }\n",
			s.it.name, s.it.name, s.it.name, s.it.name, s.it.name, s.it.name, s.it.name)
	}
	prog.WriteString("}\n")
	consts.WriteString(constLines.String() + "\nfn main() {\n" + constMain.String() + "}\n")
	return probe{program: prog.String(), consts: consts.String(), want: want.String(), traps: traps}
}

// ---------------------------------------------------------------------------
// Floats, conversions, f16 and bf16

// floatCase is one line of the float probe: an expression of the
// program, as deox, of a numeric type whose bits it prints, and the
// bits the oracle gives.
type floatCase struct {
	name string
	expr string // over f(k) for the run-time values
	typ  string // float, f32, f16, bf16, bool or an integer type
	want string
}

// fvals are the run-time values f(k) picks from.
var fvals = []float64{0.0, math.Copysign(0, -1), 1.0, 0.1, 10.0, 3.9, -3.9, 1e30, 2147483647.0, 2147483648.0, -1.0, 9007199254740993.0, 16777217.0, 300.0, 3.0, 65504.0, 65520.0, 1.00390625, 1.01171875, 0.000000059604644775390625, 1e-8,
	1e300, -math.MaxFloat64, 5e-324, 2.2250738585072014e-308}

// textVals are the values of fvals printed as text, by index: the
// largest and the smallest magnitudes, whose digits run past any small
// buffer (SYNTAX §19).
var textVals = []int{3, 21, 22, 23, 24}

// textSpecs are the f-string specs they are printed under, with Go's
// format for each: strconv formats exactly at any precision, as the
// runtime does.
var textSpecs = []struct {
	spec string
	fmt  byte
	prec int
}{{"", 'g', 6}, {"f", 'f', 6}, {".200f", 'f', 200}, {".200e", 'e', 200}, {".17g", 'g', 17}, {".0e", 'e', 0}}

func fbits(x float64) string { return fmt.Sprint(math.Float64bits(x)) }

// halfBits is x rounded to nearest, ties to even, in a binary format of
// exp exponent bits and man fraction bits (f16: 5, 10; bf16: 8, 7),
// with its subnormals and its overflow to infinity.
func halfBits(x float64, exp, man int) uint16 {
	var sign uint16
	if math.Signbit(x) {
		sign = 1 << 15
	}
	ax := math.Abs(x)
	if ax == 0 {
		return sign
	}
	bias := 1<<(exp-1) - 1
	emin := 1 - bias
	inf := sign | uint16((1<<exp-1)<<man)
	_, e := math.Frexp(ax)
	e-- // ax = m * 2^e with m in [1, 2)
	if e < emin {
		q := math.RoundToEven(math.Ldexp(ax, man-emin))
		return sign | uint16(q) // q == 2^man is the least normal's encoding
	}
	q := math.RoundToEven(math.Ldexp(ax, man-e))
	if q == math.Ldexp(1, man+1) {
		q /= 2
		e++
	}
	if e > bias {
		return inf
	}
	return sign | uint16(e+bias)<<man | uint16(q-math.Ldexp(1, man))
}

func floatCases() []floatCase {
	nan := math.NaN()
	neg0 := math.Copysign(0, -1)
	b := func(v bool) string { return fmt.Sprint(v) }
	f32 := func(x float64) string { return fmt.Sprint(math.Float32bits(float32(x))) }
	return []floatCase{
		{"nan==nan", "nan() == nan()", "bool", b(nan == nan)},
		{"nan!=nan", "nan() != nan()", "bool", b(nan != nan)},
		{"nan<1", "nan() < f(2)", "bool", b(nan < 1)},
		{"1<nan", "f(2) < nan()", "bool", b(1 < nan)},
		{"nan>=nan", "nan() >= nan()", "bool", b(nan >= nan)},
		{"fmin(nan,1)", "math.fmin(nan(), f(2))", "float", fbits(1)},
		{"fmin(1,nan)", "math.fmin(f(2), nan())", "float", fbits(1)},
		{"fmax(-0,0)", "math.fmax(f(1), f(0))", "float", fbits(0)},
		{"fmin(0,-0)", "math.fmin(f(0), f(1))", "float", fbits(neg0)},
		{"fmin(-0,0)", "math.fmin(f(1), f(0))", "float", fbits(neg0)},
		{"0*-1", "f(0) * f(10)", "float", fbits(neg0)},
		{"-1*0", "f(10) * f(0)", "float", fbits(neg0)},
		{"inf", "f(2) / f(0)", "float", fbits(math.Inf(1))},
		{"-inf", "-(f(2) / f(0))", "float", fbits(math.Inf(-1))},
		{"0.1*10-1 unfused", "f(3) * f(4) - f(2)", "float", fbits(float64(0.1*10.0) - 1)},
		{"fma(0.1,10,-1)", "math.fma(f(3), f(4), -f(2))", "float", fbits(math.FMA(0.1, 10, -1))},
		{"0.1 as f32", "f(3) as f32", "f32", f32(0.1)},
		{"16777217 as f32", "f(12) as f32", "f32", f32(16777217)},
		{"1/3 in f32", "(f(2) as f32) / (f(14) as f32)", "f32", fmt.Sprint(math.Float32bits(float32(1) / float32(3)))},
		{"3.9 as int", "f(5) as int", "int", "3"},
		{"-3.9 as int", "f(6) as int", "int", "-3"},
		{"-0.0 as int", "f(1) as int", "int", "0"},
		{"2147483647.0 as i32", "f(8) as i32", "i32", "2147483647"},
		{"saturate 1e30", "i32.saturate(f(7))", "i32", "2147483647"},
		{"saturate -1e30", "i32.saturate(-f(7))", "i32", "-2147483648"},
		{"saturate nan", "i32.saturate(nan())", "i32", "0"},
		{"saturate -1 to u8", "u8.saturate(f(10))", "u8", "0"},
		{"truncate 300 to i8", "i8.truncate(f(13) as int)", "i8", "44"},
		{"2^53+1 as float", "f(11)", "float", fbits(9007199254740993.0)},
		{"u64.max as float", "u64.max as float", "float", fbits(float64(uint64(math.MaxUint64)))},
		{"f16 0.1", "f16.to_bits(f(3) as f16)", "u16", fmt.Sprint(halfBits(0.1, 5, 10))},
		{"bf16 0.1", "bf16.to_bits(f(3) as bf16)", "u16", fmt.Sprint(halfBits(0.1, 8, 7))},
		{"f16 1/3", "f16.to_bits((f(2) as f16) / (f(14) as f16))", "u16", fmt.Sprint(halfBits(1.0/3.0, 5, 10))},
		{"bf16 1/3", "bf16.to_bits((f(2) as bf16) / (f(14) as bf16))", "u16", fmt.Sprint(halfBits(1.0/3.0, 8, 7))},
		{"f16 65504", "f16.to_bits(f(15) as f16)", "u16", fmt.Sprint(halfBits(65504, 5, 10))},
		{"f16 65520 to inf", "f16.to_bits(f(16) as f16)", "u16", fmt.Sprint(halfBits(65520, 5, 10))},
		{"bf16 tie down", "bf16.to_bits(f(17) as bf16)", "u16", fmt.Sprint(halfBits(1.00390625, 8, 7))},
		{"bf16 tie up", "bf16.to_bits(f(18) as bf16)", "u16", fmt.Sprint(halfBits(1.01171875, 8, 7))},
		{"f16 least subnormal", "f16.to_bits(f(19) as f16)", "u16", fmt.Sprint(halfBits(0.000000059604644775390625, 5, 10))},
		{"f16 1e-8 to 0", "f16.to_bits(f(20) as f16)", "u16", fmt.Sprint(halfBits(1e-8, 5, 10))},
		{"f16 65504+65504", "f16.to_bits((f(15) as f16) + (f(15) as f16))", "u16", fmt.Sprint(halfBits(131008, 5, 10))},
	}
}

// floatTraps are the conversions that trap at run time (SPEC §4.4) and
// are refused as consts.
var floatTraps = []struct{ what, expr string }{
	{"NaN as int", "nan() as int"},
	{"inf as i32", "(f(2) / f(0)) as i32"},
	{"1e30 as i64", "f(7) as i64"},
	{"-1.0 as u8", "f(10) as u8"},
	{"2^31 as i32", "f(9) as i32"},
	{"300 as u8", "(f(13) as int) as u8"},
	{"-1 as u64", "(f(10) as int) as u64"},
	{"i64.min as i32", "(f(10) as i64 * i64.max - f(2) as i64) as i32"},
	{"-inf as u64", "(-(f(2) / f(0))) as u64"},
	{"index -1", "([1, 2, 3])[f(10) as int]"},
	{"index len", "([1, 2, 3])[f(14) as int]"},
	{"index int.max", "([1, 2, 3])[int.saturate(f(7))]"},
	{"slice from len+1", "([1, 2, 3])[(f(14) as int) + 1..].len()"},
}

// printed is how the probe prints a value of type typ: a float's bits,
// so that the comparison is to the bit.
func printed(typ, v string) string {
	switch typ {
	case "float":
		return "float.to_bits(" + v + ")"
	case "f32":
		return "f32.to_bits(" + v + ")"
	}
	return v
}

func floatProbe() probe {
	cases := floatCases()
	var head strings.Builder
	head.WriteString("import \"math\"\nimport \"os\"\nimport \"strings\"\n\nfn f(k: int) -> float {\n    return match k {\n")
	for k, v := range fvals {
		s := strconvFloat(v)
		fmt.Fprintf(&head, "        %d => %s\n", k, s)
	}
	head.WriteString("        _ => 0.0\n    }\n}\n\nfn nan() -> float => f(0) / f(0)\n\n")
	var prog, consts, want, constWant strings.Builder
	prog.WriteString(head.String())
	consts.WriteString(head.String())
	prog.WriteString("fn trap(k: int) {\n    match k {\n")
	var traps []trapCase
	for k, tr := range floatTraps {
		fmt.Fprintf(&prog, "        %d => println(f\"{%s}\")\n", k, tr.expr)
		traps = append(traps, trapCase{what: tr.what, args: []string{"trap", fmt.Sprint(k)}})
	}
	prog.WriteString("        _ => {}\n    }\n}\n\nfn main() {\n    let args = os.args()\n    if args.len() > 2 {\n        trap(strings.parse_int(args[2]) or 0)\n        return\n    }\n")
	var cmain strings.Builder
	for k, c := range cases {
		fmt.Fprintf(&prog, "    println(f\"%d {%s}\")\n", k, printed(c.typ, c.expr))
		fmt.Fprintf(&want, "%d %s\n", k, c.want)
		if c.typ == "f16" || c.typ == "bf16" || strings.Contains(c.expr, "f16") {
			// The evaluator does not convert to f16 or bf16 yet: those
			// lines are the run time's alone.
			continue
		}
		fmt.Fprintf(&consts, "const c%d: %s = %s\n", k, c.typ, c.expr)
		fmt.Fprintf(&cmain, "    println(f\"%d {%s}\")\n", k, printed(c.typ, fmt.Sprintf("c%d", k)))
		fmt.Fprintf(&constWant, "%d %s\n", k, c.want)
	}
	// -0.0 printed as text, the one line that is not bits.
	prog.WriteString("    println(f\"text {f(1)} {f(2) / f(0)} {nan()}\")\n")
	want.WriteString("text -0 inf nan\n")
	// Floats as text at every precision: the same digits on every
	// backend, and none read past a buffer (a hosted %f of 1e300 once
	// read 308 bytes from one of 128).
	for _, k := range textVals {
		for _, sp := range textSpecs {
			part := fmt.Sprintf("f(%d)", k)
			if sp.spec != "" {
				part += ":" + sp.spec
			}
			fmt.Fprintf(&prog, "    println(f\"text %d %s {%s}\")\n", k, sp.spec, part)
			fmt.Fprintf(&want, "text %d %s %s\n", k, sp.spec, goText(fvals[k], sp.fmt, sp.prec))
		}
	}
	// The largest precision a spec may give.
	prog.WriteString("    println(f\"text max {f(3):.1000000f}\")\n}\n")
	want.WriteString("text max " + strconv.FormatFloat(0.1, 'f', 1000000, 64) + "\n")
	consts.WriteString("\nfn main() {\n" + cmain.String() + "}\n")
	return probe{program: prog.String(), consts: consts.String(), want: want.String(), constWant: constWant.String(), traps: traps}
}

// goText is C's printf of x under %.<prec><fmt>, which Go's strconv
// writes but for %g, where Go keeps the shortest exponent form's
// trailing zeros apart and C takes them off.
func goText(x float64, f byte, prec int) string {
	if f != 'g' {
		return strconv.FormatFloat(x, f, prec, 64)
	}
	e := strconv.FormatFloat(x, 'e', prec-1, 64)
	mant, exp, _ := strings.Cut(e, "e")
	x10, _ := strconv.Atoi(exp)
	if x10 < -4 || x10 >= prec {
		if strings.Contains(mant, ".") {
			mant = strings.TrimRight(strings.TrimRight(mant, "0"), ".")
		}
		return mant + "e" + exp
	}
	s := strconv.FormatFloat(x, 'f', prec-1-x10, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// strconvFloat writes a float64 as a deox literal that reads back to it.
func strconvFloat(v float64) string {
	if v == 0 && math.Signbit(v) {
		return "-0.0"
	}
	s := fmt.Sprintf("%.17g", v)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s
}
