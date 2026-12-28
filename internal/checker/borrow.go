package checker

import (
	"fmt"
	"github.com/poolpOrg/deox/internal/ast"
	"strings"

	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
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
//
// depth counts the counted handles gone through on the way: a place of
// depth 1 is inside the object behind a handle stored at this path or
// above it, and that object lives while the handle stays there. deep
// says the place may be deeper than depth tells, as the result of a
// call that could follow handles of its own. via are the borrow locals
// the place was reached through: a change made there is made through
// them, a slice variable written through or a binding that is a handle,
// and their own borrow is not in its way.
//
// A match mut names parts of its subject, and its subject may be an
// element, where the static path has ended: `match mut xs[0]`. The
// element is located once for the match, so the parts its pattern
// names are as apart as the fields of a variable are. part is the
// match that located the element (0 for none) and sub the parts
// selected under it: two places of one part conflict only when one sub
// is a prefix of the other, and a place of no part, or of another
// match, is the whole of what the path reaches, as before.
type borrowPlace struct {
	root   *types.Var
	path   []string
	closed bool
	depth  int
	deep   bool
	// mutHop: the place was reached through a ref mut handle, whose
	// object another handle may change while the borrow lives.
	mutHop bool
	via    []*types.Var
	part   int
	sub    []string
}

// partOf is the place of the part name of p that the pattern of the
// match mut id names: a field of a place whose path is still open,
// a part of the element that match located otherwise.
func (p borrowPlace) partOf(id int, name string) borrowPlace {
	if !p.closed {
		return p.field(name)
	}
	if p.part == 0 {
		p.part = id
	}
	sub := make([]string, 0, len(p.sub)+1)
	p.sub = append(append(sub, p.sub...), name)
	return p
}

// field is the place of field name under p.
func (p borrowPlace) field(name string) borrowPlace {
	if p.closed {
		return p
	}
	path := make([]string, 0, len(p.path)+1)
	path = append(append(path, p.path...), name)
	q := p
	q.path = path
	return q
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
	if p.part != 0 && p.part == q.part && len(p.path) == len(q.path) {
		// Two parts of the element one match mut located.
		m := len(p.sub)
		if len(q.sub) < m {
			m = len(q.sub)
		}
		for i := 0; i < m; i++ {
			if p.sub[i] != q.sub[i] {
				return false
			}
		}
	}
	return true
}

// disturbs reports whether changing the place p invalidates a borrow of
// q. They must overlap, and the change must be made no deeper than the
// borrow points: one made inside an object, through a handle, leaves
// alone a borrow of the place the handle is stored in, such as a
// binding that is itself a handle.
func (p borrowPlace) disturbs(q borrowPlace) bool {
	if p.depth > q.depth && !q.deep {
		return false
	}
	return p.conflicts(q)
}

func (p borrowPlace) String() string {
	s := p.root.Name()
	if len(p.path) > 0 {
		s += "." + strings.Join(p.path, ".")
	}
	if p.part != 0 && len(p.sub) > 0 {
		// A part of an element: xs[_].Pair.a.
		s += "[_]." + strings.Join(p.sub, ".")
	}
	return s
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

// throughPlaces is ps seen through a counted handle stored there: the
// places of what the object behind the handle holds.
func throughPlaces(ps []borrowPlace) []borrowPlace {
	if ps == nil {
		return nil
	}
	out := make([]borrowPlace, len(ps))
	for i, p := range ps {
		p.depth++
		out[i] = p
	}
	return out
}

// deepPlaces is ps as the source of a borrow a call returned: the
// callee may have followed handles stored there.
func deepPlaces(ps []borrowPlace) []borrowPlace {
	if ps == nil {
		return nil
	}
	out := make([]borrowPlace, len(ps))
	for i, p := range ps {
		p.deep = true
		out[i] = p
	}
	return out
}

// throughOf returns the places of the object behind the handle x.
func (c *Checker) throughOf(x *operand) []borrowPlace {
	if x.srcs != nil || x.v == nil {
		return throughPlaces(c.placesOf(x))
	}
	return c.resolve(borrowPlace{root: x.v, path: x.path, closed: x.closed, depth: 1})
}

// holdsHandle reports whether a value of type t may hold a counted
// handle, so that a borrow a call derives from it may point into the
// object behind one.
func holdsHandle(t types.Type, seen map[*types.Named]bool) bool {
	switch x := t.(type) {
	case *types.Ref, *types.TypeParam, *types.AssocRef, *types.Interface:
		return true
	case *types.Slice:
		return holdsHandle(x.Elem, seen)
	case *types.Array:
		return holdsHandle(x.Elem, seen)
	case *types.Tuple:
		for _, e := range x.Elems {
			if holdsHandle(e, seen) {
				return true
			}
		}
	case *types.Named:
		if seen[x] {
			return false
		}
		seen[x] = true
		for _, a := range x.Args {
			if holdsHandle(a, seen) {
				return true
			}
		}
		return holdsHandle(x.Underlying(), seen)
	case *types.Struct:
		for _, f := range x.Fields {
			if holdsHandle(f.Type, seen) {
				return true
			}
		}
	case *types.Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				if holdsHandle(f.Type, seen) {
					return true
				}
			}
		}
	}
	return false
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
	op.derefs, op.xlNode, op.xlKey = x.derefs, x.xlNode, x.xlKey
}

// endPath gives op the place of x with its static path ended: op is an
// element of x, a value a call derived from x, or a payload inside x,
// none of which can be told apart from the rest of x.
func (op *operand) endPath(x *operand) {
	op.v = x.v
	op.path = x.path
	op.closed = true
	op.srcs = endPlaces(x.srcs)
	op.derefs, op.xlNode, op.xlKey = x.derefs, x.xlNode, x.xlKey
}

// behindHandle is the subject of a match made through a handle to an
// enum: the object behind the handle, whose payloads the bindings
// borrow.
func (c *Checker) behindHandle(subj *operand) *operand {
	o := *subj
	o.srcs = c.throughOf(subj)
	return &o
}

// activeBorrow is a live borrow and the places it holds. holder is the
// borrow local; it is nil for a for loop, which borrows what it iterates
// whether or not it binds anything.
type activeBorrow struct {
	places []borrowPlace
	holder *types.Var
	pos    token.Pos
	// xlKeys are the handle places whose boxes count a run-time borrow
	// for as long as this one lives (xl.go); label names a borrower
	// that is no variable.
	xlKeys []string
	label  string
	// init is the value a let bound the holder to, when it is a value
	// (#608 step 9c): what would conflict with the borrow makes it a
	// copy instead (copyBorrow).
	init ast.Expr
	// loop is the for loop over a collection that is a value, when the
	// borrow is the loop's own or one of its pattern's (#608 step 9c):
	// what would change the collection makes the loop walk a copy of it
	// instead, and all of the loop's borrows end (copyBorrow).
	loop *ast.ForStmt
}

// who names the borrower in an error.
func (b *activeBorrow) who() string {
	if b.holder == nil {
		if b.label != "" {
			return b.label
		}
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
		s.depth += p.depth
		s.deep = s.deep || p.deep
		// Reached through the borrow local itself: a change made
		// there is made through it, not behind its back.
		via := make([]*types.Var, 0, len(s.via)+len(p.via)+1)
		s.via = append(append(append(via, s.via...), p.via...), p.root)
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
	if holder == nil || !(holder.Borrowed || holder.MutBind) || len(places) == 0 {
		return
	}
	if root == nil {
		root = placesRoot(places)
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
			if h := fs.borrows[i].holder; h != nil && viaHolder(p, h) {
				continue
			}
			for _, q := range fs.borrows[i].places {
				if p.disturbs(q) {
					return &fs.borrows[i], q
				}
			}
		}
	}
	return nil, borrowPlace{}
}

// viaHolder reports whether the place p was reached through the borrow
// local h.
func viaHolder(p borrowPlace, h *types.Var) bool {
	for _, v := range p.via {
		if v == h {
			return true
		}
	}
	return false
}

// checkMutable reports a mutation or move of the whole of v while a
// borrow of it, or of anything under it, lives.
func (c *Checker) checkMutable(v *types.Var, what string, pos token.Pos) bool {
	c.forcedOn = v.Name()
	defer func() { c.forcedOn = "" }()
	if v.MutBind {
		// A binding of a match mut is the part of the subject it
		// names: changing it changes that part, under whatever a
		// match mut of the binding itself has bound inside it.
		return c.checkMutablePlaces(c.resolve(borrowPlace{root: v}), what, pos)
	}
	return c.checkMutablePlaces([]borrowPlace{{root: v}}, what, pos)
}

// checkMutableOp reports a mutation through the place op while a borrow
// that overlaps it lives. Sibling fields do not overlap.
func (c *Checker) checkMutableOp(op *operand, what string, pos token.Pos) bool {
	if op.expr != nil {
		c.forcedOn = copyName(op.expr)
	}
	ok := c.checkMutablePlaces(c.placesOf(op), what, pos)
	c.forcedOn = ""
	return ok
}

func (c *Checker) checkMutablePlaces(places []borrowPlace, what string, pos token.Pos) bool {
	for _, p := range places {
		c.noteMutated(p.root)
		if !p.mutHop && p.depth == 0 {
			// Not inside an object behind a handle: a field selected
			// through one (mutHop) or a method's receiver reached
			// through one (depth, throughOf) is the one object's.
			c.noteCopyChanged(p.root)
		}
		c.noteFirstChange(p, what, pos)
		if len(c.scopes.holds) > 0 {
			c.scopeUse(p.root, pos, true)
		}
		b, q := c.borrowedBy(p)
		why := fmt.Sprintf("since line %d would %s %s", pos.Line, what, p)
		c.forcedAt = pos
		for b != nil && (c.copyBorrow(b, why) || c.copyVia(q, why)) {
			b, q = c.borrowedBy(p)
		}
		c.forcedAt = token.Pos{}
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
		// A let of a value is a copy and lends nothing: a T that is
		// one would not be here.
		c.needsCopy(p.root.Type)
		return false
	}
	return true
}

// copyVia makes a copy of the let a place was reached through, when the
// let bound a value: let x = h.f, then a match of x whose arm changes
// h. The binding of the match borrows from x, and x does not freeze
// h.f (SPEC §2.9): x becomes a copy from its let on (copyBorrow), and
// what was borrowed through it now borrows from x itself. It reports
// whether it did.
func (c *Checker) copyVia(q borrowPlace, why string) bool {
	for _, v := range q.via {
		var let *activeBorrow
		for fs := c.fn; fs != nil && let == nil; fs = fs.outer {
			for i := range fs.borrows {
				if fs.borrows[i].holder == v && fs.borrows[i].init != nil {
					let = &fs.borrows[i]
					break
				}
			}
		}
		if let == nil || !c.copyBorrow(let, why) {
			continue
		}
		for fs := c.fn; fs != nil; fs = fs.outer {
			for i := range fs.borrows {
				ps := fs.borrows[i].places
				for j := range ps {
					if viaHolder(ps[j], v) {
						ps[j] = borrowPlace{root: v}
					}
				}
			}
			for h, ps := range fs.sources {
				for j := range ps {
					if viaHolder(ps[j], v) {
						ps[j] = borrowPlace{root: v}
					}
				}
				fs.sources[h] = ps
			}
		}
		return true
	}
	return false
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

// noteCopyChanged records that the closure being checked changes its
// own copy of a variable of a function around it: the variable, or a
// part of it, not a place reached through a shared handle, which is the
// one object every copy of the handle names (closurecopy.go, #2155).
func (c *Checker) noteCopyChanged(v *types.Var) {
	if v == nil || v.Pkg != nil || v.Depth >= c.fn.depth {
		return
	}
	if c.fn.copyChanged == nil {
		c.fn.copyChanged = map[*types.Var]bool{}
	}
	c.fn.copyChanged[v] = true
}

// checkEscape reports a borrow that leaves scope as the value of a block
// or a match arm while it borrows from a variable declared in that
// scope, which is destroyed there.
func (c *Checker) checkEscape(op *operand, scope *types.Scope) {
	if op == nil || op.mode != value || !op.borrowed || op.typ == nil || (types.IsTrivial(op.typ) && !isView(op.typ)) {
		return
	}
	for _, p := range c.placesOf(op) {
		if p.root.IsParam || p.root.Pkg != nil {
			continue
		}
		if obj := scope.LookupLocal(p.root.Name()); obj == types.Object(p.root) {
			if types.IsValue(op.typ) && !isView(op.typ) && !op.mixed {
				// A value: the block yields a copy of it, which
				// outlives what it was read from.
				c.consume(op, "be the value of this block")
				return
			}
			c.errorf(op.pos, "this value borrows from %s, which is destroyed at the end of this block; %s", p.root.Name(),
				copyOr(op.typ, fmt.Sprintf("call .copy() to get an owned value, or declare %s outside the block", p.root.Name()), fmt.Sprintf("declare %s outside the block (%s)", p.root.Name(), cannotCopy(op.typ))))
			c.needsCopy(op.typ)
			return
		}
	}
}

// noteFirstChange records pos as a change inside p's variable, for deox
// explain: a change that writes into what it holds, where a buffer it
// shares is copied whole, with the path of fields it writes under the
// variable. Replacing the variable, moving it or reading it is not one.
func (c *Checker) noteFirstChange(p borrowPlace, what string, pos token.Pos) {
	v := p.root
	if v == nil || !pos.IsValid() {
		return
	}
	switch {
	case what == "assign through", what == "borrow mutably", what == "change", what == "return a mutable borrow of", strings.HasPrefix(what, "call "):
	default:
		return
	}
	ch := Change{Pos: pos, Borrow: what == "borrow mutably" || what == "return a mutable borrow of", Path: strings.Join(p.path, "."), Deep: p.depth > 0 || p.mutHop}
	if at, ok := c.info.FirstChange[v]; !ok || pos.Offset < at.Pos.Offset {
		c.info.FirstChange[v] = ch
	}
	// A set: a body checked again after its bounds were learned
	// records the same changes again.
	if c.info.Changes[v] == nil {
		c.info.Changes[v] = map[Change]bool{}
	}
	c.info.Changes[v][ch] = true
}
