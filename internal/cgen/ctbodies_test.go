package cgen

import (
	"debug/dwarf"
	"debug/elf"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestCtBodies holds every timing test docs/threat-model.md names to
// the work it is named for (#1896): built as `deox test -ct` builds it,
// at -O2, with gcc and with clang, the test's code must still reach the
// function the table says it times, as a call or as code inlined into
// it. A C compiler deletes what a test computes and nothing reads, and
// the test then times the rest, and passes, timing nothing (mldsa's
// bounded test, whose `discard declassify(acc)` left an empty loop).
//
// It reads the object's DWARF: each function's calls (DW_TAG_call_site)
// and the functions inlined into it with code of their own
// (DW_TAG_inlined_subroutine with an address), walked from the test.
// The unit's debug description (DebugSection) gives each C
// function's source name. A body behind an entry (NAME_sb, a scrubbing
// one) is its function: the entry calls it through a pointer, which no
// call site names.
//
// What it proves: the named function's code is in what the test runs.
// Not that the function's work on the input is all there: what keeps
// that is the sink cgen writes into a @ct_test function (ctKeep), what
// it discards and its locals kept by an empty assembly statement.
func TestCtBodies(t *testing.T) {
	if testing.Short() {
		t.Skip("builds every std/crypto package's tests at -O2 with gcc and with clang")
	}
	var ccs []string
	for _, cc := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(cc); err == nil {
			ccs = append(ccs, cc)
		}
	}
	if len(ccs) == 0 {
		t.Skip("neither gcc nor clang is installed")
	}
	if runtime.GOOS != "linux" {
		t.Skip("reads an ELF object's DWARF")
	}
	// The proof that the test can fail: the fixture's timing tests,
	// whose work a C compiler deletes without the sink (a discarded pure
	// result; a key read into a local nothing reads after), reach what
	// they time with it and not without it, on both compilers.
	t.Run("fixture", func(t *testing.T) {
		info, errs := checker.CheckDir(checker.Config{StdRoot: filepath.Join("..", "..", "std"), Test: true}, "testdata/ctkeep")
		if len(errs) > 0 {
			t.Fatal(errs[0])
		}
		fixture := []ctBodyRow{{test: "fold_takes_the_same_time", fn: "fold"}, {test: "mix_takes_the_same_time", fn: "mix"}}
		for _, off := range []bool{false, true} {
			ctKeepOff = off
			c, err := GenerateTestsLines(info)
			ctKeepOff = false
			if err != nil {
				t.Fatal(err)
			}
			for _, cc := range ccs {
				graph, names := ctBodyGraph(t, cc, info, c)
				for _, r := range fixture {
					reached := graph.reaches(names.find("", r.test), names.find(r.recv, r.fn))
					switch {
					case !off && !reached:
						t.Errorf("%s, with the sink: %s does not reach %s", cc, r.test, r.name())
					case off && reached && r.fn == "fold":
						// fold is arithmetic alone, discarded: without
						// the sink, both compilers delete it whole.
						t.Errorf("%s, without the sink: %s reaches %s, which the compiler was to delete: the test cannot fail", cc, r.test, r.name())
					}
				}
			}
		}
	})
	rows := ctBodyRows(t)
	pkgs := make([]string, 0, len(rows))
	for p := range rows {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	for _, pkg := range pkgs {
		t.Run(pkg, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join("..", "..", "std", pkg)
			info, errs := checker.CheckDir(checker.Config{StdRoot: filepath.Join("..", "..", "std"), Test: true}, dir)
			if len(errs) > 0 {
				t.Fatalf("%s: %v", pkg, errs[0])
			}
			c, err := GenerateTestsLines(info)
			if err != nil {
				t.Fatal(err)
			}
			for _, cc := range ccs {
				graph, names := ctBodyGraph(t, cc, info, c)
				for _, r := range rows[pkg] {
					from := names.find("", r.test)
					if len(from) == 0 {
						t.Errorf("%s, %s: no function of the test %s in the object", pkg, cc, r.test)
						continue
					}
					to := names.find(r.recv, r.fn)
					if len(to) == 0 {
						t.Errorf("%s, %s: no function %s in the object, which docs/threat-model.md says %s times", pkg, cc, r.name(), r.test)
						continue
					}
					if !graph.reaches(from, to) {
						t.Errorf("%s, %s at -O2: %s's code does not reach %s, which docs/threat-model.md says it times: the compiler deleted the work, or the test does not call it", pkg, cc, r.test, r.name())
					}
				}
			}
		})
	}
}

// ctBodyRow is a timing test of docs/threat-model.md's tables and the
// function it times: fn, a method of recv when recv is not "".
type ctBodyRow struct{ test, recv, fn string }

func (r ctBodyRow) name() string {
	if r.recv != "" {
		return r.recv + "." + r.fn
	}
	return r.fn
}

// ctBodyRows reads both tables of docs/threat-model.md's promises of
// constant time, by package: the first's function, which each of its
// timing tests times, and the package table's Functions, one for each
// test in order.
func ctBodyRows(t *testing.T) map[string][]ctBodyRow {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("..", "..", "docs", "threat-model.md"))
	if err != nil {
		t.Fatal(err)
	}
	cell := regexp.MustCompile("`([^`]+)`")
	rows := map[string][]ctBodyRow{}
	testsCol, fnsCol, fnCol := -1, -1, -1
	for _, line := range strings.Split(string(text), "\n") {
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if strings.HasPrefix(line, "| Package |") {
			testsCol, fnsCol, fnCol = -1, -1, -1
			for i, c := range cells {
				switch strings.TrimSpace(c) {
				case "Timing tests":
					testsCol = i
				case "Functions":
					fnsCol = i
				case "Function":
					fnCol = i
				}
			}
			continue
		}
		if !strings.HasPrefix(line, "| `crypto/") || testsCol < 0 || testsCol >= len(cells) {
			continue
		}
		pkg := cell.FindStringSubmatch(cells[0])
		if pkg == nil {
			continue
		}
		tests := cell.FindAllStringSubmatch(cells[testsCol], -1)
		var fns [][]string
		switch {
		case fnsCol >= 0 && fnsCol < len(cells):
			fns = cell.FindAllStringSubmatch(cells[fnsCol], -1)
		case fnCol >= 0 && fnCol < len(cells):
			f := cell.FindStringSubmatch(cells[fnCol])
			for range tests {
				fns = append(fns, f)
			}
		}
		if len(fns) != len(tests) {
			t.Errorf("docs/threat-model.md: %s names %d timing tests and %d functions", pkg[1], len(tests), len(fns))
			continue
		}
		for i, m := range tests {
			recv, fn := "", fns[i][1]
			if j := strings.LastIndexByte(fn, '.'); j >= 0 {
				recv, fn = fn[:j], fn[j+1:]
			}
			rows[pkg[1]] = append(rows[pkg[1]], ctBodyRow{test: m[1], recv: recv, fn: fn})
		}
	}
	if len(rows) == 0 {
		t.Fatal("docs/threat-model.md: no table of timing tests read")
	}
	return rows
}

// ctBodyNames are a unit's C functions by source name, from its debug
// description.
type ctBodyNames map[string][]string

// find gives the C functions of the function name, a method of recv
// when recv is not "", of the package under test (main, in a test
// build), every instance of a generic one.
func (n ctBodyNames) find(recv, name string) []string {
	want := name
	if recv != "" {
		want = recv + "." + name
	}
	var out []string
	for src, cs := range n {
		if i := strings.IndexByte(src, '['); i >= 0 {
			src = src[:i]
		}
		if src == "main."+want || strings.HasSuffix(src, "/"+want) {
			out = append(out, cs...)
		}
	}
	return out
}

// ctBodyEdges are the functions each function's code reaches: those it
// calls, and those inlined into it with code, by C name.
type ctBodyEdges map[string]map[string]bool

// reaches says whether any of from reaches any of to.
func (g ctBodyEdges) reaches(from, to []string) bool {
	want := map[string]bool{}
	for _, t := range to {
		want[t] = true
	}
	seen := map[string]bool{}
	work := append([]string(nil), from...)
	for len(work) > 0 {
		f := work[len(work)-1]
		work = work[:len(work)-1]
		if seen[f] {
			continue
		}
		seen[f] = true
		if want[f] {
			return true
		}
		for c := range g[f] {
			work = append(work, c)
		}
	}
	return false
}

// ctBodyFunc is the C name a body behind an entry stands for: NAME_sb,
// NAME_np and NAME_fx are NAME's.
func ctBodyFunc(name string) string {
	for _, s := range []string{"_sb", "_np", "_fx"} {
		if strings.HasSuffix(name, s) {
			return strings.TrimSuffix(name, s)
		}
	}
	return name
}

// ctBodyGraph compiles a test unit with cc as `deox test -ct` does, at
// -O2, with DWARF 5, and reads which function's code reaches which.
func ctBodyGraph(t *testing.T, cc string, info *checker.Info, c string) (ctBodyEdges, ctBodyNames) {
	t.Helper()
	tmp := t.TempDir()
	h, _ := Runtime()
	for name, content := range map[string]string{"deox.h": h, "prog.c": c} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	host := target.Host()
	pkgCFlags, _, err := target.LinkFlags(Links(info))
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-std=gnu11", "-O2", "-g", "-gdwarf-5", "-Wno-unused", "-Wno-parentheses-equality"}
	args = append(args, host.ThreadFlags()...)
	args = append(args, host.CFlags()...)
	args = append(args, AsmFlags(host, c)...)
	args = append(args, pkgCFlags...)
	obj := filepath.Join(tmp, "prog.o")
	args = append(args, "-I", tmp, "-c", "-o", obj, filepath.Join(tmp, "prog.c"))
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", cc, err, out)
	}
	f, err := elf.Open(obj)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	names := ctBodyNames{}
	if s := f.Section(DebugSection); s != nil {
		data, err := s.Data()
		if err != nil {
			t.Fatal(err)
		}
		var u struct {
			Funcs map[string]struct {
				Name string `json:"n"`
			} `json:"funcs"`
		}
		if err := json.Unmarshal([]byte(strings.TrimRight(string(data), "\x00")), &u); err != nil {
			t.Fatalf("%s: the unit's debug description: %v", cc, err)
		}
		for cname, fn := range u.Funcs {
			names[fn.Name] = append(names[fn.Name], cname)
		}
	} else {
		t.Fatalf("%s: no %s section in the object", cc, DebugSection)
	}
	d, err := f.DWARF()
	if err != nil {
		t.Fatalf("%s: %v", cc, err)
	}
	return ctDwarfEdges(t, d), names
}

// ctDwarfEdges reads, for every function with code, the functions its
// code calls and those inlined into it with code of their own, by C
// name; code inlined into a function counts for the function inlined,
// whose own calls and inlines it holds.
func ctDwarfEdges(t *testing.T, d *dwarf.Data) ctBodyEdges {
	t.Helper()
	// Every DIE's name, by offset, through its abstract origin or its
	// specification.
	type die struct {
		name   string
		origin dwarf.Offset
		spec   dwarf.Offset
	}
	dies := map[dwarf.Offset]die{}
	type ref struct {
		owner  dwarf.Offset // the subprogram or inlined instance the reference is in
		target dwarf.Offset
	}
	type owner struct {
		off   dwarf.Offset // the DIE whose name is the owner's
		depth int
	}
	var refs []ref
	var owners []owner
	// Clang writes a call site as a child of the function, not of the
	// inlined code it is in: the code inlined around its return address,
	// the innermost, owns it.
	type inlined struct {
		off    dwarf.Offset
		depth  int
		ranges [][2]uint64
	}
	var inlines []inlined
	type site struct {
		ref
		pc uint64
	}
	var sites []site
	depth := 0
	r := d.Reader()
	for {
		e, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if e == nil {
			break
		}
		if e.Tag == 0 {
			depth--
			for len(owners) > 0 && owners[len(owners)-1].depth > depth {
				owners = owners[:len(owners)-1]
			}
			continue
		}
		var dd die
		if n, ok := e.Val(dwarf.AttrName).(string); ok {
			dd.name = n
		}
		if o, ok := e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset); ok {
			dd.origin = o
		}
		if o, ok := e.Val(dwarf.AttrSpecification).(dwarf.Offset); ok {
			dd.spec = o
		}
		dies[e.Offset] = dd
		hasCode := e.Val(dwarf.AttrLowpc) != nil || e.Val(dwarf.AttrRanges) != nil
		switch e.Tag {
		case dwarf.TagSubprogram:
			if hasCode && e.Children {
				owners = append(owners, owner{e.Offset, depth + 1})
			}
		case dwarf.TagInlinedSubroutine:
			if hasCode {
				if len(owners) > 0 {
					refs = append(refs, ref{owners[len(owners)-1].off, e.Offset})
				}
				if rs, err := d.Ranges(e); err == nil {
					inlines = append(inlines, inlined{e.Offset, depth, rs})
				}
				if e.Children {
					owners = append(owners, owner{e.Offset, depth + 1})
				}
			}
		case dwarf.TagCallSite, dwarf.Tag(0x4109): // DW_TAG_GNU_call_site
			target, ok := e.Val(dwarf.AttrCallOrigin).(dwarf.Offset)
			if !ok {
				target, ok = e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset)
			}
			if ok && len(owners) > 0 {
				pc, _ := e.Val(dwarf.AttrCallReturnPC).(uint64)
				sites = append(sites, site{ref{owners[len(owners)-1].off, target}, pc})
			}
		}
		if e.Children {
			depth++
		}
	}
	for _, st := range sites {
		rf, best := st.ref, -1
		if st.pc > 0 {
			for _, in := range inlines {
				if in.depth <= best {
					continue
				}
				for _, r := range in.ranges {
					if st.pc-1 >= r[0] && st.pc-1 < r[1] {
						rf.owner, best = in.off, in.depth
						break
					}
				}
			}
		}
		refs = append(refs, rf)
	}
	var nameOf func(off dwarf.Offset, n int) string
	nameOf = func(off dwarf.Offset, n int) string {
		dd, ok := dies[off]
		if !ok || n > 8 {
			return ""
		}
		if dd.name != "" {
			return dd.name
		}
		if dd.origin != 0 {
			return nameOf(dd.origin, n+1)
		}
		if dd.spec != 0 {
			return nameOf(dd.spec, n+1)
		}
		return ""
	}
	edges := ctBodyEdges{}
	for _, rf := range refs {
		from, to := ctBodyFunc(nameOf(rf.owner, 0)), ctBodyFunc(nameOf(rf.target, 0))
		if from == "" || to == "" || from == to {
			continue
		}
		if edges[from] == nil {
			edges[from] = map[string]bool{}
		}
		edges[from][to] = true
	}
	return edges
}
