package bind

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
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

// TestVectorType: the SIMD vectors clang spells, and what is not one.
func TestVectorType(t *testing.T) {
	for in, want := range map[string]struct {
		n    int
		elem string
	}{
		"__attribute__((__vector_size__(4 * sizeof(float)))) float": {4, "float"},
		"__attribute__((neon_vector_type(4))) float":                {4, "float"},
		"__attribute__((neon_polyvector_type(16))) poly8_t":         {16, "poly8_t"},
		"int __attribute__((ext_vector_type(4)))":                   {4, "int"},
	} {
		n, elem, ok := vectorType(in)
		if !ok || n != want.n || elem != want.elem {
			t.Errorf("%q: %d %q %v, want %d %q", in, n, elem, ok, want.n, want.elem)
		}
	}
	for _, in := range []string{
		"float",
		"__attribute__((__vector_size__(4 * sizeof(float)))) float *",
		"__attribute__((__vector_size__(4 * sizeof(float)))) float (float)",
	} {
		if _, _, ok := vectorType(in); ok {
			t.Errorf("%q is read as a vector", in)
		}
	}
}

// TestRecordedBuiltins binds a fragment of what clang 23.1.5 writes for
// glibc 2.44's string.h, stdio.h and wchar.h (testdata/
// clang23_builtins.json, recorded): the implicit declaration clang makes
// of each builtin, then the header's own, whose type spells size_t as
// clang's predefined __size_t and whose format parameter's type carries
// _Nonnull. Each function binds, with ffi.c_size_t for __size_t (#2276);
// no clang is run.
func TestRecordedBuiltins(t *testing.T) {
	data, err := os.ReadFile("testdata/clang23_builtins.json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := decodeOrdered(json.NewDecoder(bytes.NewReader(data)))
	if err != nil {
		t.Fatal(err)
	}
	root, ok := v.(*node)
	if !ok {
		t.Fatal("no translation unit in the fragment")
	}
	b := &binder{opts: Options{All: true}, header: "/recorded.h", records: map[string]*record{}, enums: map[string]*enum{},
		typedefs: map[string]*typedef{}, want: map[string]bool{}}
	b.collect(root)
	got := map[string]string{}
	for _, f := range b.funcs {
		s, err := b.function(f)
		if err != nil {
			t.Errorf("%s is not bound: %v", f.name, err)
			continue
		}
		got[f.name] = s
	}
	for name, want := range map[string]string{
		"strlen":   "fn strlen(__s: *ffi.c_char) -> ffi.c_size_t",
		"wcslen":   "fn wcslen(__s: *ffi.c_int) -> ffi.c_size_t",
		"fread":    "fn fread(__ptr: *mut ffi.c_void, __size: ffi.c_size_t, __n: ffi.c_size_t, __stream: *mut _IO_FILE) -> ffi.c_size_t",
		"printf":   "fn printf(__format: *ffi.c_char, ...) -> ffi.c_int",
		"snprintf": "fn snprintf(__s: *mut ffi.c_char, __maxlen: ffi.c_size_t, __format: *ffi.c_char, ...) -> ffi.c_int",
	} {
		if !strings.HasSuffix(got[name], want) {
			t.Errorf("%s: %q, want it to end %q", name, got[name], want)
		}
	}
	for _, s := range b.skipped {
		t.Errorf("left out: %s", s)
	}
}

// TestPredefinedSpellings: clang's predefined sugar types and the
// nullability qualifiers, which say nothing of a type's layout (#2276).
func TestPredefinedSpellings(t *testing.T) {
	for in, want := range map[string]string{
		"const char *restrict _Nonnull _Nonnull": "char *",
		"char *_Nullable":                        "char *",
		"int *_Null_unspecified":                 "int *",
		"void *_Nullable_result":                 "void *",
		"__size_t (const char *)":                "__size_t (char *)",
	} {
		got, err := parseType(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if got.String() != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
	b := &binder{typedefs: map[string]*typedef{}}
	for name, want := range map[string]string{"__size_t": "ffi.c_size_t", "__signed_size_t": "ffi.c_ssize_t", "__ptrdiff_t": "int"} {
		got, err := b.typ(&cType{kind: cTypedef, name: name}, true)
		if err != nil || got != want {
			t.Errorf("%s: %q, %v; want %s", name, got, err, want)
		}
	}
	for name, signed := range map[string]bool{"__size_t": false, "__signed_size_t": true, "__ptrdiff_t": true} {
		_, s, err := b.bitSign(&cType{kind: cTypedef, name: name})
		if err != nil || s != signed {
			t.Errorf("a bit-field of %s: signed %v, %v; want %v", name, s, err, signed)
		}
	}
}
