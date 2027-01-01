package cgen

import (
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
)

// TestConstConversions: the checker's facts about constant expressions
// built from conversions, casts, negation and the integer operators
// agree with the value the program computes at run time, on both
// backends (#2490's generated test). A wrapping conversion of a constant
// read as the constant itself proved a[i8.truncate(130) as int] in range
// and read a[-126] (#2490), and counted i8.truncate(200) as u64 as a
// conversion that cannot trap (#2489); this holds every such shape the
// generator makes, not the rows found one at a time.
//
// The generator writes integer expressions over edge literals: the three
// conversions (x as T, T.truncate(x), T.saturate(x)) to each integer
// type, unary minus, the operators + - * << >> / %, and the wrapping and
// saturating forms of add, sub and mul, at depth 1 and 2. A Go oracle
// gives each its value, or the operation that traps. Each expression is
// written twice: with its literals (the constant path, which the checker
// folds and proves) and with each literal passed through a function (the
// run-time path, which nothing proves). Then:
//   - an expression the oracle evaluates is accepted by the checker;
//   - on both backends, the constant path, the run-time path and a
//     package-level initialiser of it (which the compiler may compute
//     itself, Info.Values) print the oracle's value;
//   - for one of type int indexing a [256]u8, an index the checker put
//     in Info.InBounds is in range, and reads its own element;
//   - for one the oracle says traps, the checker refuses it, or the
//     operation that traps is not in Info.SafeOps, and an index of it
//     not in Info.InBounds: its check stays.
//
// The same holds for i128 and u128 and for floats (#2490's next box,
// constconv_wide_test.go): a 128-bit value is printed as its two 64-bit
// halves, and a float as its bits, a NaN as all ones.
//
// Each group is a program of its own, the integers' and the 128-bit
// integers' and floats': the LLVM backend's generation of one program
// grows faster than its functions (30 s for the integers' 8,203
// expressions, 115 s for the two groups' 15,944 in one).
func TestConstConversions(t *testing.T) {
	needCC(t)
	t.Parallel()
	short := testing.Short()
	for _, g := range []struct {
		name  string
		cases []ccase
	}{
		{"int", constIntCases(short)},
		{"wide", append(constWideCases(short), constFloatCases(short)...)},
	} {
		t.Run(g.name, func(t *testing.T) {
			t.Parallel()
			constRun(t, g.cases)
		})
	}
}

// constRun checks, builds and runs cases, as TestConstConversions says.
func constRun(t *testing.T, cases []ccase) {
	known := constKnown()
	for _, k := range known {
		k.hits, k.spare = map[string]int{}, map[string]int{}
	}
	// noInit are the cases a class says trap at start-up where they
	// should not: no initialiser is written for them, which would stop
	// the program before any print, and their third column prints the
	// constant path.
	noInit := func(e *cexpr) bool {
		for _, k := range known {
			if k.initTraps && k.shape(e, "check") {
				return true
			}
		}
		return false
	}
	start := time.Now()
	phase := func(what string) { t.Logf("%s: %.1fs", what, time.Since(start).Seconds()) }
	var ok, traps, refusals int
	for _, c := range cases {
		switch {
		case c.e.refuse != "":
			refusals++
		case c.e.trap != nil:
			traps++
		default:
			ok++
		}
	}
	t.Logf("%d expressions: %d the oracle evaluates, %d that trap, %d constants that do not fit", len(cases), ok, traps, refusals)

	// Check, and drop what the checker refuses: allowed for an
	// expression that traps, an error for one that does not.
	keep, keepProbe := make([]bool, len(cases)), make([]bool, len(cases))
	for i := range keep {
		keep[i], keepProbe[i] = true, true
	}
	var info *checker.Info
	var src string
	var lines []constLine
	refused, probesRefused := 0, 0
	for round := 0; ; round++ {
		src, lines = constProgram(cases, keep, keepProbe, noInit)
		var errs []*checker.Error
		info, errs = checker.Check(checker.Config{StdRoot: "../../std"}, "constconv.dx", []byte(src))
		if len(errs) == 0 {
			break
		}
		if round == 3 {
			t.Fatalf("still refused after %d rounds: %v", round, errs[0])
		}
		for _, e := range errs {
			l := e.Pos.Line - 1
			if l < 0 || l >= len(lines) || lines[l].c < 0 {
				t.Fatalf("an error outside the expressions, the generator's: %v", e)
			}
			ln := lines[l]
			c := cases[ln.c]
			outside := c.probe && c.e.evaluates() && (c.e.v.Sign() < 0 || c.e.v.Cmp(big.NewInt(256)) >= 0)
			switch {
			case ln.role == 'r' || ln.role == 'q':
				t.Fatalf("the run-time path of %s is refused, the generator's: %v", c.e.a, e)
			case ln.role == 'p' && (outside || !c.e.evaluates()):
				// a[constant] past the end is an error: the index alone
				// goes, and the case still prints (rename's and syntax's
				// review).
				if keepProbe[ln.c] {
					probesRefused++
				}
				keepProbe[ln.c] = false
				continue
			case c.e.evaluates():
				held := false
				for _, k := range known {
					if k.refuses && k.shape(c.e, "check") {
						if keep[ln.c] {
							k.hits["check"]++
						}
						held = true
						break
					}
				}
				if !held {
					t.Errorf("%s: refused, though it is %s: %s", c.e.a, cwant(c.e), e.Msg)
				}
			}
			if keep[ln.c] {
				refused++
			}
			keep[ln.c] = false
		}
	}

	for i, c := range cases {
		if keep[i] && c.e.refuse != "" {
			t.Errorf("%s: accepted, though %s", c.e.a, c.e.refuse)
		}
	}

	phase("checked")

	// The initialisers of what traps, in a program of their own that is
	// checked and not run: each is refused, or left to start-up, never
	// computed by the compiler (eval.go's traps; syntax's review).
	var isrc strings.Builder
	var iline []int
	for _, tc := range callTypes {
		fmt.Fprintf(&isrc, "type R_%s = %s\nfn cid_%s(x: %s) -> %s => x\n", tc.name, tc.name, tc.name, tc.name, tc.name)
		iline = append(iline, -1, -1)
	}
	for i, c := range cases {
		if c.e.trap != nil {
			fmt.Fprintf(&isrc, "let k_%d: %s = cid_%s(%s)\n", i, c.e.t.name, c.e.t.name, c.e.a)
			iline = append(iline, i)
		}
	}
	isrc.WriteString("fn main() {\n}\n")
	iinfo, ierrs := checker.Check(checker.Config{StdRoot: "../../std"}, "constinit.dx", []byte(isrc.String()))
	irefused := map[int]bool{}
	for _, e := range ierrs {
		if l := e.Pos.Line - 1; l >= 0 && l < len(iline) && iline[l] >= 0 {
			irefused[iline[l]] = true
		} else {
			t.Fatalf("the initialisers' program: an error outside them: %v", e)
		}
	}
	if iinfo == nil {
		t.Fatalf("the initialisers' program was not checked: %v", ierrs)
	}
	var initsLeft int
	if iinfo != nil {
		for _, d := range iinfo.Decls[iinfo.Packages[len(iinfo.Packages)-1]] {
			vd, isVal := d.Decl.(*ast.ValueDecl)
			if !isVal || !strings.HasPrefix(vd.Name, "k_") || vd.Value == nil {
				continue
			}
			i, _ := strconv.Atoi(strings.TrimPrefix(vd.Name, "k_"))
			if irefused[i] {
				continue
			}
			initsLeft++
			if iinfo.Values[vd.Value] != nil {
				t.Errorf("let k: %s = %s: computed by the compiler, though it traps (%s)", cases[i].e.t.name, cases[i].e.a, cases[i].e.why)
			}
		}
	}
	t.Logf("initialisers of what traps: %d refused, %d left to start-up, none computed", len(irefused), initsLeft)

	// The facts, for what traps.
	fns := map[string]*ast.FuncDecl{}
	for _, p := range info.Packages {
		for _, d := range info.Decls[p] {
			if fd, isFn := d.Decl.(*ast.FuncDecl); isFn && d.Func != nil {
				fns[fd.Name] = fd
			}
		}
	}
	ret := func(name string) ast.Expr {
		fd := fns[name]
		if fd == nil || fd.Body == nil || len(fd.Body.Stmts) != 1 {
			t.Fatalf("no function %s with one statement", name)
		}
		r, isRet := fd.Body.Stmts[0].(*ast.ReturnStmt)
		if !isRet {
			t.Fatalf("%s: not a return", name)
		}
		return r.Value
	}
	var safeChecked, boundsChecked int
	for i, c := range cases {
		if !keep[i] {
			continue
		}
		if c.e.trap != nil {
			if n := constNode(c.e, ret(fmt.Sprintf("c_%d", i)), c.e.trap); n != nil {
				safeChecked++
				if info.SafeOps[n] {
					t.Errorf("%s: %s traps (%s), and the checker proved it cannot: Info.SafeOps holds it", c.e.a, c.e.trap.a, c.e.why)
				}
			} else {
				t.Errorf("%s: the trapping node %s is not found in the checker's tree", c.e.a, c.e.trap.a)
			}
		}
		if c.probe && keepProbe[i] && c.e.refuse == "" && (c.e.trap != nil || c.e.v.Sign() < 0 || c.e.v.Cmp(big.NewInt(256)) >= 0) {
			ix, isIx := unparenT(ret(fmt.Sprintf("p_%d", i))).(*ast.IndexExpr)
			if !isIx {
				t.Fatalf("p_%d: not an index", i)
			}
			boundsChecked++
			if info.InBounds[ix] {
				what := "traps"
				if c.e.trap == nil {
					what = "is " + c.e.v.String()
				}
				t.Errorf("a[%s] on a [256]u8: the index %s, and the checker proved it in range: Info.InBounds holds it", c.e.a, what)
			}
		}
	}
	values := 0
	for _, d := range info.Decls[info.Packages[len(info.Packages)-1]] {
		if vd, isVal := d.Decl.(*ast.ValueDecl); isVal && strings.HasPrefix(vd.Name, "k_") && vd.Value != nil && info.Values[vd.Value] != nil {
			values++
		}
	}
	run := 0
	for i, c := range cases {
		if keep[i] && c.e.evaluates() {
			run++
		}
	}
	t.Logf("refused: %d expressions, each one that traps or does not fit, and %d constant indexes out of range, their expressions kept; run for their values: %d; checked: %d trapping operations against Info.SafeOps, %d out-of-range indexes against Info.InBounds; initialisers computed by the compiler: %d", refused, probesRefused, run, safeChecked, boundsChecked, values)
	if t.Failed() {
		return
	}

	// Run, on both backends.
	want := map[string]string{}
	var order []string // the keys, as main prints them
	for i, c := range cases {
		if !keep[i] || !c.e.evaluates() {
			continue
		}
		v := cwant(c.e)
		want[strconv.Itoa(i)] = v + " " + v + " " + v
		order = append(order, strconv.Itoa(i))
		if c.probe && keepProbe[i] && c.e.v.Sign() >= 0 && c.e.v.Cmp(big.NewInt(256)) < 0 {
			want["p"+strconv.Itoa(i)] = v + " " + v
			order = append(order, "p"+strconv.Itoa(i))
		}
	}
	bins := map[string]string{}
	cc, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	phase("C generated")
	bins["c"] = compileC(t, cc)
	phase("C compiled")
	if _, err := exec.LookPath(clangPath()); err != nil {
		t.Log("no clang: the LLVM backend is not run")
	} else {
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		phase("IR generated")
		bins["llvm"] = compileLLVM(t, bc, ll)
		phase("IR compiled")
	}
	// lineClass and panicClass are the known class that holds a wrong
	// print of case i, or its panic, or nil.
	lineClass := func(i int, backend string, wrong []bool) *cknown {
		for _, k := range known {
			if k.holdsLine(cases[i].e, backend, wrong) {
				return k
			}
		}
		return nil
	}
	panicClass := func(i int, backend string, probe bool, msg string) *cknown {
		for _, k := range known {
			if k.holdsPanic(cases[i].e, backend, probe, msg) {
				return k
			}
		}
		return nil
	}
	for backend, bin := range bins {
		// A panic before any print is an initialiser's, at start-up: it
		// fails at once, not the run of every print after it (syntax's
		// review).
		probe := exec.Command(bin)
		probe.Env = append(os.Environ(), fmt.Sprintf("CONSTCONV_FROM=%d", len(order)))
		if o, err := probe.CombinedOutput(); err != nil {
			t.Errorf("%s backend: the program fails before any print, at start-up: %v\n%s", backend, err, o)
			continue
		}
		// Run from the first print; after a panic, name the case that
		// panicked and run again from the print after it, up to
		// maxPanics times, so that every case that fails is named.
		const maxPanics = 100
		var panics []string
		var out []byte
		seen, heldPanics := 0, 0
		for from := 0; from < len(order); {
			cmd := exec.Command(bin)
			cmd.Env = append(os.Environ(), fmt.Sprintf("CONSTCONV_FROM=%d", from))
			o, err := cmd.CombinedOutput()
			var last, panicked string
			at := from // the print that panicked
			for _, line := range strings.Split(string(o), "\n") {
				if strings.HasPrefix(line, "panic: ") {
					panicked = line
				} else if panicked == "" && line != "" && !strings.HasPrefix(line, "  at ") {
					last = line
					out = append(append(out, line...), '\n')
					key, _, _ := strings.Cut(line, " ")
					for j := at; j < len(order); j++ {
						if order[j] == key {
							at = j + 1
							break
						}
					}
				}
			}
			if err == nil {
				break
			}
			where := ""
			if at < len(order) {
				n, _ := strconv.Atoi(strings.TrimPrefix(order[at], "p"))
				where = fmt.Sprintf(" in case %s, %s (the oracle's %s)", order[at], cases[n].e.a, cwant(cases[n].e))
			}
			if m := regexp.MustCompile(`constconv\.dx:(\d+)`).FindStringSubmatch(string(o)); m != nil {
				if l, _ := strconv.Atoi(m[1]); l >= 1 && l <= len(lines) && lines[l-1].c >= 0 {
					ln := lines[l-1]
					where += fmt.Sprintf(", at %c_%d", ln.role, ln.c)
				}
			}
			if at < len(order) {
				n, _ := strconv.Atoi(strings.TrimPrefix(order[at], "p"))
				if k := panicClass(n, backend, strings.HasPrefix(order[at], "p"), panicked); k != nil {
					k.hits[backend]++
					heldPanics++
					from = at + 1
					continue
				}
			}
			panics = append(panics, fmt.Sprintf("%v after %q: %s%s", err, last, panicked, where))
			if len(panics) == maxPanics {
				break
			}
			from = at + 1
		}
		for _, p := range panics {
			t.Errorf("%s backend: %s", backend, p)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if line == "" {
				continue
			}
			key, got, _ := strings.Cut(line, " ")
			w, known := want[key]
			if !known {
				t.Errorf("%s backend: an unexpected line %q", backend, line)
				continue
			}
			seen++
			i, _ := strconv.Atoi(strings.TrimPrefix(key, "p"))
			gs, ws := strings.Fields(got), strings.Fields(w)
			wrong := make([]bool, len(ws))
			for j := range ws {
				wrong[j] = j >= len(gs) || gs[j] != ws[j]
			}
			if got != w && len(gs) == len(ws) {
				if k := lineClass(i, backend, wrong); k != nil {
					k.hits[backend]++
					continue
				}
			}
			if got == w {
				if k := lineClass(i, backend, wrong); k != nil {
					k.spare[backend]++
				}
			}
			if got != w {
				what := "constant, run-time and initialiser"
				if strings.HasPrefix(key, "p") {
					what = "a[constant] and a[run-time]"
				}
				t.Errorf("%s backend: %s: %s printed %q, want %q (the oracle's %s)", backend, cases[i].e.a, what, got, w, cwant(cases[i].e))
			}
		}
		// Every print is accounted for, printed or panicked (main's and
		// syntax's reviews): a print lost without a panic fails.
		t.Logf("%s backend: %d printed, %d panicked in a known class, %d panicked outside them, of %d", backend, seen, heldPanics, len(panics), len(want))
		if len(panics) < maxPanics && seen+heldPanics+len(panics) != len(want) {
			t.Errorf("%s backend: %d prints printed and %d panicked, want %d", backend, seen, heldPanics+len(panics), len(want))
		}
	}
	// Each known class still happens where its shape was run: a fix
	// deletes its class (constKnown), and does not leave it excusing
	// nothing.
	for _, k := range known {
		shaped := false
		for backend := range bins {
			for _, c := range cases {
				if c.e.evaluates() && k.shape(c.e, backend) {
					shaped = true
				}
			}
		}
		n, spare := 0, 0
		for _, h := range k.hits {
			n += h
		}
		for _, h := range k.spare {
			spare += h
		}
		if n > 0 || shaped {
			t.Logf("known failure %s, %d prints held (%v), %d of its shape printed right (%v): %s", k.issue, n, k.hits, spare, k.spare, k.what)
		}
		if shaped && n == 0 {
			t.Errorf("known failure %s no longer happens: every print of its shape is right; delete its class in constKnown (%s)", k.issue, k.what)
		}
	}
}

// unparenT strips parentheses.
func unparenT(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

// constNode is the node of the checker's tree e, parsed from g.a, that
// stands for the generator's node want. A call's arguments pair with
// the node's operands by position, which holds for the method forms,
// T.wrapping_add(x, y), whose receiver is the type and no argument
// (rename's review).
func constNode(g *cexpr, e ast.Expr, want *cexpr) ast.Expr {
	e = unparenT(e)
	if g == want {
		return e
	}
	var subs []ast.Expr
	switch x := e.(type) {
	case *ast.CallExpr:
		for _, a := range x.Args {
			subs = append(subs, a.Value)
		}
	case *ast.BinaryExpr:
		subs = []ast.Expr{x.X, x.Y}
	case *ast.UnaryExpr:
		subs = []ast.Expr{x.X}
	}
	if len(subs) != len(g.kids) {
		return nil
	}
	for i, k := range g.kids {
		if n := constNode(k, subs[i], want); n != nil {
			return n
		}
	}
	return nil
}

// cint is an integer type of the generator, or with float set a float
// type (constconv_wide_test.go).
type cint struct {
	name   string
	bits   uint
	signed bool
	float  bool
}

func (t *cint) min() *big.Int {
	if !t.signed {
		return big.NewInt(0)
	}
	return new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), t.bits-1))
}

func (t *cint) max() *big.Int {
	b := t.bits
	if t.signed {
		b--
	}
	return new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), b), big.NewInt(1))
}

func (t *cint) fits(v *big.Int) bool { return v.Cmp(t.min()) >= 0 && v.Cmp(t.max()) <= 0 }

func (t *cint) wrap(v *big.Int) *big.Int {
	m := new(big.Int).Lsh(big.NewInt(1), t.bits)
	r := new(big.Int).Mod(v, m)
	if t.signed && r.Cmp(t.max()) > 0 {
		r.Sub(r, m)
	}
	return r
}

func (t *cint) clamp(v *big.Int) *big.Int {
	if v.Cmp(t.min()) < 0 {
		return t.min()
	}
	if v.Cmp(t.max()) > 0 {
		return t.max()
	}
	return new(big.Int).Set(v)
}

var cints = []*cint{
	{"i8", 8, true, false}, {"i16", 16, true, false}, {"i32", 32, true, false}, {"i64", 64, true, false}, {"int", 64, true, false},
	{"u8", 8, false, false}, {"u16", 16, false, false}, {"u32", 32, false, false}, {"u64", 64, false, false},
}

var cintInt = cints[4]

// cnamed is each integer type's own named type, type R_T = T (SPEC
// §3.3): a conversion to it and back is a rename, which keeps the value
// and, since #2496, the facts the proofs read through it.
var cnamed = func() map[*cint]*cint {
	m := map[*cint]*cint{}
	for _, t := range cints {
		m[t] = &cint{"R_" + t.name, t.bits, t.signed, false}
	}
	return m
}()

// crename is x renamed to its type's named type and back, (x as R_T) as T.
func crename(x *cexpr) *cexpr { return cconv("as", x.t, cconv("as", cnamed[x.t], x)) }

// cexpr is a generated expression: a, its constant path; b, its
// run-time path; its type; and the oracle's value v, or trap, the node
// that traps first, and why.
type cexpr struct {
	a, b string
	t    *cint
	v    *big.Int
	trap *cexpr
	why  string
	kids []*cexpr
	// untyped marks a constant expression of literals alone, which the
	// language evaluates exactly and then fits to its type (SPEC §4.2):
	// refuse is set, and v nil, where it does not fit, which the checker
	// must refuse.
	untyped bool
	refuse  string
	// typedOff marks an untyped expression whose value the type's own
	// operation would not give, (-127) >> (8) on an i8 being -1 exactly
	// and a trap as an i8's shift: its run-time path is not compared.
	typedOff bool
	// f is the oracle's value of a float-typed expression, an f32's
	// widened, v being nil.
	f float64
	// form is a conversion's, as, truncate or saturate; typedLit marks a
	// literal made a T, (v as T) (the known failures read both,
	// constconv_wide_test.go).
	form     string
	typedLit bool
	// op is a binary operation's operator or method.
	op string
}

// evaluates says whether the oracle gives e a value.
func (e *cexpr) evaluates() bool { return e.trap == nil && e.refuse == "" }

// ccase is one expression, and whether it is also an index (probe).
type ccase struct {
	e     *cexpr
	probe bool
}

func clit(t *cint, v *big.Int) *cexpr {
	return &cexpr{a: v.String(), b: fmt.Sprintf("id_%s(%s)", t.name, v), t: t, v: v, untyped: true}
}

// clitT is a literal made a T, (v as T), so that an operation over it
// is the type's, wrapping or trapping, and not exact.
func clitT(t *cint, v *big.Int) *cexpr {
	return &cexpr{a: fmt.Sprintf("(%s as %s)", v, t.name), b: fmt.Sprintf("id_%s(%s)", t.name, v), t: t, v: v, typedLit: true}
}

// cexact sets an untyped expression's exact value, or its refusal
// where it does not fit its type.
func cexact(e *cexpr, v *big.Int, what string) *cexpr {
	e.untyped = true
	if !e.t.fits(v) {
		e.v, e.refuse = nil, fmt.Sprintf("the constant %s (%s) does not fit %s", v, what, e.t.name)
		return e
	}
	e.v = v
	return e
}

// cfail is a node that traps itself, its operands evaluated.
func cfail(e *cexpr, why string) *cexpr {
	e.v, e.trap, e.why = nil, e, why
	return e
}

// ctrapped passes on an operand's trap, or its refusal.
func ctrapped(e *cexpr) bool {
	for _, k := range e.kids {
		if k.refuse != "" {
			e.v, e.refuse = nil, k.refuse
			return true
		}
		if k.trap != nil {
			e.v, e.trap, e.why = nil, k.trap, k.why
			return true
		}
	}
	return false
}

func cconv(form string, t *cint, x *cexpr) *cexpr {
	e := &cexpr{t: t, kids: []*cexpr{x}, form: form}
	switch form {
	case "as":
		e.a, e.b = "("+x.a+") as "+t.name, "("+x.b+") as "+t.name
	default:
		e.a, e.b = t.name+"."+form+"("+x.a+")", t.name+"."+form+"("+x.b+")"
	}
	if ctrapped(e) {
		return e
	}
	switch form {
	case "as":
		if !t.fits(x.v) {
			return cfail(e, fmt.Sprintf("%s does not fit %s", x.v, t.name))
		}
		e.v = new(big.Int).Set(x.v)
	case "truncate":
		e.v = t.wrap(x.v)
	case "saturate":
		e.v = t.clamp(x.v)
	}
	return e
}

func cneg(x *cexpr) *cexpr {
	e := &cexpr{a: "-(" + x.a + ")", b: "-(" + x.b + ")", t: x.t, kids: []*cexpr{x}}
	if ctrapped(e) {
		return e
	}
	v := new(big.Int).Neg(x.v)
	if x.untyped {
		cexact(e, v, "-"+x.v.String())
		if e.evaluates() {
			tw := cneg(clitT(x.t, x.v))
			e.typedOff = !tw.evaluates() || tw.v.Cmp(e.v) != 0
		}
		return e
	}
	if !x.t.fits(v) {
		return cfail(e, fmt.Sprintf("-%s overflows %s", x.v, x.t.name))
	}
	e.v = v
	return e
}

// cops are the binary operations: an operator, or a method on the type.
var cops = []string{"+", "-", "*", "<<", ">>", "/", "%", "&", "|", "^", "wrapping_add", "wrapping_sub", "wrapping_mul", "saturating_add", "saturating_sub", "saturating_mul"}

func cbin(op string, x, y *cexpr) *cexpr {
	t := x.t
	e := &cexpr{t: t, kids: []*cexpr{x, y}, op: op}
	if strings.Contains(op, "_") {
		e.a = fmt.Sprintf("%s.%s(%s, %s)", t.name, op, x.a, y.a)
		e.b = fmt.Sprintf("%s.%s(%s, %s)", t.name, op, x.b, y.b)
	} else {
		e.a = fmt.Sprintf("(%s) %s (%s)", x.a, op, y.a)
		e.b = fmt.Sprintf("(%s) %s (%s)", x.b, op, y.b)
	}
	if ctrapped(e) {
		return e
	}
	a, b := x.v, y.v
	if x.untyped && y.untyped && !strings.Contains(op, "_") {
		defer func() {
			if e.evaluates() {
				tw := cbin(op, clitT(t, a), clitT(t, b))
				e.typedOff = !tw.evaluates() || tw.v.Cmp(e.v) != 0
			}
		}()
		// Exact, then fitted to the type (SPEC §4.2).
		what := fmt.Sprintf("%s %s %s", a, op, b)
		switch op {
		case "+":
			return cexact(e, new(big.Int).Add(a, b), what)
		case "-":
			return cexact(e, new(big.Int).Sub(a, b), what)
		case "*":
			return cexact(e, new(big.Int).Mul(a, b), what)
		case "&":
			return cexact(e, new(big.Int).And(a, b), what)
		case "|":
			return cexact(e, new(big.Int).Or(a, b), what)
		case "^":
			return cexact(e, new(big.Int).Xor(a, b), what)
		case "<<", ">>":
			// An untyped constant has no width: only a negative count,
			// or a value past the checker's 512 bits, is refused.
			if b.Sign() < 0 {
				e.refuse = fmt.Sprintf("a constant shift by %s", b)
				return e
			}
			if op == ">>" {
				n := uint(1 << 20)
				if b.IsInt64() && b.Int64() < int64(n) {
					n = uint(b.Int64())
				}
				return cexact(e, new(big.Int).Rsh(a, n), what)
			}
			if b.Cmp(big.NewInt(600)) > 0 {
				e.refuse = fmt.Sprintf("a constant shift by %s, past 512 bits", b)
				return e
			}
			r := new(big.Int).Lsh(a, uint(b.Int64()))
			if r.BitLen() > 512 {
				e.refuse = fmt.Sprintf("the constant %s, past 512 bits", what)
				return e
			}
			return cexact(e, r, what)
		default:
			if b.Sign() == 0 {
				e.refuse = "a constant division by zero"
				return e
			}
			if op == "/" {
				return cexact(e, new(big.Int).Quo(a, b), what)
			}
			return cexact(e, new(big.Int).Rem(a, b), what)
		}
	}
	exact := func(op byte) *big.Int {
		switch op {
		case '+':
			return new(big.Int).Add(a, b)
		case '-':
			return new(big.Int).Sub(a, b)
		}
		return new(big.Int).Mul(a, b)
	}
	switch op {
	case "+", "-", "*":
		v := exact(op[0])
		if !t.fits(v) {
			return cfail(e, fmt.Sprintf("%s %s %s overflows %s", a, op, b, t.name))
		}
		e.v = v
	case "&", "|", "^":
		// Two's complement on both sides, as big.Int's are: the result
		// of two Ts is a T.
		switch op {
		case "&":
			e.v = new(big.Int).And(a, b)
		case "|":
			e.v = new(big.Int).Or(a, b)
		default:
			e.v = new(big.Int).Xor(a, b)
		}
	case "wrapping_add", "wrapping_sub", "wrapping_mul":
		e.v = t.wrap(exact(map[string]byte{"wrapping_add": '+', "wrapping_sub": '-', "wrapping_mul": '*'}[op]))
	case "saturating_add", "saturating_sub", "saturating_mul":
		e.v = t.clamp(exact(map[string]byte{"saturating_add": '+', "saturating_sub": '-', "saturating_mul": '*'}[op]))
	case "<<", ">>":
		if b.Sign() < 0 || b.Cmp(big.NewInt(int64(t.bits))) >= 0 {
			return cfail(e, fmt.Sprintf("a shift by %s of a %s", b, t.name))
		}
		n := uint(b.Int64())
		if op == "<<" {
			e.v = t.wrap(new(big.Int).Lsh(a, n))
		} else {
			e.v = new(big.Int).Rsh(a, n) // floor, as a signed >> is
		}
	case "/", "%":
		if b.Sign() == 0 {
			return cfail(e, "a division by zero")
		}
		if op == "/" && t.signed && a.Cmp(t.min()) == 0 && b.Cmp(big.NewInt(-1)) == 0 {
			// T.min % -1 is 0 (SPEC §4.3, dx_rem_); only / traps.
			return cfail(e, fmt.Sprintf("%s's minimum / minus one", t.name))
		}
		if op == "/" {
			e.v = new(big.Int).Quo(a, b)
		} else {
			e.v = new(big.Int).Rem(a, b)
		}
	}
	return e
}

// clits are the edge literals a conversion takes, an int's.
func clits() []*big.Int {
	var out []*big.Int
	for _, s := range []string{"0", "1", "2", "126", "127", "128", "129", "130", "200", "255", "256", "257",
		"32767", "32768", "65535", "65536", "70000", "2147483647", "2147483648", "4294967295", "4294967296", "9223372036854775807"} {
		v, _ := new(big.Int).SetString(s, 10)
		out = append(out, v)
		if v.Sign() != 0 {
			out = append(out, new(big.Int).Neg(v))
		}
	}
	return out
}

// cedges are a type's operand literals: its ends and the small values
// and widths a shift or a division turns on.
func cedges(t *cint) []*big.Int {
	var out []*big.Int
	add := func(v *big.Int) {
		if !t.fits(v) {
			return
		}
		for _, o := range out {
			if o.Cmp(v) == 0 {
				return
			}
		}
		out = append(out, v)
	}
	add(t.min())
	add(new(big.Int).Add(t.min(), big.NewInt(1)))
	for _, n := range []int64{-2, -1, 0, 1, 2, 3, 7, int64(t.bits) - 1, int64(t.bits)} {
		add(big.NewInt(n))
	}
	add(new(big.Int).Sub(t.max(), big.NewInt(1)))
	add(t.max())
	return out
}

// constIntCases are the integers' expressions up to 64 bits: the
// conversions at depth 1 in full, the operations and depth 2 by a fixed
// sequence.
func constIntCases(short bool) []ccase {
	var out []ccase
	add := func(e *cexpr) { out = append(out, ccase{e: e, probe: e.t == cintInt}) }
	forms := []string{"as", "truncate", "saturate"}
	lits := clits()
	for _, f := range forms {
		for _, t := range cints {
			for _, v := range lits {
				add(cconv(f, t, clit(cintInt, v)))
			}
		}
	}
	var seed uint64 = 2490
	next := func(n int) int {
		seed = seed*6364136223846793005 + 1442695040888963407
		return int((seed >> 33) % uint64(n))
	}
	for _, t := range cints {
		edges := cedges(t)
		for _, op := range cops {
			for k := 0; k < 12; k++ {
				x, y := edges[next(len(edges))], edges[next(len(edges))]
				add(cbin(op, clit(t, x), clit(t, y)))   // exact, as a constant
				add(cbin(op, clitT(t, x), clitT(t, y))) // the type's
			}
		}
		if t.signed {
			for _, v := range edges {
				add(cneg(clit(t, v)))
				add(cneg(clitT(t, v)))
			}
			// T.min / -1 traps and T.min % -1 is 0, written as rows and
			// not left to the draw (rename's review).
			for _, op := range []string{"/", "%"} {
				add(cbin(op, clit(t, t.min()), clit(t, big.NewInt(-1))))
				add(cbin(op, clitT(t, t.min()), clitT(t, big.NewInt(-1))))
			}
		}
	}
	if short {
		return out
	}
	// Depth 2: a conversion of a conversion, of an operation or of a
	// negation; an operation over one of those; an index through as int.
	inner := func() *cexpr {
		switch next(3) {
		case 0:
			return cconv(forms[next(3)], cints[next(len(cints))], clit(cintInt, lits[next(len(lits))]))
		case 1:
			t := cints[next(len(cints))]
			e := cedges(t)
			return cbin(cops[next(len(cops))], clitT(t, e[next(len(e))]), clitT(t, e[next(len(e))]))
		}
		t := cints[next(4)] // a signed type
		return cneg(cconv("truncate", t, clit(cintInt, lits[next(len(lits))])))
	}
	for k := 0; k < 1500; k++ {
		switch next(3) {
		case 0:
			add(cconv(forms[next(3)], cints[next(len(cints))], inner()))
		case 1:
			x := inner()
			e := cedges(x.t)
			if next(2) == 0 {
				add(cbin(cops[next(len(cops))], x, clitT(x.t, e[next(len(e))])))
			} else {
				add(cbin(cops[next(len(cops))], clitT(x.t, e[next(len(e))]), x))
			}
		default:
			add(cconv("as", cintInt, inner()))
		}
	}
	// The masks as a grid, so that each proof rule they meet is held by
	// many cases, not one (the leader's review): for each type, a mask one
	// below the width and at it, around each conversion of a spread of
	// literals, as a shift's count; and for an index, int masks of 255 and
	// 256.
	spread := []*big.Int{big.NewInt(-1), big.NewInt(7), big.NewInt(8), big.NewInt(16), big.NewInt(31), big.NewInt(32), big.NewInt(63), big.NewInt(64), big.NewInt(255), big.NewInt(256)}
	for _, t := range cints {
		for _, c := range []int64{int64(t.bits) - 1, int64(t.bits)} {
			for _, f := range forms {
				for _, v := range spread {
					count := cbin("&", cconv(f, t, clit(cintInt, v)), clitT(t, big.NewInt(c)))
					add(cbin("<<", clitT(t, big.NewInt(1)), count))
					add(cbin(">>", clitT(t, t.max()), count))
				}
			}
		}
	}
	for _, c := range []int64{255, 256} {
		for _, f := range forms {
			for _, v := range lits {
				add(cbin("&", cconv(f, cintInt, clit(cintInt, v)), clitT(cintInt, big.NewInt(c))))
			}
		}
	}
	// A rename to a type's named type and back (#2496): the value kept,
	// and so the facts; a truncate inside one wraps all the same.
	for k := 0; k < 300; k++ {
		x := cconv(forms[next(3)], cints[next(len(cints))], clit(cintInt, lits[next(len(lits))]))
		switch next(3) {
		case 0:
			add(cconv("as", cintInt, crename(x)))
		case 1:
			e := cedges(x.t)
			add(cbin(cops[next(len(cops))], crename(x), clitT(x.t, e[next(len(e))])))
		default:
			add(crename(cconv("as", cintInt, x)))
		}
	}
	// A mask around a conversion, the proofs' rule for an index, i & c,
	// and for a shift count, n & c (syntax's review): an index through
	// as int, and a shift whose count is one.
	for k := 0; k < 300; k++ {
		t := cints[next(len(cints))]
		e := cedges(t)
		masked := cbin("&", cconv(forms[next(3)], t, clit(cintInt, lits[next(len(lits))])), clitT(t, e[next(len(e))]))
		if next(2) == 0 {
			add(cconv("as", cintInt, masked))
		} else {
			add(cbin([]string{"<<", ">>"}[next(2)], clitT(t, e[next(len(e))]), masked))
		}
	}
	return out
}

// constLine is what a line of the program holds: case c's role, 'c'
// the constant path, 'r' the run-time path, 'k' the initialiser, 'p'
// and 'q' the index probes; c < 0 for the program's own lines.
type constLine struct {
	c    int
	role byte
}

// constProgram writes the kept cases as one program, a declaration a
// line.
func constProgram(cases []ccase, keep, keepProbe []bool, noInit func(*cexpr) bool) (string, []constLine) {
	var sb strings.Builder
	var lines []constLine
	w := func(c int, role byte, format string, args ...any) {
		fmt.Fprintf(&sb, format+"\n", args...)
		lines = append(lines, constLine{c, role})
	}
	w(-1, 0, `import "os"`)
	w(-1, 0, `import "strings"`)
	for _, t := range callTypes {
		w(-1, 0, "type R_%s = %s", t.name, t.name)
		w(-1, 0, "fn id_%s(x: %s) -> %s => x", t.name, t.name, t.name)
		w(-1, 0, "fn cid_%s(x: %s) -> %s => x", t.name, t.name, t.name)
	}
	// A float's bits, a NaN's all ones, which no other float's are: a
	// NaN's own bits are not what the language defines.
	for _, t := range cfloats {
		w(-1, 0, "fn b_%s(x: %s) -> u%d {", t.name, t.name, t.bits)
		w(-1, 0, "    if x != x {")
		w(-1, 0, "        return %s", new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), t.bits), big.NewInt(1)))
		w(-1, 0, "    }")
		w(-1, 0, "    return %s.to_bits(x)", t.name)
		w(-1, 0, "}")
	}
	var main []string
	for i, c := range cases {
		if !keep[i] {
			continue
		}
		e := c.e
		w(i, 'c', "fn c_%d() -> %s => %s", i, e.t.name, e.a)
		if e.evaluates() {
			r := fmt.Sprintf("r_%d", i)
			if e.typedOff {
				r = fmt.Sprintf("c_%d", i) // its run-time path is the type's, which differs
			} else {
				w(i, 'r', "fn r_%d() -> %s => %s", i, e.t.name, e.b)
			}
			k := fmt.Sprintf("k_%d", i)
			if noInit(e) {
				k = fmt.Sprintf("c_%d()", i)
			} else {
				w(i, 'k', "let k_%d: %s = cid_%s(%s)", i, e.t.name, e.t.name, e.a)
			}
			main = append(main, fmt.Sprintf(`    if from <= %d { println(f"%d %s %s %s") }`, len(main), i, cshow(e.t, fmt.Sprintf("c_%d()", i)), cshow(e.t, r+"()"), cshow(e.t, k)))
		}
		if c.probe && keepProbe[i] {
			w(i, 'p', "fn p_%d(a: [256]u8) -> u8 => a[%s]", i, e.a)
			if e.evaluates() && e.v.Sign() >= 0 && e.v.Cmp(big.NewInt(256)) < 0 {
				q := fmt.Sprintf("q_%d", i)
				if e.typedOff {
					q = fmt.Sprintf("p_%d", i)
				} else {
					w(i, 'q', "fn q_%d(a: [256]u8) -> u8 => a[%s]", i, e.b)
				}
				main = append(main, fmt.Sprintf(`    if from <= %d { println(f"p%d {p_%d(a)} {%s(a)}") }`, len(main), i, i, q))
			}
		}
	}
	// main calls the prints in functions of 50 lines: one function of
	// thousands is a C compiler's worst case (250 s at -O2, against a
	// few in parts).
	var parts []string
	for k := 0; k < len(main); k += 50 {
		end := min(k+50, len(main))
		name := fmt.Sprintf("m_%d", k/50)
		parts = append(parts, name)
		w(-1, 0, "fn %s(a: [256]u8, from: int) {", name)
		for _, m := range main[k:end] {
			w(-1, 0, "%s", m)
		}
		w(-1, 0, "}")
	}
	// The first print to run, $CONSTCONV_FROM: after a panic the test
	// runs the program again from the print after the one that panicked,
	// so that every case that fails is named, not the first alone.
	w(-1, 0, "fn from_print() -> int {")
	w(-1, 0, `    if let Some(s) = os.env("CONSTCONV_FROM") {`)
	w(-1, 0, "        if let Some(n) = strings.parse_int(s) {")
	w(-1, 0, "            return n")
	w(-1, 0, "        }")
	w(-1, 0, "    }")
	w(-1, 0, "    return 0")
	w(-1, 0, "}")
	w(-1, 0, "fn main() {")
	w(-1, 0, "    let mut a = [256]u8{}")
	w(-1, 0, "    for j in 0..256 { a[j] = u8.truncate(j) }")
	w(-1, 0, "    let from = from_print()")
	for _, name := range parts {
		w(-1, 0, "    %s(a, from)", name)
	}
	w(-1, 0, "}")
	return sb.String(), lines
}
