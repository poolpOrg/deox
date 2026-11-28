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
}

func (g *Gen) genFieldsFor(s *ast.ForStmt, ii *checker.IterInfo) {
	h := ii.Elem.(*types.FieldHandle)
	of := g.subst(h.Of)
	fields, ok := types.VisibleFields(of, h.Of.FieldsBound().Pkg)
	if !ok {
		g.errorf("internal: fields[%s] of %s, which is not a struct", h.Of.Name, of)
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
		if tp, ok := h.Elem.(*types.TypeParam); ok {
			binds[tp] = f.Type
		}
		g.fn.inst.binds = binds
		g.fieldRounds[handle] = &fieldRound{field: f, index: i}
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
	return fmt.Sprintf("%s.%s", g.genExpr(op.Arg, false), fieldC(r.field.Name))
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
	arm, ta := x.Arms[pick], mi.Arms[pick]
	saved := g.fn.inst.binds
	if tp, ok := ta.Elem.(*types.TypeParam); ok {
		binds := map[*types.TypeParam]types.Type{}
		for k, v := range saved {
			binds[k] = v
		}
		binds[tp] = ft
		g.fn.inst.binds = binds
	}
	defer func() { g.fn.inst.binds = saved }()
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
	g.w("/* %s: %s */ {", r.field.Name, ft)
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
			g.genExpr(arm.Body, true)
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
// literal built into it, and the pointer, which is what borrow T is.
func (g *Gen) genArenaMake(x *ast.CallExpr, am *checker.ArenaMake) string {
	sel := x.Fun.(*ast.SelectorExpr)
	ct := g.cType(am.Type)
	a := g.genExpr(sel.X, false)
	p := g.tmp("an")
	g.w("%s *%s = (%s *)dx_arena_alloc((dx_arena *)(uintptr_t)%s.%s, sizeof(%s), _Alignof(%s));", ct, p, ct, a, fieldC("raw"), ct, ct)
	g.w("*%s = %s;", p, g.genExpr(x.Args[0].Value, true))
	return p
}

// staticFunc returns the function T.name stands for in this instance,
// T a type parameter whose interface bound asks for fn Self.name: the
// one the type T is bound to declares, with the type's arguments.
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

// genFill emits T{ for f in fields[T] { ... } }: a local for each
// field, declared first and dropped as any local is on an exit, so a
// failure part way drops the fields already made; the body unrolled, a
// round a field, its f: value storing into the round's local; and the
// literal made of the locals, which it takes.
func (g *Gen) genFill(x *ast.StructLit, consume bool) string {
	s := x.Fill
	h := g.info.Iters[s].Elem.(*types.FieldHandle)
	n, ok := g.subst(h.Of).(*types.Named)
	var st *types.Struct
	if ok {
		st, _ = n.Underlying().(*types.Struct)
	}
	if st == nil {
		g.errorf("internal: a literal filled by fields[%s] of %s, which is not a struct", h.Of.Name, g.subst(h.Of))
		return "0"
	}
	handle := g.info.Defs[s.Pattern]
	if g.fieldRounds == nil {
		g.fieldRounds = map[*types.Var]*fieldRound{}
	}
	locals := make([]*cvar, len(st.Fields))
	for i, f := range st.Fields {
		cv := g.newLocal(types.NewVar(f.Name, s.At, f.Type), f.Type)
		g.declLocal(cv, "")
		if cv.owned {
			g.w("%s = 0;", cv.live)
			g.addCleanup(cleanup{v: cv})
		}
		locals[i] = cv
	}
	saved := g.fn.inst.binds
	for i, f := range st.Fields {
		binds := map[*types.TypeParam]types.Type{}
		for tp, t := range saved {
			binds[tp] = t
		}
		if tp, ok := h.Elem.(*types.TypeParam); ok {
			binds[tp] = f.Type
		}
		g.fn.inst.binds = binds
		g.fieldRounds[handle] = &fieldRound{field: f, index: i, fill: locals[i]}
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
	var parts []string
	for i, f := range st.Fields {
		parts = append(parts, fmt.Sprintf(".%s = %s", fieldC(f.Name), locals[i].name))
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
	if r == nil || r.fill == nil {
		g.errorf("internal: %s: value outside the round of its loop", s.Name)
		return
	}
	cv := r.fill
	g.w("%s = %s;", cv.name, g.coerce(g.genExprHint(s.Value, cv.typ, true), g.typeOf(s.Value), cv.typ))
	if cv.owned {
		g.w("%s = 1;", cv.live)
	}
}
