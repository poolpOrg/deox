package cgen

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/types"
)

var (
	coverStore = regexp.MustCompile(`(?m)^\t*AJ_COV\([0-9]+\);\n`)
	coverTable = regexp.MustCompile(`(?s)\n/\* coverage: one counter per basic block \*/\n.*?\n__attribute__\(\(constructor\)\) static void aj_cov_init_\(void\) \{[^\n]*\n`)
	lineLine   = regexp.MustCompile(`(?m)^\t*#line [^\n]*\n`)
)

// TestCoverAddsOnly generates programs with and without coverage and
// checks that the counters are all a coverage build adds: a build
// without -cover mentions none, and taking the stores and the table out
// of a coverage unit leaves the plain unit byte for byte. So the
// generator's output without -cover is what it was before there was a
// -cover. The same holds over -g: a debug coverage unit with its line
// directives removed is the coverage unit.
func TestCoverAddsOnly(t *testing.T) {
	everything := func(*types.Package) bool { return true }
	for _, path := range []string{"../../examples/kv.aj", "../../examples/lisp.aj", "../../examples/md.aj", "../../examples/pipe.aj", "../checker/testdata/ok/panics.aj", "../checker/testdata/ok/statics.aj"} {
		t.Run(path, func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, path, src)
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			plain, err := GeneratePackages(info, false)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			for _, count := range []bool{false, true} {
				cov, err := GeneratePackagesCover(info, CoverOptions{Count: count, Package: everything}, false)
				if err != nil {
					t.Fatalf("generate with coverage: %v", err)
				}
				if len(cov) != len(plain) {
					t.Fatalf("%d units, %d with coverage", len(plain), len(cov))
				}
				stores := 0
				for i, u := range cov {
					if strings.Contains(plain[i].C, "aj_cov") || strings.Contains(plain[i].C, "AJ_COV") {
						t.Errorf("%s: the plain unit mentions coverage", u.Pkg.Path)
					}
					stores += len(coverStore.FindAllString(u.C, -1))
					stripped := coverTable.ReplaceAllString(coverStore.ReplaceAllString(u.C, ""), "")
					if stripped != plain[i].C {
						t.Errorf("%s: the coverage unit without its counters is not the plain unit%s", u.Pkg.Path, firstDifference(stripped, plain[i].C))
					}
					if strings.Contains(stripped, "AJ_COV") || strings.Contains(stripped, "aj_cov") {
						t.Errorf("%s: coverage text the test did not expect", u.Pkg.Path)
					}
				}
				if stores == 0 {
					t.Error("no counter is written anywhere")
				}
				debug, err := GeneratePackagesCover(info, CoverOptions{Count: count, Package: everything}, true)
				if err != nil {
					t.Fatalf("generate with coverage and lines: %v", err)
				}
				for i, u := range debug {
					if got := lineLine.ReplaceAllString(stripDebugNotes(u.C), ""); got != cov[i].C {
						t.Errorf("%s: the debug coverage unit without its directives is not the coverage unit%s", u.Pkg.Path, firstDifference(got, cov[i].C))
					}
				}
			}
			// A coverage build that instruments nothing is the plain build.
			none, err := GeneratePackagesCover(info, CoverOptions{Package: func(*types.Package) bool { return false }}, false)
			if err != nil {
				t.Fatalf("generate with coverage of nothing: %v", err)
			}
			for i, u := range none {
				if u.C != plain[i].C {
					t.Errorf("%s: a unit with nothing to count differs from the plain unit", u.Pkg.Path)
				}
			}
		})
	}
}

// firstDifference describes where two texts part, for a failure message.
func firstDifference(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) && i < len(bl); i++ {
		if al[i] != bl[i] {
			return "\nfirst difference at line " + strings.TrimSpace(al[i]) + "\nwant " + strings.TrimSpace(bl[i])
		}
	}
	return "\none is a prefix of the other"
}

// TestCoverOwnership checks which unit lists which blocks under separate
// compilation: a package's unit lists all of its own, run or not, and
// another unit lists a block of that package only when it holds a copy
// of its code, an instance of a generic function.
func TestCoverOwnership(t *testing.T) {
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Test: true}, "../testrun/testdata/cover/fix")
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	plan, err := newCoverPlan(info, CoverOptions{Package: func(p *types.Package) bool { return strings.HasPrefix(p.Path, "example.com/cover") }})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.files) != 2 {
		t.Fatalf("files %v: want dep.aj and fix.aj, and not the test file", plan.files)
	}
	perPkg := map[string]int{}
	for _, b := range plan.blocks {
		perPkg[b.pkg.Path]++
	}
	if perPkg["example.com/cover/dep"] != 5 || perPkg["example.com/cover/fix"] < 50 {
		t.Fatalf("blocks per package: %v", perPkg)
	}
	units, err := generatePackages(info, true, false, false, plan)
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile(`(?m)^\t\{ [0-9]+, [0-9]+, [0-9]+, [0-9]+, [0-9]+, [0-9]+ \},$`)
	for _, u := range units {
		rows := len(row.FindAllString(u.C, -1))
		switch u.Pkg.Path {
		case "example.com/cover/dep":
			if rows != 5 {
				t.Errorf("dep's unit lists %d blocks, want its own 5", rows)
			}
		case "example.com/cover/fix":
			// Its own, and the three of dep.largest, instantiated here.
			if rows != perPkg["example.com/cover/fix"]+3 {
				t.Errorf("fix's unit lists %d blocks, want its own %d and 3 of dep", rows, perPkg["example.com/cover/fix"])
			}
		default:
			if rows != 0 {
				t.Errorf("the unit of %s lists %d blocks", u.Pkg.Path, rows)
			}
		}
	}
}
