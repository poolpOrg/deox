package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOverlay checks that Config.Overlay stands in for the files of a
// package: a file on disk is replaced, a file that exists nowhere else
// joins its directory, and an imported package is read through it too.
func TestOverlay(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) string {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	std, err := filepath.Abs(stdRoot)
	if err != nil {
		t.Fatal(err)
	}
	write("deox.mod", "module example.com/app\n")
	lib := write("lib/lib.dx", "pub fn one() -> int {\n    return 1\n}\n")
	write("main.dx", "import \"example.com/app/lib\"\n\nfn main() {\n    println(f\"{lib.one() + extra()}\")\n}\n")
	extra := filepath.Join(root, "extra.dx")

	// On disk the package does not check: extra is declared nowhere.
	_, errs := CheckDir(Config{StdRoot: std}, root)
	if len(errs) != 1 || errs[0].Msg != "undefined: extra" {
		t.Fatalf("without an overlay: %v, want undefined: extra", errs)
	}
	// A file that is only in the overlay declares it.
	overlay := map[string][]byte{extra: []byte("fn extra() -> int {\n    return 2\n}\n")}
	if _, errs := CheckDir(Config{StdRoot: std, Overlay: overlay}, root); len(errs) != 0 {
		t.Fatalf("with extra.dx in the overlay: %v, want no errors", errs)
	}
	// The overlay replaces a file of an imported package.
	overlay[lib] = []byte("pub fn uno() -> int {\n    return 1\n}\n")
	_, errs = CheckDir(Config{StdRoot: std, Overlay: overlay}, root)
	if len(errs) != 1 || !strings.Contains(errs[0].Msg, "package lib has no exported one") {
		t.Fatalf("with lib.dx replaced: %v, want lib to have lost one", errs)
	}
	// A directory that exists only in the overlay is a package.
	ghost := filepath.Join(root, "ghost", "ghost.dx")
	_, errs = CheckDir(Config{StdRoot: std, Overlay: map[string][]byte{ghost: []byte("fn main() {\n    println(nope)\n}\n")}}, filepath.Dir(ghost))
	if len(errs) != 1 || errs[0].Msg != "undefined: nope" || errs[0].File != ghost {
		t.Fatalf("a package only in the overlay: %v, want undefined: nope in %s", errs, ghost)
	}
}

// TestPartial checks that Config.Partial goes on past a syntax error
// in a single file: the syntax error is reported, and so is what the
// checker finds in the declarations that parsed.
func TestPartial(t *testing.T) {
	src := []byte("fn broken( {\n}\n\nfn main() {\n    let n: int = \"text\"\n    println(f\"{n}\")\n}\n")
	_, errs := Check(Config{StdRoot: stdRoot}, "t.dx", src)
	if len(errs) != 1 || errs[0].Pos.Line != 1 {
		t.Fatalf("without Partial: %v, want the syntax error alone", errs)
	}
	info, errs := Check(Config{StdRoot: stdRoot, Partial: true}, "t.dx", src)
	if len(errs) != 2 || errs[0].Pos.Line != 1 || errs[1].Pos.Line != 5 {
		t.Fatalf("with Partial: %v, want the syntax error and the type error on line 5", errs)
	}
	if len(info.Packages) == 0 || len(info.Types) == 0 {
		t.Errorf("with Partial: nothing recorded for the part that parsed")
	}
}
