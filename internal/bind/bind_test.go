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
