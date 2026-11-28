package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// jsImport declares an extern "js" function (docs/js.md) as a
// WebAssembly import from the module of its JS file, and a function
// of the program's around it, which the calls name. An import's
// result narrower than an i32 is taken as an i32 and narrowed, so a
// u8 holds a u8 and a bool 0 or 1 whatever the JS returned.
func (g *Gen) jsImport(inst *fnInst) {
	fn, sig := inst.fn, inst.sig
	imp := g.info.JS[fn]
	inst.name = g.uniqueName("dxj_" + sanitize(fn.Name()))
	var params, args []string
	for i, p := range sig.Params {
		params = append(params, fmt.Sprintf("%s a%d", g.cType(p.Type), i))
		args = append(args, fmt.Sprintf("a%d", i))
	}
	if len(params) == 0 {
		params = []string{"void"}
	}
	rt, wide, ret := g.resultCType(sig), g.resultCType(sig), "return "
	if b, ok := sig.Result.(*types.Basic); ok {
		switch b.Kind {
		case types.Bool:
			wide, ret = "int32_t", "return 0 != "
		case types.I8, types.I16:
			wide, ret = "int32_t", "return ("+rt+")"
		case types.U8, types.U16:
			wide, ret = "uint32_t", "return ("+rt+")"
		}
	}
	if sig.Result == nil {
		ret = ""
	}
	fmt.Fprintf(&g.protos, "__attribute__((import_module(%s), import_name(%s))) %s %s_import(%s);\n",
		cString(imp.Module), cString(fn.Name()), wide, inst.name, strings.Join(params, ", "))
	fmt.Fprintf(&g.protos, "static inline %s %s(%s) { %s%s_import(%s); }\n",
		rt, inst.name, strings.Join(params, ", "), ret, inst.name, strings.Join(args, ", "))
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
