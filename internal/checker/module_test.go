package checker

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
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
		if !ok || filepath.Base(e.File) != "main.dx" || !strings.Contains(e.Msg, sub) {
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
		"a.dx": true, "a_test.dx": false, "a_" + runtime.GOOS + ".dx": true,
		"a_" + runtime.GOARCH + ".dx": true, "a_" + runtime.GOOS + "_" + runtime.GOARCH + ".dx": true,
		"a_plan9.dx": true, "snake_case.dx": true,
	}
	for _, os_ := range target.OSNames() {
		if os_ != runtime.GOOS {
			cases["a_"+os_+".dx"] = false
			cases["a_"+os_+"_"+runtime.GOARCH+".dx"] = false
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

// TestStdInternal checks that a package under the standard library's
// internal directory is imported by the library's own packages and by
// nothing else: a program, or a module's package, is refused.
func TestStdInternal(t *testing.T) {
	std, err := filepath.Abs(stdRoot)
	if err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(std, "internal", "probe", "probe.dx")
	user := filepath.Join(std, "encoding", "hex", "zz_uses_internal.dx")
	overlay := map[string][]byte{
		probe: []byte("pub fn one() -> int {\n    return 1\n}\n"),
		user:  []byte("import \"internal/probe\"\n\npub fn probed() -> int {\n    return probe.one()\n}\n"),
	}
	root := t.TempDir()
	main := filepath.Join(root, "main.dx")
	overlay[main] = []byte("import \"encoding/hex\"\n\nfn main() {\n    print(f\"{hex.probed()}\")\n}\n")
	if _, errs := CheckDir(Config{StdRoot: std, Overlay: overlay}, root); len(errs) != 0 {
		t.Fatalf("a std package importing internal/probe: %v, want no errors", errs)
	}
	overlay[main] = []byte("import \"internal/probe\"\n\nfn main() {\n    print(f\"{probe.one()}\")\n}\n")
	_, errs := CheckDir(Config{StdRoot: std, Overlay: overlay}, root)
	if len(errs) == 0 || !strings.Contains(errs[0].Msg, "packages under internal are importable only from the standard library's own packages") {
		t.Fatalf("a program importing internal/probe: %v, want the internal rule", errs)
	}
}

// TestPrivateMethods checks that a method without pub is called only in
// the package that declares it, like a function and a field: on a
// struct, through &, and on an enum; and that a type with a destructor
// is taken apart by a pattern in its own package alone.
func TestPrivateMethods(t *testing.T) {
	_, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/private")
	want := []string{
		"6:15: method hidden of box.Box is not exported by package box",
		"7:6: method bump of box.Box is not exported by package box",
		"8:24: method code of box.Kind is not exported by package box",
		"9:20: Box.inner is not exported by package box",
		"10:9: box.Guard has a destructor and is taken apart only in package box, which declares it",
	}
	if len(errs) != len(want) {
		t.Errorf("got %d errors, want %d", len(errs), len(want))
	}
	for i, e := range errs {
		got := e.Error()
		if i >= len(want) || !strings.Contains(got, want[i]) {
			t.Errorf("unexpected error: %s", got)
		}
	}
}
