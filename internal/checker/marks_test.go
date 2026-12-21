package checker

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// TestRecheckRecordsTheSame checks every program under testdata/ok and
// testdata/err with each body checked twice, the first check undone as
// it is when a body learns a bound or a mode (rollback): the second
// check must leave in Info, for the nodes of the body, the marks the
// first left, and the same errors in the body. (An error of another
// declaration the first check reached, a package-level value, is said
// where that declaration is checked, and the program's errors are
// compared whole below.) A mark the first check set from
// outside the body, which the undoing would lose, and one the second
// check finds in a state the first changed, both show here. The bodies
// of the standard library the programs import are checked so too.
func TestRecheckRecordsTheSame(t *testing.T) {
	var files []string
	for _, dir := range []string{"testdata/ok", "testdata/err"} {
		fs, _ := filepath.Glob(dir + "/*.dx")
		files = append(files, fs...)
	}
	if len(files) < 100 {
		t.Fatalf("%d programs", len(files))
	}
	sem := make(chan bool, 4)
	for _, name := range files {
		name := name
		t.Run(filepath.Base(filepath.Dir(name))+"/"+filepath.Base(name), func(t *testing.T) {
			t.Parallel()
			sem <- true
			defer func() { <-sem }()
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			_, plain := Check(Config{StdRoot: stdRoot}, name, src)
			bodies, bad := 0, 0
			cfg := Config{StdRoot: stdRoot}
			cfg.recheck = func(fd *funcDecl, first, second []string) {
				bodies++
				if reflect.DeepEqual(first, second) || bad > 5 {
					return
				}
				bad++
				t.Errorf("%s (%s): a second check of the body records something else:\n%s", fd.decl.Name, fd.file, diffLines(first, second))
			}
			info, twice := Check(cfg, name, src)
			if bodies == 0 {
				t.Errorf("no body was checked twice")
			}
			// No let is left bound in place that its final check does
			// not keep a borrow (#608 step 15): InPlace is keyed by the
			// let's pattern, undone with the body's first check, and
			// written again by the second.
			for bp := range info.InPlace {
				if v := info.Defs[bp]; v == nil || !v.Borrowed {
					t.Errorf("%s at %s: in place, but its variable is no borrow after the second check", bp.Name, bp.At)
				}
			}
			if a, b := errorTexts(plain), errorTexts(twice); !reflect.DeepEqual(a, b) {
				t.Errorf("the program's errors differ when each body is checked twice:\n%s", diffLines(a, b))
			}
		})
	}
}

func errorTexts(errs []*Error) []string {
	var out []string
	for _, e := range errs {
		out = append(out, fmt.Sprintf("%s:%s: %s", filepath.Base(e.File), e.Pos, e.Msg))
	}
	return out
}

// diffLines lists the lines only one of a and b has.
func diffLines(a, b []string) string {
	in := func(xs []string) map[string]int {
		m := map[string]int{}
		for _, x := range xs {
			m[x]++
		}
		return m
	}
	ma, mb := in(a), in(b)
	var sb strings.Builder
	for _, x := range a {
		if mb[x] < ma[x] {
			sb.WriteString("  first only:  " + x + "\n")
		}
	}
	for _, x := range b {
		if ma[x] < mb[x] {
			sb.WriteString("  second only: " + x + "\n")
		}
	}
	return sb.String()
}

// TestNodeMaps holds the list of Info's maps that a body's check
// writes by syntax node, found by type (marks.go), to the ones a
// reader expects: a map that stopped being found would no longer be
// undone.
func TestNodeMaps(t *testing.T) {
	names := map[string]bool{}
	ti := reflect.TypeOf(Info{})
	for _, i := range nodeMaps {
		names[ti.Field(i).Name] = true
	}
	for _, want := range []string{"Types", "Borrowed", "ValueCopies", "ValueMoves", "Calls", "Defs", "Uses", "Selections", "Closures", "XlHeld", "XlTemps", "MatchDeref", "IfaceBoxes", "Boxes", "ForCopies", "Iters", "SafeOps", "InBounds", "PlaceReturns", "StructLits", "Patterns"} {
		if !names[want] {
			t.Errorf("Info.%s is not among the maps undone with a body's check", want)
		}
	}
	for i := 0; i < ti.NumField(); i++ {
		f := ti.Field(i)
		if f.Name == "AsmFuncArgs" {
			// Keyed by an item of a function written in assembly, which
			// has no statements to check twice, and written whenever
			// the function is checked (asmfunc.go).
			continue
		}
		if f.Type.Kind() == reflect.Map && strings.Contains(f.Type.Key().String(), "ast.") && !names[f.Name] {
			t.Errorf("Info.%s is keyed by %s, a syntax node, and is not undone with a body's check", f.Name, f.Type.Key())
		}
	}
}

// TestInPlaceUndoneWithItsBody shows that what a check decides of a let
// bound in place (Info.InPlace, #608 step 15) is undone with the rest of
// a body's first check, and written again from the second: a body is
// checked again after it learns a bound or a mode (rollback), and a let
// in place the first time and not the second, or the reverse, must not
// keep the first answer. clearMarks is rollback's undoing; settleInPlace
// is what a check ends with.
func TestInPlaceUndoneWithItsBody(t *testing.T) {
	src := `struct Big {
    a: int
    b: int
    c: int
    d: int
    e: int
}

fn read() -> int {
    let pts = [2]Big{ Big{ a: 1, b: 2, c: 3, d: 4, e: 5 }, Big{ a: 6, b: 7, c: 8, d: 9, e: 10 } }
    let p = pts[1]
    return p.a
}

fn main() {
    println(f"{read()}")
}
`
	info, errs := Check(Config{StdRoot: stdRoot}, "inplace.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatal(errs[0].Msg)
	}
	var body *ast.Block
	var let *ast.LetStmt
	for fd := range info.Funcs {
		if fd.Name == "read" {
			body = fd.Body
		}
	}
	if body == nil {
		t.Fatal("no read")
	}
	walkChildren(body, func(n any) bool {
		if s, ok := n.(*ast.LetStmt); ok {
			if bp, ok := s.Pattern.(*ast.BindPat); ok && bp.Name == "p" {
				let = s
			}
		}
		return true
	})
	bp := let.Pattern.(*ast.BindPat)
	if _, ok := info.InPlace[bp]; !ok {
		t.Fatal("p is not in place after the check")
	}
	c := &Checker{info: info, exitNamed: map[*types.Var]bool{}, capturedVars: map[*types.Var]bool{}}
	v := info.Defs[bp]
	fs := &funcState{lets: []*ast.LetStmt{let}}
	// In place the first time, not the second: a check that ends with p
	// no borrow deletes the entry, whatever an earlier one wrote.
	v.Borrowed = false
	c.settleInPlace(fs)
	if _, ok := info.InPlace[bp]; ok {
		t.Fatal("p is still in place after a check that made it a copy")
	}
	// And the reverse.
	v.Borrowed = true
	c.settleInPlace(fs)
	if _, ok := info.InPlace[bp]; !ok {
		t.Fatal("p is not in place after a check that keeps it a borrow")
	}
	// Before a second check, the first is undone with its body's marks
	// (rollback), the pattern's Defs among them: nothing of it is left
	// for the second check, or a backend, to read.
	c.clearMarks(body)
	if _, ok := info.InPlace[bp]; ok {
		t.Fatal("p is still in place after its body's check is undone")
	}
}
