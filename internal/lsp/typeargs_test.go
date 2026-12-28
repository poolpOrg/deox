package lsp

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestTypeArgNames: a name in a type argument the parser left as an
// expression for the checker to read as a type, *T or a tuple holding
// shared N (#2151), hovers as the type and is renamed with it.
func TestTypeArgNames(t *testing.T) {
	const src = `import "ffi"

struct Node { v: int }

fn none[T]() -> Option[T] => None

fn main() {
    let a = none[*Node]()
    let b = none[(int, shared Node)]()
    let c = none[*ffi.c_char]()
    println(f"{a.is_none()} {b.is_none()} {c.is_none()}")
}
`
	dir := write(t, map[string]string{"main.dx": src})
	path := filepath.Join(dir, "main.dx")
	c := start(t, stdRoot(t))
	c.initialize()
	c.open(path, src)
	if ds := c.diagnostics(path); len(ds) != 0 {
		t.Fatalf("the program does not check: %+v", ds)
	}
	for _, tc := range []struct {
		marker string
		n      int
		want   string
	}{
		{"Node]", 0, "struct Node"},
		{"Node)]", 0, "struct Node"},
		{"c_char]", 0, "c_char"},
		{"ffi.c_char", 0, `import "ffi"`},
	} {
		var h *Hover
		c.must("textDocument/hover", where(path, at(t, src, tc.marker, tc.n, 0)), &h)
		if h == nil {
			t.Errorf("no hover at %q", tc.marker)
			continue
		}
		if !strings.Contains(h.Contents.Value, tc.want) {
			t.Errorf("hover at %q: %q does not contain %q", tc.marker, h.Contents.Value, tc.want)
		}
	}
	p := where(path, at(t, src, "Node {", 0, 0))
	p["newName"] = "Leaf"
	var we WorkspaceEdit
	c.must("textDocument/rename", p, &we)
	if got := len(we.Changes[uriOf(path)]); got != 3 {
		t.Errorf("rename of Node: %d edits, want 3: %+v", got, we.Changes)
	}
}
