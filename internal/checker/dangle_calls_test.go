package checker

import (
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
	// What the rule leaves alone.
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

// TestDanglingCalls: a call's result carries the owners of its
// arguments and receiver where its type can hold a raw pointer; ptr()
// and string_data of a place inside a local carry the local; a pointer
// passed beside a mut argument or receiver is stored there (#2333, the
// leader's rule). A C function's result is C's, and ffi.c_strdup's a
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
