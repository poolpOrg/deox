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
