package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/checker"
)

// initBody returns the body of the package initialiser of a unit.
func initBody(t *testing.T, c, name string) string {
	t.Helper()
	_, rest, ok := strings.Cut(c, "void "+name+"(void) {\n")
	if !ok {
		t.Fatalf("the unit has no %s", name)
	}
	body, _, ok := strings.Cut(rest, "\n}\n")
	if !ok {
		t.Fatalf("%s does not end", name)
	}
	return body
}

// TestStaticData checks where the package-level values of statics.dx
// go: a constant aggregate is initialised data, const for a `let`, and
// the initialiser never mentions it on the left of an assignment; what
// is computed is still assigned there, in declaration order.
func TestStaticData(t *testing.T) {
	path := "../checker/testdata/ok/statics.dx"
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, path, src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	body := initBody(t, c, "dxg_init")
	defined := func(c, linkage, name string) bool {
		return regexp.MustCompile(`(?m)^` + linkage + `\S+ dxg_` + name + ` = \{`).MatchString(c)
	}
	for _, name := range []string{"primes", "ranges", "points", "grid", "words", "named", "shapes", "pair", "maybe", "again", "corner", "wide"} {
		if !defined(c, "static const ", name) {
			t.Errorf("%s is not read-only static data", name)
		}
		if strings.Contains(body, "dxg_"+name+" = ") {
			t.Errorf("%s is assigned at start-up", name)
		}
	}
	for _, name := range []string{"counts", "cursor"} {
		if !defined(c, "static ", name) {
			t.Errorf("the variable %s is not writable static data", name)
		}
		if strings.Contains(body, "dxg_"+name+" = ") {
			t.Errorf("%s is assigned at start-up", name)
		}
	}
	at := 0
	for _, name := range []string{"first", "squares", "total", "later", "late"} {
		i := strings.Index(body[at:], "\tdxg_"+name+" = ")
		if i < 0 {
			t.Fatalf("%s is not initialised at start-up, after the values declared before it:\n%s", name, body)
		}
		at += i
	}
	// One aggregate temporary per element is what made gcc slow: the
	// only ones left belong to the values that are computed, and to
	// their operands where the order of evaluation has to be pinned.
	if n := strings.Count(body, "\n"); n > 24 {
		t.Errorf("the initialiser has %d lines:\n%s", n, body)
	}

	// The IR reads the same objects, by name.
	c, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatalf("generate llvm: %v", err)
	}
	if !defined(c, "const ", "primes") || !defined(c, "", "counts") {
		t.Errorf("the bridge unit does not define primes and counts as external static data")
	}
	if strings.Contains(initBody(t, c, "dxg_init"), "dxg_primes = ") {
		t.Errorf("the bridge unit assigns primes at start-up")
	}
	for _, name := range []string{"primes", "counts"} {
		if !strings.Contains(ll, "@dxg_"+name+" = external global") {
			t.Errorf("the IR does not declare dxg_%s", name)
		}
	}
}

// TestStaticTableCompiles builds a table of 3000 tuples, which took the
// C compiler twelve seconds when the initialiser built it.
func TestStaticTableCompiles(t *testing.T) {
	needCC(t)
	var src strings.Builder
	src.WriteString("let table: [3000](u32, u32, u32, i32) = [\n")
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&src, "    (%d, %d, %d, %d),\n", i*10, i*10+5, i%3, -i)
	}
	src.WriteString("]\n\nfn main() {\n    let mut sum: i64 = 0\n    for row in table[..] {\n        let (lo, hi, kind, delta) = row\n        sum += (hi - lo) as i64 + kind as i64 + delta as i64\n    }\n    print(f\"{sum}\")\n}\n")
	start := time.Now()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "table.dx", []byte(src.String()))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	// Checking and generating take a fifth of a second: five by the
	// clock is a machine twenty-five times slower, or a generator gone
	// quadratic.
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("checking and generating the table took %v", d)
	}
	dir := t.TempDir()
	h, _ := Runtime()
	for fname, content := range map[string]string{"deox.h": h, "prog.c": c} {
		if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// As the driver compiles a unit.
	cmd := exec.Command("cc", "-std=gnu11", "-O2", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-c", "-I", dir, "-o", filepath.Join(dir, "prog.o"), filepath.Join(dir, "prog.c"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cc: %v\n%s", err, out)
	}
	// The compiler is held to the processor time it used, not to the
	// clock: the twelve seconds were its own work, and on a machine
	// that is busy the clock says more about the neighbours.
	if d := cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime(); d > 5*time.Second {
		t.Errorf("the C compiler took %v of processor time on the table", d)
	} else {
		t.Logf("the C compiler took %v of processor time on the table", d)
	}
	out, err := exec.Command(compileC(t, c)).Output()
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	// 3000 fives, the kinds 0 1 2 a thousand times, and -(0 + ... + 2999).
	if want := fmt.Sprintln(3000*5 + 3000 - 2999*3000/2); string(out) != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// TestStaticAcrossPackages reads another package's constants, in a
// constant and at run time, with a translation unit for each package.
func TestStaticAcrossPackages(t *testing.T) {
	needCC(t)
	dir := t.TempDir()
	files := map[string]string{
		"deox.mod": "module example.com/tables\n",
		"tab/tab.dx": `pub let scale: int = 3
pub let rows: [3](u32, i8) = [(1, -1), (2, -2), (scale as u32, -3)]
pub let names: [3]string = ["one", "two", "three"]
pub let mut hits: [2]int = [0, 0]

pub fn name(i: size) -> string {
    hits[0] += 1
    return names[i].copy()
}
`,
		"cmd/show/main.dx": `import "example.com/tables/tab"

let both: ([3](u32, i8), int) = (tab.rows, tab.scale * 2)
let last: string = tab.name(2)

fn main() {
    let (rows, twice) = both
    let mut sum: u32 = 0
    for row in rows[..] {
        let (n, neg) = row
        sum += n + -neg as u32
    }
    for row in tab.rows[..] {
        let (n, _) = row
        sum += n
    }
    tab.hits[1] = tab.hits[0] + 41
    print(f"{sum} {twice} {last} {tab.name(0)} {tab.hits[0]} {tab.hits[1]}")
}
`,
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, filepath.Join(dir, "cmd", "show"))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	units, err := GeneratePackages(info, false)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	h, rt := Runtime()
	for fname, content := range map[string]string{"deox.h": h, "deox.c": rt} {
		if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-o", filepath.Join(dir, "prog"), "-I", dir, filepath.Join(dir, "deox.c")}
	var defined, declared bool
	for i, u := range units {
		f := filepath.Join(dir, fmt.Sprintf("u%d.c", i))
		if err := os.WriteFile(f, []byte(u.C), 0o644); err != nil {
			t.Fatal(err)
		}
		args = append(args, f)
		defined = defined || regexp.MustCompile(`(?m)^const \S+ dxe_g_\w*_rows = \{`).MatchString(u.C)
		declared = declared || regexp.MustCompile(`(?m)^extern const \S+ dxe_g_\w*_rows;`).MatchString(u.C)
	}
	if !defined || !declared {
		t.Errorf("rows is defined as read-only data: %v; declared so where it is used: %v", defined, declared)
	}
	args = append(args, "-lm")
	// The units agree on the qualifier, and no use of the constant
	// makes the compiler say that one was dropped.
	if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil || strings.Contains(string(out), "qualifier") {
		t.Fatalf("cc: %v\n%s", err, out)
	}
	out, err := exec.Command(filepath.Join(dir, "prog")).Output()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if want := "18 6 three one 2 42\n"; string(out) != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// TestMainPackageIsStatic: under separate compilation the leaves of
// the main package, which call nothing with a body of its own, are
// static, nothing else being able to name them, so the C compiler
// inlines one called from one place; a function that calls others,
// and the entry, keep external linkage, so that a release build's
// dumps and profiles name them. The statics keep the external names,
// which a panic trace reads.
func TestMainPackageIsStatic(t *testing.T) {
	needCC(t)
	dir := t.TempDir()
	files := map[string]string{
		"deox.mod": "module example.com/prog\n",
		"cmd/prog/main.dx": `fn helper(x: int) -> int { return x + 1 }
@inline fn twice(x: int) -> int { return 2 * x }
fn caller(x: int) -> int { return helper(x) + 1 }

fn main() {
    print(f"{helper(twice(20))} {caller(0)}")
}
`,
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, filepath.Join(dir, "cmd", "prog"))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	units, err := GeneratePackages(info, false)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	h, rt := Runtime()
	for fname, content := range map[string]string{"deox.h": h, "deox.c": rt} {
		if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"-std=gnu11", "-O1", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-o", filepath.Join(dir, "prog"), "-I", dir, filepath.Join(dir, "deox.c")}
	for i, u := range units {
		f := filepath.Join(dir, fmt.Sprintf("u%d.c", i))
		if err := os.WriteFile(f, []byte(u.C), 0o644); err != nil {
			t.Fatal(err)
		}
		args = append(args, f)
		if !u.Pkg.IsMain {
			continue
		}
		if !regexp.MustCompile(`(?m)^static dx_int dxe_main_f_helper\(dx_int p_x\);`).MatchString(u.C) {
			t.Errorf("helper is not a static function under its external name in the main unit")
		}
		if regexp.MustCompile(`(?m)^static .*dxe_main_f_main\(void\)`).MatchString(u.C) {
			t.Errorf("the entry is static")
		}
		if !regexp.MustCompile(`(?m)^dx_int dxe_main_f_caller\(dx_int p_x\);`).MatchString(u.C) {
			t.Errorf("caller, which calls helper, is not an external function")
		}
	}
	if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
		t.Fatalf("cc: %v\n%s", err, out)
	}
	out, err := exec.Command(filepath.Join(dir, "prog")).CombinedOutput()
	if err != nil {
		t.Fatalf("prog: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "41 2" {
		t.Errorf("prog printed %q, want 41 2", out)
	}
}
