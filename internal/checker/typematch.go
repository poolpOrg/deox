package checker

import (
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// ParamMatch describes a `match type T`: the type parameter, and per arm
// the types it is for, nil for _.
type ParamMatch struct {
	Param *types.TypeParam
	Arms  [][]types.Type
}

// matchTypeParam checks `match type T { ... }` on a type parameter of
// the function or its receiver (docs/tensors.md): each arm names types
// T's bounds allow, and is checked once, with T that type when it names
// one; a last _ arm takes every other type. Code generation keeps, per
// instance, the first arm T is.
func (c *Checker) matchTypeParam(e *ast.MatchExpr, want types.Type) *operand {
	id := e.Subject.(*ast.Ident)
	tp := c.matchedParam(id)
	if tp == nil {
		return c.invalidOp(e.At)
	}
	info := &ParamMatch{Param: tp}
	bound := paramBound(tp)
	wild := false
	var seen []types.Type
	var result *operand
	saved := c.snapshot()
	var branchMoves []map[*types.Var]token.Pos
	var branchTerm []bool
	allTerm := true
	for _, arm := range e.Arms {
		if arm.Guard != nil {
			c.errorf(arm.Guard.Pos(), "an arm of a match type has no guard: it is chosen when the program is built")
		}
		var arms []types.Type
		switch pat := arm.Pattern.(type) {
		case *ast.WildcardPat:
			if wild {
				c.errorf(pat.At, "a second _ arm is never chosen")
			}
			wild = true
		case *ast.TypePat:
			if wild {
				c.errorf(pat.At, "this arm is after _ and is never chosen")
			}
			for _, at := range pat.Types {
				t := c.typeOf(at, c.fn.scope)
				if t == types.Typ[types.Invalid] {
					continue
				}
				if c.armTypeOK(tp, bound, t, seen, at.Pos()) {
					arms = append(arms, t)
					seen = append(seen, t)
				}
			}
		default:
			c.errorf(arm.Pattern.Pos(), "an arm of match type %s names types, f32 | f64, or is _", tp.Name)
		}
		info.Arms = append(info.Arms, arms)
		c.restore(saved)
		c.pushScope()
		if len(arms) == 1 {
			// In the arm, T is the one type it names: a Tensor[T] is
			// a Tensor[f32] there, and a T an f32.
			tp.Narrow = arms[0]
		}
		var op *operand
		if be, ok := arm.Body.(*ast.BlockExpr); ok {
			op = c.blockValue(be.Block, want)
		} else {
			op = c.expr(arm.Body, want)
		}
		if want != nil && op.mode == value && !isNever(op.typ) && tp.Narrow != nil {
			// What the arm gives, an f32 where T is wanted, is a T to
			// the arms around it, which do not see T narrowed.
			c.assignTo(op, want, "the value of the arm", op.pos)
			given := *op
			given.typ = want
			op = &given
		}
		tp.Narrow = nil
		c.yieldOwned(op)
		if op.mode == novalue && op.noval == nil {
			op.noval = noValueOf(arm.At, "arm", arm.Body)
		}
		c.checkEscape(op, c.fn.scope)
		c.popScope()
		branchMoves = append(branchMoves, c.fn.moved)
		branchTerm = append(branchTerm, c.fn.terminated)
		if !c.fn.terminated {
			allTerm = false
		}
		switch {
		case result == nil:
			result = op
		case op.mode == invalid || result.mode == invalid:
		case op.mode == value && isNever(op.typ):
		case result.mode == value && isNever(result.typ):
			result = op
		default:
			result = c.joinValues(result, op, want, arm.At)
		}
	}
	c.restore(saved)
	for i, m := range branchMoves {
		if !branchTerm[i] {
			for mv, p := range m {
				c.fn.moved[mv] = p
			}
		}
	}
	c.fn.terminated = allTerm && len(e.Arms) > 0
	if !wild {
		c.errorf(e.At, "match type %s has no arm for every type %s may be: %s is any %s; add a last arm _ => ...", tp.Name, tp.Name, tp.Name, bound)
	}
	c.info.ParamMatches[e] = info
	if result == nil {
		return &operand{mode: novalue, typ: types.Unit, pos: e.At, isUnit: true}
	}
	return result
}

// matchedParam resolves the subject of a match type T to the type
// parameter it names, or says what it is instead.
func (c *Checker) matchedParam(id *ast.Ident) *types.TypeParam {
	obj := c.fn.scope.Lookup(id.Name)
	if v, ok := obj.(*types.Var); ok {
		if _, ok := v.Type.(*types.FieldHandle); ok {
			c.errorf(id.At, "%s is the handle of a fields loop; its field's type is %s.type: match type %s.type", id.Name, id.Name, id.Name)
			return nil
		}
	}
	tn, ok := obj.(*types.TypeName)
	tp, isParam := types.Type(nil), false
	if ok {
		tp, isParam = tn.Type.(*types.TypeParam)
	}
	p, _ := tp.(*types.TypeParam)
	switch {
	case !isParam || p.Index < 0:
		c.errorf(id.At, "match type takes a type parameter of the function or its receiver, match type T, or a field's type, match type f.type; %s is neither", id.Name)
		return nil
	case p.IsConst():
		c.errorf(id.At, "%s is a constant parameter, a number and not a type; compare it in an if: if %s == 4 { ... }", id.Name, id.Name)
		return nil
	case p.Unit != nil:
		c.errorf(id.At, "%s is a unit parameter, a unit and not a type; match type takes a type parameter", id.Name)
		return nil
	}
	c.info.Uses[id] = tn
	return p
}

// armTypeOK checks a type an arm of match type T names: a type with no
// type parameter in it, that T's bounds allow and no earlier arm named.
func (c *Checker) armTypeOK(tp *types.TypeParam, bound string, t types.Type, seen []types.Type, pos token.Pos) bool {
	if types.IsRequirement(t) {
		c.errorf(pos, "%s is an interface; an arm of match type %s names types, which %s then is in the arm: name the types that satisfy %s, or use _", t, tp.Name, tp.Name, t)
		return false
	}
	if containsParam(t) {
		c.errorf(pos, "%s has a type parameter in it, and %s is the type an arm of match type %s names: name a type with none, or use _", t, tp.Name, tp.Name)
		return false
	}
	for _, b := range tp.Bounds {
		n, ok := b.(*types.Named)
		if !ok || !types.IsRequirement(n) {
			continue
		}
		if _, ok := c.implements(t, n); !ok {
			c.errorf(pos, "an arm of match type %s names %s, which %s: %s never is; remove the arm", tp.Name, t, tp.Name, bound)
			return false
		}
	}
	for _, s := range seen {
		if types.Identical(s, t) {
			c.errorf(pos, "an earlier arm names %s, and this one is never chosen for it; remove it", t)
			return false
		}
	}
	return true
}

// paramBound is what a type parameter's bounds say, numeric + hashable,
// or type when it has none.
func paramBound(tp *types.TypeParam) string {
	if len(tp.Bounds) == 0 {
		return "type"
	}
	var parts []string
	for _, b := range tp.Bounds {
		parts = append(parts, b.String())
	}
	return strings.Join(parts, " + ")
}
