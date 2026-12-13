package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFixBareVariant checks deox fix on a bare variant nothing gives an
// enum to (#1539): the issue's if, both branches bare, and a let of a
// bare variant are qualified by the one enum that has them, and the
// program the fix writes runs.
func TestFixBareVariant(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `enum M {
    A(f64)
    B
}

fn show(m: M) -> string {
    match m {
        A(x) => return f"A {x}"
        B    => return "B"
    }
}

fn main() {
    let p = true
    let m = if p { A(1.0) } else { B }
    let n = B
    println(show(m))
    println(show(n))
}
`
	writeFiles(t, dir, map[string]string{"main.dx": src})
	if out, errs, code := cli(t, cache, dir, "", "fix", "main.dx"); code != 0 {
		t.Fatalf("deox fix: exit %d\n%s%s", code, out, errs)
	}
	got, err := os.ReadFile(filepath.Join(dir, "main.dx"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"let m = if p { M.A(1.0) } else { M.B }",
		"let n = M.B",
		"A(x) => return",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("deox fix wrote no %q:\n%s", want, got)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "A 1\nB\n" {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
}
