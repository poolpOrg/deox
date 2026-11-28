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
    let mut n: size = 0
    for f in fields[T] { n += 1 }
    return n
}

pub fn own_count() -> size { return count[Shape]() }

pub fn square() -> Shape { return Shape{ name: "square", sides: 4 } }
`,
		"cmd/main.dx": `import "example.com/m/shape"

fn names[T: fields[formattable]](v: T) -> List[string] {
    let mut out = List[string]()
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
		8:  "T may be any type here, and this needs each of its fields to meet fields[formattable]; bound it: [T: fields[formattable]]",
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

// TestMatchType checks union bounds and `match type f.type`
// (docs/reflection.md, step 2): an arm outside the bound, an arm after
// _, a guard, a bound no arm covers, a subject that is no handle, and a
// bound passed on that is narrower, which is fine, or wider, which is not.
func TestMatchType(t *testing.T) {
	dir := t.TempDir()
	src := `interface Encode { fn encode() -> string }

fn enc[T: fields[int | string | Encode]](v: T) -> string {
    let mut out = ""
    for f in fields[T] {
        out = out + match type f.type {
            int    => f"{f.get(v)}"
            string => f.get(v).copy()
            Encode => f.get(v).encode()
        }
    }
    return out
}
fn missing[T: fields[int | string]](v: T) {
    for f in fields[T] { match type f.type { int => { } } }
}
fn outside[T: fields[int | string]](v: T) {
    for f in fields[T] {
        match type f.type {
            bool => { }
            _    => { }
            int  => { }
        }
    }
}
fn guarded[T: fields[int]](v: T) {
    for f in fields[T] { match type f.type { int if true => { } } }
}
fn notahandle[T: fields[int]](v: T, f: int) { match type f.type { int => { } } }
fn narrower[T: fields[int]](v: T) -> string { return enc(v) }
fn wider[T: fields[int | bool]](v: T) -> string { return enc(v) }
fn joined[T: fields[int + Encode]](v: T) { }
struct Ok { a: int, b: string }
struct Bad { a: int, b: bool }
fn main() {
    discard enc(Ok{ a: 1, b: "x" })
    discard enc(Bad{ a: 1, b: true })
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs := Check(Config{StdRoot: stdRoot}, filepath.Join(dir, "main.dx"), []byte(src))
	want := map[int]string{
		15: "fields[int | string] allows a field to be string, which no arm matches; add an arm for it, or _",
		20: "bool is not a type fields[int | string] allows",
		22: "this arm is after _ and is never chosen",
		27: "an arm of a match type has no guard",
		29: "match type takes the handle of a fields loop",
		31: "T's bound fields[int | bool] lets a field be bool, which fields[int | string | Encode] does not",
		32: "int is a type, and + joins what a field satisfies",
		37: "Bad does not satisfy fields[int | string | Encode], which T asks of it: its field b is bool, and it is none of them",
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
