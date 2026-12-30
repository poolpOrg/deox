package checker

import (
	"reflect"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// pathPlace follows a place expression down to the variable it is rooted
// at, through parentheses, fields, elements and a leading &, and returns
// the place it names: the variable and the fields selected under it, up
// to the first element or call, which end the static path, with the
// number of counted handles gone through (SPEC §2.9). interior says the path goes through an element or a
// call, so the storage it names lives inside a collection that a
// mutation of the root may move or free; indices are the index
// expressions met on the way. ok is false when e is not rooted at a
// variable.
func (c *Checker) pathPlace(e ast.Expr) (p borrowPlace, interior bool, indices []ast.Expr, ok bool) {
	var fields []string // outermost last while walking in; reversed below
	end := func() {
		fields = fields[:0]
		p.closed = true
	}
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.UnaryExpr:
			if x.Op != token.AND {
				return p, interior, indices, false
			}
			e = x.X
		case *ast.SelectorExpr:
			if sel := c.info.Selections[x]; sel != nil && sel.Kind == SelField {
				if sel.Derefs > 0 {
					p.depth++ // inside the object behind the handle
				}
				fields = append(fields, x.Sel)
			}
			e = x.X
		case *ast.IndexExpr:
			interior = true
			indices = append(indices, x.Index...)
			end()
			e = x.X
		case *ast.CallExpr:
			// A borrow returned by a method derives from its receiver.
			ci := c.info.Calls[x]
			if ci == nil || ci.Recv == nil {
				return p, interior, indices, false
			}
			interior = true
			end()
			if ci.Derefs > 0 {
				p.depth++
			}
			p.deep = true
			e = ci.Recv
		case *ast.Ident:
			v, isVar := c.info.Uses[x].(*types.Var)
			if !isVar {
				return p, interior, indices, false
			}
			p.root = v
			for i := len(fields) - 1; i >= 0; i-- {
				p.path = append(p.path, fields[i])
			}
			return p, interior, indices, true
		default:
			return p, interior, indices, false
		}
	}
}

// mutationOf looks inside e for something that changes one of places or
// what it holds: a mutable borrow &p..., a call of a mut or own
// method on a path that overlaps it, a move into an own parameter, an
// assignment through it. It returns where, and the place changed.
func (c *Checker) mutationOf(e ast.Expr, places []borrowPlace) (token.Pos, borrowPlace, bool) {
	var at token.Pos
	var what borrowPlace
	found := false
	check := func(x ast.Expr, pos token.Pos, through bool) {
		if found {
			return
		}
		q, _, _, ok := c.pathPlace(x)
		if !ok {
			return
		}
		if through {
			q.depth++
		}
		for _, p := range places {
			if q.disturbs(p) {
				at, what, found = pos, p, true
				return
			}
		}
	}
	walkAST(reflect.ValueOf(e), func(n any) {
		switch x := n.(type) {
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				check(x.X, x.At, false)
			}
		case *ast.CallExpr:
			ci := c.info.Calls[x]
			if ci == nil || ci.Sig == nil {
				return
			}
			if ci.Recv != nil && ci.Sig.Recv != nil && ci.Sig.Recv.Mode != ast.Borrow {
				check(ci.Recv, x.At, ci.Derefs > 0)
			}
			for i, a := range ci.Args {
				if a == nil || i >= len(ci.Sig.Params) {
					continue
				}
				if isMutHandle(ci.Sig.Params[i].Type) && ci.Sig.Params[i].Mode != ast.Mut {
					// A ref mut handle given to the callee: it may
					// change the object behind it, and so whatever
					// was read through that handle.
					if q, _, _, ok := c.pathPlace(a); ok && !found {
						for _, p := range places {
							if (p.depth > q.depth || p.deep) && p.conflicts(q) {
								at, what, found = a.Pos(), p, true
								break
							}
						}
					}
				}
				if ci.Sig.Params[i].Mode != ast.Own {
					continue
				}
				if types.IsTrivial(ci.Sig.Params[i].Type) {
					continue
				}
				if _, isCall := a.(*ast.CallExpr); !isCall {
					check(a, a.Pos(), false)
				}
			}
		case *ast.AssignStmt:
			check(x.LHS, x.At, false)
		}
	})
	return at, what, found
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
	borrows bool          // the operand is, or borrows from, a variable
	places  []borrowPlace // the places it borrows, when the operand knows them
}

// checkNestedConflicts refuses a call in which one operand borrows from
// a place and another operand changes a place that overlaps it on the
// way: a closure that touches m passed to a method holding m by mut,
// or xs[0].push(grow(&xs)), where the element's address is taken before
// grow moves the elements. A mutable borrow of a plain variable or
// field path may still be mutated by the arguments, which are evaluated
// before the call: xs.push(xs.pop() or 0). Sibling fields do not
// overlap: f(x.a, grow(&x.b)) is allowed. A closure uses what it
// captures whole. It reports at most one fault and says whether it did.
func (c *Checker) checkNestedConflicts(uses []callUse) bool {
	for i, a := range uses {
		if !a.borrows {
			continue
		}
		p, interior, indices, ok := c.pathPlace(a.expr)
		places := a.places
		if ok && places == nil {
			places = c.resolve(p)
		}
		if len(places) == 0 {
			continue
		}
		changed := func(pos token.Pos, q borrowPlace) {
			c.errorf(pos, "%s is changed here while another operand of the same call borrows from it; evaluate this into a variable first", q.root.Name())
		}
		// An index that changes what it indexes is refused where the
		// index expression is checked (checkHeldAcross).
		_ = indices
		for j, b := range uses {
			if i == j {
				continue
			}
			if a.mut {
				for _, q := range places {
					if pos, ok := c.closureUse(b.expr, q.root); ok {
						c.errorf(pos, "this closure uses %s, which the call holds by mut while the closure runs; pass what the closure needs as an argument, or read it into a variable first", q.root.Name())
						return true
					}
				}
				if !interior {
					continue
				}
			}
			if pos, q, ok := c.mutationOf(b.expr, places); ok {
				changed(pos, q)
				return true
			}
		}
	}
	return false
}

// checkHeldAcross refuses an expression in which an operand that is
// read where it lies (a borrow, a slice, or a variable that the
// operation only looks at) is followed by an operand that changes or
// moves a place the first one reads from: xs[0] == take_all(&xs).
// Operands are evaluated left to right (SPEC §2.9), so the first is
// still needed, by the comparison or the concatenation, after the
// second has run. An operand that changes a place before a later one
// reads it is in order and is not refused. what names the operand that
// is held: "the left operand", "the collection being indexed".
func (c *Checker) checkHeldAcross(first *operand, what string, later ...ast.Expr) {
	if first == nil || first.mode != value || first.typ == nil {
		return
	}
	if copiedWhereRead(first.typ) {
		return // a number, a bool, a raw pointer: copied where it was evaluated
	}
	places := c.placesOf(first)
	if len(places) == 0 {
		return
	}
	for _, e := range later {
		if e == nil {
			continue
		}
		if pos, q, ok := c.mutationOf(e, places); ok {
			c.errorf(pos, "%s is changed here while %s, evaluated before it, still reads from it; evaluate one of the two into a variable first", q.root.Name(), what)
			return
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
		uses := isPackageVar(v)
		for _, cv := range ci.Captures {
			if cv == v {
				uses = true
			}
		}
		if !uses {
			return
		}
		// A local is a capture of the closure; a package-level variable
		// is none, as the closure names it where it lies, and is a use
		// only where it is named (#2324).
		first := true
		walkAST(reflect.ValueOf(lit), func(n any) {
			if id, ok := n.(*ast.Ident); ok && first && c.info.Uses[id] == types.Object(v) {
				at, first = id.At, false
			}
		})
		if !first {
			found = true
		} else if !isPackageVar(v) {
			at, found = lit.At, true
		}
	})
	return at, found
}

// isPackageVar says whether v is a package-level variable: one any
// function reaches by name, which a closure never captures.
func isPackageVar(v *types.Var) bool {
	return v != nil && !v.IsParam && v.Depth == 0 && v.Pkg != nil
}
