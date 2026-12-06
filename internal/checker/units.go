package checker

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Units of measure (docs/units.md): `unit m` declares a base unit and
// `unit N = kg * m / s**2` an alias, both names of the package; a
// built-in number may carry one, f64[m/s]. The rules are arithmetic on
// vectors of exponents (types.UnitVec): + - % and the comparisons need
// one unit on both sides, * and / combine them, a literal takes the
// unit wanted of it beside + - % and none beside * and /, a unit's name
// in an expression is the constant one of that unit, and x as T attaches
// or strips a unit without changing another. Units are erased before
// code generation: f64[m] is an f64 to both backends.

// unitDecls maps a unit to its declaration, for an alias resolved on
// demand when another names it first.
func (c *Checker) collectUnit(p *pkg, d *ast.UnitDecl) {
	u := types.NewUnitSym(d.Name, d.At, p.Package, d.Pub)
	if c.unitDecls == nil {
		c.unitDecls = map[*types.UnitSym]*ast.UnitDecl{}
	}
	c.unitDecls[u] = d
	c.info.Units[u] = &DeclInfo{File: c.file, Decl: d}
	c.declare(p.Scope, d.Name, u, d.At)
}

// resolveUnits gives every unit declared in the package's files its
// vector, before the types that name them are resolved.
func (c *Checker) resolveUnits(p *pkg, late bool) {
	for _, f := range p.files {
		if c.deferredFile(p, f.Name) != late {
			continue
		}
		c.file = f.Name
		for _, d := range f.Decls {
			ud, ok := d.(*ast.UnitDecl)
			if !ok || p.redeclared[d] {
				continue
			}
			if u, ok := p.Scope.LookupLocal(ud.Name).(*types.UnitSym); ok && c.unitDecls[u] == ud {
				c.resolveUnit(p, u)
			}
		}
	}
}

// resolveUnit computes a unit's vector: a base unit is itself, an alias
// is its expression over base units. An alias that names itself, by
// however many others, is refused.
func (c *Checker) resolveUnit(p *pkg, u *types.UnitSym) {
	if u.Vec != nil || u.Base {
		return
	}
	d := c.unitDecls[u]
	if d == nil {
		return
	}
	if d.Expr == nil {
		u.Base = true
		u.Vec = types.UnitVec{{Base: u, Exp: 1}}
		return
	}
	if c.unitResolving[u] {
		c.chapterf(chapterUnits, d.At, "unit %s is defined in terms of itself; a unit is declared on its own, unit %s, or over other units", d.Name, d.Name)
		u.Base = true
		u.Vec = types.UnitVec{{Base: u, Exp: 1}}
		return
	}
	if c.unitResolving == nil {
		c.unitResolving = map[*types.UnitSym]bool{}
	}
	c.unitResolving[u] = true
	defer delete(c.unitResolving, u)
	saved := c.file
	f, v, ok := c.unitFactorVec(d.Expr, p.Scope, true)
	c.file = saved
	if !ok {
		u.Base = true
		u.Vec = types.UnitVec{{Base: u, Exp: 1}}
		return
	}
	if f.Cmp(big.NewRat(1, 1)) != 0 {
		// A scaled unit, unit km = 1000 * m: a symbol of its own,
		// Factor times what it is a scale of, with the scales of the
		// units it names folded into the factor.
		if f.Sign() <= 0 {
			c.chapterf(chapterUnits, d.At, "the factor of unit %s is %s, and a scale is a positive number: unit %s = 1000 * m", d.Name, ratString(f), d.Name)
			u.Base = true
			u.Vec = types.UnitVec{{Base: u, Exp: 1}}
			return
		}
		g, def := v.Expand()
		u.Factor = new(big.Rat).Mul(f, g)
		u.Def = append(types.UnitVec{}, def...)
		u.Vec = types.UnitVec{{Base: u, Exp: 1}}
		return
	}
	// An alias of 1, unit rad = 1, is no unit at all: its vector is
	// empty and not nil, which marks it resolved.
	u.Vec = append(types.UnitVec{}, v...)
}

// unitVecOf resolves a unit expression, in a scope, to its vector. A
// factor has no place here: a scale is declared once, as a unit.
func (c *Checker) unitVecOf(e ast.UnitExpr, scope *types.Scope) (types.UnitVec, bool) {
	_, v, ok := c.unitFactorVec(e, scope, false)
	return v, ok
}

// unitFactorVec resolves a unit expression to a factor and a vector.
// With scaled set, it is a unit's declaration, where numbers and the
// names of package-level lets are the factor of a scaled unit, unit km
// = 1000 * m; elsewhere they are refused, and the factor is one.
func (c *Checker) unitFactorVec(e ast.UnitExpr, scope *types.Scope, scaled bool) (*big.Rat, types.UnitVec, bool) {
	one := func() *big.Rat { return big.NewRat(1, 1) }
	switch x := e.(type) {
	case *ast.UnitOne:
		return one(), types.UnitVec{}, true
	case *ast.UnitNum:
		if !scaled {
			c.chapterf(chapterUnits, x.At, "a unit here holds no number but 1; a scale is declared as a unit of its own, unit km = %s * m, and named, float[km]", x.Lit)
			return nil, nil, false
		}
		r, ok := new(big.Rat).SetString(strings.ReplaceAll(x.Lit, "_", ""))
		if !ok {
			c.chapterf(chapterUnits, x.At, "%s is not a number a unit's factor can hold; write it in decimal, 1000 or 0.001", x.Lit)
			return nil, nil, false
		}
		return r, types.UnitVec{}, true
	case *ast.UnitParen:
		return c.unitFactorVec(x.X, scope, scaled)
	case *ast.UnitOp:
		lf, l, ok := c.unitFactorVec(x.X, scope, scaled)
		if !ok {
			return nil, nil, false
		}
		rf, r, ok := c.unitFactorVec(x.Y, scope, scaled)
		if !ok {
			return nil, nil, false
		}
		if x.Op == token.MUL {
			return lf.Mul(lf, rf), l.Mul(r), true
		}
		if rf.Sign() == 0 {
			c.chapterf(chapterUnits, x.At, "a unit's factor divides by zero")
			return nil, nil, false
		}
		return lf.Quo(lf, rf), l.Div(r), true
	case *ast.UnitPow:
		f, v, ok := c.unitFactorVec(x.X, scope, scaled)
		if !ok {
			return nil, nil, false
		}
		p := one()
		n := x.N
		if n < 0 {
			n = -n
		}
		for i := 0; i < n; i++ {
			p.Mul(p, f)
		}
		if x.N < 0 {
			if p.Sign() == 0 {
				c.chapterf(chapterUnits, x.At, "a unit's factor divides by zero")
				return nil, nil, false
			}
			p.Inv(p)
		}
		return p, v.Pow(x.N), true
	case *ast.UnitName:
		if scaled {
			if f, ok, isLet := c.letFactor(x, scope); isLet {
				return f, types.UnitVec{}, ok
			}
		}
		u := c.lookupUnit(x, scope)
		if u == nil {
			return nil, nil, false
		}
		return one(), u.Vec, true
	}
	c.chapterf(chapterUnits, e.Pos(), "not a unit expression")
	return nil, nil, false
}

// letFactor reads a name in a scaled unit's declaration that is a
// package-level let, unit deg = (math.pi / 180.0) * rad: its value is
// part of the factor, and must be a constant. isLet is false when the
// name is no let, for lookupUnit to resolve or refuse.
func (c *Checker) letFactor(x *ast.UnitName, scope *types.Scope) (f *big.Rat, ok, isLet bool) {
	var obj types.Object
	switch len(x.Path) {
	case 1:
		obj = scope.Lookup(x.Path[0])
	default:
		if pn, ok := scope.Lookup(x.Path[0]).(*types.PkgName); ok {
			obj = pn.Pkg.Scope.LookupLocal(x.Path[1])
			if obj != nil && !isExported(obj) {
				return nil, false, false
			}
		}
	}
	v, isVar := obj.(*types.Var)
	if !isVar {
		return nil, false, false
	}
	name := strings.Join(x.Path, ".")
	r, why := c.letConst(v, 0)
	if r == nil {
		c.chapterf(chapterUnits, x.At, "%s cannot be part of a unit's factor: %s; a factor is made of number literals and package-level lets of constant numbers", name, why)
		return nil, false, true
	}
	return r, true, true
}

// letConst is the exact value of a package-level let whose value is a
// constant number: literals, other such lets, parentheses, a minus and
// + - * /. It returns nil and the reason when it is not one.
func (c *Checker) letConst(v *types.Var, depth int) (*big.Rat, string) {
	if v.Mutable {
		return nil, v.Name() + " is mutable"
	}
	if depth > 32 {
		return nil, v.Name() + " is defined in terms of itself"
	}
	for _, p := range c.pkgs {
		if p.Package != v.Pkg {
			continue
		}
		for _, vd := range p.values {
			if vd.obj == v && vd.decl.Value != nil {
				return c.constRat(vd.decl.Value, p.Scope, depth+1)
			}
		}
	}
	return nil, v.Name() + " is not a package-level let"
}

// constRat folds a constant number expression exactly, for letConst.
func (c *Checker) constRat(e ast.Expr, scope *types.Scope, depth int) (*big.Rat, string) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return c.constRat(x.X, scope, depth)
	case *ast.BasicLit:
		if x.Kind != token.INT && x.Kind != token.FLOAT {
			return nil, "its value is not a number"
		}
		if r, ok := new(big.Rat).SetString(strings.ReplaceAll(x.Lit, "_", "")); ok {
			return r, ""
		}
		return nil, "its value " + x.Lit + " is not a decimal number"
	case *ast.UnaryExpr:
		if x.Op == token.SUB {
			r, why := c.constRat(x.X, scope, depth)
			if r == nil {
				return nil, why
			}
			return r.Neg(r), ""
		}
	case *ast.BinaryExpr:
		switch x.Op {
		case token.ADD, token.SUB, token.MUL, token.QUO:
			l, why := c.constRat(x.X, scope, depth)
			if l == nil {
				return nil, why
			}
			r, why := c.constRat(x.Y, scope, depth)
			if r == nil {
				return nil, why
			}
			switch x.Op {
			case token.ADD:
				return l.Add(l, r), ""
			case token.SUB:
				return l.Sub(l, r), ""
			case token.MUL:
				return l.Mul(l, r), ""
			}
			if r.Sign() == 0 {
				return nil, "its value divides by zero"
			}
			return l.Quo(l, r), ""
		}
	case *ast.Ident:
		if v, ok := scope.Lookup(x.Name).(*types.Var); ok && v.Pkg != nil {
			return c.letConst(v, depth)
		}
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			if pn, ok := scope.Lookup(id.Name).(*types.PkgName); ok {
				if v, ok := pn.Pkg.Scope.LookupLocal(x.Sel).(*types.Var); ok {
					return c.letConst(v, depth)
				}
			}
		}
	}
	return nil, "its value is not a constant number"
}

// ratString spells a factor: an integer or a decimal when it has one,
// and the nearest double otherwise.
func ratString(r *big.Rat) string {
	if r.IsInt() {
		return r.Num().String()
	}
	for prec := 1; prec <= 30; prec++ {
		s := r.FloatString(prec)
		if back, ok := new(big.Rat).SetString(s); ok && back.Cmp(r) == 0 {
			return s
		}
	}
	f, _ := r.Float64()
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// lookupUnit finds the unit a name stands for, resolving an alias of
// this package that is named before its own declaration.
func (c *Checker) lookupUnit(x *ast.UnitName, scope *types.Scope) *types.UnitSym {
	var obj types.Object
	switch len(x.Path) {
	case 1:
		obj = scope.Lookup(x.Path[0])
		if obj == nil {
			c.chapterf(chapterUnits, x.At, "undefined unit %s; a unit is declared at package level, unit %s", x.Path[0], x.Path[0])
			return nil
		}
	default:
		pn, ok := scope.Lookup(x.Path[0]).(*types.PkgName)
		if !ok {
			c.chapterf(chapterUnits, x.At, "%s is not a package; a unit of another package is written pkg.unit", x.Path[0])
			return nil
		}
		obj = pn.Pkg.Scope.LookupLocal(x.Path[1])
		if obj == nil || !isExported(obj) {
			c.chapterf(chapterUnits, x.At, "package %s has no exported unit %s", x.Path[0], x.Path[1])
			return nil
		}
	}
	u, ok := obj.(*types.UnitSym)
	if !ok {
		c.chapterf(chapterUnits, x.At, "%s is not a unit: it is the %s %s; a unit is declared with unit %s", x.Path[len(x.Path)-1], kindOf(obj), c.declaredAt(obj), x.Path[len(x.Path)-1])
		return nil
	}
	if u.Vec == nil {
		// Declared in this package, below the use: resolve it now.
		for _, p := range c.pkgs {
			if p.Package == u.Pkg {
				c.resolveUnit(p, u)
			}
		}
		if u.Vec == nil {
			u.Base = true
			u.Vec = types.UnitVec{{Base: u, Exp: 1}}
		}
	}
	return u
}

// unitType is the type f64[m/s]: the number base with the unit t.Unit
// names, resolved in scope.
func (c *Checker) unitType(t *ast.NamedType, scope *types.Scope) types.Type {
	obj, _ := typeNamed(scope, t.Path[0])
	tn, _ := obj.(*types.TypeName)
	var b *types.Basic
	if tn != nil {
		b, _ = tn.Type.(*types.Basic)
	}
	if b == nil || !b.IsNumeric() {
		c.chapterf(chapterUnits, t.At, "a unit goes on a built-in number, float[m] or i64[eur_cent], and %s is not one", t.Path[0])
		return types.Typ[types.Invalid]
	}
	v, ok := c.unitVecOf(t.Unit, scope)
	if !ok {
		return types.Typ[types.Invalid]
	}
	return types.WithUnit(b, v)
}

// unitValue is a unit's name as a value: the untyped constant one of
// that unit, so that x * m attaches m to x and 9.81 * m / s**2 is a
// constant with a unit, which takes f32 or f64 from its context.
func (c *Checker) unitValue(u *types.UnitSym, pos token.Pos) *operand {
	if u.Vec == nil {
		for _, p := range c.pkgs {
			if p.Package == u.Pkg {
				c.resolveUnit(p, u)
			}
		}
	}
	return &operand{mode: value, typ: types.WithUnit(types.Typ[types.UntypedInt], u.Vec), pos: pos, untyped: true}
}

// isPureUnit reports whether e is made of unit names, * and /, and
// nothing else: its value is one, and a product with it attaches a
// unit without a multiplication (Info.Erased).
func (c *Checker) isPureUnit(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return c.isPureUnit(x.X)
	case *ast.Ident:
		_, ok := c.info.Uses[x].(*types.UnitSym)
		return ok
	case *ast.SelectorExpr:
		if s := c.info.Selections[x]; s != nil {
			_, ok := s.Obj.(*types.UnitSym)
			return ok
		}
	case *ast.BinaryExpr:
		return (x.Op == token.MUL || x.Op == token.QUO) && c.isPureUnit(x.X) && c.isPureUnit(x.Y)
	}
	return false
}

// unitBinary checks x * y and x / y when either operand carries a unit:
// the numbers must be of one type, a constant taking the other's with
// no unit, and the result has the product or the quotient of the
// units, which is a plain number when they cancel. It returns false
// when no unit is involved.
func (c *Checker) unitBinary(e *ast.BinaryExpr, x, y *operand) (*operand, bool) {
	ux, uy := types.UnitOf(x.typ), types.UnitOf(y.typ)
	if len(ux) == 0 && len(uy) == 0 {
		return nil, false
	}
	xb, _ := types.Underlying(x.typ).(*types.Basic)
	yb, _ := types.Underlying(y.typ).(*types.Basic)
	if xb == nil || yb == nil || !xb.IsNumeric() || !yb.IsNumeric() {
		return nil, false
	}
	var base *types.Basic
	switch {
	case xb.IsUntyped() && yb.IsUntyped():
		base = types.Typ[types.UntypedInt]
		if xb.Kind == types.UntypedFloat || yb.Kind == types.UntypedFloat {
			base = types.Typ[types.UntypedFloat]
		}
	case xb.IsUntyped():
		base = types.Typ[yb.Kind]
		if !types.Representable(types.WithUnit(xb, nil), base) {
			c.chapterf(chapterUnits, x.pos, "%s constant cannot be used as %s", types.WithUnit(xb, nil), base)
			return c.invalidOp(e.At), true
		}
		c.recordType(x, types.WithUnit(base, ux))
	case yb.IsUntyped():
		base = types.Typ[xb.Kind]
		if !types.Representable(types.WithUnit(yb, nil), base) {
			c.chapterf(chapterUnits, y.pos, "%s constant cannot be used as %s", types.WithUnit(yb, nil), base)
			return c.invalidOp(e.At), true
		}
		c.recordType(y, types.WithUnit(base, uy))
	default:
		if xb.Kind != yb.Kind {
			c.chapterf(chapterUnits, e.At, "mismatched types %s and %s; there are no implicit conversions, convert one side explicitly", x.typ, y.typ)
			return c.invalidOp(e.At), true
		}
		base = types.Typ[xb.Kind]
	}
	var u types.UnitVec
	if e.Op == token.MUL {
		u = ux.Mul(uy)
	} else {
		u = ux.Div(uy)
	}
	// x * m and x / s attach or strip a unit: the factor is one, and
	// nothing is multiplied at run time.
	if c.isPureUnit(e.Y) {
		c.info.Erased[e] = e.X
	} else if e.Op == token.MUL && c.isPureUnit(e.X) {
		c.info.Erased[e] = e.Y
	}
	return &operand{mode: value, typ: types.WithUnit(base, u), pos: e.At, untyped: base.IsUntyped()}, true
}

// unitMismatch is the message for two numbers whose units differ where
// one unit is needed on both sides: it names the difference, which is
// what a missing factor looks like.
func (c *Checker) unitMismatch(op token.Kind, x, y types.Type) string {
	ux, uy := types.UnitOf(x), types.UnitOf(y)
	diff := ux.Div(uy)
	verb := "cannot apply " + op.String() + " to"
	switch op {
	case token.ADD:
		verb = "cannot add"
	case token.SUB:
		verb = "cannot subtract"
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		verb = "cannot compare"
	}
	if hint := scaleHint(x, y); hint != "" {
		return fmt.Sprintf("%s %s and %s: %s", verb, x, y, hint)
	}
	return fmt.Sprintf("%s %s and %s: the units differ by %s; %s needs one unit on both sides", verb, x, y, diff, op)
}

// foldUnit is the value of a unit's name under constant folding: one.
func (c *Checker) foldUnit(e ast.Expr, float bool) (constVal, foldState, bool) {
	var obj types.Object
	switch x := e.(type) {
	case *ast.Ident:
		obj = c.info.Uses[x]
	case *ast.SelectorExpr:
		if s := c.info.Selections[x]; s != nil {
			obj = s.Obj
		}
	}
	if _, ok := obj.(*types.UnitSym); !ok {
		return constVal{}, notConst, false
	}
	v, st := c.result(big.NewInt(1), float, e.Pos())
	return v, st, true
}

// scaleHint is what a refusal between two units of one dimension at
// two scales says, f64[m] against f64[km]: how they relate, 1 km is
// 1000 m, and the rescale that converts. It is "" when the units are
// two dimensions.
func scaleHint(x, y types.Type) string {
	ux, uy := types.UnitOf(x), types.UnitOf(y)
	fx, vx := ux.Expand()
	fy, vy := uy.Expand()
	if !vx.Equal(vy) || fx.Cmp(fy) == 0 {
		return ""
	}
	b, _ := types.Underlying(x).(*types.Basic)
	if b == nil || b.IsUntyped() {
		if yb, ok := types.Underlying(y).(*types.Basic); ok && !yb.IsUntyped() {
			b = yb
		}
	}
	if b == nil || b.IsUntyped() {
		b = types.Typ[types.Float]
	}
	ratio := new(big.Rat).Quo(fy, fx)
	rel := fmt.Sprintf("1 %s is %s", uy, ratString(ratio))
	if len(ux) > 0 {
		rel += fmt.Sprintf(" %s", ux)
	}
	return fmt.Sprintf("%s; rescale one side, %s.rescale(x)", rel, types.WithUnit(types.Typ[b.Kind], ux))
}

// unitOnlyHint is the edit for a number used where the same number is
// wanted with no unit, or with one where it has none: the cast that
// strips or attaches it. A C function's parameter has no unit unless its
// binding gives one (docs/units.md), and this is how a value with a unit
// is passed to it.
//
// A scaled unit is not stripped blindly: an f64[deg] cast to f64 is a
// number of degrees, which math.sin would read as radians. For one the
// hint names the conversion to the unit it is a scale of first, and the
// cast second, as what keeps the number in the scale it has.
func unitOnlyHint(op *operand, want types.Type) string {
	ob, ok1 := op.typ.(*types.Basic)
	wb, ok2 := want.(*types.Basic)
	if !ok1 || !ok2 || ob.IsUntyped() || ob.Kind != wb.Kind || (len(ob.Unit) == 0) == (len(wb.Unit) == 0) {
		return ""
	}
	x := "x"
	switch op.expr.(type) {
	case *ast.Ident, *ast.SelectorExpr:
		// A name, which the edit can repeat.
		x = exprString(op.expr)
	}
	if len(wb.Unit) == 0 {
		if sh := scaledStripHint(x, ob, wb); sh != "" {
			return sh
		}
		return fmt.Sprintf("strip the unit with %s as %s", x, wb)
	}
	return fmt.Sprintf("attach the unit with %s as %s", x, wb)
}

// scaledStripHint is unitOnlyHint's edit for x, a number of type ob
// whose unit is a scale of another, deg of rad or km of m, where the
// plain number wb is wanted. It is "" when the unit is not scaled, and
// when rescale would refuse the conversion: on an integer whose factor
// is not one, since the division would drop the remainder.
func scaledStripHint(x string, ob, wb *types.Basic) string {
	f, base := ob.Unit.Expand()
	if f.Cmp(big.NewRat(1, 1)) == 0 || (!ob.IsFloat() && !f.IsInt()) {
		return ""
	}
	to := types.WithUnit(types.Typ[ob.Kind], base)
	conv := fmt.Sprintf("%s.rescale(%s)", to, x)
	one := ratString(f)
	if len(base) > 0 {
		conv += fmt.Sprintf(" as %s", wb)
		one += fmt.Sprintf(" %s", base)
	}
	return fmt.Sprintf("%s is in %s, and 1 %s is %s: convert it with %s, or keep the number of %s with %s as %s", x, ob.Unit, ob.Unit, one, conv, ob.Unit, x, wb)
}

// unitName checks units.name(x), the unit of x as a constant string
// (docs/units.md): it is resolved here, where the unit is known, and
// compiled as that string (Info.Erased); x is not evaluated.
func (c *Checker) unitName(e *ast.CallExpr) *operand {
	if len(e.Args) != 1 || e.Args[0].Name != "" {
		c.chapterf(chapterUnits, e.At, "units.name takes one number with a unit, units.name(x)")
		for _, a := range e.Args {
			c.expr(a.Value, nil)
		}
		return c.invalidOp(e.At)
	}
	x := c.expr(e.Args[0].Value, nil)
	if x.mode == invalid {
		return c.invalidOp(e.At)
	}
	u := types.UnitOf(x.typ)
	switch {
	case x.mode != value || !isNumber(x.typ):
		c.chapterf(chapterUnits, x.pos, "units.name of %s: it is not a number; units.name takes a number with a unit, a float[m]", c.describe(x))
		return c.invalidOp(e.At)
	case len(u) == 0:
		c.chapterf(chapterUnits, x.pos, "units.name of %s: it has no unit; units.name takes a number with one, a float[m]", c.describe(x))
		return c.invalidOp(e.At)
	case u.HasParam():
		c.chapterf(chapterUnits, x.pos, "units.name of %s is resolved at the call, and a function generic in units has one instance for every unit; take the name as a parameter, or ask for it where the unit is known", x.typ)
		return c.invalidOp(e.At)
	}
	lit := &ast.BasicLit{At: e.At, Kind: token.STRING, Lit: u.String()}
	op := c.expr(lit, types.Typ[types.String])
	if op.mode == invalid {
		return op
	}
	c.info.Erased[e] = lit
	return &operand{mode: value, typ: types.Typ[types.String], pos: e.At}
}

// isNumber reports whether t is a number, typed or a constant, with or
// without a unit: what units.name may be asked of.
func isNumber(t types.Type) bool {
	b, ok := types.Underlying(t).(*types.Basic)
	return ok && (b.IsNumeric() || b.Kind == types.UntypedFloat)
}

// rescale checks T.rescale(x), a change of scale (docs/units.md): x's
// unit and T's are one dimension once every scaled unit is replaced by
// its definition, and the value is multiplied by the ratio of their
// factors, computed here exactly and rounded once to T. On an integer
// the factor is an integer and the multiplication traps on overflow;
// the way back, which would drop a remainder, is refused. The call is
// compiled as that multiplication (Info.Erased), or as x when the
// factor is one.
func (c *Checker) rescale(callee *operand, e *ast.CallExpr) *operand {
	t := callee.typ
	tb, _ := types.Underlying(t).(*types.Basic)
	if tb == nil || !tb.IsNumeric() {
		c.chapterf(chapterUnits, e.At, "rescale is named on a number with its unit, float[m].rescale(x), and %s is not one", t)
		return c.invalidOp(e.At)
	}
	if len(e.Args) != 1 || e.Args[0].Name != "" {
		c.chapterf(chapterUnits, e.At, "%s.rescale takes exactly one argument, the number to rescale", t)
		return c.invalidOp(e.At)
	}
	arg := e.Args[0].Value
	x := c.valueExpr(arg, nil, "rescale")
	if x.mode == invalid {
		return x
	}
	xb, _ := types.Underlying(x.typ).(*types.Basic)
	if xb == nil || !xb.IsNumeric() {
		c.chapterf(chapterUnits, x.pos, "%s.rescale takes a number, not %s", t, x.typ)
		return c.invalidOp(e.At)
	}
	if xb.IsUntyped() {
		// A constant takes T's number with its own unit:
		// i64[eur_cent].rescale(5 * EUR) rescales an i64[EUR].
		c.recordType(x, types.WithUnit(types.Typ[tb.Kind], xb.Unit))
		xb = types.Underlying(x.typ).(*types.Basic)
	}
	if xb.Kind != tb.Kind {
		c.chapterf(chapterUnits, x.pos, "%s.rescale rescales an %s, and this is %s; rescale changes a unit's scale, not the number, so convert first, x as %s", t, types.Typ[tb.Kind], x.typ, types.WithUnit(types.Typ[tb.Kind], xb.Unit))
		return c.invalidOp(e.At)
	}
	ux, ut := xb.Unit, tb.Unit
	fx, vx := ux.Expand()
	ft, vt := ut.Expand()
	if !vx.Equal(vt) {
		c.chapterf(chapterUnits, x.pos, "cannot rescale %s to %s: they are two dimensions, which differ by %s; rescale changes the scale of one dimension, km to m", x.typ, t, vx.Div(vt))
		return c.invalidOp(e.At)
	}
	ratio := new(big.Rat).Quo(fx, ft)
	base := types.Typ[tb.Kind]
	if ratio.Cmp(big.NewRat(1, 1)) == 0 {
		c.info.Erased[e] = arg
	} else {
		lit := &ast.BasicLit{At: e.At, Kind: token.INT, Lit: ratString(ratio)}
		var f Folded
		if tb.IsFloat() {
			lit.Kind = token.FLOAT
			var v float64
			if tb.IsHalf() {
				v = types.RoundHalf(tb.Kind, ratio)
			} else if tb.Kind == types.F32 {
				v32, _ := ratio.Float32()
				v = float64(v32)
			} else {
				v, _ = ratio.Float64()
			}
			f = Folded{Float: v, IsFloat: true}
		} else {
			if !ratio.IsInt() {
				c.chapterf(chapterUnits, x.pos, "cannot rescale %s to %s on an integer: 1 %s is %s %s, and the division would drop the remainder; rescale to the smaller unit only, or divide explicitly, (x as %s) / %s", x.typ, t, ux, ratString(ratio), ut, base, ratString(new(big.Rat).Inv(ratio)))
				return c.invalidOp(e.At)
			}
			lo, hi := intRange(tb)
			if ratio.Num().Cmp(lo) < 0 || ratio.Num().Cmp(hi) > 0 {
				c.chapterf(chapterUnits, x.pos, "cannot rescale %s to %s: the factor %s does not fit in %s", x.typ, t, ratio.Num(), base)
				return c.invalidOp(e.At)
			}
			f = Folded{Int: new(big.Int).Set(ratio.Num())}
		}
		c.info.Types[lit] = base
		c.info.Consts[lit] = &f
		mul := &ast.BinaryExpr{At: e.At, Op: token.MUL, X: arg, Y: lit}
		c.info.Types[mul] = types.WithUnit(base, ut)
		c.info.Erased[e] = mul
	}
	c.info.Calls[e] = &CallInfo{Kind: CallConversion, ConvType: t, Args: []ast.Expr{arg}, Conv: "rescale"}
	return &operand{mode: value, typ: t, pos: e.At}
}

// isUnitBound reports whether a type parameter is a unit parameter,
// [U: unit]: its one bound is the word unit, where no type of that name
// is in scope.
func isUnitBound(d *ast.TypeParam, scope *types.Scope) bool {
	if len(d.Bounds) != 1 {
		return false
	}
	nt, ok := d.Bounds[0].(*ast.NamedType)
	if !ok || len(nt.Path) != 1 || nt.Path[0] != "unit" || len(nt.Args) > 0 || nt.Unit != nil {
		return false
	}
	obj, _ := typeNamed(scope, "unit")
	return obj == nil
}

// isUnitArg reports whether a type argument is a unit: one a call
// gives, or a unit parameter of the body passed on.
func isUnitArg(t types.Type) bool {
	switch x := t.(type) {
	case *types.UnitArg:
		return true
	case *types.TypeParam:
		return x.Unit != nil
	}
	return false
}

// unitTypeArg reads the argument of the unit parameter tp of a type
// written as a type, Vec3[m] or Vec3[m/s]. It is nil when the argument
// is refused.
func (c *Checker) unitTypeArg(owner string, tp *types.TypeParam, a ast.Type, scope *types.Scope) types.Type {
	var ue ast.UnitExpr
	switch x := a.(type) {
	case *ast.UnitArgType:
		ue = x.Unit
	case *ast.ConstType:
		if x.Lit == "1" {
			ue = &ast.UnitOne{At: x.At}
		}
	case *ast.NamedType:
		if len(x.Args) == 0 && x.Unit == nil {
			if obj, _ := typeNamed(scope, x.Path[0]); len(x.Path) == 1 && obj != nil && scope.Lookup(x.Path[0]) == obj {
				c.chapterf(chapterUnits, x.At, "%s is a unit parameter, and %s is a type; pass a unit, %s[m] or %s[m/s]", tp.Name, x.Path[0], owner, owner)
				return nil
			}
			ue = &ast.UnitName{At: x.At, Path: x.Path}
		}
	}
	if ue == nil {
		c.chapterf(chapterUnits, a.Pos(), "%s is a unit parameter, and this is not a unit; pass one, %s[m] or %s[m/s]", tp.Name, owner, owner)
		return nil
	}
	v, ok := c.unitVecOf(ue, scope)
	if !ok {
		return nil
	}
	return &types.UnitArg{Vec: v}
}

// unitArg reads the explicit argument of the unit parameter tp,
// mean[m](xs) or mean[si.m / si.s](xs), which the parser hands over as
// an expression: names of units, * and /, parentheses and 1. It is nil
// when the argument is refused.
func (c *Checker) unitArg(tp *types.TypeParam, e ast.Expr) types.Type {
	if id, ok := e.(*ast.Ident); ok {
		if obj, _ := typeNamed(c.fn.scope, id.Name); obj != nil && c.fn.scope.Lookup(id.Name) == obj {
			c.chapterf(chapterUnits, id.At, "%s is a unit parameter, and %s is a type; pass a unit, f[m] or f[m / s]", tp.Name, id.Name)
			return nil
		}
	}
	if v, ok := c.unitArgVec(e); ok {
		return &types.UnitArg{Vec: v}
	}
	return nil
}

func (c *Checker) unitArgVec(e ast.Expr) (types.UnitVec, bool) {
	scope := c.fn.scope
	name := func(at token.Pos, path []string) (types.UnitVec, bool) {
		u := c.lookupUnit(&ast.UnitName{At: at, Path: path}, scope)
		if u == nil {
			return nil, false
		}
		return u.Vec, true
	}
	switch x := e.(type) {
	case *ast.Ident:
		return name(x.At, []string{x.Name})
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			return name(x.At, []string{id.Name, x.Sel})
		}
	case *ast.TypeExpr:
		if nt, ok := x.T.(*ast.NamedType); ok && len(nt.Args) == 0 && nt.Unit == nil {
			return name(nt.At, nt.Path)
		}
	case *ast.ParenExpr:
		return c.unitArgVec(x.X)
	case *ast.BasicLit:
		if x.Kind == token.INT && x.Lit == "1" {
			return types.UnitVec{}, true
		}
	case *ast.BinaryExpr:
		if x.Op == token.MUL || x.Op == token.QUO {
			l, ok := c.unitArgVec(x.X)
			if !ok {
				return nil, false
			}
			r, ok := c.unitArgVec(x.Y)
			if !ok {
				return nil, false
			}
			if x.Op == token.MUL {
				return l.Mul(r), true
			}
			return l.Div(r), true
		}
	}
	c.chapterf(chapterUnits, e.Pos(), "a unit argument is a unit, m or si.m, or units joined with * and /, m / s")
	return nil, false
}

// mentionsUnitParam reports whether t has the unit parameter tp in it.
func mentionsUnitParam(t types.Type, tp *types.TypeParam) bool {
	found := false
	var walk func(types.Type)
	walk = func(t types.Type) {
		switch x := t.(type) {
		case *types.Basic:
			for _, term := range x.Unit {
				if term.Base.Param == tp {
					found = true
				}
			}
		case *types.UnitArg:
			for _, term := range x.Vec {
				if term.Base.Param == tp {
					found = true
				}
			}
		case *types.Slice:
			walk(x.Elem)
		case *types.Array:
			walk(x.Elem)
		case *types.Ref:
			walk(x.Elem)
		case *types.Ptr:
			walk(x.Elem)
		case *types.Chan:
			walk(x.Elem)
		case *types.Tuple:
			for _, e := range x.Elems {
				walk(e)
			}
		case *types.Named:
			for _, a := range x.Args {
				walk(a)
			}
		case *types.Signature:
			for _, p := range x.Params {
				walk(p.Type)
			}
			if x.Result != nil {
				walk(x.Result)
			}
		}
	}
	walk(t)
	return found
}

// unitArgHint is what a refused argument of a function generic in units
// says when no unit makes it fit: sqrt of f64[m**3], whose exponent of m
// is odd. It is "" when the refusal is of another kind.
func unitArgHint(name string, pt, at types.Type, binds map[*types.TypeParam]types.Type) string {
	pb, _ := pt.(*types.Basic)
	ab, _ := at.(*types.Basic)
	if pb == nil || ab == nil || !pb.Unit.HasParam() || ab.Kind != pb.Kind {
		return ""
	}
	trial := map[*types.TypeParam]types.Type{}
	for k, v := range binds {
		trial[k] = v
	}
	odd, k, ok := types.MatchUnit(pb.Unit, ab.Unit, trial)
	if ok || odd == nil {
		return ""
	}
	how := "odd"
	if k != 2 && k != -2 {
		how = fmt.Sprintf("not a multiple of %d", k)
	}
	return fmt.Sprintf("%s of %s has no unit that fits %s: the exponent of %s is %s; pass a quantity whose exponents are, or strip the unit with x as %s", name, at, pt, odd.Name(), how, types.WithUnit(ab, nil))
}

// bindUnitsOnly binds the unit parameters of pt from an argument that
// is another number than pt's, an f16 for sqrt's f64[U**2], so that the
// call is refused for its number and not for its unit.
func bindUnitsOnly(pt, at types.Type, binds map[*types.TypeParam]types.Type) bool {
	pb, _ := pt.(*types.Basic)
	ab, _ := at.(*types.Basic)
	if pb == nil || ab == nil || ab.IsUntyped() || ab.Kind == pb.Kind || !pb.Unit.HasParam() || !ab.IsNumeric() {
		return false
	}
	_, _, ok := types.MatchUnit(pb.Unit, ab.Unit, binds)
	return ok
}
