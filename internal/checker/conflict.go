package checker

import (
	"reflect"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/token"
	"github.com/poolpOrg/aljunalang/internal/types"
)

// pathRoot follows a place expression down to the variable it is rooted
// at: through parentheses, fields, elements and a leading &. interior
// says the path goes through an element or a call, so the storage it
// names lives inside a collection that a mutation of the root may move
// or free; indices are the index expressions met on the way.
func (c *Checker) pathRoot(e ast.Expr) (v *types.Var, interior bool, indices []ast.Expr) {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.UnaryExpr:
			if x.Op != token.AND {
				return nil, interior, indices
			}
			e = x.X
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			interior = true
			indices = append(indices, x.Index...)
			e = x.X
		case *ast.CallExpr:
			// A borrow returned by a method derives from its receiver.
			ci := c.info.Calls[x]
			if ci == nil || ci.Recv == nil {
				return nil, interior, indices
			}
			interior = true
			e = ci.Recv
		case *ast.Ident:
			v, _ = c.info.Uses[x].(*types.Var)
			return v, interior, indices
		default:
			return nil, interior, indices
		}
	}
}

// mutationOf looks inside e for something that changes v or what v
// holds: a mutable borrow &v..., a call of an inout or own method on a
// path from v, a move of v into an own parameter, an assignment through
// v. It returns where.
func (c *Checker) mutationOf(e ast.Expr, v *types.Var) (token.Pos, bool) {
	var at token.Pos
	found := false
	hit := func(pos token.Pos) {
		if !found {
			at, found = pos, true
		}
	}
	rooted := func(x ast.Expr) bool {
		r, _, _ := c.pathRoot(x)
		return r == v
	}
	walkAST(reflect.ValueOf(e), func(n any) {
		switch x := n.(type) {
		case *ast.UnaryExpr:
			if x.Op == token.AND && rooted(x.X) {
				hit(x.At)
			}
		case *ast.CallExpr:
			ci := c.info.Calls[x]
			if ci == nil || ci.Sig == nil {
				return
			}
			if ci.Recv != nil && ci.Sig.Recv != nil && ci.Sig.Recv.Mode != ast.Borrow && rooted(ci.Recv) {
				hit(x.At)
			}
			for i, a := range ci.Args {
				if a == nil || i >= len(ci.Sig.Params) || ci.Sig.Params[i].Mode != ast.Own {
					continue
				}
				if types.IsTrivial(ci.Sig.Params[i].Type) {
					continue
				}
				if _, isCall := a.(*ast.CallExpr); !isCall && rooted(a) {
					hit(a.Pos())
				}
			}
		case *ast.AssignStmt:
			if rooted(x.LHS) {
				hit(x.At)
			}
		}
	})
	return at, found
}

// walkAST visits every node reachable from v, in source order.
func walkAST(v reflect.Value, visit func(any)) {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			return
		}
		if v.Kind() == reflect.Ptr && v.Elem().Kind() == reflect.Struct {
			visit(v.Interface())
		}
		walkAST(v.Elem(), visit)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			walkAST(v.Field(i), visit)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			walkAST(v.Index(i), visit)
		}
	}
}

// callUse is one operand of a call that reaches a variable: the
// receiver or an argument.
type callUse struct {
	expr    ast.Expr
	mut     bool
	borrows bool // the operand is, or borrows from, a variable
}

// checkNestedConflicts refuses a call in which one operand borrows from
// a variable and another operand changes that variable on the way: a
// closure that touches m passed to a method holding m by inout, or
// xs[0].push(grow(&xs)), where the element's address is taken before
// grow moves the elements. A mutable borrow of a plain variable or
// field path may still be mutated by the arguments, which are evaluated
// before the call: xs.push(xs.pop() or 0).
func (c *Checker) checkNestedConflicts(uses []callUse) {
	for i, a := range uses {
		if !a.borrows {
			continue
		}
		v, interior, indices := c.pathRoot(a.expr)
		if v == nil {
			continue
		}
		report := func(pos token.Pos, inClosure bool) {
			if inClosure {
				c.errorf(pos, "this closure uses %s, which the call holds by inout while the closure runs; pass what the closure needs as an argument, or read it into a variable first", v.Name())
				return
			}
			c.errorf(pos, "%s is changed here while another operand of the same call borrows from it; evaluate this into a variable first", v.Name())
		}
		for _, ix := range indices {
			if pos, ok := c.mutationOf(ix, v); ok {
				report(pos, false)
				return
			}
		}
		for j, b := range uses {
			if i == j {
				continue
			}
			if a.mut {
				if pos, ok := c.closureUse(b.expr, v); ok {
					report(pos, true)
					return
				}
				if !interior {
					continue
				}
			}
			if pos, ok := c.mutationOf(b.expr, v); ok {
				report(pos, false)
				return
			}
		}
	}
}

// closureUse finds a closure inside e that captures v, and returns
// where the closure uses it.
func (c *Checker) closureUse(e ast.Expr, v *types.Var) (token.Pos, bool) {
	var at token.Pos
	found := false
	walkAST(reflect.ValueOf(e), func(n any) {
		lit, ok := n.(*ast.FuncLit)
		if !ok || found {
			return
		}
		ci := c.info.Closures[lit]
		if ci == nil {
			return
		}
		for _, cv := range ci.Captures {
			if cv != v {
				continue
			}
			at, found = lit.At, true
			first := true
			walkAST(reflect.ValueOf(lit), func(n any) {
				if id, ok := n.(*ast.Ident); ok && first && c.info.Uses[id] == types.Object(v) {
					at, first = id.At, false
				}
			})
		}
	})
	return at, found
}
