package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// `@kernel` (docs/gpu.md): a top-level function that gpu.Device.run calls
// once an invocation, its first parameter the invocation's index. A
// kernel and what it calls keep to what a GPU runs: numbers, bool,
// Simd, @c structs and arrays of those, payload-free enums and the
// slices the kernel is given; no heap value, interface, function
// value, foreign call, panic but the checks, task, channel, defer,
// unsafe code or package-level let mut; a call of a function that
// keeps the same rules, which a GPU inlines, so nothing on a cycle of
// calls. A kernel's mut []T parameter is indexed at the invocation's
// own index alone, or used through std/gpu's atomics alone, so that
// the invocations of a dispatch, which run at once, never race.

// KernelRun describes dev.run(kernel, n, ...), whose signature is the
// kernel's: the backends emit the dispatch.
type KernelRun struct {
	Kernel *types.Func
	Fn     *ast.FuncDecl // the function it is in, which the LLVM backend leaves to C
	// Device is std/gpu's Device, whose is_cpu, kernel_dispatch and
	// kernel_unsupported the backends call.
	Device *types.Named
	// Binding is std/gpu's Binding, a buffer as a dispatch binds it.
	Binding *types.Named
	// Workgroup is the kernel's `@kernel(workgroup: N)`, 0 for none.
	// Whether it calls gpu.barrier() is KernelBarriers's to say once
	// every body is checked: at the run, the kernel's may not be yet.
	Workgroup int
}

// isGPU reports whether fn is std/gpu's function or method name.
func isGPU(fn *types.Func, recv, name string) bool {
	if fn == nil || fn.Pkg == nil || fn.Pkg.Path != "gpu" || fn.Name() != name {
		return false
	}
	if recv == "" {
		return fn.Recv == nil
	}
	return fn.Recv != nil && fn.Recv.Obj.Name() == recv
}

// gpuFast reports whether fn is std/gpu's fast_div or fast_sqrt.
func gpuFast(fn *types.Func) bool {
	return fn != nil && fn.Builtin && fn.Recv == nil && fn.Pkg != nil && fn.Pkg.Path == "gpu" && strings.HasPrefix(fn.Name(), "fast_")
}

// checkGPUFast refuses a fast form of what is not an f32 or an f64.
func (c *Checker) checkGPUFast(fn *types.Func, binds map[*types.TypeParam]types.Type, at token.Pos) {
	if len(fn.Sig.TypeParams) != 1 {
		return
	}
	t := binds[fn.Sig.TypeParams[0]]
	if b, ok := t.(*types.Basic); ok && (b.Kind == types.F32 || b.IsDouble()) {
		return
	}
	if t != nil {
		c.chapterf(chapterKernels, at, "gpu.%s works on an f32 or an f64, and %s is neither: convert it, x as f32", fn.Name(), t)
	}
}

// gpuAtomic reports whether fn is one of std/gpu's atomics.
func gpuAtomic(fn *types.Func) bool {
	return fn != nil && fn.Builtin && fn.Recv == nil && fn.Pkg != nil && fn.Pkg.Path == "gpu" && strings.HasPrefix(fn.Name(), "atomic_")
}

// checkGPUAtomic refuses an atomic on what devices have none of.
func (c *Checker) checkGPUAtomic(fn *types.Func, binds map[*types.TypeParam]types.Type, at token.Pos) {
	if len(fn.Sig.TypeParams) != 1 {
		return
	}
	t := binds[fn.Sig.TypeParams[0]]
	if t == nil {
		return
	}
	if b, ok := t.(*types.Basic); ok && (b.Kind == types.U32 || b.Kind == types.I32) && len(b.Unit) == 0 {
		return
	}
	c.chapterf(chapterKernels, at, "gpu.%s works on a u32 or an i32, the atomics every device has, and %s is neither: count in a Buffer[u32]", fn.Name(), t)
}

// kernelRun checks dev.run(kernel, n, args...) against the kernel's
// parameters: the index's place is n, a []T parameter takes a
// gpu.Buffer[T], a mut []T one &b of one, any other its own type.
func (c *Checker) kernelRun(callee *operand, e *ast.CallExpr, want types.Type) *operand {
	run := callee.fn
	bail := func(from int) *operand {
		for _, a := range e.Args[from:] {
			x := a.Value
			if u, ok := unparenExpr(x).(*ast.UnaryExpr); ok && u.Op == token.AND {
				// Not borrowed: the call is refused already.
				x = u.X
			}
			c.expr(x, nil)
		}
		return c.invalidOp(e.At)
	}
	if len(e.Args) == 0 || e.Args[0].Name != "" || e.Args[0].Spread {
		c.chapterf(chapterKernels, e.At, "run takes a @kernel function first, then the number of invocations, then the kernel's arguments after its index: dev.run(saxpy, n, a, xs, &ys)")
		return bail(0)
	}
	var kernel *types.Func
	switch x := unparenExpr(e.Args[0].Value).(type) {
	case *ast.Ident:
		kernel, _ = c.fn.scope.Lookup(x.Name).(*types.Func)
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			if pn, ok := c.fn.scope.Lookup(id.Name).(*types.PkgName); ok {
				if p := c.pkgs[pn.Pkg.Path]; p != nil {
					kernel, _ = p.Scope.LookupLocal(x.Sel).(*types.Func)
				}
			}
		}
	}
	if kernel == nil || kernel.Decl == nil {
		c.chapterf(chapterKernels, e.Args[0].Value.Pos(), "run takes the name of a @kernel function first, not %s: dev.run(saxpy, n, ...)", exprString(e.Args[0].Value))
		return bail(0)
	}
	if !hasAttr(kernel.Decl.Attrs, "kernel") {
		c.chapterf(chapterKernels, e.Args[0].Value.Pos(), "%s is not a kernel: write @kernel before fn %s, which holds it to what a device runs", kernel.Name(), kernel.Name())
		return bail(0)
	}
	ks := kernel.Sig
	if ks == nil || len(ks.Params) == 0 {
		return bail(0) // the declaration is refused
	}
	buffer := gpuType(run, "Buffer")
	binding := gpuType(run, "Binding")
	if buffer == nil || binding == nil || gpuMethod(run, "kernel_dispatch") == nil {
		c.chapterf(chapterKernels, e.At, "internal: std/gpu declares no Buffer, Binding or kernel_dispatch")
		return bail(0)
	}
	params := []*types.Param{
		{Name: "kernel", Mode: ast.Borrow, Type: ks},
		{Name: "n", Mode: ast.Borrow, Type: types.Typ[types.Size]},
	}
	for _, p := range ks.Params[1:] {
		if p.Shared {
			// The group's memory, which run makes.
			continue
		}
		np := &types.Param{Name: p.Name, Mode: ast.Borrow, Type: p.Type}
		if st, ok := p.Type.(*types.Slice); ok {
			bt := buffer.Instantiate([]types.Type{st.Elem})
			np.Type = bt
			np.Mode = p.Mode
			if a := kernelArg(e, len(params)); a != nil && !c.bufferArg(a, kernel, p, bt) {
				return bail(0)
			}
		}
		params = append(params, np)
	}
	sig := &types.Signature{Recv: callee.sig.Recv, Params: params, Result: run.Sig.Result}
	callee.sig = sig
	op := c.callSig(callee, e, want)
	var fd *ast.FuncDecl
	for fs := c.fn; fs != nil; fs = fs.outer {
		if fs.outer == nil && fs.fn != nil {
			fd = fs.fn.Decl
		}
	}
	c.info.KernelRuns[e] = &KernelRun{Kernel: kernel, Fn: fd, Device: run.Recv, Binding: binding,
		Workgroup: KernelWorkgroup(kernel)}
	return op
}

// kernelArg is the i-th argument of e when it is written by position.
func kernelArg(e *ast.CallExpr, i int) ast.Expr {
	if i >= len(e.Args) || e.Args[i].Name != "" || e.Args[i].Spread {
		return nil
	}
	return e.Args[i].Value
}

// bufferArg checks the argument a for the kernel's slice parameter p,
// whose buffer type is bt, before the call is checked: a variable that
// is a Buffer[T], passed as &b for a mut []T. Other arguments are left
// to the call's own check.
func (c *Checker) bufferArg(a ast.Expr, kernel *types.Func, p *types.Param, bt *types.Named) bool {
	name := exprString(a)
	pass := fmt.Sprintf("pass a gpu.Buffer[%s], %s", bt.Args[0], p.Name)
	if p.Mode == ast.Mut {
		pass = fmt.Sprintf("pass a gpu.Buffer[%s], &%s", bt.Args[0], p.Name)
	}
	what := fmt.Sprintf("%s's parameter %s is a %s%s", kernel.Name(), p.Name, modeText(p.Mode), p.Type)
	x := unparenExpr(a)
	if u, ok := x.(*ast.UnaryExpr); ok && u.Op == token.AND {
		x = unparenExpr(u.X)
		name = "&" + exprString(x)
	}
	id, ok := x.(*ast.Ident)
	if !ok {
		return true
	}
	v, ok := c.fn.scope.Lookup(id.Name).(*types.Var)
	if !ok || v.Type == nil {
		return true
	}
	if !types.Identical(v.Type, bt) {
		c.chapterf(chapterKernels, a.Pos(), "%s: %s, not %s, a %s", what, pass, name, v.Type)
		return false
	}
	return true
}

func modeText(m ast.Mode) string {
	if m == ast.Mut {
		return "mut "
	}
	return ""
}

// gpuType is the type std/gpu, the package of fn, declares as name.
func gpuType(fn *types.Func, name string) *types.Named {
	if fn.Pkg == nil || fn.Pkg.Scope == nil {
		return nil
	}
	tn, ok := fn.Pkg.Scope.LookupLocal(name).(*types.TypeName)
	if !ok {
		return nil
	}
	n, _ := tn.Type.(*types.Named)
	return n
}

// gpuMethod is the method name of std/gpu's Device.
func gpuMethod(fn *types.Func, name string) *types.Func {
	if fn.Recv == nil {
		return nil
	}
	return fn.Recv.Method(name)
}

// ---------------------------------------------------------------------
// The declarations

// kernelPass checks the package's kernels and what they reach.
type kernelPass struct {
	c *Checker
	p *pkg
	// state is 1 while a function is being walked, 2 once it is done:
	// a call of one at 1 closes a cycle.
	state map[*types.Func]int
	stack []*types.Func
	// outside caches, for a function of another package, the first
	// reason it cannot run in a kernel, "" for none.
	outside map[*types.Func]string
	decls   map[*types.Func]*funcDecl
	kernel  *types.Func // the kernel being walked
}

// checkKernels checks every `@kernel` function of the package, once their
// bodies are checked.
func (c *Checker) checkKernels(p *pkg) {
	k := &kernelPass{c: c, p: p, state: map[*types.Func]int{}, outside: map[*types.Func]string{}, decls: map[*types.Func]*funcDecl{}}
	var kernels []*funcDecl
	for _, fd := range p.funcs {
		if fd.obj == nil || fd.decl == nil {
			continue
		}
		k.decls[fd.obj] = fd
		if hasAttr(fd.decl.Attrs, "kernel") {
			kernels = append(kernels, fd)
		} else if fd.decl.Body != nil && p.Package.Path != "gpu" {
			c.file = fd.file
			c.groupCallsOutside(fd)
		}
	}
	for _, fd := range kernels {
		c.file = fd.file
		if !k.signature(fd) {
			continue
		}
		k.kernel = fd.obj
		k.races(fd)
		k.workgroup(fd)
		k.walk(fd.obj)
	}
}

// signature checks a kernel's declaration: a function of its own, not
// generic, with no result, the index first and buffers and plain values
// after it.
func (k *kernelPass) signature(fd *funcDecl) bool {
	c, d, fn := k.c, fd.decl, fd.obj
	switch {
	case d.Receiver != nil || d.Owner != nil:
		c.chapterf(chapterKernels, d.At, "a kernel is a top-level function, and %s is a method: write it as fn %s(i: int, ...), its receiver a parameter", d.Name, d.Name)
		return false
	case d.Extern != "" || d.Body == nil:
		c.chapterf(chapterKernels, d.At, "a kernel has a body: @kernel goes before a function written in deox")
		return false
	case len(d.TypeParams) > 0:
		c.chapterf(chapterKernels, d.At, "a kernel is not generic: the device runs one instance of it; write a kernel for each type %s is run with", d.Name)
		return false
	case fn.Sig == nil:
		return false
	}
	ok := true
	if len(fn.Sig.Params) == 0 || fn.Sig.Params[0].Mode != ast.Borrow || !types.Identical(fn.Sig.Params[0].Type, types.Typ[types.Size]) {
		c.chapterf(chapterKernels, d.At, "a kernel's first parameter is its invocation's index: write @kernel fn %s(i: int, ...)", d.Name)
		ok = false
	}
	if fn.Sig.Result != nil && !types.Identical(fn.Sig.Result, types.Unit) {
		c.chapterf(chapterKernels, d.At, "a kernel returns nothing, and %s returns a value of type %s: write what it computes into a mut []%s parameter, at its own index", d.Name, fn.Sig.Result, fn.Sig.Result)
		ok = false
	}
	for i, p := range fn.Sig.Params {
		if i == 0 {
			continue
		}
		at := d.At
		if i < len(d.Params) {
			at = d.Params[i].At
		}
		st, isSlice := p.Type.(*types.Slice)
		switch {
		case KernelParamSecret(p.Type):
			c.chapterf(chapterKernels, at, "%s is a %s%s, which holds a secret, and a secret is never a kernel's argument: the device's memory is outside the secret model, nothing wipes it, and a kernel's code is not held to constant time (#1636); compute on it on the CPU", p.Name, modeText(p.Mode), p.Type)
			ok = false
		case p.Shared:
			if !k.sharedParam(fd, p, at) {
				ok = false
			}
		case p.Mode == ast.Own:
			c.chapterf(chapterKernels, at, "a kernel's parameters are borrowed: write %s: %s, without own", p.Name, p.Type)
			ok = false
		case !isSlice && isNamedSlice(p.Type):
			// The device and the dispatch take a buffer written as
			// one: a named slice is passed converted (#2153), unless
			// what it holds is no buffer's element either.
			u := types.Underlying(p.Type).(*types.Slice)
			if !kernelScalar(u.Elem) {
				c.chapterf(chapterKernels, at, "%s is a %s%s, a named type over %s, and a kernel's buffer holds numbers, bools, Simd values or @c structs of those: %s", p.Name, modeText(p.Mode), p.Type, u, kernelTypeWhy(u.Elem))
			} else {
				c.chapterf(chapterKernels, at, "%s is a %s%s, a named type over %s, and a kernel's buffer is written []T or mut []T: write %s: %s%s, and pass the value as %s", p.Name, modeText(p.Mode), p.Type, u, p.Name, modeText(p.Mode), u, u)
			}
			ok = false
		case isSlice && !kernelScalar(st.Elem):
			c.chapterf(chapterKernels, at, "%s is a %s%s, and a kernel's buffer holds numbers, bools, Simd values or @c structs of those: %s", p.Name, modeText(p.Mode), p.Type, kernelTypeWhy(st.Elem))
			ok = false
		case isSlice:
		case p.Mode == ast.Mut:
			c.chapterf(chapterKernels, at, "a kernel's mut parameter is a buffer, a mut []T, which it writes at its own index: write %s: %s, and the result into a mut []%s", p.Name, p.Type, p.Type)
			ok = false
		case !kernelScalar(p.Type):
			c.chapterf(chapterKernels, at, "%s is a %s, and a kernel's parameters are numbers, bools, Simd values, @c structs of those, and slices of them: %s", p.Name, p.Type, kernelTypeWhy(p.Type))
			ok = false
		}
	}
	return ok
}

// KernelParamSecret reports whether a kernel's parameter of type t
// holds a secret: a Secret[T], a Simd of Secret lanes, a struct with a
// @secret field, or an array, a tuple or a struct of those, or a buffer
// ([]T, mut []T) of any of them. The checker refuses such a parameter
// (#1636), and the generators assert it never reaches them (cgen's
// gpu.cpu() dispatch, gpugen), so that a hole in the checker fails the
// build rather than copying a secret where nothing wipes it. A named
// buffer type is the buffer it names (#2153).
func KernelParamSecret(t types.Type) bool {
	if st, ok := types.Underlying(t).(*types.Slice); ok {
		t = st.Elem
	}
	return types.StoresSecret(t)
}

// isNamedSlice reports whether t is a named type over a slice.
func isNamedSlice(t types.Type) bool {
	if _, ok := t.(*types.Named); !ok {
		return false
	}
	_, ok := types.Underlying(t).(*types.Slice)
	return ok
}

// KernelValueSecret reports whether a value of type t in a kernel's
// code holds a secret: what KernelParamSecret refuses a parameter,
// refused a value the kernel's body or a function it reaches makes,
// calls for or reads (#1636). A function value is no secret.
func KernelValueSecret(t types.Type) bool {
	if _, isFn := t.(*types.Signature); isFn {
		return false
	}
	return KernelParamSecret(t)
}

// kernelScalar reports whether t is a value a kernel takes alone or in a
// buffer: a number, a bool, a Simd or a Mask, or a @c struct of those.
func kernelScalar(t types.Type) bool {
	if types.IsSimd(t) || types.IsMask(t) {
		return true
	}
	switch u := t.(type) {
	case *types.Basic:
		return kernelBasic(u)
	case *types.Named:
		st, ok := u.Underlying().(*types.Struct)
		if !ok {
			if b, isBasic := u.Underlying().(*types.Basic); isBasic {
				return kernelBasic(b)
			}
			return false
		}
		if !u.Origin().Attrs["c"] {
			return false
		}
		for _, f := range st.Fields {
			if !kernelScalar(f.Type) {
				return false
			}
		}
		return true
	}
	return false
}

// kernelBasic reports whether b is a number or a bool a device has:
// not a string, not 128 bits, not a half until #79.
func kernelBasic(b *types.Basic) bool {
	switch {
	case b.Kind == types.Bool, b.Kind == types.Rune:
		return true
	case b.Kind == types.I128 || b.Kind == types.U128 || b.IsHalf():
		return false
	case b.IsUntyped():
		return b.Kind != types.UntypedNil
	}
	return b.IsNumeric()
}

// kernelValue reports whether a kernel's code may hold a value of t:
// what kernelScalar allows, a payload-free enum, an array or a slice of
// those, and nothing at all.
func kernelValue(t types.Type) bool {
	if kernelScalar(t) {
		return true
	}
	switch u := t.(type) {
	case *types.Tuple:
		return len(u.Elems) == 0
	case *types.Array:
		return kernelValue(u.Elem)
	case *types.Slice:
		return kernelValue(u.Elem)
	case *types.Basic:
		return u.Kind == types.Never
	case *types.Named:
		if en, ok := u.Underlying().(*types.Enum); ok {
			for _, v := range en.Variants {
				if len(v.Fields) > 0 {
					return false
				}
			}
			return true
		}
		if st, ok := u.Underlying().(*types.Struct); ok && !u.Origin().Attrs["c"] {
			// A plain struct of plain values lays out on the device as
			// a @c one does.
			for _, f := range st.Fields {
				if !kernelValue(f.Type) {
					return false
				}
			}
			return true
		}
	}
	return false
}

// kernelTypeWhy says why t is not a value of a kernel, and what to do.
func kernelTypeWhy(t types.Type) string {
	elem := func(n *types.Named) string {
		if len(n.Args) > 0 {
			return n.Args[0].String()
		}
		return "T"
	}
	switch u := t.(type) {
	case *types.Basic:
		switch {
		case u.Kind == types.String || u.Kind == types.Bytes:
			return fmt.Sprintf("a %s is a heap value; compute numbers, and format them on the host", u)
		case u.IsHalf():
			return fmt.Sprintf("a %s is not a kernel's yet (#79); compute in f32", u)
		case u.Kind == types.I128 || u.Kind == types.U128:
			return fmt.Sprintf("a device has no %s; compute in two 64-bit halves", u)
		}
	case *types.Ref:
		return "a handle is a heap value; pass the values it holds"
	case *types.Chan:
		return "a channel belongs to tasks, and a kernel starts none"
	case *types.Signature:
		return "a function value is a call the device cannot make; call the function by its name"
	case *types.Ptr:
		return "a raw pointer is unsafe code, which a kernel has none of; pass a buffer"
	case *types.Named:
		if o, ok := u.Underlying().(*types.Opaque); ok {
			switch o.Name {
			case "List":
				return fmt.Sprintf("List[%s] is a heap value; pass a mut []%s buffer and write into it", elem(u), elem(u))
			case "Map", "Set":
				return fmt.Sprintf("%s is a heap value; pass a buffer and index it", u)
			}
			return fmt.Sprintf("%s is a heap value; pass a buffer", u)
		}
		if _, ok := u.Underlying().(*types.Interface); ok {
			return fmt.Sprintf("%s is an interface value, whose call the device cannot make; call the method of a concrete type", u)
		}
		if _, ok := u.Underlying().(*types.Enum); ok {
			return fmt.Sprintf("%s has a payload, which has no layout on the device; return a number, or a payload-free enum", u)
		}
		return fmt.Sprintf("%s holds what a device has no layout for; make it a @c struct of numbers", u)
	}
	return fmt.Sprintf("%s is not one", t)
}

// kernelHeap reports whether t is a value whose making allocates.
func kernelHeap(t types.Type) bool {
	switch u := t.(type) {
	case *types.Basic:
		return u.Kind == types.String || u.Kind == types.Bytes
	case *types.Ref, *types.Chan:
		return true
	case *types.Named:
		_, ok := u.Underlying().(*types.Opaque)
		return ok && !types.IsSimd(t) && !types.IsMask(t)
	}
	return false
}

// races checks how the kernel uses its mut []T parameters: each at the
// invocation's own index alone, written ys[i] with i the index itself,
// or through the atomics alone; ys.len() either way.
func (k *kernelPass) races(fd *funcDecl) {
	c := k.c
	index := c.info.Defs[fd.decl.Params[0]]
	bufs := map[*types.Var]*types.Param{}
	for i, p := range fd.obj.Sig.Params {
		if _, ok := p.Type.(*types.Slice); ok && p.Mode == ast.Mut && i < len(fd.decl.Params) {
			if v := c.info.Defs[fd.decl.Params[i]]; v != nil {
				bufs[v] = p
			}
		}
	}
	if len(bufs) == 0 {
		return
	}
	bufOf := func(e ast.Expr) *types.Var {
		if id, ok := unparenExpr(e).(*ast.Ident); ok {
			if v, ok := c.info.Uses[id].(*types.Var); ok && bufs[v] != nil {
				return v
			}
		}
		return nil
	}
	allowed := map[*ast.Ident]bool{}
	own := map[*types.Var]*ast.IndexExpr{}
	atomic := map[*types.Var]string{}
	var stray []*ast.IndexExpr
	walkChildren(fd.decl.Body, func(n any) bool {
		switch x := n.(type) {
		case *ast.IndexExpr:
			v := bufOf(x.X)
			if v == nil {
				break
			}
			allowed[unparenExpr(x.X).(*ast.Ident)] = true
			if len(x.Index) == 1 {
				if id, ok := unparenExpr(x.Index[0]).(*ast.Ident); ok && index != nil && c.info.Uses[id] == index {
					if own[v] == nil {
						own[v] = x
					}
					break
				}
			}
			stray = append(stray, x)
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel == "len" && len(x.Args) == 0 {
				if v := bufOf(sel.X); v != nil {
					allowed[unparenExpr(sel.X).(*ast.Ident)] = true
				}
			}
			if ci := c.info.Calls[x]; ci != nil && gpuAtomic(ci.Fn) && len(ci.Args) > 0 {
				if u, ok := unparenExpr(ci.Args[0]).(*ast.UnaryExpr); ok && u.Op == token.AND {
					if v := bufOf(u.X); v != nil {
						allowed[unparenExpr(u.X).(*ast.Ident)] = true
						if atomic[v] == "" {
							atomic[v] = ci.Fn.Name()
						}
					}
				}
			}
		}
		return true
	})
	for _, x := range stray {
		v := bufOf(x.X)
		if a := atomic[v]; a != "" {
			c.chapterf(chapterKernels, x.At, "%s is used through gpu.%s and indexed: use one or the other; write gpu.atomic_load(&%s, %s) to read it", v.Name(), a, v.Name(), exprString(x.Index[0]))
			continue
		}
		c.chapterf(chapterKernels, x.At, "%s is a mut %s of a kernel, indexed at its own invocation only: write %s[%s], or make %s a %s and write the result elsewhere", v.Name(), bufs[v].Type, v.Name(), index.Name(), v.Name(), bufs[v].Type)
	}
	for v, x := range own {
		if a := atomic[v]; a != "" {
			c.chapterf(chapterKernels, x.At, "%s is used through gpu.%s and indexed: use one or the other; write gpu.atomic_load(&%s, %s) to read it", v.Name(), a, v.Name(), index.Name())
		}
	}
	walkChildren(fd.decl.Body, func(n any) bool {
		id, ok := n.(*ast.Ident)
		if !ok || allowed[id] {
			return true
		}
		if v, ok := c.info.Uses[id].(*types.Var); ok && bufs[v] != nil {
			c.chapterf(chapterKernels, id.At, "%s is a mut %s of a kernel, indexed at its own invocation only: write %s[%s], %s.len() or gpu.atomic_add(&%s, k, v) and its kin; another function cannot be given it", v.Name(), bufs[v].Type, v.Name(), index.Name(), v.Name(), v.Name())
		}
		return true
	})
}

// walk checks the body of fn, the kernel or a function it reaches, and
// what fn calls.
func (k *kernelPass) walk(fn *types.Func) {
	k.state[fn] = 1
	k.stack = append(k.stack, fn)
	defer func() {
		k.state[fn] = 2
		k.stack = k.stack[:len(k.stack)-1]
	}()
	c := k.c
	fd := k.decls[fn]
	if fd == nil {
		if fn.Decl == nil || fn.Decl.Body == nil {
			return
		}
		// A function of another package (foreign), whose errors are
		// not kept.
		fd = &funcDecl{obj: fn, decl: fn.Decl, file: c.file}
	}
	saved := c.file
	c.file = fd.file
	defer func() { c.file = saved }()
	in := ""
	if fn != k.kernel {
		in = fmt.Sprintf(" (%s is reached from the kernel %s)", fn.Name(), k.kernel.Name())
	}
	refuse := func(pos token.Pos, format string, args ...any) {
		c.chapterf(chapterKernels, pos, "%s%s", fmt.Sprintf(format, args...), in)
	}
	walkChildren(fd.decl.Body, func(n any) bool {
		// A secret made, called for or read in a kernel's code, as its
		// argument is (#1636): a cast, a call that returns one, a
		// package-level secret, a local bound to one. First, so that a
		// call that returns one is refused before its callee is walked;
		// a name a let declares is its value's, refused there.
		if e, ok := n.(ast.Expr); ok {
			if _, def := c.info.Defs[e]; !def {
				if t := c.info.Types[e]; t != nil && KernelValueSecret(t) {
					what := "this value"
					if id, isID := e.(*ast.Ident); isID {
						what = id.Name
					}
					refuse(e.Pos(), "%s is a %s, which holds a secret, and a kernel holds no secret: the device's memory is outside the secret model, nothing wipes it, and a kernel's code is not held to constant time (#1636); compute on it on the CPU", what, t)
					return false
				}
			}
		}
		switch x := n.(type) {
		case *ast.ExitStmt:
			refuse(x.At, "a kernel has no onexit or onerror: an invocation has nothing to release; write the statement where the function ends")
			return false
		case *ast.SendStmt, *ast.SelectStmt:
			refuse(n.(ast.Node).Pos(), "a kernel has no channels: it writes its results into a mut []T buffer")
			return false
		case *ast.WithStmt:
			refuse(x.At, "a kernel holds no value with a scope of its own: with belongs to the host")
			return false
		case *ast.UnsafeStmt, *ast.AsmStmt:
			refuse(n.(ast.Node).Pos(), "a kernel has no unsafe code: nothing on the device could vouch for it")
			return false
		case *ast.FillStmt:
			refuse(x.At, "a kernel walks no fields: write each field")
			return false
		case *ast.FuncLit:
			refuse(x.Pos(), "a kernel makes no closure: a function value is a call the device cannot make; write a function and call it by its name")
			return false
		case *ast.FString:
			refuse(x.Pos(), "a kernel cannot allocate: an f-string makes a string, a heap value; compute numbers, and format them on the host")
			return false
		case *ast.RefExpr, *ast.WeakExpr:
			refuse(n.(ast.Node).Pos(), "a kernel cannot allocate: a ref is a heap value; keep the value in a local")
			return false
		case *ast.ChanExpr:
			refuse(x.Pos(), "a kernel has no channels: it writes its results into a mut []T buffer")
			return false
		case *ast.ForStmt:
			if it := c.info.Iters[x]; it != nil && it.Kind != IterRange {
				refuse(x.At, "a kernel loops over a range: write for k in 0..%s.len() and index it", exprString(x.Iter))
			}
		case *ast.MatchExpr:
			if t := c.info.Types[x.Subject]; t != nil && !kernelValue(t) {
				refuse(x.Subject.Pos(), "a kernel matches on integers and payload-free enums, and %s is a %s: %s", exprString(x.Subject), t, kernelTypeWhy(t))
				return false
			}
		case *ast.Ident:
			if v, ok := c.info.Uses[x].(*types.Var); ok && v.Mutable && !v.IsParam && v.Depth == 0 && v.Pkg != nil {
				refuse(x.At, "a kernel cannot read or write the package-level let mut %s: the device has no copy of it; pass it as a parameter", x.Name)
			}
		case *ast.CallExpr:
			if name := c.gpuGroupCall(x); name != "" && fn != k.kernel {
				refuse(x.At, "gpu.%s() is called in the kernel's own body: call it there and pass what it returns", name)
				return false
			}
			if !k.call(x, refuse) {
				return false
			}
		}
		if _, isRange := n.(*ast.RangeExpr); isRange {
			return true
		}
		if e, ok := n.(ast.Expr); ok {
			if t := c.info.Types[e]; t != nil {
				if _, isFn := t.(*types.Signature); !isFn && !kernelValue(t) {
					if kernelHeap(t) {
						refuse(e.Pos(), "a kernel cannot allocate: %s", kernelTypeWhy(t))
					} else if isNamedSlice(t) {
						// A buffer by another name, as a parameter of it is
						// refused (#2153), or a slice of what no buffer
						// holds.
						u := types.Underlying(t).(*types.Slice)
						if kernelScalar(u.Elem) {
							refuse(e.Pos(), "a kernel cannot hold a value of type %s, a named type over %s: a kernel's buffer is written []T or mut []T, so keep the value a %s", t, u, u)
						} else {
							refuse(e.Pos(), "a kernel cannot hold a value of type %s, a named type over %s, and a kernel's buffer holds numbers, bools, Simd values or @c structs of those: %s", t, u, kernelTypeWhy(u.Elem))
						}
					} else {
						refuse(e.Pos(), "a kernel cannot hold a value of type %s: %s", t, kernelTypeWhy(t))
					}
					return false
				}
			}
		}
		return true
	})
}

// call checks a call a kernel makes, and walks its callee; false when
// the call is refused, and what is under it is not looked at.
func (k *kernelPass) call(x *ast.CallExpr, refuse func(token.Pos, string, ...any)) bool {
	c := k.c
	ci := c.info.Calls[x]
	if ci == nil {
		return true
	}
	switch ci.Kind {
	case CallValue:
		refuse(x.At, "a kernel calls functions by their names: a function value is a call the device cannot make")
		return false
	case CallFunc, CallMethod:
	default:
		return true
	}
	if ci.Static != nil || ci.Dynamic {
		refuse(x.At, "a kernel cannot call through an interface or a bound: the device has no table to call through; call the method of a concrete type")
		return false
	}
	fn := ci.Fn
	if fn == nil {
		return true
	}
	if c.info.KernelRuns[x] != nil {
		refuse(x.At, "a kernel cannot run a kernel: a dispatch is the host's")
		return false
	}
	name := (&effectsPass{c: c, p: k.p}).name(fn)
	if fn.Extern != "" {
		refuse(x.At, "a kernel cannot call C: %s is a foreign function, which the device cannot reach", name)
		return false
	}
	if gpuAtomic(fn) {
		return true
	}
	if fn.Builtin || fn.Decl == nil || fn.Decl.Body == nil {
		if fn.Pkg != nil && fn.Pkg.Name == "prelude" && fn.Recv == nil && (fn.Name() == "panic" || fn.Name() == "assert") {
			refuse(x.At, "a kernel cannot call %s: a kernel panics only by its checks, an index or an overflow; test and return instead", fn.Name())
			return false
		}
		sig := ci.Sig
		if sig == nil {
			sig = fn.Sig
		}
		if !kernelSig(sig) {
			refuse(x.At, "a kernel cannot call %s, which takes or gives what a device has no layout for", name)
			return false
		}
		return true
	}
	for _, tp := range fn.Sig.TypeParams {
		if tp.Unit == nil {
			refuse(x.At, "a kernel cannot call %s, a generic function: the device runs no instance of it yet; write it for the types the kernel uses", name)
			return false
		}
	}
	if fn.Recv != nil && len(fn.Recv.TypeParams) > 0 {
		refuse(x.At, "a kernel cannot call %s, a method of a generic type: write it for the types the kernel uses", name)
		return false
	}
	switch k.state[fn] {
	case 1:
		var names []string
		from := 0
		for i, f := range k.stack {
			if f == fn {
				from = i
			}
		}
		for _, f := range k.stack[from:] {
			names = append(names, f.Name())
		}
		if len(names) == 1 {
			refuse(x.At, "a kernel cannot call itself, as %s does: write the recursion as a loop", names[0])
		} else {
			refuse(x.At, "a kernel cannot call itself, through %s: write the recursion as a loop", strings.Join(names, " and "))
		}
		return false
	case 2:
		return true
	}
	if fn.Pkg != k.p.Package {
		if why := k.foreign(fn); why != "" {
			refuse(x.At, "a kernel cannot call %s, whose code breaks a kernel's rules: %s", name, why)
			return false
		}
		return true
	}
	k.walk(fn)
	return true
}

// kernelSig reports whether a builtin of this signature may be called
// in a kernel: every type it mentions is a kernel's value.
func kernelSig(sig *types.Signature) bool {
	if sig.Recv != nil && !kernelValue(sig.Recv.Type) {
		return false
	}
	for _, p := range sig.Params {
		if !kernelValue(p.Type) {
			return false
		}
	}
	return sig.Result == nil || kernelValue(sig.Result)
}

// foreign is the first reason fn, a function of another package with a
// body, cannot run in a kernel, or "" when it can: checked as the
// kernel's own code is, and its errors, which would be in the other
// package, dropped for the one the kernel's call reports.
func (k *kernelPass) foreign(fn *types.Func) string {
	if why, ok := k.outside[fn]; ok {
		return why
	}
	k.outside[fn] = ""
	c := k.c
	n := len(c.errors)
	inner := &kernelPass{c: c, p: c.pkgs[fn.Pkg.Path], state: map[*types.Func]int{}, outside: k.outside, decls: map[*types.Func]*funcDecl{}, kernel: k.kernel}
	if inner.p == nil {
		return ""
	}
	inner.walk(fn)
	why := ""
	if len(c.errors) > n {
		why = c.errors[n].Msg
		if i := strings.Index(why, " ("); i >= 0 && strings.Contains(why[i:], " is reached from the kernel ") {
			why = why[:i]
		}
		c.errors = c.errors[:n]
	}
	k.outside[fn] = why
	return why
}
