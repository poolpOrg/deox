package checker

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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
			_, twice := Check(cfg, name, src)
			if bodies == 0 {
				t.Errorf("no body was checked twice")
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
