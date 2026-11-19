package testrun

import (
	"bufio"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/aljunalang/internal/cover"
)

// profLine is one block of a profile, as the parser below reads it.
type profLine struct {
	file           string
	l0, c0, l1, c1 int
	stmts          int
	count          int
}

var profRE = regexp.MustCompile(`^(.+):([0-9]+)\.([0-9]+),([0-9]+)\.([0-9]+) ([0-9]+) ([0-9]+)$`)

// readProfile parses a profile on its own terms, not with the package
// under test: a mode line, then file:line.col,line.col statements count.
func readProfile(t *testing.T, path string) (mode string, lines []profLine) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		t.Fatalf("%s: an empty profile", path)
	}
	mode, ok := strings.CutPrefix(sc.Text(), "mode: ")
	if !ok {
		t.Fatalf("%s: the first line is %q, not a mode", path, sc.Text())
	}
	seen := map[string]bool{}
	for sc.Scan() {
		m := profRE.FindStringSubmatch(sc.Text())
		if m == nil {
			t.Fatalf("%s: not a block line: %q", path, sc.Text())
		}
		var n [6]int
		for i := range n {
			n[i], _ = strconv.Atoi(m[i+2])
		}
		l := profLine{m[1], n[0], n[1], n[2], n[3], n[4], n[5]}
		if l.l1 < l.l0 || (l.l1 == l.l0 && l.c1 <= l.c0) {
			t.Errorf("%s: a block that ends before it starts: %q", path, sc.Text())
		}
		key := fmt.Sprintf("%s:%d.%d,%d.%d", l.file, l.l0, l.c0, l.l1, l.c1)
		if seen[key] {
			t.Errorf("%s: the block %s is listed twice", path, key)
		}
		seen[key] = true
		lines = append(lines, l)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return mode, lines
}

var covComment = regexp.MustCompile(`// cov:((?: [+-][0-9]+)+)$`)

// wantBlocks reads the `cov:` comments of a fixture file: for each line,
// the blocks that start on it, in order, as "+N" (ran, N statements) or
// "-N" (did not run).
func wantBlocks(t *testing.T, path string) map[int][]string {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int][]string{}
	for i, line := range strings.Split(string(src), "\n") {
		if m := covComment.FindStringSubmatch(line); m != nil {
			want[i+1] = strings.Fields(m[1])
		} else if strings.Contains(line, "cov:") && strings.Contains(line, "//") && !strings.HasPrefix(strings.TrimSpace(line), "//") {
			t.Fatalf("%s:%d: a cov comment the test cannot read: %s", path, i+1, line)
		}
	}
	return want
}

// gotBlocks puts a profile's blocks of one file in the form of
// wantBlocks. In count mode a block that ran is "+N" whatever its count.
func gotBlocks(lines []profLine, file string) map[int][]string {
	sort.SliceStable(lines, func(i, j int) bool {
		return lines[i].l0 < lines[j].l0 || (lines[i].l0 == lines[j].l0 && lines[i].c0 < lines[j].c0)
	})
	got := map[int][]string{}
	for _, l := range lines {
		if l.file != file {
			continue
		}
		sign := "-"
		if l.count > 0 {
			sign = "+"
		}
		got[l.l0] = append(got[l.l0], sign+strconv.Itoa(l.stmts))
	}
	return got
}

func compareBlocks(t *testing.T, file string, got, want map[int][]string) {
	t.Helper()
	for line, w := range want {
		if g := strings.Join(got[line], " "); g != strings.Join(w, " ") {
			t.Errorf("%s:%d: blocks %q, want %q", file, line, g, strings.Join(w, " "))
		}
	}
	for line, g := range got {
		if _, ok := want[line]; !ok {
			t.Errorf("%s:%d: blocks %q where the fixture marks none", file, line, strings.Join(g, " "))
		}
	}
}

// runFixture runs the tests of testdata/cover/fix with coverage and
// returns the run's output and the profile's path.
func runFixture(t *testing.T, opts Options) (string, *Result, string) {
	t.Helper()
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	opts.StdRoot, opts.Timeout, opts.Cover = "../../std", 30*time.Second, true
	opts.CoverProfile = filepath.Join(t.TempDir(), "cover.out")
	var out strings.Builder
	res, err := Run(opts, "testdata/cover/fix", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	// One test panics, on purpose: its blocks are in the profile only
	// if a panic writes one.
	if res.Passed != 5 || res.Failed != 1 || !strings.Contains(out.String(), "FAIL panics") {
		t.Fatalf("want 5 passed and the test `panics` failed; got %d, %d:\n%s", res.Passed, res.Failed, out.String())
	}
	return out.String(), res, opts.CoverProfile
}

// TestCoverBlocks checks the blocks of the fixture exactly: which exist,
// how many statements each holds, and which ran. The fixture covers an
// if with and without an else, match arms, a loop that runs zero times,
// an early return, a closure never called, `or return`, `?`, a defer, a
// select, a spawned task, a function only a panicking test calls, and a
// generic function of another package.
func TestCoverBlocks(t *testing.T) {
	out, res, profile := runFixture(t, Options{})
	mode, lines := readProfile(t, profile)
	if mode != "set" {
		t.Errorf("mode %q, want set", mode)
	}
	want := wantBlocks(t, "testdata/cover/fix/fix.aj")
	if len(want) < 40 {
		t.Fatalf("only %d marked lines in the fixture", len(want))
	}
	for _, l := range lines {
		// Paths are relative to the module root; the test file, the
		// dependency and the standard library are not counted.
		if l.file != "fix/fix.aj" {
			t.Errorf("a block of %s in the profile of fix alone", l.file)
		}
		if l.count > 1 {
			t.Errorf("fix/fix.aj:%d: count %d in set mode", l.l0, l.count)
		}
	}
	compareBlocks(t, "fix/fix.aj", gotBlocks(lines, "fix/fix.aj"), want)

	// The figure on the summary line is the profile's.
	covered, total := 0, 0
	for _, l := range lines {
		total += l.stmts
		if l.count > 0 {
			covered += l.stmts
		}
	}
	figure := fmt.Sprintf("FAIL: 5 passed, 1 failed, coverage: %.1f%% of statements\n", 100*float64(covered)/float64(total))
	if !strings.HasSuffix(out, figure) {
		t.Errorf("the output does not end in %q:\n%s", figure, out)
	}
	if c, n := res.Coverage.Statements(); c != covered || n != total {
		t.Errorf("Result.Coverage has %d of %d statements, the profile %d of %d", c, n, covered, total)
	}
}

// TestCoverPkg checks -coverpkg: ./... adds the dependency, whose
// generic function has one set of counters for its two instances and
// whose uninstantiated one is listed as not run; a pattern that matches
// nothing is reported.
func TestCoverPkg(t *testing.T) {
	out, _, profile := runFixture(t, Options{CoverPkg: "./...,example.com/nowhere"})
	_, lines := readProfile(t, profile)
	for _, file := range []string{"fix/fix.aj", "dep/dep.aj"} {
		compareBlocks(t, file, gotBlocks(lines, file), wantBlocks(t, "testdata/cover/"+file))
	}
	for _, l := range lines {
		if l.file != "fix/fix.aj" && l.file != "dep/dep.aj" {
			t.Errorf("a block of %s under -coverpkg=./...", l.file)
		}
	}
	if !strings.Contains(out, "warning: -coverpkg: no package of this test matches example.com/nowhere") {
		t.Errorf("no warning for the pattern that matches nothing:\n%s", out)
	}
	if !strings.Contains(out, "of statements in ./...,example.com/nowhere\n") {
		t.Errorf("the figure does not say what it is of:\n%s", out)
	}

	// The dependency alone, by import path; and a standard package by name,
	// whose files are named by absolute path.
	_, _, profile = runFixture(t, Options{CoverPkg: "example.com/cover/dep,prelude"})
	_, lines = readProfile(t, profile)
	compareBlocks(t, "dep/dep.aj", gotBlocks(lines, "dep/dep.aj"), wantBlocks(t, "testdata/cover/dep/dep.aj"))
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	prelude := 0
	for _, l := range lines {
		switch {
		case l.file == "dep/dep.aj":
		case strings.HasPrefix(l.file, filepath.Join(std, "prelude")+string(filepath.Separator)):
			prelude++
		default:
			t.Errorf("a block of %s under -coverpkg=example.com/cover/dep,prelude", l.file)
		}
	}
	if prelude == 0 {
		t.Error("no block of the prelude in the profile")
	}
}

// TestCoverCount checks -covermode=count: the same blocks, with how
// many times each ran.
func TestCoverCount(t *testing.T) {
	_, _, profile := runFixture(t, Options{CoverCount: true})
	mode, lines := readProfile(t, profile)
	if mode != "count" {
		t.Errorf("mode %q, want count", mode)
	}
	compareBlocks(t, "fix/fix.aj", gotBlocks(lines, "fix/fix.aj"), wantBlocks(t, "testdata/cover/fix/fix.aj"))
	// tally is called once with two Adds: its loop body ran twice. digit
	// is called five times over the tests.
	counts := map[string]int{}
	src, err := os.ReadFile("testdata/cover/fix/fix.aj")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Split(string(src), "\n")
	for _, l := range lines {
		counts[strings.TrimSpace(strings.Split(text[l.l0-1], "//")[0])+"@"+strconv.Itoa(l.c0)] = l.count
	}
	for at, want := range map[string]int{"match op {@9": 2, "Add  => n += 1@21": 2, "return Some(int(s[0]) - 48)@5": 2} {
		if got, ok := counts[at]; !ok || got != want {
			t.Errorf("the block at %q ran %d times (found %v), want %d", at, got, ok, want)
		}
	}
}

// TestCoverReports checks the two reports on the fixture's profile: the
// functions add up to the total, and the page is well-formed, shows
// every source line and escapes it.
func TestCoverReports(t *testing.T) {
	_, res, profile := runFixture(t, Options{CoverPkg: "./..."})
	p, err := cover.ReadPath(profile)
	if err != nil {
		t.Fatal(err)
	}
	src := cover.DirSource("testdata/cover")
	funcs, err := cover.Funcs(p, src)
	if err != nil {
		t.Fatal(err)
	}
	covered, total := 0, 0
	byName := map[string]cover.FuncCoverage{}
	for _, f := range funcs {
		covered += f.Covered
		total += f.Total
		byName[f.Name] = f
	}
	if c, n := res.Coverage.Statements(); c != covered || n != total {
		t.Errorf("the functions add up to %d of %d statements, the profile to %d of %d", covered, total, c, n)
	}
	for name, want := range map[string][2]int{"sign": {2, 3}, "lazy": {3, 5}, "unused": {0, 1}, "largest": {3, 3}, "never": {0, 1}, "in_task": {5, 5}} {
		if f := byName[name]; f.Covered != want[0] || f.Total != want[1] {
			t.Errorf("%s: %d of %d statements, want %d of %d", name, f.Covered, f.Total, want[0], want[1])
		}
	}
	var report strings.Builder
	if err := cover.WriteFuncs(&report, p, src); err != nil {
		t.Fatal(err)
	}
	last := fmt.Sprintf("%.1f%%\n", 100*float64(covered)/float64(total))
	if !strings.Contains(report.String(), "fix/fix.aj:17:") || !strings.HasSuffix(report.String(), last) || !strings.Contains(report.String(), "total:") {
		t.Errorf("the function report lacks sign's line or a total of %s:\n%s", last, report.String())
	}

	var page strings.Builder
	if err := cover.WriteHTML(&page, p, src); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page.String(), "<script") {
		t.Error("the page carries a script")
	}
	// Read the page back as strict XML and collect what each <pre> says.
	dec := xml.NewDecoder(strings.NewReader(page.String()))
	dec.Strict = true
	var pres []string
	var text strings.Builder
	depth, skip := 0, 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("the page is not well-formed: %v", err)
		}
		switch x := tok.(type) {
		case xml.StartElement:
			if x.Name.Local == "pre" {
				depth = 1
				text.Reset()
			} else if depth > 0 {
				depth++
				for _, a := range x.Attr {
					if a.Name.Local == "class" && a.Value == "ln" {
						skip = depth
					}
				}
			}
		case xml.EndElement:
			if depth > 0 {
				if skip == depth {
					skip = 0
				}
				depth--
				if depth == 0 {
					pres = append(pres, text.String())
				}
			}
		case xml.CharData:
			if depth > 0 && skip == 0 {
				text.Write(x)
			}
		}
	}
	// Without the line numbers, the text of the page is the source.
	for i, file := range []string{"dep/dep.aj", "fix/fix.aj"} {
		want, err := os.ReadFile(filepath.Join("testdata/cover", file))
		if err != nil {
			t.Fatal(err)
		}
		if i >= len(pres) || pres[i] != string(want) {
			t.Errorf("the page does not show %s as it is", file)
		}
	}
	for _, want := range []string{`<span class="hit">return -1</span>`, `<span class="miss">return 1</span>`, `return &lt;-out or 0`, `s[0] &lt; &#39;0&#39;`} {
		if !strings.Contains(page.String(), want) {
			t.Errorf("the page lacks %s", want)
		}
	}
}

// TestCoverNoStatements checks a package with nothing to count.
func TestCoverNoStatements(t *testing.T) {
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	var out strings.Builder
	res, err := Run(Options{StdRoot: "../../std", Timeout: 30 * time.Second, Cover: true}, "testdata/failing", &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Coverage == nil || len(res.Coverage.Blocks) != 0 || !strings.Contains(out.String(), "coverage: [no statements]") {
		t.Errorf("a package of tests alone has something counted:\n%s", out.String())
	}
}

// TestCoverLLVM checks that the LLVM backend counts the blocks the C
// backend counts: the fixture's profile is the same file from either,
// whether a block ran and how many times, for the package alone and for
// every package of the module with the generic function of another.
func TestCoverLLVM(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang")
	}
	for _, c := range []struct {
		name string
		opts Options
	}{
		{"set", Options{}},
		{"count", Options{CoverCount: true}},
		{"coverpkg", Options{CoverCount: true, CoverPkg: "./..."}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, cProfile := runFixture(t, c.opts)
			c.opts.Backend = "llvm"
			out, res, llProfile := runFixture(t, c.opts)
			want, err := os.ReadFile(cProfile)
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(llProfile)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Errorf("the profile of the LLVM backend differs from the C backend's.\n--- llvm ---\n%s--- c ---\n%s", got, want)
			}
			if covered, total := res.Coverage.Statements(); covered == 0 || covered == total {
				t.Errorf("the LLVM run covered %d of %d statements:\n%s", covered, total, out)
			}
		})
	}
}
