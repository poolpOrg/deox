package repl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/format"
)

func newSession(t *testing.T) *Session {
	t.Helper()
	root, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	return New(checker.Config{StdRoot: root}, t.TempDir())
}

// run feeds a session the lines of in and returns what it printed and
// the errors, a line each.
func run(t *testing.T, s *Session, in string) (string, string) {
	t.Helper()
	var out, errs strings.Builder
	Run(s, strings.NewReader(in), &out, &errs, false, nil)
	return out.String(), errs.String()
}

// TestSessions runs sessions and compares what each input prints, and
// the errors, at the input's own position.
func TestSessions(t *testing.T) {
	cases := []struct {
		name, in, out, errs string
	}{
		{"values and types", `import "math"
fn area(r: f64) -> f64 { return math.pi * r * r }
let a = area(2.0)
a / 4.0
let (n, ok) = (3, true)
`, "fn area(r: f64) -> f64\na: f64\nf64\nn: int\nok: bool\n", ""},
		{"a later input hides a name", `let x = 1
let x = "one"
x.len()
`, "x: int\nx: string\nsize\n", ""},
		{"one input cannot declare a name twice", `let y = 1; let y = 2
`, "", "[1]:1:16: y is already declared at [1]:1:5; rename one of them\n"},
		{"an expression is shown by borrow", `let xs = List[int]()
xs
xs
let ys = xs
xs
`, "xs: List[int]\nList[int]\nList[int]\nys: List[int]\n", "[5]:1:1: xs was moved at [4]:1 and cannot be used again; call xs.copy() at [4]:1 if both uses are needed\n"},
		{"a statement with no value shows nothing", `print("hi")
`, "", ""},
		{"an input with an error changes nothing", `let a = 1
let b = a + "s"
let b = 2
`, "a: int\nb: int\n", "[2]:1:11: mismatched types int and string; there are no implicit conversions, convert one side explicitly\n"},
		{"a continued input", `let mut xs = List[int]()
for i in 0..5 {
    xs.push(i * i)
}
xs.len()
`, "xs: List[int]\nsize\n", ""},
		{"an empty line ends an unfinished input", `let z = (1,

z
`, "", "[1]:1:12: expected expression, found the end of the input\n[2]:1:1: undefined: z\n"},
		{"a redefinition that still checks", `fn twice(n: int) -> int { return n * 2 }
let a = twice(3)
fn twice(n: int) -> int { return n + n }
`, "fn twice(n: int) -> int\na: int\nfn twice(n: int) -> int\n", ""},
		{"a redefinition that breaks an earlier input", `fn twice(n: int) -> int { return n * 2 }
let a = twice(3)
fn twice(n: string) -> string { return n }
twice(4)
`, "fn twice(n: int) -> int\na: int\nint\n", "[3]: twice cannot be redefined so, since an earlier input no longer checks with it: [2]:1:15: cannot use untyped int constant as string in argument n of twice; keep what the earlier inputs use, choose another name, or :reset\n"},
		{"fn main is refused", `fn main() {}
`, "", "[1]:1:1: fn main cannot be declared in a session: the session is main's body; enter its statements as inputs, or :save the session and add main to the file\n"},
		{"a function cannot see a session value", `let rate = 2.0
fn total(x: f64) -> f64 { return rate * x }
`, "rate: f64\n", "[2]:1:34: rate is a value of the session (input 1), which a function cannot see; take it as a parameter\n"},
		{"declarations and statements in one input", `struct P { x: int }; let p = P{ x: 1 }
`, "", "[1]: an input is declarations or statements, not both; enter each let as an input of its own, after the declarations\n"},
		{"types and enums", `struct Point { x: f64, y: f64 }
enum Shape { Dot, Disc(f64) }
let p = Point{ x: 1.0, y: 2.0 }
Shape.Disc(p.x)
`, "struct Point\nenum Shape\np: Point\nShape\n", ""},
		{":type keeps nothing", `let s = "abc"
:type s.len() + 1
:type nope
:type print(s)
s
`, "s: string\nsize\n()\nstring\n", "[2]:1:1: undefined: nope\n"},
		{"commands", `:frob
:save
`, "", ":frob is not a command; :help lists them\n:save takes the name of the file to write, such as :save session.dx\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, errs := run(t, newSession(t), c.in)
			if out != c.out {
				t.Errorf("printed\n%s\nwant\n%s", out, c.out)
			}
			if errs != c.errs {
				t.Errorf("errors\n%s\nwant\n%s", errs, c.errs)
			}
		})
	}
}

// TestSave checks that :save writes the session as a program that deox
// check accepts and deox fmt leaves alone, with a block for each input
// that hides a name and the shown expressions as comments.
func TestSave(t *testing.T) {
	s := newSession(t)
	file := filepath.Join(t.TempDir(), "session.dx")
	_, errs := run(t, s, `import "math"
fn area(r: f64) -> f64 { return math.pi * r * r }
let a = area(2.0)
a / 4.0
let a = "s"
print(a)
:save `+file+`
`)
	if errs != "" {
		t.Fatal(errs)
	}
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := `import "math"
fn area(r: f64) -> f64 { return math.pi * r * r }
fn main() -> Result[(), Error] {
    let a = area(2.0)
    // a / 4.0
    {
        let a = "s"
        print(a)
    }
    return Ok
}
`
	if string(src) != want {
		t.Errorf(":save wrote\n%s\nwant\n%s", src, want)
	}
	if f, err := format.Source(file, src); err != nil || string(f) != string(src) {
		t.Errorf("deox fmt changes the saved session (%v):\n%s", err, f)
	}
	root, _ := filepath.Abs("../../std")
	if _, cerrs := checker.Check(checker.Config{StdRoot: root}, file, src); len(cerrs) > 0 {
		t.Errorf("the saved session does not check: %v", cerrs[0])
	}
	if out, _ := run(t, s, ":list\n"); out != want {
		t.Errorf(":list printed\n%s\nwant\n%s", out, want)
	}
}

// TestReset checks that :reset forgets the session.
func TestReset(t *testing.T) {
	out, errs := run(t, newSession(t), "let a = 1\n:reset\na\n")
	if out != "a: int\n" || errs != "[1]:1:1: undefined: a\n" {
		t.Errorf("printed %q, errors %q", out, errs)
	}
}
