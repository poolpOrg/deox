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
// step 1): numbers and bools across, a JS file beside it, the call in
// unsafe, charged ffi.
func TestExternJS(t *testing.T) {
	const js = "export function add(a, b) { return a + b; }\n"
	t.Run("ok", func(t *testing.T) {
		info, errs := checkJS(t, `
extern "js" fn add(a: i32, b: i32) -> i32
extern "js" fn flags(x: bool, y: u8, z: i64, w: uint, f: f32, g: f64) -> bool
extern "js" fn tick()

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
		{"string parameter", `extern "js" fn f(s: string)`, js,
			`parameter s of f is string, which does not cross to JavaScript: an extern "js" function takes bool, i8 to i64`},
		{"list result", `extern "js" fn f() -> List[int]`, js,
			`f returns List[int], which does not cross from JavaScript`},
		{"size", `extern "js" fn f(n: size)`, js,
			`parameter n of f is size, which does not cross`},
		{"mut", `extern "js" fn f(n: mut int)`, js,
			`parameter n of f is mut, and JavaScript is passed a copy of a number: take it by value and return the new one`},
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
