package checker

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/target"
)

// TestModuleResolution checks a two-module layout: an app importing its
// own packages, an internal package, and a dependency's package, with
// platform and test file suffixes selecting files.
func TestModuleResolution(t *testing.T) {
	info, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/app/cmd/app")
	for _, e := range errs {
		t.Errorf("%v", e)
	}
	if len(errs) > 0 {
		return
	}
	var paths []string
	for _, p := range info.Packages {
		paths = append(paths, p.Path)
	}
	joined := strings.Join(paths, " ")
	for _, want := range []string{"example.com/lib/util", "example.com/app/greet", "example.com/app/internal/secret", "example.com/app/cmd/app"} {
		if !strings.Contains(joined, want) {
			t.Errorf("package %s not loaded; got %s", want, joined)
		}
	}
	// Exactly one platform file and no test file were selected.
	var mainPkg string
	for _, p := range info.Packages {
		if p.IsMain {
			mainPkg = p.Path
			decls := info.Decls[p]
			names := map[string]int{}
			for _, d := range decls {
				if d.Func != nil {
					names[d.Func.Name()]++
				}
			}
			if names["platform"] != 1 || names["helper"] != 1 {
				t.Errorf("file selection wrong: %v", names)
			}
		}
	}
	if mainPkg != "example.com/app/cmd/app" {
		t.Errorf("entry package path %q", mainPkg)
	}
}

// TestModuleErrors checks the internal rule and an unresolvable import.
func TestModuleErrors(t *testing.T) {
	_, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/intruder")
	var msgs []string
	for _, e := range errs {
		msgs = append(msgs, e.Msg)
	}
	all := strings.Join(msgs, "\n")
	if !strings.Contains(all, "importable only from \"example.com/app\"") {
		t.Errorf("expected the internal rule to fire:\n%s", all)
	}
	if !strings.Contains(all, "no module prefix matches; the manifest knows example.com/app, example.com/intruder") {
		t.Errorf("expected an unresolved import error:\n%s", all)
	}
}

// TestNonexhaustive checks that another package's @nonexhaustive enum
// needs a wildcard arm wherever it is matched, also inside a payload,
// and that the declaring package does not; and that only the declaring
// package uses its ordinals.
func TestNonexhaustive(t *testing.T) {
	_, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/app/cmd/levels")
	want := map[int]string{
		11: "util.Level is @nonexhaustive; add a wildcard arm",
		18: "Some(_) not covered; util.Level is @nonexhaustive",
		38: "util.Level is @nonexhaustive and its ordinals belong to its package",
		39: "util.Level is @nonexhaustive and its ordinals belong to its package",
		40: "util.Level is @nonexhaustive and its ordinals belong to its package",
	}
	for _, e := range errs {
		sub, ok := want[e.Pos.Line]
		if !ok || filepath.Base(e.File) != "main.aj" || !strings.Contains(e.Msg, sub) {
			t.Errorf("unexpected error: %v", e)
			continue
		}
		delete(want, e.Pos.Line)
	}
	for line, sub := range want {
		t.Errorf("line %d: expected an error containing %q", line, sub)
	}
}

func TestFileSelection(t *testing.T) {
	cases := map[string]bool{
		"a.aj": true, "a_test.aj": false, "a_" + runtime.GOOS + ".aj": true,
		"a_" + runtime.GOARCH + ".aj": true, "a_" + runtime.GOOS + "_" + runtime.GOARCH + ".aj": true,
		"a_plan9.aj": true, "snake_case.aj": true,
	}
	for _, os_ := range target.OSNames() {
		if os_ != runtime.GOOS {
			cases["a_"+os_+".aj"] = false
			cases["a_"+os_+"_"+runtime.GOARCH+".aj"] = false
		}
	}
	for name, want := range cases {
		if got := FileSelected(name); got != want {
			t.Errorf("%s: selected=%v want %v", name, got, want)
		}
	}
	_ = os.PathSeparator
	_ = filepath.Base
}
