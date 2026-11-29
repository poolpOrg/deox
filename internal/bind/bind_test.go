package bind

import "testing"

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
