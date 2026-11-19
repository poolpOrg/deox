package checker

import (
	"strings"

	"github.com/poolpOrg/aljunalang/internal/token"
	"github.com/poolpOrg/aljunalang/internal/types"
)

// Borrows are tracked per place (SPEC §2.9, exclusivity): a borrow holds
// a variable and a path of fields under it, and conflicts with a
// mutation only when their paths overlap.

// borrowPlace is what a borrow holds: a variable and the fields selected
// under it. A place stands for everything stored under its path, so two
// places conflict when they share a root and one path is a prefix of the
// other. closed says the static path has ended: an index, a call or a
// pattern into a payload was applied, and a field selected after that
// still means the same place.
type borrowPlace struct {
	root   *types.Var
	path   []string
	closed bool
}

// field is the place of field name under p.
func (p borrowPlace) field(name string) borrowPlace {
	if p.closed {
		return p
	}
	path := make([]string, 0, len(p.path)+1)
	path = append(append(path, p.path...), name)
	return borrowPlace{root: p.root, path: path}
}

// end is p with its static path ended.
func (p borrowPlace) end() borrowPlace {
	p.closed = true
	return p
}

// conflicts reports whether p and q overlap: the same root, and one
// path a prefix of the other.
func (p borrowPlace) conflicts(q borrowPlace) bool {
	if p.root != q.root {
		return false
	}
	n := len(p.path)
	if len(q.path) < n {
		n = len(q.path)
	}
	for i := 0; i < n; i++ {
		if p.path[i] != q.path[i] {
			return false
		}
	}
	return true
}

func (p borrowPlace) String() string {
	if len(p.path) == 0 {
		return p.root.Name()
	}
	return p.root.Name() + "." + strings.Join(p.path, ".")
}

// fieldPlaces is ps with field name selected under each.
func fieldPlaces(ps []borrowPlace, name string) []borrowPlace {
	if ps == nil {
		return nil
	}
	out := make([]borrowPlace, len(ps))
	for i, p := range ps {
		out[i] = p.field(name)
	}
	return out
}

// endPlaces is ps with every static path ended.
func endPlaces(ps []borrowPlace) []borrowPlace {
	if ps == nil {
		return nil
	}
	out := make([]borrowPlace, len(ps))
	for i, p := range ps {
		out[i] = p.end()
	}
	return out
}

// selectField gives op the place of field name under x.
func (op *operand) selectField(x *operand, name string) {
	op.v = x.v
	op.closed = x.closed
	op.path = x.path
	if x.v != nil && !x.closed {
		op.path = borrowPlace{path: x.path}.field(name).path
	}
	op.srcs = fieldPlaces(x.srcs, name)
}

// endPath gives op the place of x with its static path ended: op is an
// element of x, a value a call derived from x, or a payload inside x,
// none of which can be told apart from the rest of x.
func (op *operand) endPath(x *operand) {
	op.v = x.v
	op.path = x.path
	op.closed = true
	op.srcs = endPlaces(x.srcs)
}

// activeBorrow is a live borrow and the places it holds. holder is the
// borrow local; it is nil for a for loop, which borrows what it iterates
// whether or not it binds anything.
type activeBorrow struct {
	places []borrowPlace
	holder *types.Var
	pos    token.Pos
}

// who names the borrower in an error.
func (b *activeBorrow) who() string {
	if b.holder == nil {
		return "the for loop"
	}
	return b.holder.Name()
}

// sourcesOf returns the places the borrow local v was recorded to hold,
// in this function or one it is nested in. They stay known after the
// local's scope ends, for a borrow that leaves it as the value of a
// block or a match arm.
func (c *Checker) sourcesOf(v *types.Var) ([]borrowPlace, bool) {
	for fs := c.fn; fs != nil; fs = fs.outer {
		if ps, ok := fs.sources[v]; ok {
			return ps, true
		}
	}
	return nil, false
}

// resolve rewrites a place rooted at a borrow local into the places
// that local borrows, so that what is recorded names variables that own
// their value, or parameters.
func (c *Checker) resolve(p borrowPlace) []borrowPlace {
	srcs, ok := c.sourcesOf(p.root)
	if !ok {
		return []borrowPlace{p}
	}
	out := make([]borrowPlace, 0, len(srcs))
	for _, s := range srcs {
		for _, name := range p.path {
			s = s.field(name)
		}
		if p.closed {
			s = s.end()
		}
		out = append(out, s)
	}
	return out
}

// placesOf returns the places op stands for or borrows from: one for a
// variable, a field path or an element; one per source for a value
// joined from several branches; none for a value that has no place.
func (c *Checker) placesOf(op *operand) []borrowPlace {
	if op.srcs != nil {
		var out []borrowPlace
		for _, p := range op.srcs {
			out = append(out, c.resolve(p)...)
		}
		return out
	}
	if op.v == nil {
		return nil
	}
	return c.resolve(borrowPlace{root: op.v, path: op.path, closed: op.closed})
}

// recordBorrow notes that holder borrows the places of op for the rest
// of the current scope.
func (c *Checker) recordBorrow(holder *types.Var, op *operand, pos token.Pos) {
	if holder == nil || op == nil {
		return
	}
	c.recordBorrowOf(holder, op.v, c.placesOf(op), pos)
}

// recordBorrowOf is recordBorrow with the places already worked out.
// root is the variable a returned borrow is traced through; when it is
// nil the borrow has one only if every place leads to the same variable.
func (c *Checker) recordBorrowOf(holder, root *types.Var, places []borrowPlace, pos token.Pos) {
	if holder == nil || !holder.Borrowed || len(places) == 0 {
		return
	}
	if root == nil {
		root = places[0].root
		for _, p := range places[1:] {
			if borrowRoot(p.root) != borrowRoot(root) {
				root = nil
				break
			}
		}
	}
	holder.Root = root
	if c.fn.sources == nil {
		c.fn.sources = map[*types.Var][]borrowPlace{}
	}
	c.fn.sources[holder] = places
	c.fn.borrows = append(c.fn.borrows, activeBorrow{places: places, holder: holder, pos: pos})
}

// borrowedBy returns a live borrow that conflicts with place p, and the
// place it holds, or nil. A closure body is checked while the borrows
// of the functions around it are live, so those count too.
func (c *Checker) borrowedBy(p borrowPlace) (*activeBorrow, borrowPlace) {
	for fs := c.fn; fs != nil; fs = fs.outer {
		for i := len(fs.borrows) - 1; i >= 0; i-- {
			for _, q := range fs.borrows[i].places {
				if p.conflicts(q) {
					return &fs.borrows[i], q
				}
			}
		}
	}
	return nil, borrowPlace{}
}

// checkMutable reports a mutation or move of the whole of v while a
// borrow of it, or of anything under it, lives.
func (c *Checker) checkMutable(v *types.Var, what string, pos token.Pos) bool {
	return c.checkMutablePlaces([]borrowPlace{{root: v}}, what, pos)
}

// checkMutableOp reports a mutation through the place op while a borrow
// that overlaps it lives. Sibling fields do not overlap.
func (c *Checker) checkMutableOp(op *operand, what string, pos token.Pos) bool {
	return c.checkMutablePlaces(c.placesOf(op), what, pos)
}

func (c *Checker) checkMutablePlaces(places []borrowPlace, what string, pos token.Pos) bool {
	for _, p := range places {
		c.noteMutated(p.root)
		b, q := c.borrowedBy(p)
		if b == nil {
			continue
		}
		if len(p.path) == 0 && len(q.path) == 0 {
			c.errorf(pos, "cannot %s %s while %s borrows from it (declared at line %d); %s is read-only until %s goes out of scope",
				what, p, b.who(), b.pos.Line, p, b.who())
		} else {
			c.errorf(pos, "cannot %s %s while %s borrows %s (declared at line %d); %s is read-only until %s goes out of scope",
				what, p, b.who(), q, b.pos.Line, q, b.who())
		}
		return false
	}
	return true
}

// noteMutated records that the closure being checked mutates or moves a
// variable of a function around it, so that a call that is handed the
// closure treats the capture as an exclusive use (checkCallConflicts).
func (c *Checker) noteMutated(v *types.Var) {
	if v == nil || v.Pkg != nil || v.Depth >= c.fn.depth {
		return
	}
	if c.fn.mutated == nil {
		c.fn.mutated = map[*types.Var]bool{}
	}
	c.fn.mutated[v] = true
}

// checkEscape reports a borrow that leaves scope as the value of a block
// or a match arm while it borrows from a variable declared in that
// scope, which is destroyed there.
func (c *Checker) checkEscape(op *operand, scope *types.Scope) {
	if op == nil || op.mode != value || !op.borrowed || op.typ == nil || types.IsTrivial(op.typ) {
		return
	}
	for _, p := range c.placesOf(op) {
		if p.root.IsParam || p.root.Pkg != nil {
			continue
		}
		if obj := scope.LookupLocal(p.root.Name()); obj == types.Object(p.root) {
			c.errorf(op.pos, "this value borrows from %s, which is destroyed at the end of this block; call .copy() to get an owned value, or declare %s outside the block", p.root.Name(), p.root.Name())
			return
		}
	}
}
