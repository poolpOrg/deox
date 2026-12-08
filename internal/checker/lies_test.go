package checker

import (
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/types"
)

// liesByName is what Info.Lies says of each function of the program,
// by name ("Type.method" for a method): "p@line", or absent.
func liesByName(info *Info) map[string]string {
	out := map[string]string{}
	for fn, in := range info.Lies {
		name := fn.Name()
		if fn.Sig != nil && fn.Sig.Recv != nil {
			if n, ok := derefNamed(fn.Sig.Recv.Type); ok {
				name = n.Obj.Name() + "." + name
			}
		}
		out[name] = in.Param
	}
	return out
}

// TestLies holds the rule of docs/borrowed-results.md, section 1, on a
// program: a result lies in the parameter every return gives a part of.
func TestLies(t *testing.T) {
	src := `struct Row {
    names: List[string]
    title: string
}

enum Shape {
    Named(name: string)
    Plain
}

fn (r: Row) title_of() -> string => r.title
fn (r: Row) first() -> string? => r.names.get(0)
fn (r: Row) both(other: Row, left: bool) -> string {
    if left { return r.title }
    return other.title
}
fn (r: Row) made() -> string => r.title + "!"
fn (r: Row) sometimes(fresh: bool) -> string {
    if fresh { return "fresh" }
    return r.title
}
fn whole(xs: List[int]) -> List[int] => xs
fn name_of(s: Shape) -> string {
    return match s {
        Named(name) => name
        Plain       => ""
    }
}
fn nothing_of(s: Shape) -> string {
    return match s {
        Named(_) => "named"
        Plain    => "plain"
    }
}
fn second(a: Row, b: Row) -> string => b.title
fn maybe(r: Row, ok: bool) -> string? {
    if !ok { return None }
    return r.names.get(0)
}
fn count(r: Row) -> int => r.names.len()
fn other(r: Row, s: Row) -> string => s.names.get(0) or r.title
fn or_made(s: Row) -> string => s.names.get(0) or s.title + "!"
fn or_same(s: Row) -> string => s.names.get(0) or s.title
fn if_made(s: Row, ok: bool) -> string => if ok { s.title } else { s.title + "!" }
fn closed(r: Row) -> string {
    let f = fn() -> string { return "made in the closure" }
    discard f()
    return r.title
}
fn closed_made(r: Row) -> string {
    let f = fn() -> string { return r.title }
    return f()
}
fn named_like(r: Row) -> Shape {
    let Plain = Shape.Named(name: r.title + "?")
    return Plain
}

fn main() {
    let r = Row{ names: ["a"], title: "t" }
    println(f"{r.title_of()} {r.first() or ""} {r.both(r, true)} {r.made()} {r.sometimes(false)}")
    println(f"{whole([1]).len()} {name_of(Shape.Named(name: "n"))} {nothing_of(Shape.Plain)} {second(r, r)} {count(r)} {maybe(r, true) or ""}")
    println(f"{other(r, r)} {closed(r)} {closed_made(r)} {name_of(named_like(r))} {or_made(r)} {or_same(r)} {if_made(r, true)}")
}
`
	info, errs := checkSource(t, src)
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	got := liesByName(info)
	want := map[string]string{
		"Row.title_of":  "r",  // a field
		"Row.first":     "r",  // a call that lies in its argument, a field of r
		"whole":         "xs", // the parameter itself
		"name_of":       "s",  // a payload
		"second":        "b",  // the other parameter, whole
		"maybe":         "r",  // None owns nothing: it lies with the rest
		"Row.sometimes": "r",  // nor does a literal, which is immortal
		"closed":        "r",  // a closure's returns are its own
		"or_same":       "s",  // x or a fallback from the same parameter
	}
	for name, p := range want {
		if got[name] != p {
			t.Errorf("%s lies in %q, want %q", name, got[name], p)
		}
	}
	// Lies in nothing: a part of either parameter (both, other), a value
	// made here (made), literals in each arm (nothing_of), a trivial
	// result (count), the result of a closure, a value of its own here
	// (closed_made), and a local named like the variant Plain, which is
	// not one (named_like); an or whose fallback is made (or_made) and an
	// if whose other branch is (if_made).
	for _, name := range []string{"Row.both", "Row.made", "nothing_of", "count", "other", "closed_made", "named_like", "or_made", "if_made"} {
		if p, ok := got[name]; ok {
			t.Errorf("%s lies in %q, want nothing", name, p)
		}
	}
}

// TestLiesAgreeWithWritten checks the inference against what std
// writes: every function whose value result is declared -> borrow T
// lies, by its body, in the parameter the declaration names. Until
// part 3 removes the word, the two exist side by side and must say the
// same.
func TestLiesAgreeWithWritten(t *testing.T) {
	if testing.Short() {
		t.Skip("checks all of std")
	}
	info, _ := stdCaps(t)
	var declared, agree int
	var wrong []string
	undeclared := 0
	seen := map[*types.Func]bool{}
	for _, fn := range info.Funcs {
		if fn == nil || seen[fn] || fn.Sig == nil || fn.Decl == nil || fn.Decl.Body == nil {
			continue
		}
		seen[fn] = true
		sig := fn.Sig
		if sig.Result == nil || !types.IsValue(sig.Result) || types.IsTrivial(sig.Result) || isView(sig.Result) || types.IsArenaView(sig.Result) || sig.ResultMut {
			continue
		}
		in, lies := info.Lies[fn]
		if !sig.ResultBorrow {
			if lies {
				undeclared++
			}
			continue
		}
		declared++
		if lies && in.Param == sig.From {
			agree++
			continue
		}
		where := fn.Decl.At.String()
		if lies {
			wrong = append(wrong, where+": "+fn.Name()+" is declared from "+sig.From+" and lies in "+in.Param)
		} else {
			wrong = append(wrong, where+": "+fn.Name()+" is declared from "+sig.From+" and its returns give a value of its own")
		}
	}
	sort.Strings(wrong)
	t.Logf("std: %d value results declared borrowed, %d agree; %d more lie in a parameter with nothing written", declared, agree, undeclared)
	if len(wrong) != 0 {
		t.Errorf("%d declared borrowed results the inference does not find:\n%s", len(wrong), strings.Join(wrong, "\n"))
	}
}
