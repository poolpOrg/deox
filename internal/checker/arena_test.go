package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestArenas checks what keeps an arena's values inside its scope
// (docs/arenas.md): a field of an @arena struct that is another borrow, a
// borrow kept in a plain struct, a package-level value, a channel or a
// generic type, a return with no arena given, a value of one arena in
// another's, an @arena literal outside make, a capture by a closure
// that outlives the scope, a reset while a borrow lives, and borrow T of
// what no arena makes.
func TestArenas(t *testing.T) {
	arenaErrors(t, `import "arena"
import "task"

@arena struct Node {
    value: int
    next: Option[borrow Node]
}
@arena struct Holder {
    slice: []u8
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
fn mixed(a: arena.Arena) {
    let b = arena.new(); let x = b.make(Node{ value: 1, next: None })
    discard a.make(Node{ value: 2, next: Some(x) })
}
fn main() {
    let mut a = arena.new()
    let n = a.make(Node{ value: 1, next: None })
    let same = a.make(Node{ value: 2, next: Some(n) })
    discard global(same)
    discard Node{ value: 1, next: None }
    let g = task.group()
    g.start(fn() { println(f"{n.value}") })
    a.reset()
    println(f"{n.value}")
    let wrong: borrow int = 3
}
`, map[int]string{
		9:  "field slice of the @arena struct Holder is []u8; an @arena struct holds what an arena made as borrow T",
		12: "field n is borrow Node, a borrow of what an arena made; only an @arena struct",
		15: "escape returns a borrow but has no borrowed parameter to borrow from",
		19: "borrow Node holds a borrow of what an arena made and cannot be kept in a channel",
		20: "borrow Node holds a borrow of what an arena made and cannot be kept in a generic type",
		23: "this Node holds a borrow of b, and make puts it in another arena",
		30: "Node is an @arena struct, which an arena makes",
		32: "closure captures n, a borrow of what an arena made, but the closure outlives this scope",
		33: "cannot call reset on a while",
		35: "borrow int names what an arena made, and int is not an @arena struct",
	})
}

// TestArenaOwnedFields checks what an @arena struct may own (step 2 of
// docs/arenas.md): a string, a list, a ref, which the arena drops when
// it is released, and not what has a destructor, a file or a type with
// fn drop, directly or inside what the field holds, nor an interface or
// a closure, which may hold one; and that what a node owns is lent, not
// moved out, by reading it.
func TestArenaOwnedFields(t *testing.T) {
	arenaErrors(t, `import "arena"
import "os"

struct Counter { n: int }
@arena struct Node {
    name: string
    tags: List[int]
    count: ref Counter
    names: Map[string, int]
    next: Option[borrow Node]
}
@arena struct WithDrop {
    r: Res
}
@arena struct Nested {
    rs: List[Res]
}
@arena struct WithFile {
    f: os.File
}
@arena struct WithError {
    e: Error
}
@arena struct WithClosure {
    f: fn() -> int
}
struct Res { fd: int }
fn (r: own Res) drop() { }
fn keep(s: own string) { }
fn main() {
    let a = arena.new()
    let n = a.make(Node{ name: "n", tags: [int][], count: ref Counter{ n: 1 }, names: [string, int]{}, next: None })
    let s = n.name
    keep(n.name)
    println(f"{s} {n.tags.len()} {n.count.n}")
}
`, map[int]string{
		13: "field r of the @arena struct WithDrop is Res, which has a destructor (fn drop); the arena would drop it when it is released",
		16: "field rs of the @arena struct Nested is List[Res], which holds Res, which has a destructor",
		19: "field f of the @arena struct WithFile is os.File, which closes what it holds when it is dropped",
		22: "field e of the @arena struct WithError is Error, which is an interface",
		25: "field f of the @arena struct WithClosure is fn() -> int, which is a closure",
		// 34, keep(n.name): a string is a value, and the call is given a
		// copy of the field (#608 step 9c).
	})
}

// TestArenaMutFields checks the mut fields of an @arena struct (step 3
// of docs/arenas.md): one assigned whole through a shared borrow, when
// it is a borrow or a plain value; and the refusals: an owned mut
// field, mut outside an @arena struct, a part of a mut field assigned,
// a mut field borrowed into by & or by a mut method, a borrow of
// another arena stored, and a field without mut assigned.
func TestArenaMutFields(t *testing.T) {
	arenaErrors(t, `import "arena"

struct Point { x: int, y: int }
fn (p: mut Point) shift() { p.x += 1 }
fn bump(x: mut int) { x += 1 }
@arena struct Node {
    mut name: string
    mut at: Point
    mut visits: int
    mut next: Option[borrow Node]
    label: int
}
struct Plain { mut x: int }
fn link(n: borrow Node, m: borrow Node) {
    n.next = Some(m) // one arena: link's callers are checked
}
fn self_link(n: borrow Node) {
    n.next = Some(n)
    n.visits += 1
    n.at = Point{ x: 1, y: 2 }
}
fn main() {
    let a = arena.new()
    let b = arena.new()
    let n = a.make(Node{ name: "n", at: Point{ x: 0, y: 0 }, visits: 0, next: None, label: 1 })
    let k = a.make(Node{ name: "k", at: Point{ x: 0, y: 0 }, visits: 0, next: None, label: 1 })
    let m = b.make(Node{ name: "m", at: Point{ x: 0, y: 0 }, visits: 0, next: None, label: 1 })
    n.next = Some(k)
    k.next = Some(n)
    n.at.x = 3
    bump(&n.visits)
    n.at.shift()
    n.next = Some(m)
    n.label = 2
    n.visits += 1
    n.next = None
}
`, map[int]string{
		7:  "field name of the @arena struct Node is mut and string, which owns what it holds",
		13: "field x is declared mut, which only a field of an @arena struct may be",
		30: "cannot assign to a part of at, a mut field of what an arena made",
		31: "cannot borrow into visits, a mut field of what an arena made",
		32: "cannot call shift on at, a mut field of what an arena made",
		33: "this stores a borrow of b in next",
		34: "cannot assign to label: a value an arena made is changed only in its mut fields",
	})
}

// arenaErrors checks src as a program and wants exactly the errors of
// want, by line, each containing its text.
func arenaErrors(t *testing.T, src string, want map[int]string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs := Check(Config{StdRoot: stdRoot}, path, []byte(src))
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

// TestArenaEnums checks @arena enums (docs/arenas.md, open questions):
// a variant is built only in make, of one arena, and a payload follows
// the rules of an @arena struct's field; a plain enum holds no borrow of
// what an arena made.
func TestArenaEnums(t *testing.T) {
	arenaErrors(t, `import "arena"

struct Res { fd: int }
fn (r: own Res) drop() { }
@arena enum Expr {
    Num(int)
    Add(borrow Expr, borrow Expr)
    Bad(Res)
    Nil
}
enum Plain {
    Holds(borrow Expr)
}
fn eval(e: borrow Expr) -> int {
    return match e {
        Num(n)    => n
        Add(l, r) => eval(l) + eval(r)
        _         => 0
    }
}
fn left(e: borrow Expr) -> borrow Expr {
    if let Add(l, _) = e { return l }
    return e
}
fn main() {
    let a = arena.new()
    let b = arena.new()
    let x = a.make(Num(1))
    let y = b.make(Num(2))
    let z = a.make(Nil)
    discard a.make(Add(x, z))
    discard a.make(Add(x, y))
    discard Expr.Num(3)
    println(f"{eval(left(x))}")
}
`, map[int]string{
		8:  "field 0 of the @arena enum Expr, variant Bad, is Res, which has a destructor",
		12: "a payload of variant Holds is borrow Expr, a borrow of what an arena made",
		32: "this Expr holds a borrow of b, and make puts it in another arena",
		33: "Expr is an @arena enum, which an arena makes: write the variant in a.make(Num(...))",
	})
}

// TestArenaOneArena checks that what a function is given of arenas is
// taken as one arena: it may link two of its parameters, return any of
// them, and each call must give it values of one arena; such a function
// is no function value. A result that views an arena made in the
// function, through or or an if, is refused.
func TestArenaOneArena(t *testing.T) {
	arenaErrors(t, `import "arena"

@arena struct Node {
    value: int
    mut next: Option[borrow Node]
}
fn link(n: borrow Node, m: borrow Node) {
    n.next = Some(m)
}
fn pair(a: arena.Arena, n: borrow Node) -> borrow Node {
    return a.make(Node{ value: n.value + 1, next: Some(n) })
}
fn either(n: borrow Node, m: borrow Node, c: bool) -> borrow Node {
    return if c { n } else { m }
}
fn next_or(n: borrow Node, m: borrow Node) -> borrow Node {
    return n.next or m
}
fn escape(n: borrow Node) -> borrow Node {
    let b = arena.new()
    return n.next or b.make(Node{ value: 0, next: None })
}
fn closure(a: arena.Arena) {
    let f = fn(x: borrow Node, y: borrow Node) { x.next = Some(y) }
}
fn main() {
    let a = arena.new()
    let b = arena.new()
    let x = a.make(Node{ value: 1, next: None })
    let y = a.make(Node{ value: 2, next: None })
    let z = b.make(Node{ value: 3, next: None })
    link(x, y)
    link(x, z)
    discard pair(a, y)
    discard pair(b, y)
    discard either(x, y, true)
    let f = link
}
`, map[int]string{
		21: "a borrowed result must derive from what escape was given of arenas, and this derives from b",
		24: "this stores a borrow of y in next",
		33: "link takes what one arena made, and this is of b where an argument before it is of a",
		35: "pair takes what one arena made, and this is of a where an argument before it is of b",
		37: "link takes what one arena made in two or more parameters",
	})
}
