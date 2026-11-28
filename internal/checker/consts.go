package checker

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// An untyped constant is exact until context gives it a type (SPEC
// §4.2): `1 << 70` is a constant, and `(1 << 70) >> 68` is 4. When an
// untyped expression takes its type, it is evaluated once, exactly, in
// the arithmetic of that type's kind: an integer type divides as
// integers, so `7 / 2` is 3 as an int and 3.5 as an f64. Only the final
// value is checked against the type, and the backends emit that value
// instead of the arithmetic.

// Folded is the value of a constant expression, in the type the checker
// gave it: Int for an integer type, Float, already rounded to the type,
// for a float type.
type Folded struct {
	Int     *big.Int
	Float   float64
	IsFloat bool
}

// maxConstBits bounds an integer constant: `1 << 100000000` is refused
// rather than computed.
const maxConstBits = 512

// maxRatBits bounds the numerator and denominator of a float constant
// folded exactly: enough for every finite double and their products.
// Beyond it, as for a division by zero or a value past the type's
// largest, the float arithmetic is left to run time, where it never
// traps (SPEC §4.3) and gives an infinity or a NaN.
const maxRatBits = 8192

// maxConstExp bounds the decimal exponent of a float literal folded
// exactly; 1e400 / 1e300 is fine, 1e100000000 is left to run time.
const maxConstExp = 10000

type foldState int

const (
	notConst foldState = iota // a part of the expression is not a constant
	failed                    // an error was reported
	folded
)

// constVal is an exact value under folding: i in integer arithmetic, r
// in rational arithmetic.
type constVal struct {
	i *big.Int
	r *big.Rat
}

// checkConstant evaluates e, an untyped constant expression taking the
// type t, reports a value that t cannot hold, and records the value for
// the backends where e is more than a literal.
func (c *Checker) checkConstant(e ast.Expr, t types.Type) {
	if e == nil || t == nil {
		return
	}
	b, ok := types.Underlying(t).(*types.Basic)
	if !ok || b.IsUntyped() || !b.IsNumeric() {
		return
	}
	isFloat := b.IsFloat()
	v, st := c.fold(e, isFloat, b)
	if st != folded {
		return
	}
	pos := e.Pos()
	if lit := numberLit(e); lit != nil {
		pos = lit.At
	}
	var f Folded
	if isFloat {
		var x float64
		if b.IsHalf() {
			// Rounded once into the 16-bit format, not through an
			// f64, which would round twice (docs/f16.md). Both
			// backends hold the bits, so an infinity is folded too.
			x = types.RoundHalf(b.Kind, v.r)
			if x == 0 && negZero(e) {
				x = math.Copysign(0, -1)
			}
			c.info.Consts[e] = &Folded{Float: x, IsFloat: true}
			return
		} else if b.Kind == types.F32 {
			x32, _ := v.r.Float32()
			x = float64(x32)
		} else {
			x, _ = v.r.Float64()
		}
		if math.IsInf(x, 0) {
			// An infinity, as the arithmetic gives at run time.
			return
		}
		f = Folded{Float: x, IsFloat: true}
	} else {
		lo, hi := intRange(b)
		if v.i.Cmp(lo) < 0 || v.i.Cmp(hi) > 0 {
			c.errorf(pos, "the constant %s does not fit in %s, which holds %s to %s%s", v.i, t, lo, hi, widerHint(v.i, b))
			return
		}
		f = Folded{Int: v.i}
	}
	if numberLit(e) != nil {
		// A literal is emitted as written.
		return
	}
	c.info.Consts[e] = &f
}

// fold evaluates e exactly, in rational arithmetic when float is set
// and in integer arithmetic otherwise; b is the type the result takes,
// which decides what ~ means.
func (c *Checker) fold(e ast.Expr, float bool, b *types.Basic) (constVal, foldState) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return c.fold(x.X, float, b)
	case *ast.BasicLit:
		return c.foldLit(x, float)
	case *ast.Ident, *ast.SelectorExpr:
		// A unit's name is the constant one of that unit (units.go).
		if v, st, ok := c.foldUnit(x, float); ok {
			return v, st
		}
	case *ast.UnaryExpr:
		switch x.Op {
		case token.SUB:
			v, st := c.fold(x.X, float, b)
			if st != folded {
				return v, st
			}
			if float {
				return constVal{r: new(big.Rat).Neg(v.r)}, folded
			}
			return constVal{i: new(big.Int).Neg(v.i)}, folded
		case token.TILDE:
			v, st := c.fold(x.X, false, b)
			if st != folded {
				return v, st
			}
			n := new(big.Int)
			if b.IsUnsigned() {
				// ~ flips the bits of the type, as it does at run time.
				_, hi := intRange(b)
				n.Xor(v.i, hi)
			} else {
				n.Not(v.i)
			}
			return c.result(n, float, x.At)
		}
		return constVal{}, notConst
	case *ast.BinaryExpr:
		if t, ok := c.info.Types[x].(*types.Basic); ok && !t.IsUntyped() && !t.IsNumeric() {
			return constVal{}, notConst
		}
		switch x.Op {
		case token.ADD, token.SUB, token.MUL, token.QUO:
			l, st := c.fold(x.X, float, b)
			if st != folded {
				return l, st
			}
			r, st := c.fold(x.Y, float, b)
			if st != folded {
				return r, st
			}
			if float {
				z := new(big.Rat)
				switch x.Op {
				case token.ADD:
					z.Add(l.r, r.r)
				case token.SUB:
					z.Sub(l.r, r.r)
				case token.MUL:
					z.Mul(l.r, r.r)
				case token.QUO:
					if r.r.Sign() == 0 {
						// An infinity or a NaN, at run time.
						return constVal{}, notConst
					}
					z.Quo(l.r, r.r)
				}
				if z.Num().BitLen() > maxRatBits || z.Denom().BitLen() > maxRatBits {
					return constVal{}, notConst
				}
				return constVal{r: z}, folded
			}
			z := new(big.Int)
			switch x.Op {
			case token.ADD:
				z.Add(l.i, r.i)
			case token.SUB:
				z.Sub(l.i, r.i)
			case token.MUL:
				z.Mul(l.i, r.i)
			case token.QUO:
				if r.i.Sign() == 0 {
					c.errorf(x.At, "division by zero in a constant expression")
					return constVal{}, failed
				}
				z.Quo(l.i, r.i)
			}
			return c.result(z, false, x.At)
		case token.REM, token.AND, token.OR, token.XOR:
			// Integer operators: their operands are integers whatever
			// the result becomes.
			l, st := c.fold(x.X, false, b)
			if st != folded {
				return l, st
			}
			r, st := c.fold(x.Y, false, b)
			if st != folded {
				return r, st
			}
			z := new(big.Int)
			switch x.Op {
			case token.REM:
				if r.i.Sign() == 0 {
					c.errorf(x.At, "division by zero in a constant expression")
					return constVal{}, failed
				}
				z.Rem(l.i, r.i)
			case token.AND:
				z.And(l.i, r.i)
			case token.OR:
				z.Or(l.i, r.i)
			case token.XOR:
				z.Xor(l.i, r.i)
			}
			return c.result(z, float, x.At)
		case token.SHL, token.SHR:
			l, st := c.fold(x.X, false, b)
			if st != folded {
				return l, st
			}
			r, st := c.fold(x.Y, false, b)
			if st != folded {
				return r, st
			}
			if r.i.Sign() < 0 {
				c.errorf(x.Y.Pos(), "the shift count %s is negative", r.i)
				return constVal{}, failed
			}
			z := new(big.Int)
			if x.Op == token.SHL {
				if !r.i.IsInt64() || r.i.Int64() > maxConstBits {
					c.errorf(x.At, "the constant %s << %s is too large: a constant holds at most %d bits", l.i, r.i, maxConstBits)
					return constVal{}, failed
				}
				z.Lsh(l.i, uint(r.i.Int64()))
			} else {
				n := uint(maxConstBits + 1)
				if r.i.IsInt64() && r.i.Int64() < int64(n) {
					n = uint(r.i.Int64())
				}
				z.Rsh(l.i, n)
			}
			return c.result(z, float, x.At)
		}
	}
	return constVal{}, notConst
}

// result checks the size of an integer result and gives it the kind
// asked for.
func (c *Checker) result(z *big.Int, float bool, pos token.Pos) (constVal, foldState) {
	if z.BitLen() > maxConstBits {
		c.errorf(pos, "the constant is too large: a constant holds at most %d bits", maxConstBits)
		return constVal{}, failed
	}
	if float {
		return constVal{r: new(big.Rat).SetInt(z)}, folded
	}
	return constVal{i: z}, folded
}

// foldLit reads a numeric literal exactly.
func (c *Checker) foldLit(x *ast.BasicLit, float bool) (constVal, foldState) {
	lit := strings.ReplaceAll(x.Lit, "_", "")
	switch x.Kind {
	case token.INT:
		n := new(big.Int)
		if _, ok := n.SetString(lit, 0); !ok {
			return constVal{}, notConst
		}
		return c.result(n, float, x.At)
	case token.FLOAT:
		if !float {
			return constVal{}, notConst
		}
		if exp, ok := floatExp(lit); ok && (exp > maxConstExp || exp < -maxConstExp) {
			return constVal{}, notConst
		}
		r, ok := new(big.Rat).SetString(lit)
		if !ok {
			return constVal{}, notConst
		}
		return constVal{r: r}, folded
	}
	return constVal{}, notConst
}

// floatExp returns the exponent written in a float literal, decimal or
// hexadecimal.
func floatExp(lit string) (int, bool) {
	marks := "eE"
	if strings.HasPrefix(lit, "0x") || strings.HasPrefix(lit, "0X") {
		marks = "pP"
	}
	i := strings.IndexAny(lit, marks)
	if i < 0 {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(lit[i+1:], "+"))
	if err != nil {
		// Too many digits for an int is too large an exponent.
		return math.MaxInt, true
	}
	if marks == "pP" {
		// A binary exponent: about 0.3 decimal digits a bit.
		n = n * 3 / 10
	}
	return n, true
}

// intRange returns the smallest and largest values of an integer type.
func intRange(b *types.Basic) (lo, hi *big.Int) {
	bits := uint(64)
	switch b.Kind {
	case types.I8, types.U8:
		bits = 8
	case types.I16, types.U16:
		bits = 16
	case types.I32, types.U32:
		bits = 32
	case types.I128, types.U128:
		bits = 128
	}
	lo, hi = new(big.Int), new(big.Int).Lsh(big.NewInt(1), bits)
	if !b.IsUnsigned() {
		hi.Rsh(hi, 1)
		lo.Neg(hi)
	}
	return lo, hi.Sub(hi, big.NewInt(1))
}

// widerHint names the smallest integer type that holds n, as the fix
// for a constant that does not fit in b.
func widerHint(n *big.Int, b *types.Basic) string {
	kinds := []types.BasicKind{types.I8, types.I16, types.I32, types.I64, types.I128}
	if b.IsUnsigned() && n.Sign() >= 0 {
		kinds = []types.BasicKind{types.U8, types.U16, types.U32, types.U64, types.U128}
	}
	for _, k := range kinds {
		lo, hi := intRange(types.Typ[k])
		if n.Cmp(lo) >= 0 && n.Cmp(hi) <= 0 {
			return "; use " + types.Typ[k].Name + ", which holds it"
		}
	}
	return "; no integer type holds it"
}

// negZero reports whether a constant expression that folded to zero is
// written as a negated one, -0.0, whose sign a float keeps.
func negZero(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.UnaryExpr:
			return x.Op == token.SUB && !negZero(x.X)
		}
		return false
	}
}
