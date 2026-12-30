package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// A batch of tests (deox test's DEOX_TEST_BATCH, internal/testrun's
// batch.go) runs a package's tests one after another in one process,
// where each used to start from the initialisers. A package-level let
// mut of a package the tests import is, at the start of each test, what
// the initialisers left in it, as a process of its own finds it: the
// test main copies it once, when the batch starts and every initialiser
// has run, and copies it back before each test after the first (#2263).
// That is any number, bool or rune, or an array or struct of them,
// whatever its initialiser, and whatever another initialiser stored
// into it (main's review): std/log's level and stamps,
// internal/frames' buffer. The copies are the hosted test main's alone
// (dx_batch_reset): a page has no batch. Any other binding of an
// imported package that can change, a raw pointer, a value @export or
// @section gives a host, or one that holds a secret, which a copy would
// leave unwiped, keeps the tests a process each, as before the batch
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
			if d.Var != nil && d.Var.Mutable && g.batchReset(d.Var) {
				vs = append(vs, d.Var)
			}
		}
	}
	return vs
}

// batchReset says whether the batch sets v back: a let mut of a value
// copied as its bytes (snapshotable), that no host shares (@export,
// @section), which may write it between tests.
func (g *Gen) batchReset(v *types.Var) bool {
	vd := g.valueDecl(v)
	if vd == nil || !vd.Mutable || hasAttrNamed(vd.Attrs, "section") || hasAttrNamed(vd.Attrs, "export") {
		return false
	}
	// A value that holds a secret is not copied aside: the copy would sit
	// in the batch's static storage, which nothing wipes (the leader's
	// review of #2263). Its package's tests keep a process each.
	if types.HoldsSecret(v.Type) || types.StoresSecret(v.Type) {
		return false
	}
	return snapshotable(v.Type)
}

// snapshotable says whether a value of t is what its bytes say, so that
// copying them back restores it: a number, a bool or a rune, named or
// not, or an array or a struct of them. A raw pointer is not, what it
// points at may have changed; nor a string or bytes, a counted buffer.
func snapshotable(t types.Type) bool {
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		// A number, a bool or a rune: a string or bytes is a counted
		// buffer, whose handle copied back would point at one a test may
		// have dropped (values' review of #2263).
		return u.IsNumeric() || u.Kind == types.Bool || u.Kind == types.Rune
	case *types.Array:
		return snapshotable(u.Elem)
	case *types.Struct:
		for _, f := range u.Fields {
			if !snapshotable(f.Type) {
				return false
			}
		}
		return true
	}
	return false
}

// emitBatchReset defines dx_batch_reset, which the hosted test main
// hands to dx_test_batch: called with 0 when the batch starts, it copies
// each of BatchResets aside; with 1, before each later test, it copies
// them back. Emitted with the unit's functions, before its declarations
// are written, so that the externs it names are among them.
func (g *Gen) emitBatchReset() {
	if g.info.Target.FreeRuntime() {
		return
	}
	var saves, restores strings.Builder
	for i, v := range BatchResets(g.info) {
		cv := g.globalVar(v)
		if cv == nil {
			continue
		}
		fmt.Fprintf(&g.funcs, "static __typeof__(%s) dx_batch_saved_%d;\n", cv.name, i)
		fmt.Fprintf(&saves, "\t\tmemcpy(&dx_batch_saved_%d, &%s, sizeof dx_batch_saved_%d);\n", i, cv.name, i)
		fmt.Fprintf(&restores, "\t\tmemcpy(&%s, &dx_batch_saved_%d, sizeof dx_batch_saved_%d);\n", cv.name, i, i)
	}
	g.funcs.WriteString("\nstatic void dx_batch_reset(int restore) {\n")
	if saves.Len() > 0 {
		g.funcs.WriteString("\tif (restore) {\n" + restores.String() + "\t} else {\n" + saves.String() + "\t}\n")
	} else {
		g.funcs.WriteString("\t(void)restore;\n")
	}
	g.funcs.WriteString("}\n")
}
