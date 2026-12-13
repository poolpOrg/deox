package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFixForComma checks deox fix on for i, x in xs, Go's spelling
// (#1540): a list and an array take enumerate, which walks them in
// place, a Map its own
// pairs, an iterator enumerate as it is, a loop whose index is _ one
// name, and the program the fix writes runs.
func TestFixForComma(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `fn main() {
    let xs = [10, 20]
    for i, x in xs => println(f"{i} {x}")
    let mut m = Map[string, int].with_capacity(1)
    m.insert("a", 1)
    for k, v in m {
        println(f"{k} {v}")
    }
    for i, x in xs.into_iter() => println(f"{i}:{x}")
    for _, x in xs => println(f"={x}")
    for _, r in 0..2 => println(f"r{r}")
    let a = [2]int{ 5, 6 }
    for i, x in a => println(f"a{i}{x}")
    println(f"{xs.len()} left")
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
		"for (i, x) in enumerate(xs) => println(f\"{i} {x}\")",
		"for (k, v) in m {",
		"for (i, x) in enumerate(xs.into_iter()) => println(f\"{i}:{x}\")",
		"for x in xs => println(f\"={x}\")",
		"for r in 0..2 => println(f\"r{r}\")",
		"for (i, x) in enumerate(a) => println(f\"a{i}{x}\")",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("deox fix wrote no %q:\n%s", want, got)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "0 10\n1 20\na 1\n0:10\n1:20\n=10\n=20\nr0\nr1\na05\na16\n2 left\n" {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
}
