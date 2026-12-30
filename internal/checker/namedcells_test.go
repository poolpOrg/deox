package checker

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestNamedFnKernelCells is the table of what a named fn type and a named
// slice type change in the effects pass and in a kernel's parameters
// (#2153): every way a function value reaches a call under an effect,
// crossed with the fn type written plain and named, a C function pointer
// type plain and named, and each effect, and every kind of kernel
// parameter written plain and named, each cell a program of its own,
// checked.
//
// testdata/namedcells.golden holds two columns per cell: main, what the
// checker said at the merge base of #2153's change (written once and
// kept), and head, what it says now, which the test compares against.
// The test also holds the rule the change follows, so that nothing main
// refuses for its own reason is accepted through a name:
//   - an effect cell of a named fn type has the outcome of the same cell
//     of the plain type, the type's name read as what it names;
//   - no kernel cell main refuses is accepted, and a named parameter
//     has the secret refusal where the plain one has it.
//
// DEOX_NAMED_CELLS=head rewrites the head column from this checker,
// =main the main column (run in a tree with the old checker).
func TestNamedFnKernelCells(t *testing.T) {
	// In parallel (#2352): its golden is its own file, written once at its end; a Check shares no state (TestConcurrent).
	t.Parallel()
	const golden = "testdata/namedcells.golden"
	type cell struct{ table, kind, op string }
	var cells []cell
	progs := map[cell]string{}
	for _, k := range namedFnKinds {
		for _, e := range namedFnEffects {
			for _, o := range namedFnOps {
				if src, ok := namedFnProgram(k, e, o); ok {
					c := cell{"effect", k.name, e + "/" + o.name}
					cells = append(cells, c)
					progs[c] = src
				}
			}
		}
	}
	for _, k := range namedKernelParams {
		c := cell{"kernel", k.name, "param"}
		cells = append(cells, c)
		progs[c] = namedKernelPrelude + "@kernel\nfn k(i: int, p: " + k.typ + ") {\n    if i >= 0 {\n        return\n    }\n}\n\nfn main() {\n}\n"
	}
	got := map[cell]string{}
	for _, c := range cells {
		_, errs := Check(Config{StdRoot: stdRoot}, "cell.dx", []byte(progs[c]))
		got[c] = namedCellOutcome(errs)
	}
	type row struct{ main, head string }
	want := map[cell]row{}
	if data, err := os.ReadFile(golden); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			f := strings.Split(line, "|")
			if len(f) != 3 {
				t.Fatalf("%s: malformed line %q", golden, line)
			}
			k := strings.Fields(f[0])
			if len(k) != 3 {
				t.Fatalf("%s: malformed cell %q", golden, f[0])
			}
			want[cell{k[0], k[1], k[2]}] = row{strings.TrimSpace(f[1]), strings.TrimSpace(f[2])}
		}
	}
	if col := os.Getenv("DEOX_NAMED_CELLS"); col != "" {
		var b strings.Builder
		b.WriteString("# table kind op | main | head: TestNamedFnKernelCells (namedcells_test.go)\n")
		for _, c := range cells {
			r := want[c]
			switch col {
			case "main":
				r.main = got[c]
			case "head":
				r.head = got[c]
			default:
				t.Fatalf("DEOX_NAMED_CELLS=%s: want main or head", col)
			}
			fmt.Fprintf(&b, "%s %s %s | %s | %s\n", c.table, c.kind, c.op, r.main, r.head)
		}
		if err := os.WriteFile(golden, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	var changed []string
	for _, c := range cells {
		r, ok := want[c]
		if !ok {
			t.Errorf("%v: no row in %s", c, golden)
			continue
		}
		if got[c] != r.head {
			t.Errorf("%s %s %s: %s, the golden head column says %s\n%s", c.table, c.kind, c.op, got[c], r.head, progs[c])
		}
		if r.main != r.head {
			changed = append(changed, fmt.Sprintf("%s %s %s: %s -> %s", c.table, c.kind, c.op, r.main, r.head))
		}
	}
	// A plain form newly accepted is one the change means to accept.
	for _, c := range cells {
		r := want[c]
		if c.table != "effect" || r.main == "ok" || r.head != "ok" {
			continue
		}
		if c.kind != "plain" && c.kind != "cplain" && c.kind != "cdecl" {
			continue
		}
		op := c.op[strings.Index(c.op, "/")+1:]
		if why := namedPlainLoosened[c.kind+" "+op]; why == "" {
			t.Errorf("%s %s %s: main refuses it (%s) and the head accepts it, which namedPlainLoosened does not say why", c.table, c.kind, c.op, r.main)
		}
	}
	// The rule: a named fn type is checked as the type it names.
	for _, c := range cells {
		if c.table != "effect" {
			continue
		}
		var plain string
		switch c.kind {
		case "named":
			plain = "plain"
		case "cnamed":
			plain = "cplain"
		case "cdeclnamed":
			plain = "cdecl"
		default:
			continue
		}
		p := cell{c.table, plain, c.op}
		if _, ok := got[p]; !ok {
			t.Errorf("%s %s %s: no plain cell %s to hold it to", c.table, c.kind, c.op, plain)
			continue
		}
		if a, b := namedAsPlain(got[c]), got[p]; a != b {
			t.Errorf("%s %s %s: %s, and the plain form %s says %s: a name changes what the effects pass decides\n%s", c.table, c.kind, c.op, got[c], plain, b, progs[c])
		}
	}
	// The rule for kernels: nothing main refuses is accepted, and a
	// named parameter is refused for its secret where the plain one is.
	for _, k := range namedKernelParams {
		c := cell{"kernel", k.name, "param"}
		if r := want[c]; r.main != "ok" && got[c] == "ok" {
			t.Errorf("kernel %s: main refuses it (%s) and the head accepts it", k.name, r.main)
		}
		if k.plain == "" {
			continue
		}
		p := cell{"kernel", k.plain, "param"}
		if strings.Contains(got[p], "holds a secret") != strings.Contains(got[c], "holds a secret") {
			t.Errorf("kernel %s: %s, and the plain form %s says %s: the secret refusal is the plain form's", k.name, got[c], k.plain, got[p])
		}
	}
	sort.Strings(changed)
	for _, s := range changed {
		t.Log(s)
	}
}

// namedCellOutcome is a cell's outcome: ok, or each error at its line,
// up to the first ";", its numbers but the line's left out.
func namedCellOutcome(errs []*Error) string {
	if len(errs) == 0 {
		return "ok"
	}
	var out []string
	for _, e := range errs {
		msg := e.Msg
		if i := strings.Index(msg, ";"); i > 0 {
			msg = msg[:i]
		}
		msg = namedCellNum.ReplaceAllString(msg, "N")
		out = append(out, fmt.Sprintf("L%d %s", e.Pos.Line, strings.TrimSpace(msg)))
	}
	return strings.Join(out, " / ")
}

var namedCellNum = regexp.MustCompile(`\d+`)

// namedAsPlain is an outcome of a named fn type's cell with the type's
// name read as what it names, to compare with the plain form's.
func namedAsPlain(s string) string {
	// A C function pointer type is printed with its highest effect.
	s = strings.ReplaceAll(s, "converted to CQuiet", `converted to @realtime extern "c" fn(ffi.c_int) -> ffi.c_int`)
	s = strings.ReplaceAll(s, "CQuiet", `@noblock @noalloc @realtime @nopanic extern "c" fn(ffi.c_int) -> ffi.c_int`)
	s = strings.ReplaceAll(s, "CStep", `extern "c" fn(ffi.c_int) -> ffi.c_int`)
	return strings.ReplaceAll(s, "Step", "fn(int) -> int")
}

// namedPlainLoosened are the plain cells the change accepts that main
// refused, by kind and op, and why.
var namedPlainLoosened = map[string]string{
	"cdecl cfield": "the same, a field's value",
	"cdecl clocal": "a value of a C function pointer type passed to a transparent parameter keeps what its type declares, as a call of it does",
}

// A kind of fn type: how a parameter of it is written, the integer type
// it takes and gives, and whether it is a C function pointer, to which
// no closure is passed.
type namedFnKind struct {
	name, typ, num string
	c              bool
}

var namedFnKinds = []namedFnKind{
	{"plain", "fn(int) -> int", "int", false},
	{"named", "Step", "int", false},
	{"cplain", `extern "c" fn(ffi.c_int) -> ffi.c_int`, "ffi.c_int", true},
	{"cnamed", "CStep", "ffi.c_int", true},
	{"cdecl", `@noblock @noalloc @realtime @nopanic extern "c" fn(ffi.c_int) -> ffi.c_int`, "ffi.c_int", true},
	{"cdeclnamed", "CQuiet", "ffi.c_int", true},
}

var namedFnEffects = []string{"noblock", "noalloc", "realtime", "nopanic"}

// A way a function value reaches a call under an effect, written with K
// the fn type, N its integer type, E the effect, QUIET a closure that
// keeps every effect (it computes nothing that may overflow) and LOUD one that sleeps and allocates. use calls
// a borrowed parameter (transparent), fwd passes one on, keep returns
// an own one (handed over), eat calls and drops an own one; a local
// value of the type is called or passed.
type namedFnOp struct {
	name, src string
	closure   bool // passes a closure, which a C function pointer is not
}

var namedFnOps = []namedFnOp{
	{"call", "@E\nfn use(f: K, x: N) -> N => f(x)\n", false},
	{"quiet", "@E\nfn use(f: K, x: N) -> N => f(x)\n\n@E\nfn caller() -> N => use(QUIET, 1)\n", true},
	{"loud", "@E\nfn use(f: K, x: N) -> N => f(x)\n\n@E\nfn caller() -> N => use(LOUD, 1)\n", true},
	{"cfn", "@E\nfn use(f: K, x: N) -> N => f(x)\n\n@E\nfn caller() -> N => use(c_twice, 1)\n", false},
	{"forward", "@E\nfn use(f: K, x: N) -> N => f(x)\n\n@E\nfn fwd(f: K) -> N => use(f, 1)\n\n@E\nfn caller() -> N => fwd(QUIET)\n", true},
	{"forwardloud", "@E\nfn use(f: K, x: N) -> N => f(x)\n\n@E\nfn fwd(f: K) -> N => use(f, 1)\n\n@E\nfn caller() -> N => fwd(LOUD)\n", true},
	{"local", "@E\nfn use(f: K, x: N) -> N => f(x)\n\n@E\nfn caller() -> N {\n    let g: K = QUIET\n    return use(g, 1)\n}\n", true},
	{"calllocal", "@E\nfn caller() -> N {\n    let g: K = QUIET\n    return g(1)\n}\n", true},
	{"handquiet", "fn keep(f: K) -> K => f\n\n@E\nfn caller() -> K => keep(QUIET)\n", true},
	{"handloud", "fn keep(f: K) -> K => f\n\n@E\nfn caller() -> K => keep(LOUD)\n", true},
	{"cquiet", "@E\nfn use(f: K, x: N) -> N => f(x)\n\n@E\nfn caller() -> N => use(c_quiet, 1)\n", false},
	{"clocal", "@E\nfn use(f: K, x: N) -> N => f(x)\n\n@E\nfn caller() -> N {\n    let g: K = c_quiet\n    return use(g, 1)\n}\n", false},
	{"cfield", "struct Holder {\n    cb: K\n}\n\n@E\nfn use(f: K, x: N) -> N => f(x)\n\n@E\nfn caller(h: Holder) -> N => use(h.cb, 1)\n", false},
	{"eat", "@E\nfn eat(f: K) -> N {\n    let r = f(1)\n    drop(f)\n    return r\n}\n", false},
}

func namedFnProgram(k namedFnKind, effect string, o namedFnOp) (string, bool) {
	if k.c && o.closure {
		return "", false
	}
	if !k.c && (o.name == "cfn" || o.name == "cquiet" || o.name == "clocal" || o.name == "cfield") {
		return "", false
	}
	quiet := "fn(x: int) -> int => x"
	loud := "fn(x: int) -> int {\n    time.sleep(time.milliseconds(1))\n    return f\"{x}\".len()\n}"
	src := o.src
	if k.c {
		// A call through a C function pointer is written in unsafe.
		src = strings.ReplaceAll(src, "fn use(f: K, x: N) -> N => f(x)\n", "fn use(f: K, x: N) -> N {\n    let mut r: N = 0\n    unsafe {\n        r = f(x)\n    }\n    return r\n}\n")
		src = strings.ReplaceAll(src, "    let r = f(1)\n", "    let mut r: N = 0\n    unsafe {\n        r = f(1)\n    }\n")
	}
	src = strings.ReplaceAll(src, "QUIET", quiet)
	src = strings.ReplaceAll(src, "LOUD", loud)
	src = strings.ReplaceAll(src, "@E", "@"+effect)
	src = strings.ReplaceAll(src, "K", k.typ)
	src = strings.ReplaceAll(src, "N", k.num)
	return namedFnPrelude + src + "\nfn main() {\n}\n", true
}

const namedFnPrelude = `import "ffi"
import "time"

type Step = fn(int) -> int
type CStep = extern "c" fn(ffi.c_int) -> ffi.c_int
type CQuiet = @noblock @noalloc @realtime @nopanic extern "c" fn(ffi.c_int) -> ffi.c_int

extern "c" fn c_twice(x: ffi.c_int) -> ffi.c_int

@noblock @noalloc @realtime @nopanic
extern "c" fn c_quiet(x: ffi.c_int) -> ffi.c_int

`

// A kernel parameter's type, and for a named one the plain cell it is
// held to.
type namedKernelParam struct{ name, typ, plain string }

var namedKernelParams = []namedKernelParam{
	{"slice", "[]f32", ""},
	{"nslice", "Floats", "slice"},
	{"mutslice", "mut []f32", ""},
	{"nmutslice", "mut Floats", "mutslice"},
	{"cslice", "[]Pt", ""},
	{"ncslice", "Pts", "cslice"},
	{"strslice", "[]string", ""},
	{"nstrslice", "Strs", "strslice"},
	{"secretslice", "[]Secret[u32]", ""},
	{"nsecretslice", "Keys", "secretslice"},
	{"nmutsecretslice", "mut Keys", "secretslice"},
	{"secret", "Secret[u32]", ""},
	{"nsecret", "Key", "secret"},
	{"scalar", "f32", ""},
	{"nscalar", "Scale", "scalar"},
	{"array", "[4]f32", ""},
	{"narray", "Quad", "array"},
}

const namedKernelPrelude = `@c
struct Pt {
    x: f32
    y: f32
}

type Floats = []f32
type Pts = []Pt
type Strs = []string
type Keys = []Secret[u32]
type Key = Secret[u32]
type Quad = [4]f32
type Scale = f32

`
