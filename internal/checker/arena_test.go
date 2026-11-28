package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestArenas checks what keeps an arena's values inside its scope
// (docs/arenas.md): a field of an @arena struct that owns storage, a
// borrow kept in a plain struct, a package-level value, a channel or a
// generic type, a return with no arena given, a value of one arena in
// another's, an @arena literal outside make, a capture by a closure
// that outlives the scope, a reset while a borrow lives, and borrow T of
// what no arena makes.
func TestArenas(t *testing.T) {
	dir := t.TempDir()
	src := `import "arena"

@arena struct Node {
    value: int
    next: Option[borrow Node]
}
@arena struct Holder {
    name: string
}
struct Keeper {
    n: borrow Node
}
fn global(n: borrow Node) -> int { return n.value }
fn escape() -> borrow Node {
    let a = arena.new()
    return a.make(Node{ value: 1, next: None })
}
fn send(c: chan borrow Node) { }
fn keep(l: List[borrow Node]) { }
fn mixed(a: arena.Arena, b: arena.Arena) {
    let x = b.make(Node{ value: 1, next: None })
    discard a.make(Node{ value: 2, next: Some(x) })
}
fn main() {
    let mut a = arena.new()
    let n = a.make(Node{ value: 1, next: None })
    let same = a.make(Node{ value: 2, next: Some(n) })
    discard global(same)
    discard Node{ value: 1, next: None }
    spawn fn() { print(f"{n.value}") }
    a.reset()
    print(f"{n.value}")
    let wrong: borrow int = 3
}
`
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs := Check(Config{StdRoot: stdRoot}, path, []byte(src))
	want := map[int]string{
		8:  "field name of the @arena struct Holder is string; an @arena struct holds plain values",
		11: "field n is borrow Node, a borrow of what an arena made; only an @arena struct",
		14: "escape returns a borrow but has no borrowed parameter to borrow from",
		18: "borrow Node holds a borrow of what an arena made and cannot be kept in a channel",
		19: "borrow Node holds a borrow of what an arena made and cannot be kept in a generic type",
		22: "this Node holds a borrow of b, and make puts it in another arena",
		29: "Node is an @arena struct, which an arena makes",
		30: "closure captures n, a borrow of what an arena made, but the closure outlives this scope",
		31: "cannot call reset on a while",
		33: "borrow int names what an arena made, and int is not an @arena struct",
	}
	found := map[int]bool{}
	for _, e := range errs {
		if w, ok := want[e.Pos.Line]; !ok || !strings.Contains(e.Msg, w) {
			t.Errorf("unexpected %v", e)
		}
		found[e.Pos.Line] = true
	}
	for line, w := range want {
		if !found[line] {
			t.Errorf("line %d: no error %q", line, w)
		}
	}
}
