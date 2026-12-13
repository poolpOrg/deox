package checker

import (
	"fmt"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A bare variant, B or A(x), names its enum's variant only where a value
// of that enum is expected (SPEC §3.1). An if or a match with no
// expected type gives one branch's enum to a bare variant another branch
// ends in, as it gives None its Option (#1539):
//
//	let m = if p { m0 } else { B }      // B is m0's enum's
//	let m = if p { B } else { m0 }      // either order
//
// The branch that ends in the bare variant is checked first, in order,
// with its variant left pending: its arguments are checked when the
// enum is known, in the branch's own scope. What no branch gives an
// enum to is refused: with a fix that qualifies it when one enum in
// scope has a variant of that name, naming them when several do.

// pendingVariant is a bare variant a branch ends in, waiting for its
// enum.
type pendingVariant struct {
	expr  ast.Expr      // id or call
	id    *ast.Ident    // the variant's name
	call  *ast.CallExpr // A(x), or nil for a bare B
	scope *types.Scope  // the branch's scope, for the arguments
	done  bool          // given its enum, or refused
	// The branch's moves where it ends, a copy: its arguments are
	// checked against them, not against another branch's. record is
	// the branch's own map, which a match merges after its last arm and
	// an if merges the other branch into: what the arguments move is
	// added to it.
	moved, record map[*types.Var]token.Pos
}

// bareFrame is the if or match being checked with no expected type: the
// expressions its branches end in, and the bare variants among them.
type bareFrame struct {
	tails   map[ast.Expr]bool
	pending []*pendingVariant
}

// openBare starts the frame of an if or a match, when it has no
// expected type; it returns the frame to restore.
func (c *Checker) openBare(want types.Type, tails []ast.Expr) *bareFrame {
	prev := c.bare
	c.bare = nil
	if want == nil && len(tails) > 0 {
		f := &bareFrame{tails: map[ast.Expr]bool{}}
		for _, t := range tails {
			f.tails[t] = true
		}
		c.bare = f
	}
	return prev
}

// closeBare ends the frame: a bare variant no branch gave an enum to is
// refused, and the whole is then invalid.
func (c *Checker) closeBare(prev *bareFrame, r *operand) *operand {
	f := c.bare
	c.bare = prev
	if f == nil {
		return r
	}
	var left []*pendingVariant
	for _, p := range f.pending {
		if !p.done {
			left = append(left, p)
		}
	}
	if len(left) > 0 {
		c.refuseBare(left)
	}
	if r.pending != nil {
		return c.invalidOp(r.pos)
	}
	return r
}

// ifTails appends the expressions the branches of s end in, through an
// else if.
func ifTails(s *ast.IfStmt, out []ast.Expr) []ast.Expr {
	out = blockTail(s.Then, out)
	switch el := s.Else.(type) {
	case *ast.Block:
		out = blockTail(el, out)
	case *ast.IfStmt:
		out = ifTails(el, out)
	}
	return out
}

// matchTails is the expressions the arms of m end in.
func matchTails(m *ast.MatchExpr) []ast.Expr {
	var out []ast.Expr
	for _, arm := range m.Arms {
		if be, ok := arm.Body.(*ast.BlockExpr); ok {
			out = blockTail(be.Block, out)
		} else if bareShape(arm.Body) {
			out = append(out, arm.Body)
		}
	}
	return out
}

func blockTail(b *ast.Block, out []ast.Expr) []ast.Expr {
	if b == nil || len(b.Stmts) == 0 {
		return out
	}
	if es, ok := b.Stmts[len(b.Stmts)-1].(*ast.ExprStmt); ok && bareShape(es.X) {
		out = append(out, es.X)
	}
	return out
}

// bareShape says whether e is written as a bare variant is: a name, or
// a name called.
func bareShape(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return true
	case *ast.CallExpr:
		_, ok := x.Fun.(*ast.Ident)
		return ok
	}
	return false
}

// bareTail is the pending operand of e, a branch's last expression that
// names no value in scope but a variant of an enum in scope, or nil.
func (c *Checker) bareTail(e ast.Expr, id *ast.Ident, call *ast.CallExpr) *operand {
	if c.bare == nil || !c.bare.tails[e] || len(c.variantEnums(id.Name)) == 0 {
		return nil
	}
	moved := map[*types.Var]token.Pos{}
	for v, at := range c.fn.moved {
		moved[v] = at
	}
	p := &pendingVariant{expr: e, id: id, call: call, scope: c.fn.scope, moved: moved, record: c.fn.moved}
	c.bare.pending = append(c.bare.pending, p)
	return &operand{mode: value, typ: types.Typ[types.Invalid], pos: e.Pos(), pending: []*pendingVariant{p}}
}

// joinPending joins two branches one of which, or both, end in a bare
// variant: the other's enum is given to it.
func (c *Checker) joinPending(a, b *operand, want types.Type, pos token.Pos) *operand {
	if a.pending != nil && b.pending != nil {
		ps := append(append([]*pendingVariant{}, a.pending...), b.pending...)
		return &operand{mode: value, typ: types.Typ[types.Invalid], pos: pos, pending: ps}
	}
	p, other := a, b
	if b.pending != nil {
		p, other = b, a
	}
	if other.mode != value || isNever(other.typ) {
		// Nothing to give: a later branch may.
		return p
	}
	ot := other.typ
	if other.isUntyped() {
		ot = types.Default(ot.(*types.Basic))
	}
	en := enumOf(ot)
	refused := false
	for _, pv := range p.pending {
		pv.done = true
		if en == nil {
			c.errorf(pv.id.At, "%s is not a value of %s, the type of the other branch; %s", pv.id.Name, ot, c.variantOf(pv.id.Name))
			c.bareArgs(pv)
			refused = true
			continue
		}
		if en.Origin().Underlying().(*types.Enum).Lookup(pv.id.Name) == nil {
			c.errorf(pv.id.At, "%s is not a variant of %s, the type of the other branch; %s", pv.id.Name, ot, c.variantOf(pv.id.Name))
			c.bareArgs(pv)
			refused = true
		}
	}
	if refused {
		return c.invalidOp(pos)
	}
	var r *operand
	for _, pv := range p.pending {
		var op *operand
		c.inBranch(pv, func() {
			op = c.expr(pv.expr, other.typ)
			c.checkEscape(op, pv.scope)
			c.yieldOwned(op)
		})
		if op.mode == invalid {
			refused = true
		}
		r = op
	}
	if refused {
		return c.invalidOp(pos)
	}
	if p == a {
		return c.joinValues(r, other, want, pos)
	}
	return c.joinValues(other, r, want, pos)
}

// enumOf is t when it is an enum, or nil.
func enumOf(t types.Type) *types.Named {
	n, ok := t.(*types.Named)
	if !ok {
		return nil
	}
	if _, ok := n.Origin().Underlying().(*types.Enum); !ok {
		return nil
	}
	return n
}

// variantOf says which enums in scope have a variant named name.
func (c *Checker) variantOf(name string) string {
	es := c.variantEnums(name)
	return fmt.Sprintf("%s is a variant of %s", name, joinOr(es, " and of "))
}

// bareArgs checks the arguments of a refused bare variant, in its
// branch's scope, so what they name is still checked.
func (c *Checker) bareArgs(p *pendingVariant) {
	if p.call == nil {
		return
	}
	c.inBranch(p, func() {
		for _, a := range p.call.Args {
			c.expr(a.Value, nil)
		}
	})
}

// inBranch runs f as at the end of p's branch: in its scope, with its
// moves, so that a value another branch moved is not moved here too.
// What f moves is the branch's: added to its record, which a match
// merges after its last arm, and to the moves after the if or the
// match, where an if has merged its branches already.
func (c *Checker) inBranch(p *pendingVariant, f func()) {
	scope, moved := c.fn.scope, c.fn.moved
	c.fn.scope = p.scope
	c.fn.moved = map[*types.Var]token.Pos{}
	for v, at := range p.moved {
		c.fn.moved[v] = at
	}
	f()
	made := c.fn.moved
	c.fn.scope, c.fn.moved = scope, moved
	for v, at := range made {
		if _, before := p.moved[v]; before {
			continue
		}
		p.moved[v] = at
		if _, ok := p.record[v]; !ok {
			p.record[v] = at
		}
		if _, ok := c.fn.moved[v]; !ok {
			c.fn.moved[v] = at
		}
	}
}

// refuseBare refuses the bare variants no branch gave an enum to. When
// they are of different enums, one each, the error names both: an if
// or a match yields one type. Otherwise each is refused as a bare
// variant with no expected type is.
func (c *Checker) refuseBare(ps []*pendingVariant) {
	one := map[string]string{}
	for _, p := range ps {
		es := c.variantEnums(p.id.Name)
		if len(es) == 1 {
			one[p.id.Name] = es[0]
		}
	}
	if len(one) == len(uniqueNames(ps)) {
		var first *pendingVariant
		for _, p := range ps {
			if first == nil {
				first = p
			} else if one[p.id.Name] != one[first.id.Name] {
				c.errorf(first.id.At, "the branches end in variants of different enums, %s of %s and %s of %s, and an if or a match yields one type; qualify the one meant, %s.%s or %s.%s, or give the value its type",
					first.id.Name, one[first.id.Name], p.id.Name, one[p.id.Name], one[first.id.Name], first.id.Name, one[p.id.Name], p.id.Name)
				for _, q := range ps {
					q.done = true
					c.bareArgs(q)
				}
				return
			}
		}
	}
	// One enum that has them all, as M has both of if p { A(1.0) } else
	// { B } though N has a B too: each is qualified by it.
	var common []string
	for i, p := range ps {
		es := c.variantEnums(p.id.Name)
		if i == 0 {
			common = es
			continue
		}
		var keep []string
		for _, e := range common {
			for _, f := range es {
				if e == f {
					keep = append(keep, e)
				}
			}
		}
		common = keep
	}
	for _, p := range ps {
		p.done = true
		if len(ps) > 1 && len(common) == 1 {
			c.qualifyVariant(p.id, common[0])
		} else {
			c.undefinedVariant(p.id, nil)
		}
		c.bareArgs(p)
	}
}

func uniqueNames(ps []*pendingVariant) map[string]bool {
	m := map[string]bool{}
	for _, p := range ps {
		m[p.id.Name] = true
	}
	return m
}

// variantEnums is the enums in scope that have a variant named name,
// sorted.
func (c *Checker) variantEnums(name string) []string {
	if c.fn == nil || c.fn.scope == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for sc := c.fn.scope; sc != nil; sc = sc.Parent {
		for n, obj := range sc.Names() {
			tn, ok := obj.(*types.TypeName)
			if !ok || seen[n] {
				continue
			}
			if en := enumOf(tn.Type); en != nil && en.Origin().Underlying().(*types.Enum).Lookup(name) != nil {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sort.Strings(out)
	return out
}

// undefinedVariant refuses id, a name not in scope, when it is a
// variant of an enum in scope, saying how to name it: with a fix that
// qualifies it when one enum has it and none is expected. It reports
// whether it said so.
func (c *Checker) undefinedVariant(id *ast.Ident, want types.Type) bool {
	es := c.variantEnums(id.Name)
	switch {
	case len(es) == 0:
		return false
	case len(es) > 1:
		var qs []string
		for _, e := range es {
			qs = append(qs, e+"."+id.Name)
		}
		c.errorf(id.At, "undefined: %s; %s is a variant of %s, and a bare variant names one only where its enum is expected: write %s", id.Name, id.Name, joinOr(es, " and of "), joinOr(qs, " or "))
	case want != nil:
		c.errorf(id.At, "undefined: %s; %s is a variant of %s, not of %s, which is expected here", id.Name, id.Name, es[0], want)
	default:
		c.qualifyVariant(id, es[0])
	}
	return true
}

// qualifyVariant refuses the bare variant id, of the enum named en,
// with the fix that writes en.id.
func (c *Checker) qualifyVariant(id *ast.Ident, en string) {
	q := en + "." + id.Name
	c.fixf(id.At, c.edit("Write "+q, id.At.Offset, id.At.Offset, en+"."),
		"undefined: %s; %s is a variant of %s, and a bare variant needs its enum expected, which nothing says here: write %s, or give the value its type", id.Name, id.Name, en, q)
}

// joinOr joins xs with sep between the last two and commas before.
func joinOr(xs []string, sep string) string {
	if len(xs) <= 1 {
		return strings.Join(xs, "")
	}
	return strings.Join(xs[:len(xs)-1], ", ") + sep + xs[len(xs)-1]
}
