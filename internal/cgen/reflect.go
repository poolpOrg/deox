package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// Compile-time reflection (docs/reflection.md): `for f in fields[T]`
// is unrolled here, once per field of the type T is bound to in this
// instance, in declaration order. Each round binds the field's type
// parameter to the field's type, as an instance binds its own, and
// names the field that f.name, f.index and f.get(v) are about.

// fieldRound is the field a round of an unrolled loop is about.
type fieldRound struct {
	field *types.Field
	index int
	fill  *cvar // the local f: value stores into, in a literal a loop fills
	// into and made are, in a struct a loop fills, the C place of the
	// field and the count of fields made, which f: value sets to the
	// field's index plus one.
	into, made string
	// variant is the round of the variants loop whose payload this
	// field is in; nil for a struct's field.
	variant *variantRound
}

// variantRound is the variant a round of an unrolled variants loop is
// about, in the enum as this instance has it.
type variantRound struct {
	enum    *types.Named
	variant *types.Variant
}

// handleFields returns the fields a fields loop walks in this instance:
// the struct's that the bound's package sees, or the payload of the
// variant the enclosing variants loop is at.
func (g *Gen) handleFields(h *types.FieldHandle) ([]*types.Field, bool) {
	if h.Variant != nil {
		r := g.variantRounds[h.Variant]
		if r == nil {
			g.errorf("internal: fields[%s] outside the round of its variants loop", h.Variant.Name())
			return nil, false
		}
		return types.PayloadFields(r.variant), true
	}
	of := g.subst(h.Of)
	fields, ok := types.VisibleFields(of, h.Of.FieldsBound().Pkg)
	if !ok {
		g.errorf("internal: fields[%s] of %s, which is not a struct", h.Of.Name, of)
	}
	return fields, ok
}

func (g *Gen) genFieldsFor(s *ast.ForStmt, ii *checker.IterInfo) {
	h := ii.Elem.(*types.FieldHandle)
	fields, ok := g.handleFields(h)
	if !ok {
		return
	}
	handle := g.info.Defs[s.Pattern]
	if g.fieldRounds == nil {
		g.fieldRounds = map[*types.Var]*fieldRound{}
	}
	sc := g.pushScope(true, s.Label)
	g.w("{")
	g.fn.indent++
	saved := g.fn.inst.binds
	for i, f := range fields {
		binds := map[*types.TypeParam]types.Type{}
		for tp, t := range saved {
			binds[tp] = t
		}
		// The field's type parameter, or those of the pattern it is,
		// List[E], bound to the field's type and its elements.
		types.Unify(h.Elem, f.Type, binds)
		g.fn.inst.binds = binds
		g.fieldRounds[handle] = &fieldRound{field: f, index: i, variant: g.roundOf(h)}
		// Each round has its own continue label, after its own body.
		if i > 0 {
			g.fn.labelN++
			sc.cont = fmt.Sprintf("L%d_cont", g.fn.labelN)
		}
		g.w("/* field %s */ {", f.Name)
		g.fn.indent++
		g.pushScope(false, "")
		g.genBlockStmts(s.Body.Stmts)
		g.popScope()
		g.fn.indent--
		g.w("}")
		g.w("%s:;", sc.cont)
	}
	g.fn.inst.binds = saved
	delete(g.fieldRounds, handle)
	g.fn.indent--
	g.w("}")
	g.w("%s:;", sc.brk)
	g.popScope()
}

// genFieldOp emits f.name, f.index or f.get(v) for the round at hand.
func (g *Gen) genFieldOp(op *checker.FieldOp) string {
	r := g.fieldRounds[op.Handle]
	if r == nil {
		g.errorf("internal: %s used outside the round of its loop", op.Handle.Name())
		return "0"
	}
	switch op.Op {
	case "name":
		return g.stringLit(r.field.Name)
	case "index":
		return fmt.Sprintf("((dx_size)%d)", r.index)
	case "tag":
		if v, ok := r.field.Tag(op.Key); ok {
			return g.optSome(op.Type, g.stringLit(v))
		}
		return g.optNone(op.Type)
	}
	if r.variant != nil {
		return g.payloadField(r, g.genExpr(op.Arg, false))
	}
	owner := g.subst(g.typeOf(op.Arg))
	return g.fieldRead(owner, g.structFieldType(owner, r.field.Name), fmt.Sprintf("%s.%s", g.genExpr(op.Arg, false), fieldC(r.field.Name)))
}

// genMatchType emits the arm of a `match type f.type` that the field of
// the round at hand takes, the first whose types it is or satisfies, and
// nothing of the others: the choice is made here, not when it runs.
func (g *Gen) genMatchType(x *ast.MatchExpr, consume bool) string {
	mi := g.info.MatchTypes[x]
	var r *fieldRound
	if mi != nil {
		r = g.fieldRounds[mi.Handle]
	}
	if r == nil {
		g.errorf("internal: a match type outside the round of its loop")
		return "0"
	}
	ft := r.field.Type
	pick := -1
	for i, arm := range mi.Arms {
		if arm.Types == nil {
			pick = i
			break
		}
		for _, t := range arm.Types {
			if types.Satisfies(ft, g.subst(t)) {
				pick = i
			}
		}
		if pick >= 0 {
			break
		}
	}
	if pick < 0 {
		g.errorf("internal: no arm of a match type matches field %s, of type %s", r.field.Name, ft)
		return "0"
	}
	ta := mi.Arms[pick]
	arm := x.Arms[pick]
	saved := g.fn.inst.binds
	if containsTypeParam(ta.Elem) {
		binds := map[*types.TypeParam]types.Type{}
		for k, v := range saved {
			binds[k] = v
		}
		types.Unify(ta.Elem, ft, binds)
		g.fn.inst.binds = binds
	}
	defer func() { g.fn.inst.binds = saved }()
	return g.genTypeArm(x, arm, fmt.Sprintf("%s: %s", r.field.Name, ft), consume)
}

// genMatchTypeParam emits the arm of a `match type T` that the instance
// at hand takes: the first that names the type T is bound to, or _.
func (g *Gen) genMatchTypeParam(x *ast.MatchExpr, consume bool) string {
	pm := g.info.ParamMatches[x]
	if pm == nil {
		g.errorf("internal: a match type T the checker did not record")
		return "0"
	}
	t := g.subst(pm.Param)
	for i, arm := range pm.Arms {
		pick := arm == nil
		for _, at := range arm {
			pick = pick || types.Identical(t, g.subst(at))
		}
		if pick {
			return g.genTypeArm(x, x.Arms[i], fmt.Sprintf("%s: %s", pm.Param.Name, t), consume)
		}
	}
	g.errorf("internal: no arm of match type %s is for %s", pm.Param.Name, t)
	return "0"
}

// genTypeArm emits the one arm of a match type that is compiled, and
// gives the match's value; the comment says why that arm.
func (g *Gen) genTypeArm(x *ast.MatchExpr, arm *ast.MatchArm, why string, consume bool) string {
	rt := g.typeOf(x)
	g.pushScope(false, "")
	defer g.popScope()
	res, flag := "", ""
	if !isUnit(rt) && !isNever(rt) {
		res = g.tmp("v")
		g.w("%s %s;", g.cType(rt), res)
		g.branchType(res, rt)
		flag = g.borrowedResult(x, res, rt)
	}
	g.w("/* %s */ {", why)
	g.fn.indent++
	g.pushScope(false, "")
	if be, ok := arm.Body.(*ast.BlockExpr); ok {
		g.genBranch(be.Block, res)
	} else {
		g.pushTemps()
		pos := g.at(arm.Body.Pos())
		if res != "" {
			g.assignBranch(res, arm.Body)
		} else {
			// An arm whose value nobody takes is a statement: a call that
			// is only an expression would otherwise not be made.
			g.genExprStmt(arm.Body)
		}
		g.flushTemps()
		g.fn.pos = pos
		g.popTemps()
	}
	g.popScope()
	g.fn.indent--
	g.w("}")
	if res == "" {
		return ""
	}
	return g.branchResult(res, rt, flag, consume)
}

// genArenaMake emits a.make(T{...}): room for a T in the arena, the
// literal built into it, and the pointer, which is what borrow T is. A
// T that owns storage, a string or a list in a field, goes on the
// arena's drop list, which its reset and its release run.
func (g *Gen) genArenaMake(x *ast.CallExpr, am *checker.ArenaMake) string {
	sel := x.Fun.(*ast.SelectorExpr)
	ct := g.cType(am.Type)
	a := g.genExpr(sel.X, false)
	ar := fmt.Sprintf("(dx_arena *)(uintptr_t)%s.%s", a, fieldC("raw"))
	p := g.tmp("an")
	g.w("%s *%s = (%s *)dx_arena_alloc(%s, sizeof(%s), _Alignof(%s));", ct, p, ct, ar, ct, ct)
	g.w("*%s = %s;", p, g.genExpr(x.Args[0].Value, true))
	if fn := g.dropFn(am.Type); fn != "" {
		g.w("dx_arena_defer(%s, %s, (void (*)(void *))%s);", ar, p, fn)
	}
	return p
}

// staticFunc returns the function T.name stands for in this instance,
// T a type parameter whose interface bound asks for fn Self.name: the
// one the type T is bound to declares, with the type's arguments.
// ringCall is the method call an operator of a ring-generic body is in
// this instance, nil where T is a number and the operator is built in.
func (g *Gen) ringCall(x ast.Expr) *ast.CallExpr {
	call := g.info.RingCalls[x]
	if call == nil || types.IsNumeric(g.typeOf(call)) {
		return nil
	}
	return call
}

// numberStatic is T.zero() or T.one() of a ring T bound to a number:
// the constant.
func (g *Gen) numberStatic(s *checker.StaticRef) (string, bool) {
	t := g.subst(s.Of)
	if !types.IsNumeric(t) || (s.Name != "zero" && s.Name != "one") {
		return "", false
	}
	if s.Name == "zero" {
		return g.zeroValue(t), true
	}
	if types.IsInteger(t) {
		return fmt.Sprintf("((%s)1)", g.cType(t)), true
	}
	return g.convExprMode(types.Typ[types.F64], t, "1.0", ""), true
}

func (g *Gen) staticFunc(s *checker.StaticRef) (*types.Func, map[*types.TypeParam]types.Type) {
	t := g.subst(s.Of)
	n, ok := t.(*types.Named)
	var fn *types.Func
	if ok {
		fn = n.AssocFunc(s.Name)
	}
	if fn == nil || fn.Sig == nil {
		g.errorf("internal: %s.%s, and %s declares no function %s", s.Of.Name, s.Name, t, s.Name)
		return nil, nil
	}
	binds := map[*types.TypeParam]types.Type{}
	for i, a := range n.Args {
		binds[fn.Sig.TypeParams[i]] = a
	}
	return fn, binds
}

// genFill emits T{ for f in fields[T] { ... } }. A struct is made in a
// local of its own, with a count of the fields made, the first ones,
// which an exit drops as any local is dropped: one call that drops
// those fields, so that the code of an exit does not grow with the
// struct. The body is unrolled, a round a field, its f: value storing
// into the field and counting it. A variant's payload is made in a
// local a field, and the variant of them at the end.
func (g *Gen) genFill(x *ast.StructLit, consume bool) string {
	s := x.Fill
	h := g.info.Iters[s].Elem.(*types.FieldHandle)
	fields, ok := g.handleFields(h)
	if !ok {
		return "0"
	}
	n, _ := g.subst(h.Of).(*types.Named)
	handle := g.info.Defs[s.Pattern]
	if g.fieldRounds == nil {
		g.fieldRounds = map[*types.Var]*fieldRound{}
	}
	if g.roundOf(h) == nil {
		return g.genStructFill(x, h, n, fields, handle, consume)
	}
	locals := make([]*cvar, len(fields))
	for i, f := range fields {
		cv := g.newLocal(types.NewVar(f.Name, s.At, f.Type), f.Type)
		g.declLocal(cv, "")
		if cv.owned {
			g.w("%s = 0;", cv.live)
			g.addCleanup(cleanup{v: cv})
		}
		locals[i] = cv
	}
	saved := g.fn.inst.binds
	for i, f := range fields {
		binds := map[*types.TypeParam]types.Type{}
		for tp, t := range saved {
			binds[tp] = t
		}
		// The field's type parameter, or those of the pattern it is,
		// List[E], bound to the field's type and its elements.
		types.Unify(h.Elem, f.Type, binds)
		g.fn.inst.binds = binds
		g.fieldRounds[handle] = &fieldRound{field: f, index: i, fill: locals[i], variant: g.roundOf(h)}
		g.w("/* field %s */ {", f.Name)
		g.fn.indent++
		g.pushScope(false, "")
		g.genBlockStmts(s.Body.Stmts)
		g.popScope()
		g.fn.indent--
		g.w("}")
	}
	g.fn.inst.binds = saved
	delete(g.fieldRounds, handle)
	if r := g.roundOf(h); r != nil {
		// v{ ... }: the variant, its payload the locals.
		var args []string
		for _, cv := range locals {
			args = append(args, cv.name)
		}
		out := g.variantValue(&checker.VariantInfo{Enum: r.enum, Variant: r.variant}, args, consume)
		for _, cv := range locals {
			if cv.owned {
				g.w("%s = 0;", cv.live)
			}
		}
		return out
	}
	var parts []string
	for i, f := range fields {
		parts = append(parts, fmt.Sprintf(".%s = %s", fieldC(f.Name), g.fieldInit(n, g.structFieldType(n, f.Name), locals[i].name)))
	}
	init := fmt.Sprintf("(%s){ %s }", g.cType(n), strings.Join(parts, ", "))
	if len(parts) == 0 {
		init = fmt.Sprintf("(%s){ 0 }", g.cType(n))
	}
	out := g.ownedTemp(n, init, consume)
	for _, cv := range locals {
		if cv.owned {
			g.w("%s = 0;", cv.live)
		}
	}
	return out
}

// genFillStmt emits f: value, into the local of the round's field.
func (g *Gen) genFillStmt(s *ast.FillStmt) {
	r := g.fieldRounds[g.info.FillStmts[s]]
	if r == nil || r.fill == nil && r.into == "" {
		g.errorf("internal: %s: value outside the round of its loop", s.Name)
		return
	}
	if r.into != "" {
		ft := r.field.Type
		g.w("%s = %s;", r.into, g.coerce(g.genExprHint(s.Value, ft, true), g.typeOf(s.Value), ft))
		if r.made != "" {
			g.w("%s = %d;", r.made, r.index+1)
		}
		return
	}
	cv := r.fill
	g.w("%s = %s;", cv.name, g.coerce(g.genExprHint(s.Value, cv.typ, true), g.typeOf(s.Value), cv.typ))
	if cv.owned {
		g.w("%s = 1;", cv.live)
	}
}

// roundOf returns the variants round a payload's fields loop is in.
func (g *Gen) roundOf(h *types.FieldHandle) *variantRound {
	if h.Variant == nil {
		return nil
	}
	return g.variantRounds[h.Variant]
}

// variantTest is the C condition that the enum value at x is variant v.
func (g *Gen) variantTest(en *types.Named, v *types.Variant, x string) string {
	if isNicheOption(g, en) {
		if v.Name == "Some" {
			return g.optIsSome(en, x)
		}
		return g.optIsNone(en, x)
	}
	return fmt.Sprintf("(%s.tag == %d)", x, v.Index)
}

// payloadField is p.get(x) on the payload of a variant: the field, once
// it is checked that x is that variant, which panics when it is not.
func (g *Gen) payloadField(r *fieldRound, x string) string {
	en, v := r.variant.enum, r.variant.variant
	if !isLvaluePath(x) {
		t := g.tmp("vx")
		g.w("%s %s = %s;", g.cType(en), t, x)
		x = t
	}
	msg := g.stringLit(fmt.Sprintf("field %s of variant %s read from another variant of %s", r.field.Name, v.Name, en))
	g.w("if (!%s) dx_panic(%s);", g.variantTest(en, v, x), msg)
	if isNicheOption(g, en) {
		return g.optPayload(en, x)
	}
	return g.fieldRead(en, g.subst(v.Fields[r.index].Type), fmt.Sprintf("%s.u.%s.%s", x, variantC(v.Name), fieldName(v.Fields[r.index], r.index)))
}

// genVariantsFor unrolls `for v in variants[T]`, a round a variant, in
// declaration order.
func (g *Gen) genVariantsFor(s *ast.ForStmt, ii *checker.IterInfo) {
	h := ii.Elem.(*types.VariantHandle)
	en, ok := g.subst(h.Of).(*types.Named)
	var vs []*types.Variant
	if ok {
		vs, ok = types.EnumVariants(en)
	}
	if !ok {
		g.errorf("internal: variants[%s] of %s, which is not an enum", h.Of.Name, g.subst(h.Of))
		return
	}
	handle := g.info.Defs[s.Pattern]
	if g.variantRounds == nil {
		g.variantRounds = map[*types.Var]*variantRound{}
	}
	sc := g.pushScope(true, s.Label)
	g.w("{")
	g.fn.indent++
	for i, v := range vs {
		g.variantRounds[handle] = &variantRound{enum: en, variant: v}
		if i > 0 {
			g.fn.labelN++
			sc.cont = fmt.Sprintf("L%d_cont", g.fn.labelN)
		}
		g.w("/* variant %s */ {", v.Name)
		g.fn.indent++
		g.pushScope(false, "")
		g.genBlockStmts(s.Body.Stmts)
		g.popScope()
		g.fn.indent--
		g.w("}")
		g.w("%s:;", sc.cont)
	}
	delete(g.variantRounds, handle)
	g.fn.indent--
	g.w("}")
	g.w("%s:;", sc.brk)
	g.popScope()
}

// genVariantOp emits v.name, v.index, v.is(x) or v.tag(KEY) for the
// round at hand.
func (g *Gen) genVariantOp(op *checker.VariantOp) string {
	r := g.variantRounds[op.Handle]
	if r == nil {
		g.errorf("internal: %s used outside the round of its loop", op.Handle.Name())
		return "0"
	}
	switch op.Op {
	case "name":
		return g.stringLit(r.variant.Name)
	case "index":
		return fmt.Sprintf("((dx_size)%d)", r.variant.Index)
	case "tag":
		if v, ok := r.variant.Tag(op.Key); ok {
			return g.optSome(op.Type, g.stringLit(v))
		}
		return g.optNone(op.Type)
	}
	x := g.genExpr(op.Arg, false)
	if !isLvaluePath(x) {
		t := g.tmp("vx")
		g.w("%s %s = %s;", g.cType(r.enum), t, x)
		x = t
	}
	return g.variantTest(r.enum, r.variant, x)
}

// containsTypeParam reports whether t is or holds a type parameter.
func containsTypeParam(t types.Type) bool {
	switch x := t.(type) {
	case *types.TypeParam:
		return true
	case *types.Named:
		for _, a := range x.Args {
			if containsTypeParam(a) {
				return true
			}
		}
	}
	return false
}

// methodSel is the selection a method call names, x.m in x.m(...) and
// in x.m[T](...), a generic method given its type arguments.
func methodSel(call *ast.CallExpr) *ast.SelectorExpr {
	fun := call.Fun
	if ix, ok := fun.(*ast.IndexExpr); ok {
		fun = ix.X
	}
	return fun.(*ast.SelectorExpr)
}

// genStructFill is genFill for a struct.
func (g *Gen) genStructFill(x *ast.StructLit, h *types.FieldHandle, n *types.Named, fields []*types.Field, handle *types.Var, consume bool) string {
	s := x.Fill
	if types.HasBoxedFields(n) {
		// Each round writes its field in place; a recursive value's
		// cells are not filled that way yet (#608 step 9f).
		g.unsupported("a literal over fields[T] of a recursive value, " + n.String())
		return "0"
	}
	cv := g.newLocal(types.NewVar("filled", s.At, n), n)
	g.declLocal(cv, "")
	if cv.owned {
		cv.made = g.frameSlot("dx_size", strings.TrimPrefix(cv.name, "f_.")+"_made")
		g.w("%s = 0;", cv.made)
		g.w("%s = 1;", cv.live)
		g.addCleanup(cleanup{v: cv})
	}
	saved := g.fn.inst.binds
	for i, f := range fields {
		binds := map[*types.TypeParam]types.Type{}
		for tp, t := range saved {
			binds[tp] = t
		}
		types.Unify(h.Elem, f.Type, binds)
		g.fn.inst.binds = binds
		g.fieldRounds[handle] = &fieldRound{field: f, index: i, into: cv.name + "." + fieldC(f.Name), made: cv.made}
		g.w("/* field %s */ {", f.Name)
		g.fn.indent++
		g.pushScope(false, "")
		g.genBlockStmts(s.Body.Stmts)
		g.popScope()
		g.fn.indent--
		g.w("}")
	}
	g.fn.inst.binds = saved
	delete(g.fieldRounds, handle)
	out := g.ownedTemp(n, cv.name, consume)
	if cv.owned {
		g.w("%s = 0;", cv.live)
	}
	return out
}

// dropMadeFn returns the function that drops the first fields of a
// struct, as many as it is told were made.
func (g *Gen) dropMadeFn(n *types.Named) string {
	key := "dropmade:" + g.typeKey(n)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_dropmade_" + g.mangle(n))
	g.helpers[key] = name
	ct := g.cType(n)
	fmt.Fprintf(&g.protos, "static void %s(%s *v, dx_size made);\n", name, ct)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static void %s(%s *v, dx_size made) {\n", name, ct)
	for i, f := range n.Underlying().(*types.Struct).Fields {
		if drop := g.dropStmt(g.fieldT(n, f.Type), "(*v)."+fieldC(f.Name)); drop != "" {
			fmt.Fprintf(&sb, "\tif (made > %d) { %s }\n", i, drop)
		}
	}
	sb.WriteString("}\n\n")
	g.funcs.WriteString(sb.String())
	return name
}

// tagOr emits f.tag(KEY) or FALLBACK as what it is for the round's
// field: the tag, a constant, when the field has it, else the fallback
// alone, so that no Option is made and tested for it.
func (g *Gen) tagOr(x *ast.OrExpr, consume bool) (string, bool) {
	var tag func() (string, bool)
	if op := g.info.FieldOps[x.X]; op != nil && op.Op == "tag" {
		if r := g.fieldRounds[op.Handle]; r != nil {
			tag = func() (string, bool) { return r.field.Tag(op.Key) }
		}
	} else if op := g.info.VariantOps[x.X]; op != nil && op.Op == "tag" {
		if r := g.variantRounds[op.Handle]; r != nil {
			tag = func() (string, bool) { return r.variant.Tag(op.Key) }
		}
	}
	if tag == nil {
		return "", false
	}
	if v, ok := tag(); ok {
		return g.stringLit(v), true
	}
	if _, leaves := x.Fallback.(*ast.ControlExpr); leaves {
		return "", false
	}
	return g.genExpr(x.Fallback, consume), true
}
