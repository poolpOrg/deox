package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExplain checks deox explain (SPEC §10, #608 step 15): the copies
// of testdata/explain/copies.dx, one a line with its place, what is
// copied, its type and why, and none for a value that is lent or whose
// copy is its last use; a program that makes none; one that does not
// check; and the usage.
func TestExplain(t *testing.T) {
	cache := t.TempDir()
	want, err := os.ReadFile(filepath.Join("testdata", "explain", "copies.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, filepath.Join("testdata", "explain"), "", "explain", "copies.dx"); code != 0 || out != string(want) {
		t.Errorf("deox explain copies.dx: exit %d\n%s%s\nwant\n%s", code, out, errs, want)
	}
	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Lent to a call, and moved at its last use: nothing to list.
	write("none.dx", "fn size(xs: List[string]) -> int => xs.len()\n\nfn main() {\n    let xs = [f\"a{1}\"]\n    let n = size(xs)\n    let ys = xs\n    println(f\"{n} {ys.len()}\")\n}\n")
	if out, errs, code := cli(t, cache, dir, "", "explain", "none.dx"); code != 0 || out != "no copy is made that keeps its source\n" {
		t.Errorf("deox explain none.dx: exit %d\n%s%s", code, out, errs)
	}
	write("bad.dx", "fn main() {\n    println(nowhere)\n}\n")
	if out, errs, code := cli(t, cache, dir, "", "explain", "bad.dx"); code != 1 || out != "" || !strings.Contains(errs, "undefined: nowhere") {
		t.Errorf("deox explain bad.dx: exit %d\n%s%s", code, out, errs)
	}
	if _, errs, code := cli(t, cache, dir, "", "explain"); code != 2 || !strings.Contains(errs, "usage: deox explain PATH") {
		t.Errorf("deox explain: exit %d\n%s", code, errs)
	}
}
