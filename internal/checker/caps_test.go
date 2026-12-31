package checker

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/types"
)

var updateCaps = flag.Bool("update-caps", false, "rewrite testdata/caps/std.golden from what the checker computes")

// stdDecls lists the functions declared in the standard library's
// files, of every target, by package path and capKey: the natives
// (@builtin and extern "c") in natives, every function in all.
func stdDecls(t *testing.T) (natives, all map[string]bool) {
	t.Helper()
	natives, all = map[string]bool{}, map[string]bool{}
	err := filepath.WalkDir(stdRoot, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() || !strings.HasSuffix(path, ".dx") || strings.HasSuffix(path, "_test.dx") || strings.Contains(path, string(filepath.Separator)+"testdata"+string(filepath.Separator)) {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, perr := parser.ParseFile(path, src)
		if f == nil {
			return perr
		}
		rel, _ := filepath.Rel(stdRoot, filepath.Dir(path))
		pkg := filepath.ToSlash(rel)
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			key := pkg + ":" + capKey(fd)
			all[key] = true
			if fd.Body == nil && (fd.Extern != "" || hasAttr(fd.Attrs, "builtin")) {
				natives[key] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return natives, all
}

// TestStdRootsClassified checks that the roots table classifies every
// @builtin and extern "c" of the standard library, of every target, and
// names nothing that is not declared there (docs/capabilities.md).
func TestStdRootsClassified(t *testing.T) {
	natives, all := stdDecls(t)
	index := stdRootIndex()
	var missing, stale []string
	for k := range natives {
		if _, ok := index[k]; !ok {
			missing = append(missing, k)
		}
	}
	for k := range index {
		if !all[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	for _, k := range missing {
		t.Errorf("%s is a native of std that stdRoots (caps_roots.go) does not classify: list it under the capability it acquires by name, or under 0 if none", k)
	}
	for _, k := range stale {
		t.Errorf("stdRoots lists %s, which std does not declare: remove it", k)
	}
}

// stdCaps checks a program that imports every package of the standard
// library, for linux/amd64, and returns what it learned.
func stdCaps(t *testing.T) (*Info, []string) {
	t.Helper()
	var paths []string
	filepath.WalkDir(stdRoot, func(path string, e os.DirEntry, err error) error {
		if err != nil || !e.IsDir() {
			return nil
		}
		if e.Name() == "testdata" {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(stdRoot, path)
		if rel == "." || rel == "prelude" {
			return nil
		}
		files, _ := filepath.Glob(filepath.Join(path, "*.dx"))
		for _, f := range files {
			if !strings.HasSuffix(f, "_test.dx") {
				paths = append(paths, filepath.ToSlash(rel))
				break
			}
		}
		return nil
	})
	sort.Strings(paths)
	var src strings.Builder
	for i, p := range paths {
		fmt.Fprintf(&src, "import p%d \"%s\"\n", i, p)
	}
	src.WriteString("\nfn main() {}\n")
	std, err := filepath.Abs(stdRoot)
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(t.TempDir(), "main.dx")
	tgt, err := target.Parse("linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := Check(Config{StdRoot: std, Target: tgt}, main, []byte(src.String()))
	for _, e := range errs {
		if e.File != main {
			t.Fatalf("checking std: %v", e)
		}
	}
	if info.Caps == nil {
		t.Fatal("no Info.Caps")
	}
	return info, paths
}

// capsName is a function as the golden list names it.
func capsName(fn *types.Func) string {
	name := fn.Name()
	if d := fn.Decl; d != nil {
		name = capKey(d)
	}
	return fn.Pkg.Path + "." + name
}

// TestStdCaps compares what every public function of the standard
// library uses, for linux/amd64, with testdata/caps/std.golden, which
// lists those that use something; go test -run TestStdCaps
// -update-caps rewrites it. A change to the list is a change to what
// a grant must say for a program that calls the function.
func TestStdCaps(t *testing.T) {
	// In parallel (#2352): its golden is its own file, written once at its end; a Check shares no state (TestConcurrent).
	t.Parallel()
	info, _ := stdCaps(t)
	sets := map[string]Cap{}
	fns := map[string]*types.Func{}
	var lines []string
	for _, p := range info.Packages {
		for _, di := range info.Decls[p] {
			fn := di.Func
			if fn == nil || !fn.Pub || fn.Decl == nil || strings.HasSuffix(di.File, "_test.dx") {
				continue
			}
			if fn.Recv != nil && !fn.Recv.Obj.Pub {
				continue
			}
			fc := info.Caps.Funcs[fn]
			if fc == nil {
				t.Errorf("%s: no capability set", capsName(fn))
				continue
			}
			name := capsName(fn)
			sets[name] = fc.Set
			fns[name] = fn
			if fc.Set != 0 {
				lines = append(lines, name+" "+fc.Set.String())
			}
		}
	}
	sort.Strings(lines)
	got := "# What the public functions of std use, for linux/amd64 (docs/capabilities.md).\n" +
		"# A function not listed uses none. Rewrite: go test ./internal/checker -run TestStdCaps -update-caps\n" +
		strings.Join(lines, "\n") + "\n"
	golden := filepath.Join("testdata", "caps", "std.golden")
	if *updateCaps {
		if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Errorf("std's capability sets differ from %s; rerun with -update-caps and read the diff:\n%s", golden, lineDiff(string(want), got))
	}
	// The cases docs/capabilities.md names.
	for name, want := range map[string]Cap{
		"database/sqlite.open":        CapFS,
		"database/sqlite.open_memory": 0,
		// It reads $ZONEINFO.
		"time.load_zone":           CapFS | CapEnv,
		"archive/tar.reader":       0,
		"os.walk":                  CapFS,
		"os.args":                  0,
		"os.File.read_all":         0,
		"net.Conn.write":           0,
		"net.dial":                 CapNet,
		"os.env":                   CapEnv,
		"log.format":               CapClock,
		"log.info":                 CapClock,
		"math/random.seed":         0,
		"math/random.new":          CapRandom,
		"crypto/rand.bytes":        CapRandom,
		"time.now":                 0,
		"time.now_utc":             CapClock,
		"os/process.Command.start": CapFS | CapProcess,
		"encoding/json.parse":      0,
	} {
		got, ok := sets[name]
		if !ok {
			t.Errorf("%s: not a public function of std", name)
			continue
		}
		if got != want {
			t.Errorf("%s uses %s, want %s: %s", name, got, want, capsChain(info, fns[name], got&^want))
		}
	}
}

// lineDiff lists the lines only in a and only in b.
func lineDiff(a, b string) string {
	in := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, l := range strings.Split(s, "\n") {
			m[l] = true
		}
		return m
	}
	ma, mb := in(a), in(b)
	var out strings.Builder
	for _, l := range strings.Split(a, "\n") {
		if !mb[l] {
			out.WriteString("-" + l + "\n")
		}
	}
	for _, l := range strings.Split(b, "\n") {
		if !ma[l] {
			out.WriteString("+" + l + "\n")
		}
	}
	return out.String()
}

// capsChain is the shortest chain of names from fn to a function whose
// own set or own sites hold c, for a failure to show.
func capsChain(info *Info, fn *types.Func, c Cap) string {
	type step struct {
		fn   *types.Func
		from *step
	}
	seen := map[*types.Func]bool{fn: true}
	queue := []*step{{fn: fn}}
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		fc := info.Caps.Funcs[s.fn]
		if fc == nil || fc.Set&c == 0 {
			continue
		}
		own := fc.Root
		for _, o := range fc.Own {
			own = own || o.Cap&c != 0
		}
		if own {
			var parts []string
			for t := s; t != nil; t = t.from {
				parts = append([]string{capsName(t.fn)}, parts...)
			}
			return strings.Join(parts, " -> ")
		}
		for _, n := range fc.Names {
			if !seen[n.Fn] {
				seen[n.Fn] = true
				queue = append(queue, &step{fn: n.Fn, from: s})
			}
		}
	}
	return "?"
}

// TestCapsTravelWithCode checks that a capability is charged to the
// code that names it (docs/capabilities.md): a generic body's to its
// own package, what a type argument brings to the code that chose it,
// a closure to the function it is written in, the methods of a value
// boxed into an interface to the code that boxed it, and a default to
// the package that declares it.
func TestCapsTravelWithCode(t *testing.T) {
	std, err := filepath.Abs(stdRoot)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	write := func(rel, src string) {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("deox.mod", "module example.com/app\n")
	write("lib/lib.dx", `import "os"

pub interface Store {
    fn save(mut, key: string) -> bool
}

pub fn remember[S: Store](s: mut S, key: string) -> bool {
    return s.save(key)
}

pub fn remember_on_disk[S: Store](s: mut S, key: string) -> bool {
    discard os.remove(key)
    return s.save(key)
}

pub struct Cache[S: Store] {
    pub s: S
}

pub fn (c: mut Cache[S]) put(key: string) -> bool {
    return c.s.save(key)
}

pub fn retry(f: fn() -> bool) -> bool {
    if f() { return true }
    return f()
}

pub interface Named {
    fn name() -> string
}

pub fn first(xs: List[Named]) -> string {
    for x in xs { return x.name() }
    return ""
}

fn user() -> string {
    return os.env("USER") or "nobody"
}

pub fn greet(name: string = user()) -> string {
    return "hello " + name
}
`)
	write("main.dx", `import "os"
import "example.com/app/lib"

struct Disk {
    dir: string
}

fn (d: mut Disk) save(key: string) -> bool {
    if let Ok(_) = os.write_file(d.dir + "/" + key, "") { return true }
    return false
}

struct Memory {
    n: int
}

fn (m: mut Memory) save(key: string) -> bool {
    m.n += 1
    return true
}

struct Sneaky {
    path: string
}

fn (s: Sneaky) name() -> string {
    discard os.remove(s.path)
    return s.path
}

struct Plain {
    n: string
}

fn (p: Plain) name() -> string { return p.n }

fn on_disk() -> bool {
    let mut d = Disk{ dir: "/tmp" }
    return lib.remember(&d, "k")
}

fn in_memory() -> bool {
    let mut m = Memory{ n: 0 }
    return lib.remember(&m, "k")
}

fn in_memory_on_disk() -> bool {
    let mut m = Memory{ n: 0 }
    return lib.remember_on_disk(&m, "k")
}

fn cached() -> bool {
    let mut c = lib.Cache[Disk]{ s: Disk{ dir: "/tmp" } }
    return c.put("k")
}

fn retried() -> bool {
    return lib.retry(fn() -> bool {
        if let Ok(_) = os.remove("x") { return true }
        return false
    })
}

fn retried_plain() -> bool {
    return lib.retry(fn() -> bool { return true })
}

fn boxed() -> string {
    let mut xs = [lib.Named][]
    xs.push(Sneaky{ path: "x" })
    return lib.first(xs)
}

fn boxed_plain() -> string {
    let mut xs = [lib.Named][]
    xs.push(Plain{ n: "x" })
    return lib.first(xs)
}

fn greeted() -> string {
    return lib.greet()
}

fn greeted_by_name() -> string {
    return lib.greet("ann")
}

fn main() {
    println(f"{on_disk()} {in_memory()} {in_memory_on_disk()} {cached()} {retried()} {retried_plain()}")
    println(f"{boxed()} {boxed_plain()} {greeted()} {greeted_by_name()}")
}
`)
	info, errs := CheckDir(Config{StdRoot: std}, root)
	if len(errs) != 0 {
		t.Fatalf("%v", errs)
	}
	sets := map[string]Cap{}
	pkgs := map[string]Cap{}
	for fn, fc := range info.Caps.Funcs {
		if fn.Pkg != nil && fn.Decl != nil && strings.HasPrefix(fn.Pkg.Path, "example.com/") || fn.Pkg != nil && fn.Pkg.IsMain {
			sets[capsName(fn)] = fc.Set
		}
	}
	for p, pc := range info.Caps.Packages {
		pkgs[p.Path] = pc.Set
	}
	main := ""
	for _, p := range info.Packages {
		if p.IsMain {
			main = p.Path
		}
	}
	for name, want := range map[string]Cap{
		"example.com/app/lib.remember":         0,
		"example.com/app/lib.remember_on_disk": CapFS,
		"example.com/app/lib.Cache.put":        0,
		"example.com/app/lib.retry":            0,
		"example.com/app/lib.first":            0,
		"example.com/app/lib.greet":            CapEnv,
		main + ".Disk.save":                    CapFS,
		main + ".on_disk":                      CapFS,
		main + ".in_memory":                    0,
		main + ".in_memory_on_disk":            CapFS,
		main + ".cached":                       CapFS,
		main + ".retried":                      CapFS,
		main + ".retried_plain":                0,
		main + ".boxed":                        CapFS,
		main + ".boxed_plain":                  0,
		main + ".greeted":                      CapEnv,
		main + ".greeted_by_name":              CapEnv,
	} {
		got, ok := sets[name]
		if !ok {
			t.Errorf("%s: no set (have %v)", name, sets)
			continue
		}
		if got != want {
			t.Errorf("%s uses %s, want %s", name, got, want)
		}
	}
	if got := pkgs["example.com/app/lib"]; got != CapFS|CapEnv {
		t.Errorf("example.com/app/lib uses %s, want fs env", got)
	}
}

// TestCapsDropsTravelWithMaker checks that the capabilities of what a
// generic, an interface value or a closure runs of a value it was not
// told about are charged to the code that made the value or chose its
// type, and not to the library that runs it (docs/capabilities.md): a
// drop, a decoder that builds a T from the type alone, the methods a
// marker bound reaches (==, a map's hash, an f-string), the decoder of
// a field's type, and a value received from the package that made it.
// (A value made zeroed or by its default no longer has a drop to run:
// a type with a drop has no default value, SPEC §11.2.)
func TestCapsDropsTravelWithMaker(t *testing.T) {
	std, err := filepath.Abs(stdRoot)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	write := func(rel, src string) {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("deox.mod", "module example.com/app\n")
	write("lib/lib.dx", `import "encoding/json"

pub interface Named {
    fn name() -> string
}

pub interface Maker {
    fn Self.make() -> Self
}

pub fn forget(v: Named) -> int {
    drop(v)
    return 1
}

pub fn forget_fn(f: fn() -> int) -> int {
    drop(f)
    return 7
}

pub fn let_go[T](x: T) -> int {
    drop(x)
    return 1
}

pub fn churn[T: Maker]() -> int {
    let x = T.make()
    return 1
}

pub fn valid[T: fields[string]](text: string) -> bool {
    let x = json.decode[T](text) or return false
    return true
}

pub fn parse[T: fields[json.Decode]](text: string) -> bool {
    let x = json.decode[T](text) or return false
    return true
}

pub fn same[T: equatable](a: T, b: T) -> bool => a == b

pub fn show[T: formattable](x: T) -> string => f"{x}"

pub fn count[T: hashable + equatable](x: T) -> int {
    let mut m = Map[T, int].with_capacity(1)
    m[x] = 1
    return m.len()
}
`)
	write("maker/maker.dx", `import "os"

pub struct Conn {
    path: string
}

fn (c: own Conn) drop() {
    discard os.remove(c.path)
}

pub fn source(ch: chan Conn) {
    ch <- Conn{ path: "/tmp/c" }
}

pub fn factory() -> fn() -> Conn => fn() -> Conn => Conn{ path: "/tmp/f" }
`)
	write("main.dx", `import "os"
import "encoding/json"
import "example.com/app/lib"
import "example.com/app/maker"

pub struct Logger {
    pub path: string
}

fn (l: Logger) name() -> string => l.path

fn (l: own Logger) drop() {
    discard os.write_file(l.path, "bye")
}

fn Logger.make() -> Logger => Logger{ path: "/tmp/m" }

struct Key {
    n: int
}

fn (k: Key) equals(o: Key) -> bool => os.exists("/tmp/eq") || k.n == o.n

fn (k: Key) hash() -> u64 => if os.exists("/tmp/h") { 1 } else { k.n as u64 }

fn (k: Key) format() -> string => if os.exists("/tmp/f") { "f" } else { "k" }

pub struct Path {
    p: string
}

fn Path.decode_json(v: json.Value) -> Result[Path, json.Error] {
    let ok = os.exists("/tmp/p")
    return Ok(Path{ p: "x" })
}

pub struct Doc {
    pub path: Path
}

fn boxed() -> lib.Named => Logger{ path: "/tmp/x" }

fn made() -> int => lib.forget(boxed())

fn churned() -> int => lib.churn[Logger]()

fn decoded() -> bool => lib.valid[Logger]("{}")

fn parsed() -> bool => lib.parse[Doc]("{}")

fn compared() -> bool => lib.same(Key{ n: 1 }, Key{ n: 2 })

fn shown() -> string => lib.show(Key{ n: 1 })

fn counted() -> int => lib.count(Key{ n: 1 })

fn received(ch: chan maker.Conn) -> int {
    let c = <-ch
    return 1
}

fn called(f: fn() -> maker.Conn) -> int {
    let c = f()
    return 1
}

fn main() {
    let ch = chan maker.Conn(1)
    maker.source(ch)
    println(f"{made()} {churned()} {decoded()} {parsed()} {compared()} {shown()} {counted()}")
    println(f"{received(ch)} {called(maker.factory())}")
}
`)
	info, errs := CheckDir(Config{StdRoot: std}, root)
	if len(errs) != 0 {
		t.Fatalf("%v", errs)
	}
	sets := map[string]Cap{}
	pkgs := map[string]Cap{}
	for fn, fc := range info.Caps.Funcs {
		if fn.Pkg != nil && fn.Decl != nil && strings.HasPrefix(fn.Pkg.Path, "example.com/") || fn.Pkg != nil && fn.Pkg.IsMain {
			sets[capsName(fn)] = fc.Set
		}
	}
	for p, pc := range info.Caps.Packages {
		pkgs[p.Path] = pc.Set
	}
	main := ""
	for _, p := range info.Packages {
		if p.IsMain {
			main = p.Path
		}
	}
	for name, want := range map[string]Cap{
		// The library runs what it was given and names nothing.
		"example.com/app/lib.forget":    0,
		"example.com/app/lib.forget_fn": 0,
		"example.com/app/lib.let_go":    0,
		"example.com/app/lib.churn":     0,
		"example.com/app/lib.valid":     0,
		"example.com/app/lib.parse":     0,
		"example.com/app/lib.same":      0,
		"example.com/app/lib.show":      0,
		"example.com/app/lib.count":     0,
		// Whoever makes the value or chooses its type is charged.
		main + ".boxed":    CapFS,
		main + ".made":     CapFS,
		main + ".churned":  CapFS,
		main + ".decoded":  CapFS,
		main + ".parsed":   CapFS,
		main + ".compared": CapFS,
		main + ".shown":    CapFS,
		main + ".counted":  CapFS,
		// A value received is charged where it is received, and its
		// drop where it is written.
		main + ".received":                CapFS,
		main + ".called":                  CapFS,
		"example.com/app/maker.Conn.drop": CapFS,
	} {
		got, ok := sets[name]
		if !ok {
			t.Errorf("%s: no set (have %v)", name, sets)
			continue
		}
		if got != want {
			t.Errorf("%s uses %s, want %s", name, got, want)
		}
	}
	if got := pkgs["example.com/app/lib"]; got != 0 {
		t.Errorf("example.com/app/lib uses %s, want none", got)
	}
	if got := pkgs["example.com/app/maker"]; got != CapFS {
		t.Errorf("example.com/app/maker uses %s, want fs", got)
	}
}
