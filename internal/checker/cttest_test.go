package checker

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCtTestFunctions checks what a @ct_test(N) function may be: N an
// integer literal from 1 to 1<<20, one borrowed string parameter, no
// result or a Result[(), E], and not a test, a bench or a fuzz as well.
func TestCtTestFunctions(t *testing.T) {
	dir := t.TempDir()
	test := `@ct_test fn no_length(s: string) {}
@ct_test(0) fn zero(s: string) {}
@ct_test(1048577) fn too_long(s: string) {}
@ct_test("32") fn quoted(s: string) {}
@ct_test(32) fn takes_an_int(n: int) {}
@ct_test(32) fn owns(s: own string) {}
@ct_test(32) fn returns(s: string) -> int { return 0 }
@ct_test(32) @test fn both(s: string) {}
@ct_test(32) fn fine(s: string) {}
@ct_test(1_024) fn fallible(s: string) -> Result[(), string] { return Ok }
`
	for name, text := range map[string]string{"p.dx": "pub fn f() {}\n", "p_test.dx": test} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info, errs := CheckDir(Config{StdRoot: stdRoot, Test: true}, dir)
	const length = "@ct_test takes the length of the inputs in bytes, an integer literal from 1 to 1048576: @ct_test(32)"
	const sig = "a @ct_test function takes one string parameter, the input, and has no receiver"
	want := map[int]string{
		1: length, 2: length, 3: length, 4: length, 5: sig, 6: sig,
		7: "a @ct_test function returns nothing or a Result[(), E], not int",
		8: "a @ct_test function is not also a @test, a @bench or a @fuzz: it runs as a test already; remove the other",
	}
	for _, e := range errs {
		if e.Pos.Line == 6 && e.Msg != sig {
			continue // own on a string is refused wherever it is written
		}
		if w, ok := want[e.Pos.Line]; !ok || e.Msg != w {
			t.Errorf("unexpected %v", e)
		}
		delete(want, e.Pos.Line)
	}
	for line, w := range want {
		t.Errorf("line %d: no error %q", line, w)
	}
	if len(info.CtTests) != 2 || info.CtTests[0].Func.Name() != "fine" || info.CtTests[0].N != 32 || info.CtTests[1].N != 1024 {
		t.Errorf("timing tests: %+v", info.CtTests)
	}
	if len(info.Tests) != 0 {
		t.Errorf("a @ct_test function is not a @test: %v", info.Tests)
	}
}
