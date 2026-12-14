package main

import (
	"os"
	"os/exec"
	"path/filepath"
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
	if want := "r: float = 1.41421\nfloat = 2\n"; out != want {
		t.Errorf("deox repl printed\n%s\nwant\n%s", out, want)
	}
	if !strings.HasPrefix(errs, repl.Banner(nil)+"\n") || !strings.Contains(errs, "[4]:1:3: mismatched types") {
		t.Errorf("deox repl's errors:\n%s", errs)
	}
	// A function written in assembly is refused where it is declared,
	// and the session goes on without it (docs/asm.md).
	in = "extern \"c\" fn one() -> u64 asm {\n amd64 {\n \"mov rax, 1\"\n \"ret\"\n }\n arm64 {\n \"mov x0, #1\"\n \"ret\"\n }\n}\n40 + 2\n"
	out, errs, code = cli(t, cache, t.TempDir(), in, "repl")
	if code != 0 || out != "int = 42\n" || !strings.Contains(errs, "[1]:1:1: one is written in assembly, which a session does not take: write it in a file") {
		t.Errorf("deox repl with a function in assembly: exit %d\n%s\n%s", code, out, errs)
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
