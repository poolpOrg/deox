package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFuzzFunctions checks what a @fuzz function may be: one borrowed
// string parameter and no result, and not a test or a bench as well.
// A test build collects the ones that are; another build checks none.
func TestFuzzFunctions(t *testing.T) {
	dir := t.TempDir()
	src := `pub fn f() {}
`
	test := `@fuzz fn takes_an_int(n: int) {}
@fuzz fn returns(s: string) -> int { return 0 }
@fuzz fn owns(s: own string) {}
@fuzz @test fn both(s: string) {}
@fuzz fn fine(s: string) {}
`
	for name, text := range map[string]string{"p.dx": src, "p_test.dx": test} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info, errs := CheckDir(Config{StdRoot: stdRoot, Test: true}, dir)
	const sig = "a @fuzz function takes one string parameter, the input, and returns nothing"
	want := map[int]string{1: sig, 2: sig, 3: sig, 4: "a @fuzz function is not also a @test or a @bench"}
	for _, e := range errs {
		if e.Pos.Line == 3 && strings.Contains(e.Msg, "own says nothing here") {
			continue // own on a string is refused wherever it is written
		}
		if w, ok := want[e.Pos.Line]; !ok || !strings.Contains(e.Msg, w) {
			t.Errorf("unexpected %v", e)
		}
		delete(want, e.Pos.Line)
	}
	for line, w := range want {
		t.Errorf("line %d: no error %q", line, w)
	}
	if len(info.Fuzzes) != 1 || info.Fuzzes[0].Name() != "fine" {
		t.Errorf("fuzz functions: %v", info.Fuzzes)
	}
}
