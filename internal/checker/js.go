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

// checkABI refuses an extern with an ABI deox does not call
// through, and an extern "js" outside a WebAssembly build.
func (c *Checker) checkABI(p *pkg, d *ast.FuncDecl, file string) {
	if d.Asm != nil {
		// A function written in assembly: its conventions are its own
		// (asmfunc.go).
		return
	}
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
		c.errorf(d.At, "extern %q: deox calls C, extern \"c\", and a page's JavaScript, extern \"js\"; write one of the two", d.Extern)
	}
}

// checkJSSignature holds an extern "js" function's signature to what
// crosses to JavaScript (docs/js.md): numbers and bools as they are, a
// string or a []u8 as a pointer and a length, a js.Value as its slot,
// and a result that may be
// a Result[T, js.Error], which catches what the function throws.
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
		switch k := JSKind(p.Type); {
		case k == "promise":
			c.errorf(at, "parameter %s of %s is %s, and a promise crosses only from JavaScript: pass the promise as a js.Value", p.Name, d.Name, p.Type)
		case k == "":
			c.errorf(at, "parameter %s of %s is %s, which does not cross to JavaScript: an extern \"js\" function takes %s", p.Name, d.Name, p.Type, jsParamTypes)
		case p.Mode == ast.Mut && k == "value":
			c.errorf(at, "parameter %s of %s is mut, and a js.Value is a handle: take it by value, and what JavaScript changes in the object is seen through every Value that holds it", p.Name, d.Name)
		case p.Mode == ast.Mut && k != "bytes":
			c.errorf(at, "parameter %s of %s is mut, and JavaScript is passed a copy of the %s: take it by value and return the new one", p.Name, d.Name, p.Type)
		case p.Mode == ast.Own && (k == "string" || k == "bytes" || k == "value"):
			c.errorf(at, "parameter %s of %s is own, and JavaScript reads the %s only for the call: drop the own, and the caller keeps it", p.Name, d.Name, p.Type)
		}
	}
	if sig.Result == nil {
		return
	}
	r := sig.Result
	if n, ok := r.(*types.Named); ok && c.resultType != nil && n.Origin() == c.resultType {
		if !isJSError(n.Args[1]) {
			c.errorf(d.At, "%s returns %s, and what a JavaScript function throws is a js.Error: return Result[%s, js.Error], with import \"js\"", d.Name, r, n.Args[0])
			return
		}
		if types.Identical(n.Args[0], types.Unit) {
			return
		}
		r = n.Args[0]
	}
	if k := JSKind(r); k == "" || k == "bytes" || sig.ResultBorrow {
		c.errorf(d.At, "%s returns %s, which does not cross from JavaScript: an extern \"js\" function returns %s, a Result[T, js.Error] of one of them, or nothing", d.Name, sig.Result, jsResultTypes)
	}
}

const (
	jsNumbers     = "bool, i8 to i64, u8 to u64, int, f32, f64"
	jsParamTypes  = jsNumbers + ", string, js.Value, []u8 or mut []u8"
	jsResultTypes = jsNumbers + ", string, js.Value or js.Promise[T] of one of them or of ()"
)

// JSKind is how a value of type t crosses to JavaScript, as the deox.js
// section of a module names it (internal/cgen/js.go): a number's type
// ("i32", "u8"), int and uint as "i64" and "u64", "bool", "string", or
// "bytes" for a []u8, "value" for a js.Value, a slot of the host's
// table, and "promise" for a js.Promise[T] whose T crosses back, as a
// result does, or is (). It is "" for a type that does not
// cross. size and offset are wasm32's pointer width and say nothing
// JavaScript would know.
func JSKind(t types.Type) string {
	if s, ok := t.(*types.Slice); ok {
		if b, ok := s.Elem.(*types.Basic); ok && b.Kind == types.U8 && b.Unit == nil {
			return "bytes"
		}
		return ""
	}
	if isJSNamed(t, "Value") {
		return "value"
	}
	if isJSNamed(t, "Promise") {
		if n := t.(*types.Named); len(n.Args) == 1 && JSPromised(n.Args[0]) != "" {
			return "promise"
		}
		return ""
	}
	b, ok := t.(*types.Basic)
	if !ok || b.Unit != nil {
		return ""
	}
	switch b.Kind {
	case types.Int:
		return "i64"
	case types.Uint:
		return "u64"
	case types.Float:
		return "f64"
	case types.Bool, types.I8, types.I16, types.I32, types.I64,
		types.U8, types.U16, types.U32, types.U64, types.F32, types.F64, types.String:
		return b.Name
	}
	return ""
}

// JSPromised is how the value of a js.Promise[t] crosses back once the
// promise settles: t's kind, or "-" for (). It is "" for a t that does
// not cross from JavaScript.
func JSPromised(t types.Type) string {
	if types.Identical(t, types.Unit) {
		return "-"
	}
	switch k := JSKind(t); k {
	case "", "bytes", "promise":
		return ""
	default:
		return k
	}
}

// isJSError reports whether t is std/js's Error, what a JavaScript
// function throws.
func isJSError(t types.Type) bool { return isJSNamed(t, "Error") }

// isJSNamed reports whether t is the type std/js declares as name.
func isJSNamed(t types.Type, name string) bool {
	n, ok := t.(*types.Named)
	return ok && n.Obj.Name() == name && n.Obj.Pkg != nil && n.Obj.Pkg.Path == "js"
}

// IsJSResult reports whether t, an extern "js" function's result, is a
// Result[T, js.Error], whose Err is what the function threw.
func IsJSResult(t *types.Named) bool {
	o := t.Origin()
	return o != nil && o.Obj.Name() == "Result" && o.Obj.Pkg != nil && o.Obj.Pkg.Path == "prelude" && len(t.Args) == 2 && isJSError(t.Args[1])
}

// jsCrosses reports whether every parameter and the result of sig have
// a JavaScript kind, which makes an @export of a WebAssembly build an
// export to JavaScript rather than to C (docs/js.md).
func jsCrosses(sig *types.Signature) bool {
	for _, p := range sig.Params {
		if JSKind(p.Type) == "" {
			return false
		}
	}
	return sig.Result == nil || JSKind(sig.Result) != ""
}

// checkJSExport holds a function exported to JavaScript to what
// crosses the other way (docs/js.md): parameters it borrows, and a
// result it gives; and records it, for cgen, which wraps it, and for
// the effects pass, which holds it to @noblock.
func (c *Checker) checkJSExport(fd *funcDecl, a *ast.Attr, name string) {
	d, sig := fd.decl, fd.obj.Sig
	for _, p := range sig.Params {
		switch k := JSKind(p.Type); {
		case k == "promise":
			c.errorf(a.At, "@export: parameter %s of %s is %s, and a promise crosses only to JavaScript: take a js.Value", p.Name, d.Name, p.Type)
			return
		case p.Mode != ast.Borrow:
			c.errorf(a.At, "@export: parameter %s of %s is %s, and JavaScript lends what it passes for the call: drop the %s, and copy what is kept", p.Name, d.Name, p.Mode, p.Mode)
			return
		}
	}
	if sig.Result != nil && (JSKind(sig.Result) == "bytes" || sig.ResultBorrow) {
		c.errorf(a.At, "@export: %s returns %s, which does not cross to JavaScript: return %s", d.Name, sig.Result, jsResultTypes)
		return
	}
	c.checkExportName(a, name)
	c.info.JSExports[fd.obj] = name
}
