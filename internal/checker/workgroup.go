package checker

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Workgroups (docs/gpu.md, "Kernels"): `@kernel(workgroup: N)` runs the
// kernel's invocations in groups of N. A parameter tile: shared [N]T is
// the group's memory, which gpu.Device.run takes no argument for;
// gpu.local_index() and gpu.group_index() say where an invocation is;
// gpu.barrier() makes the group's writes before it visible after it.
// Every invocation of a group reaches each barrier: a barrier is a
// statement of the kernel's own body, at its top level or in for loops
// over ranges whose bounds are the same for the whole group, and a
// kernel with a barrier has no return. Between barriers an invocation
// writes the tile only at its own local index.

// MaxWorkgroup is the largest group a kernel may ask for: what every
// Vulkan device runs (maxComputeWorkGroupInvocations is at least 128,
// and 1024 on every desktop device; a smaller one refuses the dispatch).
const MaxWorkgroup = 1024

// KernelWorkgroup is the N of fn's `@kernel(workgroup: N)`, or 0 when the
// kernel names none or fn is no kernel.
func KernelWorkgroup(fn *types.Func) int {
	if fn == nil || fn.Decl == nil {
		return 0
	}
	for _, a := range fn.Decl.Attrs {
		if a.Name != "kernel" {
			continue
		}
		for i, x := range a.Args {
			if a.ArgNames != nil && a.ArgNames[i] == "workgroup" {
				return workgroupSize(x)
			}
		}
	}
	return 0
}

// workgroupSize is the value of x, a literal power of two up to
// MaxWorkgroup, or 0.
func workgroupSize(x ast.Expr) int {
	lit, ok := x.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return 0
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(lit.Lit, "_", ""), 0, 32)
	if err != nil || n < 1 || n > MaxWorkgroup || n&(n-1) != 0 {
		return 0
	}
	return int(n)
}

// checkKernelAttr checks `@kernel`'s arguments: none, or workgroup: N.
func (c *Checker) checkKernelAttr(a *ast.Attr) {
	for i, x := range a.Args {
		name := ""
		if a.ArgNames != nil {
			name = a.ArgNames[i]
		}
		switch {
		case i > 0:
			c.errorf(x.Pos(), "@kernel takes one argument, workgroup: N; remove this one")
		case name == "":
			c.fixf(x.Pos(), c.edit("Name the argument workgroup", x.Pos().Offset, x.Pos().Offset, "workgroup: "),
				"@kernel's argument is written by name, as the number of invocations of a group: @kernel(workgroup: %s)", seedsText(x))
		case name != "workgroup":
			c.errorf(x.Pos(), "@kernel has no argument %s; it takes workgroup: N, the number of invocations of a group: @kernel(workgroup: 64)", name)
		case workgroupSize(x) == 0:
			c.errorf(x.Pos(), "workgroup is the number of invocations of a group, a literal power of two from 1 to %d, which every device runs: @kernel(workgroup: 64)", MaxWorkgroup)
		}
	}
}

// KernelBarriers reports whether the kernel fn calls gpu.barrier(): its
// groups' invocations then run each to the barrier before any goes on,
// which gpu.cpu() does by running them as tasks.
func KernelBarriers(info *Info, fn *types.Func) bool {
	if fn == nil || fn.Decl == nil || fn.Decl.Body == nil {
		return false
	}
	found := false
	walkChildren(fn.Decl.Body, func(n any) bool {
		if x, ok := n.(*ast.CallExpr); ok {
			if ci := info.Calls[x]; ci != nil && isGPU(ci.Fn, "", "barrier") {
				found = true
			}
		}
		return !found
	})
	return found
}

// gpuGroupCall is the name of std/gpu's local_index, group_index or
// barrier that x calls, or "".
func (c *Checker) gpuGroupCall(x *ast.CallExpr) string {
	ci := c.info.Calls[x]
	if ci == nil || ci.Fn == nil {
		return ""
	}
	for _, name := range []string{"local_index", "group_index", "barrier"} {
		if isGPU(ci.Fn, "", name) {
			return name
		}
	}
	return ""
}

// groupCallsOutside refuses gpu.local_index, group_index and barrier in
// fd, a function that is not a kernel.
func (c *Checker) groupCallsOutside(fd *funcDecl) {
	walkChildren(fd.decl.Body, func(n any) bool {
		if x, ok := n.(*ast.CallExpr); ok {
			if name := c.gpuGroupCall(x); name != "" {
				c.errorf(x.At, "gpu.%s() is called in a @kernel(workgroup: N) function's own body, and %s is no kernel: call it in the kernel and pass what it returns", name, fd.decl.Name)
			}
		}
		return true
	})
}

// workgroup checks a kernel's group: its shared parameters, its calls
// of local_index, group_index and barrier, where its barriers are, and
// how it writes its tiles.
func (k *kernelPass) workgroup(fd *funcDecl) {
	c := k.c
	n := KernelWorkgroup(fd.obj)
	d := fd.decl
	tiles := map[*types.Var]bool{}
	for i, p := range fd.obj.Sig.Params {
		if !p.Shared || i >= len(d.Params) {
			continue
		}
		if v := c.info.Defs[d.Params[i]]; v != nil {
			tiles[v] = true
		}
	}
	barriers := false
	walkChildren(d.Body, func(x any) bool {
		call, ok := x.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := c.gpuGroupCall(call)
		if name == "" {
			return true
		}
		if name == "barrier" {
			barriers = true
		}
		if n == 0 {
			c.errorf(call.At, "gpu.%s() is a group's, and %s runs in no group of its own: write @kernel(workgroup: 64) before fn %s", name, d.Name, d.Name)
		}
		return true
	})
	if barriers {
		k.barrierPlaces(fd)
		walkChildren(d.Body, func(x any) bool {
			if _, isLit := x.(*ast.FuncLit); isLit {
				return false
			}
			if r, ok := x.(*ast.ReturnStmt); ok {
				c.errorf(r.At, "%s calls gpu.barrier(), which every invocation of a group reaches, and a return would leave the others waiting: write the rest under an if instead", d.Name)
			}
			return true
		})
	}
	if len(tiles) > 0 {
		k.tileWrites(fd, tiles)
	}
}

// sharedParam checks the parameter p of the kernel fd, written shared:
// an array of N of a kernel's values, N the kernel's group.
func (k *kernelPass) sharedParam(fd *funcDecl, p *types.Param, at token.Pos) bool {
	c := k.c
	n := KernelWorkgroup(fd.obj)
	if n == 0 {
		c.errorf(at, "%s is shared, a group's memory, and %s runs in no group: write @kernel(workgroup: N) before fn %s", p.Name, fd.decl.Name, fd.decl.Name)
		return false
	}
	at2, ok := p.Type.(*types.Array)
	if !ok {
		c.errorf(at, "%s is shared, a group's memory, which is an array of the group's size: write %s: shared [%d]%s", p.Name, p.Name, n, p.Type)
		return false
	}
	if at2.Len != int64(n) {
		c.errorf(at, "%s is shared, one element for each invocation of a group of %d, and it has %d: write %s: shared [%d]%s", p.Name, n, at2.Len, p.Name, n, at2.Elem)
		return false
	}
	if !kernelScalar(at2.Elem) {
		c.errorf(at, "%s is shared memory of %s, and a group's memory holds numbers, bools, Simd values or @c structs of those: %s", p.Name, at2.Elem, kernelTypeWhy(at2.Elem))
		return false
	}
	return true
}

// barrierPlaces refuses a barrier that some invocations of a group might
// not reach: one that is not a statement of the kernel's body, at its
// top level or in for loops over ranges of the group's own bounds.
func (k *kernelPass) barrierPlaces(fd *funcDecl) {
	c := k.c
	index := c.info.Defs[fd.decl.Params[0]]
	loopVars := map[*types.Var]bool{}
	isBarrier := func(s ast.Stmt) bool {
		es, ok := s.(*ast.ExprStmt)
		if !ok {
			return false
		}
		call, ok := unparenExpr(es.X).(*ast.CallExpr)
		return ok && c.gpuGroupCall(call) == "barrier"
	}
	refuseIn := func(n any, where string) {
		walkChildren(n, func(x any) bool {
			if call, ok := x.(*ast.CallExpr); ok && c.gpuGroupCall(call) == "barrier" {
				c.errorf(call.At, "gpu.barrier() is reached by every invocation of a group or by none, and %s: write it at the top level of the kernel's body, or in a for over a range whose bounds are parameters or constants", where)
			}
			return true
		})
	}
	var stmts func(b *ast.Block)
	stmts = func(b *ast.Block) {
		for _, s := range b.Stmts {
			if isBarrier(s) {
				continue
			}
			f, ok := s.(*ast.ForStmt)
			if !ok {
				refuseIn(s, "this one is under a statement some may not run")
				continue
			}
			r, isRange := unparenExpr(f.Iter).(*ast.RangeExpr)
			if !isRange || r.Lo == nil || r.Hi == nil || f.Label != "" {
				refuseIn(f.Body, "this loop is not over a range of the group's own bounds")
				continue
			}
			lo, hi := k.uniform(r.Lo, index, loopVars), k.uniform(r.Hi, index, loopVars)
			if lo == "" && hi == "" {
				var held []*types.Var
				if v := c.info.Defs[f.Pattern]; v != nil {
					loopVars[v] = true
					held = append(held, v)
				}
				if leavesLoop(f.Body) {
					refuseIn(f.Body, "this loop has a break or a continue, which some invocations may take")
				} else {
					stmts(f.Body)
				}
				for _, v := range held {
					delete(loopVars, v)
				}
				continue
			}
			why := lo
			if why == "" {
				why = hi
			}
			refuseIn(f.Body, fmt.Sprintf("this loop's bounds depend on %s, which differs from one invocation to the next", why))
		}
	}
	stmts(fd.decl.Body)
}

// leavesLoop reports whether b breaks out of or continues its loop, or
// one inside it.
func leavesLoop(b *ast.Block) bool {
	found := false
	walkChildren(b, func(x any) bool {
		switch x.(type) {
		case *ast.BreakStmt, *ast.ContinueStmt, *ast.ReturnStmt:
			found = true
		case *ast.FuncLit:
			return false
		}
		return !found
	})
	return found
}

// uniform says what e, a loop's bound, depends on that differs between
// the invocations of a group, or "" when nothing does: a constant, a
// parameter that is not the index, a buffer's length, the variable of
// an enclosing loop of such bounds, and arithmetic on those.
func (k *kernelPass) uniform(e ast.Expr, index *types.Var, loopVars map[*types.Var]bool) string {
	c := k.c
	if c.info.Consts[e] != nil {
		return ""
	}
	switch x := unparenExpr(e).(type) {
	case *ast.BasicLit:
		return ""
	case *ast.Ident:
		switch v := c.info.Uses[x].(type) {
		case *types.Var:
			if loopVars[v] {
				return ""
			}
			if v.IsParam && v != index {
				if _, isSlice := v.Type.(*types.Slice); !isSlice && v.Mode == ast.Borrow {
					return ""
				}
			}
			return x.Name
		case nil:
			return x.Name
		}
		return ""
	case *ast.UnaryExpr:
		return k.uniform(x.X, index, loopVars)
	case *ast.BinaryExpr:
		if why := k.uniform(x.X, index, loopVars); why != "" {
			return why
		}
		return k.uniform(x.Y, index, loopVars)
	case *ast.CallExpr:
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel == "len" && len(x.Args) == 0 {
			if id, ok := unparenExpr(sel.X).(*ast.Ident); ok {
				if v, ok := c.info.Uses[id].(*types.Var); ok && v.IsParam {
					return ""
				}
			}
		}
	}
	return exprString(e)
}

// tileWrites checks how the kernel uses its shared parameters: indexed,
// or asked their len(), and written only at the invocation's local
// index, gpu.local_index() or a let bound to it.
func (k *kernelPass) tileWrites(fd *funcDecl, tiles map[*types.Var]bool) {
	c := k.c
	locals := map[*types.Var]bool{}
	walkChildren(fd.decl.Body, func(x any) bool {
		ls, ok := x.(*ast.LetStmt)
		if !ok || ls.Mutable || ls.Value == nil {
			return true
		}
		if call, ok := unparenExpr(ls.Value).(*ast.CallExpr); ok && c.gpuGroupCall(call) == "local_index" {
			if v := c.info.Defs[ls.Pattern]; v != nil {
				locals[v] = true
			}
		}
		return true
	})
	own := func(e ast.Expr) bool {
		switch x := unparenExpr(e).(type) {
		case *ast.CallExpr:
			return c.gpuGroupCall(x) == "local_index"
		case *ast.Ident:
			v, ok := c.info.Uses[x].(*types.Var)
			return ok && locals[v]
		}
		return false
	}
	tileOf := func(e ast.Expr) *types.Var {
		if id, ok := unparenExpr(e).(*ast.Ident); ok {
			if v, ok := c.info.Uses[id].(*types.Var); ok && tiles[v] {
				return v
			}
		}
		return nil
	}
	allowed := map[*ast.Ident]bool{}
	walkChildren(fd.decl.Body, func(x any) bool {
		switch s := x.(type) {
		case *ast.AssignStmt:
			ix, ok := unparenExpr(s.LHS).(*ast.IndexExpr)
			if !ok {
				break
			}
			if v := tileOf(ix.X); v != nil && (len(ix.Index) != 1 || !own(ix.Index[0])) {
				c.errorf(ix.At, "%s is shared by the group, and an invocation writes it only at its own place: write %s[gpu.local_index()], and read the others' after a gpu.barrier()", v.Name(), v.Name())
			}
		case *ast.IndexExpr:
			if tileOf(s.X) != nil {
				allowed[unparenExpr(s.X).(*ast.Ident)] = true
			}
		case *ast.CallExpr:
			if sel, ok := s.Fun.(*ast.SelectorExpr); ok && sel.Sel == "len" && len(s.Args) == 0 && tileOf(sel.X) != nil {
				allowed[unparenExpr(sel.X).(*ast.Ident)] = true
			}
		}
		return true
	})
	walkChildren(fd.decl.Body, func(x any) bool {
		id, ok := x.(*ast.Ident)
		if !ok || allowed[id] {
			return true
		}
		if v, ok := c.info.Uses[id].(*types.Var); ok && tiles[v] {
			c.errorf(id.At, "%s is shared by the group: index it, %s[gpu.local_index()] to write and %s[k] to read; another function cannot be given it", v.Name(), v.Name(), v.Name())
		}
		return true
	})
}
