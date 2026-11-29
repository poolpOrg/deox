package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

var wasi = target.Target{OS: "wasi", Arch: "wasm32"}

// checkJS checks src as app_wasi.dx in a directory of its own, beside
// app_wasi.js unless js is "", for wasi/wasm32.
func checkJS(t *testing.T, src, js string) (*Info, []*Error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app_wasi.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if js != "" {
		if err := os.WriteFile(filepath.Join(dir, "app_wasi.js"), []byte(js), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return CheckDir(Config{StdRoot: stdRoot, Target: wasi}, dir)
}

// TestExternJS checks what an extern "js" function may be (docs/js.md,
// steps 1 to 4): numbers, bools, strings, byte slices and js.Values
// across, a Result[T, js.Error] or a js.Promise[T] back, a JS file beside it, the call in
// unsafe, charged ffi.
func TestExternJS(t *testing.T) {
	const js = "export function add(a, b) { return a + b; }\n"
	t.Run("ok", func(t *testing.T) {
		info, errs := checkJS(t, `import "js"

extern "js" fn add(a: i32, b: i32) -> i32
extern "js" fn flags(x: bool, y: u8, z: i64, w: uint, f: f32, g: f64) -> bool
extern "js" fn tick()
extern "js" fn title(s: string, b: []u8, out: mut []u8) -> string
extern "js" fn parse(s: string) -> Result[f64, js.Error]
extern "js" fn name() -> Result[string, js.Error]
extern "js" fn check() -> Result[(), js.Error]
extern "js" fn wrap(v: js.Value, n: f64) -> js.Value
extern "js" fn find(v: js.Value) -> Result[js.Value, js.Error]
extern "js" fn later() -> js.Promise[string]
extern "js" fn done() -> js.Promise[()]
extern "js" fn maybe() -> Result[js.Promise[js.Value], js.Error]

fn main() {
    unsafe {
        tick()
        print(f"{add(1, 2)} {flags(true, 1, 2, 3, 4.0, 5.0)}")
    }
}
`, js)
		if len(errs) > 0 {
			t.Fatalf("errors: %v", errs)
		}
		var found bool
		for fn, imp := range info.JS {
			if fn.Name() != "add" {
				continue
			}
			found = true
			if imp.Module != "main/app_wasi.js" || filepath.Base(imp.Source) != "app_wasi.js" {
				t.Errorf("add is imported from %+v", imp)
			}
			if fc := info.Caps.Funcs[fn]; fc == nil || fc.Set&CapFFI == 0 {
				t.Errorf("add is not charged ffi: %+v", fc)
			}
		}
		if !found {
			t.Error("no JS import recorded for add")
		}
	})
	for _, tc := range []struct {
		name, src, js, want string
	}{
		{"list parameter", `extern "js" fn f(s: List[int])`, js,
			`parameter s of f is List[int], which does not cross to JavaScript: an extern "js" function takes bool, i8 to i64, u8 to u64, int, uint, f32, f64, string, js.Value, []u8 or mut []u8`},
		{"slice parameter", `extern "js" fn f(s: []i32)`, js,
			`parameter s of f is []i32, which does not cross to JavaScript`},
		{"list result", `extern "js" fn f() -> List[int]`, js,
			`f returns List[int], which does not cross from JavaScript: an extern "js" function returns bool, i8 to i64, u8 to u64, int, uint, f32, f64, string, js.Value or js.Promise[T] of one of them or of (), a Result[T, js.Error] of one of them, or nothing`},
		{"slice result", `extern "js" fn f() -> []u8`, js,
			`f returns []u8, which does not cross from JavaScript`},
		{"mut string", `extern "js" fn f(s: mut string)`, js,
			`parameter s of f is mut, and JavaScript is passed a copy of the string: take it by value and return the new one`},
		{"own string", `extern "js" fn f(s: own string)`, js,
			`parameter s of f is own, and JavaScript reads the string only for the call: drop the own, and the caller keeps it`},
		{"own bytes", `extern "js" fn f(b: own []u8)`, js,
			`parameter b of f is own, and JavaScript reads the []u8 only for the call`},
		{"own value", "import \"js\"\nextern \"js\" fn f(v: own js.Value)", js,
			`parameter v of f is own, and JavaScript reads the js.Value only for the call: drop the own, and the caller keeps it`},
		{"mut value", "import \"js\"\nextern \"js\" fn f(v: mut js.Value)", js,
			`parameter v of f is mut, and a js.Value is a handle: take it by value, and what JavaScript changes in the object is seen through every Value that holds it`},
		{"promise parameter", "import \"js\"\nextern \"js\" fn f(p: js.Promise[int])", js,
			`parameter p of f is js.Promise[int], and a promise crosses only from JavaScript: pass the promise as a js.Value`},
		{"promise of a list", "import \"js\"\nextern \"js\" fn f() -> js.Promise[List[int]]", js,
			`f returns js.Promise[List[int]], which does not cross from JavaScript`},
		{"promise of bytes", "import \"js\"\nextern \"js\" fn f() -> js.Promise[[]u8]", js,
			`f returns js.Promise[[]u8], which does not cross from JavaScript`},
		{"other error", "import \"io\"\nextern \"js\" fn f() -> Result[int, io.Error]", js,
			`f returns Result[int, io.Error], and what a JavaScript function throws is a js.Error: return Result[int, js.Error], with import "js"`},
		{"result of a list", "import \"js\"\nextern \"js\" fn f() -> Result[List[int], js.Error]", js,
			`f returns Result[List[int], js.Error], which does not cross from JavaScript`},
		{"size", `extern "js" fn f(n: size)`, js,
			`parameter n of f is size, which does not cross`},
		{"mut", `extern "js" fn f(n: mut int)`, js,
			`parameter n of f is mut, and JavaScript is passed a copy of the int: take it by value and return the new one`},
		{"pointer", `extern "js" fn f(p: *u8)`, js,
			`parameter p of f is *u8, which does not cross`},
		{"variadic", `extern "js" fn f(n: int, ...)`, js,
			`f is a JavaScript function, which is passed exactly the parameters declared: remove the '...'`},
		{"generic", `extern "js" fn f[T](x: T)`, js,
			`f is a JavaScript function, and one import cannot be generic`},
		{"no file", `extern "js" fn f()`, "",
			"f is implemented in app_wasi.js, beside app_wasi.dx, and there is no such file: create it with `export function f(...) { ... }`"},
		{"unsafe", "extern \"js\" fn f()\nfn g() { f() }", js,
			`calling the JavaScript function f needs an unsafe block`},
		{"body", `extern "js" fn f() { }`, js,
			`extern function f cannot have a body`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, errs := checkJS(t, tc.src+"\n\nfn main() { }\n", tc.js)
			for _, e := range errs {
				if strings.Contains(e.Msg, tc.want) {
					return
				}
			}
			t.Errorf("want an error containing %q, got %v", tc.want, errs)
		})
	}
}

// TestJSExport checks what a function exported to JavaScript may be
// (docs/js.md, step 5): parameters it borrows and a result that crosses
// back, and nothing it reaches parks, but what js.promise runs.
func TestJSExport(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		info, errs := checkJS(t, `import "js"
import "time"

@export("greet") fn greet(name: string, n: f64, v: js.Value, b: []u8) -> string {
    return f"{name} {n} {v.kind()} {b.len()}"
}

@export("later") fn later() -> js.Promise[string] {
    return js.promise(fn() -> Result[string, Error] {
        time.sleep(time.milliseconds(1))
        return Ok("later")
    })
}

fn main() { }
`, "")
		if len(errs) > 0 {
			t.Fatalf("errors: %v", errs)
		}
		names := map[string]bool{}
		for _, n := range info.JSExports {
			names[n] = true
		}
		if !names["greet"] || !names["later"] {
			t.Errorf("exports to JavaScript: %v", info.JSExports)
		}
	})
	for _, tc := range []struct {
		name, src, want string
	}{
		{"parks", "import \"time\"\n@export(\"f\") fn f(s: string) {\n    time.sleep(time.milliseconds(1))\n}",
			`f is exported to JavaScript, which calls it on a stack of its own where nothing may park, but it calls time.sleep, which is not declared @noblock (package time); declare it there, or return a js.Promise[T] of js.promise(f), whose task may park`},
		{"receives", "@export(\"f\") fn f(s: string) -> int {\n    let c = chan int()\n    return <-c or 0\n}",
			`f is exported to JavaScript, which calls it on a stack of its own where nothing may park, but it receives from a channel`},
		{"own", `@export("f") fn f(s: own string) { }`,
			`@export: parameter s of f is own, and JavaScript lends what it passes for the call: drop the own, and copy what is kept`},
		{"promise parameter", "import \"js\"\n@export(\"f\") fn f(p: js.Promise[string]) { }",
			`@export: parameter p of f is js.Promise[string], and a promise crosses only to JavaScript: take a js.Value`},
		{"bytes result", "@export(\"f\") fn f(s: string) -> []u8 {\n    return s.bytes()\n}",
			`@export: f returns []u8, which does not cross to JavaScript`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, errs := checkJS(t, tc.src+"\n\nfn main() { }\n", "")
			for _, e := range errs {
				if strings.Contains(e.Msg, tc.want) {
					return
				}
			}
			t.Errorf("want an error containing %q, got %v", tc.want, errs)
		})
	}
}
