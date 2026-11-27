package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/poolpOrg/deoxlang/internal/checker"
)

// quietWarnings are the categories of -Wall -Wextra the generated C
// cannot avoid, or that say nothing about it:
//
//   - unused: a label, a temporary, a helper or a parameter is emitted
//     whether or not this program uses it;
//   - missing-field-initializers: `{ 0 }` and designated initialisers
//     that leave the rest zero are how every value is built;
//   - parentheses-equality: every operand is parenthesised;
//   - type-limits: deox.h tests the signedness of a macro's type
//     parameter with (T)-1 < (T)0.
//
// gcc's -Wmaybe-uninitialized stays on: it is the one that saw a
// continue jump into the loop it was written in the header of. It has
// two false positives in the tree, on the io.Error a process builtin
// builds, which no program below reaches.
var quietWarnings = []string{
	"-Wno-unused", "-Wno-unused-parameter", "-Wno-missing-field-initializers", "-Wno-parentheses-equality",
	"-Wno-type-limits", "-Wno-unknown-warning-option",
}

// TestGeneratedCWarnings compiles the C of programs that used to draw
// warnings with -Wall -Wextra as errors, under gcc and under clang: a
// function whose last statement is a match or a loop the checker knows
// never falls through (-Wreturn-type), a match used as a value and an
// `or panic` (-Wsometimes-uninitialized), a package-level variable of a
// struct type (-Wtentative-definition-incomplete-type).
func TestGeneratedCWarnings(t *testing.T) {
	slow(t, "compiles the programs again with every warning on")
	t.Parallel()
	files := []string{
		"../../examples/calc.dx", "../../examples/tpl.dx", "../../examples/errors.dx",
		"../../examples/chat.dx", "../../examples/gz.dx",
		"../checker/testdata/ok/noreturn.dx", "../checker/testdata/ok/loopheader.dx",
		"../checker/testdata/ok/onceloop.dx",
	}
	var compilers []string
	for _, cc := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(cc); err == nil {
			compilers = append(compilers, cc)
		}
	}
	if len(compilers) == 0 {
		t.Skip("neither gcc nor clang")
	}
	dir := t.TempDir()
	h, _ := Runtime()
	if err := os.WriteFile(filepath.Join(dir, "deox.h"), []byte(h), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, file, src)
		if len(errs) > 0 {
			t.Fatalf("%s: check: %v", file, errs[0])
		}
		c, err := Generate(info)
		if err != nil {
			t.Fatalf("%s: generate: %v", file, err)
		}
		unit := filepath.Join(dir, filepath.Base(file)+".c")
		if err := os.WriteFile(unit, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, cc := range compilers {
			args := append([]string{"-std=gnu11", "-O2", "-c", "-o", os.DevNull, "-I", dir, "-Wall", "-Wextra", "-Werror"}, quietWarnings...)
			if out, err := exec.Command(cc, append(args, unit)...).CombinedOutput(); err != nil {
				t.Errorf("%s, %s: %v\n%s", file, cc, err, out)
			}
		}
	}
}
