package checker

import (
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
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
	// In parallel (#2352): a Check shares no state (TestConcurrent), and it sets none.
	t.Parallel()
	if testing.Short() {
		t.Skip("checks all of std")
	}
	info, _ := stdCaps(t)
	var declared, agree int
	var wrong []string
	undeclared, private := 0, 0
	var taken []string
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
				if !fn.Decl.Pub && len(fn.Decl.TypeParams) == 0 {
					private++
				}
			}
			continue
		}
		declared++
		if _, written := fn.Decl.Result.(*ast.BorrowType); !written {
			pkg := ""
			if fn.Pkg != nil {
				pkg = fn.Pkg.Path + " "
			}
			taken = append(taken, pkg+fn.Decl.At.String()+" "+fn.Name())
		}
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
	sort.Strings(taken)
	t.Logf("%d functions took the result their body says (parts 2b-i and 2b-ii):\n%s", len(taken), strings.Join(taken, "\n"))
	t.Logf("std: %d value results declared borrowed, %d agree; %d more lie in a parameter with nothing written, %d of them in functions that are not pub and not generic", declared, agree, undeclared, private)
	if len(wrong) != 0 {
		t.Errorf("%d declared borrowed results the inference does not find:\n%s", len(wrong), strings.Join(wrong, "\n"))
	}
}

// takenByName is, for each function of the program, the source its
// signature says its result lies in after the check: "" for none.
func takenByName(info *Info) map[string]string {
	out := map[string]string{}
	for _, fn := range info.Funcs {
		if fn == nil || fn.Sig == nil {
			continue
		}
		name := fn.Name()
		if fn.Sig.Recv != nil {
			if n, ok := derefNamed(fn.Sig.Recv.Type); ok {
				name = n.Obj.Name() + "." + name
			}
		}
		if fn.Sig.ResultBorrow {
			out[name] = fn.Sig.From
		} else {
			out[name] = ""
		}
	}
	return out
}

// TestLiesTaken: a function whose every use is a direct call by name
// takes the result its body says (part 2b-i); one that may be called
// where its result is read as owned keeps an owned result.
func TestLiesTaken(t *testing.T) {
	src := `struct Box {
    name: string
}

interface Named {
    fn label() -> string
}

fn (b: Box) title() -> string => b.name
fn (b: Box) label() -> string => b.name
fn (b: Box) add(o: Box) -> Box => b
fn by_value(b: Box) -> string => b.name
pub fn exported(b: Box) -> string => b.name
fn left(a: Box, b: Box, l: bool) -> string => if l { a.name } else { b.name }
fn ping(b: Box, n: int) -> string {
    if n == 0 { return b.name }
    return pong(b, n - 1)
}
fn pong(b: Box, n: int) -> string => ping(b, n)
fn through(b: Box) -> string => b.title()
fn in_fstring(b: Box) -> string => b.name
fn apply(f: fn(Box) -> string, b: Box) -> string => f(b)
fn (b: Box) pow(n: int) -> string => b.name
struct Res {
    name: string
}

fn (r: own Res) drop() => println("closed")

fn consumed(r: Res) -> string {
    let n = r.name
    drop(r)
    return n
}

fn main() {
    let b = Box{ name: "n" }
    let f = by_value
    println(f"{b.title()} {b.label()} {f(b)} {exported(b)} {left(b, b, true)} {ping(b, 2)} {through(b)} {consumed(Res{ name: "c" })}")
    println(f"{apply(in_fstring, b)} {b.pow(2)}")
    discard b.add(b)
}
`
	info, errs := checkSource(t, src)
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	got := takenByName(info)
	want := map[string]string{
		"Box.title":  "b", // a private accessor, only called
		"through":    "b", // a call that lies in its argument, read after the callee settled
		"Box.label":  "b", // an adapter stands for it where its result is read as owned (part 2b-ii)
		"Box.add":    "",  // an operator's hook (and a resource-free value: the whole receiver)
		"by_value":   "b", // an adapter stands for it where its result is read as owned (part 2b-ii)
		"exported":   "b", // an adapter stands for it where its result is read as owned (part 2b-ii)
		"left":       "",  // the arms of one if borrow two parameters
		"consumed":   "",  // r, a resource, is kept (dropped): gone when the function returns
		"in_fstring": "b", // an adapter stands for it where its result is read as owned (part 2b-ii)
		"Box.pow":    "",  // the hook of **
	}
	for name, from := range want {
		if g, ok := got[name]; !ok || g != from {
			t.Errorf("%s takes its result from %q, want %q", name, g, from)
		}
	}
	// ping and pong call each other: whichever is read before its body
	// settles keeps an owned result, so they cannot both lie.
	if got["ping"] != "" && got["pong"] != "" {
		t.Errorf("ping and pong, a cycle, both lie: %q and %q", got["ping"], got["pong"])
	}
}
