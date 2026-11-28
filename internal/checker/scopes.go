package checker

import (
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// The static checks of std/task's scopes (docs/scopes.md, step 2): a
// Scope is bound only by with, the block waits for it on every path that
// falls off its end, a handle is taken only once its scope has waited,
// and the scope's error type can hold the task.Error of a cancellation.
//
// Whether a scope has waited is path-sensitive, which the move state
// already is: with puts a marker for the scope among the moved
// variables, s.wait() takes it out, and since the move state is joined
// as a union, the marker is there wherever some path to it has not
// waited.

// scopeState is what the checker knows of the scopes and handles of
// the function being checked.
type scopeState struct {
	waitMark map[*types.Var]*types.Var // scope -> the marker of "not waited"
	handleOf map[*types.Var]*types.Var // handle -> the scope that started it
}

func isTaskType(t types.Type, name string) (*types.Named, bool) {
	n, ok := t.(*types.Named)
	return n, ok && n.Obj != nil && n.Obj.Pkg != nil && n.Obj.Pkg.Path == "task" && n.Obj.Name() == name
}

func isTaskMethod(fn *types.Func, recv, name string) bool {
	return fn != nil && fn.Pkg != nil && fn.Pkg.Path == "task" && fn.Recv != nil && fn.Recv.Obj.Name() == recv && fn.Name() == name
}

// inTaskPkg reports whether the function being checked is std/task's,
// which builds and takes apart the Scope it defines.
func (c *Checker) inTaskPkg() bool {
	fs := c.fn
	for fs != nil && fs.outer != nil {
		fs = fs.outer
	}
	return fs != nil && fs.fn != nil && fs.fn.Pkg != nil && fs.fn.Pkg.Path == "task"
}

const scopeWith = "a task.Scope is bound by with, so that its tasks end at a brace"

// scopeLet refuses a let that binds a scope.
func (c *Checker) scopeLet(s *ast.LetStmt, name string, t types.Type) {
	if _, ok := isTaskType(t, "Scope"); ok && !c.inTaskPkg() {
		c.errorf(s.At, "%s: write with %s = %s { ... }", scopeWith, name, c.callText(s.Value, "task.scope()"))
	}
}

// scopeParam refuses a parameter that takes a scope by own.
func (c *Checker) scopeParam(p *pkg, prm *types.Param, at token.Pos) {
	if _, ok := isTaskType(prm.Type, "Scope"); ok && prm.Mode == ast.Own && p.Path != "task" {
		c.errorf(at, "%s, and %s would take it out of its block: take it by borrow, %s: %s, which lets the function start tasks in the caller's scope", scopeWith, prm.Name, prm.Name, prm.Type)
	}
}

// scopeField refuses a field that holds a scope.
func (c *Checker) scopeField(n *types.Named, field string, ft types.Type, at token.Pos) {
	if _, ok := isTaskType(ft, "Scope"); ok && n.Obj.Pkg != nil && n.Obj.Pkg.Path != "task" {
		c.errorf(at, "%s, and a field of %s would let it outlive the block: remove the field %s, and pass the scope by borrow to what starts its tasks", scopeWith, n.Obj.Name(), field)
	}
}

// scopeBind starts tracking a scope that with binds as v.
func (c *Checker) scopeBind(v *types.Var, at token.Pos) {
	if _, ok := isTaskType(v.Type, "Scope"); !ok {
		return
	}
	if c.scopes.waitMark == nil {
		c.scopes.waitMark = map[*types.Var]*types.Var{}
		c.scopes.handleOf = map[*types.Var]*types.Var{}
	}
	m := types.NewVar(v.Name()+" not waited", at, types.Typ[types.Invalid])
	c.scopes.waitMark[v] = m
	c.fn.moved[m] = at
	c.fn.varLoop[m] = c.fn.loopDepth
}

// scopeEnd checks, at the end of a with's body, that every path falling
// off it has waited for the scope v.
func (c *Checker) scopeEnd(v *types.Var, end token.Pos) {
	m := c.scopes.waitMark[v]
	if m == nil {
		return
	}
	if _, open := c.fn.moved[m]; open && !c.fn.terminated {
		c.errorf(end, "the scope %s is not waited for when the block ends here; end the block with %s.wait()?, which returns the first error of its tasks", v.Name(), v.Name())
	}
	delete(c.fn.moved, m)
}

// scopeHandle records that the let binding v holds the handle a scope's
// start returned.
func (c *Checker) scopeHandle(v *types.Var, value ast.Expr) {
	if sv := c.startedBy(value); sv != nil {
		c.scopes.handleOf[v] = sv
	}
}

// startedBy gives the scope whose start call e is, or nil.
func (c *Checker) startedBy(e ast.Expr) *types.Var {
	call, ok := e.(*ast.CallExpr)
	if !ok || c.scopes.waitMark == nil {
		return nil
	}
	ci := c.info.Calls[call]
	if ci == nil || !isTaskSpawn(ci.Fn) {
		return nil
	}
	id, ok := ci.Recv.(*ast.Ident)
	if !ok {
		return nil
	}
	sv, _ := c.info.Uses[id].(*types.Var)
	if c.scopes.waitMark[sv] == nil {
		return nil
	}
	return sv
}

// scopeCall checks a call of std/task's Scope.new, Scope.wait and
// Handle.take, once callSig has.
func (c *Checker) scopeCall(callee *operand, e *ast.CallExpr, op *operand) {
	fn := callee.fn
	if fn == nil || fn.Pkg == nil || fn.Pkg.Path != "task" {
		return
	}
	switch {
	case isTaskMethod(fn, "Scope", "new") && op.mode == value && !c.inTaskPkg():
		c.scopeLifts(fn, e, op.typ)
	case isTaskMethod(fn, "Scope", "wait") && callee.recv != nil && callee.recv.v != nil:
		if m := c.scopes.waitMark[callee.recv.v]; m != nil {
			delete(c.fn.moved, m)
		}
	case isTaskMethod(fn, "Handle", "take") && callee.recv != nil:
		var sv *types.Var
		if hv := callee.recv.v; hv != nil {
			sv = c.scopes.handleOf[hv]
		} else {
			sv = c.startedBy(callee.recv.expr)
		}
		m := c.scopes.waitMark[sv]
		if _, open := c.fn.moved[m]; m != nil && open {
			c.errorf(e.At, "%s.take() reads the result of a task that may still be running; call %s.wait()? before it", c.callText(callee.recv.expr, "the handle"), sv.Name())
		}
	}
}

// scopeLifts checks that the error type of the scope new makes can hold
// a task.Error, the reason its tasks are cancelled (§7.2).
func (c *Checker) scopeLifts(fn *types.Func, e *ast.CallExpr, t types.Type) {
	n, ok := isTaskType(t, "Scope")
	if !ok || len(n.Args) != 1 {
		return
	}
	et := n.Args[0]
	if _, ok := et.(*types.TypeParam); ok {
		return
	}
	tn, ok := fn.Pkg.Scope.Lookup("Error").(*types.TypeName)
	if !ok || c.errorConversion(tn.Type, et) != nil {
		return
	}
	c.errorf(e.At, "task.Scope[%s] needs %s to hold a cancellation: add a variant Cancelled(task.Error), or use task.scope(), whose errors are boxed", et, et)
}

// callText is the source text of e, a name or a call, or else when
// the source is not there to take, as in a documentation example.
func (c *Checker) callText(e ast.Expr, alt string) string {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		if s := exprString(e); s != "value" {
			return s
		}
		return alt
	}
	start := leftmost(call.Fun)
	src, ok := c.srcs[c.file]
	if !ok || !call.End.IsValid() || !start.IsValid() || start.Offset < 0 || call.End.Offset >= len(src) || start.Offset >= call.End.Offset {
		return alt
	}
	return strings.TrimSpace(string(src[start.Offset : call.End.Offset+1]))
}
