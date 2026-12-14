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
	"github.com/poolpOrg/deox/internal/target"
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

	t.Run("computed", testComputedData)
	t.Run("tables", testComputedTables)
	t.Run("literals", testLiteralData)
}

// testLiteralData: a literal of a library type, converted when the
// program was built (docs/literals.md, step 4), is an initialiser of
// read-only data, its 128-bit integers spelled in two words and its
// lists over arrays of their own, and the function that uses it calls
// neither its from_literal nor the parse that one calls.
// literalvalues.dx in TestPrograms holds the values, and TestConstHeap
// runs it under the leak checker.
func testLiteralData(t *testing.T) {
	c := generateFile(t, "../checker/testdata/ok/literalvalues.dx", "", nil)
	for _, want := range []string{
		`static const dxt_Price dxv_\d+ = \{ \.m_d = \{ \.m_neg = false, \.m_coeff = DX_U128_LIT\(0ULL, 1999ULL\), \.m_scale = 2 \} \};`,
		`static const dxt_Price dxv_\d+ = \{ \.m_d = \{ \.m_neg = true, \.m_coeff = DX_U128_LIT\(0ULL, 250ULL\), \.m_scale = 2 \} \};`,
		`static const dxt_Big dxv_\d+ = \{ \.m_x = \{ \.m_neg = false, \.m_mag = \{ \(dx_u64 \*\)dxi_\d+\.a, 3, 3 \} \} \};`,
		`static const dxt_Name dxv_\d+ = \{ \.m_text = \{ \(dx_strbuf \*\)&dxl_\d+, 0, 4 \} \};`,
		`static const dxt_Price dxg_limit(_\d+)? = \{ \.m_d = \{ \.m_neg = false, \.m_coeff = DX_U128_LIT\(669260594276348691ULL, 14143994781733811022ULL\), \.m_scale = 0 \} \};`,
		`static const dxt_Big dxg_prime = \{ \.m_x = \{ \.m_neg = false, \.m_mag = \{ \(dx_u64 \*\)dxi_\d+\.a, 4, 4 \} \} \};`,
	} {
		if !regexp.MustCompile(`(?m)^` + want + `$`).MatchString(c) {
			t.Errorf("no static data matching %s", want)
		}
	}
	_, rest, ok := strings.Cut(c, "dxe_main_f_main(void) {\n")
	if !ok {
		t.Fatalf("the unit has no main")
	}
	body, _, _ := strings.Cut(rest, "\n}\n")
	for _, call := range []string{"from_literal(", "_f_parse("} {
		if strings.Contains(body, call) {
			t.Errorf("main calls %s at run time:\n%s", call, body)
		}
	}
	if strings.Contains(c, "void dxg_init(void) {\n") && regexp.MustCompile(`\tdxg_(limit|prime)(_\d+)? = `).MatchString(initBody(t, c, "dxg_init")) {
		t.Errorf("a package-level literal is assigned at start-up")
	}
}

// generateFile checks and generates one file for a target.
func generateFile(t *testing.T, path, tg string, src []byte) string {
	t.Helper()
	cfg := checker.Config{StdRoot: "../../std"}
	if tg != "" {
		parsed, err := target.Parse(tg)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Target = parsed
	}
	if src == nil {
		var err error
		if src, err = os.ReadFile(path); err != nil {
			t.Fatal(err)
		}
	}
	info, errs := checker.Check(cfg, path, src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	return c
}

// staticInit returns the initialiser of the read-only static object of
// a package-level value, "" when it is not one.
func staticInit(c, name string) string {
	m := regexp.MustCompile(`(?ms)^static const \S+ dxg_` + name + ` = (.*?);\n`).FindStringSubmatch(c)
	if m == nil {
		return ""
	}
	return m[1]
}

// testComputedData: a value computed by calling functions is static
// data when the compiler can compute it (docs/consteval.md), and what
// it cannot, an initialiser with an effect or one that traps, stays in
// the initialiser, in order. evalsame.dx and evaltrap.dx in
// TestPrograms hold them to their values and to the trap.
func testComputedData(t *testing.T) {
	c := generateFile(t, "../checker/testdata/ok/evalsame.dx", "", nil)
	body := initBody(t, c, "dxg_init")
	for _, name := range []string{"table", "int_results", "loop_results", "shape_table", "point_table", "mixed_results", "hello", "norm", "halt", "halt_pair", "wide_results"} {
		if staticInit(c, name) == "" {
			t.Errorf("%s is not read-only static data", name)
		}
		if strings.Contains(body, "dxg_"+name+" = ") {
			t.Errorf("%s is assigned at start-up", name)
		}
	}
	// Floats (step 3): the exact operations, an infinity and a NaN
	// among them.
	c = generateFile(t, "../checker/testdata/ok/mathsame.dx", "", nil)
	body = initBody(t, c, "dxg_init")
	for _, name := range []string{"exact_tenth", "exact_huge", "exact_zeros", "exact_fused", "exact_inf", "exact_nan", "root2", "third32"} {
		if staticInit(c, name) == "" || strings.Contains(body, "dxg_"+name+" = ") {
			t.Errorf("%s is not computed by the compiler", name)
		}
	}
	if init := staticInit(c, "exact_nan"); !strings.Contains(init, "NAN") || !strings.Contains(init, "-(INFINITY)") {
		t.Errorf("exact_nan does not spell its NaNs and infinities: %s", init)
	}
	if init := staticInit(c, "root2"); init != "1.4142135623730951" {
		t.Errorf("root2 is %q, not the double nearest the square root of 2", init)
	}
	// The heap (step 5): strings, lists and a box, each read-only
	// data, the items of a list in an array of their own.
	c = generateFile(t, "../checker/testdata/ok/evalheap.dx", "", nil)
	body = initBody(t, c, "dxg_init")
	for _, name := range []string{"ws", "entries", "sq", "greeting"} {
		if staticInit(c, name) == "" || strings.Contains(body, "dxg_"+name+" = ") {
			t.Errorf("%s is not computed by the compiler", name)
		}
	}
	if init := staticInit(c, "ws"); !regexp.MustCompile(`^\{ \(dx_string \*\)dxi_\d+\.a, 6, 6 \}$`).MatchString(init) {
		t.Errorf("ws is not a list over static items: %s", init)
	}
	if !regexp.MustCompile(`(?m)^static \S+ dxb_\d+ = \{ \{ 1, DX_IMMORTAL, 0, 0 \}, `).MatchString(c) || strings.Contains(body, "dxg_pair = ") {
		t.Errorf("pair is not an immortal box in static data")
	}
	// What a parser asks of the evaluator, and a grammar of std/peg
	// compiled by a const (docs/parsers.md, step 3).
	c = generateFile(t, "../checker/testdata/ok/evalreflect.dx", "", nil)
	if body = initBody(t, c, "dxg_init"); staticInit(c, "at_build") == "" || strings.Contains(body, "dxg_at_build = ") {
		t.Errorf("at_build is not computed by the compiler")
	}
	c = generateFile(t, "../checker/testdata/ok/evalpeg.dx", "", nil)
	if body = initBody(t, c, "dxg_init"); staticInit(c, "sums") == "" || strings.Contains(body, "dxg_sums = ") {
		t.Errorf("the grammar sums is not computed by the compiler")
	}
	c = generateFile(t, "../checker/testdata/ok/powers.dx", "", nil)
	body = initBody(t, c, "dxg_init")
	for _, name := range []string{"built", "built_u", "built_none"} {
		if staticInit(c, name) == "" || strings.Contains(body, "dxg_"+name+" = ") {
			t.Errorf("the powers in %s are not computed by the compiler", name)
		}
	}
	c = generateFile(t, "../checker/testdata/ok/evaltrap.dx", "", nil)
	if staticInit(c, "fine") != "200" {
		t.Errorf("fine is not the static constant 200")
	}
	body = initBody(t, c, "dxg_init")
	said, trapped := strings.Index(body, "\tdxg_said = "), strings.Index(body, "\tdxg_trapped = ")
	if said < 0 || trapped < said {
		t.Errorf("said and trapped are not initialised at start-up, in order:\n%s", body)
	}
}

// testComputedTables: the tables of the standard library that are
// computed by a function are static data, the same bytes for every
// target, and nothing computes them at start-up.
func testComputedTables(t *testing.T) {
	src := []byte(`import "hash"
import "compress/bzip2"
import "compress/flate"
import "crypto/ed25519"

fn main() {
    println(f"{hash.crc32("a")} {hash.crc64("a")} {ed25519.verify("", "", "")}")
}
`)
	tables := []string{"crc32_of", "crc32_wide", "crc64_of", "crc64_wide", "crc_of", "len_sym", "dist_sym",
		// curve25519's, computed by its own arithmetic (step 4).
		"const_d", "const_2d", "const_sqrt_m1", "const_l", "const_r", "const_rr", "base_table", "base_odd"}
	var first map[string]string
	for _, tg := range []string{"linux/amd64", "none/arm64", "wasi/wasm32"} {
		c := generateFile(t, "tables.dx", tg, src)
		got := map[string]string{}
		for _, name := range tables {
			got[name] = staticInit(c, name)
			if got[name] == "" {
				t.Errorf("%s: %s is not read-only static data", tg, name)
			}
			if strings.Contains(c, "\tdxg_"+name+" = ") {
				t.Errorf("%s: %s is assigned at start-up", tg, name)
			}
		}
		if first == nil {
			first = got
			continue
		}
		for _, name := range tables {
			if got[name] != first[name] {
				t.Errorf("%s: %s differs from the linux/amd64 build", tg, name)
			}
		}
	}
	// The first entries, against what the polynomials give.
	for name, want := range map[string]string{
		"crc32_of": "{ { 0, 1996959894, 3993919788, 2567524794,",
		"crc64_of": "{ { 0, 12911341560706588527ULL, 17619267392293085275ULL,",
		"crc_of":   "{ { 0, 79764919, 159529838, 222504665,",
		"len_sym":  "{ { 0, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8, 8, 9, 9, 10,",
		// d's low limb, as RFC 8032's d gives it.
		"const_d": "{ { 929955233495203,",
	} {
		if !strings.HasPrefix(first[name], want) {
			t.Errorf("%s starts %.80s, want %s", name, first[name], want)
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
	src.WriteString("]\n\nfn main() {\n    let mut sum: i64 = 0\n    for row in table[..] {\n        let (lo, hi, kind, delta) = row\n        sum += (hi - lo) as i64 + kind as i64 + delta as i64\n    }\n    println(f\"{sum}\")\n}\n")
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
	cmd := exec.Command(target.HostCCEnv(target.OnPath), "-std=gnu11", "-O2", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-c", "-I", dir, "-o", filepath.Join(dir, "prog.o"), filepath.Join(dir, "prog.c"))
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

// TestStaticFunctionTable: a @c struct of C function pointers, each a
// function of the program named, is static data, the trampolines
// declared ahead of it, as CLAP's clap_entry must be, which a host
// reads before any code of the library runs (docs/audio.md, step 4);
// qsort then calls through the table into the program.
func TestStaticFunctionTable(t *testing.T) {
	needCC(t)
	const src = `import "ffi"

type Cmp = extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int
extern "c" fn qsort(base: *mut ffi.c_void, n: int, width: int, cmp: Cmp)

@c struct Ops {
    up: Cmp
    down: Cmp
}

fn read(p: *ffi.c_void) -> ffi.c_int {
    unsafe {
        return *ffi.as_ptr[ffi.c_int](p)
    }
}

fn up(a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int {
    return read(a) - read(b)
}

fn down(a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int {
    let mut seen = [ffi.c_int][]
    seen.push(read(a))
    return read(b) - seen[0]
}

let ops = Ops{ up: up, down: down }

fn main() {
    let mut v: [5]i32 = [3, 1, 4, 1, 5]
    unsafe {
        let p = ffi.as_ptr[ffi.c_void](ffi.as_void[i32](&v[0]))
        qsort(p, 5, 4, ops.up)
        println(f"{v[0]} {v[1]} {v[2]} {v[3]} {v[4]}")
        qsort(p, 5, 4, ops.down)
        println(f"{v[0]} {v[1]} {v[2]} {v[3]} {v[4]}")
    }
}
`
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "ops.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if got := staticInit(c, "ops"); !strings.Contains(got, "dxcb_up") || !strings.Contains(got, "dxcb_down") {
		t.Errorf("ops is not static data over the trampolines: %q", got)
	}
	if strings.Contains(initBody(t, c, "dxg_init"), "dxg_ops = ") {
		t.Errorf("ops is assigned at start-up")
	}
	out, err := exec.Command(compileC(t, c)).Output()
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if want := "1 1 3 4 5\n5 4 3 1 1\n"; string(out) != want {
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

pub fn name(i: int) -> string {
    hits[0] += 1
    return names[i]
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
    println(f"{sum} {twice} {last} {tab.name(0)} {tab.hits[0]} {tab.hits[1]}")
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
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil || strings.Contains(string(out), "qualifier") {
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
    println(f"{helper(twice(20))} {caller(0)}")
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
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil {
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
