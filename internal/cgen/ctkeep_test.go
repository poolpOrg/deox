package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestCtKeep holds the sink of a @ct_test function (ctKeep, #1896) to
// what it is: on both backends, in a test unit, the timing tests' bodies
// keep what they discard and their locals, a secret's local kept before
// its wipe; every other function of the unit is the same text with the
// sink and without it; and a program's build, which has no timing test,
// is the same text either way.
func TestCtKeep(t *testing.T) {
	cfg := checker.Config{StdRoot: "../../std", Test: true}
	info, errs := checker.CheckDir(cfg, "testdata/ctkeep")
	if len(errs) > 0 {
		t.Fatal(errs[0])
	}
	gen := func(off bool, f func() (string, string, error)) (string, string) {
		t.Helper()
		ctKeepOff = off
		defer func() { ctKeepOff = false }()
		c, ll, err := f()
		if err != nil {
			t.Fatal(err)
		}
		return c, ll
	}
	cOnly := func() (string, string, error) { c, err := GenerateTests(info); return c, "", err }
	llvm := func() (string, string, error) { return GenerateLLVMTests(info) }
	// The C names of the timing tests, as dx_ct_call_I calls them.
	call := regexp.MustCompile(`static int dx_ct_call_\d+\(dx_string s\) \{\n\t(?:\S+ r = )?(\w+)\(s\);`)

	t.Run("c", func(t *testing.T) {
		with, _ := gen(false, cOnly)
		without, _ := gen(true, cOnly)
		names := call.FindAllStringSubmatch(with, -1)
		if len(names) != 2 {
			t.Fatalf("%d timing tests' calls found, want 2", len(names))
		}
		withOut, withoutOut := with, without
		for _, m := range names {
			// The body is NAME_sb behind a scrubbing entry, else NAME.
			body := ""
			for _, fn := range []string{m[1], m[1] + "_sb"} {
				def, ok := cFuncDef(with, fn)
				if !ok {
					continue
				}
				body = def
				withOut = strings.Replace(withOut, def, "", 1)
				if b, ok := cFuncDef(without, fn); ok {
					withoutOut = strings.Replace(withoutOut, b, "", 1)
				}
			}
			if !strings.Contains(body, "DX_CT_KEEP(") {
				t.Errorf("%s keeps nothing:\n%s", m[1], body)
			}
		}
		// The secret key's local is kept, then wiped.
		mix, _ := cFuncDef(with, names[1][1]+"_sb")
		if mix == "" {
			mix, _ = cFuncDef(with, names[1][1])
		}
		keep, wipe := regexp.MustCompile(`DX_CT_KEEP\(&(k_\d+)\)`).FindStringSubmatchIndex(mix), -1
		if keep == nil {
			t.Fatalf("the key's local is not kept:\n%s", mix)
		}
		wipe = strings.Index(mix, "dx_ct_wipe(&"+mix[keep[2]:keep[3]])
		if wipe < 0 || wipe < keep[0] {
			t.Errorf("the key's local is not kept before its wipe:\n%s", mix)
		}
		if strings.Contains(withOut, "DX_CT_KEEP(") {
			t.Error("a function that is not a timing test keeps something")
		}
		if withOut != withoutOut {
			t.Error("the unit's other functions differ with the sink and without it")
		}
	})

	t.Run("llvm", func(t *testing.T) {
		_, with := gen(false, llvm)
		_, without := gen(true, llvm)
		keep := `call void asm sideeffect "", "r,~{memory}"(ptr `
		if !strings.Contains(with, keep) {
			t.Fatal("no timing test's body keeps anything in the IR")
		}
		withOut, withoutOut := with, without
		for _, def := range llFuncDefs(with) {
			if strings.Contains(def, keep) {
				withOut = strings.Replace(withOut, def, "", 1)
				name := def[strings.Index(def, "@"):strings.Index(def, "(")]
				for _, d := range llFuncDefs(without) {
					if strings.HasPrefix(d[strings.Index(d, "@"):], name+"(") {
						withoutOut = strings.Replace(withoutOut, d, "", 1)
					}
				}
			}
		}
		if withOut != withoutOut {
			t.Error("the IR's other functions differ with the sink and without it")
		}
	})

	t.Run("program", func(t *testing.T) {
		pinfo, errs := checker.CheckDir(checker.Config{StdRoot: "../../std"}, "testdata/ctkeep")
		if len(errs) > 0 {
			t.Fatal(errs[0])
		}
		prog := func() (string, string, error) { c, err := Generate(pinfo); return c, "", err }
		with, _ := gen(false, prog)
		without, _ := gen(true, prog)
		if with != without || strings.Contains(with, "DX_CT_KEEP(") {
			t.Error("a program's build differs with the sink")
		}
	})
}

// cFuncDef is the definition of the C function name in c: its header
// line to the closing brace at the start of a line.
func cFuncDef(c, name string) (string, bool) {
	re := regexp.MustCompile(`(?m)^[^\n;]*\b` + regexp.QuoteMeta(name) + `\([^\n;]*\{\n(?:[^\n]*\n)*?\}\n`)
	m := re.FindString(c)
	return m, m != ""
}

// llFuncDefs are the IR's function definitions.
func llFuncDefs(ll string) []string {
	return regexp.MustCompile(`(?m)^define [^\n]*\{\n(?:[^\n]*\n)*?\}\n`).FindAllString(ll, -1)
}

// ctKeepScanStages discards a secret in a timing test: an array of
// secrets, which the sink's copy holds and wipes, and a Secret of a
// number, which is left to the frame's scrub. Each stage calls the test
// as its harness would, with the key's word as its input's bytes.
const ctKeepScanStages = `
@noinline fn kept_secrets(b: u64) -> [60]Secret[u64] {
    let mut x = [60]Secret[u64]{}
    for i in 1..60 { x[i] = (b | (i as u64)) as Secret[u64] }
    return x
}

@noinline fn word_of(s: string) -> u64 {
    let mut w: u64 = 0
    for i in 0..8 as int { w = (w << 8) | s[i] as u64 }
    return w
}

@ct_test(8)
fn discards_secrets(s: string) {
    discard kept_secrets(word_of(s))
}

@ct_test(8)
fn discards_a_secret_word(s: string) {
    discard (word_of(s) | 5) as Secret[u64]
}

@noinline fn bytes_of(b: u64) -> string {
    let mut s = ""
    for i in 0..8 as int { s.push_byte(u8.truncate(b >> ((56 - 8 * i) as u64))) }
    return s
}

@noinline fn array_stage(b: u64) -> u64 {
    discards_secrets(bytes_of(b))
    return scan(b)
}

@noinline fn word_stage(b: u64) -> u64 {
    discards_a_secret_word(bytes_of(b))
    return scan(b)
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64)
    let mut z = [60]u64{}
    discard note(&z)
    discard left(0 as u64)
    let names = ["array", "word"]
    for k in 0..2 {
        let bk = b ^ ((k as u64 + 1) << 12)
        let live = if k == 0 { array_stage(bk) } else { word_stage(bk) }
        let r = scan(bk)
        println(f"{names[k]} at {live / 1000000} {live / 1000 % 1000} {live % 1000} returned {r / 1000000} {r / 1000 % 1000} {r % 1000}")
    }
}
`

// TestCtKeepScrubbed holds what the sink's copy of a discarded secret
// leaves (#1896): a timing test that discards an array of secrets wipes
// the copy it kept, and one that discards a Secret of a number leaves it
// to its frame's scrub, as every Secret of a number is (docs/secrets.md);
// once the test has returned, nothing of either is in the live frames,
// in the dead stack at -O2, or elsewhere. Both backends, -O0 and -O2,
// under the scan of TestSecretForeignBoundary.
func TestCtKeepScrubbed(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the scan needs Linux or macOS (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the stack is not read (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	decls := secretMoveSource[:strings.Index(secretMoveSource, "struct Keys")]
	info, errs := checker.Check(checker.Config{StdRoot: "../../std", Test: true}, "ctkeep_scan.dx", []byte(decls+ctKeepScanStages))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	if len(info.CtTests) != 2 {
		t.Fatalf("%d timing tests, want 2", len(info.CtTests))
	}
	line := regexp.MustCompile(`^(\w+) at (\d+) (\d+) (\d+) returned (\d+) (\d+) (\d+)$`)
	check := func(t *testing.T, bin string, o2 bool) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		seen := 0
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			m := line.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("unexpected line %q in:\n%s", l, out)
			}
			seen++
			t.Logf("%s: %s: at the stage's end: live %s, dead %s, elsewhere %s; once returned: live %s, dead %s, elsewhere %s", t.Name(), m[1], m[2], m[3], m[4], m[5], m[6], m[7])
			if m[2] != "0" || m[4] != "0" {
				t.Errorf("%s: %s: after the timing test, %s of the key's words in the live frames and %s elsewhere", t.Name(), m[1], m[2], m[4])
			}
			if m[5] != "0" || m[7] != "0" || (o2 && m[6] != "0") {
				t.Errorf("%s: %s: once returned, %s of the key's words in the live frames, %s in the dead stack and %s elsewhere", t.Name(), m[1], m[5], m[6], m[7])
			}
		}
		if seen != 2 {
			t.Fatalf("%d lines of 2:\n%s", seen, out)
		}
	}
	// The control: without the copy's wipe and the frames' scrub, the
	// scan finds the array's words, so the test can fail.
	t.Run("control", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		c = strings.ReplaceAll(strings.ReplaceAll(c, " dx_ct_wipe(&ct_v, sizeof ct_v);", ""), "DX_SCRUB_LEAVE();", "(void)0;")
		out, err := exec.Command(compileCAt(t, secretScanFlags("-O0"), secretMoveProbe(t, c))).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		m := regexp.MustCompile(`(?m)^array at (\d+) (\d+) (\d+) returned (\d+) (\d+) (\d+)$`).FindStringSubmatch(string(out))
		if m == nil {
			t.Fatalf("no array line in:\n%s", out)
		}
		if strings.Join(m[1:], "") == "000000" {
			t.Errorf("without the wipe and the scrub the scan finds none of the array's words: the test cannot fail\n%s", out)
		}
		t.Logf("without the wipe and the scrub: %s", m[0])
	})
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(c, "dx_ct_wipe(&ct_v, sizeof ct_v)") {
				t.Fatal("the array's kept copy is not wiped")
			}
			check(t, compileCAt(t, secretScanFlags(level), secretMoveProbe(t, c)), level == "-O2")
		})
		t.Run(fmt.Sprintf("llvm%s", level), func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(clangPath()); err != nil {
				t.Skip("no clang")
			}
			c, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileLLVMAt(t, level, secretScanFlags(), secretMoveProbe(t, c), ll), level == "-O2")
		})
	}
}

// TestCtKeepPlaces holds the LLVM backend's sink to a discarded local:
// a timing test discarding a local int, bool, secret, array, struct and
// its own input gives each to the sink, and the IR compiles at -O0 and
// at -O2. A scalar local's value is a register, not a pointer, and was
// once passed where the sink takes one, which clang refused (#1896).
func TestCtKeepPlaces(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang is not installed")
	}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Test: true}, "testdata/ctkeepplaces")
	if len(errs) > 0 {
		t.Fatal(errs[0])
	}
	if len(info.CtTests) != 6 {
		t.Fatalf("%d timing tests, want 6", len(info.CtTests))
	}
	_, ll, err := GenerateLLVMTests(info)
	if err != nil {
		t.Fatal(err)
	}
	keep := `call void asm sideeffect "", "r,~{memory}"(ptr `
	for _, ct := range info.CtTests {
		// The body is NAME_sb behind a scrubbing entry, else NAME.
		kept := false
		for _, def := range llFuncDefs(ll) {
			name := ct.Func.Name()
			if (strings.Contains(def, "_"+name+"(") || strings.Contains(def, "_"+name+"_sb(")) && strings.Contains(def, keep) {
				kept = true
			}
		}
		if !kept {
			t.Errorf("%s: its body keeps nothing in the IR", ct.Func.Name())
		}
	}
	tmp := t.TempDir()
	src := filepath.Join(tmp, "prog.ll")
	if err := os.WriteFile(src, []byte(ll), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"-O0", "-O2"} {
		if out, err := exec.Command("clang", opt, "-c", "-Wno-override-module", "-o", filepath.Join(tmp, "prog.o"), src).CombinedOutput(); err != nil {
			t.Errorf("clang %s: the IR does not compile: %v\n%s", opt, err, out)
		}
	}
}
