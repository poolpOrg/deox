package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFixPrivateTypeBound checks deox fix on private generic types that
// write a marker their fields ask already (#608 step 14): the fix
// removes it, keeping a marker the fields do not ask and an interface
// bound, and the program the fix writes runs.
func TestFixPrivateTypeBound(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := `interface Named {
    fn name() -> string
}

struct Tag {
    s: string
}

fn (t: Tag) name() -> string => t.s

fn (t: Tag) hash() -> u64 => 7

fn (t: Tag) equals(o: Tag) -> bool => t.s == o.s

struct Cache[K: hashable + equatable, V] {
    m: Map[K, V]
}

struct Kept[K: hashable + copyable, V] {
    m: Map[K, V]
}

struct ByName[K: Named + hashable + equatable] {
    s: Set[K]
}

fn main() {
    let c = Cache[int, string]{ m: [int, string]{} }
    let k = Kept[int, bool]{ m: [int, bool]{} }
    let b = ByName[Tag]{ s: [Tag]{} }
    println(f"{c.m.len()} {k.m.len()} {b.s.len()}")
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
		"struct Cache[K, V] {",
		"struct Kept[K: copyable, V] {",
		"struct ByName[K: Named] {",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("deox fix wrote no %q:\n%s", want, got)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "0 0 0\n" {
		t.Errorf("deox run after the fix: exit %d\n%s%s", code, out, errs)
	}
}
