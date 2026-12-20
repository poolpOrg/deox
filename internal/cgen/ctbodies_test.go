package cgen

import (
	"debug/dwarf"
	"debug/elf"
	"encoding/json"
	"fmt"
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

// TestCtBodies holds every timing test of std to the work it is
// named for (#1896), built as `deox test -ct` builds it, at -O2, with
// gcc and with clang. A C compiler deletes what a test computes and
// nothing reads, and the test then times what is left and passes:
// mldsa's bounded test, whose `discard declassify(acc)` kept a barrier's
// sliver of bounded and dropped its arithmetic, timed nearly nothing.
//
// The guarantee is the sink cgen writes into a @ct_test function
// (ctKeep): what it discards and its locals, given to an empty assembly
// statement the compiler must assume reads them. This test holds:
//
//   - that every @ct_test function's body has the sink: a test that
//     bypasses it fails here;
//   - for each test docs/threat-model.md's tables name, that the
//     function it times is present in the code the test runs, called
//     or inlined: a tripwire for a test that no longer calls what it is
//     named for. It does not measure how much of the function survives
//     (a deletion is most often in part, and DWARF's inlined ranges at
//     -O2 are too lossy to count it); the sink is what keeps it all;
//   - and, as its standing proof, that the fixture's fold, a discarded
//     result of arithmetic alone, the shape of bounded's test, is
//     deleted without the sink and present with it, on both compilers.
//
// It reads the object's DWARF: each function's address ranges, its calls
// (DW_TAG_call_site), and the code inlined into it
// (DW_TAG_inlined_subroutine), the unit's debug description
// (DebugSection) naming each C function's source function. A body behind
// an entry (NAME_sb, a scrubbing one) counts as its function: the entry
// calls it through a pointer. TestCtDifferential, run by hand, measures
// what the sink keeps, test by test.
func TestCtBodies(t *testing.T) {
	if testing.Short() {
		t.Skip("builds every std package's timing tests at -O2 with gcc and with clang")
	}
	ccs := ctBodyCompilers(t)
	// The proof that deletion is real and the sink stops it: the
	// fixture's fold, a discarded result of arithmetic alone (the shape
	// of bounded's test), is absent without the sink and present with it,
	// on both compilers.
	t.Run("fixture", func(t *testing.T) {
		info, errs := checker.CheckDir(checker.Config{StdRoot: filepath.Join("..", "..", "std"), Test: true}, "testdata/ctkeep")
		if len(errs) > 0 {
			t.Fatal(errs[0])
		}
		rows := []ctBodyRow{{test: "fold_takes_the_same_time", fn: "fold"}, {test: "mix_takes_the_same_time", fn: "mix"}}
		for _, off := range []bool{false, true} {
			for _, cc := range ccs {
				o := ctBodyBuild(t, "fixture", cc, info, off)
				for _, r := range rows {
					err := o.check(r)
					switch {
					case !off && err != nil:
						t.Errorf("%s, with the sink: %v", cc, err)
					case off && err == nil && r.fn == "fold":
						t.Errorf("%s, without the sink: %s passes, whose work the compiler deletes: the check cannot fail", cc, r.test)
					}
				}
			}
		}
	})
	rows := ctBodyRows(t)
	for _, pkg := range ctBodyPackages(t) {
		t.Run(pkg, func(t *testing.T) {
			t.Parallel()
			info := ctBodyCheck(t, pkg)
			// The sink is in every timing test's body.
			c, err := GenerateTestsLines(info)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range ctTestCNames(c) {
				body, ok := cFuncDef(c, name+"_sb")
				if !ok {
					body, _ = cFuncDef(c, name)
				}
				if !strings.Contains(body, "DX_CT_KEEP(") {
					t.Errorf("%s: the timing test %s keeps nothing: what it computes can be deleted; discard what it computes", pkg, name)
				}
			}
			for _, cc := range ccs {
				o := ctBodyBuild(t, pkg, cc, info, false)
				for _, r := range rows[pkg] {
					if err := o.check(r); err != nil {
						t.Errorf("%s, %s at -O2: %v", pkg, cc, err)
					}
				}
			}
		})
	}
}

// TestCtDifferential is #1896's audit of every timing test of std, run
// by hand (DEOX_CT_DIFF=1; DEOX_CT_DIFF_PKGS, a pattern, picks packages,
// DEOX_CT_DIFF_KEEP, a directory, keeps the objects, and
// DEOX_CT_DIFF_BACKEND=llvm keeps the LLVM backend's instead): each test built
// without the sink and with it, with gcc and with clang, and the
// functions its code holds compared, those it reaches by calls and those
// inlined with code into them. A test whose functions are the same both
// ways kept its work before; a function the sink brings back is work the
// compiler had deleted, and a reading before the sink timed without it.
// It compares which functions are there, not how much of each, and its
// sets are noisy (gcc's folding of identical tests, tail calls between
// neighbours): it is a hint. Code deleted from inside a function that
// stays, the most common case, shows only in the disassembly, which the
// kept objects are for: #1896's audit screened every pair's mnemonics.
func TestCtDifferential(t *testing.T) {
	if os.Getenv("DEOX_CT_DIFF") != "1" {
		t.Skip("an audit run by hand: DEOX_CT_DIFF=1")
	}
	only := regexp.MustCompile(os.Getenv("DEOX_CT_DIFF_PKGS")) // all when unset
	if os.Getenv("DEOX_CT_DIFF_BACKEND") == "llvm" {
		// The LLVM backend's pairs, for reading: the IR's object as
		// clang compiles it at -O2, and the C unit's, where the bridges
		// are. No table: the reading is of the disassembly.
		keep := os.Getenv("DEOX_CT_DIFF_KEEP")
		if keep == "" {
			t.Fatal("DEOX_CT_DIFF_BACKEND=llvm keeps the objects: set DEOX_CT_DIFF_KEEP")
		}
		for _, pkg := range ctBodyPackages(t) {
			if only.MatchString(pkg) {
				ctBodyKeepLLVM(t, pkg, ctBodyCheck(t, pkg), keep)
			}
		}
		return
	}
	ccs := ctBodyCompilers(t)
	var sb strings.Builder
	sb.WriteString("| package | test | cc | functions without | with | brought back by the sink | gone with it |\n|---|---|---|---:|---:|---|---|\n")
	for _, pkg := range ctBodyPackages(t) {
		if !only.MatchString(pkg) {
			continue
		}
		info := ctBodyCheck(t, pkg)
		for _, cc := range ccs {
			without, with := ctBodyBuild(t, pkg, cc, info, true), ctBodyBuild(t, pkg, cc, info, false)
			for _, ct := range info.CtTests {
				a, b := without.holds(ct.Func.Name()), with.holds(ct.Func.Name())
				fmt.Fprintf(&sb, "| %s | `%s` | %s | %d | %d | %s | %s |\n", pkg, ct.Func.Name(), cc, len(a), len(b), ctSetMinus(b, a, with.names), ctSetMinus(a, b, without.names))
			}
		}
	}
	t.Log("\n" + sb.String())
}

// ctBodyKeepLLVM builds pkg's test unit through the LLVM backend,
// without the sink and with it, and keeps the IR's object and the C
// unit's, compiled with clang at -O2, as PKG-llvm-WHICH-ir.o and -c.o.
// The IR is compiled without the attributes deox test probes for its C
// flags (internal/irharden): with none given, as here, those are
// clang's defaults.
func ctBodyKeepLLVM(t *testing.T, pkg string, info *checker.Info, keep string) {
	t.Helper()
	h, _ := Runtime()
	host := target.Host()
	for _, off := range []bool{true, false} {
		if off {
			ctKeepOff = true
		}
		c, ll, err := GenerateLLVMTests(info)
		if off {
			ctKeepOff = false
		}
		if err != nil {
			t.Fatal(err)
		}
		which := "with"
		if off {
			which = "without"
		}
		tmp := t.TempDir()
		for name, content := range map[string]string{"deox.h": h, "prog.c": c, "prog.ll": ll} {
			if err := os.WriteFile(filepath.Join(tmp, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		base := filepath.Join(keep, fmt.Sprintf("%s-llvm-%s", strings.ReplaceAll(pkg, "/", "_"), which))
		irArgs := []string{"-O2", "-g", "-c", "-Wno-override-module", "-o", base + "-ir.o", filepath.Join(tmp, "prog.ll")}
		if out, err := exec.Command("clang", irArgs...).CombinedOutput(); err != nil {
			t.Fatalf("%s: the IR: %v\n%s", pkg, err, out)
		}
		cArgs := []string{"-std=gnu11", "-O2", "-g", "-Wno-unused", "-Wno-parentheses-equality"}
		cArgs = append(cArgs, host.ThreadFlags()...)
		cArgs = append(cArgs, host.CFlags()...)
		cArgs = append(cArgs, AsmFlags(host, c)...)
		cArgs = append(cArgs, "-I", tmp, "-c", "-o", base+"-c.o", filepath.Join(tmp, "prog.c"))
		if out, err := exec.Command("clang", cArgs...).CombinedOutput(); err != nil {
			t.Fatalf("%s: the C unit: %v\n%s", pkg, err, out)
		}
	}
}

// holds are the functions a test's code holds: those reached by calls
// from where it runs, and those inlined with code into one of them.
func (o *ctObj) holds(test string) map[string]bool {
	reach := o.reachable(o.starts(test))
	out := map[string]bool{}
	for f := range reach {
		out[f] = true
	}
	for _, in := range o.inl {
		if len(in.ranges) > 0 && in.ranges[0][1] > in.ranges[0][0] && reach[o.funcAt(in.ranges[0][0])] {
			out[in.origin] = true
		}
	}
	return out
}

// ctSetMinus names the functions of a not in b, by source name where the
// unit's description has one.
func ctSetMinus(a, b map[string]bool, names ctBodyNames) string {
	src := map[string]string{}
	for s, cs := range names {
		for _, c := range cs {
			src[c] = s
		}
	}
	var out []string
	for f := range a {
		if !b[f] {
			if s, ok := src[f]; ok {
				out = append(out, s)
			} else {
				out = append(out, f)
			}
		}
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

func ctBodyCompilers(t *testing.T) []string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("reads an ELF object's DWARF")
	}
	var ccs []string
	for _, cc := range []string{"gcc", "clang"} {
		if _, err := exec.LookPath(cc); err == nil {
			ccs = append(ccs, cc)
			continue
		}
		// A compiler that is missing is said, as a skip of its own, which
		// CI refuses where it is not allowed: not passed over on the
		// other compiler alone.
		t.Run(cc, func(t *testing.T) {
			t.Skipf("%s is not installed: the timing tests are held on the other compiler only", cc)
		})
	}
	if len(ccs) == 0 {
		t.Skip("neither gcc nor clang is installed")
	}
	return ccs
}

// ctBodyPackages are std's packages with timing tests.
func ctBodyPackages(t *testing.T) []string {
	t.Helper()
	var pkgs []string
	root := filepath.Join("..", "..", "std")
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.dx") {
			return err
		}
		if src, err := os.ReadFile(path); err == nil && strings.Contains(string(src), "@ct_test(") {
			rel, _ := filepath.Rel(root, filepath.Dir(path))
			pkgs = append(pkgs, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(pkgs)
	out := pkgs[:0]
	for i, p := range pkgs {
		if i == 0 || p != pkgs[i-1] {
			out = append(out, p)
		}
	}
	return out
}

func ctBodyCheck(t *testing.T, pkg string) *checker.Info {
	t.Helper()
	root := filepath.Join("..", "..", "std")
	info, errs := checker.CheckDir(checker.Config{StdRoot: root, Test: true}, filepath.Join(root, pkg))
	if len(errs) > 0 {
		t.Fatalf("%s: %v", pkg, errs[0])
	}
	return info
}

// ctTestCNames are a test unit's timing tests' C functions, as its
// dx_ct_call_I call them.
func ctTestCNames(c string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`static int dx_ct_call_\d+\(dx_string s\) \{\n\t(?:\S+ r = )?(\w+)\(s\);`).FindAllStringSubmatch(c, -1) {
		out = append(out, m[1])
	}
	return out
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

// ctObj is what TestCtBodies reads of an object: its functions' code,
// their calls, and the code inlined into them, by C name, a
// body behind an entry under its function's name (ctBodyFunc).
type ctObj struct {
	names ctBodyNames
	funcs map[string][][2]uint64 // a function's code, its address ranges
	calls []ctCall
	inl   []ctInl
}

type ctCall struct {
	pc uint64 // the return address
	to string
}

type ctInl struct {
	origin string
	ranges [][2]uint64
}

func (o *ctObj) funcAt(pc uint64) string {
	for f, rs := range o.funcs {
		for _, r := range rs {
			if pc >= r[0] && pc < r[1] {
				return f
			}
		}
	}
	return ""
}

// starts are where the test runs: its own function, and the harness's
// dx_ct_call_I it is inlined into.
func (o *ctObj) starts(test string) []string {
	set := map[string]bool{}
	for _, c := range o.names.find("", test) {
		if _, ok := o.funcs[c]; ok {
			set[c] = true
		}
	}
	want := map[string]bool{}
	for _, c := range o.names.find("", test) {
		want[c] = true
	}
	for _, in := range o.inl {
		if want[in.origin] && len(in.ranges) > 0 {
			if f := o.funcAt(in.ranges[0][0]); strings.HasPrefix(f, "dx_ct_call_") || want[f] {
				set[f] = true
			}
		}
	}
	var out []string
	for f := range set {
		out = append(out, f)
	}
	return out
}

// reachable are the functions with code reached by calls from starts.
func (o *ctObj) reachable(starts []string) map[string]bool {
	seen := map[string]bool{}
	work := append([]string(nil), starts...)
	for len(work) > 0 {
		f := work[len(work)-1]
		work = work[:len(work)-1]
		if seen[f] {
			continue
		}
		seen[f] = true
		for _, c := range o.calls {
			if _, ok := o.funcs[c.to]; ok && !seen[c.to] && o.funcAt(c.pc-1) == f {
				work = append(work, c.to)
			}
		}
	}
	return seen
}

// check holds a row: the timed function is in the code the test runs,
// a body of it the test reaches by calls or code of it inlined into one,
// an inlined instance with no range of its own counting too (gcc gives
// one to code it scheduled among the caller's).
func (o *ctObj) check(r ctBodyRow) error {
	starts := o.starts(r.test)
	if len(starts) == 0 {
		return fmt.Errorf("no code of the test %s in the object", r.test)
	}
	targets := map[string]bool{}
	for _, c := range o.names.find(r.recv, r.fn) {
		targets[c] = true
	}
	if len(targets) == 0 {
		return fmt.Errorf("no function %s in the object, which %s times", r.name(), r.test)
	}
	reach := o.reachable(starts)
	for f := range targets {
		if reach[f] {
			return nil
		}
	}
	for _, in := range o.inl {
		if targets[in.origin] && len(in.ranges) > 0 && reach[o.funcAt(in.ranges[0][0])] {
			return nil
		}
	}
	return fmt.Errorf("%s's code has nothing of %s, which it is named for: the compiler deleted the work, or the test does not call it", r.test, r.name())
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

// ctBodyBuild generates pkg's test unit, without the sink when off, compiles
// it with cc as `deox test -ct` does, at -O2 with DWARF 5, and reads it.
func ctBodyBuild(t *testing.T, pkg, cc string, info *checker.Info, off bool) *ctObj {
	t.Helper()
	if off {
		// Set only by the sequential callers, the fixture's and the
		// differential's; the parallel ones leave it alone.
		ctKeepOff = true
	}
	c, err := GenerateTestsLines(info)
	if off {
		ctKeepOff = false
	}
	if err != nil {
		t.Fatal(err)
	}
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
	if keep := os.Getenv("DEOX_CT_DIFF_KEEP"); keep != "" {
		// The objects of a differential, for reading what the sink kept.
		which := "with"
		if off {
			which = "without"
		}
		name := strings.ReplaceAll(pkg, "/", "_")
		if b, err := os.ReadFile(obj); err == nil {
			os.WriteFile(filepath.Join(keep, fmt.Sprintf("%s-%s-%s.o", name, cc, which)), b, 0o644)
		}
	}
	f, err := elf.Open(obj)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	o := &ctObj{names: ctBodyNames{}, funcs: map[string][][2]uint64{}}
	s := f.Section(DebugSection)
	if s == nil {
		t.Fatalf("%s: no %s section in the object", cc, DebugSection)
	}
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
		o.names[fn.Name] = append(o.names[fn.Name], cname)
	}
	d, err := f.DWARF()
	if err != nil {
		t.Fatalf("%s: %v", cc, err)
	}
	ctReadDwarf(t, d, o)
	return o
}

// ctReadDwarf reads each function's ranges, its calls by return
// address, and the code inlined anywhere, by C name.
func ctReadDwarf(t *testing.T, d *dwarf.Data, o *ctObj) {
	t.Helper()
	type die struct {
		name         string
		origin, spec dwarf.Offset
	}
	dies := map[dwarf.Offset]die{}
	type pend struct {
		target dwarf.Offset
		pc     uint64
	}
	type pendInl struct {
		origin dwarf.Offset
		ranges [][2]uint64
	}
	type pendFn struct {
		off    dwarf.Offset
		ranges [][2]uint64
	}
	var calls []pend
	var inls []pendInl
	var fns []pendFn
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
			continue
		}
		var dd die
		dd.name, _ = e.Val(dwarf.AttrName).(string)
		dd.origin, _ = e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset)
		dd.spec, _ = e.Val(dwarf.AttrSpecification).(dwarf.Offset)
		dies[e.Offset] = dd
		switch e.Tag {
		case dwarf.TagSubprogram:
			if rs, err := d.Ranges(e); err == nil && len(rs) > 0 {
				fns = append(fns, pendFn{e.Offset, rs})
			}
		case dwarf.TagInlinedSubroutine:
			if rs, err := d.Ranges(e); err == nil && len(rs) > 0 {
				inls = append(inls, pendInl{dd.origin, rs})
			}
		case dwarf.TagCallSite, dwarf.Tag(0x4109): // DW_TAG_GNU_call_site
			target, ok := e.Val(dwarf.AttrCallOrigin).(dwarf.Offset)
			if !ok {
				target, ok = e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset)
			}
			pc, _ := e.Val(dwarf.AttrCallReturnPC).(uint64)
			if !ok || pc == 0 {
				pc, _ = e.Val(dwarf.AttrLowpc).(uint64) // DW_AT_low_pc of a GNU call site: the return address
			}
			if ok && pc > 0 {
				calls = append(calls, pend{target, pc})
			}
		}
	}
	var nameOf func(off dwarf.Offset, n int) string
	nameOf = func(off dwarf.Offset, n int) string {
		dd, ok := dies[off]
		if !ok || n > 8 {
			return ""
		}
		switch {
		case dd.name != "":
			return dd.name
		case dd.origin != 0:
			return nameOf(dd.origin, n+1)
		case dd.spec != 0:
			return nameOf(dd.spec, n+1)
		}
		return ""
	}
	for _, f := range fns {
		if n := ctBodyFunc(nameOf(f.off, 0)); n != "" {
			o.funcs[n] = append(o.funcs[n], f.ranges...)
		}
	}
	for _, in := range inls {
		if n := ctBodyFunc(nameOf(in.origin, 0)); n != "" {
			o.inl = append(o.inl, ctInl{n, in.ranges})
		}
	}
	for _, c := range calls {
		if n := ctBodyFunc(nameOf(c.target, 0)); n != "" {
			o.calls = append(o.calls, ctCall{c.pc, n})
		}
	}
}
