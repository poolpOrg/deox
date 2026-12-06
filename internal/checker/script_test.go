package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestScriptAlone: a script's statements are its main only when it is
// built on its own; in a directory checked as a package with other
// files, they are refused with what to do instead.
func TestScriptAlone(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.dx", "#!/usr/bin/env deox\nprintln(twice(2))\n")
	write("b.dx", "fn twice(n: int) -> int {\n    return n * 2\n}\n")
	if _, errs := Check(Config{StdRoot: stdRoot}, filepath.Join(dir, "a.dx"), []byte("#!/usr/bin/env deox\nprintln(f\"{2 * 2}\")\n")); len(errs) != 0 {
		t.Errorf("the script alone: %v", errs)
	}
	_, errs := CheckDir(Config{StdRoot: stdRoot}, dir)
	if len(errs) == 0 || !strings.Contains(errs[0].Msg, "a script is a package of its own") || errs[0].Pos.Line != 2 {
		t.Errorf("the script among other files: %v", errs)
	}
}
