package checker

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// JSImport is where an extern "js" function is implemented
// (docs/js.md): the WebAssembly import module, which is the path the
// page loads the JS file from, and the file beside the declaring one.
type JSImport struct {
	Module string // "app/app_wasi.js": the package's path, then the file's name
	Source string // the .js file on disk
}

// jsModule is the import module of the extern "js" functions of file,
// a file of package p, and the JS file that implements them.
func jsModule(p *types.Package, file string) JSImport {
	js := strings.TrimSuffix(filepath.Base(file), ".dx") + ".js"
	return JSImport{Module: p.Path + "/" + js, Source: filepath.Join(filepath.Dir(file), js)}
}

// checkABI refuses an extern with an ABI deoxlang does not call
// through, and an extern "js" outside a WebAssembly build.
func (c *Checker) checkABI(p *pkg, d *ast.FuncDecl, file string) {
	switch d.Extern {
	case "", "c":
	case "js":
		if !c.cfg.Target.IsWasm() {
			c.errorf(d.At, "%s is a JavaScript function, which a program has only when built for wasi/wasm32 and run in a page (deox web); this build is for %s: move it to a file whose name ends in _wasi.dx, or begin its file with @build(os == \"wasi\")", d.Name, c.cfg.Target)
			return
		}
		if len(d.TypeParams) > 0 {
			c.errorf(d.At, "%s is a JavaScript function, and one import cannot be generic: declare one function for each type", d.Name)
		}
		if d.Variadic {
			c.errorf(d.At, "%s is a JavaScript function, which is passed exactly the parameters declared: remove the '...'", d.Name)
		}
		imp := jsModule(p.Package, file)
		if st, err := os.Stat(imp.Source); err != nil || !st.Mode().IsRegular() {
			c.errorf(d.At, "%s is implemented in %s, beside %s, and there is no such file: create it with `export function %s(...) { ... }`", d.Name, filepath.Base(imp.Source), filepath.Base(file), d.Name)
		}
		c.info.JS[c.info.Funcs[d]] = imp
	default:
		c.errorf(d.At, "extern %q: deoxlang calls C, extern \"c\", and a page's JavaScript, extern \"js\"; write one of the two", d.Extern)
	}
}

// checkJSSignature holds an extern "js" function's signature to what
// crosses to JavaScript as a number, and nothing else for now (docs/
// js.md, step 1; strings and byte slices are step 2).
func (c *Checker) checkJSSignature(fd *funcDecl) {
	d, sig := fd.decl, fd.obj.Sig
	if d.Extern != "js" || sig == nil {
		return
	}
	for i, p := range sig.Params {
		at := d.At
		if i < len(d.Params) {
			at = d.Params[i].At
		}
		switch {
		case p.Mode == ast.Mut:
			c.errorf(at, "parameter %s of %s is mut, and JavaScript is passed a copy of a number: take it by value and return the new one", p.Name, d.Name)
		case !crossesToJS(p.Type):
			c.errorf(at, "parameter %s of %s is %s, which does not cross to JavaScript: an extern \"js\" function takes %s", p.Name, d.Name, p.Type, jsTypes)
		}
	}
	if sig.Result != nil && (!crossesToJS(sig.Result) || sig.ResultBorrow) {
		c.errorf(d.At, "%s returns %s, which does not cross from JavaScript: an extern \"js\" function returns %s, or nothing", d.Name, sig.Result, jsTypes)
	}
}

const jsTypes = "bool, i8 to i64, u8 to u64, int, uint, f32 or f64"

// crossesToJS reports whether t is a type an extern "js" function
// takes and returns: one a WebAssembly import passes as it is, a bool
// or a number, of a width WebAssembly has. size and offset are
// wasm32's pointer width and say nothing JavaScript would know.
func crossesToJS(t types.Type) bool {
	b, ok := t.(*types.Basic)
	if !ok || b.Unit != nil {
		return false
	}
	switch b.Kind {
	case types.Bool, types.Int, types.Uint, types.I8, types.I16, types.I32, types.I64,
		types.U8, types.U16, types.U32, types.U64, types.F32, types.F64:
		return true
	}
	return false
}
