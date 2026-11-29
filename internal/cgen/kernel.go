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
	dev := g.tmp("kd")
	g.w("%s %s = %s;", g.cType(g.typeOf(ci.Recv)), dev, g.genExpr(ci.Recv, false))
	n := g.tmp("kn")
	var args []string
	vals := map[int]string{} // the kernel's parameter's value, by index
	bufs := map[int]string{} // a slice parameter's Buffer
	g.inOrder(ci.Args[1:], func(i int) string {
		a := ci.Args[i+1]
		if i == 0 {
			g.w("dx_size %s = %s;", n, g.genExpr(a, false))
			return n
		}
		p := ks.Params[i]
		t := g.tmp("ka")
		if st, ok := p.Type.(*types.Slice); ok {
			buf := g.genExpr(a, false)
			if p.Mode == ast.Mut {
				buf = "(*" + buf + ")"
			}
			bufs[i] = buf
			et := g.cType(st.Elem)
			g.w("%s %s = { (%s *)(uintptr_t)%s.%s, %s.%s };", g.cType(p.Type), t, et, buf, fieldC("data"), buf, fieldC("n"))
		} else {
			g.w("%s %s = %s;", g.cType(p.Type), t, g.genExpr(a, false))
			vals[i] = t
		}
		if p.Mode == ast.Mut || g.byPtr(kinst, p) {
			args = append(args, "&"+t)
		} else {
			args = append(args, t)
		}
		return t
	})
	rt := ci.Sig.Result
	r := g.tmp("kr")
	g.w("%s %s;", g.cType(rt), r)
	k := g.tmp("ki")
	g.w("if (%s) {", g.devCall(kr, "is_cpu", dev))
	g.w("%s = (%s){ .tag = 0 };", r, g.cType(rt))
	g.w("for (dx_size %s = 0; %s < %s; %s++) %s(%s);", k, k, n, k, kinst.name, strings.Join(append([]string{k}, args...), ", "))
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
		g.byValue(dinst, ps[5], bslice), g.byValue(dinst, ps[6], sslice), fmt.Sprint(mod.Floats), fmt.Sprint(mod.Float64)))
	g.w("}")
	return g.ownedTemp(rt, r, consume)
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
