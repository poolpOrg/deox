package checker

import (
	"reflect"
	"sort"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/token"
	"github.com/poolpOrg/aljunalang/internal/types"
)

// A borrow made for one operation (SPEC §2.9).
//
// An argument of a call, an operand of an operator, a collection being
// indexed: a borrow read through a ref mut handle that no binding keeps
// lives until the operation that uses it is done, and the code that
// runs meanwhile, the callee and the operands evaluated after it, may
// change the object through another handle. The static rules cannot
// see that handle, so the borrow counts itself in the box for the
// operation, like a kept one for its scope, and the change traps.
//
// Counting every `f(h.name)` would tax code that is safe by
// construction. The count is taken only when that code could reach a
// ref mut handle to an object of the same kind: through another
// operand, through the borrowed value itself, through what a closure
// mentions, through a package-level value. That is decided by type
// (reach.go).

// xlChange is one change made through a ref mut handle: the nodes
// whose Info.XlHeld it checks, the handle's place and the kind of box.
type xlChange struct {
	nodes []ast.Expr
	key   string
	box   string
}

// xlItem is one operand of an operation, as holdOps needs it.
type xlItem struct {
	op   *operand
	expr ast.Expr
	mode ast.Mode   // how the operation takes it
	typ  types.Type // what the operation is handed
	chg  [2]int     // the changes logged while it was checked
	// recv is the box of the object itself, for a receiver that is a
	// ref mut handle looked through.
	recv *xlDeref
	// late says the place is located once the other operands are
	// evaluated: the receiver of an inout method.
	late bool
}

// xlOpHold is what one operation marked, so that it can be taken back.
type xlOpHold struct {
	nodes    []ast.Expr // Info.XlBorrow entries naming the operation
	excl     []ast.Expr // Info.XlExcl entries
	adjusted []ast.Expr // Info.XlHeld entries raised, once per raise
}

// handleBox is the kind of box behind a ref mut handle of type t.
func handleBox(t types.Type) string {
	if r, ok := t.(*types.Ref); ok {
		return boxKey(r.Elem)
	}
	return "*"
}

// copiedWhereRead reports whether an operand of type t is a copy made
// where it is evaluated, in both backends: a number, a bool, a raw
// pointer. A larger value that is trivial to copy may still be handed
// to a callee as a pointer to where it lies, and what the callee then
// sees must not depend on the backend.
func copiedWhereRead(t types.Type) bool {
	if !types.IsTrivial(t) {
		return false
	}
	switch types.Underlying(t).(type) {
	case *types.Basic, *types.Ptr:
		return true
	}
	return false
}

// xlMark is the position in the change log, to bracket the checking of
// one operand.
func (c *Checker) xlMark() int { return len(c.xlChanges) }

// inoutParamRoot reports whether the place e is rooted at an inout
// parameter and reaches through no handle: the caller's variable may
// lie inside any box.
func (c *Checker) inoutParamRoot(e ast.Expr) bool {
	p, _, _, ok := c.pathPlace(e)
	return ok && p.depth == 0 && p.root != nil && p.root.IsParam && p.root.Mode == ast.Inout
}

// runsNoCode reports whether the callee is a builtin that reads its
// receiver and calls nothing: no method of an element, no closure.
func (c *Checker) runsNoCode(callee *operand) bool {
	fn := callee.fn
	if fn == nil || !fn.Builtin || fn.Pkg == nil || fn.Pkg.Name != "prelude" || callee.recv == nil {
		return false
	}
	t := callee.recv.typ
	for {
		r, ok := t.(*types.Ref)
		if !ok {
			break
		}
		t = r.Elem
	}
	switch fn.Name() {
	case "len":
		return true
	case "get":
		return !c.isMap(t)
	}
	return false
}

// reachIn reports whether evaluating e could change a box of the kind
// box through a handle other than the one at key: a change logged
// while e was checked, a value handed to a call that leads to such a
// handle, a closure called, a write through an inout parameter.
func (c *Checker) reachIn(e ast.Expr, box, key string, chg [2]int) bool {
	for _, ch := range c.xlChanges[chg[0]:chg[1]] {
		if ch.box == box && (ch.key == "" || ch.key != key) {
			return true
		}
	}
	found := false
	flows := func(a ast.Expr, t types.Type) {
		if a == nil || found {
			return
		}
		if _, lit := a.(*ast.FuncLit); lit {
			return // its body is looked into where it stands
		}
		if t == nil {
			t = c.info.Types[a]
		}
		if c.reaches(t, box) {
			found = true
		}
	}
	walkAST(reflect.ValueOf(e), func(n any) {
		if found {
			return
		}
		switch x := n.(type) {
		case *ast.UnaryExpr:
			if x.Op == token.AND && c.inoutParamRoot(x.X) {
				found = true
			}
		case *ast.AssignStmt:
			if c.inoutParamRoot(x.LHS) {
				found = true
			}
		case *ast.CallExpr:
			ci := c.info.Calls[x]
			if ci == nil || (ci.Kind != CallFunc && ci.Kind != CallMethod && ci.Kind != CallValue) {
				return
			}
			if ci.Kind == CallValue {
				flows(x.Fun, nil)
			}
			if ci.Recv != nil {
				t := c.info.Types[ci.Recv]
				for i := 0; i < ci.Derefs; i++ {
					if r, ok := t.(*types.Ref); ok {
						t = r.Elem
					}
				}
				flows(ci.Recv, t)
				if ci.Sig != nil && ci.Sig.Recv != nil && ci.Sig.Recv.Mode == ast.Inout && c.inoutParamRoot(ci.Recv) {
					found = true
				}
			}
			for _, a := range ci.Args {
				flows(a, nil)
			}
		}
	})
	return found
}

// xlNeeded reports whether the borrow that operand i of an operation
// read through the box d must count itself there while the operation
// runs. opaque says the callee is a closure; pure, that the operation
// itself runs no code, so that only the operands evaluated after this
// one matter.
func (c *Checker) xlNeeded(i int, d xlDeref, items []xlItem, opaque, pure bool) bool {
	if c.globalReach.has(d.box) || opaque {
		return true
	}
	if !pure && c.reaches(items[i].typ, d.box) {
		return true
	}
	for j, o := range items {
		if j == i || o.op == nil {
			continue
		}
		if items[i].mode == ast.Inout {
			// A place the callee writes through, beside an operand read
			// through what may be another handle to the same object.
			ds := o.op.derefs
			if o.recv != nil {
				ds = append(append([]xlDeref(nil), ds...), *o.recv)
			}
			for _, d2 := range ds {
				if d2.box == d.box && (d2.key == "" || d2.key != d.key) {
					return true
				}
			}
		}
		_, lit := o.expr.(*ast.FuncLit)
		if j > i || (lit && !pure) {
			if c.reachIn(o.expr, d.box, d.key, o.chg) {
				return true
			}
		}
		if pure {
			continue
		}
		if o.mode == ast.Inout {
			for _, ch := range c.xlChanges[o.chg[0]:o.chg[1]] {
				if ch.box == d.box && (ch.key == "" || ch.key != d.key) {
					return true
				}
			}
			if c.inoutParamRoot(o.expr) {
				return true
			}
		}
		if !lit && c.reaches(o.typ, d.box) {
			return true
		}
	}
	return false
}

// holdOps decides, for the operation e whose operands are items in the
// order they are evaluated, which of the borrows it reads through ref
// mut handles count themselves until e has been evaluated, and marks
// them for the backends. A place passed by & is held the same way and,
// for the call itself, exclusively. The changes the checker has proven
// disjoint, made through the same handle place while such a count is
// up, are told to expect it.
func (c *Checker) holdOps(op XlOp, items []xlItem, opaque, pure bool) {
	self := any(op)
	type held struct {
		item int
		d    xlDeref
	}
	var counted []held
	exclItem := map[int]bool{}
	exclKeys := map[string]bool{}
	var hold *xlOpHold
	for i := range items {
		it := &items[i]
		x := it.op
		if x == nil || x.mode != value || it.mode == ast.Own || it.late {
			continue
		}
		if it.mode == ast.Borrow && copiedWhereRead(it.typ) {
			continue
		}
		ds := x.derefs
		if it.recv != nil {
			ds = append(append([]xlDeref(nil), ds...), *it.recv)
		}
		for _, d := range ds {
			mine := false
			for _, b := range d.open {
				if b == self {
					mine = true
				}
			}
			if !mine || !c.xlNeeded(i, d, items, opaque, pure) {
				continue
			}
			if hold == nil {
				hold = &xlOpHold{}
				if c.xlHolds == nil {
					c.xlHolds = map[XlOp]*xlOpHold{}
				}
				c.xlHolds[op] = hold
			}
			c.info.XlBorrow[d.node] = self
			c.info.XlTemps[op.Expr] = true
			hold.nodes = append(hold.nodes, d.node)
			counted = append(counted, held{i, d})
			if it.mode == ast.Inout && d.node == x.xlNode {
				// One exclusive hold per handle place: a second & through
				// the same place is a sibling, and only counts.
				k := d.key + "/" + d.box
				if d.key == "" || !exclKeys[k] {
					exclKeys[k] = true
					c.info.XlExcl[d.node] = true
					hold.excl = append(hold.excl, d.node)
					exclItem[i] = true
				}
			}
		}
	}
	for _, h := range counted {
		if h.d.key == "" {
			// No other use is known to go through the same handle; the
			// exclusive hold of the place itself still finds its own count.
			if exclItem[h.item] && h.d.node == items[h.item].op.xlNode {
				c.info.XlHeld[h.d.node]++
				hold.adjusted = append(hold.adjusted, h.d.node)
			}
			continue
		}
		for j, o := range items {
			// A change sees the count when it runs after the borrow is
			// read: in a later operand, or at the call itself.
			atCall := o.late || exclItem[j]
			if !atCall && j <= h.item {
				continue
			}
			for _, ch := range c.xlChanges[o.chg[0]:o.chg[1]] {
				if ch.key != h.d.key || ch.box != h.d.box {
					continue
				}
				for _, n := range ch.nodes {
					c.info.XlHeld[n]++
					hold.adjusted = append(hold.adjusted, n)
				}
			}
		}
	}
}

// holdCall is holdOps for a call: the receiver and then the arguments,
// in the order they are written.
func (c *Checker) holdCall(e *ast.CallExpr, callee *operand, sig *types.Signature, ops []*operand, bound []ast.Expr, recvChg [2]int, opChg [][2]int) {
	var items []xlItem
	if x := callee.recv; x != nil && sig.Recv != nil && x.mode == value {
		it := xlItem{op: x, expr: x.expr, mode: sig.Recv.Mode, typ: x.typ, chg: recvChg, late: sig.Recv.Mode == ast.Inout}
		if callee.method != nil && callee.method.derefs > 0 {
			// The callee is handed the object, not the handle.
			mut := isMutHandle(x.typ)
			for i := 0; i < callee.method.derefs; i++ {
				if r, ok := it.typ.(*types.Ref); ok {
					it.typ = r.Elem
				}
			}
			if mut && sig.Recv.Mode == ast.Borrow && !callee.method.dynamic {
				it.recv = &xlDeref{node: e, key: c.handleKey(x), slot: c.placesOf(x), box: handleBox(x.typ), open: append([]any(nil), c.xlOpen...)}
			}
		}
		items = append(items, it)
	}
	for _, i := range writtenOrder(bound) {
		if i >= len(ops) || ops[i] == nil || i >= len(sig.Params) {
			continue
		}
		mode := sig.Params[i].Mode
		if ops[i].mutRef {
			mode = ast.Inout
		}
		items = append(items, xlItem{op: ops[i], expr: bound[i], mode: mode, typ: ops[i].typ, chg: opChg[i]})
	}
	// A function value may have captured anything; a named function
	// has its arguments and the package-level values.
	opaque := callee.fn == nil && !sig.Plain
	c.holdOps(XlOp{Expr: e}, items, opaque, c.runsNoCode(callee))
}

// writtenOrder returns the indices of exprs in the order the
// expressions are written: arguments are stored by parameter, and
// named ones may be written in another order.
func writtenOrder(exprs []ast.Expr) []int {
	order := make([]int, 0, len(exprs))
	for i, e := range exprs {
		if e != nil {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(a, b int) bool {
		pa, pb := exprs[order[a]].Pos(), exprs[order[b]].Pos()
		if pa.Line != pb.Line {
			return pa.Line < pb.Line
		}
		return pa.Col < pb.Col
	})
	return order
}

// unholdPlace takes back what the index operations on the way to the
// place e marked: the place is about to be changed, so its collection
// was located to be written and no borrow of it is read afterwards.
func (c *Checker) unholdPlace(e ast.Expr) {
	for e != nil {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			if h := c.xlHolds[XlOp{Expr: x}]; h != nil {
				for _, n := range h.nodes {
					if c.info.XlBorrow[n] == any(XlOp{Expr: x}) {
						delete(c.info.XlBorrow, n)
					}
				}
				for _, n := range h.excl {
					delete(c.info.XlExcl, n)
				}
				for _, n := range h.adjusted {
					c.info.XlHeld[n]--
				}
				delete(c.xlHolds, XlOp{Expr: x})
				delete(c.info.XlTemps, x)
			}
			e = x.X
		default:
			return
		}
	}
}
