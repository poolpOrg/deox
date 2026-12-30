package checker

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// A function type that keeps a parameter, `fn(own Conn) -> int`, is
// met by a function that only borrows it (#608 step 10, the adapter,
// as for an interface's method): with modes read from bodies, a
// function that only reads its parameter lends it, and would no longer
// be accepted where one that takes it is wanted. The value is dropped
// once the function has returned.
//
// Nothing is asked of the backends: the function, named or held in a
// variable, is replaced where it is used by the closure a program
// would have written,
//
//	fn(a: own Conn) -> int => reads(a)
//
// whose parameter is the closure's own and ends with it, on a panic of
// the function too. The reverse, a function that keeps where the type
// only lends, stays an error: the caller would go on using a value
// that is gone.

// lendsFor reports whether have is the signature want but for
// parameters that want keeps and have only borrows, one at least.
func lendsFor(want, have *types.Signature) bool {
	if want == nil || have == nil || len(want.Params) != len(have.Params) || want.Extern != "" || have.Extern != "" {
		return false
	}
	lends := false
	as := *have
	as.Params = make([]*types.Param, len(have.Params))
	for i, p := range have.Params {
		as.Params[i] = p
		if want.Params[i].Mode == ast.Own && p.Mode == ast.Borrow {
			q := *p
			q.Mode = ast.Own
			as.Params[i] = &q
			lends = true
		}
	}
	as.Plain = want.Plain
	as.Shares = want.Shares
	return lends && types.Identical(&as, want)
}

// adaptFn makes op, a function that lends where want keeps, the
// closure that stands for it, and reports whether it did: the
// function is one a name says, so that naming it again in the closure
// is the same function.
func (c *Checker) adaptFn(op *operand, want *types.Signature) bool {
	var callee ast.Expr
	switch x := unparenExpr(op.expr).(type) {
	case *ast.Ident:
		callee = &ast.Ident{At: x.At, Name: x.Name}
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		if !ok {
			return false
		}
		callee = &ast.SelectorExpr{At: x.At, X: &ast.Ident{At: id.At, Name: id.Name}, Sel: x.Sel}
	default:
		return false
	}
	orig := op.expr
	pos := op.pos
	lit := &ast.FuncLit{At: pos, ParamsEnd: pos}
	call := &ast.CallExpr{At: pos, Fun: callee, End: pos}
	for i, p := range want.Params {
		name := fmt.Sprintf("a%d_", i)
		lit.Params = append(lit.Params, &ast.Param{At: pos, Name: name})
		var arg ast.Expr = &ast.Ident{At: pos, Name: name}
		if p.Mode == ast.Mut {
			arg = &ast.UnaryExpr{At: pos, Op: token.AND, X: arg}
		}
		call.Args = append(call.Args, &ast.Arg{At: pos, Value: arg})
	}
	if want.Result == nil {
		// A function that returns nothing: its call is a statement.
		lit.Body = &ast.Block{At: pos, Stmts: []ast.Stmt{&ast.ExprStmt{X: call}}, End: pos}
	} else {
		lit.Expr = call
	}
	before := len(c.errors)
	r := c.funcLit(lit, want)
	if len(c.errors) > before || r == nil || r.mode != value {
		// The closure does not check: said as what the program wrote.
		c.errors = c.errors[:before]
		return false
	}
	c.info.FnAdapts[orig] = lit
	delete(c.info.FuncRefs, orig)
	*op = *r
	op.expr = orig
	op.pos = pos
	c.info.Types[orig] = op.typ
	return true
}

// keepsWhereLent is the reason a function is not of a function type
// when the only difference is a parameter the type lends and the
// function keeps, for the end of the error; "" otherwise.
func keepsWhereLent(want, have *types.Signature) string {
	if !lendsFor(have, want) {
		return ""
	}
	for i, p := range have.Params {
		if p.Mode == ast.Own && want.Params[i].Mode == ast.Borrow {
			return fmt.Sprintf("; the type only lends %s, and the function keeps it", p.Name)
		}
	}
	return ""
}
