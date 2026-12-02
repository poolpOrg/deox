package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// checkSpawnCall holds `spawn f(args)` to the calls a task can be
// started on: the callee and every operand are evaluated now and
// handed to the task, which may outlive the frame that spawned it. A
// named function, a method that owns its receiver, and a function
// value that may cross tasks qualify; anything else is written as a
// spawned closure, which says what it captures.
func (c *Checker) checkSpawnCall(s *ast.SpawnStmt, call *ast.CallExpr) {
	ci := c.info.Calls[call]
	if ci == nil {
		return
	}
	closure := "spawn a closure instead: spawn fn() { ... }"
	switch ci.Kind {
	case CallFunc:
	case CallValue:
		if _, lit := unparenExpr(call.Fun).(*ast.FuncLit); lit {
			var fix *token.Fix
			if len(call.Args) == 0 && call.End.IsValid() {
				fix = c.edit("Spawn the closure: remove the ()", call.At.Offset, call.End.Offset+1, "")
			}
			c.fixf(s.At, fix, "spawn takes the closure itself, not a call of it: write spawn fn() { ... } without the ()")
		} else if t := c.info.Types[call.Fun]; t != nil && !types.IsShareable(t) {
			c.errorf(call.Fun.Pos(), "spawn calls %s, a function value of type %s that is not shareable: it may carry an environment that belongs to this task (SPEC §6.3). Name a function, bound the type '+ shareable', or %s", exprString(call.Fun), t, closure)
		}
	case CallMethod:
		switch {
		case ci.Dynamic:
			c.errorf(s.At, "spawn cannot start a task on a method reached through an interface or a type parameter; %s", closure)
		case ci.Derefs > 0:
			c.errorf(s.At, "spawn cannot start a task on a method called through a handle: the task would borrow the object; %s, with a copy of the handle", closure)
		case ci.Fn != nil && ci.Fn.Builtin:
			c.errorf(s.At, "spawn cannot start a task on a built-in method; %s", closure)
		case ci.Sig != nil && ci.Sig.Recv != nil && ci.Sig.Recv.Mode != ast.Own && ci.Recv != nil && !types.IsTrivial(c.info.Types[ci.Recv]):
			c.errorf(s.At, "spawn passes the receiver %s by borrow, but the task may outlive it; declare the method with an 'own' receiver, or %s", exprString(ci.Recv), closure)
		}
	default:
		c.errorf(s.At, "spawn starts a task on a call of a function or a method; %s", closure)
	}
}

// isTaskSpawn reports whether fn is std/task's Scope.start, whose
// argument is the body of a task: a closure there captures by move and
// what it captures must be shareable, as for spawn fn() { ... }
// (docs/scopes.md).
func isTaskSpawn(fn *types.Func) bool {
	return fn != nil && fn.Pkg != nil && fn.Pkg.Path == "task" && fn.Recv != nil && fn.Recv.Obj.Name() == "Scope" && fn.Name() == "start"
}

// isGroupStart reports whether fn is std/task's Group.start, whose
// argument is the body of a task that outlives the call: a closure
// there captures by move, what it captures must be shareable, and, as
// a scope's task, it moves none of its captures out.
func isGroupStart(fn *types.Func) bool {
	return fn != nil && fn.Pkg != nil && fn.Pkg.Path == "task" && fn.Recv != nil && fn.Recv.Obj.Name() == "Group" && fn.Name() == "start"
}

// isTaskLaunch reports whether fn is std/task's launch, which runs its
// closure as a new task: what the closure captures crosses to it.
func isTaskLaunch(fn *types.Func) bool {
	return fn != nil && fn.Pkg != nil && fn.Pkg.Path == "task" && fn.Recv == nil && fn.Name() == "launch"
}

// unparenExpr strips the parentheses around an expression.
func unparenExpr(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}
