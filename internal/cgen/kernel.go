package cgen

import (
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// genKernelRun emits dev.run(kernel, n, ...) (docs/gpu.md): the
// arguments in the order written, then std/gpu's Device.kernel_start,
// which says whether the device runs kernels, and on gpu.cpu() the
// loop of the invocations, each a call of the kernel with its index
// first and each buffer as a slice of the host memory it is in. The
// result is kernel_start's.
func (g *Gen) genKernelRun(x *ast.CallExpr, kr *checker.KernelRun, consume bool) string {
	ci := g.info.Calls[x]
	kinst := g.instance(kr.Kernel, nil)
	ks := kinst.sig
	dev := g.tmp("kd")
	g.w("%s %s = %s;", g.cType(g.typeOf(ci.Recv)), dev, g.genExpr(ci.Recv, false))
	n := g.tmp("kn")
	var args []string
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
			et := g.cType(st.Elem)
			g.w("%s %s = { (%s *)(uintptr_t)%s.%s, %s.%s };", g.cType(p.Type), t, et, buf, fieldC("data"), buf, fieldC("n"))
			if p.Mode == ast.Mut || g.byPtr(kinst, p) {
				args = append(args, "&"+t)
			} else {
				args = append(args, t)
			}
			return t
		}
		g.w("%s %s = %s;", g.cType(p.Type), t, g.genExpr(a, false))
		if g.byPtr(kinst, p) {
			args = append(args, "&"+t)
		} else {
			args = append(args, t)
		}
		return t
	})
	sinst := g.instance(kr.Start, nil)
	recv := dev
	if g.byPtr(sinst, sinst.sig.Recv) {
		recv = "&" + dev
	}
	rt := sinst.sig.Result
	r := g.tmp("kr")
	g.w("%s %s = %s(%s);", g.cType(rt), r, sinst.name, recv)
	k := g.tmp("ki")
	g.w("if (%s.tag == 0) for (dx_size %s = 0; %s < %s; %s++) %s(%s);", r, k, k, n, k, kinst.name, strings.Join(append([]string{k}, args...), ", "))
	return g.ownedTemp(rt, r, consume)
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
