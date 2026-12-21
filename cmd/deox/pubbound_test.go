package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFixPubBound checks deox fix on pub generic functions whose bodies
// or signatures need a marker their own type parameter lacks (#608 step
// 14): the fix writes it in the brackets, after a bare parameter or
// beside the bounds written, two for one parameter in one edit, the
// same edit of two errors once, and the program the fix writes runs.
func TestFixPubBound(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `pub fn is_sorted[T](xs: []T) -> bool {
    for i in 1..xs.len() {
        if xs[i - 1] > xs[i] { return false }
    }
    return true
}

pub fn same[T: formattable](a: T, b: T) -> bool => a == b

pub fn twice[T](x: T) -> (T, T) => (x, x)

pub fn count[K, V](m: Map[K, V], k: K) -> string => f"{k}: {m.len()}"

pub fn down[T](a: T, b: T, c: T) -> bool => a > b && b > c

fn main() {
    let mut m = [int, string]{}
    m[1] = "one"
    println(f"{is_sorted([3, 9, 4])} {same(1, 1)} {twice(2).1} {count(m, 1)} {down(3, 2, 1)}")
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
		"pub fn is_sorted[T: ordered](xs: []T)",
		"pub fn same[T: formattable + equatable](a: T, b: T)",
		"pub fn twice[T: copyable](x: T)",
		"pub fn count[K: hashable + equatable + formattable, V](m: Map[K, V], k: K)",
		// Two errors, each with the same edit: written once.
		"pub fn down[T: ordered](a: T, b: T, c: T)",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("deox fix wrote no %q:\n%s", want, got)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "false true 2 1: 1 true\n" {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
}
