package checker

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// globalWants are values that take their type from the one written
// (#2330): what a let with that type is given, at package level as in a
// function.
var globalWants = []struct{ name, t, v string }{
	{"None", "Option[int]", "None"},
	{"Some", "Option[int]", "Some(1)"},
	{"None inside Some", "Option[Option[int]]", "Some(None)"},
	{"None in a tuple", "(Option[int], int)", "(None, 1)"},
	{"None in a list", "List[Option[int]]", "[None]"},
	{"an empty list", "List[int]", "[]"},
	{"an empty map, which says what it holds everywhere", "Map[string, int]", "[]{}"},
	{"an untyped integer at a named type", "Meters", "3"},
	{"an untyped float at f32", "f32", "1.5"},
	{"Ok", "Result[int, string]", "Ok(1)"},
	{"Err", "Result[int, string]", "Err(\"no\")"},
	{"a closure", "fn(int) -> int", "fn(y: int) -> int => y + 1"},
	{"a named function", "fn(int) -> int", "inc"},
}

const globalWantPrelude = `type Meters = int

fn inc(x: int) -> int => x + 1

`

// globalWantProgram is the let of one form, at package level or in a
// function, with mut or not, and a use of the value.
func globalWantProgram(t, v string, mut, global bool) string {
	kw := "let "
	if mut {
		kw = "let mut "
	}
	if global {
		return globalWantPrelude + kw + "x: " + t + " = " + v + "\n\nfn main() {\n    discard x\n}\n"
	}
	use := "    discard x\n"
	if mut {
		// A let mut that is never changed is refused on its own.
		use = "    x = " + v + "\n    discard x\n"
	}
	return globalWantPrelude + "fn main() {\n    " + kw + "x: " + t + " = " + v + "\n" + use + "}\n"
}

// TestGlobalWantedType: a package-level let takes its written type as a
// local does (#2330): None, an empty literal, an untyped number at a
// named type, Ok and Err, a closure and a named function at a written fn
// type. Each form, let and let mut, at package level, has what the same
// let in a function has, but for the package-level rules themselves.
// DEOX_GLOBAL_TABLE=1 prints the table.
func TestGlobalWantedType(t *testing.T) {
	// outcome is what the checker says; at package level, less the
	// rules of package-level values themselves, which a local has no
	// part of: a let mut holds what is trivially copyable, a value is
	// shareable.
	outcome := func(src string, global bool) string {
		_, errs := Check(Config{StdRoot: stdRoot}, "global.dx", []byte(src))
		var got []string
		said := map[string]bool{}
		for _, e := range errs {
			if global && (strings.HasPrefix(e.Msg, "package-level let mut x has type") || strings.HasPrefix(e.Msg, "package-level value x has type")) {
				continue
			}
			// A local let mut is given the value twice, by its let and
			// an assignment, which says the same thing twice.
			if !said[e.Msg] {
				said[e.Msg] = true
				got = append(got, e.Msg)
			}
		}
		if len(got) == 0 {
			return "ok"
		}
		return strings.Join(got, " | ")
	}
	var rows []string
	for _, f := range globalWants {
		for _, mut := range []bool{false, true} {
			kw := "let"
			if mut {
				kw = "let mut"
			}
			local := outcome(globalWantProgram(f.t, f.v, mut, false), false)
			global := outcome(globalWantProgram(f.t, f.v, mut, true), true)
			rows = append(rows, fmt.Sprintf("%-36s %-8s local: %-4s package: %s", f.name, kw, local, global))
			if global != local {
				t.Errorf("%s, %s: at package level %q, in a function %q\n%s", f.name, kw, global, local, globalWantProgram(f.t, f.v, mut, true))
			}
		}
	}
	if os.Getenv("DEOX_GLOBAL_TABLE") != "" {
		t.Logf("the table:\n%s", strings.Join(rows, "\n"))
	}
}

// TestGlobalUntypedNone: a package-level let of None with no type says
// what a local's says, that None's T cannot be inferred and the type is
// to be written, not that a T? is not shareable (#2330).
func TestGlobalUntypedNone(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"let x = None\n\nfn main() {\n    discard x\n}\n", "1:9: cannot infer the T of None here; annotate the variable, let x: T? = ..."},
		{"let mut x = None\n\nfn main() {\n    discard x\n}\n", "1:13: cannot infer the T of None here; annotate the variable, let mut x: T? = ..."},
	} {
		_, errs := Check(Config{StdRoot: stdRoot}, "none.dx", []byte(c.src))
		var got []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
		}
		if strings.Join(got, "\n") != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.src, got, c.want)
		}
	}
}
