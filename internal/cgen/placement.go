package cgen

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// Placement (docs/freestanding.md, step 4): @section puts a function or
// a package-level value in the named section, @align(n) aligns a
// value, and @export gives a function or a value a C symbol of the
// host's choosing. The checker has made sure of the arguments and of C's
// representation. Under the LLVM backend these functions stay in the C
// unit (llKeepsInC), and the values are the C unit's as every value is.

// sectionAttrC is a function's or a value's @section as C spells it,
// with `used`: what is placed in a section is there for something
// outside the program (a link script, a boot loader) even when nothing
// in the program calls or reads it.
func sectionAttrC(attrs []*ast.Attr) string {
	s, ok := checker.AttrString(attrs, "section")
	if !ok || !hasAttrNamed(attrs, "section") {
		return ""
	}
	return fmt.Sprintf("__attribute__((section(%q), used)) ", s)
}

// varAttrC is what @align and @section ask of a package-level value's
// definition, after its name.
func varAttrC(vd *ast.ValueDecl) string {
	if vd == nil {
		return ""
	}
	var attrs []string
	if n := checker.AttrAlign(vd.Attrs); n > 0 && hasAttrNamed(vd.Attrs, "align") {
		attrs = append(attrs, fmt.Sprintf("aligned(%d)", n))
	}
	if s, ok := checker.AttrString(vd.Attrs, "section"); ok && hasAttrNamed(vd.Attrs, "section") {
		attrs = append(attrs, fmt.Sprintf("section(%q)", s), "used")
	} else if exportName(vd.Attrs) != "" {
		// C reads it, and the program may not.
		attrs = append(attrs, "used")
	}
	if len(attrs) == 0 {
		return ""
	}
	return " __attribute__((" + strings.Join(attrs, ", ") + "))"
}

func hasAttrNamed(attrs []*ast.Attr, name string) bool {
	for _, a := range attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}

// exportName is the C symbol @export gives a declaration, or "".
func exportName(attrs []*ast.Attr) string {
	if !hasAttrNamed(attrs, "export") {
		return ""
	}
	s, _ := checker.AttrString(attrs, "export")
	return s
}

// ExportSites are where each C symbol an @export gives is written, as
// FILE:LINE:COL of its attribute: what the build names when the C
// compiler refuses an export's C face (#2277).
func ExportSites(info *checker.Info) map[string]string {
	sites := map[string]string{}
	for _, p := range info.Packages {
		for _, d := range info.Decls[p] {
			var attrs []*ast.Attr
			switch x := d.Decl.(type) {
			case *ast.FuncDecl:
				attrs = x.Attrs
			case *ast.ValueDecl:
				attrs = x.Attrs
			}
			name := exportName(attrs)
			if name == "" {
				continue
			}
			for _, a := range attrs {
				if a.Name == "export" {
					sites[name] = fmt.Sprintf("%s:%d:%d", d.File, a.At.Line, a.At.Col)
				}
			}
		}
	}
	return sites
}

// varExport is the symbol of an exported package-level value, or "".
func (g *Gen) varExport(v *types.Var) string {
	if vd := g.valueDecl(v); vd != nil {
		return exportName(vd.Attrs)
	}
	return ""
}

// seedExports queues every exported function of the packages this unit
// defines, which nothing in the program may call, and writes the C
// function under the exported name that calls each.
func (g *Gen) seedExports() {
	for _, p := range g.info.Packages {
		if g.pkg != nil && p != g.pkg {
			continue
		}
		for _, d := range g.info.Decls[p] {
			fd, ok := d.Decl.(*ast.FuncDecl)
			if !ok || d.Func == nil || d.Func.Sig == nil {
				continue
			}
			if name, ok := g.info.JSExports[d.Func]; ok {
				g.jsExport(g.instance(d.Func, nil), name)
			} else if name := exportName(fd.Attrs); name != "" {
				inst := g.instance(d.Func, nil)
				noblock := g.info.Effects[d.Func]&checker.NoBlock != 0
				g.exportFunc(inst, name, fd.Attrs, noblock, g.entryV(inst))
				if g.info.AsmUnchecked[d.Func] {
					// sym(f.unchecked): a second face, over the entry
					// that does not check the bound (gen.go, #2447).
					if g.anyByPtr(inst) {
						g.errorf("%s: sym(%s.unchecked) names an entry that takes its parameters as C does, and %s takes one by address: pass it scalars", d.File, d.Func.Name(), d.Func.Name())
						continue
					}
					g.exportFunc(inst, name+"_unchecked", fd.Attrs, noblock, inst.name+"_unchecked")
				}
			}
		}
	}
}

// exportFunc writes the C face of an exported function: a function of
// external linkage under the exported name, with C's signature, that
// runs the generated one as a callback runs (SPEC §9): on the task's
// stack when C called from a task, on one of its own when C called
// from a thread of its own, and directly in a freestanding build,
// which has the one stack its host gave it. In a library a call from a
// thread of the host's becomes a task, unless nothing the function
// reaches parks (noblock), when it runs on that thread.
//
// callee is the generated function it calls: its entry, or the one
// that does not check its bound for sym(f.unchecked).
func (g *Gen) exportFunc(inst *fnInst, name string, attrs []*ast.Attr, noblock bool, callee string) {
	sig := inst.sig
	var fields, params, args, inits []string
	for i, p := range sig.Params {
		fields = append(fields, fmt.Sprintf("%s a%d; ", g.cType(p.Type), i))
		params = append(params, fmt.Sprintf("%s a%d", g.cABIType(p.Type), i))
		args = append(args, fmt.Sprintf("a->a%d", i))
		inits = append(inits, fromCABI(p.Type, fmt.Sprintf("a%d", i)))
	}
	rt := g.resultCABIType(sig)
	assign, ret := "", ""
	if sig.Result != nil && rt != "void" {
		fields = append(fields, fmt.Sprintf("%s r; ", g.cType(sig.Result)))
		assign, ret = "a->r = ", " return "+toCABI(sig.Result, "a.r")+";"
	}
	if len(fields) == 0 {
		fields = []string{"char _; "}
	}
	if len(params) == 0 {
		params = []string{"void"}
	}
	// `used`: C calls it, and the program may not; the compiler keeps
	// it however little the program says about it.
	sec := sectionAttrC(attrs)
	if sec == "" {
		sec = "__attribute__((used)) "
	}
	if len(inits) == 0 {
		inits = []string{"0"}
	}
	g.cFaces = true
	tag := g.uniqueName("dxx_" + sanitize(name))
	enter := "dx_callback_call"
	if noblock && g.info.Library {
		enter = "dx_callback_noblock"
	}
	fmt.Fprintf(&g.protos, "%s%s %s(%s);\n", sec, rt, name, strings.Join(params, ", "))
	fmt.Fprintf(&g.funcs, "struct %s_args { %s};\n", tag, strings.Join(fields, ""))
	g.callbackThunk(tag, tag+"_args", assign+callee+"("+strings.Join(args, ", ")+")", sig)
	named := map[string]types.Type{}
	carried := []types.Type{sig.Result}
	for i, p := range sig.Params {
		named[fmt.Sprintf("a%d", i)] = p.Type
		carried = append(carried, p.Type)
	}
	if wipe := g.boundaryWipes("a", named, carried); wipe != "" {
		// What C handed in, or is handed back, with a secret: this
		// wrapper's copies, on the C caller's stack where no scrub
		// reaches, are wiped before it returns (#1793).
		if sig.Result != nil && rt != "void" {
			ret = fmt.Sprintf(" %s r_ = %s;%s return r_;", rt, toCABI(sig.Result, "a.r"), wipe)
		} else {
			ret = wipe
		}
	}
	fmt.Fprintf(&g.funcs, "%s%s %s(%s) { struct %s_args a = { %s }; %s(%s_thunk, &a);%s }\n",
		sec, rt, name, strings.Join(params, ", "), tag, strings.Join(inits, ", "), enter, tag, ret)
}

// packedPlace reports whether a place is a field of a @packed struct,
// which may lie at any address.
func (g *Gen) packedPlace(e ast.Expr) bool {
	sel, ok := unparen(e).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	s := g.info.Selections[sel]
	if s == nil || s.Kind != checker.SelField {
		return false
	}
	rt := s.Recv
	for {
		switch x := rt.(type) {
		case *types.Ref:
			rt = x.Elem
			continue
		case *types.Ptr:
			rt = x.Elem
			continue
		}
		break
	}
	n, ok := g.subst(rt).(*types.Named)
	return ok && n.Origin().Attrs["packed"]
}

// unalignedC is the C type of t at an alignment of one byte, for a
// pointer to a field of a packed struct: a typedef is the one place C
// lets an attribute lower an alignment.
func (g *Gen) unalignedC(t types.Type) string {
	ct := g.cType(t)
	key := "unaligned:" + ct
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxu1_" + sanitize(ct))
	g.helpers[key] = name
	fmt.Fprintf(&g.typeDefs, "typedef %s %s __attribute__((aligned(1)));\n", ct, name)
	return name
}

// llKeepsInC reports whether a function stays in the C unit under the
// LLVM backend for what it says about layout and placement: a function
// with @section or @export, whose attributes the C compiler applies,
// and one that reaches into a @packed struct, whose fields may lie at
// any address: the IR's loads and stores assume their type's
// alignment, and the C compiler knows better. The struct's layout is
// the same in both units, which the C unit asserts. A @cpu or a
// @clones function is compiled for its features or its levels by the
// C compiler's target attribute (cpu.go, clones.go), and so is what it
// inlines (inlinedByCpu).
func (g *Gen) llKeepsInC(fn *types.Func) bool {
	if fnAttr(fn, "section") || fnAttr(fn, "export") || g.cpuFeatures(fn) != 0 || len(g.info.Clones[fn]) > 0 {
		return true
	}
	if g.inlinedByCpu(fn) {
		return true
	}
	if g.packedFns == nil {
		g.packedFns = map[*ast.FuncDecl]bool{}
	}
	if v, ok := g.packedFns[fn.Decl]; ok {
		return v
	}
	found := false
	walkExprs(reflect.ValueOf(fn.Decl), func(e ast.Expr) {
		if t := g.info.Types[e]; !found && packedIn(t) {
			found = true
		}
	})
	g.packedFns[fn.Decl] = found
	return found
}

// jsGlue reports whether fn is a page's glue: its body calls extern
// "js" functions and no other function but builtins (std/ui's
// hear_events and after_patch, std/js's small readers). Under the LLVM
// backend such a function has two bodies (emitFunc): its IR one, which
// IR callers call directly, and a C one under its C name in place of
// the thunk into IR, which C callers (a generic instance is C) inline,
// with the import called straight from the caller as the C backend
// does. Through the thunk a C caller paid three functions, the thunk,
// the IR body and the import's bridge, about 450 bytes of a page module
// each (#1424). Kept in C alone, every IR caller would call it through
// a bridge of its own, which cost more than it saved. Its IR body is
// not in privatize's thunks, so it keeps external linkage: wasm-ld
// drops it when no IR calls it, and glue calls extern "js" functions,
// which only a wasi/wasm32 build has.
func (g *Gen) jsGlue(fn *types.Func) bool {
	if g.jsCallers == nil {
		g.jsCallers = map[*ast.FuncDecl]bool{}
	}
	if v, ok := g.jsCallers[fn.Decl]; ok {
		return v
	}
	js, other := false, false
	walkNodes(fn.Decl.Body, func(n any) {
		x, ok := n.(*ast.CallExpr)
		if !ok {
			return
		}
		ci := g.info.Calls[x]
		switch {
		// A builtin, a conversion, or a call through a closure or an
		// interface (no Fn) counts as neither: such a call is the same
		// call from either body, so two bodies stay correct, and only
		// a call of a named deox function keeps the function IR alone.
		case ci == nil || ci.Fn == nil || ci.Fn.Builtin:
		case ci.Fn.Extern == "js":
			js = true
		default:
			other = true
		}
	})
	glue := js && !other
	g.jsCallers[fn.Decl] = glue
	return glue
}

// inlinedByCpu reports whether fn is @inline and a @cpu function
// reaches it through calls of @inline functions: in the C unit it
// inlines into the @cpu function and is compiled with its features, as
// under the C backend; in IR it would be a call from the C unit,
// compiled without them, which made ML-KEM's NTT on AVX2 a third slower
// under the LLVM backend than under gcc. A caller in IR calls the C copy.
func (g *Gen) inlinedByCpu(fn *types.Func) bool {
	if g.cpuInlined == nil {
		g.cpuInlined = map[*types.Func]bool{}
		var visit func(f *types.Func)
		visit = func(f *types.Func) {
			walkNodes(f.Decl.Body, func(n any) {
				x, ok := n.(*ast.CallExpr)
				if !ok {
					return
				}
				ci := g.info.Calls[x]
				if ci == nil || ci.Fn == nil {
					return
				}
				c := ci.Fn
				if g.cpuInlined[c] || !fnAttr(c, "inline") || c.Builtin || c.Decl == nil || c.Decl.Body == nil || generic(c) {
					return
				}
				g.cpuInlined[c] = true
				visit(c)
			})
		}
		for f := range g.info.CpuFeatures {
			if f.Decl != nil && f.Decl.Body != nil {
				visit(f)
			}
		}
	}
	return g.cpuInlined[fn]
}

// packedIn reports whether t is a @packed struct, or a pointer, a ref
// or an array of one.
func packedIn(t types.Type) bool {
	for t != nil {
		switch x := t.(type) {
		case *types.Named:
			return x.Origin().Attrs["packed"]
		case *types.Ptr:
			t = x.Elem
		case *types.Ref:
			t = x.Elem
		case *types.Array:
			t = x.Elem
		default:
			return false
		}
	}
	return false
}

var exprType = reflect.TypeOf((*ast.Expr)(nil)).Elem()

// walkExprs calls f on every expression under v, an AST node or any
// value holding them.
func walkExprs(v reflect.Value, f func(ast.Expr)) {
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return
		}
		if v.Type().Implements(exprType) {
			if e, ok := v.Interface().(ast.Expr); ok {
				f(e)
			}
		}
		walkExprs(v.Elem(), f)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				walkExprs(v.Field(i), f)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			walkExprs(v.Index(i), f)
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			walkExprs(it.Value(), f)
		}
	}
}
