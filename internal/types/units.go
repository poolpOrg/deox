package types

import (
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/token"
)

// Units of measure (docs/units.md): a dimension on a built-in number,
// checked by the compiler and erased before code generation. A unit is
// a vector of integer exponents over the base units a program
// declares; an alias names a vector, and a base unit is the vector
// with its own exponent 1. f64[m/s] is the number f64 with the vector
// {m: 1, s: -1}, a type of its own.

// UnitSym is a declared unit, `unit m` or `unit N = kg * m / s**2`: an
// object of its package's scope.
type UnitSym struct {
	name string
	pos  token.Pos
	Pkg  *Package
	Pub  bool
	// Vec is what the unit stands for: for a base unit, itself with
	// exponent 1; for an alias, its expression resolved to base units.
	// It is nil while the alias is being resolved.
	Vec UnitVec
	// Base says the unit is a base unit, a dimension of its own.
	Base bool
	// A scaled unit, unit km = 1000 * m, is a symbol of its own, as a
	// base unit is: Vec is itself, and Factor and Def say what it is a
	// scale of, Factor times the vector Def over units that are not
	// scaled. Factor is nil for any other unit.
	Factor *big.Rat
	Def    UnitVec
}

// NewUnitSym creates a unit object; its vector is set when it is resolved.
func NewUnitSym(name string, pos token.Pos, pkg *Package, pub bool) *UnitSym {
	return &UnitSym{name: name, pos: pos, Pkg: pkg, Pub: pub}
}

func (u *UnitSym) Name() string   { return u.name }
func (u *UnitSym) Pos() token.Pos { return u.pos }

// Scaled reports whether u is a scaled unit, unit km = 1000 * m.
func (u *UnitSym) Scaled() bool { return u.Factor != nil }

// UnitTerm is one symbol of a vector, a base unit or a scaled one, and
// its exponent.
type UnitTerm struct {
	Base *UnitSym
	Exp  int
}

// UnitVec is a unit as a vector of exponents over base units, sorted by
// the base units' names and never holding an exponent of zero, so that
// two equal vectors have equal terms. The empty vector is no unit.
type UnitVec []UnitTerm

// unitLess orders base units for a vector: by package, then by name,
// so that a program and an error message see one order.
func unitLess(a, b *UnitSym) bool {
	pa, pb := "", ""
	if a.Pkg != nil {
		pa = a.Pkg.Path
	}
	if b.Pkg != nil {
		pb = b.Pkg.Path
	}
	if pa != pb {
		return pa < pb
	}
	return a.name < b.name
}

// normalize sorts the terms and drops the zero exponents.
func (v UnitVec) normalize() UnitVec {
	var out UnitVec
	for _, t := range v {
		if t.Exp != 0 {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return unitLess(out[i].Base, out[j].Base) })
	return out
}

// Mul is the unit of a product: the exponents added.
func (v UnitVec) Mul(w UnitVec) UnitVec {
	return v.combine(w, 1)
}

// Div is the unit of a quotient: w's exponents taken away.
func (v UnitVec) Div(w UnitVec) UnitVec {
	return v.combine(w, -1)
}

func (v UnitVec) combine(w UnitVec, sign int) UnitVec {
	exps := map[*UnitSym]int{}
	var order []*UnitSym
	for _, t := range v {
		if _, seen := exps[t.Base]; !seen {
			order = append(order, t.Base)
		}
		exps[t.Base] += t.Exp
	}
	for _, t := range w {
		if _, seen := exps[t.Base]; !seen {
			order = append(order, t.Base)
		}
		exps[t.Base] += sign * t.Exp
	}
	var out UnitVec
	for _, b := range order {
		out = append(out, UnitTerm{b, exps[b]})
	}
	return out.normalize()
}

// Pow is the unit raised to n: the exponents multiplied.
func (v UnitVec) Pow(n int) UnitVec {
	var out UnitVec
	for _, t := range v {
		out = append(out, UnitTerm{t.Base, t.Exp * n})
	}
	return out.normalize()
}

// Expand replaces every scaled unit of v by its definition: the factor
// the units' scales multiply to, and the vector over units that are not
// scaled. Two units of one dimension at two scales, km and m, expand to
// one vector, and the ratio of their factors is what rescale multiplies
// by.
func (v UnitVec) Expand() (*big.Rat, UnitVec) {
	f := big.NewRat(1, 1)
	var out UnitVec
	for _, t := range v {
		if !t.Base.Scaled() {
			out = out.Mul(UnitVec{t})
			continue
		}
		out = out.Mul(t.Base.Def.Pow(t.Exp))
		n := t.Exp
		if n < 0 {
			n = -n
		}
		p := big.NewRat(1, 1)
		for i := 0; i < n; i++ {
			p.Mul(p, t.Base.Factor)
		}
		if t.Exp < 0 {
			p.Inv(p)
		}
		f.Mul(f, p)
	}
	return f, out
}

// Equal reports whether two units are the same dimension.
func (v UnitVec) Equal(w UnitVec) bool {
	if len(v) != len(w) {
		return false
	}
	for i := range v {
		if v[i].Base != w[i].Base || v[i].Exp != w[i].Exp {
			return false
		}
	}
	return true
}

// String spells the unit as a program would: the positive exponents
// multiplied, then `/` and the negative ones, an exponent other than
// one as `**n`; `1` for no unit.
func (v UnitVec) String() string {
	var num, den []string
	for _, t := range v {
		name := t.Base.name
		exp := t.Exp
		if exp < 0 {
			exp = -exp
		}
		if exp != 1 {
			name += "**" + strconv.Itoa(exp)
		}
		if t.Exp > 0 {
			num = append(num, name)
		} else {
			den = append(den, name)
		}
	}
	s := strings.Join(num, "*")
	if s == "" {
		s = "1"
	}
	switch len(den) {
	case 0:
	case 1:
		s += "/" + den[0]
	default:
		s += "/(" + strings.Join(den, "*") + ")"
	}
	return s
}

// WithUnit is the number b with the unit u: b itself when u is empty and
// b has none, so that a plain number stays the singleton its kind has.
func WithUnit(b *Basic, u UnitVec) *Basic {
	u = u.normalize()
	if len(u) == 0 {
		if len(b.Unit) == 0 {
			return b
		}
		return Typ[b.Kind]
	}
	return &Basic{Kind: b.Kind, Name: b.Name, Unit: u}
}

// UnitOf is the unit of a type: that of the number it is, or is
// declared over, and nil for anything else.
func UnitOf(t Type) UnitVec {
	if b, ok := Underlying(t).(*Basic); ok {
		return b.Unit
	}
	return nil
}

// HasUnit reports whether t is a number with a unit.
func HasUnit(t Type) bool { return len(UnitOf(t)) > 0 }
