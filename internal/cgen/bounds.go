package cgen

import "github.com/poolpOrg/deox/internal/ast"

// indexProven reports whether the checker proved the index of x within
// its collection (internal/checker/bounds.go, SPEC §2.6): the check is
// left out. Both backends ask it.
func (g *Gen) indexProven(x *ast.IndexExpr) bool {
	return g.info.InBounds[x]
}
