package lsp

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHeaderEditedOnDisk: a header that a C header the program imports
// includes is edited on disk, by a checkout or a generator, never opened
// in the editor: no didChange or didSave reaches the server. The next
// hover of a field whose length it defines, struct s's char a[Y], has
// the new length, with no restart (#2426). Before, the server kept the
// snapshot until a buffer changed, and the binding by the imported
// header's own size and time, and the hover said the old length until
// the server started again.
func TestHeaderEditedOnDisk(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	main := "import \"x.h\"\n\nfn n(p: x.s) -> int => p.a.len()\n\nfn main() {\n    println(f\"{x.V}\")\n}\n"
	dir := write(t, map[string]string{
		"x.h":     "#include \"y.h\"\n#define V Y\nstruct s { char a[Y]; };\n",
		"y.h":     "#define Y 7741\n",
		"main.dx": main,
	})
	mainPath := filepath.Join(dir, "main.dx")
	// Past the slack within which a header's change keeps its binding
	// out of the checker's map (target.ChangedSince): the binding the
	// first hover takes is kept, as in a session.
	time.Sleep(2100 * time.Millisecond)
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(mainPath, main)
	hover := func() string {
		t.Helper()
		var h *Hover
		c.must("textDocument/hover", where(mainPath, at(t, main, "a.len", 0, 0)), &h)
		if h == nil {
			t.Fatalf("no hover on p.a")
		}
		return h.Contents.Value
	}
	if got := hover(); !strings.Contains(got, "7741") {
		t.Fatalf("the first hover on p.a, a char[Y]: %q, want 7741", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "y.h"), []byte("#define Y 7742\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := hover(); !strings.Contains(got, "7742") {
		t.Errorf("after y.h was edited on disk, the hover on p.a: %q, want 7742", got)
	}
}
