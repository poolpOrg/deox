package checker

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// `@trap` before the method behind an operator lets the method fail:
// it returns Result[T, E] where the operator needs a T, and the
// operator calls it and panics on Err, naming the operation and the
// error, as integer arithmetic traps on overflow. The method is
// unchanged, and code that must handle the failure as a value calls
// it by name (SPEC §3.1).

// trapMethods are the methods an operator calls, with the operands
// each takes besides the receiver.
var trapMethods = map[string]int{"add": 1, "sub": 1, "mul": 1, "div": 1, "rem": 1, "neg": 0}

// checkTraps refuses `@trap` anywhere but before such a method: a
// method of a type, named for an operator, of the operator's shape but
// for its result, a Result[T, E] whose E is an Error, which says what
// went wrong.
func (c *Checker) checkTraps(p *pkg) {
	for _, fd := range p.funcs {
		a := attrOf(fd.decl.Attrs, "trap")
		if a == nil || fd.obj.Sig == nil {
			continue
		}
		c.file = fd.file
		d := fd.decl
		if len(a.Args) > 0 {
			c.errorf(a.At, "`@trap` takes no argument; remove (...)")
		}
		nargs, named := trapMethods[d.Name]
		sig := fd.obj.Sig
		if d.Receiver == nil || !named || sig.Recv == nil {
			c.errorf(a.At, "`@trap` goes before the method behind an operator, add, sub, mul, div, rem or neg, and %s is not one: an operator calls it, and panics when it fails", d.Name)
			continue
		}
		t := sig.Recv.Type
		res := c.fallibleOperator(fd.obj, t, nargs)
		rn, ok := res.(*types.Named)
		if !ok || rn.Origin() != c.resultType {
			shape := fmt.Sprintf("fn (a: %s) %s(b: %s) -> Result[%s, E]", t, d.Name, t, t)
			if nargs == 0 {
				shape = fmt.Sprintf("fn (a: %s) %s() -> Result[%s, E]", t, d.Name, t)
			}
			c.errorf(a.At, "`@trap` is for a method that can fail, %s, its operands borrowed and of the one type, and %s.%s is not; a method of the type itself needs no `@trap`", shape, t, d.Name)
			continue
		}
		if _, ok := c.implements(rn.Args[1], c.errorType); !ok {
			c.errorf(a.At, "`@trap` panics with the error's message, and %s has no message() -> string; give it one, as an Error has", rn.Args[1])
		}
	}
}

// traps reports whether fn, whose result res is what an operator
// cannot return, is `@trap` and fails with a Result whose error says
// what went wrong; checkTraps has refused it otherwise.
func (c *Checker) traps(fn *types.Func, res types.Type) bool {
	if fn.Decl == nil || attrOf(fn.Decl.Attrs, "trap") == nil {
		return false
	}
	rn, ok := res.(*types.Named)
	if !ok || rn.Origin() != c.resultType {
		return false
	}
	_, ok = c.implements(rn.Args[1], c.errorType)
	return ok
}

// trapOperator checks node, an operator whose method is `@trap`, as
// trapped(recv.name(args), "T op"): the prelude's trapped returns what
// Ok holds and panics with the error's message on Err, so that every
// backend and the build-time evaluator compile one call, as for any
// operator.
func (c *Checker) trapOperator(node, recv ast.Expr, args []ast.Expr, t types.Type, name string, before moveState, want types.Type) *operand {
	c.restore(before)
	at := node.Pos()
	inner := &ast.CallExpr{At: at, Fun: &ast.SelectorExpr{At: at, X: recv, Sel: name}, End: at}
	for _, a := range args {
		inner.Args = append(inner.Args, &ast.Arg{At: a.Pos(), Value: a})
	}
	fun := &ast.Ident{At: at, Name: "trapped"}
	c.trapIdents[fun] = true
	label := &ast.BasicLit{At: at, Kind: token.STRING, Lit: fmt.Sprintf("%s %s", t, trapOp(node, name))}
	call := &ast.CallExpr{At: at, Fun: fun, Args: []*ast.Arg{{At: at, Value: inner}, {At: at, Value: label}}, End: at}
	c.info.OpCalls[node] = call
	return c.expr(call, want)
}

// trapOp is how a panic names the operation: +, -, *, / or %, and
// unary - for neg.
func trapOp(node ast.Expr, name string) string {
	switch name {
	case "add":
		return "+"
	case "sub":
		return "-"
	case "mul":
		return "*"
	case "div":
		return "/"
	case "rem":
		return "%"
	}
	return "unary -"
}
