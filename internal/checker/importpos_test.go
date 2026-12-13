package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestImportErrorAtItsFile checks that an import that cannot be loaded
// is reported at the file that imports it and the import's line, a
// second file's and a test file's alike, not at the package's first
// file (it was p.dx:2:1 for a bad import on line 2 of p_test.dx).
func TestImportErrorAtItsFile(t *testing.T) {
	std, err := filepath.Abs(stdRoot)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, src := range map[string]string{
		"p.dx":      "pub fn one() -> int => 1\n",
		"q.dx":      "\n\nimport \"no/such/one\"\n\npub fn two() -> int => 2\n",
		"p_test.dx": "\nimport \"nowhere/at/all\"\n\n@test\nfn t() {\n    assert(one() == 1)\n}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, errs := CheckDir(Config{StdRoot: std, Test: true}, dir)
	want := map[string]int{"no/such/one": 0, "nowhere/at/all": 0}
	for _, e := range errs {
		switch {
		case strings.Contains(e.Msg, `"no/such/one"`):
			if filepath.Base(e.File) != "q.dx" || e.Pos.Line != 3 || e.Pos.Col != 1 {
				t.Errorf("no/such/one reported at %s:%d:%d, want q.dx:3:1", filepath.Base(e.File), e.Pos.Line, e.Pos.Col)
			}
			want["no/such/one"]++
		case strings.Contains(e.Msg, `"nowhere/at/all"`):
			if filepath.Base(e.File) != "p_test.dx" || e.Pos.Line != 2 || e.Pos.Col != 1 {
				t.Errorf("nowhere/at/all reported at %s:%d:%d, want p_test.dx:2:1", filepath.Base(e.File), e.Pos.Line, e.Pos.Col)
			}
			want["nowhere/at/all"]++
		default:
			t.Errorf("unexpected error: %s:%d: %s", filepath.Base(e.File), e.Pos.Line, e.Msg)
		}
	}
	for path, n := range want {
		if n != 1 {
			t.Errorf("%s reported %d times, want once (errors: %v)", path, n, errs)
		}
	}
}
