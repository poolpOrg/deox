package checker

import (
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// @clones (docs/simd.md, step 9): a function compiled for the baseline
// and for each x86-64 level named, the one a call runs chosen before
// main from what the CPU has. On another architecture the function is
// compiled once, so that the same source builds everywhere.

// cloneLevels are the levels @clones takes, in order.
var cloneLevels = []string{"x86-64-v2", "x86-64-v3", "x86-64-v4"}

// checkClonesAttr reads d's @clones and records its levels.
func (c *Checker) checkClonesAttr(d *ast.FuncDecl, fo *types.Func) {
	var a *ast.Attr
	for _, x := range d.Attrs {
		if x.Name == "clones" {
			a = x
		}
	}
	if a == nil {
		return
	}
	levels := strings.Join(cloneLevels, ", ")
	if len(a.Args) == 0 {
		c.errorf(a.At, "@clones names the x86-64 levels %s is compiled for beside the baseline, as strings: @clones(\"x86-64-v3\"); the levels are %s", d.Name, levels)
		return
	}
	ok := true
	var got []string
	for _, x := range a.Args {
		lit, isLit := x.(*ast.BasicLit)
		if !isLit || lit.Kind != token.STRING {
			c.errorf(x.Pos(), "@clones names levels as string literals: @clones(\"x86-64-v3\")")
			ok = false
			continue
		}
		name := strings.Trim(lit.Lit, `"`)
		switch {
		case !contains(cloneLevels, name):
			c.errorf(x.Pos(), "%q is not an x86-64 level; @clones takes %s", name, levels)
			ok = false
		case contains(got, name):
			c.errorf(x.Pos(), "%s is named twice; remove one", name)
			ok = false
		}
		got = append(got, name)
	}
	for _, x := range d.Attrs {
		switch x.Name {
		case "inline":
			c.errorf(x.At, "@inline and @clones: a clone is compiled for a CPU its callers may not assume, and cannot be inlined into them; remove @inline")
			ok = false
		case "cpu":
			c.errorf(x.At, "@cpu and @clones: a @cpu function is compiled for its features alone; clone a function that calls it instead")
			ok = false
		case "kernel":
			c.errorf(x.At, "@kernel and @clones: a kernel runs on a device, not on the CPU; remove @clones")
			ok = false
		}
	}
	if d.Extern != "" || d.Body == nil {
		c.errorf(a.At, "@clones is for a function with a body, and %s has none", d.Name)
		ok = false
	}
	if ok {
		c.info.Clones[fo] = got
	}
}
