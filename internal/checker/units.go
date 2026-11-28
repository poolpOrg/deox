package checker

import (
	"fmt"
	"math/big"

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
		c.errorf(d.At, "unit %s is defined in terms of itself; a unit is declared on its own, unit %s, or over other units", d.Name, d.Name)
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
	v, ok := c.unitVecOf(d.Expr, p.Scope)
	c.file = saved
	if !ok {
		u.Base = true
		u.Vec = types.UnitVec{{Base: u, Exp: 1}}
		return
	}
	// An alias of 1, unit rad = 1, is no unit at all: its vector is
	// empty and not nil, which marks it resolved.
	u.Vec = append(types.UnitVec{}, v...)
}

// unitVecOf resolves a unit expression, in a scope, to its vector.
func (c *Checker) unitVecOf(e ast.UnitExpr, scope *types.Scope) (types.UnitVec, bool) {
	switch x := e.(type) {
	case *ast.UnitOne:
		return types.UnitVec{}, true
	case *ast.UnitParen:
		return c.unitVecOf(x.X, scope)
	case *ast.UnitOp:
		l, ok := c.unitVecOf(x.X, scope)
		if !ok {
			return nil, false
		}
		r, ok := c.unitVecOf(x.Y, scope)
		if !ok {
			return nil, false
		}
		if x.Op == token.MUL {
			return l.Mul(r), true
		}
		return l.Div(r), true
	case *ast.UnitPow:
		v, ok := c.unitVecOf(x.X, scope)
		if !ok {
			return nil, false
		}
		return v.Pow(x.N), true
	case *ast.UnitName:
		u := c.lookupUnit(x, scope)
		if u == nil {
			return nil, false
		}
		return u.Vec, true
	}
	c.errorf(e.Pos(), "not a unit expression")
	return nil, false
}

// lookupUnit finds the unit a name stands for, resolving an alias of
// this package that is named before its own declaration.
func (c *Checker) lookupUnit(x *ast.UnitName, scope *types.Scope) *types.UnitSym {
	var obj types.Object
	switch len(x.Path) {
	case 1:
		obj = scope.Lookup(x.Path[0])
		if obj == nil {
			c.errorf(x.At, "undefined unit %s; a unit is declared at package level, unit %s", x.Path[0], x.Path[0])
			return nil
		}
	default:
		pn, ok := scope.Lookup(x.Path[0]).(*types.PkgName)
		if !ok {
			c.errorf(x.At, "%s is not a package; a unit of another package is written pkg.unit", x.Path[0])
			return nil
		}
		obj = pn.Pkg.Scope.LookupLocal(x.Path[1])
		if obj == nil || !isExported(obj) {
			c.errorf(x.At, "package %s has no exported unit %s", x.Path[0], x.Path[1])
			return nil
		}
	}
	u, ok := obj.(*types.UnitSym)
	if !ok {
		c.errorf(x.At, "%s is not a unit: it is the %s %s; a unit is declared with unit %s", x.Path[len(x.Path)-1], kindOf(obj), c.declaredAt(obj), x.Path[len(x.Path)-1])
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
		c.errorf(t.At, "a unit goes on a built-in number, f64[m] or i64[eur_cent], and %s is not one", t.Path[0])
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
			c.errorf(x.pos, "%s constant cannot be used as %s", types.WithUnit(xb, nil), base)
			return c.invalidOp(e.At), true
		}
		c.recordType(x, types.WithUnit(base, ux))
	case yb.IsUntyped():
		base = types.Typ[xb.Kind]
		if !types.Representable(types.WithUnit(yb, nil), base) {
			c.errorf(y.pos, "%s constant cannot be used as %s", types.WithUnit(yb, nil), base)
			return c.invalidOp(e.At), true
		}
		c.recordType(y, types.WithUnit(base, uy))
	default:
		if xb.Kind != yb.Kind {
			c.errorf(e.At, "mismatched types %s and %s; there are no implicit conversions, convert one side explicitly", x.typ, y.typ)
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
