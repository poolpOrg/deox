package testrun

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// A report of Memcheck's on a marked secret: what it is, and the first
// frame of deoxlang source, innermost first, that it is in.
type ctReport struct {
	kind  string // "branch" or "address"
	where string // the .dx file and line, or "" when no frame is one
}

func (r ctReport) String() string { return r.kind + " at " + r.where }

var (
	vgTestLine = regexp.MustCompile(`^(?:ok  |FAIL) (\S+)`)
	vgFrame    = regexp.MustCompile(`==\d+==\s+(?:at|by) 0x[0-9A-F]+: .* \((\S+\.dx):(\d+)\)$`)
)

// ctValgrind runs the tests of the package at dir whose names match
// run, each under Memcheck, in TestCtValgrind's build: release, with
// lines, debug information and the marks of std/internal/ct compiled
// in. It returns the reports of each test, and the tests that failed.
func ctValgrind(t *testing.T, dir, run string, cflags ...string) (map[string][]ctReport, []string) {
	t.Helper()
	var out strings.Builder
	opts := Options{
		StdRoot: "../../std",
		Mode:    "release",
		CFlags:  append([]string{"-g", "-DDX_CT_VALGRIND"}, cflags...),
		Lines:   true,
		Run:     regexp.MustCompile(run),
		Verbose: true,
		Timeout: 10 * time.Minute,
		Exec:    []string{"valgrind", "-q", "--error-limit=no", "--num-callers=12", "--fullpath-after="},
	}
	res, err := Run(opts, dir, &out)
	if err != nil {
		t.Fatalf("%s: %v\n%s", dir, err, out.String())
	}
	reports := map[string][]ctReport{}
	var failed []string
	test, kind := "", ""
	for _, line := range strings.Split(out.String(), "\n") {
		if m := vgTestLine.FindStringSubmatch(line); m != nil {
			test, kind = m[1], ""
			if strings.HasPrefix(line, "FAIL") {
				failed = append(failed, test)
			}
			continue
		}
		switch {
		case strings.Contains(line, "Conditional jump or move depends on uninitialised value"):
			kind = "branch"
			reports[test] = append(reports[test], ctReport{kind: kind})
		case strings.Contains(line, "Use of uninitialised value of size"):
			kind = "address"
			reports[test] = append(reports[test], ctReport{kind: kind})
		case strings.Contains(line, "Uninitialised value was created"), strings.HasSuffix(strings.TrimSpace(line), "=="):
			kind = ""
		default:
			if m := vgFrame.FindStringSubmatch(line); m != nil && kind != "" {
				rs := reports[test]
				if rs[len(rs)-1].where == "" {
					rs[len(rs)-1].where = m[1] + ":" + m[2]
				}
			}
		}
	}
	if res.Passed+res.Failed == 0 {
		t.Fatalf("%s: no test matches %s", dir, run)
	}
	return reports, failed
}

// TestCtValgrind runs the memcheck_ tests of std/crypto under Valgrind's
// Memcheck (docs/assurance.md, the Valgrind run). Each test marks the
// secrets it hands a package undefined with std/internal/ct and what is
// public defined before it compares it; Memcheck then reports every
// branch and every address that depends on a secret, on the path the
// test takes, whether or not the package is written with Secret[T]. A
// report fails the test: in the package, it is a leak; in the test, a
// missing mark. Under -O2, as a program is built, since that is the
// code that runs; a conditional move is not reported, as it does not
// leak through the branch predictor.
//
// The instrument is held to its fixtures first: std/internal/ct's
// tests branch on a marked byte and index a table by one, and both must
// be reported, where a masked computation must not. subtle is also run
// built with -DDX_CT_NO_BARRIER, which lets the compiler turn its
// selections back into branches, and what is reported is logged: a
// compiler that keeps the arithmetic, or makes conditional moves, gives
// Memcheck nothing to see.
func TestCtValgrind(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the memcheck_ tests of std/crypto under valgrind")
	}
	if _, err := exec.LookPath("valgrind"); err != nil {
		t.Skip("no valgrind")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Run("fixtures", func(t *testing.T) {
		t.Parallel()
		reports, failed := ctValgrind(t, "../../std/internal/ct", ".")
		if len(failed) > 0 {
			t.Errorf("failed: %v", failed)
		}
		for test, want := range map[string]string{"leaks_by_branch": "branch", "leaks_by_index": "address"} {
			found := false
			for _, r := range reports[test] {
				found = found || r.kind == want && strings.HasSuffix(filepath.Dir(r.where), "internal/ct") && strings.Contains(r.where, "ct_test.dx:")
			}
			if !found {
				t.Errorf("%s: no %s reported in ct_test.dx: %v", test, want, reports[test])
			}
		}
		for _, test := range []string{"marks_change_no_value", "masked_is_quiet"} {
			if len(reports[test]) > 0 {
				t.Errorf("%s: %v, want no report", test, reports[test])
			}
		}
	})
	t.Run("no barrier", func(t *testing.T) {
		t.Parallel()
		reports, _ := ctValgrind(t, "../../std/crypto/subtle", "^memcheck_", "-DDX_CT_NO_BARRIER")
		found := false
		for _, r := range reports["memcheck_secret_forms"] {
			found = found || strings.HasSuffix(strings.SplitN(r.where, ":", 2)[0], "crypto/subtle/subtle.dx")
		}
		// gcc 13 at -O2 keeps the masks' arithmetic even without the
		// barriers (TestSecretNoBranch), and a conditional move is no
		// report: the fixtures above are what shows the run can fail.
		if found {
			t.Logf("subtle without its barriers is reported in subtle.dx: %v", reports["memcheck_secret_forms"])
		} else {
			t.Logf("this compiler makes no branch of subtle's masks even without the barriers: nothing to report")
		}
	})
	files, err := filepath.Glob("../../std/crypto/*/memcheck_test.dx")
	if err != nil || len(files) == 0 {
		t.Fatalf("no memcheck_test.dx under std/crypto: %v", err)
	}
	sort.Strings(files)
	for _, f := range files {
		dir := filepath.Dir(f)
		pkg := filepath.Base(dir)
		t.Run(pkg, func(t *testing.T) {
			if libs := needsLibrary[pkg]; len(libs) > 0 && !haveLibraries(libs) {
				t.Skipf("std/crypto/%s links lib%s, which this machine does not have", pkg, strings.Join(libs, " and lib"))
			}
			t.Parallel()
			reports, failed := ctValgrind(t, dir, "^memcheck_")
			if len(failed) > 0 {
				t.Errorf("failed: %v", failed)
			}
			var names []string
			for name := range reports {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				var b strings.Builder
				for _, r := range reports[name] {
					fmt.Fprintf(&b, "\n\t%s", r)
				}
				t.Errorf("%s: Memcheck reports a secret reaching a branch or an address:%s", name, b.String())
			}
		})
	}
}
