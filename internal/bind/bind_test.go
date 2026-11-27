package bind

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deoxlang/internal/checker"
)

// TestParseType reads clang's spellings of C types back.
func TestParseType(t *testing.T) {
	cases := map[string]string{
		"const char *":                         "char *",
		"int (*)(void *, const char *)":        "int (void *, char *) *",
		"unsigned char[4]":                     "unsigned char[4]",
		"unsigned":                             "unsigned int",
		"long int":                             "long",
		"unsigned long long":                   "unsigned long long",
		"struct demo_point":                    "struct demo_point",
		"const struct demo_point *":            "struct demo_point *",
		"char *const *":                        "char * *",
		"int *(int)":                           "int * (int)",
		"void (*(*)(int))(void)":               "void () * (int) *",
		"int (int, ...)":                       "int (int, ...)",
		"void (int) __attribute__((noreturn))": "void (int)",
		"int[2][3]":                            "int[3][2]",
	}
	for in, want := range cases {
		got, err := parseType(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if got.String() != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
	if c, _ := parseType("const char *"); c.elem == nil || !c.elem.isConst {
		t.Error("const char * points at a const char")
	}
}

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
	if err := Bind(Options{Header: "testdata/demo.h", Clang: clang(t), Link: "demo"}, &out); err != nil {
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
		"@c struct demo_point {\n    x: ffi.c_int\n    y: ffi.c_int\n    weight: ffi.c_double\n    tag: [4]ffi.c_uchar\n}",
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
