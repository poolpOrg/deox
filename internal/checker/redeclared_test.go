package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The files share line numbers: diagnostics must retain each file's name.
func TestRedeclaredGenericStructFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, src := range map[string]string{
		"a.dx": "struct Node[K] { k: K }\nfn make(k: int) -> Node[int] => Node{ k: k }\nfn main() {}\n",
		"b.dx": "struct Node { n: int }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, errs := CheckDir(Config{StdRoot: stdRoot}, dir)
	if len(errs) != 2 {
		t.Fatalf("got %v, want the two declaration errors", errs)
	}
	for i, name := range []string{"a.dx", "b.dx"} {
		if filepath.Base(errs[i].File) != name || errs[i].Pos.Line != 1 || !strings.Contains(errs[i].Msg, "declared") {
			t.Errorf("declaration %s: %v", name, errs[i])
		}
	}
}
