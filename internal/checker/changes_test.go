package checker

import (
	"fmt"
	"strings"
	"testing"
)

// TestChangesManyPushes records every change of one variable changed a
// few thousand times in a function, as a generated table is built, once
// each though the body is checked twice (its bounds are learned first),
// and says nothing of a copy whose source let go of the buffer before
// the copy's change (#1665). Info.Changes is a set per variable: a scan
// of the earlier changes per record would make this quadratic in every
// compile.
func TestChangesManyPushes(t *testing.T) {
	const n = 5000
	var b strings.Builder
	b.WriteString("fn many[T](x: T) -> int {\n")
	b.WriteString("    let mut a = [0]\n")
	b.WriteString("    let mut c = a\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "    a.push(%d)\n", i)
	}
	b.WriteString("    c.push(1)\n")
	b.WriteString("    if x == x { return a.len() as int + c.len() as int }\n")
	b.WriteString("    return 0\n")
	b.WriteString("}\n\n")
	b.WriteString("fn main() { println(f\"{many(1)}\") }\n")
	info, errs := checkSource(t, b.String())
	if len(errs) > 0 {
		t.Fatalf("errors: %v", errs)
	}
	got := -1
	for v, set := range info.Changes {
		if v.Name() == "a" {
			got = len(set)
		}
	}
	if got != n {
		t.Fatalf("a's changes: %d recorded, want %d", got, n)
	}
	copied := false
	for _, p := range info.Packages {
		if !p.IsMain {
			continue
		}
		for _, d := range info.Decls[p] {
			for _, note := range info.NotesIn(d.Decl) {
				if strings.HasPrefix(note.Hint, "copies c") {
					t.Errorf("a note on c's change, though a copied its buffer away first: %s", note.Text)
				}
				if strings.Contains(note.Text, "is copied to bind to c") {
					copied = true
				}
			}
		}
	}
	if !copied {
		t.Errorf("no note on the copy let mut c = a: the function's notes were not read")
	}
}
