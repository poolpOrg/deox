package checker

import (
	"reflect"
	"sort"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A closure that outlives the call it is made in keeps its own copy of
// each copyable variable it captures (SPEC §2.9, "Closures"): what it
// changes in that copy is not seen outside it. That is the rule, and
// a closure may keep state so on purpose, a counter or a slot it takes
// a value out of once. The trap is the shape that reads as if the
// outer variable changed (#1416): the closure changes its copy, and
// the code around it reads the variable after the closure is made,
// where the change never shows. Five browser-test pages collected
// their failures so, and could never fail. That shape is refused; the
// other closures that change a copy get a note, "captures a copy of
// x", in deox explain and the editor.

// changedCopies are the captures an escaping closure changes in its
// own copy, by name: copyable values it neither borrows from the
// frame (a scope's task) nor moves.
func changedCopies(ci *ClosureInfo) []*types.Var {
	if ci == nil || !ci.Escapes {
		return nil
	}
	var out []*types.Var
	for v := range ci.mutated {
		if ci.ByRef[v] {
			continue
		}
		if ci.Copies[v] || (types.IsTrivial(v.Type) && !isView(v.Type)) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pos().Offset < out[j].Pos().Offset })
	return out
}

// litEnd is the offset of the last thing in a closure literal.
func litEnd(lit *ast.FuncLit) int {
	if lit.Body != nil {
		return lit.Body.End.Offset
	}
	end := lit.At.Offset
	walkAST(reflect.ValueOf(lit.Expr), func(n any) {
		if p, ok := n.(interface{ Pos() token.Pos }); ok && p.Pos().Offset > end {
			end = p.Pos().Offset
		}
	})
	return end
}

// closureCopyTraps refuses, in a function's body, each escaping
// closure that changes its copy of a variable the code outside reads
// after the closure: a read inside another closure, which has a copy
// of its own, does not count, nor does an assignment of the whole.
func (c *Checker) closureCopyTraps(body *ast.Block) {
	type span struct {
		lit      *ast.FuncLit
		from, to int
	}
	var lits []span
	var ids []*ast.Ident
	assigned := map[*ast.Ident]bool{}
	walkAST(reflect.ValueOf(body), func(n any) {
		switch x := n.(type) {
		case *ast.FuncLit:
			lits = append(lits, span{x, x.At.Offset, litEnd(x)})
		case *ast.Ident:
			ids = append(ids, x)
		case *ast.AssignStmt:
			if id, ok := x.LHS.(*ast.Ident); ok && x.Op == token.ASSIGN {
				assigned[id] = true
			}
		}
	})
	if len(lits) == 0 {
		return
	}
	// inOther reports whether at lies in a closure that v is not
	// declared in, whose reads are of its own copy.
	inOther := func(at int, v *types.Var) bool {
		for _, l := range lits {
			if at >= l.from && at <= l.to && !(v.Pos().Offset >= l.from && v.Pos().Offset <= l.to) {
				return true
			}
		}
		return false
	}
	for _, l := range lits {
		for _, v := range changedCopies(c.info.Closures[l.lit]) {
			read := token.Pos{}
			for _, id := range ids {
				if c.info.Uses[id] != types.Object(v) || assigned[id] || id.At.Offset <= l.to || inOther(id.At.Offset, v) {
					continue
				}
				if !read.IsValid() || id.At.Offset < read.Offset {
					read = id.At
				}
			}
			if !read.IsValid() {
				continue
			}
			c.errorf(l.lit.At, "%s is changed inside this closure, which keeps its own copy of it (the closure is stored, not passed to a borrowed parameter), and read at line %d after it, where the change is not seen; pass the closure where it is called (a borrowed fn parameter), keep the state in a ref mut value both read, or have the closure return what it computes", v.Name(), read.Line)
		}
	}
}
