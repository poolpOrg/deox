package cgen

import (
	"regexp"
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
