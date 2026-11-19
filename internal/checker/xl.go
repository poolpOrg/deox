package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/token"
	"github.com/poolpOrg/aljunalang/internal/types"
)

// The run-time half of exclusivity (SPEC §2.9). What one handle to a
// mutable counted object does is checked statically, by place; what a
// second handle to the same object does cannot be, so a borrow that is
// kept (a let, the bindings of a match, an if let or a while let, a for
// loop) counts itself in every ref mut box it was read through, and a
// change made through a handle checks the count of its box.
//
// The checker decides which reads take a count and for how long, and
// how many counts a change may find: those of the borrows live in this
// function that it has proven disjoint from the change and that went
// through the very same handle place. The backends do as told
// (Info.XlBorrow, Info.XlHeld).

// xlDeref is one ref mut box a value was read through.
type xlDeref struct {
	node ast.Expr      // the selector or call that goes through the handle
	key  string        // the handle's place, when it is a variable and fields; "" otherwise
	slot []borrowPlace // where the handle is stored
	box  string        // the kind of object behind the handle (boxKey)
	open []any         // the bindings whose value was being checked at node
}

// handleKey names the place a handle value x is stored in, so that two
// reads through the same variable and fields are known to reach the
// same box: the place is frozen while a borrow through it lives. It is
// "" when the place cannot be named that exactly (an element, a call's
// result, one of several) or belongs to an enclosing function, whose
// borrows this one cannot count.
func (c *Checker) handleKey(x *operand) string {
	key := func(p borrowPlace) string {
		if p.root == nil || p.closed || p.deep || (p.root.Depth < c.fn.depth && p.root.Pkg == nil) {
			return ""
		}
		return fmt.Sprintf("%p/%s/%d", p.root, strings.Join(p.path, "."), p.depth)
	}
	if ps := c.placesOf(x); len(ps) == 1 {
		if k := key(ps[0]); k != "" {
			return k
		}
	}
	if x.v != nil && x.srcs == nil && !x.closed {
		// A borrow local that is itself a handle, such as a binding.
		return key(borrowPlace{root: x.v, path: x.path})
	}
	return ""
}

// throughMut records on op that it was read through the ref mut handle
// x at node: a kept borrow of op counts itself in that box, and a
// change made at op checks it.
func (c *Checker) throughMut(op, x *operand, node ast.Expr) {
	d := xlDeref{node: node, key: c.handleKey(x), slot: c.placesOf(x), box: handleBox(x.typ), open: append([]any(nil), c.xlOpen...)}
	op.derefs = append(append([]xlDeref(nil), x.derefs...), d)
	op.xlNode, op.xlKey = node, d.key
}

// openXl starts the checking of the value a binding keeps; closeXl ends it.
func (c *Checker) openXl(binding any) { c.xlOpen = append(c.xlOpen, binding) }

func (c *Checker) closeXl() { c.xlOpen = c.xlOpen[:len(c.xlOpen)-1] }

// holdXl makes binding hold, until the current borrow scope ends, the
// run-time borrows of the boxes op was read through, those read while
// the binding's value was being checked: the backends count them there
// and release them with the scope. A box read before that is held by
// the binding that read it, in a scope around this one. label, when
// set, also freezes the places the handles are stored in for as long:
// a match holds its subject in the arms that bind nothing, too.
func (c *Checker) holdXl(binding any, op *operand, label string, pos token.Pos) {
	var keys []string
	var slots []borrowPlace
	for _, d := range op.derefs {
		for _, b := range d.open {
			if b == binding {
				keys = append(keys, d.key)
				slots = append(slots, d.slot...)
				c.info.XlBorrow[d.node] = binding
				break
			}
		}
	}
	if len(keys) == 0 {
		return
	}
	b := activeBorrow{xlKeys: keys, pos: pos}
	if label != "" {
		b.places, b.label = slots, label
	}
	c.fn.borrows = append(c.fn.borrows, b)
}

// xlHeld is how many run-time borrows a change through the handle
// place key finds in its box that are no reason to trap: those of the
// live borrows of this function taken through the same place, which
// the place rule has already found disjoint from the change.
func (c *Checker) xlHeld(key string) int {
	if key == "" {
		return 0
	}
	n := 0
	for _, b := range c.fn.borrows {
		for _, k := range b.xlKeys {
			if k == key {
				n++
			}
		}
	}
	return n
}

// changeThrough records, for a change made at the place op through a
// ref mut handle, how many borrows its box may hold, under the
// selection through the handle and under also, the call of an inout
// method on the place. The change is logged: an operation that counts
// a borrow of its own while the change runs looks it up (holdOps).
func (c *Checker) changeThrough(op *operand, also ...ast.Expr) {
	if op == nil || op.xlNode == nil {
		return
	}
	// The place is changed: an index on the way to it located an
	// element to change, and held nothing to read.
	c.unholdPlace(op.expr)
	box := ""
	for _, d := range op.derefs {
		if d.node == op.xlNode {
			box = d.box
		}
	}
	c.logChange(op.xlKey, box, append([]ast.Expr{op.xlNode}, also...)...)
}

// logChange records a change through the handle place key to a box of
// the kind box, checked at nodes.
func (c *Checker) logChange(key, box string, nodes ...ast.Expr) {
	n := c.xlHeld(key)
	for _, e := range nodes {
		c.info.XlHeld[e] = n
	}
	c.xlChanges = append(c.xlChanges, xlChange{nodes: nodes, key: key, box: box})
}

// conditional is ds as read on one path only: counted where they are
// read, and never assumed by a change.
func conditional(ds []xlDeref) []xlDeref {
	out := make([]xlDeref, len(ds))
	for i, d := range ds {
		d.key = ""
		out[i] = d
	}
	return out
}

// holdSubject holds the run-time borrows of the subject of a match, an
// if let or a while let for as long as its bindings may borrow from
// it. through says the subject is itself a ref mut handle to an enum,
// looked through: that box is one more it was read through. The
// bindings the pattern declares next remember the boxes (patDerefs), so
// that one that leaves as the value of an arm hands them on.
func (c *Checker) holdSubject(e ast.Expr, subj *operand, through bool, label string) {
	if through {
		d := xlDeref{node: e, key: c.handleKey(subj), slot: c.placesOf(subj), box: handleBox(subj.typ), open: append(append([]any(nil), c.xlOpen...), e)}
		held := *subj
		held.derefs = append(append([]xlDeref(nil), subj.derefs...), d)
		subj = &held
	}
	c.holdXl(e, subj, label, e.Pos())
	c.patDerefs = subj.derefs
}

// keepXl makes the let that declares the borrow local v hold the boxes
// its value op was read through, and remembers them with v: a block
// that yields v hands them to the binding around it.
func (c *Checker) keepXl(let *ast.LetStmt, v *types.Var, op *operand) {
	c.holdXl(let, op, "", let.At)
	if len(op.derefs) == 0 {
		return
	}
	if c.fn.varDerefs == nil {
		c.fn.varDerefs = map[*types.Var][]xlDeref{}
	}
	c.fn.varDerefs[v] = op.derefs
}
