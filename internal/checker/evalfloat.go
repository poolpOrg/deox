package checker

import (
	"math"
	"math/big"
	"math/bits"
	"regexp"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Floats at build time (docs/consteval.md, step 3). A float is held in
// Value.Bits as the bits of the float64 equal to it: an f32 is rounded
// to float32 after every operation, which for + - * / and sqrt gives
// the f32 result, as a double holds every float and its rounding of
// the exact result. Each operation is one Go operation stored in a
// variable, which Go never fuses into a multiply-add. Every NaN is the
// one quiet NaN, so that no host's NaN leaks into a result: a NaN's
// sign and payload are what only its bits show, and those are not
// evaluated.

// canonicalNaN is the NaN every float NaN becomes.
const canonicalNaN = 0x7FF8_0000_0000_0000

// floatKindOf returns the width of the float type t, 32 or 64. The
// 16-bit floats are not evaluated yet.
func floatKindOf(t types.Type) (int, bool) {
	if t == nil || types.IsSecret(t) {
		return 0, false
	}
	b, ok := types.Underlying(t).(*types.Basic)
	if !ok {
		return 0, false
	}
	switch b.Kind {
	case types.F32:
		return 32, true
	case types.F64, types.Float:
		return 64, true
	}
	return 0, false
}

func floatValue(x float64, bits int) *Value {
	if bits == 32 {
		x = float64(float32(x))
	}
	if x != x {
		return &Value{Bits: canonicalNaN}
	}
	return &Value{Bits: math.Float64bits(x)}
}

func (v *Value) float() float64 { return math.Float64frombits(v.Bits) }

// ratFloat rounds an exact value to the float type of the width bits,
// once.
func ratFloat(r *big.Rat, bits int) float64 {
	if bits == 32 {
		f, _ := r.Float32()
		return float64(f)
	}
	f, _ := r.Float64()
	return f
}

// floatLit is a literal, of either kind, that lands in a float type.
func (ev *evaluator) floatLit(x *ast.BasicLit, bits int) *Value {
	lit := strings.ReplaceAll(x.Lit, "_", "")
	if x.Kind == token.INT {
		n, ok := new(big.Int).SetString(lit, 0)
		if !ok {
			return ev.fail(x, "a malformed literal")
		}
		return floatValue(ratFloat(new(big.Rat).SetInt(n), bits), bits)
	}
	if exp, ok := floatExp(lit); ok && (exp > maxConstExp || exp < -maxConstExp) {
		return ev.fail(x, "a float literal with an exponent this large is not evaluated at build time")
	}
	r, ok := new(big.Rat).SetString(lit)
	if !ok {
		return ev.fail(x, "a malformed literal")
	}
	return floatValue(ratFloat(r, bits), bits)
}

// floatArith is a op b, rounded once to the width bits.
func floatArith(op token.Kind, a, b float64, bits int) (*Value, bool) {
	var r float64
	switch op {
	case token.ADD:
		r = a + b
	case token.SUB:
		r = a - b
	case token.MUL:
		r = a * b
	case token.QUO:
		r = a / b
	default:
		return nil, false
	}
	return floatValue(r, bits), true
}

// floatCompare is a op b under IEEE 754: a NaN is unordered, unequal
// to everything, itself included.
func floatCompare(op token.Kind, a, b float64) bool {
	switch op {
	case token.EQL:
		return a == b
	case token.NEQ:
		return a != b
	case token.LSS:
		return a < b
	case token.LEQ:
		return a <= b
	case token.GTR:
		return a > b
	case token.GEQ:
		return a >= b
	}
	return false
}

// intToFloat converts the integer u of kind k to the float type of the
// width bits, correctly rounded once, as a C cast does.
func intToFloat(u uint64, k intKind, bits int) *Value {
	n := new(big.Int).SetUint64(u)
	if k.signed {
		n.SetInt64(int64(u))
	}
	return floatValue(ratFloat(new(big.Rat).SetInt(n), bits), bits)
}

// floatToInt converts x to the integer kind k as the backends do
// (SPEC §4.4): the value itself must lie in [min, max + 1), or the
// conversion traps; then it is truncated toward zero. A saturating one
// gives zero for a NaN and the bound for a value past one.
func floatToInt(x float64, k intKind, saturate bool) (uint64, bool) {
	lo, hi := 0.0, math.Ldexp(1, int(k.bits))
	if k.signed {
		lo, hi = -math.Ldexp(1, int(k.bits)-1), math.Ldexp(1, int(k.bits)-1)
	}
	if saturate {
		switch {
		case x != x:
			return 0, true
		case x <= lo:
			if k.signed {
				return k.norm(uint64(1) << (k.bits - 1)), true
			}
			return 0, true
		case x >= hi:
			if k.signed {
				return uint64(1)<<(k.bits-1) - 1, true
			}
			return k.norm(math.MaxUint64), true
		}
	} else if !(x >= lo && x < hi) {
		return 0, false
	}
	t := math.Trunc(x)
	if k.signed {
		return uint64(int64(t)), true
	}
	return uint64(t), true
}

// inexactMath are the functions of math that are the target's C
// library (SPEC §4.3), which the compiler never evaluates.
var inexactMath = map[string]bool{
	"sin": true, "cos": true, "tan": true, "asin": true, "acos": true, "atan": true, "atan2": true,
	"sinh": true, "cosh": true, "tanh": true, "exp": true, "exp2": true, "log": true, "log2": true,
	"log10": true, "pow": true, "cbrt": true, "hypot": true,
}

// EvalMath is the build-time result of the exact function name of std/math
// on args, false for a function the evaluator does not compute. The
// test of the freestanding runtime holds each to the runtime's.
func EvalMath(name string, args ...float64) (float64, bool) {
	arg := func(i int) float64 {
		if i < len(args) {
			return args[i]
		}
		return 0
	}
	x, y := arg(0), arg(1)
	switch name {
	case "sqrt":
		return math.Sqrt(x), len(args) == 1
	case "floor":
		return math.Floor(x), len(args) == 1
	case "ceil":
		return math.Ceil(x), len(args) == 1
	case "trunc":
		return math.Trunc(x), len(args) == 1
	case "round":
		// Half away from zero, as C's round.
		return math.Round(x), len(args) == 1
	case "abs", "fabs":
		return math.Abs(x), len(args) == 1
	case "fmin", "fmax":
		// As runtime/deox_free.c: a NaN gives way to the other
		// operand, and -0 is the smaller zero.
		if x != x {
			return y, len(args) == 2
		}
		if y != y {
			return x, len(args) == 2
		}
		if x == y {
			if math.Signbit(x) == (name == "fmin") {
				return x, len(args) == 2
			}
			return y, len(args) == 2
		}
		if (x < y) == (name == "fmin") {
			return x, len(args) == 2
		}
		return y, len(args) == 2
	case "fmod":
		return math.Mod(x, y), len(args) == 2
	case "fma":
		return math.FMA(x, y, arg(2)), len(args) == 3
	case "nan":
		return math.NaN(), len(args) == 0
	case "inf":
		return math.Inf(1), len(args) == 0
	}
	return 0, false
}

// mathCall calls a builtin of std/math: an exact one is computed, an
// inexact one is refused, as the program's one result on a target is
// its C library's.
func (ev *evaluator) mathCall(x *ast.CallExpr, ci *CallInfo, name string) *Value {
	switch name {
	case "popcount", "leading_zeros", "trailing_zeros":
		// Of a u64, an int: exact, as the target's instruction is.
		if len(ci.Args) != 1 {
			break
		}
		v := ev.expr(ci.Args[0], types.Typ[types.U64])
		if v == nil {
			return nil
		}
		switch name {
		case "popcount":
			return &Value{Bits: uint64(bits.OnesCount64(v.Bits))}
		case "leading_zeros":
			return &Value{Bits: uint64(bits.LeadingZeros64(v.Bits))}
		}
		return &Value{Bits: uint64(bits.TrailingZeros64(v.Bits))}
	}
	if inexactMath[name] {
		for _, a := range ci.Args {
			if ev.callsAny(a) && ev.expr(a, nil) == nil {
				return nil
			}
		}
		return ev.failAs(EvalImpure, x, "math.%s is computed by the target's C library and never at build time, so that one call has one result on a target (SPEC §4.3)", name)
	}
	if _, ok := EvalMath(name, make([]float64, len(ci.Args))...); !ok {
		return ev.fail(x, "math.%s is a builtin, which is not evaluated at build time yet", name)
	}
	args := make([]float64, len(ci.Args))
	for i, a := range ci.Args {
		if bits, ok := floatKindOf(ev.typeOf(a, types.Typ[types.Float])); !ok || bits != 64 {
			return ev.fail(x, "math.%s of a value that is not a float", name)
		}
		v := ev.expr(a, types.Typ[types.Float])
		if v == nil {
			return nil
		}
		args[i] = v.float()
	}
	r, _ := EvalMath(name, args...)
	return floatValue(r, 64)
}

// floatConversion is a conversion to or from a float, done false for
// one between integers.
func (ev *evaluator) floatConversion(x *ast.CallExpr, ci *CallInfo, t types.Type) (*Value, bool) {
	arg := ci.Args[0]
	at := ev.typeOf(arg, nil)
	_, fromFloat := floatKindOf(at)
	if bits, ok := floatKindOf(t); ok {
		if ci.Conv != "" {
			return ev.fail(x, "a conversion to %s is not evaluated at build time yet", t), true
		}
		if b, ok := at.(*types.Basic); ok && b.IsUntyped() {
			// A constant, in t's arithmetic.
			return ev.expr(arg, t), true
		}
		v := ev.expr(arg, at)
		if v == nil {
			return nil, true
		}
		if fromFloat {
			return floatValue(v.float(), bits), true
		}
		if k, ok := intKindOf(at); ok {
			return intToFloat(v.Bits, k, bits), true
		}
		return ev.fail(x, "a conversion from %s is not evaluated at build time yet", at), true
	}
	if !fromFloat {
		return nil, false
	}
	k, ok := intKindOf(t)
	if !ok || (ci.Conv != "" && ci.Conv != "saturate") {
		return ev.fail(x, "a conversion to %s is not evaluated at build time yet", t), true
	}
	v := ev.expr(arg, at)
	if v == nil {
		return nil, true
	}
	r, fits := floatToInt(v.float(), k, ci.Conv == "saturate")
	if !fits {
		return ev.failAs(EvalTrap, x, "a conversion to %s does not fit", t), true
	}
	return &Value{Bits: r}, true
}

// plainDecimal is the decimal syntax of a float, an optional sign,
// digits with an optional point and an optional exponent: the texts
// parse_float reads that Go's strconv reads the same way.
var plainDecimal = regexp.MustCompile(`^[+-]?([0-9]+\.?[0-9]*|\.[0-9]+)([eE][+-]?[0-9]+)?$`)

// parseFloat is strings.parse_float of a decimal text, rounded to the
// nearest f64 once, as the runtime's parser rounds it: Some of the
// value, or None for a text that is no number. Hexadecimal floats,
// inf, nan, white space and a value beyond f64's range are left to the
// running program.
func (ev *evaluator) parseFloat(x *ast.CallExpr, ci *CallInfo) *Value {
	sv := ev.expr(ci.Args[0], nil)
	if sv == nil {
		return nil
	}
	rt, _ := types.Underlying(ev.typeOf(x, nil)).(*types.Enum)
	if rt == nil {
		return ev.fail(x, "strings.parse_float returns no Option")
	}
	some, none := -1, -1
	for i, v := range rt.Variants {
		switch v.Name {
		case "Some":
			some = i
		case "None":
			none = i
		}
	}
	if some < 0 || none < 0 {
		return ev.fail(x, "strings.parse_float returns no Option")
	}
	if !plainDecimal.MatchString(sv.S) {
		for _, r := range sv.S {
			if (r < '0' || r > '9') && r != '.' && r != '+' && r != '-' && r != 'e' && r != 'E' {
				return ev.fail(x, "strings.parse_float of %q is not evaluated at build time yet: only a decimal text is", sv.S)
			}
		}
		return &Value{Tag: none}
	}
	f, err := strconv.ParseFloat(sv.S, 64)
	if err != nil {
		return ev.fail(x, "strings.parse_float of %q is beyond f64, which is not evaluated at build time yet", sv.S)
	}
	return &Value{Tag: some, Elems: []*Value{floatValue(f, 64)}}
}
