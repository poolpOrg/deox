package main

import (
	"slices"
	"strings"
	"testing"
)

// TestExportClashMacroPlace: the build's words for an export named like
// a macro, read from a failed compile as clang and gcc write it. clang,
// Apple's among them, follows the error with the macro's place in a
// header ("expanded from macro 'NULL'"), which the message gives; gcc
// writes no such note for a system header's macro, and the message has
// no place. A macro of a header the package imports is not one: the
// export's C face does not include it (#2338's follow-up).
func TestExportClashMacroPlace(t *testing.T) {
	unit := "int NULL(void) { return 1; }\n"
	sites := map[string]string{"NULL": "lib.dx:3:1"}
	macros := func() map[string]bool { return map[string]bool{"NULL": true} }
	for _, tc := range []struct{ name, out, want string }{
		{"clang", "u0.c:1:5: error: expected identifier or '('\n/usr/lib/clang/23/include/__stddef_null.h:26:16: note: expanded from macro 'NULL'\n",
			`lib.dx:3:1: @export("NULL") takes the name of a macro C's headers define (/usr/lib/clang/23/include/__stddef_null.h:26), which rewrites its C face`},
		{"gcc", "u0.c:1:5: error: expected identifier or ‘(’ before ‘void’\n",
			`lib.dx:3:1: @export("NULL") takes the name of a macro C's headers define, which rewrites its C face`},
	} {
		got := exportNameClash(tc.out, unit, sites, macros)
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: got\n%s\nwant it to say\n%s", tc.name, got, tc.want)
		}
	}
}

// TestPreprocessArgs: the -E -dM rerun of a failed unit's compile takes
// its command less -c, -o FILE (joined or apart) and the flags that write a dependency
// file or clang's compilation-database entry, joined or apart, which
// it would write again (gpu's reviews of #2338 and #2361).
func TestPreprocessArgs(t *testing.T) {
	for _, tc := range []struct{ in, want []string }{
		{[]string{"cc", "-O2", "-c", "-I", "d", "-o", "u.o", "u.c"}, []string{"cc", "-O2", "-I", "d", "u.c", "-E", "-dM"}},
		{[]string{"cc", "-MD", "-MF", "u.d", "-MT", "u.o", "-c", "-o", "u.o", "u.c"}, []string{"cc", "u.c", "-E", "-dM"}},
		{[]string{"cc", "-MMD", "-MP", "-MFu.d", "-MQu.o", "-M", "-MM", "-MG", "-c", "u.c"}, []string{"cc", "u.c", "-E", "-dM"}},
		{[]string{"clang", "-MJ", "u.json", "-MJu2.json", "-c", "u.c"}, []string{"clang", "u.c", "-E", "-dM"}},
		{[]string{"cc", "-c", "-ou.o", "u.c"}, []string{"cc", "u.c", "-E", "-dM"}},
		// What both compilers take as an output name, and clang's
		// -object, unused at -E.
		{[]string{"cc", "-openmp", "-objcmt-migrate-literals", "-object", "-O2", "u.c"}, []string{"cc", "-O2", "u.c", "-E", "-dM"}},
	} {
		if got := preprocessArgs(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("preprocessArgs(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
