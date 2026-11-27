package checker

import (
	"strings"

	"github.com/poolpOrg/deoxlang/internal/ast"
	"github.com/poolpOrg/deoxlang/internal/token"
	"github.com/poolpOrg/deoxlang/internal/types"
)

// Compile-time reflection, step 1 (docs/reflection.md): the bound
// fields[B], and `for f in fields[T]`, whose body is checked once with
// the field's type a type parameter that B bounds, and unrolled for each
// field by code generation.

// FieldOp is a use of a field handle: f.name, f.index or f.get(v).
type FieldOp struct {
	Op     string     // "name", "index" or "get"
	Handle *types.Var // f
	Arg    ast.Expr   // v, for get
}

// fieldsBound reads a bound written fields[B + ...], when no type of
// that name is in scope.
func (c *Checker) fieldsBound(b ast.Type, scope *types.Scope) (*types.FieldsBound, bool) {
	nt, ok := b.(*ast.NamedType)
	if !ok || len(nt.Path) != 1 || nt.Path[0] != "fields" {
		return nil, false
	}
	if obj, _ := typeNamed(scope, "fields"); obj != nil {
		return nil, false
	}
	fb := &types.FieldsBound{Pkg: c.pkgOfScope(scope)}
	if len(nt.Args) == 0 {
		c.errorf(nt.At, "fields[...] names what every field must satisfy: fields[formattable], fields[equatable + Encode]")
		return fb, true
	}
	for _, a := range nt.Args {
		bt := c.typeOf(a, scope)
		if n, ok := bt.(*types.Named); !ok || !isInterface(n) {
			if bt != types.Typ[types.Invalid] {
				c.errorf(a.Pos(), "fields[...] takes interfaces and markers, and %s is neither", bt)
			}
			continue
		}
		fb.Bounds = append(fb.Bounds, bt)
	}
	return fb, true
}

func isInterface(n *types.Named) bool {
	_, ok := n.Underlying().(*types.Interface)
	return ok
}

// checkFieldsArg checks a type argument against a fields[...] bound:
// a struct whose fields each satisfy it, or a type parameter whose own
// bound says as much. A failure names the field.
func (c *Checker) checkFieldsArg(tp *types.TypeParam, fb *types.FieldsBound, arg types.Type, pos token.Pos) {
	if atp, ok := arg.(*types.TypeParam); ok {
		have := atp.FieldsBound()
		var missing []string
		for _, want := range fb.Bounds {
			found := false
			if have != nil {
				for _, h := range have.Bounds {
					if hn, ok := h.(*types.Named); ok && hn.Origin() == want.(*types.Named).Origin() {
						found = true
					}
				}
			}
			if !found {
				missing = append(missing, want.String())
			}
		}
		if len(missing) > 0 {
			c.errorf(pos, "%s may be any type here, and this needs each of its fields to be %s; bound it: [%s: %s]", atp.Name, strings.Join(missing, " and "), atp.Name, fb)
		}
		return
	}
	fields, ok := types.VisibleFields(arg, fb.Pkg)
	if !ok {
		c.errorf(pos, "%s is not a struct, and %s asks %s to be one", arg, fb, tp.Name)
		return
	}
	for _, f := range fields {
		for _, b := range fb.Bounds {
			if missing, ok := c.implements(f.Type, b.(*types.Named)); !ok {
				c.errorf(pos, "%s does not satisfy %s, which %s asks of it: its field %s is %s, and %s", arg, fb, tp.Name, f.Name, f.Type, missing)
			}
		}
	}
}

// fieldsLoop reports whether a for loop is `for f in fields[T]`.
func (c *Checker) fieldsLoop(s *ast.ForStmt) (*ast.IndexExpr, bool) {
	ix, ok := s.Iter.(*ast.IndexExpr)
	if !ok {
		return nil, false
	}
	id, ok := ix.X.(*ast.Ident)
	if !ok || id.Name != "fields" || c.fn.scope.Lookup("fields") != nil {
		return nil, false
	}
	return ix, true
}

// fieldsFor checks `for f in fields[T]`: f is a handle on a field of
// T whose type is a type parameter of its own, bounded as T's
// fields[...] bound says, and the body is checked once with it.
func (c *Checker) fieldsFor(s *ast.ForStmt, ix *ast.IndexExpr) {
	var handle *types.FieldHandle
	if len(ix.Index) != 1 {
		c.errorf(ix.At, "fields[...] takes one type: for f in fields[T]")
	} else if t := c.typeArg(ix.Index[0]); t != types.Typ[types.Invalid] {
		tp, ok := t.(*types.TypeParam)
		switch {
		case !ok:
			c.errorf(ix.Index[0].Pos(), "for f in fields[T] walks the fields of a type parameter, and %s is not one; write the fields of a type you know by hand", t)
		case tp.FieldsBound() == nil:
			c.errorf(ix.Index[0].Pos(), "%s has no fields[...] bound, which says what its fields can do; bound it: [%s: fields[formattable]]", tp.Name, tp.Name)
		default:
			name := "field"
			if bp, ok := s.Pattern.(*ast.BindPat); ok {
				name = bp.Name
			}
			elem := &types.TypeParam{Name: name + ".type", Index: -1, Bounds: tp.FieldsBound().Bounds}
			handle = &types.FieldHandle{Of: tp, Elem: elem}
		}
	}
	loop := c.enterLoop(s.Label)
	c.pushScope()
	bp, isBind := s.Pattern.(*ast.BindPat)
	switch {
	case handle == nil:
		c.declarePatternInvalid(s.Pattern)
	case !isBind:
		c.errorf(s.Pattern.Pos(), "for ... in fields[T] binds one name, the field: for f in fields[T]")
		c.declarePatternInvalid(s.Pattern)
	default:
		c.info.Iters[s] = &IterInfo{Kind: IterFields, Elem: handle}
		c.pattern(bp, handle, false, nil)
	}
	c.block(s.Body, c.fn.scope)
	c.popScope()
	c.exitLoop(loop, true)
}

// fieldHandle returns the handle variable e names, when it is one.
func (c *Checker) fieldHandle(e ast.Expr) (*types.Var, *types.FieldHandle) {
	id, ok := e.(*ast.Ident)
	if !ok {
		return nil, nil
	}
	v, ok := c.fn.scope.Lookup(id.Name).(*types.Var)
	if !ok {
		return nil, nil
	}
	h, ok := v.Type.(*types.FieldHandle)
	if !ok {
		return nil, nil
	}
	c.info.Uses[id] = v
	return v, h
}

// fieldSelector checks f.name and f.index; ok is false when e is not
// a selection on a field handle.
func (c *Checker) fieldSelector(e *ast.SelectorExpr) (*operand, bool) {
	v, h := c.fieldHandle(e.X)
	if v == nil {
		return nil, false
	}
	if !c.handleHere(v, e.At) {
		return c.invalidOp(e.At), true
	}
	switch e.Sel {
	case "name":
		c.info.FieldOps[e] = &FieldOp{Op: "name", Handle: v}
		return &operand{mode: value, typ: types.Typ[types.String], pos: e.At}, true
	case "index":
		c.info.FieldOps[e] = &FieldOp{Op: "index", Handle: v}
		return &operand{mode: value, typ: types.Typ[types.Size], pos: e.At}, true
	case "get":
		c.errorf(e.At, "%s.get is called: %s.get(v) is the field of v, a %s", v.Name(), v.Name(), h.Of.Name)
	default:
		c.errorf(e.At, "a field handle has name, index and get(v), not %s", e.Sel)
	}
	return c.invalidOp(e.At), true
}

// fieldGet checks f.get(v): a borrow of the field of v that the round
// is about, derived from v, of the field's type.
func (c *Checker) fieldGet(e *ast.CallExpr) (*operand, bool) {
	sel, ok := e.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel != "get" {
		return nil, false
	}
	v, h := c.fieldHandle(sel.X)
	if v == nil {
		return nil, false
	}
	if !c.handleHere(v, e.At) {
		return c.invalidOp(e.At), true
	}
	if len(e.Args) != 1 || e.Args[0].Name != "" {
		c.errorf(e.At, "%s.get takes the value whose field it is: %s.get(v)", v.Name(), v.Name())
		return c.invalidOp(e.At), true
	}
	x := c.valueExpr(e.Args[0].Value, nil, "argument")
	if x.mode == invalid {
		return x, true
	}
	if !types.Identical(x.typ, h.Of) {
		c.errorf(x.pos, "%s is a field of %s, and this is %s", v.Name(), h.Of.Name, x.typ)
		return c.invalidOp(e.At), true
	}
	c.info.FieldOps[e] = &FieldOp{Op: "get", Handle: v, Arg: e.Args[0].Value}
	// The field, as a selection of it would be: a borrow of v's place,
	// one step down, whichever field the round is about.
	out := *x
	out.typ = h.Elem
	out.pos = e.At
	out.expr = nil
	out.borrowed = !types.IsTrivial(h.Elem) || x.borrowed
	out.field = x.v != nil
	out.mutable = false
	out.mutRef = false
	if x.v != nil && !x.closed {
		out.path = append(append([]string{}, x.path...), "<"+v.Name()+">")
	}
	return &out, true
}

// handleHere refuses a field handle used from a closure: the closure is
// compiled once, and the handle names a different field each round.
func (c *Checker) handleHere(v *types.Var, pos token.Pos) bool {
	if v.Depth < c.fn.depth {
		c.errorf(pos, "%s names a different field in each round, and a closure is made once; bind what it needs to a name before the closure: let name = %s.name", v.Name(), v.Name())
		return false
	}
	return true
}

// pkgOfScope returns the package whose scope encloses scope.
func (c *Checker) pkgOfScope(scope *types.Scope) *types.Package {
	for s := scope; s != nil; s = s.Parent {
		for _, p := range c.pkgs {
			if p.Scope == s {
				return p.Package
			}
		}
	}
	return nil
}
