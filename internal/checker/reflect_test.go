package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/types"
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
fn one() -> int { return 1 }
struct Inner { f: fn() -> int }
struct Outer { inner: Inner }
fn main() {
    discard names(Outer{ inner: Inner{ f: one } })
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
		13: "a field handle has name, index, type, get(v) and tag(key), not colour",
		14: "f is a field of T, and this is",
		17: "walks the fields of a type parameter, and shape.Shape is not one",
		18: "T has no fields[...] bound",
		23: "Outer does not satisfy fields[formattable], which T asks of it: its field inner is Inner",
		24: "int is not a struct",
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

// TestTags checks @tag and f.tag (docs/reflection.md, step 3): a tag
// is two string literals, given once per key, on a field and nothing
// else, and f.tag takes its key as a literal.
func TestTags(t *testing.T) {
	dir := t.TempDir()
	src := `struct User {
    @tag("json", "id") @tag("sql", "user_id")
    id: int
    @tag("json", "a") @tag("json", "b")
    twice: int
    @tag("json")
    one: int
    @tag("", "x")
    nokey: int
    @inline
    inlined: int
    @tag("json", 3)
    number: int
}
@tag("json", "user")
struct Tagged { }
@tag("json", "f") fn tagged() { }
enum E { A }
fn read[T: fields[formattable]](v: T, key: string) {
    for f in fields[T] {
        let a: Option[string] = f.tag("json")
        discard f.tag(key)
        discard f.tag
        discard f.tag("a", "b")
        let g = fn() -> bool { return f.tag("json") == None }
    }
}
fn main() { read(User{ id: 1, twice: 2, one: 3, nokey: 4, inlined: 5, number: 6 }, "json") }
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs := Check(Config{StdRoot: stdRoot}, filepath.Join(dir, "main.dx"), []byte(src))
	want := map[int]string{
		4:  `field twice has a "json" tag already; keep one`,
		6:  `@tag takes a key and a value, two string literals: @tag("json", "one")`,
		8:  "a tag's key names the library that reads it, and is not empty",
		10: "@inline belongs before a function, not before a field",
		12: `@tag takes a key and a value, two string literals: @tag("json", "number")`,
		15: "@tag belongs before a field or a variant, not before a struct",
		17: "@tag belongs before a field or a variant, not before a function",
		22: `f.tag takes the key of the tag, a string literal: f.tag("json")`,
		23: "f.tag is called",
		24: "f.tag takes the key of the tag, a string literal",
		25: "f names a different field in each round, and a closure is made once",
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

// TestVariantTags checks @tag before an enum variant (#442): the same
// two string literals as on a field, given once per key, @deprecated
// beside them, and no other attribute. The tags are kept on the
// variant, through instantiation.
func TestVariantTags(t *testing.T) {
	dir := t.TempDir()
	src := `enum Body[T] {
    @tag("proto", "4") Text(string)
    @tag("proto", "5")
    @deprecated
    Blob(T)
    @tag("proto", "6") @tag("proto", "7") Twice
    @tag("proto") One
    @inline Inlined
    @be Big
    Empty
}
fn main() { discard Body[bytes].Empty }
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	info, errs := Check(Config{StdRoot: stdRoot}, filepath.Join(dir, "main.dx"), []byte(src))
	want := map[int]string{
		6: `variant Twice has a "proto" tag already; keep one`,
		7: `@tag takes a key and a value, two string literals: @tag("json", "One")`,
		8: "@inline belongs before a function, not before a variant",
		9: "@be belongs before a field, not before a variant",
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
	if info == nil {
		return
	}
	var en *types.Enum
	var tp *types.TypeParam
	for _, p := range info.Packages {
		if tn, ok := p.Scope.LookupLocal("Body").(*types.TypeName); ok {
			n := tn.Type.(*types.Named)
			en, _ = n.Underlying().(*types.Enum)
			tp = n.TypeParams[0]
		}
	}
	if en == nil {
		t.Fatal("no enum Body")
	}
	for name, num := range map[string]string{"Text": "4", "Blob": "5", "Twice": "6"} {
		if got, ok := en.Lookup(name).Tag("proto"); !ok || got != num {
			t.Errorf("%s: tag proto is %q, %v; want %q", name, got, ok, num)
		}
	}
	if _, ok := en.Lookup("Empty").Tag("proto"); ok {
		t.Error("Empty has a proto tag")
	}
	inst := types.Subst(en, map[*types.TypeParam]types.Type{tp: types.Typ[types.Int]}).(*types.Enum)
	if got, _ := inst.Lookup("Blob").Tag("proto"); got != "5" {
		t.Errorf("instantiated Blob: tag proto is %q; want 5", got)
	}
}

// TestVariantTagReads checks v.tag(KEY) (#442 step 2): an
// Option[string], its key a string literal, called, and not from a
// closure.
func TestVariantTagReads(t *testing.T) {
	dir := t.TempDir()
	src := `enum Body { @tag("proto", "4") Text(string), Empty }
fn read[T: variants[string]](key: string) {
    for v in variants[T] {
        let a: Option[string] = v.tag("proto")
        discard v.tag(key)
        discard v.tag
        discard v.tag("a", "b")
        let g = fn() -> bool { return v.tag("proto") == None }
        let n: string = v.tag("proto") or v.name
    }
}
fn main() { read[Body]("proto") }
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs := Check(Config{StdRoot: stdRoot}, filepath.Join(dir, "main.dx"), []byte(src))
	want := map[int]string{
		5: `v.tag takes the key of the tag, a string literal: v.tag("proto")`,
		6: "v.tag is called",
		7: "v.tag takes the key of the tag, a string literal",
		8: "v names a different variant in each round, and a closure is made once",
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

// TestStatics checks functions an interface asks a type to declare on
// itself, fn Self.name(...), and the literal a loop fills
// (docs/reflection.md, step 4): what a type declares against what the
// interface asks, a call on a type parameter its bounds allow, no value
// of such an interface, and a literal whose every field gets one value
// in every round.
func TestStatics(t *testing.T) {
	dir := t.TempDir()
	src := `interface Make {
    fn Self.make(n: int) -> Self
}
interface Bad {
    fn Self.make(mut, n: int) -> Self
    fn other() -> Self
}
struct Box { n: int }
fn Box.make(n: int) -> Box { return Box{ n: n } }
struct Wrong { n: int }
fn Wrong.make(n: string) -> Wrong { return Wrong{ n: 0 } }
struct Nothing { n: int }
struct Point { x: int, y: int }
fn build[T: Make](n: int) -> T { return T.make(n) }
fn loose[T](n: int) -> T { return T.make(n) }
fn zero[T: fields[int | string]]() -> T {
    return T{
        for f in fields[T] {
            f: match type f.type {
                int    => 0
                string => ""
            }
        }
    }
}
fn known() -> Point { return Point{ for f in fields[Point] { f: 0 } } }
fn unbounded[T]() -> T { return T{ for f in fields[T] { f: 0 } } }
fn other[T: fields[int], U: fields[int]]() -> T { return T{ for f in fields[U] { f: 0 } } }
fn none[T: fields[int]]() -> T { return T{ for f in fields[T] { let k = 1 } } }
fn twice[T: fields[int]]() -> T {
    return T{
        for f in fields[T] {
            f: 1
            f: 2
        }
    }
}
fn nested[T: fields[int]](c: bool) -> T {
    return T{
        for f in fields[T] {
            if c { f: 1 }
            f: 2
        }
    }
}
fn skips[T: fields[int]](c: bool) -> T {
    return T{
        for f in fields[T] {
            if c { continue }
            f: 2
        }
    }
}
fn wrongtype[T: fields[int]]() -> T { return T{ for f in fields[T] { f: "x" } } }
fn closure[T: fields[int]]() -> T {
    return T{
        for f in fields[T] {
            let g = fn() { f: 1 }
            f: 2
        }
    }
}
fn main() {
    discard build[Box](1)
    discard build[Wrong](1)
    discard build[Nothing](1)
    let m: Make = Box{ n: 1 }
    discard zero[Point]()
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs := Check(Config{StdRoot: stdRoot}, filepath.Join(dir, "main.dx"), []byte(src))
	want := map[int]string{
		5:  "fn Self.make is declared on the type and takes no receiver; remove mut",
		6:  "undefined type Self",
		15: "T.make calls a function T declares on itself, and none of T's bounds asks for one",
		26: "a literal a loop fills is of a type parameter whose bound is fields[...], and Point is not a type parameter",
		27: "T has no fields[...] bound",
		28: "the literal is a T, and the loop walks the fields of U; walk fields[T]",
		29: "the body gives f no value, and every field of the literal needs one",
		34: "f is given its value twice in a round",
		41: "f: value is a statement of the loop's body itself",
		49: "continue would leave one without",
		54: "cannot use a value of type string as int in the field f is about",
		58: "f: value is in a closure",
		65: "Wrong does not satisfy Make: its function Wrong.make has the wrong type: fn(string) -> Wrong, the interface wants fn(int) -> Wrong",
		66: "Nothing does not satisfy Make: it has no function make; declare fn Nothing.make",
		67: "Make asks for fn Self.make, which is called on a type, so it bounds a type parameter",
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

// TestBuildsAcrossPackages checks that a literal a loop fills in one
// package builds only the structs whose every field that package can
// name, and that a type parameter passed on to it is held to the same,
// whichever of the two functions is checked first.
func TestBuildsAcrossPackages(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"deox.mod": "module example.com/m\n",
		"dec/dec.dx": `pub fn zero[T: fields[int]]() -> T { return T{ for f in fields[T] { f: 0 } } }
`,
		"cmd/main.dx": `import "example.com/m/dec"

struct Hidden { a: int }
pub struct Open { pub a: int, pub b: int }
pub struct Half { pub a: int, b: int }
fn main() {
    discard dec.zero[Open]()
    discard dec.zero[Hidden]()
    discard wrap[Half]()
    discard zero_here[Hidden]()
}
fn wrap[T: fields[int]]() -> T { return dec.zero[T]() }
fn zero_here[T: fields[int]]() -> T { return T{ for f in fields[T] { f: 0 } } }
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
		8: "zero builds a Hidden field by field, and its field a is not pub, so package dec cannot give it a value",
		9: "zero builds a Half field by field, and its field b is not pub, so package dec cannot give it a value",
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

// TestVariants checks variants[B] and the loops over an enum's variants
// and their payloads (docs/reflection.md, step 6): what a variant handle
// offers, a payload read from a T, the literal that makes a variant,
// and an enum checked against the bound variant by variant.
func TestVariants(t *testing.T) {
	dir := t.TempDir()
	src := `enum Shape {
    Circle(r: int)
    Label(string)
    Empty
}
enum Wide { Flag(bool) }
struct Point { x: int }
fn names[T: variants[int | string]](x: T) -> string {
    for v in variants[T] {
        if v.is(x) { return v.name }
    }
    return ""
}
fn misuse[T: variants[int]](x: T, y: int) {
    for v in variants[T] {
        let k = v
        discard v.colour
        discard v.is
        discard v.is(y)
        for p in fields[v] { discard p.get(y) }
        let g = fn() -> size { return v.index }
    }
}
fn structs[T: fields[int]](x: T) { for v in variants[T] { } }
fn enums[T: variants[int]](x: T) { for f in fields[T] { } }
fn literal[T: variants[int]]() -> T { return T{ for f in fields[T] { f: 0 } } }
fn other[T: variants[int]]() -> Option[T] {
    for v in variants[T] {
        for w in variants[T] {
            return Some(v{ for p in fields[w] { p: 0 } })
        }
    }
    return None
}
fn concrete() { for v in variants[Shape] { } }
fn loose[T](x: T) -> string { return names(x) }
fn main() {
    discard names(Shape.Empty)
    discard names(Wide.Flag(true))
    discard names(Point{ x: 1 })
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs := Check(Config{StdRoot: stdRoot}, filepath.Join(dir, "main.dx"), []byte(src))
	want := map[int]string{
		16: "v is a variant handle, not a value",
		17: "a variant handle has name, index, is(x) and tag(key), not colour",
		18: "v.is is called",
		19: "v is a variant of T, and this is int",
		20: "p is a field of a T that is v, and this is int",
		21: "v names a different variant in each round, and a closure is made once",
		24: "T has no variants[...] bound",
		25: "T is an enum, bounded by variants[int]: walk its variants",
		26: "a literal of it is one of its variants: v{ for p in fields[v] { ... } }",
		30: "the literal makes the variant v, and the loop walks another; walk fields[v]",
		35: "walks the variants of a type parameter, and Shape is not one",
		36: "T may be any type here, and this needs each of its variants' fields to meet variants[int | string]",
		39: "Wide does not satisfy variants[int | string], which T asks of it: variant Flag holds _0, a bool, and it is none of them",
		40: "Point is not an enum, and variants[int | string] asks T to be one",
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

// TestPatterns checks the alternatives and the arms that name an
// element, List[E: Show] (docs/reflection.md, step 7): an arm whose
// pattern is narrower or wider than the bound's, an arm of a type that
// does not cover a pattern, an arm outside the bound, E: ... where no
// pattern may be, and a struct whose field meets none of the patterns.
func TestPatterns(t *testing.T) {
	dir := t.TempDir()
	src := `interface Show { fn show() -> string }
struct Tag { name: string }
fn (t: Tag) show() -> string { return t.name.copy() }
struct Point { x: int }
fn shows[T: fields[List[E: Show + copyable] | Option[E: Show]]](v: T) -> int {
    let mut n = 0
    for f in fields[T] {
        n += match type f.type {
            List[E: Show] => f.get(v).len() as int
            Option[E: Show] => 1
        }
    }
    return n
}
fn uncovered[T: fields[List[E: Show]]](v: T) {
    for f in fields[T] { match type f.type { List[Tag] => { } } }
}
fn outside[T: fields[int]](v: T) {
    for f in fields[T] {
        match type f.type {
            List[E: Show] => { }
            _ => { }
        }
    }
}
fn nowhere(xs: List[E: Show]) { }
fn notgeneric[T: fields[Point[E: Show]]](v: T) { }
struct Good { tags: List[Tag], best: Option[Tag] }
struct Bad { ints: List[int] }
fn main() {
    discard shows(Good{ tags: List[Tag](), best: None })
    discard shows(Bad{ ints: List[int]() })
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs := Check(Config{StdRoot: stdRoot}, filepath.Join(dir, "main.dx"), []byte(src))
	want := map[int]string{
		16: "fields[List[E: Show]] allows a field to be List[E: Show], which no arm matches",
		21: "List[E: Show] is not a type fields[int] allows: no field reaches this arm",
		26: "E: ... names the element of a type in an alternative of a fields[...] bound or in an arm of a match type",
		27: "Point takes 0 type argument(s), 1 given",
		32: "Bad does not satisfy fields[List[E: Show + copyable] | Option[E: Show]], which T asks of it: its field ints is List[int], and it is none of them",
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
