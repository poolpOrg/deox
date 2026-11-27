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

// TestEmbed checks that an @embed value holds the file's bytes as they
// are, NUL and invalid UTF-8 included, on both backends, and that a
// change to the file alone changes what the next run prints: the file
// is part of what the build depends on.
func TestEmbed(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("data/blob.bin", "\x00\x01\xff\\x41\"{")
	write("main.dx", "@embed(\"data/blob.bin\")\nlet blob: string\n\nfn main() {\n    mut sb = strbuf()\n    for i in 0..blob.len() {\n        sb.push(f\"{blob[i]} \")\n    }\n    print(sb.into_string())\n}\n")
	const want = "0 1 255 92 120 52 49 34 123 \n"
	backends := []string{"-backend=c"}
	if _, err := exec.LookPath("clang"); err == nil {
		backends = append(backends, "-backend=llvm")
	}
	for _, b := range backends {
		if out, errs, code := cli(t, cache, dir, "", "run", b, "main.dx"); code != 0 || out != want {
			t.Errorf("deox run %s: exit %d\n%q\n%s", b, code, out, errs)
		}
	}
	write("data/blob.bin", "A")
	if out, errs, code := cli(t, cache, dir, "", "run", "main.dx"); code != 0 || out != "65 \n" {
		t.Errorf("after the file changed: exit %d\n%q\n%s", code, out, errs)
	}
}

// TestFuzz checks the round of a @fuzz function: the tests run it on
// its corpus, the empty input at least; -fuzz finds an input that makes
// it fail and writes it to testdata/fuzz/NAME; and from then on the
// tests fail on that input, naming it.
func TestFuzz(t *testing.T) {
	if testing.Short() {
		t.Skip("builds for fuzzing and fuzzes")
	}
	if runtime.GOOS == "windows" {
		t.Skip("no -fuzz on Windows")
	}
	cache, dir := t.TempDir(), t.TempDir()
	pkg := filepath.Join(dir, "p")
	if err := os.Mkdir(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	src := "pub fn first(s: string) -> u8 {\n    if s.len() > 0 && s[0] == 'q' { panic(\"q is not handled\") }\n    if s.len() > 0 { return s[0] }\n    return 0\n}\n"
	test := "@fuzz fn first_never_panics(data: string) {\n    discard first(data)\n}\n"
	for name, text := range map[string]string{"p.dx": src, "p_test.dx": test} {
		if err := os.WriteFile(filepath.Join(pkg, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, errs, code := cli(t, cache, dir, "", "test", "p"); code != 0 || !strings.Contains(out, "ok   first_never_panics (1 input") {
		t.Fatalf("deox test before fuzzing: exit %d\n%s%s", code, out, errs)
	}
	out, errs, code := cli(t, cache, dir, "", "test", "-fuzz=first_never_panics", "-fuzztime=60s", "p")
	if code != 1 || !strings.Contains(out, "FAIL first_never_panics: an input makes it fail") {
		t.Fatalf("deox test -fuzz: exit %d\n%s%s", code, out, errs)
	}
	kept := corpusFiles(t, filepath.Join(pkg, "testdata", "fuzz", "first_never_panics"))
	if len(kept) != 1 {
		t.Fatalf("kept: %v", kept)
	}
	if data, _ := os.ReadFile(kept[0]); len(data) == 0 || data[0] != 'q' {
		t.Errorf("the input kept is %q", data)
	}
	out, errs, code = cli(t, cache, dir, "", "test", "p")
	if code != 1 || !strings.Contains(out, "FAIL first_never_panics (2 inputs") || !strings.Contains(out, "input testdata/fuzz/first_never_panics/crash-") || !strings.Contains(out, "q is not handled") {
		t.Errorf("deox test after fuzzing: exit %d\n%s%s", code, out, errs)
	}
	if _, errs, code := cli(t, cache, dir, "", "test", "-fuzz=nothing", "p"); code == 0 || !strings.Contains(errs, "has no @fuzz function nothing; it has first_never_panics") {
		t.Errorf("an unknown name: exit %d\n%s", code, errs)
	}
}

func corpusFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out
}
