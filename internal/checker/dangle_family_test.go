package checker

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// The family of a pointer kept past its owner (#2269, syntax's review
// of #2304 and the leader's ask): where the pointer goes, by what wraps
// it, by whose the buffer is. Every cell is refused, or is one of the
// shapes SPEC §9 names as the program's to get right, with why the
// checker cannot see it: here, a pointer into what a closure captured,
// which lives as long as the closure.

// danglingWraps are what may hold the pointer: W(x) is the value, and
// T its type.
var danglingWraps = []struct{ name, t, w string }{
	{"bare", "*ffi.c_char", "%s"},
	{"tuple", "(*ffi.c_char, int)", "(%s, 1)"},
	{"struct literal", "W", "W{ p: %s }"},
	{"Some", "Option[*ffi.c_char]", "Some(%s)"},
	{"Ok", "Result[*ffi.c_char, string]", "Ok(%s)"},
	{"user variant", "E", "E.Has(%s)"},
	{"array literal", "[1]*ffi.c_char", "[%s]"},
	{"nested two deep", "(Option[W], int)", "(Some(W{ p: %s }), 1)"},
}

var danglingSinks = []string{"return", "assignment to an outer variable", "field of an outliving value", "closure's result"}

var danglingOwners = []string{"function local", "closure local", "inner-block local", "loop-body local", "temporary"}

const danglingPrelude = `import "ffi"

struct W {
    p: *ffi.c_char
}

enum E {
    Has(*ffi.c_char)
    Not
}

fn run(f: fn()) => f()

`

// danglingProgram is the cell's program: a function mk whose body puts
// the pointer of the owner's buffer, wrapped, where the sink says.
func danglingProgram(sink, owner, t, wrap string) string {
	w := func(x string) string { return fmt.Sprintf(wrap, x) }
	let := "let c = ffi.to_cstring(s)"
	v := w("c.ptr()")
	if owner == "temporary" {
		v = w("ffi.to_cstring(s).ptr()")
	}
	// in puts the owner's let and stmt where the owner says, inside the
	// function's body.
	in := func(stmt string) string {
		switch owner {
		case "function local":
			return "    " + let + "\n    " + stmt + "\n"
		case "inner-block local":
			return "    if s != \"\" {\n        " + let + "\n        " + stmt + "\n    }\n"
		case "loop-body local":
			return "    for i in 0..2 {\n        " + let + "\n        " + stmt + "\n    }\n"
		case "closure local":
			// Passed to a borrowed parameter, the closure changes the
			// variable itself, not a copy of it.
			return "    run(fn() {\n        " + let + "\n        " + stmt + "\n    })\n"
		}
		return "    " + stmt + "\n"
	}
	keep := "    let k = ffi.to_cstring(\"kept\")\n"
	switch sink {
	case "return":
		switch owner {
		case "closure local":
			return danglingPrelude + "fn mk(s: string) -> " + t + " {\n    let f = fn() -> " + t + " {\n        " + let + "\n        return " + v + "\n    }\n    return f()\n}\n"
		case "function local", "temporary":
			return danglingPrelude + "fn mk(s: string) -> " + t + " {\n" + in("return "+v) + "}\n"
		}
		return danglingPrelude + "fn mk(s: string) -> " + t + " {\n" + in("return "+v) + "    panic(\"none\")\n}\n"
	case "assignment to an outer variable":
		if owner == "function local" {
			// The outer variable is the caller's: a mut parameter.
			return danglingPrelude + "fn mk(s: string, out: mut " + t + ") {\n" + in("out = "+v) + "}\n"
		}
		return danglingPrelude + "fn mk(s: string) {\n" + keep + "    let mut out: " + t + " = " + w("k.ptr()") + "\n" + in("out = "+v) + "    discard out\n}\n"
	case "field of an outliving value":
		holder := "struct Hd {\n    v: " + t + "\n}\n\n"
		if owner == "function local" {
			return danglingPrelude + holder + "fn mk(s: string, h: mut Hd) {\n" + in("h.v = "+v) + "}\n"
		}
		return danglingPrelude + holder + "fn mk(s: string) {\n" + keep + "    let mut h = Hd{ v: " + w("k.ptr()") + " }\n" + in("h.v = "+v) + "    discard h\n}\n"
	case "closure's result":
		switch owner {
		case "closure local":
			return danglingPrelude + "fn mk(s: string) -> fn() -> " + t + " {\n    return fn() -> " + t + " {\n        " + let + "\n        return " + v + "\n    }\n}\n"
		case "temporary":
			return danglingPrelude + "fn mk(s: string) -> fn() -> " + t + " {\n    return fn() -> " + t + " => " + v + "\n}\n"
		case "function local":
			return danglingPrelude + "fn mk(s: string) -> fn() -> " + t + " {\n    " + let + "\n    return fn() -> " + t + " => " + v + "\n}\n"
		case "inner-block local":
			return danglingPrelude + "fn mk(s: string) -> fn() -> " + t + " {\n    if s != \"\" {\n        " + let + "\n        return fn() -> " + t + " => " + v + "\n    }\n    panic(\"none\")\n}\n"
		case "loop-body local":
			return danglingPrelude + "fn mk(s: string) -> fn() -> " + t + " {\n    for i in 0..2 {\n        " + let + "\n        return fn() -> " + t + " => " + v + "\n    }\n    panic(\"none\")\n}\n"
		}
	}
	return ""
}

// danglingNotSeen says the cell is one SPEC §9 names: the closure's
// result points into what the closure captured, its own copy, which
// lives as long as the closure does; the checker does not follow how
// long the caller keeps the closure.
func danglingNotSeen(sink, owner string) bool {
	return sink == "closure's result" && owner != "closure local" && owner != "temporary"
}

// TestDanglingFamily: each cell of the family is refused with one of
// the messages of dangle.go, or is a shape SPEC §9 names, which is
// accepted. DEOX_DANGLE_TABLE=1 prints the table.
func TestDanglingFamily(t *testing.T) {
	// In parallel (#2352): a Check shares no state (TestConcurrent), and it sets none.
	t.Parallel()
	refusals := []string{"is a temporary, dropped at the end of the statement", "is a local of this function, dropped as it returns", "is a local of this closure, dropped as it returns", "is dropped at the end of the block it is declared in"}
	var rows []string
	for _, sink := range danglingSinks {
		for _, wr := range danglingWraps {
			for _, owner := range danglingOwners {
				src := danglingProgram(sink, owner, wr.t, wr.w)
				_, errs := Check(Config{StdRoot: stdRoot}, "dangle.dx", []byte(src))
				var got []string
				refused := false
				for _, e := range errs {
					got = append(got, e.Pos.String()+": "+e.Msg)
					for _, r := range refusals {
						if strings.Contains(e.Msg, r) {
							refused = true
						}
					}
				}
				outcome := "accepted"
				if refused {
					outcome = "refused"
				}
				if len(errs) > 0 && !refused {
					outcome = "other error"
				}
				rows = append(rows, fmt.Sprintf("%-32s %-16s %-18s %s", sink, wr.name, owner, outcome))
				want := "refused"
				if danglingNotSeen(sink, owner) {
					want = "accepted"
				}
				if outcome != want {
					t.Errorf("%s, %s, %s: %s, want %s\n%s\n%s", sink, wr.name, owner, outcome, want, strings.Join(got, "\n"), src)
				}
			}
		}
	}
	if os.Getenv("DEOX_DANGLE_TABLE") != "" {
		t.Logf("the table:\n%s", strings.Join(rows, "\n"))
	}
}

// TestDanglingNotSeen holds the shapes SPEC §9 names as the program's
// to get right, beside the family's closure captures, to what the
// checker does with them today: accepted: a C function's result, the
// one call with no body whose pointer is not taken to carry its
// operands; a callee that stores a pointer into another operand into
// its mut parameter or receiver, which a summary of stores would see
// (#2357); a pointer into a while let's or a match's binding of a value
// popped or made by a call, kept in a variable declared outside, and a
// pointer handed with a task's group to a callee that starts the task
// (gpu's round 2 on #2345, each accepted on main too); and a pointer
// made inside unsafe from ffi.address, unsafe's claim. A row that turns
// refused is a gap closed: move it into the family, and out of SPEC's
// list.
func TestDanglingNotSeen(t *testing.T) {
	for _, c := range []struct{ name, src string }{
		{"a C function that gives back a pointer into its argument", `import "ffi"

extern "c" fn strchr(s: *ffi.c_char, c: ffi.c_int) -> *ffi.c_char

fn mk() -> *ffi.c_char {
    let c = ffi.to_cstring("a:b")
    unsafe {
        return strchr(c.ptr(), 58 as ffi.c_int)
    }
}
`},
		{"a callee that stores a pointer into another operand into its mut parameter (syntax's a_callee_store)", `import "ffi"

fn stash(out: mut List[*ffi.c_char], c: ffi.cstring) {
    out.push(c.ptr())
}

fn mk(s: string) -> List[*ffi.c_char] {
    let c = ffi.to_cstring(s)
    let mut l: List[*ffi.c_char] = []
    stash(&l, c)
    return l
}
`},
		{"a mut-receiver method that stores a pointer into its argument (syntax's j_method_mut_recv_store)", `import "ffi"

struct Bag {
    items: List[*ffi.c_char]
}

fn (b: mut Bag) add(c: ffi.cstring) {
    b.items.push(c.ptr())
}

fn mk(s: string) -> Bag {
    let c = ffi.to_cstring(s)
    let mut b = Bag{ items: [] }
    b.add(c)
    return b
}
`},
		{"a pointer made inside unsafe from ffi.address of a local (syntax's k_address)", `import "ffi"

fn mk() -> *int {
    let mut n = 41
    n += 1
    unsafe {
        return ffi.ptr_at[int](ffi.address(&n))
    }
}
`},
		{"a while let's binding of a popped value, its pointer kept outside the loop (gpu's r_whilelet)", `import "ffi"

extern "c" fn strlen(s: *ffi.c_char) -> ffi.c_size_t

fn show(p: *ffi.c_char) {
    unsafe {
        println(f"{strlen(p)}")
    }
}

fn run(xs: List[string]) {
    let keep = ffi.to_cstring("kept")
    let mut last = keep.ptr()
    let mut cs = xs.map(fn(e) => ffi.to_cstring(e))
    while let Some(c) = cs.pop() {
        last = c.ptr()
    }
    show(last)
}
`},
		{"a match's binding of a call's result, its pointer kept outside the match (gpu's r_matchcall)", `import "ffi"

extern "c" fn strlen(s: *ffi.c_char) -> ffi.c_size_t

fn show(p: *ffi.c_char) {
    unsafe {
        println(f"{strlen(p)}")
    }
}

fn mk(s: string) -> Option[ffi.cstring] => Some(ffi.to_cstring(s))

fn run(s: string) {
    let keep = ffi.to_cstring("kept")
    let mut p = keep.ptr()
    match mk(s) {
        Some(c) => p = c.ptr()
        None => println("none")
    }
    show(p)
}
`},
		{"a group handed with the pointer to a callee that starts the task (gpu's r_groupparam)", `import "ffi"
import "task"

extern "c" fn strlen(s: *ffi.c_char) -> ffi.c_size_t

fn show(p: *ffi.c_char) {
    unsafe {
        println(f"{strlen(p)}")
    }
}

fn reader(g: task.Group, p: *ffi.c_char) {
    g.start(fn() {
        show(p)
    })
}

fn run(s: string) {
    let g = task.group()
    {
        let c = ffi.to_cstring(s)
        reader(g, c.ptr())
    }
    g.wait()
}
`},
	} {
		if _, errs := Check(Config{StdRoot: stdRoot}, "notseen.dx", []byte(c.src)); len(errs) != 0 {
			t.Errorf("%s: refused now, a gap closed: move it into TestDanglingFamily and out of SPEC §9's list\n%v", c.name, errs)
		}
	}
}

// danglingTakenOut are TestDanglingTakenOut's rows: a body after its
// prelude, and whether it is refused.
var danglingTakenOut = []struct {
	name, body string
	refused    bool
}{
	{"a tuple pattern (H1)", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let (p, _) = (c.ptr(), 0)\n    return p\n}\n", true},
	{"a struct pattern", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let W{ p } = W{ p: c.ptr() }\n    return p\n}\n", true},
	{"a field assigned, the struct returned (H2)", "fn mk(n: int) -> D {\n    let s = f\"text {n}\"\n    let mut r = D{ d: ffi.string_data(\"x\"), n: 0 }\n    r.d = ffi.string_data(s)\n    return r\n}\n", true},
	{"a field assigned, the field returned", "fn mk(n: int) -> *ffi.c_void {\n    let s = f\"text {n}\"\n    let mut r = D{ d: ffi.string_data(\"x\"), n: 0 }\n    r.d = ffi.string_data(s)\n    return r.d\n}\n", true},
	{"a match arm's binding (H5)", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let o = Some(c.ptr())\n    match o {\n        Some(p) => return p\n        None => panic(\"none\")\n    }\n}\n", true},
	{"an if let's binding", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let o = Some(c.ptr())\n    if let Some(p) = o {\n        return p\n    }\n    panic(\"none\")\n}\n", true},
	{"a loop's binding", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let a = [c.ptr()]\n    for p in a {\n        return p\n    }\n    panic(\"none\")\n}\n", true},
	{"an index", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let a = [c.ptr()]\n    return a[0]\n}\n", true},
	{"a tuple's element", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let t = (c.ptr(), 1)\n    return t.0\n}\n", true},
	{"an or's return", "fn mk(s: string, o: Option[int]) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let n = o or return c.ptr()\n    discard n\n    panic(\"none\")\n}\n", true},
	{"a bare match arm's return of the local's own", "fn mk(s: string, k: int) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    match k {\n        0 => return c.ptr()\n        _ => panic(\"none\")\n    }\n}\n", true},
	{"a ?'s value", "fn mk(s: string) -> Result[*ffi.c_char, string] {\n    let c = ffi.to_cstring(s)\n    let r: Result[*ffi.c_char, string] = Ok(c.ptr())\n    let p = r?\n    return Ok(p)\n}\n", true},
	{"a while let's binding (H10)", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let mut o = Some(c.ptr())\n    while let Some(p) = o {\n        return p\n    }\n    panic(\"none\")\n}\n", true},
	{"a while let own's binding", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let mut o = Some(c.ptr())\n    while let Some(p) = own o {\n        return p\n    }\n    panic(\"none\")\n}\n", true},
	{"a while let mut's binding", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let mut o = Some(c.ptr())\n    while let Some(p) = mut o {\n        return p\n    }\n    panic(\"none\")\n}\n", true},
	{"an or's value, with a fallback (H8)", "fn mk(n: int) -> *ffi.c_void {\n    let s = f\"text {n}\"\n    let lit = ffi.string_data(\"x\")\n    let o = Some(ffi.string_data(s))\n    let p = o or lit\n    return p\n}\n", true},
	{"a ?'s value of an Option (H9)", "fn mk(n: int) -> Option[*ffi.c_void] {\n    let s = f\"text {n}\"\n    let o = Some(ffi.string_data(s))\n    let p = o?\n    return Some(p)\n}\n", true},
	{"a held tuple copied whole, a part returned (H11)", "fn mk(n: int) -> *ffi.c_void {\n    let s = f\"text {n}\"\n    let t = (ffi.string_data(s), 1)\n    let u = t\n    return u.0\n}\n", true},
	{"a nested pattern", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let (W{ p }, _) = (W{ p: c.ptr() }, 0)\n    return p\n}\n", true},
	{"a nested pattern in a match arm", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let o = Some((W{ p: c.ptr() }, 1))\n    match o {\n        Some((W{ p }, _)) => return p\n        None => panic(\"none\")\n    }\n}\n", true},
	{"the int beside it, from a nested pattern", "fn mk(s: string) -> int {\n    let c = ffi.to_cstring(s)\n    let (W{ p }, n) = (W{ p: c.ptr() }, s.len())\n    discard p\n    return n\n}\n", false},
	{"an @ pattern's whole", "fn mk(s: string) -> *ffi.c_char {\n    let c = ffi.to_cstring(s)\n    let o = Some(c.ptr())\n    match o {\n        whole @ Some(_) => return whole or panic(\"none\")\n        None => panic(\"none\")\n    }\n}\n", true},
	{"a fill loop's field", "fn mk[T: fields[*ffi.c_char]](s: string) -> T {\n    let c = ffi.to_cstring(s)\n    return T{\n        for f in fields[T] {\n            f: c.ptr()\n        }\n    }\n}\n", true},
	{"a package-level let of a temporary's pointer", "let p: *ffi.c_char = ffi.to_cstring(\"x\").ptr()\n\nfn mk() -> *ffi.c_char => p\n", true},
	{"a package-level closure's own local", "let f = fn() -> *ffi.c_char {\n    let c = ffi.to_cstring(\"x\")\n    return c.ptr()\n}\n", true},
	{"the int beside it, from a pattern", "fn mk(s: string) -> int {\n    let c = ffi.to_cstring(s)\n    let (p, n) = (c.ptr(), s.len())\n    discard p\n    return n\n}\n", false},
	{"the int beside it, from a field", "fn mk(n: int) -> int {\n    let s = f\"text {n}\"\n    let mut r = D{ d: ffi.string_data(\"x\"), n: n }\n    r.d = ffi.string_data(s)\n    return r.n\n}\n", false},
	{"the int beside it, from a match arm", "fn mk(s: string) -> int {\n    let c = ffi.to_cstring(s)\n    let t = Some((c.ptr(), s.len()))\n    match t {\n        Some((_, n)) => return n\n        None => return 0\n    }\n}\n", false},
}

// TestDanglingTakenOut: a value that holds a pointer into a local, and
// a part taken out of it, by a pattern, a match arm's or an if let's
// binding, a loop's, a field read or an index (asm's review of #2304,
// H1, H2 and H5, each a heap-use-after-free under ASan), and a return
// written as an expression, a bare match arm's or an or's, which H5's
// form is. Each is refused; a part that cannot hold a pointer, an int
// beside it, is not.
func TestDanglingTakenOut(t *testing.T) {
	const pre = `import "ffi"

struct D {
    d: *ffi.c_void
    n: int
}

struct W {
    p: *ffi.c_char
}

`
	for _, c := range danglingTakenOut {
		_, errs := Check(Config{StdRoot: stdRoot}, "taken.dx", []byte(pre+c.body))
		refused := false
		var got []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
			for _, r := range []string{"is a local of this function, dropped as it returns", "is a local of this closure, dropped as it returns", "is a temporary, dropped at the end of the statement", "is dropped at the end of the block it is declared in"} {
				if strings.Contains(e.Msg, r) {
					refused = true
				}
			}
		}
		if refused != c.refused || (!c.refused && len(errs) != 0) {
			t.Errorf("%s: refused %v, want %v\n%s\n%s", c.name, refused, c.refused, strings.Join(got, "\n"), c.body)
		}
	}
}

// danglingHolders are how a local p comes to hold c.ptr() (the
// leader's axis on #2304): each writes p's binding and puts sink where
// p is bound.
var danglingHolders = []struct {
	name string
	hold func(sink string) string
}{
	{"plain let", func(k string) string { return "    let p = c.ptr()\n    " + k + "\n" }},
	{"tuple pattern", func(k string) string { return "    let (p, _) = (c.ptr(), 0)\n    " + k + "\n" }},
	{"struct pattern", func(k string) string { return "    let W{ p } = W{ p: c.ptr() }\n    " + k + "\n" }},
	{"match binding", func(k string) string {
		return "    let o = Some(c.ptr())\n    match o {\n        Some(p) => {\n            " + k + "\n        }\n        None => {}\n    }\n"
	}},
	{"if let", func(k string) string {
		return "    let o = Some(c.ptr())\n    if let Some(p) = o {\n        " + k + "\n    }\n"
	}},
	{"field assignment", func(k string) string {
		return "    let mut r = W{ p: kp.ptr() }\n    r.p = c.ptr()\n    let p = r.p\n    " + k + "\n"
	}},
	{"index assignment", func(k string) string {
		return "    let mut a = [kp.ptr()]\n    a[0] = c.ptr()\n    let p = a[0]\n    " + k + "\n"
	}},
	{"while let", func(k string) string {
		return "    let mut o = Some(c.ptr())\n    while let Some(p) = o {\n        " + k + "\n        o = None\n    }\n"
	}},
	{"a loop's variable", func(k string) string {
		return "    let a = [c.ptr()]\n    for p in a {\n        " + k + "\n    }\n"
	}},
	{"an or's value", func(k string) string {
		return "    let o = Some(c.ptr())\n    let p = o or panic(\"none\")\n    " + k + "\n"
	}},
}

// danglingHolderSinks are where p goes: each is a whole function mk,
// with body the holder's code around the sink's statement.
var danglingHolderSinks = []struct {
	name string
	fn   func(body func(string) string) string
	safe bool
}{
	{"return", func(b func(string) string) string {
		return "fn mk(s: string) -> *ffi.c_char {\n    let kp = ffi.to_cstring(\"k\")\n    let c = ffi.to_cstring(s)\n" + b("if s != \"\" {\n        return p\n    }") + "    panic(\"none\")\n}\n"
	}, false},
	{"store through a mut parameter", func(b func(string) string) string {
		return "fn mk(s: string, out: mut *ffi.c_char) {\n    let kp = ffi.to_cstring(\"k\")\n    let c = ffi.to_cstring(s)\n" + b("out = p") + "}\n"
	}, false},
	{"store into a mut parameter's field", func(b func(string) string) string {
		return "fn mk(s: string, h: mut W) {\n    let kp = ffi.to_cstring(\"k\")\n    let c = ffi.to_cstring(s)\n" + b("h.p = p") + "}\n"
	}, false},
	{"a closure's result", func(b func(string) string) string {
		inner := strings.ReplaceAll(b("if s != \"\" {\n        return p\n    }"), "\n", "\n    ")
		return "fn mk(s: string) -> *ffi.c_char {\n    let f = fn() -> *ffi.c_char {\n        let kp = ffi.to_cstring(\"k\")\n        let c = ffi.to_cstring(s)\n    " + strings.TrimRight(inner, " ") + "        panic(\"none\")\n    }\n    return f()\n}\n"
	}, false},
	{"used in place (safe)", func(b func(string) string) string {
		return "fn mk(s: string) {\n    let kp = ffi.to_cstring(\"k\")\n    let c = ffi.to_cstring(s)\n" + b("discard p") + "}\n"
	}, true},
}

// TestDanglingHolders: how a local came to hold the pointer, by every
// binding and store the language has (no let-else: an or's value
// stands for it; while let, asm's H10), by where it goes. Each refused, and each used in
// place accepted with no error at all. What a call returns is the one
// gap SPEC §9 states, and is not here.
func TestDanglingHolders(t *testing.T) {
	refusals := []string{"is a local of this function, dropped as it returns", "is a local of this closure, dropped as it returns", "is dropped at the end of the block it is declared in"}
	var rows []string
	for _, h := range danglingHolders {
		for _, sk := range danglingHolderSinks {
			src := danglingPrelude + sk.fn(h.hold)
			_, errs := Check(Config{StdRoot: stdRoot}, "holder.dx", []byte(src))
			refused := false
			var got []string
			for _, e := range errs {
				got = append(got, e.Pos.String()+": "+e.Msg)
				for _, r := range refusals {
					if strings.Contains(e.Msg, r) {
						refused = true
					}
				}
			}
			outcome := "accepted"
			switch {
			case refused:
				outcome = "refused"
			case len(errs) > 0:
				outcome = "other error"
			}
			rows = append(rows, fmt.Sprintf("%-18s %-36s %s", h.name, sk.name, outcome))
			want := "refused"
			if sk.safe {
				want = "accepted"
			}
			if outcome != want {
				t.Errorf("%s, %s: %s, want %s\n%s\n%s", h.name, sk.name, outcome, want, strings.Join(got, "\n"), src)
			}
		}
	}
	if os.Getenv("DEOX_DANGLE_TABLE") != "" {
		t.Logf("the holders:\n%s", strings.Join(rows, "\n"))
	}
}

// TestDanglingInitializerWords: a local of a block in a package-level
// initializer is the initializer's, not a function's, and is dropped
// when the initializer is done; what to do is no return (asm's reviews
// of #2304 and #2337).
func TestDanglingInitializerWords(t *testing.T) {
	src := "import \"ffi\"\n\nlet block = {\n    let s = f\"text {1}\"\n    ffi.string_data(s)\n}\n"
	want := "5:20: s is a local of this initializer, dropped when it is done, so the pointer ffi.string_data gives would dangle: make the string the block's value, or hand C a copy it keeps with ffi.c_strdup (SPEC §2.9)"
	_, errs := Check(Config{StdRoot: stdRoot}, "init.dx", []byte(src))
	var got []string
	for _, e := range errs {
		got = append(got, e.Pos.String()+": "+e.Msg)
	}
	if strings.Join(got, "\n") != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}
