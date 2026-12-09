package cgen

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestTypeIDStable pins a type id: the hash of the canonical key, the
// same in every build of the compiler, on every host and target. An id
// that changed would still agree within one program, but a program's
// tables are what as? compares, and a stable id keeps a build
// reproducible (SPEC §10).
func TestTypeIDStable(t *testing.T) {
	g := &Gen{tids: map[uint64]string{}}
	if got, want := g.tidC(g.typeID("main.Sq")), "0x"+tidHex("main.Sq"); got != want+"ull" {
		t.Fatalf("typeID(main.Sq) = %s, want %sull", got, want)
	}
	const pinned = "0x1bd5a0ca35ba8e21ull"
	if got := g.tidC(g.typeID("prelude.Option[int]")); got != pinned {
		t.Errorf("typeID(prelude.Option[int]) = %s, want %s: the hash or its domain changed", got, pinned)
	}
}

// tidHex is the FNV-1a 64 of the domain and key, its top bit cleared,
// written out here as the definition the generator must keep.
func tidHex(key string) string {
	h := uint64(14695981039346656037)
	for _, b := range []byte(tidDomain + key) {
		h ^= uint64(b)
		h *= 1099511628211
	}
	// The top bit is a forwarding table's, never a type's (forwardBit).
	return hex16(h &^ (1 << 63))
}

func hex16(v uint64) string {
	const digits = "0123456789abcdef"
	b := make([]byte, 16)
	for i := 15; i >= 0; i-- {
		b[i] = digits[v&15]
		v >>= 4
	}
	return string(b)
}

// TestTypeIDCollision checks that two different keys with one id are a
// compile error rather than two types as? cannot tell apart: the
// program's set is primed with another key at the id one key takes.
func TestTypeIDCollision(t *testing.T) {
	g := &Gen{tids: map[uint64]string{}}
	id := g.typeID("main.A")
	g.tids = map[uint64]string{id: "main.B"}
	g.typeID("main.A")
	if len(g.errs) != 1 || !strings.Contains(g.errs[0], "the types main.B and main.A have one type id") {
		t.Fatalf("errors = %q, want one collision", g.errs)
	}
}

// TestTypeIDAcrossUnits builds a program of two packages that each box
// the same type into the same interface, one C unit per package
// (GeneratePackages): each unit has a table of its own, and both carry
// the same type id, which is what as? compares across them.
func TestTypeIDAcrossUnits(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"deox.mod": "module example.com/tids\n",
		"main.dx": `import "example.com/tids/shapes"

fn main() {
    let a: shapes.Shape = shapes.Sq{ s: 2 }
    let b = shapes.make(3)
    println(f"{(a as? shapes.Sq or shapes.Sq{ s: 0 }).s} {(b as? shapes.Sq or shapes.Sq{ s: 0 }).s}")
}
`,
		"shapes/shapes.dx": `pub interface Shape {
    fn area() -> int
}

pub struct Sq {
    pub s: int
}

pub fn (q: Sq) area() -> int => q.s * q.s

pub fn make(s: int) -> Shape => Sq{ s: s }
`,
	}
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, dir)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	units, err := GeneratePackages(info, false)
	if err != nil {
		t.Fatal(err)
	}
	table := regexp.MustCompile(`static const struct \w+_vt (dxv_\w*Sq\w*) = \{ (0x[0-9a-f]{16}ull),`)
	ids := map[string]bool{}
	tables := 0
	for _, u := range units {
		for _, m := range table.FindAllStringSubmatch(u.C, -1) {
			tables++
			ids[m[2]] = true
		}
	}
	if tables < 2 || len(ids) != 1 {
		t.Fatalf("Sq's tables: %d, with ids %v; want one in each unit, all with one id", tables, ids)
	}
	want := "0x" + tidHex("example.com/tids/shapes.Sq") + "ull"
	if !ids[want] {
		t.Errorf("Sq's id is %v, want %s", ids, want)
	}
}

// TestDowncastBoxedInstance checks the backstop: a generic type whose
// method reads its T out of a box, boxed as a bare type parameter in
// another generic function's body, makes the method's instance through
// that function's instance and the table, with nothing the checker
// records. Generation refuses it as the checker refuses a call's:
// keys.Key has a @secret field and main is not its package.
func TestDowncastBoxedInstance(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"deox.mod": "module example.com/boxinst\n",
		"main.dx": `import "example.com/boxinst/keys"

interface Picker {
    fn pick(v: keys.Thing) -> int
}

struct W[T] {
    n: int
}

fn (w: W[T]) pick(v: keys.Thing) -> int {
    return match v as? T {
        Some(_) => 1
        None    => 0
    }
}

// The same in a closure inside the method: a closure carries the
// instance of the function it is written in.
struct C[T] {
    n: int
}

fn (c: C[T]) pick(v: keys.Thing) -> int {
    let f = fn(x: keys.Thing) -> int {
        return match x as? T {
            Some(_) => 1
            None    => 0
        }
    }
    return f(v)
}

fn boxed[T: Picker](t: T) -> Picker => t

fn main() {
    let p = boxed(W[keys.Key]{ n: 1 })
    let q = boxed(C[keys.Key]{ n: 1 })
    println(f"{p.pick(keys.key(3))} {q.pick(keys.key(4))}")
}
`,
		"keys/keys.dx": `pub interface Thing {
    fn id() -> int
}

pub struct Key {
    @secret
    k: [4]u64
    pub n: int
}

pub fn (k: Key) id() -> int => k.n

pub fn key(n: int) -> Thing => Key{ k: [1, 2, 3, 4], n: n }
`,
	}
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, dir)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	_, err := GeneratePackages(info, false)
	if err == nil || !strings.Contains(err.Error(), "as? keys.Key in pick, in its instance for keys.Key: keys.Key's field k is @secret") {
		t.Fatalf("generation: %v, want the @secret refusal", err)
	}
	if !strings.Contains(err.Error(), "as? keys.Key in pick, in its instance for keys.Key") || strings.Count(err.Error(), "keys.Key's field k is @secret") < 2 {
		t.Errorf("generation: %v, want the refusal for W's pick and for the closure in C's", err)
	}
	if _, _, err := GenerateLLVM(info); err == nil || strings.Count(err.Error(), "keys.Key's field k is @secret") < 2 {
		t.Fatalf("LLVM generation: %v, want the @secret refusal for both", err)
	}
}

// checkModule writes files under a fresh directory and checks it.
func checkModule(t *testing.T, files map[string]string) *checker.Info {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, dir)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	return info
}

var finderFiles = map[string]string{
	"deox.mod": "module example.com/finders\n",
	"main.dx": `import "example.com/finders/keys"
import "example.com/finders/shapes"

fn label(v: shapes.Shape) -> string {
    return match v as? shapes.Labeled {
        Some(l) => l.label()
        None    => "none"
    }
}

fn main() {
    let a: shapes.Shape = shapes.Sq{ s: 2 }
    println(f"{label(a)} {label(shapes.make(3))} {label(keys.make(4))} {keys.own_label(keys.make(5))}")
}
`,
	"shapes/shapes.dx": `pub interface Shape {
    fn area() -> int
}

pub interface Labeled {
    fn label() -> string
}

pub struct Sq {
    pub s: int
}

pub fn (q: Sq) area() -> int => q.s * q.s

pub fn (q: Sq) label() -> string => f"sq {q.s}"

pub fn make(s: int) -> Shape => Sq{ s: s }
`,
	"keys/keys.dx": `import "example.com/finders/shapes"

pub struct Key {
    @secret
    k: u64
    pub n: int
}

pub fn (k: Key) area() -> int => k.n

pub fn (k: Key) label() -> string => f"key {k.n}"

pub fn make(n: int) -> shapes.Shape => Key{ k: 7, n: n }

// keys reads its own Key, as as? Key may here.
pub fn own_label(v: shapes.Shape) -> string {
    return match v as? shapes.Labeled {
        Some(l) => l.label()
        None    => "none"
    }
}
`,
}

// TestFinderAcrossUnits: x as? J reads a finder, the slot after tid,
// from the interface's id and the asking package's to the type's table
// for it (finderFn). Sq's tables are made in main's unit and in
// shapes', and each unit makes Sq's finder with one case, Labeled's id.
// keys.Key has a @secret field: its finder's case answers keys alone,
// whose as? Key is allowed, and main, which is not its package, is
// answered None.
func TestFinderAcrossUnits(t *testing.T) {
	info := checkModule(t, finderFiles)
	units, err := GeneratePackages(info, false)
	if err != nil {
		t.Fatal(err)
	}
	labeled := "0x" + tidHex("example.com/finders/shapes.Labeled") + "ull"
	finder := regexp.MustCompile(`(?s)static const void \*(dxi_\w*Sq\w*)\(uint64_t j, uint64_t pkg\) \{\n\t\(void\)pkg;\n\tswitch \(j\) \{\n(.*?)\t\}`)
	finders := 0
	for _, u := range units {
		for _, m := range finder.FindAllStringSubmatch(u.C, -1) {
			finders++
			if strings.Count(m[2], "case ") != 1 || !strings.Contains(m[2], "case "+labeled+":") {
				t.Errorf("%s: Sq's finder %s has the cases\n%s\nwant one, Labeled's id %s", u.Pkg.Path, m[1], m[2], labeled)
			}
		}
		for _, m := range regexp.MustCompile(`(?s)static const void \*dxi_\w*Key\w*\(uint64_t j, uint64_t pkg\) \{(.*?)\n\}`).FindAllStringSubmatch(u.C, -1) {
			if !strings.Contains(m[1], "pkg == 0x"+tidHex("#package(example.com/finders/keys)")+"ull ?") {
				t.Errorf("%s: keys.Key's finder answers more than keys:%s", u.Pkg.Path, m[1])
			}
		}
	}
	if finders < 2 {
		t.Errorf("Sq's finders: %d, want one in each unit that makes its tables", finders)
	}
}

// TestNoFinderWithoutIfaceDowncast: a program with no x as? J has
// tables as before, with no finder slot (hasFinders), byte for byte.
func TestNoFinderWithoutIfaceDowncast(t *testing.T) {
	files := map[string]string{}
	for k, v := range finderFiles {
		files[k] = v
	}
	files["main.dx"] = strings.Replace(files["main.dx"], "v as? shapes.Labeled", "v as? shapes.Sq", 1)
	files["main.dx"] = strings.Replace(files["main.dx"], "Some(l) => l.label()", "Some(q) => q.label()", 1)
	files["keys/keys.dx"] = strings.Replace(files["keys/keys.dx"], "v as? shapes.Labeled", "v as? Key", 1)
	info := checkModule(t, files)
	units, err := GeneratePackages(info, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range units {
		if strings.Contains(u.C, "(*find)(uint64_t)") || strings.Contains(u.C, "dxi_") {
			t.Errorf("%s has a finder, in a program with no as? to an interface", u.Pkg.Path)
		}
	}
}
