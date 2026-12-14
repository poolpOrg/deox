package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuiltinOutsideStd checks that @builtin is refused outside the
// standard library, naming the std package that offers the function,
// and accepted under std (SPEC §8.2).
func TestBuiltinOutsideStd(t *testing.T) {
	std, err := filepath.Abs(stdRoot)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	write := func(rel, src string) {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("deox.mod", "module example.com/m\n")
	write("main.dx", "import \"example.com/m/os\"\n\nfn main() {\n    println(f\"{os.env(\"HOME\") or \"none\"}\")\n}\n")
	for _, tc := range []struct{ decl, want string }{
		{"@builtin pub fn env(name: string) -> Option[string]\n", `@builtin is for the standard library alone: its body is the runtime's, which a package outside std reaches only through std or unsafe; remove @builtin and call os.env, imported from "os"`},
		{"@builtin pub fn env(name: string) -> Option[string]\n\n@builtin pub fn frob() -> int\n", "remove @builtin and give frob a body"},
	} {
		write("os/os.dx", tc.decl)
		_, errs := CheckDir(Config{StdRoot: std}, root)
		found := false
		for _, e := range errs {
			if strings.Contains(e.Msg, tc.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%q: want an error containing %q, got %v", tc.decl, tc.want, errs)
		}
	}

	// The same declaration under std is the standard library's own.
	extra := filepath.Join(std, "os", "zz_builtin_test_only.dx")
	overlay := map[string][]byte{extra: []byte("@builtin pub fn env_again(name: string) -> Option[string]\n")}
	src := []byte("import \"os\"\n\nfn main() {\n    println(f\"{os.env_again(\"HOME\") or \"none\"}\")\n}\n")
	if _, errs := Check(Config{StdRoot: std, Overlay: overlay}, filepath.Join(root, "std.dx"), src); len(errs) != 0 {
		t.Errorf("@builtin under std: %v, want no errors", errs)
	}
}
