package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPointerBuiltinValues: ffi.from_cstring and ffi.string_from, the
// non-generic two of the six builtins SPEC §11.19 keeps to unsafe, are
// no function values, in unsafe or out: a value taken inside unsafe is
// called outside it, where nothing is seen to be unsafe (#2269, values's
// and the leader's review of #2298). Each way a value escapes is refused
// by deox check and by both backends' builds; a closure that calls one
// by name in unsafe is the program's own unsafe, and builds and runs.
func TestPointerBuiltinValues(t *testing.T) {
	t.Parallel()
	const refusal = "cannot be a function value: a value is called where no unsafe is seen"
	cache := sharedCache(t)
	dir := t.TempDir()
	head := "import \"ffi\"\n\n"
	for _, tc := range []struct{ name, src string }{
		{"let_in_unsafe", "fn main() {\n    let c = ffi.to_cstring(\"ab\")\n    let mut g: fn(*ffi.c_char) -> string = fn(p: *ffi.c_char) -> string => \"\"\n    unsafe { g = ffi.from_cstring }\n    println(g(c.ptr()))\n}\n"},
		{"argument", "fn call(f: fn(*ffi.c_void, int) -> string) -> string {\n    unsafe { return f(ffi.string_data(\"ab\"), 2) }\n}\n\nfn main() {\n    unsafe { println(call(ffi.string_from)) }\n}\n"},
		{"field", "struct R { f: fn(*ffi.c_char) -> string }\n\nfn main() {\n    let c = ffi.to_cstring(\"ab\")\n    let mut r = R{ f: fn(p: *ffi.c_char) -> string => \"\" }\n    unsafe { r = R{ f: ffi.from_cstring } }\n    println(r.f(c.ptr()))\n}\n"},
		{"return", "fn give() -> fn(*ffi.c_char) -> string {\n    unsafe { return ffi.from_cstring }\n}\n\nfn main() {\n    let c = ffi.to_cstring(\"ab\")\n    println(give()(c.ptr()))\n}\n"},
		{"package", "let reader = ffi.from_cstring\n\nfn main() {\n    let c = ffi.to_cstring(\"ab\")\n    println(reader(c.ptr()))\n}\n"},
	} {
		src := filepath.Join(dir, tc.name+".dx")
		if err := os.WriteFile(src, []byte(head+tc.src), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, cmd := range [][]string{{"check", src}, {"build", "-o", filepath.Join(dir, tc.name), src}, {"build", "-backend=llvm", "-o", filepath.Join(dir, tc.name+"-ll"), src}} {
			out, err := deox(t, cache, nil, cmd...)
			if err == nil || !strings.Contains(out, refusal) {
				t.Errorf("%s: deox %s: %v, want the refusal %q:\n%s", tc.name, cmd[0], err, refusal, out)
			}
		}
	}
	// The program's own unsafe: a closure that calls by name inside it.
	src := filepath.Join(dir, "wrap.dx")
	text := head + "fn main() {\n    let c = ffi.to_cstring(\"ab\")\n    let read = fn(p: *ffi.c_char) -> string {\n        unsafe { return ffi.from_cstring(p) }\n    }\n    println(read(c.ptr()))\n}\n"
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "wrap-"+backend)
		if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-o", bin, src); err != nil {
			t.Fatalf("wrap, %s: %v\n%s", backend, err, out)
		}
		if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != "ab\n" {
			t.Errorf("wrap, %s: %v %q, want \"ab\\n\"", backend, err, out)
		}
	}
}
