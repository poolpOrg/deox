package lsp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/parser"
)

// TestUnusedImportsKeep checks what keeps an import that its own file
// does not name as a qualifier (#1511): a C header, whose names are
// read bare; a doc example's code, compiled with the package's imports;
// and another file of the package.
func TestUnusedImportsKeep(t *testing.T) {
	src := `import "SDL3/SDL.h"
import "database/sqlite"
import "strings"
import "encoding/hex"

/// The table, as sqlite.open_memory() makes it.
fn table() -> int => 1
`
	file, err := parser.ParseFile("a.dx", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	toks, _ := lexer.All([]byte(src))
	unused := unusedImports(newText([]byte(src)), toks, file, map[string]bool{"strings": true})
	if len(unused) != 1 || unused[0].path != "encoding/hex" {
		t.Errorf("unused imports: %+v, want encoding/hex alone", unused)
	}
}

// TestPackageQualifiers checks that a package's other files keep an
// import, and that a file of a directory of programs is a package of
// its own.
func TestPackageQualifiers(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := write("a.dx", "import \"strings\"\n\nfn helper() -> int => 1\n")
	write("b.dx", "fn main() {\n    println(strings.to_upper(\"x\"))\n}\n")
	read := func(p string) ([]byte, bool) {
		b, err := os.ReadFile(p)
		return b, err == nil
	}
	if got := PackageQualifiers(a, read); !got["strings"] {
		t.Errorf("PackageQualifiers(a.dx) = %v, want strings from b.dx", got)
	}
	write("c.dx", "fn main() {\n    println(\"c\")\n}\n")
	// b.dx and c.dx each have a main: a directory of programs.
	if got := PackageQualifiers(a, read); got != nil {
		t.Errorf("PackageQualifiers in a directory of programs = %v, want nil", got)
	}
}
