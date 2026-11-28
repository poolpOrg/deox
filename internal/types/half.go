package types

import (
	"math"
	"math/big"
)

// A 16-bit float format (docs/f16.md): binary16 or bfloat16.
type halfFormat struct {
	prec    uint // bits of precision, the implicit one included
	expBits uint
	emin    int // the exponent of the smallest normal value, 2^emin
}

func halfOf(k BasicKind) halfFormat {
	if k == BF16 {
		return halfFormat{prec: 8, expBits: 8, emin: -126}
	}
	return halfFormat{prec: 11, expBits: 5, emin: -14}
}

// HalfMax is the largest finite value of an f16 or a bf16.
func HalfMax(k BasicKind) float64 {
	f := halfOf(k)
	emax := 1 - f.emin
	return math.Ldexp(2-math.Ldexp(1, 1-int(f.prec)), emax)
}

// HalfEpsilon is the gap between 1 and the next f16 or bf16.
func HalfEpsilon(k BasicKind) float64 {
	return math.Ldexp(1, 1-int(halfOf(k).prec))
}

// RoundHalf rounds r once, to nearest even, into an f16 or a bf16, and
// returns the result as a float64, which holds every value of both
// exactly: an infinity past the largest finite value, and a subnormal
// where the format has one. neg says the sign, for a zero.
func RoundHalf(k BasicKind, r *big.Rat) float64 {
	f := halfOf(k)
	neg := r.Sign() < 0
	a := new(big.Rat).Abs(r)
	var v float64
	minNormal := new(big.Rat).SetFloat64(math.Ldexp(1, f.emin))
	if a.Cmp(minNormal) < 0 {
		// Below the normal range the quantum is fixed: round a
		// multiple of 2^(emin - prec + 1) to the nearest even.
		q := f.emin - int(f.prec) + 1
		scaled := new(big.Rat).Mul(a, new(big.Rat).SetFloat64(math.Ldexp(1, -q)))
		n := new(big.Int).Quo(scaled.Num(), scaled.Denom())
		rem := new(big.Rat).Sub(scaled, new(big.Rat).SetInt(n))
		switch rem.Cmp(big.NewRat(1, 2)) {
		case 1:
			n.Add(n, big.NewInt(1))
		case 0:
			if n.Bit(0) == 1 {
				n.Add(n, big.NewInt(1))
			}
		}
		v = math.Ldexp(float64(n.Int64()), q)
	} else {
		bf := new(big.Float).SetPrec(f.prec).SetMode(big.ToNearestEven).SetRat(a)
		v, _ = bf.Float64()
		if v > HalfMax(k) {
			v = math.Inf(1)
		}
	}
	if neg {
		v = -v
	}
	return v
}

// RoundHalfFloat64 is RoundHalf of a float64's exact value; NaN stays
// NaN and the infinities stay.
func RoundHalfFloat64(k BasicKind, x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	v := RoundHalf(k, new(big.Rat).SetFloat64(x))
	if v == 0 && math.Signbit(x) {
		return math.Copysign(0, -1)
	}
	return v
}

// HalfBits is the encoding of x, a value of the format k (one that
// RoundHalf gave): a sign, the biased exponent and the fraction. A NaN
// is the quiet NaN with no payload.
func HalfBits(k BasicKind, x float64) uint16 {
	f := halfOf(k)
	frac := f.prec - 1
	var sign uint16
	if math.Signbit(x) {
		sign = 1 << 15
	}
	expMask := uint16(1)<<f.expBits - 1
	switch {
	case math.IsNaN(x):
		return expMask<<frac | 1<<(frac-1)
	case math.IsInf(x, 0):
		return sign | expMask<<frac
	case x == 0:
		return sign
	}
	a := math.Abs(x)
	m, e := math.Frexp(a) // a = m * 2^e, m in [0.5, 1)
	e--                   // a = 2m * 2^e, 2m in [1, 2)
	if e < f.emin {
		q := f.emin - int(frac)
		return sign | uint16(math.Ldexp(a, -q))
	}
	bias := 1 - f.emin
	mant := uint16(math.Ldexp(2*m-1, int(frac)))
	return sign | uint16(e+bias)<<frac | mant
}

// HalfFromBits is the value of an f16's or a bf16's encoding.
func HalfFromBits(k BasicKind, b uint16) float64 {
	f := halfOf(k)
	frac := f.prec - 1
	expMask := uint16(1)<<f.expBits - 1
	exp := (b >> frac) & expMask
	mant := b & (1<<frac - 1)
	var v float64
	switch {
	case exp == expMask && mant != 0:
		return math.NaN()
	case exp == expMask:
		v = math.Inf(1)
	case exp == 0:
		v = math.Ldexp(float64(mant), f.emin-int(frac))
	default:
		v = math.Ldexp(float64(mant|1<<frac), int(exp)-(1-f.emin)-int(frac))
	}
	if b&(1<<15) != 0 {
		v = -v
	}
	return v
}
