package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// drop(x), the prelude's builtin, ends x where it is called (SPEC
// §2.9): it is how a body says that it keeps a parameter it only
// reads. Its parameter is `own`, so a resource moves into it as into
// any function that keeps, and a parameter given to it is kept by the
// function that calls it (modes.go). A value is copied where it is
// taken and would live on; dropped holds it to the same rule, so that
// drop means one thing: the name is gone after the call.

// isDrop reports whether fn is the prelude's drop.
func isDrop(fn *types.Func) bool {
	return fn != nil && fn.Builtin && fn.Recv == nil && fn.Pkg != nil && fn.Pkg.Path == "prelude" && fn.Name() == "drop"
}

// dropped marks the variable that arg names, a value the call has
// copied, as moved by it: a use of it after drop(x) is a use after a
// move, and the copy the call took, being its last use, is the value
// itself (valuecopy.go). A resource was moved by the call already, a
// trivial value has nothing to end, and a variable of the function
// around a closure is not the closure's to end.
func (c *Checker) dropped(arg ast.Expr) {
	id, ok := unparenExpr(arg).(*ast.Ident)
	if !ok || c.fn == nil {
		return
	}
	v, ok := c.info.Uses[id].(*types.Var)
	if !ok || v.Pkg != nil || v.Type == nil || types.IsTrivial(v.Type) {
		return
	}
	if v.Depth != c.fn.depth {
		// A closure's use of a variable of the function around it: a
		// resource is held to the closure's rule by the call, and a
		// value is not the closure's to end.
		if at, moved := c.fn.moved[v]; moved && at == id.At {
			c.noteDrop(v, at)
		}
		return
	}
	if at, moved := c.fn.moved[v]; moved {
		if at == id.At {
			c.noteDrop(v, at) // a resource, which the call has moved
		}
		return
	}
	c.fn.moved[v] = id.At
	c.noteDrop(v, id.At)
}

// noteDrop records that v's move at pos is a drop(v), for the message
// of a use after it.
func (c *Checker) noteDrop(v *types.Var, pos token.Pos) {
	if c.modes.drops == nil {
		c.modes.drops = map[moveAt]bool{}
	}
	c.modes.drops[moveAt{v, pos}] = true
}
