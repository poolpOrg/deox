package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

// TestJupyter runs editors/jupyter/test_client.py with the driver:
// the kernel's client of deox repl -json, and the kernel itself through
// jupyter_client, which CI installs (scripts/ci-jupyter.txt). Where it
// is not installed the kernel's test is skipped, and so is this one,
// saying so.
func TestJupyter(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("inputs are not run on Windows yet (docs/repl.md, step 7)")
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	t.Parallel()
	deox := driver(t)
	script, err := filepath.Abs(filepath.Join("..", "..", "editors", "jupyter", "test_client.py"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(py, "-I", script)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "DEOX="+deox, "DEOX_CACHE="+sharedCache(t))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("test_client.py: %v\n%s", err, out)
	}
	t.Logf("%s", out)
	// The kernel's own test is a skip of this one, which CI, where the
	// modules are installed, does not allow (scripts/test.sh).
	if strings.Contains(string(out), "skipped 'jupyter_client and ipykernel are not installed'") {
		t.Skip("jupyter_client and ipykernel are not installed: the client was tested, the kernel was not")
	}
}
