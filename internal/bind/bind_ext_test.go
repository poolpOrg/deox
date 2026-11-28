package bind_test

// The tests that check what is bound, with the checker, which imports
// this package to bind the headers a program imports: so they are a
// package of their own.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/bind"
	"github.com/poolpOrg/deox/internal/checker"
)

func clang(t *testing.T) string {
	for _, c := range []string{os.Getenv("DEOX_CLANG"), "clang"} {
		if c == "" {
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	t.Skip("no clang")
	return ""
}

// TestBind binds testdata/demo.h and checks what it writes: each kind
// of declaration, what is left out and why, and that the whole checks.
func TestBind(t *testing.T) {
	var out bytes.Buffer
	if err := bind.Bind(bind.Options{Header: "testdata/demo.h", Clang: clang(t), Link: "demo"}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		`link "demo"`,
		"pub let DEMO_VERSION = 3",
		`pub let DEMO_NAME = "demo"`,
		"@c struct demo_ctx { }",
		"pub let DEMO_ERR: ffi.c_int = -1",
		"pub let DEMO_BIG: ffi.c_int = 16",
		"@c @size(24) struct demo_point {\n    @offset(0) x: ffi.c_int\n    @offset(4) y: ffi.c_int\n    @offset(8) weight: ffi.c_double\n    @offset(16) tag: [4]ffi.c_uchar\n}",
		"extern \"c\" fn demo_open(path: *ffi.c_char, flags: ffi.c_int) -> *mut demo_ctx",
		"extern \"c\" fn demo_read(c: *mut demo_ctx, buf: *mut ffi.c_void, n: ffi.c_size_t, got: *mut ffi.c_size_t) -> ffi.c_int",
		"extern \"c\" fn demo_log(c: *mut demo_ctx, fmt: *ffi.c_char, ...) -> ffi.c_int",
		"extern \"c\" fn demo_each(c: *mut demo_ctx, cb: extern \"c\" fn(*mut ffi.c_void, *ffi.c_char) -> ffi.c_int, user: *mut ffi.c_void)",
		"extern \"c\" fn demo_center(pts: *demo_point, n: u32) -> demo_point",
		"extern \"c\" fn demo_measure(h: *demo_holder, v: *mut demo_value, f: *mut demo_flags) -> ffi.c_ulong",
		"// Opaque here: a union has no layout deoxlang can write. Use it through pointers.\n@c struct demo_value { }",
		"// Opaque here: it has bit-fields. Use it through pointers.\n@c struct demo_flags { }",
		"// demo_precise is not bound: C's long double has no deoxlang type",
		"extern \"c\" fn demo_type_names(type: ffi.c_int, fn_: ffi.c_int, a2: *mut ffi.c_char) -> ffi.c_int",
		"// Opaque here: field v: union demo_value cannot be bound by value: a union has no layout deoxlang can write. Use it through pointers.\n@c struct demo_holder { }",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	for _, not := range []string{"demo_inline", "__clang__", "uintmax_t", "pub type demo_size"} {
		if strings.Contains(text, not) {
			t.Errorf("%q is bound:\n%s", not, text)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "demo.dx"), []byte(strings.Replace(text, `link "demo"`, "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte("fn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	std, _ := filepath.Abs("../../std")
	if _, errs := checker.CheckDir(checker.Config{StdRoot: std}, dir); len(errs) > 0 {
		t.Errorf("the bindings do not check: %v\n%s", errs, text)
	}
}

// TestBindPacked binds testdata/packed.h: a struct whose layout C was
// asked to change, packed or under #pragma pack, is @c @packed when C
// places every field at the next byte and each field may lie at any
// address, bound as any other when its layout is the natural one, and
// opaque otherwise; the bindings check.
func TestBindPacked(t *testing.T) {
	var out bytes.Buffer
	if err := bind.Bind(bind.Options{Header: "testdata/packed.h", Clang: clang(t)}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"@c @packed @size(5) struct pk_attr {\n    @offset(0) a: ffi.c_char\n    @offset(1) b: ffi.c_int\n}",
		"@c @packed @size(5) struct pk_pragma {\n    @offset(0) a: ffi.c_char\n    @offset(1) b: ffi.c_int\n}",
		"@c @size(8) struct pk_plain {\n    @offset(0) a: ffi.c_char\n    @offset(4) b: ffi.c_int\n}",
		"@c @size(8) struct pk_loose {\n    @offset(0) a: ffi.c_char\n    @offset(4) b: ffi.c_int\n}",
		"@c @size(2) struct pk_bytes {\n    @offset(0) a: ffi.c_char\n    @offset(1) b: ffi.c_char\n}",
		"@c @size(9) struct pk_nested {\n    @offset(0) tag: ffi.c_char\n    @offset(1) inner: pk_attr\n    @offset(6) pad: [3]ffi.c_uchar\n}",
		"// Opaque here: it is under #pragma pack, so C does not lay it out as a @c struct is laid out. Use it through pointers.\n@c struct pk_two { }",
		"// Opaque here: it has an alignment of its own, so C does not lay it out as a @c struct is laid out. Use it through pointers.\n@c struct pk_wide { }",
		"// Opaque here: it is packed, and field p is struct pk_plain, which a @packed struct holds only at an address of its own alignment. Use it through pointers.\n@c struct pk_holds { }",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "packed.dx"), out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	std, _ := filepath.Abs("../../std")
	if _, errs := checker.CheckDir(checker.Config{StdRoot: std}, dir); len(errs) > 0 {
		t.Errorf("the bindings do not check: %v\n%s", errs, text)
	}
}
