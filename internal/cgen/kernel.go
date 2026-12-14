package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/gpugen"
	"github.com/poolpOrg/deox/internal/types"
)

// genKernelRun emits dev.run(kernel, n, ...) (docs/gpu.md): the
// arguments in the order written, then, on gpu.cpu(), the loop of the
// invocations, each a call of the kernel with its index first and each
// buffer as a slice of the host memory it is in; on a Vulkan device,
// std/gpu's Device.kernel_dispatch with the kernel's SPIR-V module
// (internal/gpugen), its arguments' bytes, its buffers' bindings and
// the messages of its checks, or Device.kernel_unsupported with why
// there is no module.
func (g *Gen) genKernelRun(x *ast.CallExpr, kr *checker.KernelRun, consume bool) string {
	ci := g.info.Calls[x]
	kinst := g.instance(kr.Kernel, nil)
	ks := kinst.sig
	if err := kernelNoSecret(kr.Kernel.Name(), ks); err != nil {
		g.errorf("internal: %v", err)
	}
	dev := g.tmp("kd")
	g.w("%s %s = %s;", g.cType(g.typeOf(ci.Recv)), dev, g.genExpr(ci.Recv, false))
	n := g.tmp("kn")
	// run's arguments after n are the kernel's parameters after the
	// index, less its shared ones, which the dispatch makes.
	var params []int
	for i, p := range ks.Params {
		if i > 0 && !p.Shared {
			params = append(params, i)
		}
	}
	vals := map[int]string{}  // the kernel's parameter's value, by index
	bufs := map[int]string{}  // a slice parameter's Buffer
	temps := map[int]string{} // what is passed for each parameter: the temporary,
	byAddr := map[int]bool{}  // or its address
	g.inOrder(ci.Args[1:], func(i int) string {
		a := ci.Args[i+1]
		if i == 0 {
			g.w("dx_size %s = %s;", n, g.genExpr(a, false))
			return n
		}
		pi := params[i-1]
		p := ks.Params[pi]
		t := g.tmp("ka")
		if st, ok := p.Type.(*types.Slice); ok {
			buf := g.genExpr(a, false)
			if p.Mode == ast.Mut {
				buf = "(*" + buf + ")"
			}
			bufs[pi] = buf
			et := g.cType(st.Elem)
			g.w("%s %s = { (%s *)(uintptr_t)%s.%s, %s.%s };", g.cType(p.Type), t, et, buf, fieldC("data"), buf, fieldC("n"))
		} else {
			g.w("%s %s = %s;", g.cType(p.Type), t, g.genExpr(a, false))
			vals[pi] = t
		}
		temps[pi] = t
		byAddr[pi] = p.Mode == ast.Mut || g.byPtr(kinst, p)
		return t
	})
	rt := ci.Sig.Result
	r := g.tmp("kr")
	g.w("%s %s;", g.cType(rt), r)
	g.w("if (%s) {", g.devCall(kr, "is_cpu", dev))
	if kr.Workgroup == 0 {
		var args []string
		for _, pi := range params {
			if byAddr[pi] {
				args = append(args, "&"+temps[pi])
			} else {
				args = append(args, temps[pi])
			}
		}
		k := g.tmp("ki")
		g.w("%s = (%s){ .tag = 0 };", r, g.cType(rt))
		g.w("for (dx_size %s = 0; %s < %s; %s++) %s(%s);", k, k, n, k, kinst.name, strings.Join(append([]string{k}, args...), ", "))
	} else {
		g.cpuGroups(kr, kinst, dev, n, r, rt, temps, byAddr)
	}
	g.w("} else {")
	mod, err := g.gpuModule(kr.Kernel)
	if err != nil {
		g.w("%s = %s;", r, g.devCall(kr, "kernel_unsupported", dev, g.stringLit(err.Error())))
		g.w("}")
		return g.ownedTemp(rt, r, consume)
	}
	code := g.tmp("kc")
	g.w("static const uint32_t %s[] = {%s\n\t};", code, gpugen.Assembly(mod.Words))
	ka := g.tmp("kargs")
	g.w("uint8_t %s[%d] = { 0 };", ka, mod.ArgsSize)
	g.w("{ uint64_t n_ = %s; memcpy(%s, &n_, 8); }", n, ka)
	for _, a := range mod.Args {
		if a.Bool {
			g.w("{ uint32_t b_ = %s ? 1 : 0; memcpy(%s + %d, &b_, 4); }", vals[a.Param], ka, a.Offset)
			continue
		}
		g.w("memcpy(%s + %d, &%s, %d);", ka, a.Offset, vals[a.Param], a.Size)
	}
	bt := g.cType(kr.Binding)
	kb := g.tmp("kbind")
	var binds []string
	for _, p := range mod.Buffers {
		b := bufs[p]
		binds = append(binds, fmt.Sprintf("{ .%s = %s.%s, .%s = %s.%s }", fieldC("raw"), b, fieldC("raw"), fieldC("bytes"), b, fieldC("used")))
	}
	g.w("%s %s[%d] = { %s };", bt, kb, len(binds)+1, strings.Join(binds, ", "))
	ksites := g.tmp("ksites")
	var sites []string
	for _, s := range mod.Sites {
		sites = append(sites, g.stringLit(s))
	}
	g.w("dx_string %s[%d] = { %s };", ksites, len(sites)+1, strings.Join(sites, ", "))
	dinst := g.instance(kr.Device.Method("kernel_dispatch"), nil)
	ps := dinst.sig.Params
	bslice := fmt.Sprintf("(%s){ %s, %d }", g.cType(ps[5].Type), kb, len(binds))
	sslice := fmt.Sprintf("(%s){ %s, %d }", g.cType(ps[6].Type), ksites, len(sites))
	g.w("%s = %s;", r, g.devCall(kr, "kernel_dispatch", dev,
		fmt.Sprintf("(%s)%s", g.cType(ps[0].Type), code), fmt.Sprint(len(mod.Words)),
		fmt.Sprintf("(%s)%s", g.cType(ps[2].Type), ka), fmt.Sprint(mod.ArgsSize), n,
		g.byValue(dinst, ps[5], bslice), g.byValue(dinst, ps[6], sslice), fmt.Sprint(mod.Floats), fmt.Sprint(mod.Float64), fmt.Sprint(kr.Workgroup)))
	g.w("}")
	return g.ownedTemp(rt, r, consume)
}

// cpuGroups emits the dispatch of a `@kernel(workgroup: N)` on
// gpu.cpu(): n must be a multiple of N, and each group runs with its
// shared parameters zeroed. A kernel without a barrier calls its
// invocations one after the other; one with a barrier runs them as
// tasks, which dx_gpu_barrier holds until every one of the group is
// there, so that each phase between two barriers runs for the whole
// group before the next begins (docs/gpu.md, step 7).
func (g *Gen) cpuGroups(kr *checker.KernelRun, kinst *fnInst, dev, n, r string, rt types.Type, temps map[int]string, byAddr map[int]bool) {
	ks := kinst.sig
	size := kr.Workgroup
	g.w("if (%s %% %d != 0) {", n, size)
	g.w("%s = %s;", r, g.devCall(kr, "kernel_uneven", dev, n, fmt.Sprint(size)))
	g.w("} else {")
	g.w("%s = (%s){ .tag = 0 };", r, g.cType(rt))
	grp := g.tmp("kg")
	g.w("for (dx_size %s = 0; %s < %s / %d; %s++) {", grp, grp, n, size, grp)
	tiles := map[int]string{}
	for i, p := range ks.Params {
		if p.Shared {
			t := g.tmp("ktile")
			g.w("%s %s; memset(&%s, 0, sizeof %s);", g.cType(p.Type), t, t, t)
			tiles[i] = t
		}
	}
	// Asked now, every body checked: a kernel declared after the run
	// had none when the run was.
	if !checker.KernelBarriers(g.info, kr.Kernel) {
		l := g.tmp("kl")
		args := []string{fmt.Sprintf("%s * %d + %s", grp, size, l)}
		for i := 1; i < len(ks.Params); i++ {
			switch {
			case tiles[i] != "":
				args = append(args, "&"+tiles[i])
			case byAddr[i]:
				args = append(args, "&"+temps[i])
			default:
				args = append(args, temps[i])
			}
		}
		g.w("for (dx_size %s = 0; %s < %d; %s++) %s(%s);", l, l, size, l, kinst.name, strings.Join(args, ", "))
		g.w("}")
		g.w("}")
		return
	}
	env, thunk := g.groupThunk(kinst)
	e := g.tmp("kenv")
	l := g.tmp("kl")
	g.w("struct %s *%s = malloc(%d * sizeof *%s);", env, e, size, e)
	g.w("if (%s == NULL) dx_panic_cstr(\"out of memory\");", e)
	g.w("for (dx_size %s = 0; %s < %d; %s++) {", l, l, size, l)
	g.w("%s[%s].i = %s * %d + %s;", e, l, grp, size, l)
	for i := 1; i < len(ks.Params); i++ {
		if tiles[i] != "" {
			g.w("%s[%s].p%d = &%s;", e, l, i, tiles[i])
		} else {
			g.w("%s[%s].p%d = %s;", e, l, i, temps[i])
		}
	}
	g.w("}")
	g.w("dx_gpu_group_run(%d, %s, %s, sizeof *%s);", size, thunk, e, e)
	// The environment holds a copy of each argument a lane is given by
	// value, and is freed as it is: no argument holds a secret, which
	// the checker refuses a kernel (#1636) and kernelNoSecret asserts.
	g.w("free(%s);", e)
	g.w("}")
	g.w("}")
}

// kernelNoSecret asserts what the checker holds a kernel to: none of
// its parameters holds a secret (checker.KernelParamSecret, #1636). The
// arguments are copied where nothing wipes them, an environment on the
// heap on gpu.cpu() and a device's memory, so a hole in the checker
// fails the build here rather than compiling.
func kernelNoSecret(name string, sig *types.Signature) error {
	for _, p := range sig.Params {
		if checker.KernelParamSecret(p.Type) {
			return fmt.Errorf("the kernel %s's parameter %s, a %s, holds a secret, which the checker refuses a kernel (#1636)", name, p.Name, p.Type)
		}
	}
	return nil
}

// groupThunk writes, once a kernel, what a task of gpu.cpu()'s group
// runs: a struct of the kernel's arguments and a function that calls
// the kernel with them. It returns their names.
func (g *Gen) groupThunk(kinst *fnInst) (string, string) {
	env, thunk := kinst.name+"_genv", kinst.name+"_ginv"
	if g.groupThunks == nil {
		g.groupThunks = map[string]bool{}
	}
	if g.groupThunks[thunk] {
		return env, thunk
	}
	g.groupThunks[thunk] = true
	ks := kinst.sig
	var fields, args []string
	fields = append(fields, "\tdx_size i;")
	args = append(args, "e->i")
	for i := 1; i < len(ks.Params); i++ {
		p := ks.Params[i]
		switch {
		case p.Shared:
			fields = append(fields, fmt.Sprintf("\t%s *p%d;", g.cType(p.Type), i))
			args = append(args, fmt.Sprintf("e->p%d", i))
		case p.Mode == ast.Mut || g.byPtr(kinst, p):
			fields = append(fields, fmt.Sprintf("\t%s p%d;", g.cType(p.Type), i))
			args = append(args, fmt.Sprintf("&e->p%d", i))
		default:
			fields = append(fields, fmt.Sprintf("\t%s p%d;", g.cType(p.Type), i))
			args = append(args, fmt.Sprintf("e->p%d", i))
		}
	}
	fmt.Fprintf(&g.funcs, "struct %s {\n%s\n};\n", env, strings.Join(fields, "\n"))
	fmt.Fprintf(&g.funcs, "static void %s(void *p) {\n\tstruct %s *e = p;\n\t%s(%s);\n}\n\n", thunk, env, kinst.name, strings.Join(args, ", "))
	return env, thunk
}

// groupIndex writes gpu.local_index() or gpu.group_index(), which a
// kernel of workgroup N calls in its own body, from the kernel's index
// i: i % N and i / N, as a device numbers its invocations.
func (g *Gen) groupIndex(x *ast.CallExpr) (string, bool) {
	ci := g.info.Calls[x]
	if ci == nil || ci.Fn == nil || ci.Fn.Pkg == nil || ci.Fn.Pkg.Path != "gpu" || ci.Fn.Recv != nil {
		return "", false
	}
	op := ""
	switch ci.Fn.Name() {
	case "local_index":
		op = "%"
	case "group_index":
		op = "/"
	default:
		return "", false
	}
	fn := g.fn.inst.fn
	size := checker.KernelWorkgroup(fn)
	if size == 0 || fn.Decl == nil || len(fn.Decl.Params) == 0 {
		g.unsupported("gpu." + ci.Fn.Name() + " outside a kernel")
		return "0", true
	}
	cv := g.fn.vars[g.info.Defs[fn.Decl.Params[0]]]
	if cv == nil {
		g.unsupported("the kernel's index")
		return "0", true
	}
	idx := cv.name
	if cv.ptr {
		idx = "(*" + cv.name + ")"
	}
	return fmt.Sprintf("(%s %s %d)", idx, op, size), true
}

// byValue is the argument v for the parameter p of inst: v, or its
// address when inst takes p by address.
func (g *Gen) byValue(inst *fnInst, p *types.Param, v string) string {
	if !g.byPtr(inst, p) {
		return v
	}
	t := g.tmp("kp")
	g.w("%s %s = %s;", g.cType(p.Type), t, v)
	return "&" + t
}

// devCall is a call of std/gpu's Device method name on dev.
func (g *Gen) devCall(kr *checker.KernelRun, name, dev string, args ...string) string {
	inst := g.instance(kr.Device.Method(name), nil)
	recv := dev
	if g.byPtr(inst, inst.sig.Recv) {
		recv = "&" + dev
	}
	return fmt.Sprintf("%s(%s)", inst.name, strings.Join(append([]string{recv}, args...), ", "))
}

// gpuModule is the SPIR-V of a kernel, written once a program.
func (g *Gen) gpuModule(fn *types.Func) (*gpugen.Module, error) {
	if g.gpuModules == nil {
		g.gpuModules = map[*types.Func]*gpuModule{}
	}
	if m := g.gpuModules[fn]; m != nil {
		return m.mod, m.err
	}
	mod, err := gpugen.Generate(g.info, fn)
	g.gpuModules[fn] = &gpuModule{mod, err}
	return mod, err
}

type gpuModule struct {
	mod *gpugen.Module
	err error
}

// kernelRunIn reports whether the function holds a dispatch, which the
// LLVM backend leaves to C.
func (g *Gen) kernelRunIn(fn *types.Func) bool {
	for _, kr := range g.info.KernelRuns {
		if kr.Fn == fn.Decl {
			return true
		}
	}
	return false
}
