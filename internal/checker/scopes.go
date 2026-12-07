package checker

import (
	"fmt"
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
	waitMark map[*types.Var]*types.Var  // scope -> the marker of "not waited"
	handleOf map[*types.Var]*types.Var  // handle -> the scope that started it
	holds    map[*types.Var][]scopeHold // scope -> what its tasks borrow
}

// scopeHold is a variable a task of a scope borrows from the frame of
// the with, and whether the task changes it.
type scopeHold struct {
	v       *types.Var
	changes bool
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
	delete(c.scopes.holds, v)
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

// startedOn gives the scope a call of Scope.start is made on, when a
// with of the function being checked binds it, and whether the call is
// in a loop inside that with.
func (c *Checker) startedOn(callee *operand) (*types.Var, bool) {
	if callee.recv == nil || callee.recv.v == nil {
		return nil, false
	}
	sv := callee.recv.v
	m := c.scopes.waitMark[sv]
	if m == nil || sv.Depth != c.fn.depth {
		return nil, false
	}
	return sv, c.fn.loopDepth > c.fn.varLoop[m]
}

// scopeBorrow decides how a task of the scope sv captures v (docs/scopes.md,
// step 5), and reports whether it did: a variable declared before the
// with is borrowed, through a pointer in the environment, and held by
// the task until the scope waits; a borrow local is borrowed when it
// derives from such a variable. Anything else, and a trivial value the
// task only reads, is captured as before: false.
func (c *Checker) scopeBorrow(ci *ClosureInfo, sv, v *types.Var, pos token.Pos, changes, inLoop bool, depth int) bool {
	if depth != sv.Depth {
		return false
	}
	before := func(x *types.Var) bool {
		return x != nil && x.Pkg == nil && x.Depth == sv.Depth && x.Pos().Offset < sv.Pos().Offset
	}
	s := sv.Name()
	if v.Borrowed && !v.IsParam && !before(v) {
		// A borrow made in the body, a loop variable say: it may be
		// copied into the task when what it borrows outlives the with.
		root := borrowRoot(v)
		if (root == nil || root == v || !before(root)) && c.copyLet(v, fmt.Sprintf("since a task reads it at line %d", pos.Line)) {
			// A let of a value, of what does not outlive the with:
			// the let becomes a copy (SPEC §2.9), which the task
			// captures as it does any variable of the body.
			return false
		}
		switch {
		case root == nil || root == v || (root.Borrowed && !root.IsParam):
			c.errorf(pos, "the task borrows %s, which the checker cannot trace to a variable declared before the with; capture an owned copy: %s before %s.start", v.Name(), ownCopy(v), s)
			return true
		case !before(root):
			c.errorf(pos, "the task borrows %s, which derives from %s, declared inside this with block and dropped before the scope waits; declare %s before the with, or capture an owned copy: %s", v.Name(), root.Name(), root.Name(), ownCopy(v))
			return true
		}
		c.checkNotMoved(v, pos)
		if !c.scopeShareable(v, pos) {
			return true
		}
		c.scopeHold(sv, root, false, pos)
		return true
	}
	if !before(v) {
		return false
	}
	if types.IsTrivial(v.Type) && !changes {
		if v.Borrowed || (v.IsParam && v.Mode != ast.Own) {
			// A view, a slice say: its bits are copied, and what it
			// shows is held as read.
			c.checkNotMoved(v, pos)
			c.scopeHold(sv, borrowRoot(v), false, pos)
			return true
		}
		// Copied into the task where it starts: a read by the frame
		// then, of what another task may be changing.
		c.scopeConflict(sv, v, pos)
		return false
	}
	c.checkNotMoved(v, pos)
	if !c.scopeShareable(v, pos) {
		return true
	}
	if changes && inLoop {
		c.errorf(pos, "this task changes %s and is started in a loop, so several would change it at once; collect the parts through handles instead", v.Name())
		return true
	}
	if ci.ByRef == nil {
		ci.ByRef = map[*types.Var]bool{}
	}
	ci.ByRef[v] = changes
	c.scopeHold(sv, borrowRoot(v), changes, pos)
	return true
}

// scopeShareable refuses a borrow by a task of what other tasks, or
// the parent, may read at the same time without being shareable.
func (c *Checker) scopeShareable(v *types.Var, pos token.Pos) bool {
	if types.IsTrivial(v.Type) || (types.IsShareable(v.Type) && !unsharedParam(v.Type)) {
		return true
	}
	c.needf(v.Type, "shareable", pos, "the task borrows %s, of type %s, which is not shareable (SPEC §6.3): tasks run on other threads at once. Put it in a sync.mutex, or move it into one task", v.Name(), v.Type)
	return false
}

// scopeHold records that a task of sv borrows v, refusing a borrow that
// conflicts with another task's: two that change v, or one that changes
// it while another reads it.
func (c *Checker) scopeHold(sv, v *types.Var, changes bool, pos token.Pos) {
	if v == nil || c.scopeConflictOf(sv, v, changes, pos) {
		return
	}
	if c.scopes.holds == nil {
		c.scopes.holds = map[*types.Var][]scopeHold{}
	}
	for i, h := range c.scopes.holds[sv] {
		if h.v == v {
			c.scopes.holds[sv][i].changes = h.changes || changes
			return
		}
	}
	c.scopes.holds[sv] = append(c.scopes.holds[sv], scopeHold{v: v, changes: changes})
}

// scopeUse refuses a use by the frame of the with of what a task of a
// scope that has not waited on every path borrows: any use of what a
// task changes, and a change of what a task reads.
func (c *Checker) scopeUse(v *types.Var, pos token.Pos, change bool) {
	for sv, hs := range c.scopes.holds {
		if c.fn.depth != sv.Depth {
			continue
		}
		if _, open := c.fn.moved[c.scopes.waitMark[sv]]; !open {
			continue
		}
		for _, h := range hs {
			if h.v != v {
				continue
			}
			s := sv.Name()
			switch {
			case h.changes && change:
				c.errorf(pos, "%s is changed by a task of the scope %s, so it cannot be changed here; change it after %s.wait()?", v.Name(), s, s)
			case h.changes:
				c.errorf(pos, "%s is changed by a task of the scope %s, so it cannot be read here; read it after %s.wait()?", v.Name(), s, s)
			case change:
				c.errorf(pos, "%s is read by a task of the scope %s, so it cannot be changed here; change it after %s.wait()?", v.Name(), s, s)
			}
			return
		}
	}
}

// unsharedParam reports whether t mentions a type parameter that is not
// bounded shareable: generic code is checked once, at its declaration
// (SPEC §3.1), so a T a task borrows must be known to cross.
func unsharedParam(t types.Type) bool {
	switch x := t.(type) {
	case *types.TypeParam:
		return !types.IsShareable(x)
	case *types.Named:
		for _, a := range x.Args {
			if unsharedParam(a) {
				return true
			}
		}
	case *types.Slice:
		return unsharedParam(x.Elem)
	case *types.Array:
		return unsharedParam(x.Elem)
	case *types.Ref:
		return unsharedParam(x.Elem)
	case *types.Chan:
		return unsharedParam(x.Elem)
	case *types.Tuple:
		for _, e := range x.Elems {
			if unsharedParam(e) {
				return true
			}
		}
	}
	return false
}

// scopeConflict refuses a task's read of v, copied where it starts,
// while another task of sv changes it.
func (c *Checker) scopeConflict(sv, v *types.Var, pos token.Pos) {
	c.scopeConflictOf(sv, v, false, pos)
}

// scopeConflictOf reports, and refuses, a task's use of v that another
// task of sv already holds against: two that change it, or one that
// changes it and one that reads it.
func (c *Checker) scopeConflictOf(sv, v *types.Var, changes bool, pos token.Pos) bool {
	s := sv.Name()
	for _, h := range c.scopes.holds[sv] {
		if h.v != v || (!h.changes && !changes) {
			continue
		}
		if h.changes && changes {
			c.errorf(pos, "two tasks of the scope %s change %s; give each task a variable of its own, or return each part through its handle and add them after %s.wait()?", s, v.Name(), s)
		} else {
			c.errorf(pos, "a task of the scope %s changes %s and another reads it; give each task a variable of its own, or return the part through its handle and read it after %s.wait()?", s, v.Name(), s)
		}
		return true
	}
	return false
}

// ownCopy is the statement that gives a task a copy of its own of the
// borrow v: a let for a value, which is copied where it is taken, and
// a written .copy() for what is not one.
func ownCopy(v *types.Var) string {
	if types.IsValue(v.Type) && !isView(v.Type) {
		return fmt.Sprintf("let %s = %s", v.Name(), v.Name())
	}
	return fmt.Sprintf("let %s = %s.copy()", v.Name(), v.Name())
}
