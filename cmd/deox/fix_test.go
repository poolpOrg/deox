package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestFix checks `deox fix`: the fixes of a syntax error and of the
// errors the check finds after it, in rounds, each printed at its line
// in the file as it was; -n and -d writing nothing and exiting 1; what
// is written checking clean; and a second run having nothing to do.
func TestFix(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	const before = `import "strings"
import "math"

fn bump(n: inout int) { n += 1 }

fn main() {
    var a = 1
    let mut b = 2
    let c = 3
    c = 4
    a += b + c
    bump(c)
    let xs: List[int] = []
    spawn fn() { }()
    let s = strings.trim("  x  ", " ")
    print(f"{a} {xs.len()} {s}")
}
`
	const after = `import "strings"

fn bump(n: inout int) { n += 1 }

fn main() {
    mut a = 1
    mut b = 2
    mut c = 3
    c = 4
    a += b + c
    bump(&c)
    let xs: List[int] = List[int]()
    spawn fn() { }
    let s = strings.trim("  x  ", " ")
    print(f"{a} {xs.len()} {s}")
}
`
	const notes = `main.dx:2: Remove the unused import "math"
main.dx:7: Write mut for var
main.dx:8: Write mut for let mut
main.dx:9: Declare c with mut
main.dx:12: Pass it as a mutable borrow: add &
main.dx:13: Write List[int]()
main.dx:14: Spawn the closure: remove the ()
`
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "-n", "main.dx"); code != 1 || out != notes {
		t.Errorf("deox fix -n: exit %d\n%s%s", code, out, errs)
	}
	if out, _, code := cli(t, cache, dir, "", "fix", "-d", "main.dx"); code != 1 || !strings.Contains(out, "+    bump(&c)\n") {
		t.Errorf("deox fix -d: exit %d\n%s", code, out)
	}
	if now, _ := os.ReadFile(path); string(now) != before {
		t.Fatal("deox fix -n or -d wrote the file")
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "."); code != 0 || out != notes {
		t.Errorf("deox fix .: exit %d\n%s%s", code, out, errs)
	}
	if now, _ := os.ReadFile(path); string(now) != after {
		t.Errorf("deox fix wrote:\n%s", now)
	}
	if out, errs, code := cli(t, cache, dir, "", "check", "main.dx"); code != 0 {
		t.Errorf("the fixed file does not check: exit %d\n%s%s", code, out, errs)
	}
	if out, _, code := cli(t, cache, dir, "", "fix", "-n", "..."); code != 0 || out != "" {
		t.Errorf("a second deox fix -n: exit %d\n%s", code, out)
	}
}

// TestFixKeepsImportsUsedInFStrings checks that a package used only
// inside an f-string is not taken for an unused import.
func TestFixKeepsImportsUsedInFStrings(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	src := "import \"strings\"\n\nfn main() {\n    print(f\"{strings.trim(\"  x  \", \" \")} {{ }}\")\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "fix", "-n", "main.dx"); code != 0 || out != "" {
		t.Errorf("deox fix -n: exit %d\n%s%s", code, out, errs)
	}
}

// TestScript checks that a file whose first line is #!/usr/bin/env deox
// runs as a program, its arguments passed on, both executed through its
// #! line and as `deox FILE.dx ARG...`.
func TestScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no #! on Windows")
	}
	cache, dir := t.TempDir(), t.TempDir()
	src := "#!/usr/bin/env deox\n// greet says hello to each argument.\n\nimport \"os\"\n\nfn main() {\n    for a in os.args()[1..] {\n        print(f\"hello, {a}\")\n    }\n}\n"
	path := filepath.Join(dir, "greet.dx")
	if err := os.WriteFile(path, []byte(src), 0o755); err != nil {
		t.Fatal(err)
	}
	const want = "hello, ada\nhello, bob\n"
	if out, errs, code := cli(t, cache, dir, "", "greet.dx", "ada", "bob"); code != 0 || out != want {
		t.Errorf("deox greet.dx: exit %d\n%s%s", code, out, errs)
	}
	cmd := exec.Command("./greet.dx", "ada", "bob")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "PATH="+filepath.Dir(driver(t))+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != want {
		t.Errorf("./greet.dx: %v\n%s", err, out)
	}
	if out, _, code := cli(t, cache, dir, "", "fmt", "-l", "greet.dx"); code != 0 || out != "" {
		t.Errorf("deox fmt -l: the #! line is not kept: exit %d %s", code, out)
	}
	if out, _, code := cli(t, cache, dir, "", "doc", "greet.dx"); code != 0 || strings.Contains(out, "#!") || !strings.Contains(out, "greet says hello") {
		t.Errorf("deox doc: exit %d\n%s", code, out)
	}
}
