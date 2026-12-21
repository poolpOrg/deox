package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// settleInPlace decides, once fs's body has been checked and its
// borrows are final, which of its lets the backends may bind where their
// value lies (Info.InPlace, #1775, #1776). It is the one place this is
// decided: both backends read it, and deox explain says where such a
// value lies (#608 step 15). What depends on an instance, the value's
// triviality and its size, is left to them.
//
// Each let's entry is set or deleted here, never left as it was. A body
// is checked again only by checkBody's loop (infer.go), after a bound, a
// mode or a lent result is learned, and before that its first check is
// undone (rollback): clearMarks removes every entry of a map of Info
// keyed by the body's syntax nodes, InPlace's among them, since it is
// keyed by the let's pattern. Each check binds new Vars as well
// (letStmt's types.NewVar). The REPL and the language server check
// afresh each time, with a new Info.
func (c *Checker) settleInPlace(fs *funcState) {
	for _, s := range fs.lets {
		bp, ok := s.Pattern.(*ast.BindPat)
		if !ok {
			continue
		}
		delete(c.info.InPlace, bp)
		v := c.info.Defs[bp]
		if v == nil || !v.Borrowed || c.exitNamed[v] || c.capturedVars[v] {
			continue
		}
		if recv := c.listGetPlace(v, s.Value); recv != nil {
			c.info.InPlace[bp] = InPlace{Place: recv, ListGet: true}
			continue
		}
		if c.localPlace(s.Value, v.Depth) {
			c.info.InPlace[bp] = InPlace{Place: s.Value}
		}
	}
}

// listGetPlace is the List of a let's value that is `l.get(i) or <a
// jump>`, l a place under a local of the let's function, the builtin
// get with no handle on the way, and nothing copied: the element is
// bound where it lies (#1776). nil for any other value.
func (c *Checker) listGetPlace(v *types.Var, value ast.Expr) ast.Expr {
	or, ok := unparen(value).(*ast.OrExpr)
	if !ok || c.info.ValueCopies[value] || c.info.ValueCopies[or] {
		return nil
	}
	if _, jump := or.Fallback.(*ast.ControlExpr); !jump && !isNever(c.info.Types[or.Fallback]) {
		return nil
	}
	call, ok := unparen(or.X).(*ast.CallExpr)
	if !ok {
		return nil
	}
	ci := c.info.Calls[call]
	if ci == nil || len(ci.Args) != 1 || ci.Kind != CallMethod || ci.Fn == nil || !ci.Fn.Builtin || ci.Fn.Name() != "get" || ci.Derefs != 0 || ci.Recv == nil {
		return nil
	}
	if u, ok := types.Underlying(c.info.Types[ci.Recv]).(*types.Opaque); !ok || u.Name != "List" {
		return nil
	}
	if !c.localPlace(ci.Recv, v.Depth) {
		return nil
	}
	return ci.Recv
}

// localPlace reports whether e is a place under a local or a parameter
// of the function at depth, through fields and the elements of arrays
// and Lists alone: no global, which a callee may change where this
// function's checker does not see, no variable captured from an outer
// function, no handle and no raw pointer.
func (c *Checker) localPlace(e ast.Expr, depth int) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.Ident:
			u, ok := c.info.Uses[x].(*types.Var)
			return ok && u != nil && u.Pkg == nil && u.Depth == depth
		case *ast.SelectorExpr:
			sel := c.info.Selections[x]
			if sel == nil || sel.Kind != SelField || sel.Bits != nil || sel.Raw || sel.Derefs != 0 {
				return false
			}
			e = x.X
		case *ast.IndexExpr:
			if c.info.IndexMuts[x] != nil || c.info.OpCalls[x] != nil {
				return false
			}
			if _, ok := x.Index[0].(*ast.RangeExpr); ok {
				return false
			}
			switch u := types.Underlying(c.info.Types[x.X]).(type) {
			case *types.Array:
			case *types.Opaque:
				if u.Name != "List" {
					return false
				}
			default:
				return false
			}
			e = x.X
		default:
			return false
		}
	}
}
