package cgen

import (
	"fmt"

	"github.com/poolpOrg/deoxlang/internal/ast"
	"github.com/poolpOrg/deoxlang/internal/checker"
	"github.com/poolpOrg/deoxlang/internal/types"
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
		binds[h.Elem] = f.Type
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
	}
	return fmt.Sprintf("%s.%s", g.genExpr(op.Arg, false), fieldC(r.field.Name))
}
