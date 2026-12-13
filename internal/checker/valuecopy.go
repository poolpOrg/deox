package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
	"strings"
)

// Values are copied implicitly (SPEC §2.1 and §2.2, #608 step 9c). A
// value used where ownership is taken, a let, an own argument, a field
// of a literal, a return, a send, is copied there, and its source
// stays as it was: a copy of a string, a list or a map costs one
// increment of its buffer's count, a struct one per counted field.
// Nothing is reported where a move used to be: not a use after a move,
// not a move out of a field, a borrowed parameter or a package-level
// value. Info.ValueCopies marks the copies.
//
// A copy that is the last use of an owned variable is a move instead
// (Info.ValueMoves): nothing can tell the two apart, and the move costs
// nothing. A copy is the last use when no use of its variable follows
// it in the function, the copy is not in a loop that the variable was
// declared outside of, no onexit or onerror reads the variable, and
// nothing borrows the variable where it is copied.

// copySite is a copy that may be the last use of v.
type copySite struct {
	expr  ast.Expr
	v     *types.Var
	at    int          // its offset
	loops []*loopFrame // the loops around it
	kept  bool         // a later round of a loop reads v: stays a copy
	// self is set for the one copy of v in the value assigned to v,
	// x = wrap(x): v is overwritten right after, so what follows, in
	// this round or the next, reads the new value, and the copy is a
	// move whatever comes after.
	self bool
}

// selfAssignMove marks the copy of v made in the value of v = ... as a
// move when it is the only one made there (the copies recorded since
// from): x = Expr.Sel(x: some(x)) takes x's value and overwrites x, and
// nothing reads the old value in between.
func (c *Checker) selfAssignMove(v *types.Var, from int) {
	var site *copySite
	for _, s := range c.fn.copies[from:] {
		if s.v != v {
			continue
		}
		if site != nil {
			return // two copies of v: one of them must stay a copy
		}
		site = s
	}
	if site != nil && c.fn.lastUse[v] <= site.at {
		// No read of v after the copy, in the rest of the value: a
		// move there would leave a later read of v the moved place.
		site.self = true
	}
}

// isSharedHandle reports whether t is a shared T, the handle of #608
// step 12, which is copied where it is taken as a value is (part 2,
// docs/shared.md): the copy is an increment of the object's count, the
// last use a move. Until part 9 a shared T is a ref mut T; a ref T and a
// weak handle keep their written .copy().
func isSharedHandle(t types.Type) bool {
	r, ok := t.(*types.Ref)
	return ok && r.Mut
}

// handlesOnly reports whether copying a t moves no count but the
// objects' of its shared T handles: t is a handle, or is made of handles
// and trivial values. Such a copy is an increment of counts that are
// never atomic: deox explain does not list it and @realtime allows it,
// a struct of handles as a bare one.
func handlesOnly(t types.Type) bool {
	return handlesOnly1(t, map[*types.Named]bool{})
}

func handlesOnly1(t types.Type, seen map[*types.Named]bool) bool {
	if t == nil {
		return false
	}
	if isSharedHandle(t) || types.IsTrivial(t) {
		return true
	}
	switch x := t.(type) {
	case *types.Named:
		if seen[x] {
			return true
		}
		seen[x] = true
		if x.Method("drop") != nil {
			return false
		}
		return handlesOnly1(x.Underlying(), seen)
	case *types.Tuple:
		for _, e := range x.Elems {
			if !handlesOnly1(e, seen) {
				return false
			}
		}
		return true
	case *types.Array:
		return handlesOnly1(x.Elem, seen)
	case *types.Struct:
		for _, f := range x.Fields {
			if !handlesOnly1(f.Type, seen) {
				return false
			}
		}
		return true
	case *types.Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if !handlesOnly1(f.Type, seen) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// copyThroughHandle copies the value op, the subject of a match or the
// collection of a for, when it is read through a shared T handle (#608
// step 12, part 3, the user's answer to question 2): the bindings, or
// the loop, read the copy, so the body may change the object through
// any handle and nothing traps. What is not a value stays a counted
// borrow. It reports whether it copied.
func (c *Checker) copyThroughHandle(e ast.Expr, op *operand, t types.Type, why string) bool {
	if op == nil || len(op.derefs) == 0 || !types.IsCopiedWhereTaken(t) || isView(t) {
		return false
	}
	c.markCopied(e, why+", read through a shared handle")
	return true
}

// copyBehindHandle marks the subject e, a shared T handle to a value
// enum inner, as matched on a copy of its object (#608 step 12, part 3):
// the arms may change the object through any handle. It reports whether
// it did; a ref T, a weak handle and an object that is not a value keep
// the counted borrow.
func (c *Checker) copyBehindHandle(e ast.Expr, st, inner types.Type, why string) bool {
	if !isSharedHandle(st) || !types.IsCopiedWhereTaken(inner) {
		return false
	}
	c.info.DerefCopies[e] = true
	c.info.CopyWhy[e] = why + ", read through a shared handle"
	return true
}

// valueCopy records the copy of the value op where it is taken.
// markCopied records that e is copied where it is taken: what is taken
// is the copy, owned. An if, a match or a block keeps its Borrowed mark:
// its branches put what they yield in one temporary, which the backends
// drop only where a branch made it, not where it borrowed.
func (c *Checker) markCopied(e ast.Expr, why string) {
	c.info.ValueCopies[e] = true
	c.info.CopyWhy[e] = why
	if c.forcedAt.Line > 0 {
		c.info.CopyForcedAt[e] = c.forcedAt
		c.info.CopyForcedOn[e] = c.forcedOn
	}
	inner := e
	for {
		p, ok := inner.(*ast.ParenExpr)
		if !ok {
			break
		}
		inner = p.X
	}
	switch inner.(type) {
	case *ast.IfExpr, *ast.MatchExpr, *ast.BlockExpr:
	default:
		delete(c.info.Borrowed, e)
	}
}

func (c *Checker) valueCopy(op *operand, what string) {
	if op.expr == nil {
		return
	}
	c.markCopied(op.expr, copyWhy(what))
	v := op.v
	if c.fn == nil || v == nil || op.field || op.borrowed || v.Pkg != nil || v.MutBind {
		return
	}
	if v.IsParam && v.Mode != ast.Own {
		return // a borrowed or mut parameter is the caller's
	}
	if v.Depth != c.fn.depth || c.fn.pinned[v] {
		return // captured from an outer function, or read at an exit
	}
	if b, _ := c.borrowedBy(borrowPlace{root: v}); b != nil {
		return // a borrow of v lives: v stays where it is
	}
	loops := append([]*loopFrame(nil), c.fn.loops...)
	c.fn.copies = append(c.fn.copies, &copySite{expr: op.expr, v: v, at: op.pos.Offset, loops: loops})
}

// noteValueUse records a use of v at pos, in this function and in those
// around it, which a closure that reads v is part of.
func (c *Checker) noteValueUse(v *types.Var, pos token.Pos) {
	for fs := c.fn; fs != nil; fs = fs.outer {
		if fs.lastUse == nil {
			fs.lastUse = map[*types.Var]int{}
		}
		if pos.Offset > fs.lastUse[v] {
			fs.lastUse[v] = pos.Offset
		}
		if c.fn.inDefer > 0 {
			if fs.pinned == nil {
				fs.pinned = map[*types.Var]bool{}
			}
			fs.pinned[v] = true
		}
	}
}

// loopCopies keeps as copies the copies in the loop f of variables
// declared outside it: the next round reads them again.
func (c *Checker) loopCopies(f *loopFrame) {
	for _, s := range c.fn.copies {
		if c.fn.varLoop[s.v] >= c.fn.loopDepth {
			continue // declared in this loop: a new one each round
		}
		for _, l := range s.loops {
			if l == f {
				s.kept = true
			}
		}
	}
}

// lastUses turns the copies of the function just checked that are the
// last use of their variable into moves.
func (c *Checker) lastUses(fs *funcState) {
	for _, s := range fs.copies {
		if fs.pinned[s.v] || (!s.self && (s.kept || fs.lastUse[s.v] > s.at)) {
			continue
		}
		c.info.ValueMoves[s.expr] = true
	}
}

// copyBorrow makes the let that bound a value as a borrow, b, a copy
// (or the for loop that walks a value, b's loop, walk a copy)
// instead, when something would change or move what it reads: the
// variable owns a copy of its own from its let on, and the borrow ends
// (SPEC §2.9: let e = xs[0] does not freeze xs). It reports whether
// it did.
func (c *Checker) copyBorrow(b *activeBorrow, why string) bool {
	if b.loop != nil {
		// The loop walks a copy of its collection: its borrow and its
		// pattern's end, since what they read is the copy, which
		// nothing else reaches.
		loop := b.loop
		c.info.ForCopies[loop] = true
		c.info.CopyWhy[loop] = why
		if c.forcedAt.Line > 0 {
			c.info.CopyForcedAt[loop] = c.forcedAt
			c.info.CopyForcedOn[loop] = c.forcedOn
		}
		for fs := c.fn; fs != nil; fs = fs.outer {
			for i := range fs.borrows {
				if fs.borrows[i].loop == loop {
					fs.borrows[i].places = nil
					fs.borrows[i].loop = nil
				}
			}
		}
		return true
	}
	if b.init == nil || b.holder == nil || len(b.xlKeys) > 0 {
		return false
	}
	c.markCopied(b.init, why)
	b.holder.Borrowed = false
	b.holder.Root = nil
	for fs := c.fn; fs != nil; fs = fs.outer {
		delete(fs.sources, b.holder)
	}
	b.places = nil
	b.init = nil
	return true
}

// copyLet makes the let that bound v as a borrow of a value a copy,
// when v is such a let: the variable owns its value from its
// declaration on. It reports whether it did.
func (c *Checker) copyLet(v *types.Var, why string) bool {
	for fs := c.fn; fs != nil; fs = fs.outer {
		for i := range fs.borrows {
			if b := &fs.borrows[i]; b.holder == v && b.init != nil {
				return c.copyBorrow(b, why)
			}
		}
	}
	return false
}

// copyWhy is why a value is copied, from what takes it as consume
// names it for an error ("cannot build a list with a borrow of x"): what
// follows "is copied" in deox explain and in a hint.
func copyWhy(what string) string {
	switch what {
	case "bind":
		return "to be bound to a variable"
	case "assign":
		return "to be assigned"
	case "destructure":
		return "to be taken apart"
	case "match own":
		return "to be taken apart by the match"
	case "use if let own":
		return "to be taken apart by the if let"
	case "use while let own":
		return "to be taken apart by the while let"
	case "use as a fallback":
		return "to be the fallback"
	}
	if p, ok := strings.CutPrefix(what, "pass "); ok {
		if p, ok := strings.CutSuffix(p, " by own"); ok {
			return "to pass " + p + ", which the call keeps"
		}
	}
	if m, ok := strings.CutSuffix(what, " which takes its receiver by own"); ok {
		return "to " + m + ", which keeps its receiver"
	}
	return "to " + what
}
