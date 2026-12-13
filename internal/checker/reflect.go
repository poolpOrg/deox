package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Compile-time reflection, step 1 (docs/reflection.md): the bound
// fields[B], and `for f in fields[T]`, whose body is checked once with
// the field's type a type parameter that B bounds, and unrolled for each
// field by code generation.

// FieldOp is a use of a field handle: f.name, f.index, f.get(v) or
// f.tag(KEY).
type FieldOp struct {
	Op     string     // "name", "index", "get" or "tag"
	Handle *types.Var // f
	Arg    ast.Expr   // v, for get
	Key    string     // KEY, for tag
	Type   types.Type // Option[string], for tag
}

// fieldsBound reads a bound written fields[A | B + C ...], when no type
// of that name is in scope.
func (c *Checker) fieldsBound(b ast.Type, scope *types.Scope) (*types.FieldsBound, bool) {
	nt, ok := b.(*ast.NamedType)
	if !ok || len(nt.Path) != 1 || nt.Path[0] != "fields" && nt.Path[0] != "variants" {
		return nil, false
	}
	if obj, _ := typeNamed(scope, nt.Path[0]); obj != nil {
		return nil, false
	}
	fb := &types.FieldsBound{Pkg: c.pkgOfScope(scope), Enum: nt.Path[0] == "variants"}
	if len(nt.Args) != 1 {
		c.errorf(nt.At, "%s[...] names what each field must be or satisfy, its alternatives joined by | and the requirements of one by +: %s[formattable], %s[int | string | Encode], %s[equatable + Encode]", nt.Path[0], nt.Path[0], nt.Path[0], nt.Path[0])
		return fb, true
	}
	var alts [][]ast.Type
	if set, ok := nt.Args[0].(*ast.BoundSet); ok {
		alts = set.Alts
	} else {
		alts = [][]ast.Type{{nt.Args[0]}}
	}
	for _, alt := range alts {
		var reqs []types.Type
		for _, a := range alt {
			t := c.altType(a, scope)
			if t == types.Typ[types.Invalid] {
				continue
			}
			if !types.IsRequirement(t) && len(alt) > 1 {
				c.errorf(a.Pos(), "%s is a type, and + joins what a field satisfies: an interface or a marker; make it an alternative of its own with |", t)
				continue
			}
			reqs = append(reqs, t)
		}
		if len(reqs) > 0 {
			fb.Alts = append(fb.Alts, reqs)
		}
	}
	return fb, true
}

// meets reports whether a field's type meets every requirement of an
// alternative, and says why not when it does not.
func (c *Checker) meets(t types.Type, alt []types.Type) (string, bool) {
	if len(alt) == 1 {
		if p, ok := alt[0].(*types.Pattern); ok {
			return c.meetsPattern(t, p)
		}
	}
	for _, r := range alt {
		if !types.IsRequirement(r) {
			if !types.Identical(t, r) {
				return "it is not " + r.String(), false
			}
			continue
		}
		if missing, ok := c.implements(t, r.(*types.Named)); !ok {
			return missing, false
		}
	}
	return "", true
}

// implied reports whether a field that meets have meets want too: each
// requirement of want is one of have's, or, have being a type, the
// type satisfies it.
func (c *Checker) implied(have, want []types.Type) bool {
	if len(have) == 1 {
		if hp, ok := have[0].(*types.Pattern); ok {
			return c.patternImplied(hp, want)
		}
	}
	if len(have) == 1 && !types.IsRequirement(have[0]) {
		_, ok := c.meets(have[0], want)
		return ok
	}
	for _, w := range want {
		found := false
		for _, h := range have {
			if types.IsRequirement(w) && types.IsRequirement(h) && h.(*types.Named).Origin() == w.(*types.Named).Origin() {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// checkFieldsArg checks a type argument against a fields[...] bound:
// a struct whose fields each meet an alternative, or a type parameter
// whose own bound allows no field the bound does not. A failure names
// the field.
func (c *Checker) checkFieldsArg(tp *types.TypeParam, fb *types.FieldsBound, arg types.Type, pos token.Pos) {
	c.fieldArgs = append(c.fieldArgs, fieldArg{tp: tp, fb: fb, arg: arg, pos: pos, file: c.file})
	if atp, ok := arg.(*types.TypeParam); ok {
		have := atp.FieldsBound()
		if have == nil || have.Enum != fb.Enum {
			what := "its fields"
			if fb.Enum {
				what = "its variants' fields"
			}
			c.errorf(pos, "%s may be any type here, and this needs each of %s to meet %s; bound it: [%s: %s]", atp.Name, what, fb, atp.Name, fb)
			return
		}
		for _, h := range have.Alts {
			covered := false
			for _, w := range fb.Alts {
				if c.implied(h, w) {
					covered = true
				}
			}
			if !covered {
				c.errorf(pos, "%s's bound %s lets a field be %s, which %s does not; narrow it to what this asks: [%s: %s]", atp.Name, have, types.AltsString([][]types.Type{h}), fb, atp.Name, fb)
			}
		}
		return
	}
	if fb.Enum {
		c.checkVariantsArg(tp, fb, arg, pos)
		return
	}
	if types.BitsOf(arg) != nil {
		c.errorf(pos, "%s is a @bits struct, whose fields are bits of one integer, which %s does not reach: pass %s.bits(), or a struct of the fields' values", arg, fb, "v")
		return
	}
	fields, ok := types.VisibleFields(arg, fb.Pkg)
	if !ok {
		c.errorf(pos, "%s is not a struct, and %s asks %s to be one", arg, fb, tp.Name)
		return
	}
	for _, f := range fields {
		if f.Secret {
			c.errorf(pos, "%s does not satisfy %s, which %s asks of it: its field %s is @secret, which reflection does not reach (SPEC §3.8)", arg, fb, tp.Name, f.Name)
			return
		}
		why := ""
		ok := false
		for _, alt := range fb.Alts {
			missing, met := c.meets(f.Type, alt)
			if met {
				ok = true
				break
			}
			if why == "" {
				why = missing
			}
		}
		if !ok && len(fb.Alts) > 0 {
			if len(fb.Alts) > 1 {
				why = "it is none of them"
			}
			c.errorf(pos, "%s does not satisfy %s, which %s asks of it: its field %s is %s, and %s", arg, fb, tp.Name, f.Name, f.Type, why)
		}
	}
}

// fieldType is the type a field has in the body of a fields loop, or in
// an arm of a match type, when it meets one of alts: the type itself,
// when alts allow one type; a type parameter bounded by an alternative's
// interfaces and markers, when there is one alternative; else a type
// parameter bounded by the markers every alternative gives.
func (c *Checker) fieldType(name string, alts [][]types.Type) types.Type {
	if len(alts) == 1 && len(alts[0]) == 1 && !types.IsRequirement(alts[0][0]) {
		if p, ok := alts[0][0].(*types.Pattern); ok {
			return p.Instance()
		}
		return alts[0][0]
	}
	if t := c.sameGeneric(name, alts); t != nil {
		return t
	}
	tp := &types.TypeParam{Name: name, Index: -1}
	if len(alts) == 1 {
		tp.Bounds = append(tp.Bounds, alts[0]...)
		return tp
	}
	tp.Bounds = c.commonMarkers(alts)
	return tp
}

// sameGeneric is the type a field has when every alternative is the same
// generic type, Option[int] | Option[E: Encode]: that type, each argument
// the one they share or a type parameter bounded by what the arguments
// in that place all give. nil when the alternatives are not so.
func (c *Checker) sameGeneric(name string, alts [][]types.Type) types.Type {
	if len(alts) < 2 {
		return nil
	}
	var origin *types.Named
	var args [][]types.Type
	for _, alt := range alts {
		if len(alt) != 1 {
			return nil
		}
		var n *types.Named
		var as []types.Type
		switch t := alt[0].(type) {
		case *types.Pattern:
			n, as = t.Of.Origin(), t.Args
		case *types.Named:
			if types.IsRequirement(t) || len(t.Args) == 0 {
				return nil
			}
			n, as = t.Origin(), t.Args
		default:
			return nil
		}
		if origin == nil {
			origin = n
		} else if origin != n {
			return nil
		}
		args = append(args, as)
	}
	out := make([]types.Type, len(args[0]))
	for i := range out {
		var place [][]types.Type
		same := true
		for _, as := range args {
			a := as[i]
			if tp, ok := a.(*types.TypeParam); ok {
				place = append(place, tp.Bounds)
				same = false
				continue
			}
			place = append(place, []types.Type{a})
			if !types.Identical(a, args[0][i]) {
				same = false
			}
		}
		if same {
			out[i] = args[0][i]
			continue
		}
		out[i] = &types.TypeParam{Name: fmt.Sprintf("%s.%d", name, i), Index: -1, Bounds: c.commonMarkers(place)}
	}
	return origin.Instantiate(out)
}

// commonMarkers are the markers every alternative gives.
func (c *Checker) commonMarkers(alts [][]types.Type) []types.Type {
	var out []types.Type
	for _, marker := range []string{"copyable", "shareable", "trivial", "equatable", "hashable", "ordered", "numeric", "floating", "formattable"} {
		m, ok := c.universe.Lookup(marker).(*types.TypeName)
		if !ok {
			continue
		}
		mn := m.Type.(*types.Named)
		all := true
		for _, alt := range alts {
			if !c.implied(alt, []types.Type{mn}) {
				all = false
			}
		}
		if all {
			out = append(out, mn)
		}
	}
	return out
}

// fieldsLoop reports whether a for loop is `for f in fields[T]`.
func (c *Checker) fieldsLoop(s *ast.ForStmt) (*ast.IndexExpr, bool) {
	ix, ok := s.Iter.(*ast.IndexExpr)
	if !ok {
		return nil, false
	}
	id, ok := ix.X.(*ast.Ident)
	if !ok || id.Name != "fields" && id.Name != "variants" || c.fn.scope.Lookup(id.Name) != nil {
		return nil, false
	}
	return ix, true
}

// fieldsFor checks `for f in fields[T]`: f is a handle on a field of
// T whose type is a type parameter of its own, bounded as T's
// fields[...] bound says, and the body is checked once with it.
func (c *Checker) fieldsFor(s *ast.ForStmt, ix *ast.IndexExpr) {
	c.fieldsLoop1(s, ix, nil)
}

// fieldsLoop1 checks a fields loop, and when fill is not nil, the loop of
// a literal it fills: fill.handle is set before the body is checked.
func (c *Checker) fieldsLoop1(s *ast.ForStmt, ix *ast.IndexExpr, fill *fillCtx) *types.FieldHandle {
	if ix.X.(*ast.Ident).Name == "variants" {
		c.variantsFor(s, ix)
		return nil
	}
	var handle *types.FieldHandle
	if len(ix.Index) != 1 {
		c.errorf(ix.At, "fields[...] takes one type: for f in fields[T]")
	} else if vv, vh := c.variantHandle(ix.Index[0]); vv != nil {
		// for p in fields[v]: the payload of the round's variant.
		if c.handleHere(vv, ix.At) {
			name := "field"
			if bp, ok := s.Pattern.(*ast.BindPat); ok {
				name = bp.Name
			}
			handle = &types.FieldHandle{Of: vh.Of, Elem: c.fieldType(name+".type", vh.Of.FieldsBound().Alts), Variant: vv}
		}
	} else if t := c.typeArg(ix.Index[0]); t != types.Typ[types.Invalid] {
		tp, ok := t.(*types.TypeParam)
		switch {
		case !ok:
			c.errorf(ix.Index[0].Pos(), "for f in fields[T] walks the fields of a type parameter, and %s is not one; write the fields of a type you know by hand", t)
		case tp.FieldsBound() == nil:
			c.errorf(ix.Index[0].Pos(), "%s has no fields[...] bound, which says what its fields can do; bound it: [%s: fields[formattable]]", tp.Name, tp.Name)
		case tp.FieldsBound().Enum:
			c.errorf(ix.Index[0].Pos(), "%s is an enum, bounded by %s: walk its variants, for v in variants[%s], and each one's fields, for p in fields[v]", tp.Name, tp.FieldsBound(), tp.Name)
		default:
			name := "field"
			if bp, ok := s.Pattern.(*ast.BindPat); ok {
				name = bp.Name
			}
			handle = &types.FieldHandle{Of: tp, Elem: c.fieldType(name+".type", tp.FieldsBound().Alts)}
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
		if fill != nil {
			fill.handle = c.info.Defs[bp]
			fill.elem = handle.Elem
		}
	}
	if fill != nil {
		c.fills = append(c.fills, fill)
	}
	c.block(s.Body, c.fn.scope)
	if fill != nil {
		c.fills = c.fills[:len(c.fills)-1]
	}
	c.popScope()
	c.exitLoop(loop, true)
	return handle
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
	c.noteUse(v)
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
	case "type":
		// The field's type, as a type: f.type.decode(raw) calls the
		// function an interface bound asks it to declare.
		t := h.Elem
		if n, ok := c.fieldNarrow[v]; ok {
			t = n
		}
		c.info.FieldOps[e] = &FieldOp{Op: "type", Handle: v, Type: t}
		return &operand{mode: typexpr, typ: t, pos: e.At}, true
	case "get":
		c.errorf(e.At, "%s.get is called: %s.get(v) is the field of v, a %s", v.Name(), v.Name(), h.Of.Name)
	case "tag":
		c.errorf(e.At, "%s.tag is called: %s.tag(\"json\") is the field's json tag, if it has one", v.Name(), v.Name())
	default:
		c.errorf(e.At, "a field handle has name, index, type, get(v) and tag(key), not %s", e.Sel)
	}
	return c.invalidOp(e.At), true
}

// fieldGet checks f.get(v): a borrow of the field of v that the round
// is about, derived from v, of the field's type.
func (c *Checker) fieldGet(e *ast.CallExpr) (*operand, bool) {
	sel, ok := e.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel != "get" && sel.Sel != "tag" {
		return nil, false
	}
	v, h := c.fieldHandle(sel.X)
	if v == nil {
		return nil, false
	}
	if !c.handleHere(v, e.At) {
		return c.invalidOp(e.At), true
	}
	if sel.Sel == "tag" {
		return c.fieldTag(e, v), true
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
		of := h.Of.Name
		if h.Variant != nil {
			of = "a " + h.Of.Name + " that is " + h.Variant.Name()
		}
		c.errorf(x.pos, "%s is a field of %s, and this is %s", v.Name(), of, x.typ)
		return c.invalidOp(e.At), true
	}
	c.info.FieldOps[e] = &FieldOp{Op: "get", Handle: v, Arg: e.Args[0].Value}
	// The field, as a selection of it would be: a borrow of v's place,
	// one step down, whichever field the round is about.
	out := *x
	out.typ = h.Elem
	if t, ok := c.fieldNarrow[v]; ok {
		out.typ = t
	}
	out.pos = e.At
	out.expr = nil
	out.borrowed = !types.IsTrivial(out.typ) || x.borrowed
	out.field = x.v != nil
	out.mutable = false
	out.mutRef = false
	if x.v != nil && !x.closed {
		out.path = append(append([]string{}, x.path...), "<"+v.Name()+">")
	}
	return &out, true
}

// fieldTag checks f.tag(KEY): the value of the round's field's KEY tag,
// an Option[string] the build fixes. KEY is a string literal, since
// which tag is read is part of the code, not of the data.
func (c *Checker) fieldTag(e *ast.CallExpr, v *types.Var) *operand {
	key, ok := "", len(e.Args) == 1 && e.Args[0].Name == ""
	if ok {
		key, ok = stringLit(e.Args[0].Value)
	}
	if !ok {
		c.errorf(e.At, "%s.tag takes the key of the tag, a string literal: %s.tag(\"json\")", v.Name(), v.Name())
		return c.invalidOp(e.At)
	}
	t := c.optionType.Instantiate([]types.Type{types.Typ[types.String]})
	c.info.FieldOps[e] = &FieldOp{Op: "tag", Handle: v, Key: key, Type: t}
	return &operand{mode: value, typ: t, pos: e.At}
}

// handleHere refuses a field handle used from a closure: the closure is
// compiled once, and the handle names a different field each round.
func (c *Checker) handleHere(v *types.Var, pos token.Pos) bool {
	if v.Depth < c.fn.depth {
		what := "field"
		if _, ok := v.Type.(*types.VariantHandle); ok {
			what = "variant"
		}
		c.errorf(pos, "%s names a different %s in each round, and a closure is made once; bind what it needs to a name before the closure: let name = %s.name", v.Name(), what, v.Name())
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

// MatchTypeInfo describes a `match type f.type`: the handle, and per arm
// the types it is for (none for _) and the type f.get(v) has inside it.
type MatchTypeInfo struct {
	Handle *types.Var
	Arms   []*TypeArm
}

// TypeArm is one arm of a match type.
type TypeArm struct {
	Types []types.Type // nil for _
	Elem  types.Type   // what f.get(v) is in the arm; a type parameter is bound to the field's type
}

// matchType checks `match type f.type { ... }`: each arm names types and
// interfaces a field of the bound may be, and is checked once, with
// f.get(v) of the type its alternatives give; the arms, tried in order,
// must leave no alternative of the bound unmatched. Code generation
// keeps, in each round, the first arm the field's type matches.
func (c *Checker) matchType(e *ast.MatchExpr, want types.Type) *operand {
	v, h := c.fieldHandle(e.Subject)
	if v == nil {
		c.errorf(e.Subject.Pos(), "match type takes the handle of a fields loop: match type f.type, in for f in fields[T]")
		return c.invalidOp(e.At)
	}
	if !c.handleHere(v, e.At) {
		return c.invalidOp(e.At)
	}
	if _, nested := c.fieldNarrow[v]; nested {
		c.errorf(e.At, "%s.type is already narrowed by the match type around this one", v.Name())
		return c.invalidOp(e.At)
	}
	fb := h.Of.FieldsBound()
	info := &MatchTypeInfo{Handle: v}
	fieldWant := want != nil && types.Identical(want, h.Elem)
	covered := make([]bool, len(fb.Alts))
	wild := false
	var result *operand
	saved := c.snapshot()
	var branchMoves []map[*types.Var]token.Pos
	var branchTerm []bool
	allTerm := true
	for _, arm := range e.Arms {
		if arm.Guard != nil {
			c.errorf(arm.Guard.Pos(), "an arm of a match type has no guard: it is chosen when the program is built")
		}
		ta := &TypeArm{}
		var alts [][]types.Type
		switch pat := arm.Pattern.(type) {
		case *ast.WildcardPat:
			if wild {
				c.errorf(pat.At, "a second _ arm is never chosen")
			}
			wild = true
			alts = fb.Alts
		case *ast.TypePat:
			if wild {
				c.errorf(pat.At, "this arm is after _ and is never chosen")
			}
			for _, at := range pat.Types {
				t := c.altType(at, c.fn.scope)
				if t == types.Typ[types.Invalid] {
					continue
				}
				reach := false
				for i, alt := range fb.Alts {
					if p, ok := t.(*types.Pattern); ok {
						r, cov := c.patternReach(p, alt)
						reach = reach || r
						covered[i] = covered[i] || cov
						continue
					}
					if types.IsRequirement(t) {
						if c.implied(alt, []types.Type{t}) {
							reach = true
							covered[i] = true
						} else if len(alt) > 1 || types.IsRequirement(alt[0]) {
							// A field that meets alt may satisfy t too.
							reach = true
						}
						continue
					}
					if _, ok := c.meets(t, alt); ok {
						reach = true
						if _, pattern := alt[0].(*types.Pattern); len(alt) == 1 && !types.IsRequirement(alt[0]) && !pattern {
							covered[i] = true
						}
					}
				}
				if !reach {
					c.errorf(at.Pos(), "%s is not a type %s allows: no field reaches this arm", t, fb)
				}
				ta.Types = append(ta.Types, t)
				alts = append(alts, []types.Type{t})
			}
		default:
			c.errorf(arm.Pattern.Pos(), "an arm of a match type names types, int | float, or interfaces, Encode, or is _")
		}
		if wild {
			for i := range covered {
				covered[i] = true
			}
		}
		ta.Elem = c.fieldType(v.Name()+".type", alts)
		info.Arms = append(info.Arms, ta)
		c.restore(saved)
		c.pushScope()
		for _, t := range ta.Types {
			// List[E: Codec] => ...: E names the element in the arm.
			if p, ok := t.(*types.Pattern); ok {
				for _, a := range p.Args {
					if tp, ok := a.(*types.TypeParam); ok && tp.Index == -1 {
						at := boundParamAt(arm.Pattern, tp.Name, arm.At)
						tn := types.NewTypeName(tp.Name, at, nil)
						tn.Type = tp
						c.declare(c.fn.scope, tp.Name, tn, at)
					}
				}
			}
		}
		c.fieldNarrow[v] = ta.Elem
		// Where the field's own type is wanted, as in f: match type
		// f.type { ... } in a literal a loop fills, an arm gives a value
		// of the type it narrows the field to, which in each round is
		// the field's type.
		armWant := want
		if fieldWant {
			armWant = ta.Elem
		}
		var op *operand
		if be, ok := arm.Body.(*ast.BlockExpr); ok {
			op = c.blockValue(be.Block, armWant)
		} else {
			op = c.expr(arm.Body, armWant)
		}
		if fieldWant && op.mode == value && !isNever(op.typ) {
			// Taken in the arm, as the type it is there; what the
			// match gives is an owned value of the field's type.
			c.fixOpen(op, ta.Elem)
			c.assignTo(op, ta.Elem, "the value of the arm", op.pos)
			c.consume(op, "give a field its value")
			op = &operand{mode: value, typ: want, pos: op.pos, expr: op.expr}
		}
		delete(c.fieldNarrow, v)
		c.yieldOwned(op)
		if op.mode == novalue && op.noval == nil {
			op.noval = noValueOf(arm.At, "arm", arm.Body)
		}
		c.checkEscape(op, c.fn.scope)
		c.popScope()
		branchMoves = append(branchMoves, c.fn.moved)
		branchTerm = append(branchTerm, c.fn.terminated)
		if !c.fn.terminated {
			allTerm = false
		}
		switch {
		case result == nil:
			result = op
		case op.mode == invalid || result.mode == invalid:
		case op.mode == value && isNever(op.typ):
		case result.mode == value && isNever(result.typ):
			result = op
		default:
			result = c.joinValues(result, op, want, arm.At)
		}
	}
	c.restore(saved)
	for i, m := range branchMoves {
		if !branchTerm[i] {
			for mv, p := range m {
				c.fn.moved[mv] = p
			}
		}
	}
	c.fn.terminated = allTerm && len(e.Arms) > 0
	var missing []string
	for i, ok := range covered {
		if !ok {
			missing = append(missing, types.AltsString([][]types.Type{fb.Alts[i]}))
		}
	}
	if len(missing) > 0 {
		c.errorf(e.At, "%s allows a field to be %s, which no arm matches; add an arm for it, or _", fb, strings.Join(missing, " or "))
	}
	c.info.MatchTypes[e] = info
	if result == nil {
		return &operand{mode: novalue, typ: types.Unit, pos: e.At, isUnit: true}
	}
	return result
}

// fieldTags reads a field's attributes, which can only be @tag(KEY,
// VALUE): two string literals, the key not empty and given once.
func (c *Checker) fieldTags(f *ast.Field) []types.Tag {
	return c.tags(f.Attrs, "field", f.Name)
}

// variantTags reads a variant's attributes, as fieldTags does a
// field's: @tag(KEY, VALUE), and @deprecated, which goes anywhere.
func (c *Checker) variantTags(v *ast.Variant) []types.Tag {
	return c.tags(v.Attrs, "variant", v.Name)
}

// tags reads the @tag attributes before a field or a variant, what,
// named name.
func (c *Checker) tags(attrs []*ast.Attr, what, name string) []types.Tag {
	c.checkAttrs(attrs, "a "+what)
	var tags []types.Tag
	for _, a := range attrs {
		if a.Name != "tag" {
			continue
		}
		var parts []string
		for _, arg := range a.Args {
			if s, ok := stringLit(arg); ok {
				parts = append(parts, s)
			}
		}
		if len(a.Args) != 2 || len(parts) != 2 {
			c.errorf(a.At, "@tag takes a key and a value, two string literals: @tag(\"json\", \"%s\")", name)
			continue
		}
		if parts[0] == "" {
			c.errorf(a.At, "a tag's key names the library that reads it, and is not empty: @tag(\"json\", %q)", parts[1])
			continue
		}
		dup := false
		for _, t := range tags {
			if t.Key == parts[0] {
				dup = true
			}
		}
		if dup {
			c.errorf(a.At, "%s %s has a %q tag already; keep one", what, name, parts[0])
			continue
		}
		tags = append(tags, types.Tag{Key: parts[0], Value: parts[1]})
	}
	return tags
}

// stringLit returns the value of a string literal.
func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok {
		return "", false
	}
	switch lit.Kind {
	case token.STRING:
		return lexer.Unescape(lit.Lit), true
	case token.RAWSTRING:
		return lit.Lit, true
	}
	return "", false
}

// boundParamAt is where an arm's pattern names the parameter name, the
// E of List[E: Codec], or def when it does not.
func boundParamAt(pat ast.Pattern, name string, def token.Pos) token.Pos {
	tp, ok := pat.(*ast.TypePat)
	if !ok {
		return def
	}
	for _, t := range tp.Types {
		nt, ok := t.(*ast.NamedType)
		if !ok {
			continue
		}
		for _, a := range nt.Args {
			if bp, ok := a.(*ast.BoundParam); ok && bp.Name == name {
				return bp.At
			}
		}
	}
	return def
}

// altType reads an alternative of a fields[...] bound or the type of an
// arm of a match type: a type, or a pattern, List[E: Codec], whose
// parameters are made here, bounded as written.
func (c *Checker) altType(a ast.Type, scope *types.Scope) types.Type {
	nt, ok := a.(*ast.NamedType)
	pattern := false
	if ok {
		for _, arg := range nt.Args {
			if _, ok := arg.(*ast.BoundParam); ok {
				pattern = true
			}
		}
	}
	if !pattern {
		// An interface alternative is a requirement, as a bound is
		// (asBound); a type with arguments has them as values' types.
		c.asBound++
		t := c.typeOf(a, scope)
		c.asBound--
		return t
	}
	inner := types.NewScope(scope)
	args := make([]ast.Type, len(nt.Args))
	for i, arg := range nt.Args {
		bp, ok := arg.(*ast.BoundParam)
		if !ok {
			args[i] = arg
			continue
		}
		tp := &types.TypeParam{Name: bp.Name, Index: -1}
		for _, b := range bp.Bounds {
			c.asBound++
			bt := c.typeOf(b, scope)
			c.asBound--
			if bt != types.Typ[types.Invalid] {
				tp.Bounds = append(tp.Bounds, bt)
			}
		}
		tn := types.NewTypeName(bp.Name, bp.At, nil)
		tn.Type = tp
		inner.Insert(bp.Name, tn)
		args[i] = &ast.NamedType{At: bp.At, Path: []string{bp.Name}}
	}
	t := c.namedTypeOf(&ast.NamedType{At: nt.At, Path: nt.Path, Args: args, End: nt.End}, inner)
	n, ok := t.(*types.Named)
	if !ok || len(n.Args) == 0 {
		// namedTypeOf said what is wrong with the arguments.
		return types.Typ[types.Invalid]
	}
	return &types.Pattern{Of: n.Origin(), Args: n.Args}
}

// meetsPattern reports whether t meets a pattern, and why not.
func (c *Checker) meetsPattern(t types.Type, p *types.Pattern) (string, bool) {
	n, ok := t.(*types.Named)
	if !ok || n.Origin() != p.Of.Origin() || len(n.Args) != len(p.Args) {
		return "it is not " + p.String(), false
	}
	for i, a := range p.Args {
		if tp, ok := a.(*types.TypeParam); ok {
			if missing, ok := c.meets(n.Args[i], tp.Bounds); !ok {
				return fmt.Sprintf("its %s, %s, does not meet %s: %s", tp.Name, n.Args[i], p, missing), false
			}
			continue
		}
		if !types.Identical(n.Args[i], a) {
			return "it is not " + p.String(), false
		}
	}
	return "", true
}

// patternImplied reports whether a field that meets the pattern have
// meets want: a pattern of the same type whose elements each meet what
// want asks of them.
func (c *Checker) patternImplied(have *types.Pattern, want []types.Type) bool {
	if len(want) != 1 {
		return false
	}
	wp, ok := want[0].(*types.Pattern)
	if !ok || wp.Of.Origin() != have.Of.Origin() || len(wp.Args) != len(have.Args) {
		return false
	}
	for i, w := range wp.Args {
		h := have.Args[i]
		wtp, wIsParam := w.(*types.TypeParam)
		htp, hIsParam := h.(*types.TypeParam)
		switch {
		case wIsParam && hIsParam:
			if !c.implied(htp.Bounds, wtp.Bounds) && len(wtp.Bounds) > 0 {
				return false
			}
		case wIsParam:
			if _, ok := c.meets(h, wtp.Bounds); !ok {
				return false
			}
		case hIsParam:
			return false
		default:
			if !types.Identical(h, w) {
				return false
			}
		}
	}
	return true
}

// patternReach says whether a field that meets alt may take an arm
// written as the pattern p, and whether every such field does.
func (c *Checker) patternReach(p *types.Pattern, alt []types.Type) (reach, cover bool) {
	if len(alt) == 1 {
		switch a := alt[0].(type) {
		case *types.Pattern:
			if a.Of.Origin() != p.Of.Origin() {
				return false, false
			}
			return true, c.patternImplied(a, []types.Type{p})
		default:
			if !types.IsRequirement(a) {
				_, ok := c.meetsPattern(a, p)
				return ok, ok
			}
		}
	}
	// A field that satisfies interfaces and markers may be one.
	return true, false
}
