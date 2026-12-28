package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// jsImport declares an extern "js" function (docs/js.md) as a
// WebAssembly import from the module of its JS file, and a function
// of the program's around it, which the calls name. What does not
// cross as a number is lowered here and raised by the host's wrapper,
// which the function's line in the module's deox.js section drives:
//
//   - a string or a []u8 parameter is its data's address and length;
//   - a js.Value, parameter or result, is its slot in the host's table,
//     a result's a slot the host took for it;
//   - a string result is the address of the data of a buffer the host
//     filled through dx_js_alloc, whose length is in the buffer;
//   - a Result[T, js.Error] result is the address of the thrown
//     message's data, or 0, with the value written through a last
//     parameter, the address of a T;
//   - a result narrower than an i32 is taken as an i32 and narrowed, so
//     a u8 holds a u8 and a bool 0 or 1 whatever the JS returned.
func (g *Gen) jsImport(inst *fnInst) {
	inst.name = g.uniqueName("dxj_" + sanitize(inst.fn.Name()))
	g.jsDecl(inst.name, g.info.JS[inst.fn].Module, inst.fn.Name(), inst.sig)
}

// jsDecl declares the import name of module, of signature sig, and the
// function cname around it, as jsImport describes.
func (g *Gen) jsDecl(cname, module, name string, sig *types.Signature) {
	inst := &fnInst{name: cname}
	if !g.jsHelpers {
		g.jsHelpers = true
		g.protos.WriteString("static inline dx_string dx_js_string(char *p) { dx_strbuf *b = (dx_strbuf *)(p - __builtin_offsetof(dx_strbuf, data)); return (dx_string){ b, 0, b->len }; }\n")
	}
	var params, iparams, args, kinds []string
	for i, p := range sig.Params {
		a := fmt.Sprintf("a%d", i)
		params = append(params, g.paramCType(p)+" "+a)
		k := checker.JSKind(p.Type)
		kinds = append(kinds, k)
		switch k {
		case "string":
			iparams = append(iparams, "const char *", "int32_t")
			args = append(args, "dx_str_data("+a+")", "(int32_t)"+a+".len")
		case "bytes":
			s := a + "."
			if p.Mode == ast.Mut {
				s = a + "->"
			}
			iparams = append(iparams, "void *", "int32_t")
			args = append(args, s+"ptr", "(int32_t)"+s+"len")
		case "value":
			iparams = append(iparams, "int32_t")
			args = append(args, a+"."+fieldC("slot"))
		case "promise":
			iparams = append(iparams, "int32_t")
			args = append(args, a+"."+fieldC("id"))
		default:
			iparams = append(iparams, g.cType(p.Type))
			args = append(args, a)
		}
	}
	rt, wide, body := g.resultCType(sig), g.resultCType(sig), ""
	call := func() string { return inst.name + "_import(" + strings.Join(args, ", ") + ")" }
	res := "-"
	if r, ok := sig.Result.(*types.Named); ok && checker.IsJSResult(r) {
		// The thrown message, or 0; the value through the last parameter.
		val, errT := r.Args[0], r.Args[1]
		wide, res = "char *", "?-"
		thrown := fmt.Sprintf("if (e != NULL) return (%s){ .tag = 1, .u.v_Err = { ._0 = (%s){ .%s = dx_js_string(e) } } };\n\t", rt, g.cType(errT), fieldC("msg"))
		if types.Identical(val, types.Unit) {
			body = fmt.Sprintf("char *e = %s;\n\t%sreturn (%s){ .tag = 0 };", call(), thrown, rt)
		} else {
			res = "?" + checker.JSKind(val)
			vt, ok := g.cType(val), "v"
			switch res {
			case "?string":
				vt, ok = "char *", "dx_js_string(v)"
			case "?value", "?promise":
				vt, ok = "int32_t", g.jsValue(val, "v")
			}
			iparams = append(iparams, "void *")
			args = append(args, "&v")
			body = fmt.Sprintf("%s v; char *e = %s;\n\t%sreturn (%s){ .tag = 0, .u.v_Ok = { ._0 = %s } };", vt, call(), thrown, rt, ok)
		}
	} else if sig.Result != nil {
		res = checker.JSKind(sig.Result)
		ret := "return "
		switch res {
		case "string":
			wide, ret = "char *", "return dx_js_string("
		case "bool":
			wide, ret = "int32_t", "return 0 != "
		case "i8", "i16":
			wide, ret = "int32_t", "return ("+rt+")"
		case "u8", "u16":
			wide, ret = "uint32_t", "return ("+rt+")"
		case "value", "promise":
			wide = "int32_t"
		}
		body = ret + call()
		switch res {
		case "string":
			body += ")"
		case "value", "promise":
			body = "return " + g.jsValue(sig.Result, call())
		}
		body += ";"
	} else {
		body = call() + ";"
	}
	if len(params) == 0 {
		params = []string{"void"}
	}
	if len(iparams) == 0 {
		iparams = []string{"void"}
	}
	fmt.Fprintf(&g.protos, "__attribute__((import_module(%s), import_name(%s))) %s %s_import(%s);\n",
		cString(module), cString(name), wide, inst.name, strings.Join(iparams, ", "))
	fmt.Fprintf(&g.protos, "static inline %s %s(%s) {\n\t%s\n}\n", rt, inst.name, strings.Join(params, ", "), body)
	// The line of the deox.js section the host builds the wrapper from:
	// the module, the name, the parameters' kinds and the result's, "-"
	// for none and "?" before a Result's value (docs/js.md).
	line := strings.Join([]string{module, name, strings.Join(kinds, ","), res}, "\t") + "\n"
	fmt.Fprintf(&g.protos, "__asm__(\".section .custom_section.deox.js,\\\"\\\",@\\n.ascii \" %s \"\\n.text\\n\");\n", cString(asmString(line)))
}

// jsValue is the C of the js.Value of type t that holds slot, or of
// the js.Promise whose number it is.
func (g *Gen) jsValue(t types.Type, slot string) string {
	f := "slot"
	if checker.JSKind(t) == "promise" {
		f = "id"
	}
	return fmt.Sprintf("(%s){ .%s = %s }", g.cType(t), fieldC(f), slot)
}

// jsTake is the body of std/js's take[T], the value of the settled
// promise id as a Result[T, js.Error], rt: the task parks until the
// promise settles, and an import of the host's, take_ and T's key,
// whose wrapper is driven by its line in the deox.js section as an
// extern "js" function's, throws the rejection or gives the value.
func (g *Gen) jsTake(rt *types.Named) string {
	key := g.typeKey(rt.Args[0])
	if g.jsTakes == nil {
		g.jsTakes = map[string]string{}
	}
	cname, ok := g.jsTakes[key]
	if !ok {
		cname = g.uniqueName("dxj_take")
		g.jsTakes[key] = cname
		sig := &types.Signature{Params: []*types.Param{{Name: "id", Type: types.Typ[types.I32]}}, Result: rt}
		g.jsDecl(cname, "deox_js", "take_"+sanitize(key), sig)
	}
	errT := rt.Args[1]
	return fmt.Sprintf("if (dx_rt_js_wait(p_id) != 0) {\n\t\tstatic const char m[] = \"a promise is waited for in a page, which runs the program through dx_web_start: build it with deox web\";\n\t\treturn (%s){ .tag = 1, .u.v_Err = { ._0 = (%s){ .%s = dx_str_from(m, sizeof m - 1) } } };\n\t}\n\treturn %s(p_id);",
		g.cType(rt), g.cType(errT), fieldC("msg"), cname)
}

// asmString is s as an assembler's string literal, quoted.
func asmString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range []byte(s) {
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < ' ' || c > '~':
			fmt.Fprintf(&b, "\\%03o", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// JSFiles returns the JS files a program's extern "js" functions are
// implemented in, by the import module each is loaded as: what deox
// web copies beside the module, under js/.
func JSFiles(info *checker.Info) map[string]string {
	files := map[string]string{}
	for _, imp := range info.JS {
		files[imp.Module] = imp.Source
	}
	return files
}

// jsExport writes the WebAssembly export of a function exported to
// JavaScript (docs/js.md), under its name, and its line in the deox.js
// section, module "export", from which the host wraps it. What does not
// cross as a number is raised here from what the host lowered:
//
//   - a string or a []u8 is the address of the data of a buffer the host
//     filled through dx_js_alloc, which is dropped after the call;
//   - a js.Value is a slot the host took for it, released after the call;
//   - a string result is the address of its data, its length and its
//     release the host's through dx_js_ret_len and dx_js_ret_free;
//   - a js.Value result is its slot, and a js.Promise's its number, which
//     the host takes over.
//
// The call counts in dx_js_depth, under which a park panics: JavaScript
// is below it on the stack. The unit defines dx_js_exports, once: an
// export is a way in, for which a page waits rather than report a
// deadlock (SPEC §11.16, #2064). Weak, as every unit that exports
// defines it.
func (g *Gen) jsExport(inst *fnInst, name string) {
	sig := inst.sig
	if !g.jsWayIn {
		g.jsWayIn = true
		g.protos.WriteString("__attribute__((weak)) const char dx_js_exports = 1;\n")
	}
	if !g.jsHelpers {
		g.jsHelpers = true
		g.protos.WriteString("static inline dx_string dx_js_string(char *p) { dx_strbuf *b = (dx_strbuf *)(p - __builtin_offsetof(dx_strbuf, data)); return (dx_string){ b, 0, b->len }; }\n")
	}
	var params, pre, args, post, kinds []string
	for i, p := range sig.Params {
		a, v := fmt.Sprintf("p%d", i), fmt.Sprintf("a%d", i)
		ct := g.cType(p.Type)
		k := checker.JSKind(p.Type)
		kinds = append(kinds, k)
		switch k {
		case "string":
			params = append(params, "char *"+a)
			pre = append(pre, fmt.Sprintf("dx_string %s = dx_js_string(%s);", v, a))
			post = append(post, fmt.Sprintf("dx_str_drop(%s);", v))
		case "bytes":
			params = append(params, "char *"+a)
			pre = append(pre, fmt.Sprintf("dx_string b%d = dx_js_string(%s); %s %s = { (void *)dx_str_data(b%d), b%d.len };", i, a, ct, v, i, i))
			post = append(post, fmt.Sprintf("dx_str_drop(b%d);", i))
		case "value":
			params = append(params, "int32_t "+a)
			pre = append(pre, fmt.Sprintf("%s %s = %s;", ct, v, g.jsValue(p.Type, a)))
			post = append(post, fmt.Sprintf("dx_js_release(%s);", a))
		case "bool", "i8", "i16":
			params = append(params, "int32_t "+a)
			pre = append(pre, fmt.Sprintf("%s %s = (%s)%s;", ct, v, ct, a))
			if k == "bool" {
				pre[len(pre)-1] = fmt.Sprintf("%s %s = %s != 0;", ct, v, a)
			}
		case "u8", "u16":
			params = append(params, "uint32_t "+a)
			pre = append(pre, fmt.Sprintf("%s %s = (%s)%s;", ct, v, ct, a))
		default:
			params = append(params, ct+" "+a)
			pre = append(pre, fmt.Sprintf("%s %s = %s;", ct, v, a))
		}
		args = append(args, v)
	}
	call := g.entryV(inst) + "(" + strings.Join(args, ", ") + ")"
	wide, res, body := "void", "-", call+";"
	if sig.Result != nil {
		res = checker.JSKind(sig.Result)
		rt := g.resultCType(sig)
		ret := "r"
		switch res {
		case "string":
			wide, ret = "char *", "dx_js_ret(r)"
		case "value":
			wide, ret = "int32_t", "r."+fieldC("slot")
		case "promise":
			wide, ret = "int32_t", "r."+fieldC("id")
		case "bool", "i8", "i16":
			wide = "int32_t"
		case "u8", "u16":
			wide = "uint32_t"
		default:
			wide = rt
		}
		body = fmt.Sprintf("%s r = %s;", rt, call)
		post = append(post, "dx_js_leave(lim);", "return "+ret+";")
	} else {
		post = append(post, "dx_js_leave(lim);")
	}
	if len(params) == 0 {
		params = []string{"void"}
	}
	cname := g.uniqueName("dxe_" + sanitize(name))
	fmt.Fprintf(&g.funcs, "__attribute__((export_name(%s))) %s %s(%s) {\n\tuintptr_t lim = dx_js_enter();\n", cString(name), wide, cname, strings.Join(params, ", "))
	for _, l := range append(append(pre, body), post...) {
		fmt.Fprintf(&g.funcs, "\t%s\n", l)
	}
	g.funcs.WriteString("}\n\n")
	line := strings.Join([]string{"export", name, strings.Join(kinds, ","), res}, "\t") + "\n"
	fmt.Fprintf(&g.funcs, "__asm__(\".section .custom_section.deox.js,\\\"\\\",@\\n.ascii \" %s \"\\n.text\\n\");\n", cString(asmString(line)))
}

// jsHostCall declares an import of the host's own, deox_js's name, of
// signature sig, wrapped by the host as an extern "js" function is from
// its line in the deox.js section, once, and returns the C function
// that calls it.
func (g *Gen) jsHostCall(name string, sig *types.Signature) string {
	if g.jsTakes == nil {
		g.jsTakes = map[string]string{}
	}
	if cname, ok := g.jsTakes["host:"+name]; ok {
		return cname
	}
	cname := g.uniqueName("dxj_" + sanitize(name))
	g.jsTakes["host:"+name] = cname
	g.jsDecl(cname, "deox_js", name, sig)
	return cname
}

// jsResolve is the body of std/js's resolve[T], which settles the
// promise id of js.promise with v, through deox_js.resolve_ and T's
// key, whose wrapper raises v as an extern "js" function's parameter.
func (g *Gen) jsResolve(t types.Type) string {
	id := &types.Param{Name: "id", Type: types.Typ[types.I32]}
	if types.Identical(t, types.Unit) {
		return g.jsHostCall("resolve_unit", &types.Signature{Params: []*types.Param{id}}) + "(p_id);"
	}
	key := "resolve_" + sanitize(g.typeKey(t))
	return g.jsHostCall(key, &types.Signature{Params: []*types.Param{id, {Name: "v", Type: t}}}) + "(p_id, p_v);"
}

// jsFuncNew is the body of std/js's func_new: the closure f, a
// fn(js.Value) -> js.Value, copied to the heap, whose address is the
// function's in the host's table; and, once, the export dx_js_invoke,
// through which JavaScript calls one, its arguments an array in a slot
// that is released after the call, its result the slot of what f
// returned.
func (g *Gen) jsFuncNew(t types.Type) string {
	ct := g.cType(t)
	if !g.jsInvoke {
		g.jsInvoke = true
		fs := types.Underlying(t).(*types.Signature)
		vt := g.cType(fs.Params[0].Type)
		fmt.Fprintf(&g.funcs, "__attribute__((export_name(\"dx_js_invoke\"))) int32_t dx_js_invoke(void *p, int32_t a) {\n\t%s *c = p;\n\tuintptr_t lim = dx_js_enter();\n\t%s r = c->fn(c->env, (%s){ .%s = a });\n\tdx_js_leave(lim);\n\tdx_js_release(a);\n\treturn r.%s;\n}\n\n",
			ct, g.cType(fs.Result), vt, fieldC("slot"), fieldC("slot"))
	}
	return fmt.Sprintf("%s *c = malloc(sizeof *c);\n\tif (c == NULL) dx_panic_cstr(\"out of memory\");\n\t*c = p_f;\n\treturn (dx_u64)(uintptr_t)c;", ct)
}
