package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckBuildmode: deox check -buildmode=c-archive or c-shared checks
// a package as the library deox build would make, whose header must
// spell an export's types; without it, or with exe, as a program, whose
// exports are its own C's (#2391). firmware has no rules of its own to
// check, and is refused.
func TestCheckBuildmode(t *testing.T) {
	t.Parallel()
	cache := sharedCache(t)
	pkg, _ := filepath.Abs("testdata/carchive/optexport")
	for _, c := range []struct {
		flag, want string
		ok         bool
	}{
		{"", "ok\n", true},
		{"-buildmode=exe", "ok\n", true},
		{"-buildmode=c-archive", "@export(\"opt_export\"): the result is ffi.c_int?, which a C header cannot spell", false},
		{"-buildmode=c-shared", "@export(\"opt_export\"): the result is ffi.c_int?, which a C header cannot spell", false},
		{"-buildmode=firmware", "deox check -buildmode takes exe (a program's rules) or c-archive or c-shared", false},
	} {
		args := []string{"check"}
		if c.flag != "" {
			args = append(args, c.flag)
		}
		out, err := deox(t, cache, nil, append(args, pkg)...)
		if (err == nil) != c.ok || !strings.Contains(out, c.want) {
			t.Errorf("deox %s: %v\n%s\nwant %q", strings.Join(args, " "), err, out, c.want)
		}
	}
}
