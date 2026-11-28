package main

import (
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/repl"
)

// TestRepl runs deox repl on a session given on standard input, which is
// no terminal, so nothing is prompted for, and the inputs are run.
func TestRepl(t *testing.T) {
	t.Parallel()
	cache := t.TempDir()
	in := "import \"math\"\nlet r = math.sqrt(2.0)\nr * r\nr + \"x\"\n:quit\nr\n"
	out, errs, code := cli(t, cache, t.TempDir(), in, "repl")
	if code != 0 {
		t.Fatalf("deox repl: exit %d\n%s", code, errs)
	}
	if want := "r: f64 = 1.41421\nf64 = 2\n"; out != want {
		t.Errorf("deox repl printed\n%s\nwant\n%s", out, want)
	}
	if !strings.HasPrefix(errs, repl.Banner(nil)+"\n") || !strings.Contains(errs, "[4]:1:3: mismatched types") {
		t.Errorf("deox repl's errors:\n%s", errs)
	}
	if _, errs, code := cli(t, cache, t.TempDir(), "", "repl", "x.dx"); code != 2 || !strings.Contains(errs, "takes no argument") {
		t.Errorf("deox repl x.dx: exit %d: %s", code, errs)
	}
}
