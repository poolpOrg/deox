package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const danglingCallsPrelude = `import "ffi"

extern "c" fn strlen(s: *ffi.c_char) -> ffi.c_size_t
extern "c" fn getenv(name: *ffi.c_char) -> *ffi.c_char

fn id[T](x: T) -> T => x

struct H {
    c: ffi.cstring
}

fn (h: H) p() -> *ffi.c_char => h.c.ptr()

struct B {
    n: int
    p: *ffi.c_char
}

fn (b: B) set(n: int) -> B => B{ n: n, p: b.p }

let banner = "deox"

`

// danglingCalls are #2333's rows: rename's seven programs, each a
// heap-use-after-free under ASan on main 8614cc96f, and the shapes the
// conservative rule at a call must leave alone (the leader's list).
var danglingCalls = []struct {
	name, body string
	refused    bool
}{
	{"a generic identity of a local's ptr() (g_local)", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    return id(c.ptr())\n}\n", true},
	{"a generic identity of a temporary's ptr(), kept (g_temp)", "fn mk(s: string) {\n    let p = id(ffi.to_cstring(s).ptr())\n    discard p\n}\n", true},
	{"a method that gives a pointer into its receiver, of a local (m_method)", "fn mk(s: string) -> *ffi.c_char {\n    let h = H{ c: ffi.to_cstring(s) }\n    return h.p()\n}\n", true},
	{"ptr() of a cstring a local holds (m_field)", "fn mk(s: string) -> *ffi.c_char {\n    let h = H{ c: ffi.to_cstring(s) }\n    return h.c.ptr()\n}\n", true},
	{"the method on a temporary, kept (m_temp)", "fn mk(s: string) {\n    let t = H{ c: ffi.to_cstring(s) }.p()\n    discard t\n}\n", true},
	{"pushed into a mut parameter's list (o_push)", "fn mk(out: mut List[*ffi.c_char], s: string) {\n    let c = ffi.to_cstring(s)\n    out.push(c.ptr())\n}\n", true},
	{"a closure's identity of its local's pointer (c_closure)", "fn mk(s: string) -> *ffi.c_char {\n    let set = fn() -> *ffi.c_char {\n        let c = ffi.to_cstring(s)\n        let q = c.ptr()\n        return id(q)\n    }\n    return set()\n}\n", true},
	{"pushed into a local list, the list returned", "fn mk(s: string) -> List[*ffi.c_char] {\n    let c = ffi.to_cstring(s)\n    let mut l: List[*ffi.c_char] = []\n    l.push(c.ptr())\n    return l\n}\n", true},
	{"string_data of a field of a local", "struct N {\n    name: string\n}\n\nfn mk(s: string) -> *ffi.c_void {\n    let n = N{ name: f\"{s}!\" }\n    return ffi.string_data(n.name)\n}\n", true},
	{"a nested call", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    return id(id(c.ptr()))\n}\n", true},
	{"a recursive function's pointer back", "fn walk(p: *ffi.c_char, n: int) -> *ffi.c_char {\n    if n == 0 {\n        return p\n    }\n    return walk(p, n - 1)\n}\n\nfn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    return walk(c.ptr(), 3)\n}\n", true},
	{"mutually recursive functions' pointer back", "fn ping(p: *ffi.c_char, n: int) -> *ffi.c_char {\n    if n == 0 {\n        return p\n    }\n    return pong(p, n - 1)\n}\n\nfn pong(p: *ffi.c_char, n: int) -> *ffi.c_char => ping(p, n)\n\nfn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    return pong(c.ptr(), 3)\n}\n", true},
	{"a local closure's parameter given back", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let pass = fn(p: *ffi.c_char) -> *ffi.c_char => p\n    return pass(c.ptr())\n}\n", true},
	{"a method that gives back its argument, not its receiver", "struct K {\n    n: int\n}\n\nfn (k: K) pick(p: *ffi.c_char) -> *ffi.c_char => p\n\nfn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let k = K{ n: 1 }\n    return k.pick(c.ptr())\n}\n", true},
	{"a generic struct's method giving back its field, T the pointer (rename's n_genbox)", "struct Box[T] {\n    v: T\n}\n\nfn (b: Box[T]) get() -> T => b.v\n\nfn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let b = Box{ v: c.ptr() }\n    return b.get()\n}\n", true},
	{"an Option result holding the pointer, unwrapped (rename's n_option)", "fn wrap(p: *ffi.c_char) -> Option[*ffi.c_char] => Some(p)\n\nfn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    return wrap(c.ptr()) or panic(\"none\")\n}\n", true},
	{"a local closure giving back what it captured (rename's n_capture)", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let q = c.ptr()\n    let g = fn() -> *ffi.c_char => q\n    return g()\n}\n", true},
	{"a call through a function value (rename's n_fnvalue)", "fn pass(p: *ffi.c_char) -> *ffi.c_char => p\n\nfn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let g = pass\n    return g(c.ptr())\n}\n", true},
	{"a higher-order apply calling its fn parameter (rename's n_apply)", "fn apply(g: fn(*ffi.c_char) -> *ffi.c_char, p: *ffi.c_char) -> *ffi.c_char => g(p)\n\nfn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    return apply(fn(q: *ffi.c_char) -> *ffi.c_char => q, c.ptr())\n}\n", true},
	{"an interface's method, its receiver into the result (rename's n_iface)", "interface Src {\n    fn p() -> *ffi.c_char\n}\n\nfn mk(s: string) -> *ffi.c_char {\n    let h: Src = H{ c: ffi.to_cstring(s) }\n    return h.p()\n}\n", true},
	{"ffi's conversions, which give back what they are given", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    unsafe {\n        return ffi.as_ptr[ffi.c_char](ffi.as_void[ffi.c_char](c.ptr()))\n    }\n}\n", true},
	{"a function value whose declared result is an Option of the pointer (rename's v_fnopt)", "fn wrap(p: *ffi.c_char) -> Option[*ffi.c_char] => Some(p)\n\nfn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let g = wrap\n    return g(c.ptr()) or panic(\"none\")\n}\n", true},
	{"a function value whose declared result is a struct of the pointer (rename's v_fnstruct)", "struct P {\n    p: *ffi.c_char\n}\n\nfn make(p: *ffi.c_char) -> P => P{ p: p }\n\nfn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let g = make\n    return g(c.ptr()).p\n}\n", true},
	{"an interface's method whose declared result is a struct of the pointer (rename's v_ifacestruct)", "struct P {\n    p: *ffi.c_char\n}\n\ninterface Src {\n    fn get() -> P\n}\n\nfn (h: H) get() -> P => P{ p: h.c.ptr() }\n\nfn mk(s: string) -> *ffi.c_char {\n    let h: Src = H{ c: ffi.to_cstring(s) }\n    return h.get().p\n}\n", true},
	{"a list's first of a pushed pointer (rename's w_first)", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let mut l: List[*ffi.c_char] = []\n    l.push(c.ptr())\n    return l.first() or panic(\"none\")\n}\n", true},
	{"a map's get of an inserted pointer (rename's w_mapget)", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let mut m = Map[int, *ffi.c_char].with_capacity(1)\n    m.insert(1, c.ptr())\n    return m.get(1) or panic(\"none\")\n}\n", true},
	{"a copy of a struct holding the pointer (rename's w_copy)", "struct P {\n    p: *ffi.c_char\n}\n\nfn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let a = P{ p: c.ptr() }\n    let b = a.copy()\n    return b.p\n}\n", true},
	// What the rule leaves alone.
	{"a copy of a value that holds no tracked pointer, stored into a mut field's map (gpu.dx's pipes.insert(h, p.copy()))", "struct Pipe {\n    raw: *ffi.c_void\n    n: int\n}\n\nstruct Core {\n    pipes: Map[int, Pipe]\n}\n\nfn keep(core: mut Core, h: int) {\n    let p = Pipe{ raw: ffi.string_data(\"x\"), n: h }\n    core.pipes.insert(h, p.copy())\n}\n", false},
	{"a constructor given a temporary C handle, which it carries through (pkey's private_from_key(private_from_der(der)?))", "struct K {\n    raw: *ffi.c_char\n}\n\nstruct Priv {\n    k: K\n}\n\nfn parse(d: string) -> K {\n    let c = ffi.to_cstring(d)\n    unsafe {\n        return K{ raw: getenv(c.ptr()) }\n    }\n}\n\nfn from_key(k: K) -> Result[Priv, string] => Ok(Priv{ k: k })\n\nfn mk(s: string) -> Result[Priv, string] => from_key(parse(s))\n", false},
	{"a function value whose declared result is no raw pointer", "struct R {\n    n: int\n}\n\nfn mk(f: fn(string) -> R, s: string) -> R {\n    let t = f\"{s}!\"\n    return f(t)\n}\n", false},
	{"a conversion of an address that holds nothing tracked", "struct E {\n    v: [4]int\n    p: *ffi.c_void\n}\n\nfn mk() -> E {\n    let mut e = E{ v: [4]int{}, p: ffi.string_data(\"x\") }\n    unsafe {\n        e.p = ffi.as_void[int](&e.v[0])\n    }\n    return e\n}\n", false},
	{"a wrapper whose pointer comes from C, of a temporary (greet_jni's new_string)", "fn wrap(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    unsafe {\n        return getenv(c.ptr())\n    }\n}\n\nfn mk(s: string) -> *ffi.c_char => wrap(f\"{s}!\")\n", false},
	{"a local closure that gives back what is not its parameter's", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let other = fn(p: *ffi.c_char) -> *ffi.c_char {\n        unsafe {\n            return getenv(p)\n        }\n    }\n    return other(c.ptr())\n}\n", false},
	{"a method whose receiver owns the buffer, called on a borrowed parameter", "fn mk(h: H, s: string) -> *ffi.c_char {\n    discard s\n    return h.p()\n}\n", false},
	{"temporaries compared in their statement (compared)", "fn mk(s: string) -> bool {\n    let c = ffi.to_cstring(s)\n    return ffi.to_cstring(s).ptr() == c.ptr()\n}\n", false},
	{"a C function's result, which is C's (getenv)", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    unsafe {\n        return getenv(c.ptr())\n    }\n}\n", false},
	{"ffi.c_strdup of a local, which copies", "fn mk(s: string) -> *mut ffi.c_char {\n    let t = f\"{s}!\"\n    return ffi.c_strdup(t)\n}\n", false},
	{"a call whose result holds no pointer", "fn mk(s: string) -> int {\n    let c = ffi.to_cstring(s)\n    unsafe {\n        return strlen(c.ptr()) as int\n    }\n}\n", false},
	{"a builder returning self, of a borrowed parameter's pointer", "fn mk(p: *ffi.c_char) -> B {\n    return B{ n: 0, p: p }.set(1)\n}\n", false},
	{"an identity of a borrowed parameter's pointer", "fn mk(s: string) -> *ffi.c_void => id(ffi.string_data(s))\n", false},
	{"an identity of a package-level string's pointer", "fn mk() -> *ffi.c_void => id(ffi.string_data(banner))\n", false},
	{"an identity of a literal's pointer", "fn mk() -> *ffi.c_void => id(ffi.string_data(\"lit\"))\n", false},
	{"a method on a borrowed parameter", "fn mk(h: H) -> *ffi.c_char => h.p()\n", false},
	{"pushed into a local list used in place", "fn mk(s: string) -> int {\n    let c = ffi.to_cstring(s)\n    let mut l: List[*ffi.c_char] = []\n    l.push(c.ptr())\n    return l.len()\n}\n", false},
}

// TestDanglingCalls: a call whose declared result is a raw pointer
// gives back what its callee's summary says it carries of its operands,
// read from the callee's body (#2333, the leader's choice b): recursion
// and mutual recursion settle to a fixed point, a closure written here
// is read where it is called, and a wrapper whose pointer comes from C
// carries nothing. ptr() and string_data of a place inside a local
// carry the local; a pointer passed beside a mut argument or receiver
// is stored there. A C function's result is C's, and ffi.c_strdup's a
// copy.
func TestDanglingCalls(t *testing.T) {
	refusals := []string{"dropped as it returns", "dropped at the end of the statement", "dropped at the end of the block it is declared in"}
	for _, c := range danglingCalls {
		_, errs := Check(Config{StdRoot: stdRoot}, "calls.dx", []byte(danglingCallsPrelude+c.body))
		refused := false
		var got []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
			for _, r := range refusals {
				refused = refused || strings.Contains(e.Msg, r)
			}
		}
		if refused != c.refused || (!c.refused && len(errs) != 0) {
			t.Errorf("%s: refused %v, want %v\n%s\n%s", c.name, refused, c.refused, strings.Join(got, "\n"), c.body)
		}
	}
}

// TestDanglingAcrossPackages: a callee in another package is read by
// its summary, which its package's check made before this one's (asm's
// review of #2345): a.pass(c.ptr()) of a local, returned, is refused;
// of a borrowed parameter's pointer, it is not.
func TestDanglingAcrossPackages(t *testing.T) {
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
	write("deox.mod", "module example.com/m\n")
	write("a/a.dx", "import \"ffi\"\n\npub fn pass(p: *ffi.c_char) -> *ffi.c_char => p\n")
	write("main.dx", "import \"ffi\"\nimport \"example.com/m/a\"\n\nfn local(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    return a.pass(c.ptr())\n}\n\nfn borrowed(p: *ffi.c_char) -> *ffi.c_char => a.pass(p)\n\nfn main() {\n    discard local(\"x\")\n}\n")
	_, errs := CheckDir(Config{StdRoot: stdRoot}, root)
	var got []string
	for _, e := range errs {
		got = append(got, e.Pos.String()+": "+e.Msg)
	}
	want := "6:18: c is a local of this function, dropped as it returns, so the pointer the call gives back would dangle"
	if len(got) != 1 || !strings.HasPrefix(got[0], want) {
		t.Errorf("got %q\nwant one error starting %q", got, want)
	}
}
