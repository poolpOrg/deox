package cgen

import (
	"regexp"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestNoinlineInUnits holds @noinline and @cold to a release build's
// units (GeneratePackages), where a function of the main package that
// calls another has a unit's external linkage: defined without static.
// Before, its attributes were dropped there, and clang inlined a
// @noinline function into its caller, which TestCPUProfileTasks, which
// names the function, caught on macOS. An external definition still
// takes no `inline`.
func TestNoinlineInUnits(t *testing.T) {
	src := `fn step(x: int, i: int) -> int { return x * 31 + i }

@noinline fn kept(n: int) -> int {
    let mut x = 0
    for i in 0..n { x = step(x, i) }
    return x
}

@cold fn rare(n: int) -> int { return step(n, 1) }

fn main() {
    println(f"{kept(10) + kept(20) + rare(1)}")
}
`
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "units.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	units, err := GeneratePackages(info, false)
	if err != nil {
		t.Fatal(err)
	}
	var main string
	for _, u := range units {
		if u.Pkg != nil && u.Pkg.IsMain {
			main = u.C
		}
	}
	if main == "" {
		t.Fatal("no unit of the main package")
	}
	for _, re := range []string{
		`(?m)^__attribute__\(\(noinline\)\) dx_int dxe_main_f_kept\([^\n;]*\) \{$`,
		`(?m)^__attribute__\(\(cold, noinline\)\) dx_int dxe_main_f_rare\([^\n;]*\) \{$`,
	} {
		if !regexp.MustCompile(re).MatchString(main) {
			t.Errorf("the main package's unit has no definition matching %s", re)
		}
	}
	if regexp.MustCompile(`(?m)^[^\n;]*\binline\b[^\n;(]*dxe_main_f_kept\(`).MatchString(main) {
		t.Errorf("an external definition was given inline")
	}
}
