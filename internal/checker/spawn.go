package checker

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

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
