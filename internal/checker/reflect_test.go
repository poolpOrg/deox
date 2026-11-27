package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFieldsLoops checks `for f in fields[T]` and the fields[B] bound
// (docs/reflection.md, step 1): what a handle offers, where it may be
// used, a bound checked at the declaration, a struct checked against it
// field by field, and the fields another package sees.
func TestFieldsLoops(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"deox.mod": "module example.com/m\n",
		"shape/shape.dx": `pub struct Shape {
    pub name: string
    sides: int
}

pub fn count[T: fields[formattable]]() -> size {
    mut n: size = 0
    for f in fields[T] { n += 1 }
    return n
}

pub fn own_count() -> size { return count[Shape]() }

pub fn square() -> Shape { return Shape{ name: "square", sides: 4 } }
`,
		"cmd/main.dx": `import "example.com/m/shape"

fn names[T: fields[formattable]](v: T) -> List[string] {
    mut out = List[string]()
    for f in fields[T] { out.push(f"{f.name}={f.get(v)}") }
    return out
}
fn loose[T](v: T) -> List[string] { return names(v) }
fn handle[T: fields[formattable]](v: T) {
    for f in fields[T] {
        let k = f
        let g = fn() -> size { return f.index }
        discard f.colour
        discard f.get(3)
    }
}
fn concrete() { for f in fields[shape.Shape] { } }
fn unbounded[T](v: T) { for f in fields[T] { } }
struct Inner { x: int }
struct Outer { inner: Inner }
fn main() {
    discard names(Outer{ inner: Inner{ x: 1 } })
    discard names(3)
    discard names(shape.square())
    discard shape.count[shape.Shape]()
}
`,
	}
	for name, text := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, errs := CheckDir(Config{StdRoot: stdRoot}, filepath.Join(root, "cmd"))
	want := map[int]string{
		8:  "T may be any type here, and this needs each of its fields to be formattable; bound it: [T: fields[formattable]]",
		11: "f is a field handle, not a value",
		12: "f names a different field in each round, and a closure is made once",
		13: "a field handle has name, index and get(v), not colour",
		14: "f is a field of T, and this is",
		17: "walks the fields of a type parameter, and shape.Shape is not one",
		18: "T has no fields[...] bound",
		22: "Outer does not satisfy fields[formattable], which T asks of it: its field inner is Inner",
		23: "int is not a struct",
	}
	for _, e := range errs {
		if w, ok := want[e.Pos.Line]; !ok || !strings.Contains(e.Msg, w) {
			t.Errorf("unexpected %v", e)
		}
		delete(want, e.Pos.Line)
	}
	for line, w := range want {
		t.Errorf("line %d: no error %q", line, w)
	}
}
