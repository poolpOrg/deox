package cgen

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// A batch of tests (deox test's DEOX_TEST_BATCH, internal/testrun's
// batch.go) runs a package's tests one after another in one process,
// where each used to start from the initialisers. A package-level let
// mut of a package the tests import is set back to its first value
// before each test, as a process of its own would find it, when that
// value is a constant number, bool or rune, or the zero value of an
// array of them: std/log's level and stamps, internal/frames' buffer
// (#2263). The test main does it (dx_batch_reset), between tests, in
// the hosted runtime alone: a page has no batch. Any other binding of
// an imported package that can change keeps the tests a process each
// (testrun's batchRefusal), as one of the package's own does.

// BatchResets is the package-level let muts of the packages the tests
// of info import, the package under test left out, that the batch sets
// back before each test, in the order the packages load.
func BatchResets(info *checker.Info) []*types.Var {
	if len(info.Packages) == 0 {
		return nil
	}
	g := newGen(info)
	own := info.Packages[len(info.Packages)-1]
	var vs []*types.Var
	for _, p := range info.Packages {
		if p == own {
			continue
		}
		for _, d := range info.Decls[p] {
			if d.Var != nil && d.Var.Mutable {
				if _, ok := g.batchReset(d.Var); ok {
					vs = append(vs, d.Var)
				}
			}
		}
	}
	return vs
}

// batchReset is the first value v is set back to before each test of a
// batch, nil for an array's zero value; ok false when v cannot be: its
// initialiser is no constant, or its type is not a number, a bool or a
// rune or an array of them, or a host may read it (@export, @section).
func (g *Gen) batchReset(v *types.Var) (c *constVal, ok bool) {
	vd := g.valueDecl(v)
	if vd == nil || vd.Value == nil || !vd.Mutable || hasAttrNamed(vd.Attrs, "section") || hasAttrNamed(vd.Attrs, "export") {
		return nil, false
	}
	switch t := v.Type.(type) {
	case *types.Basic:
		if t.Kind == types.String {
			return nil, false
		}
		c := g.constGlobal(v)
		if c == nil || (c.kind != constInt && c.kind != constFloat && c.kind != constBool) {
			return nil, false
		}
		return c, true
	case *types.Array:
		e, isBasic := t.Elem.(*types.Basic)
		if !isBasic || e.Kind == types.String {
			return nil, false
		}
		if lit, isLit := vd.Value.(*ast.ArrayLit); isLit && len(lit.Elems) == 0 {
			return nil, true
		}
	}
	return nil, false
}

// emitBatchReset defines dx_batch_reset, which the hosted test main
// hands to dx_test_batch: it sets each of BatchResets back. Emitted
// with the unit's functions, before its declarations are written, so
// that the externs it names are among them.
func (g *Gen) emitBatchReset() {
	if g.info.Target.FreeRuntime() {
		return
	}
	g.funcs.WriteString("\nstatic void dx_batch_reset(void) {\n")
	for _, v := range BatchResets(g.info) {
		c, _ := g.batchReset(v)
		cv := g.globalVar(v)
		if cv == nil {
			continue
		}
		if c == nil {
			fmt.Fprintf(&g.funcs, "\tmemset(&%s, 0, sizeof %s);\n", cv.name, cv.name)
		} else {
			fmt.Fprintf(&g.funcs, "\t%s = %s;\n", cv.name, g.constInit(c))
		}
	}
	g.funcs.WriteString("}\n")
}
