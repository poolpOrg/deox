package main

import (
	"bytes"
	"debug/elf"
	"errors"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// cli runs the driver with a cache of its own and returns its standard
// output, its standard error and its exit status.
func cli(t *testing.T, cache, dir, stdin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(driver(t), args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	code := 0
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("deox %s: %v", strings.Join(args, " "), err)
		}
		code = ee.ExitCode()
	}
	return out.String(), errs.String(), code
}

// TestCommandListInSync holds the two hand-kept copies of the command
// list, the package comment and the README, to the table they come from.
func TestCommandListInSync(t *testing.T) {
	list := commandList()
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, parser.ParseComments|parser.PackageClauseOnly)
	if err != nil {
		t.Fatal(err)
	}
	if doc := f.Doc.Text(); !strings.Contains(doc, "\t"+strings.ReplaceAll(strings.TrimSuffix(list, "\n"), "\n", "\n\t")+"\n") {
		t.Errorf("the package comment of main.go does not hold the command list of help.go; it must contain, each line after `//\\t`:\n%s", list)
	}
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), "```\n"+list+"```\n") {
		t.Errorf("README.md does not hold the command list of help.go in a code block; it must contain:\n%s", list)
	}
}

// TestHelp checks that every command of the table answers -h and `help`
// with its own text on standard output, and that an unknown command line
// gets the list on standard error.
func TestHelp(t *testing.T) {
	cache := t.TempDir()
	out, _, code := cli(t, cache, "", "", "help")
	if code != 0 || !strings.Contains(out, commandList()) {
		t.Fatalf("deox help: exit %d\n%s", code, out)
	}
	for _, flag := range []string{"-h", "--help"} {
		if got, _, code := cli(t, cache, "", "", flag); code != 0 || got != out {
			t.Errorf("deox %s: exit %d, want the text of deox help:\n%s", flag, code, got)
		}
	}
	seen := map[string]bool{}
	for _, c := range commands {
		if seen[c.name] {
			continue
		}
		seen[c.name] = true
		want, _, code := cli(t, cache, "", "", "help", c.name)
		if code != 0 || !strings.HasPrefix(want, "deox "+c.name) || !strings.Contains(want, c.lines[0]) {
			t.Errorf("deox help %s: exit %d\n%s", c.name, code, want)
		}
		for _, flag := range []string{"-h", "-help", "--help"} {
			if got, errs, code := cli(t, cache, "", "", c.name, flag); code != 0 || got != want || errs != "" {
				t.Errorf("deox %s %s: exit %d, want the text of deox help %s:\n%s%s", c.name, flag, code, c.name, got, errs)
			}
		}
	}
	if _, errs, code := cli(t, cache, "", "", "help", "frobnicate"); code != 2 || !strings.Contains(errs, "no command") {
		t.Errorf("deox help frobnicate: exit %d: %s", code, errs)
	}
	// A mistyped command is one line, not the list (`deox help` has it).
	if out, errs, code := cli(t, cache, "", "", "frobnicate", "x"); code != 2 || out != "" || errs != "deox: there is no command \"frobnicate\"; `deox help` lists them\n" {
		t.Errorf("deox frobnicate x: exit %d, want one line on standard error:\n%s%s", code, out, errs)
	}
}

// TestVersion checks the three spellings, the lines a user reads, and
// that the linker flags of a release win over the toolchain's stamps.
func TestVersion(t *testing.T) {
	cache := t.TempDir()
	out, _, code := cli(t, cache, "", "", "version")
	if code != 0 {
		t.Fatalf("deox version: exit %d\n%s", code, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if !strings.HasPrefix(lines[0], "deox ") || len(strings.Fields(lines[0])) != 2 {
		t.Errorf("the first line is %q, want `deox VERSION`", lines[0])
	}
	for _, key := range []string{"commit: ", "built: ", "go: go", "backend: c", "host: ", "target: ", "cc: "} {
		if !strings.Contains(out, "\n"+key) {
			t.Errorf("deox version has no %q line:\n%s", key, out)
		}
	}
	for _, flag := range []string{"-version", "--version"} {
		if got, _, code := cli(t, cache, "", "", flag); code != 0 || got != out {
			t.Errorf("deox %s: exit %d\n%s", flag, code, got)
		}
	}
	// The compiler it will use is the one the environment names.
	cmd := exec.Command(driver(t), "version")
	cmd.Env = append(os.Environ(), "CC=some-cc-that-is-not-there", "DEOX_OS=", "DEOX_ARCH=")
	got, err := cmd.Output()
	if err != nil || !strings.Contains(string(got), "cc: some-cc-that-is-not-there (not found on PATH)") {
		t.Errorf("CC=some-cc-that-is-not-there deox version: %v\n%s", err, got)
	}

	// A release: what scripts/release.sh links in.
	rel := filepath.Join(t.TempDir(), "deox"+target.Host().ExeSuffix())
	build := exec.Command("go", "build", "-trimpath", "-buildvcs=false",
		"-ldflags=-X main.version=v9.8.7 -X main.commit=0123abc -X main.date=2026-01-02T03:04:05Z", "-o", rel, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building a release driver: %v\n%s", err, out)
	}
	got, err = exec.Command(rel, "version").Output()
	if err != nil || !strings.HasPrefix(string(got), "deox v9.8.7\ncommit: 0123abc\nbuilt: 2026-01-02T03:04:05Z\n") {
		t.Errorf("the release driver says:\n%s(%v)", got, err)
	}
}

// TestStamp checks what a build that is not a release reads from the Go
// toolchain.
func TestStamp(t *testing.T) {
	bi := &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: "abcdef"}, {Key: "vcs.time", Value: "2026-05-06T00:00:00Z"}, {Key: "vcs.modified", Value: "true"}}}
	bi.Main.Version = "(devel)"
	if got, want := stampFrom("", "", "", bi, true), (buildStamp{"devel+dirty", "abcdef", "2026-05-06T00:00:00Z"}); got != want {
		t.Errorf("from VCS stamps: %+v, want %+v", got, want)
	}
	bi.Main.Version = "v1.2.3"
	if got := stampFrom("", "", "", bi, true); got.version != "v1.2.3" {
		t.Errorf("from the module version: %+v", got)
	}
	if got, want := stampFrom("v2.0.0", "c", "d", bi, true), (buildStamp{"v2.0.0", "c", "d"}); got != want {
		t.Errorf("linker flags must win: %+v", got)
	}
	if got, want := stampFrom("", "", "", nil, false), (buildStamp{"devel", "unknown", "unknown"}); got != want {
		t.Errorf("with nothing known: %+v", got)
	}
}

const unformatted = "fn main() {\nprintln(\"hi\")\n        return\n}\n"
const formatted = "fn main() {\n    println(\"hi\")\n    return\n}\n"

// TestFmtStdin checks `deox fmt -`: the formatted text and nothing
// else on standard output, and for a file that does not parse the error
// on standard error, status 1 and no output.
func TestFmtStdin(t *testing.T) {
	cache := t.TempDir()
	out, errs, code := cli(t, cache, "", unformatted, "fmt", "-")
	if code != 0 || out != formatted || errs != "" {
		t.Errorf("deox fmt -: exit %d\nstdout:\n%sstderr:\n%s", code, out, errs)
	}
	out, errs, code = cli(t, cache, "", "fn main( {\n", "fmt", "-")
	if code != 1 || out != "" || !strings.Contains(errs, "<stdin>:1:") {
		t.Errorf("deox fmt - on a syntax error: exit %d\nstdout:\n%sstderr:\n%s", code, out, errs)
	}
	if out, _, code := cli(t, cache, "", unformatted, "fmt", "-l", "-"); code != 1 || out != "<stdin>\n" {
		t.Errorf("deox fmt -l -: exit %d: %s", code, out)
	}
	if out, _, code := cli(t, cache, "", formatted, "fmt", "-d", "-"); code != 0 || out != "" {
		t.Errorf("deox fmt -d - on a formatted file: exit %d: %s", code, out)
	}
}

// TestFmtCheckAndDiff checks that -l, -check and -d change nothing, exit
// 1 exactly when a file would change, and that the diff -d prints is one
// patch(1) applies to get what `deox fmt` writes.
func TestFmtCheckAndDiff(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	good, bad := filepath.Join(dir, "good.dx"), filepath.Join(dir, "bad.dx")
	// Changes far apart, to make more than one hunk.
	var long strings.Builder
	long.WriteString("fn main() {\nprintln(\"first\")\n")
	for i := 0; i < 30; i++ {
		long.WriteString("    println(\"middle\")\n")
	}
	long.WriteString("  println(\"last\")\n    return\n}")
	for path, text := range map[string]string{good: formatted, bad: long.String()} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, flag := range []string{"-l", "-check"} {
		out, errs, code := cli(t, cache, dir, "", "fmt", flag, ".")
		if code != 1 || out != "bad.dx\n" || errs != "" {
			t.Errorf("deox fmt %s .: exit %d\n%s%s", flag, code, out, errs)
		}
		if out, _, code := cli(t, cache, dir, "", "fmt", flag, "good.dx"); code != 0 || out != "" {
			t.Errorf("deox fmt %s good.dx: exit %d\n%s", flag, code, out)
		}
	}
	diff, _, code := cli(t, cache, dir, "", "fmt", "-d", "bad.dx")
	if code != 1 || !strings.HasPrefix(diff, "--- bad.dx.orig\n+++ bad.dx\n@@ -1,5 +1,5 @@\n") || strings.Count(diff, "\n@@ ") != 2 ||
		!strings.Contains(diff, "-println(\"first\")\n+    println(\"first\")\n") || !strings.Contains(diff, "\\ No newline at end of file") {
		t.Errorf("deox fmt -d bad.dx: exit %d\n%s", code, diff)
	}
	if now, _ := os.ReadFile(bad); string(now) != long.String() {
		t.Fatalf("deox fmt -d rewrote the file")
	}
	if _, err := exec.LookPath("patch"); err == nil {
		patched := filepath.Join(dir, "patched.dx")
		if err := os.WriteFile(patched, []byte(long.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		// --binary: a patch built for Windows otherwise writes the
		// file with the line ends of Windows, which fmt never does.
		cmd := exec.Command("patch", "--binary", "-s", patched)
		cmd.Stdin = strings.NewReader(diff)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("patch does not take the diff: %v\n%s\n%s", err, out, diff)
		}
		if _, _, code := cli(t, cache, dir, "", "fmt", "bad.dx"); code != 0 {
			t.Fatalf("deox fmt bad.dx: exit %d", code)
		}
		a, _ := os.ReadFile(patched)
		b, _ := os.ReadFile(bad)
		if string(a) != string(b) {
			t.Errorf("the patched file is not what deox fmt writes:\n%q\n---\n%q", a, b)
		}
	}
	if _, errs, code := cli(t, cache, dir, "", "fmt", "-x", "good.dx"); code != 2 || !strings.Contains(errs, "unknown flag -x") {
		t.Errorf("deox fmt -x: exit %d: %s", code, errs)
	}
}

// TestUnifiedDiff checks the hunk headers at the edges of a file.
func TestUnifiedDiff(t *testing.T) {
	for _, c := range []struct{ a, b, want string }{
		{"a\n", "a\n", ""},
		{"", "a\n", "--- x\n+++ y\n@@ -0,0 +1,1 @@\n+a\n"},
		{"a\n", "", "--- x\n+++ y\n@@ -1,1 +0,0 @@\n-a\n"},
		{"a\nb\nc\n", "a\nB\nc\n", "--- x\n+++ y\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n"},
	} {
		if got := unifiedDiff("x", "y", c.a, c.b); got != c.want {
			t.Errorf("unifiedDiff(%q, %q):\n%s\nwant:\n%s", c.a, c.b, got, c.want)
		}
	}
}

// TestEnvAndClean checks that env reports the cache the environment
// names, that clean removes what a build left there and nothing else,
// and that the dependencies stay unless -modcache asks.
func TestEnvAndClean(t *testing.T) {
	t.Parallel()
	cache, dir := t.TempDir(), t.TempDir()
	out, _, code := cli(t, cache, dir, "", "env")
	// A value a shell would not read as it stands is quoted for it: a
	// path of Windows, with its backslashes.
	if code != 0 || !(strings.Contains(out, "DEOX_CACHE="+cache+"\n") || strings.Contains(out, "DEOX_CACHE='"+cache+"'\n")) || !strings.Contains(out, "\nCC=") || !strings.Contains(out, "\nTARGET=") {
		t.Fatalf("deox env: exit %d\n%s", code, out)
	}
	if out, _, code := cli(t, cache, dir, "", "env", "DEOX_CACHE", "BACKEND"); code != 0 || out != cache+"\nc\n" {
		t.Errorf("deox env DEOX_CACHE BACKEND: exit %d\n%s", code, out)
	}
	if _, errs, code := cli(t, cache, dir, "", "env", "NOPE"); code != 2 || !strings.Contains(errs, "no setting NOPE") {
		t.Errorf("deox env NOPE: exit %d: %s", code, errs)
	}
	src := filepath.Join(dir, "p.dx")
	if err := os.WriteFile(src, []byte(formatted), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, code := cli(t, cache, dir, "", "build", "-o", filepath.Join(dir, "p"), src); code != 0 {
		t.Fatalf("deox build: exit %d: %s", code, errs)
	}
	// Something of the user's in the cache directory, and a fetched module.
	keep := filepath.Join(cache, "mine.txt")
	mod := filepath.Join(cache, "mod", "example.org", "m@abc")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The test runner's compiled runtimes (internal/testrun), which
	// nothing else removes.
	if err := os.MkdirAll(filepath.Join(cache, "rt-test"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "rt-test", "k.o"), []byte("o"), 0o644); err != nil {
		t.Fatal(err)
	}
	// What macOS's xcrun shim was found to run (internal/target, #2205).
	if err := os.MkdirAll(filepath.Join(cache, "shim"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "shim", "k"), []byte("/x/clang\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	listed, _, code := cli(t, cache, dir, "", "clean", "-n")
	if code != 0 || !strings.Contains(listed, filepath.Join(cache, "obj")+"\n") || strings.Contains(listed, "mod") {
		t.Errorf("deox clean -n: exit %d\n%s", code, listed)
	}
	if _, err := os.Stat(filepath.Join(cache, "obj")); err != nil {
		t.Fatalf("deox clean -n removed the objects")
	}
	if _, errs, code := cli(t, cache, dir, "", "clean"); code != 0 {
		t.Fatalf("deox clean: exit %d: %s", code, errs)
	}
	for _, d := range []string{"obj", "bin", "rt", "rt-test", "std", "shim"} {
		if _, err := os.Stat(filepath.Join(cache, d)); err == nil {
			t.Errorf("deox clean left %s", d)
		}
	}
	for _, p := range []string{keep, mod} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("deox clean removed %s", p)
		}
	}
	if _, _, code := cli(t, cache, dir, "", "clean", "-modcache"); code != 0 {
		t.Fatalf("deox clean -modcache: exit %d", code)
	}
	if _, err := os.Stat(filepath.Join(cache, "mod")); err == nil {
		t.Errorf("deox clean -modcache left the modules")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("deox clean -modcache removed %s", keep)
	}
}

// TestRun checks that run builds and runs, hands over the arguments,
// the standard input and the exit status, and leaves nothing in the
// directory of the source.
func TestRun(t *testing.T) {
	t.Parallel()
	cache, dir := t.TempDir(), t.TempDir()
	src := filepath.Join(dir, "echo.dx")
	prog := `import "io"
import "os"
import "strings"

fn main() -> Result[(), io.Error] {
    let args = os.args()
    for i in 1..args.len() {
        println(args[i])
    }
    let mut input = os.stdin()
    let text = io.read_all(&input)?
    if text.len() > 0 {
        println(strings.trim(text, "\n"))
    }
    if args.len() > 1 && args[1] == "fail" {
        os.exit(7)
    }
    return Ok(())
}
`
	if err := os.WriteFile(src, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errs, code := cli(t, cache, dir, "from stdin\n", "run", "echo.dx", "-h", "two words")
	if code != 0 || out != "-h\ntwo words\nfrom stdin\n" {
		t.Fatalf("deox run echo.dx -h 'two words': exit %d\n%s%s", code, out, errs)
	}
	if out, _, code := cli(t, cache, dir, "", "run", "echo.dx", "fail"); code != 7 || out != "fail\n" {
		t.Errorf("deox run echo.dx fail: exit %d, want the program's 7\n%s", code, out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("deox run left files beside the source: %v %v", entries, err)
	}
	if left, _ := os.ReadDir(filepath.Join(cache, "run")); len(left) != 0 {
		t.Errorf("deox run left %d executables in the cache", len(left))
	}
	if _, errs, code := cli(t, cache, dir, "", "run", "-g", "echo.dx"); code != 2 || !strings.Contains(errs, "unknown flag -g") {
		t.Errorf("deox run -g: exit %d: %s", code, errs)
	}
	if _, errs, code := cli(t, cache, dir, "", "run", "none.dx"); code != 1 || !strings.Contains(errs, "none.dx") {
		t.Errorf("deox run none.dx: exit %d: %s", code, errs)
	}
}

// TestRunInPlace checks that run executes the cached executable where
// it lies: while an unchanged program runs, run/ holds no copy of it,
// and the one file in bin/ is not written again. Two runs that build
// one program side by side both succeed.
func TestRunInPlace(t *testing.T) {
	t.Parallel()
	cache, dir := t.TempDir(), t.TempDir()
	prog := `import "io"
import "os"

fn main() -> Result[(), io.Error] {
    println("ready")
    let mut input = os.stdin()
    let text = io.read_all(&input)?
    println(text)
    return Ok(())
}
`
	if err := os.WriteFile(filepath.Join(dir, "wait.dx"), []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	// Two at once into an empty cache: each links its own file, and
	// both rename it into place.
	type result struct {
		out, errs string
		code      int
	}
	done := make(chan result, 2)
	for range 2 {
		go func() {
			out, errs, code := cli(t, cache, dir, "x\n", "run", "wait.dx")
			done <- result{out, errs, code}
		}()
	}
	for range 2 {
		if r := <-done; r.code != 0 || r.out != "ready\nx\n\n" {
			t.Fatalf("deox run wait.dx, two at once: exit %d\n%s%s", r.code, r.out, r.errs)
		}
	}
	bins, _ := os.ReadDir(filepath.Join(cache, "bin"))
	if len(bins) != 1 {
		t.Fatalf("%d executables in the cache's bin/ after two runs of one program, want 1", len(bins))
	}
	before, err := bins[0].Info()
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(driver(t), "run", "wait.dx")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make([]byte, len("ready\n"))
	if _, err := io.ReadFull(stdout, ready); err != nil || string(ready) != "ready\n" {
		t.Fatalf("the program did not start: %q %v", ready, err)
	}
	// The program is running, from the cache.
	if left, _ := os.ReadDir(filepath.Join(cache, "run")); len(left) != 0 {
		t.Errorf("while an unchanged program runs, run/ holds %d files, want none: it was copied out of the cache", len(left))
	}
	stdin.Close()
	io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("deox run wait.dx: %v", err)
	}
	after, err := os.Stat(filepath.Join(cache, "bin", bins[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Errorf("the cached executable was written again by a run of an unchanged program")
	}
}

// TestScriptCache checks that run finds a lone file's executable by
// the file's own key, before anything is parsed: once the unpacked
// standard library no longer parses, an unchanged script still runs,
// and an edit, another $DEOX_CFLAGS, -backend, -O or $DEOX_STD tree
// reaches the front end and fails there. A file that imports a package
// of its own is never recorded.
func TestScriptCache(t *testing.T) {
	t.Parallel()
	cache, dir := t.TempDir(), t.TempDir()
	var base []string
	for _, e := range os.Environ() {
		if k, _, _ := strings.Cut(e, "="); k != "DEOX_STD" && k != "DEOX_CFLAGS" && k != "DEOX_MODE" && k != "DEOX_CACHE" {
			base = append(base, e)
		}
	}
	base = append(base, "DEOX_CACHE="+cache)
	run := func(env []string, args ...string) (string, string, int) {
		t.Helper()
		cmd := exec.Command(driver(t), append([]string{"run"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(append([]string{}, base...), env...)
		var out, errs bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errs
		err := cmd.Run()
		var ee *exec.ExitError
		if err != nil && !errors.As(err, &ee) {
			t.Fatalf("deox run %s: %v", strings.Join(args, " "), err)
		}
		return out.String(), errs.String(), cmd.ProcessState.ExitCode()
	}
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	keys := func() int {
		t.Helper()
		entries, _ := os.ReadDir(filepath.Join(cache, "script"))
		n := 0
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "self-") {
				n++
			}
		}
		return n
	}
	write("s.dx", "fn main() {\n    println(\"hi\")\n}\n")
	write("own/deox.mod", "module example.com/own\n")
	write("own/lib/lib.dx", "pub fn word() -> string {\n    return \"own\"\n}\n")
	write("own/main.dx", "import \"example.com/own/lib\"\n\nfn main() {\n    println(lib.word())\n}\n")
	for range 2 {
		if out, errs, code := run(nil, "s.dx"); code != 0 || out != "hi\n" {
			t.Fatalf("deox run s.dx: exit %d\n%s%s", code, out, errs)
		}
	}
	if out, errs, code := run(nil, "own/main.dx"); code != 0 || out != "own\n" {
		t.Fatalf("deox run own/main.dx: exit %d\n%s%s", code, out, errs)
	}
	if n := keys(); n != 1 {
		t.Fatalf("%d keys in the cache's script/ after running a lone script and a file that imports its own package, want 1", n)
	}

	// The front end now fails wherever it runs.
	preludes, _ := filepath.Glob(filepath.Join(cache, "std", "*", "prelude", "*.dx"))
	if len(preludes) == 0 {
		t.Fatal("no unpacked prelude in the cache")
	}
	for _, p := range preludes {
		if err := os.WriteFile(p, []byte("this is not deox\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, errs, code := run(nil, "s.dx"); code != 0 || out != "hi\n" {
		t.Fatalf("deox run s.dx, unchanged: exit %d, want the cached program run without the front end\n%s%s", code, out, errs)
	}
	for _, c := range []struct {
		what string
		env  []string
		args []string
	}{
		{"another $DEOX_CFLAGS", []string{"DEOX_CFLAGS=-DDX_SCRIPT_TEST"}, []string{"s.dx"}},
		{"-backend=llvm", nil, []string{"-backend=llvm", "s.dx"}},
		{"-O", nil, []string{"-O", "s.dx"}},
		{"a file that imports a package of its own", nil, []string{"own/main.dx"}},
	} {
		if out, errs, code := run(c.env, c.args...); code == 0 || !strings.Contains(errs, "prelude") {
			t.Errorf("deox run with %s: exit %d, want the front end to run and fail on the prelude\n%s%s", c.what, code, out, errs)
		}
	}
	write("s.dx", "fn main() {\n    println(\"hi again\")\n}\n")
	if out, errs, code := run(nil, "s.dx"); code == 0 || !strings.Contains(errs, "prelude") {
		t.Errorf("deox run s.dx, edited: exit %d, want the front end to run and fail on the prelude\n%s%s", code, out, errs)
	}

	// A $DEOX_STD tree is in the key by its content.
	std := t.TempDir()
	if err := os.CopyFS(std, os.DirFS(filepath.Join("..", "..", "std"))); err != nil {
		t.Fatal(err)
	}
	write("s.dx", "fn main() {\n    println(\"hi\")\n}\n")
	env := []string{"DEOX_STD=" + std}
	for range 2 {
		if out, errs, code := run(env, "s.dx"); code != 0 || out != "hi\n" {
			t.Fatalf("deox run s.dx with $DEOX_STD: exit %d\n%s%s", code, out, errs)
		}
	}
	if err := os.WriteFile(filepath.Join(std, "prelude", "prelude.dx"), []byte("this is not deox\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := run(env, "s.dx"); code == 0 || !strings.Contains(errs, "prelude") {
		t.Errorf("deox run s.dx, $DEOX_STD edited: exit %d, want the front end to run and fail on the prelude\n%s%s", code, out, errs)
	}
}

// TestCompletion checks that each script names every command and the
// flags of one, and that the shells that are installed accept theirs:
// bash by completing with it, the others by parsing it.
func TestCompletion(t *testing.T) {
	cache := t.TempDir()
	scripts := map[string]string{}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		out, errs, code := cli(t, cache, "", "", "completion", shell)
		if code != 0 || errs != "" {
			t.Fatalf("deox completion %s: exit %d: %s", shell, code, errs)
		}
		for _, c := range commands {
			if !strings.Contains(out, c.name) {
				t.Errorf("the %s completion does not name %s", shell, c.name)
			}
		}
		if !strings.Contains(out, "coverprofile") {
			t.Errorf("the %s completion has no flag of test", shell)
		}
		scripts[shell] = out
	}
	if _, errs, code := cli(t, cache, "", "", "completion", "tcsh"); code != 2 || !strings.Contains(errs, "bash, zsh and fish") {
		t.Errorf("deox completion tcsh: exit %d: %s", code, errs)
	}
	if _, err := exec.LookPath("bash"); err == nil {
		complete := func(words ...string) string {
			script := scripts["bash"] + "\nCOMP_WORDS=(" + strings.Join(words, " ") + ")\nCOMP_CWORD=$((${#COMP_WORDS[@]}-1))\n_deox\nprintf '%s\\n' \"${COMPREPLY[@]}\"\n"
			out, err := exec.Command("bash", "-c", script).CombinedOutput()
			if err != nil {
				t.Fatalf("bash does not run the completion: %v\n%s", err, out)
			}
			return string(out)
		}
		if got := complete("deox", "bu"); got != "build \n" {
			t.Errorf("bash completes `deox bu` to %q", got)
		}
		if got := complete("deox", "test", "-coverpr"); got != "-coverprofile=\n" {
			t.Errorf("bash completes `deox test -coverpr` to %q", got)
		}
		if got := complete("deox", "help", "comp"); !strings.HasPrefix(got, "completion \n") {
			t.Errorf("bash completes `deox help comp` to %q", got)
		}
	}
	for shell, check := range map[string][]string{"zsh": {"zsh", "-n"}, "fish": {"fish", "--no-execute"}} {
		if _, err := exec.LookPath(shell); err != nil {
			continue
		}
		path := filepath.Join(t.TempDir(), "completion")
		if err := os.WriteFile(path, []byte(scripts[shell]), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(check[0], append(check[1:], path)...).CombinedOutput(); err != nil {
			t.Errorf("%s does not parse its completion: %v\n%s", shell, err, out)
		}
	}
}

// TestUnusedTablesAreDropped checks that a release build leaves out the
// package-level tables the program does not read: importing unicode
// for one function costs a few kilobytes, not the whole of its tables,
// under both backends; and that the builds whose data nothing in the
// program refers to still hold it: the debug description of a -g
// build, the counters of a -cover build.
// loadedSize is what an ELF program's sections hold in memory, its
// code, constants and data, without what is only zeroed (.bss) and
// without the padding between segments: on arm64 GNU ld starts the
// data a 64 KiB page further into the file once the code passes a
// page, and the file then grows by that much for a few bytes of code.
func loadedSize(t *testing.T, bin string) int64 {
	t.Helper()
	f, err := elf.Open(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var n int64
	for _, s := range f.Sections {
		if s.Flags&elf.SHF_ALLOC != 0 && s.Type != elf.SHT_NOBITS {
			n += int64(s.Size)
		}
	}
	return n
}

func TestUnusedTablesAreDropped(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("measured where the linker is GNU ld or lld for ELF")
	}
	dir, cache := t.TempDir(), t.TempDir()
	plain := filepath.Join(dir, "plain.dx")
	uni := filepath.Join(dir, "uni.dx")
	os.WriteFile(plain, []byte("fn main() {\n    println(\"hello\")\n}\n"), 0o644)
	os.WriteFile(uni, []byte("import \"unicode\"\n\nfn main() {\n    println(f\"hello {unicode.is_letter('a')}\")\n}\n"), 0o644)
	size := func(src string, flags ...string) int64 {
		t.Helper()
		bin := filepath.Join(dir, "bin")
		args := append(append([]string{"build"}, flags...), "-o", bin, src)
		if _, errs, code := cli(t, cache, dir, "", args...); code != 0 {
			t.Fatalf("build %v: %s", flags, errs)
		}
		out, err := exec.Command(bin).Output()
		if err != nil || !strings.HasPrefix(string(out), "hello") {
			t.Fatalf("build %v: the program printed %q, %v", flags, out, err)
		}
		return loadedSize(t, bin)
	}
	backends := []string{"-backend=c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "-backend=llvm")
	}
	for _, b := range backends {
		base, with := size(plain, b), size(uni, b)
		if with-base > 40<<10 {
			t.Errorf("%s: importing unicode for one function adds %d bytes to hello (%d to %d); its unused tables are linked", b, with-base, base, with)
		}
		// Built for a debugger, for coverage and for profiles, the
		// program still runs.
		size(uni, b, "-g")
		size(uni, b, "-profile")
	}
	bin := filepath.Join(dir, "bin")
	if _, errs, code := cli(t, cache, dir, "", "build", "-g", "-o", bin, uni); code != 0 {
		t.Fatalf("build -g: %s", errs)
	}
	if out, err := exec.Command("objdump", "-h", bin).Output(); err == nil && !strings.Contains(string(out), ".deox_debug") {
		t.Errorf("a -g build has no .deox_debug section")
	}
}

// TestTestHonoursCFlags checks that deox test compiles with
// $DEOX_CFLAGS as deox build does, so that the tests of a package
// run under a sanitizer without a wrapper around the compiler: a flag
// that cannot work fails the build with the compiler's words, and one
// that defines a macro changes nothing.
func TestTestHonoursCFlags(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(dir, "p.dx"), []byte("pub fn one() -> int { return 1 }\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "p_test.dx"), []byte("@test fn is_one() {\n    assert(one() == 1, \"one\")\n}\n"), 0o644)
	run := func(flags string) (string, error) {
		cmd := exec.Command(driver(t), "test", dir)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_CFLAGS="+flags)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("-DDEOX_TEST_MARKER=1"); err != nil || !strings.Contains(out, "1 passed") {
		t.Errorf("with a harmless flag: %v\n%s", err, out)
	}
	out, err := run("-include /no/such/deox-marker.h")
	if err == nil || !strings.Contains(out, "deox-marker.h") {
		t.Errorf("a flag that must fail the compilation did not reach the compiler: %v\n%s", err, out)
	}
}

// TestSanitizerKnowsTheTaskStacks runs a package's tests under
// AddressSanitizer: tasks that park and resume on other threads, a
// callback from C, a call on a larger stack, a recursion sized by
// runtime.stack_remaining, and a task that is still parked, holding
// memory, when the process ends. Before the runtime told the sanitizer
// of its stacks these were reports of wild writes, stack overflows the
// prologue check had not seen, and leaks. Under either backend: the
// LLVM backend's own code is instrumented as the C backend's is (#501).
func TestSanitizerKnowsTheTaskStacks(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	for _, b := range []string{"c", "llvm"} {
		t.Run(b, func(t *testing.T) {
			if b == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			sanitizerKnowsTheTaskStacks(t, b)
		})
	}
}

func sanitizerKnowsTheTaskStacks(t *testing.T, backend string) {
	dir, cache := t.TempDir(), t.TempDir()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "p.dx"), []byte("pub fn one() -> int { return 1 }\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "p_test.dx"), []byte(sanitizerTests), 0o644)
	cmd := exec.Command(driver(t), "test", "-backend="+backend, dir)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address,undefined")
	out, err := cmd.CombinedOutput()
	if err != nil && !strings.Contains(string(out), "passed") && (strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize")) && !strings.Contains(string(out), "ERROR: ") {
		t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
	}
	if err != nil || !strings.Contains(string(out), "ok: 6 passed") {
		t.Errorf("under AddressSanitizer: %v\n%s", err, out)
	}
}

const sanitizerTests = `import "ffi"
import "net"
import "runtime"
import "sync"
import "task"
import "time"

fn relay(from: chan int, to: chan int) {
    for v in from { to <- v + 1 }
    close(to)
}

@test fn tasks_hand_values_on() {
    let first = chan int()
    let mut last = first
    let relays = task.group()
    for _ in 0..20 {
        let next = chan int()
        let (from, to) = (last, next)
        relays.start(fn() { relay(from, to) })
        last = next
    }
    let feed = first
    relays.start(fn() {
        for i in 0..200 {
            feed <- i
            if i % 50 == 0 { time.sleep(time.millisecond) }
        }
        close(feed)
    })
    let mut sum = 0
    for v in last { sum += v }
    assert(sum == 199 * 200 / 2 + 200 * 20, f"the sum through twenty tasks: {sum}")
}

fn cmp(a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int {
    let mut x: ffi.c_int = 0
    let mut y: ffi.c_int = 0
    unsafe {
        x = *ffi.as_ptr[ffi.c_int](a)
        y = *ffi.as_ptr[ffi.c_int](b)
    }
    let label = f"{x as int} against {y as int}"
    if label.len() == 0 { return 0 as ffi.c_int }
    if x < y { return -1 as ffi.c_int }
    if x > y { return 1 as ffi.c_int }
    return 0 as ffi.c_int
}

extern "c" fn qsort(base: *ffi.c_void, n: int, width: int, cmp: extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int)

@test fn c_calls_back() {
    let mut xs: [8]ffi.c_int = [3, 1, 2, 8, 5, 7, 4, 6]
    unsafe { qsort(ffi.as_void[ffi.c_int](&xs[0]), 8, 4, cmp) }
    assert(xs[0] as int == 1 && xs[7] as int == 8, "sorted through a callback")
}

fn down(n: int, low: mut int) -> int {
    if n == 0 {
        low = runtime.stack_remaining()
        return 0
    }
    return down(n - 1, &low) + 1
}

@test fn a_recursion_is_sized_by_the_room_there_is() {
    let mut low: int = 0
    let before = runtime.stack_remaining()
    down(64, &low)
    let cost = (before - low) / 64 + 1
    let deep = runtime.with_stack_get(16 << 20, fn() => (runtime.stack_remaining() / 4 * 3 / cost) as int)
    assert(deep > 10000, f"16 MiB hold {deep} levels of {cost} bytes")
    let mut at_bottom: int = 0
    assert(runtime.with_stack_get(16 << 20, fn() => down(deep, &at_bottom)) == deep, "as deep as that")
    assert(at_bottom > 0, "with room to spare")
}

fn wait_long(names: List[string], done: sync.WaitGroup) {
    done.done()
    time.sleep(time.hour)
    println(names.get(0) or "")
}

@test fn a_task_parked_at_the_end_leaks_nothing() {
    let mut names = [string][]
    for i in 0..100 { names.push(f"a name that is on the heap {i}") }
    let done = sync.wait_group()
    done.add(1)
    // The task holds a copy of its group, so that the test's is not the
    // last: the test returns and leaves it parked.
    let g = task.group()
    let (held, d) = (g, done.copy())
    g.start(fn() {
        if !held.is_cancelled() { wait_long(names, d) }
    })
    done.wait()
}

fn answer(l: mut net.Listener) {
    loop {
        let mut conn = l.accept() or return
        conn.set_stop(time.after(time.second))
        let asked = conn.read(100) or ""
        conn.write(asked) or return
        conn.close()
    }
}

@test fn a_closed_connection_lets_go_of_its_stop_channel() {
    let l = net.listen("127.0.0.1:0") or panic("a listener")
    let addr = l.addr()
    let server = task.group()
    let mut listener = l
    server.start(fn() { answer(&listener) })
    for i in 0..20 {
        let mut conn = net.dial(addr) or panic("a connection")
        conn.set_stop(time.after(time.second))
        conn.write(f"ping {i}") or panic("a write")
        assert((conn.read(100) or "") == f"ping {i}", "the echo")
        conn.close()
    }
}

@test fn the_package_under_test_is_there() {
    assert(one() == 1, "one")
}
`

// TestCacheDirIsTheTargets: the driver's cache directory is
// target.CacheDir, the one the test runner's runtimes and the xcrun
// shim's answers are kept in, so that `deox env` names and `deox clean`
// empties them with $DEOX_CACHE unset too (#2213).
func TestCacheDirIsTheTargets(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEOX_CACHE", "")
	t.Setenv("XDG_CACHE_HOME", "")
	if got, want := cacheDir(), target.CacheDir(); got != want {
		t.Errorf("the driver's cache is %s, target.CacheDir %s", got, want)
	}
}

// TestPlantedCacheNotTrusted: with no home and no $DEOX_CACHE, the
// cache used to be one name in the temporary directory, the same for
// every user, so that another user could plant an executable there
// that `deox run` then ran (#2215). The cache is now this user's own
// (deox-cache-UID, made 0700); one that anyone can write into is
// refused with a word on stderr, and the build caches in a directory
// of its own, removed when it ends.
func TestPlantedCacheNotTrusted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("owner and mode are Unix's")
	}
	tmp, dir := t.TempDir(), t.TempDir()
	src := filepath.Join(dir, "hello.dx")
	if err := os.WriteFile(src, []byte("fn main() { println(\"the real program\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Another user's run fills the shared name, as the old fallback did,
	// and its executables are replaced with one of the planter's.
	shared := filepath.Join(tmp, "deox-cache")
	if out, errs, code := cli(t, shared, dir, "", "run", src); code != 0 || out != "the real program\n" {
		t.Fatalf("deox run with DEOX_CACHE: exit %d, %q\n%s", code, out, errs)
	}
	bins, _ := filepath.Glob(filepath.Join(shared, "bin", "*"))
	if len(bins) == 0 {
		t.Fatalf("no executable recorded in %s", shared)
	}
	for _, b := range bins {
		// Removed first: the file may still be open where it ran.
		os.Remove(b)
		if err := os.WriteFile(b, []byte("#!/bin/sh\necho planted\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The per-user name too, as another user can make it first: a copy
	// of the planted cache that anyone can write into.
	own := filepath.Join(tmp, "deox-cache-"+strconv.Itoa(os.Getuid()))
	if err := os.CopyFS(own, os.DirFS(shared)); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{shared, own} {
		if err := os.Chmod(d, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(driver(t), "run", src)
	cmd.Dir = dir
	for _, kv := range os.Environ() {
		switch strings.SplitN(kv, "=", 2)[0] {
		case "HOME", "DEOX_CACHE", "XDG_CACHE_HOME", "TMPDIR":
			continue
		}
		cmd.Env = append(cmd.Env, kv)
	}
	cmd.Env = append(cmd.Env, "TMPDIR="+tmp)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		t.Fatalf("deox run with no home: %v\n%s", err, errs.String())
	}
	if out.String() != "the real program\n" {
		t.Errorf("deox run with no home ran %q, want the real program: a planted executable was run", out.String())
	}
	if n := strings.Count(errs.String(), "not caching in "+own+":"); n != 1 {
		t.Errorf("the refused cache %s was named %d times on stderr, want once:\n%s", own, n, errs.String())
	}
	left, _ := filepath.Glob(filepath.Join(tmp, "deox-nocache-*"))
	if len(left) > 0 {
		t.Errorf("the run's own cache was left behind: %v", left)
	}
	// deox env names the refused directory, not the run's own, gone.
	envc := exec.Command(driver(t), "env", "DEOX_CACHE")
	envc.Dir, envc.Env = dir, cmd.Env
	if got, err := envc.Output(); err != nil || strings.TrimSpace(string(got)) != own {
		t.Errorf("deox env DEOX_CACHE with the cache refused: %q, %v; want %s", got, err, own)
	}
	// The other commands that build, each ending its own way: a return
	// from main or a quit. None leaves its cache behind.
	pkg := filepath.Join(dir, "pkg")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "p_test.dx"), []byte("@test fn runs() { assert(1 + 1 == 2) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"build", "-o", filepath.Join(dir, "hello.out"), src},
		{"test", pkg},
		{"check", src},
	} {
		c := exec.Command(driver(t), args...)
		c.Dir, c.Env = dir, cmd.Env
		if out, err := c.CombinedOutput(); err != nil {
			t.Errorf("deox %s with no home: %v\n%s", args[0], err, out)
		}
		if left, _ := filepath.Glob(filepath.Join(tmp, "deox-nocache-*")); len(left) > 0 {
			t.Errorf("deox %s left its own cache behind: %v", args[0], left)
			for _, l := range left {
				os.RemoveAll(l)
			}
		}
	}
}

// TestCleanOnlyTheUsersOwn: deox clean empties the cache deox env
// names when it is this user's own, refused for its mode or not; one
// that is not (here a link to nothing; another user's link is in
// internal/target's TestCacheOwnership) is named and left, with a
// failing status (#2215).
func TestCleanOnlyTheUsersOwn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("owner and mode are Unix's")
	}
	dir := t.TempDir()
	open := filepath.Join(t.TempDir(), "open")
	if err := os.MkdirAll(filepath.Join(open, "obj"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, errs, code := cli(t, open, dir, "", "clean"); code != 0 {
		t.Errorf("deox clean of a cache of the user's own, refused for its mode: exit %d\n%s", code, errs)
	}
	if _, err := os.Stat(filepath.Join(open, "obj")); err == nil {
		t.Errorf("deox clean left the objects of a cache of the user's own")
	}
	dangling := filepath.Join(t.TempDir(), "dangling")
	if err := os.Symlink(filepath.Join(dir, "nowhere"), dangling); err != nil {
		t.Fatal(err)
	}
	_, errs, code := cli(t, dangling, dir, "", "clean")
	if code == 0 || !strings.Contains(errs, "not emptying "+dangling) {
		t.Errorf("deox clean of a link to nothing: exit %d\n%s", code, errs)
	}
}

// TestCleanThroughAPlantedLink: with no home, deox clean's place is
// deox-cache-UID in the temporary directory, a name another user can
// make first, as a link into this user's files. Clean must not empty
// what such a link points to: it leaves a place that is a link, or a
// directory another user owns, and says so (#2215). A link of another
// user's cannot be made here without root; this one is the test's own,
// which clean refuses all the same, any link being refused: what it
// checks is that clean empties nothing through a link. Another user's
// directory is covered in internal/target's TestCleanable.
func TestCleanThroughAPlantedLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("owner and mode are Unix's")
	}
	tmp, dir := t.TempDir(), t.TempDir()
	victim := filepath.Join(t.TempDir(), "project")
	for _, d := range []string{"obj", "bin"} {
		if err := os.MkdirAll(filepath.Join(victim, d), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(victim, d, "keep"), []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	own := filepath.Join(tmp, "deox-cache-"+strconv.Itoa(os.Getuid()))
	if err := os.Symlink(victim, own); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(driver(t), "clean")
	cmd.Dir = dir
	for _, kv := range os.Environ() {
		switch strings.SplitN(kv, "=", 2)[0] {
		case "HOME", "DEOX_CACHE", "XDG_CACHE_HOME", "TMPDIR":
			continue
		}
		cmd.Env = append(cmd.Env, kv)
	}
	cmd.Env = append(cmd.Env, "TMPDIR="+tmp)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Errorf("deox clean through a link at the no-home name succeeded:\n%s", out)
	}
	if !strings.Contains(string(out), "not emptying "+own) {
		t.Errorf("deox clean did not say what it left:\n%s", out)
	}
	for _, d := range []string{"obj", "bin"} {
		if _, err := os.Stat(filepath.Join(victim, d, "keep")); err != nil {
			t.Errorf("deox clean removed %s through the link: %v", filepath.Join(victim, d), err)
		}
	}
}

// TestCleanModcacheThroughALink: the module cache goes through the
// same refusal as the build cache. With DEOX_CACHE a link of the
// user's own, `deox clean -modcache` names the link once, fails, and
// removes nothing through it, the modules included; `-n` lists
// nothing there (#2221).
func TestCleanModcacheThroughALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("owner and mode are Unix's")
	}
	c, dir := t.TempDir(), t.TempDir()
	real, link := filepath.Join(c, "real"), filepath.Join(c, "link")
	for _, f := range []string{"mod/m/f", "bin/keep"} {
		p := filepath.Join(real, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"clean", "-n", "-modcache"}, {"clean", "-modcache"}} {
		cmd := exec.Command(driver(t), args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+link)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err == nil {
			t.Errorf("deox %s with a linked cache succeeded", strings.Join(args, " "))
		}
		if stdout.Len() != 0 {
			t.Errorf("deox %s lists what is through the link:\n%s", strings.Join(args, " "), stdout.String())
		}
		if n := strings.Count(stderr.String(), "not emptying "+link); n != 1 {
			t.Errorf("deox %s names the link %d times, want once:\n%s", strings.Join(args, " "), n, stderr.String())
		}
		for _, f := range []string{"mod/m/f", "bin/keep"} {
			if _, err := os.Stat(filepath.Join(real, f)); err != nil {
				t.Errorf("deox %s removed %s through the link: %v", strings.Join(args, " "), f, err)
			}
		}
	}
}

// TestCleanLeavesAProject: deox clean, -modcache too, empties only a
// root deox made or one holding only what deox makes: DEOX_CACHE set to
// a project is refused, named, with its bin, run and mod left (#2221).
func TestCleanLeavesAProject(t *testing.T) {
	project, dir := t.TempDir(), t.TempDir()
	files := []string{"bin/tool", "run/notes", "mod/m/f", "src/a.dx"}
	for _, f := range files {
		p := filepath.Join(project, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"clean", "-n", "-modcache"}, {"clean"}, {"clean", "-modcache"}} {
		out, errs, code := cli(t, project, dir, "", args...)
		if code != 1 {
			t.Errorf("deox %s on a project: exit %d, want 1", strings.Join(args, " "), code)
		}
		if out != "" {
			t.Errorf("deox %s on a project lists:\n%s", strings.Join(args, " "), out)
		}
		if n := strings.Count(errs, "not emptying "+project); n != 1 {
			t.Errorf("deox %s names the project %d times, want once:\n%s", strings.Join(args, " "), n, errs)
		}
		for _, f := range files {
			if _, err := os.Stat(filepath.Join(project, f)); err != nil {
				t.Errorf("deox %s removed the project's %s: %v", strings.Join(args, " "), f, err)
			}
		}
		if _, err := os.Stat(filepath.Join(project, "CACHEDIR.TAG")); err == nil {
			t.Errorf("deox %s tagged a project as its cache", strings.Join(args, " "))
		}
	}
}

// TestCleanAdoptsAnOldCache: a cache made before deox tagged its roots,
// holding only what deox makes, is tagged and emptied, the modules with
// -modcache (#2221).
func TestCleanAdoptsAnOldCache(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	for _, f := range []string{"obj/a.o", "bin/x", "run/y", "mod/m/f", "fuzz/c"} {
		p := filepath.Join(cache, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, errs, code := cli(t, cache, dir, "", "clean", "-modcache"); code != 0 {
		t.Fatalf("deox clean -modcache on an old cache: exit %d\n%s", code, errs)
	}
	for _, d := range []string{"obj", "bin", "run", "mod"} {
		if _, err := os.Stat(filepath.Join(cache, d)); err == nil {
			t.Errorf("deox clean -modcache left %s", d)
		}
	}
	if b, err := os.ReadFile(filepath.Join(cache, "CACHEDIR.TAG")); err != nil || !strings.HasPrefix(string(b), "Signature: 8a477f597d28d172789f06886806bc55") {
		t.Errorf("an adopted cache is not tagged: %q, %v", b, err)
	}
}

// TestRelativeCacheRefused: a relative DEOX_CACHE is refused, said, and
// named as it is by deox env (DEOX_MODCACHE too) and deox clean; a -g
// build, whose C compiler wrote objects under it from another
// directory, builds in the run's own cache; a relative HOME or
// XDG_CACHE_HOME is passed by. Nothing is made in the current
// directory (#2221).
func TestRelativeCacheRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the home directory on Windows is not $HOME")
	}
	dir, tmp := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hi.dx"), []byte("fn main() { println(\"hi\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(env []string, args ...string) (string, string, int) {
		t.Helper()
		cmd := exec.Command(driver(t), args...)
		cmd.Dir = dir
		for _, kv := range os.Environ() {
			switch strings.SplitN(kv, "=", 2)[0] {
			case "HOME", "DEOX_CACHE", "XDG_CACHE_HOME", "TMPDIR":
				continue
			}
			cmd.Env = append(cmd.Env, kv)
		}
		cmd.Env = append(append(cmd.Env, "TMPDIR="+tmp, "HOME="+tmp), env...)
		var out, errs bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errs
		code := 0
		if err := cmd.Run(); err != nil {
			ee, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("deox %s: %v", strings.Join(args, " "), err)
			}
			code = ee.ExitCode()
		}
		return out.String(), errs.String(), code
	}
	rel := []string{"DEOX_CACHE=rc"}
	if _, errs, code := run(rel, "build", "-g", "-o", "hib", "hi.dx"); code != 0 {
		t.Errorf("deox build -g with a relative DEOX_CACHE: exit %d\n%s", code, errs)
	} else if !strings.Contains(errs, "not caching in rc: ") {
		t.Errorf("deox build -g did not say it refused rc:\n%s", errs)
	}
	if out, _, code := run(rel, "env", "DEOX_CACHE", "DEOX_MODCACHE"); code != 0 || out != "rc\n"+filepath.Join("rc", "mod")+"\n" {
		t.Errorf("deox env with a relative DEOX_CACHE: exit %d, %q, want the refused places", code, out)
	}
	if _, errs, code := run(rel, "clean", "-modcache"); code != 1 || strings.Count(errs, "not emptying rc: ") != 1 {
		t.Errorf("deox clean with a relative DEOX_CACHE: exit %d\n%s", code, errs)
	}
	own := filepath.Join(tmp, "deox-cache-"+strconv.Itoa(os.Getuid()))
	if out, _, code := run([]string{"HOME=relhome", "XDG_CACHE_HOME=relxdg"}, "env", "DEOX_CACHE"); code != 0 || out != own+"\n" {
		t.Errorf("deox env with a relative HOME and XDG_CACHE_HOME: exit %d, %q, want %s", code, out, own)
	}
	if _, errs, code := run([]string{"HOME=relhome", "XDG_CACHE_HOME=relxdg"}, "build", "-o", "hi2", "hi.dx"); code != 0 {
		t.Errorf("deox build with a relative HOME: exit %d\n%s", code, errs)
	}
	// No place of the user's own at all, HOME unset and TMPDIR relative
	// (there, since the build's own files go in it): the run caches in
	// its own directory, and builds, as it did before relative places
	// were refused, when the refused cache made TMPDIR.
	if err := os.Mkdir(filepath.Join(dir, "reltmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, errs, code := run([]string{"HOME=", "TMPDIR=reltmp"}, "build", "-o", "hi3", "hi.dx"); code != 0 {
		t.Errorf("deox build with no home and a relative TMPDIR: exit %d\n%s", code, errs)
	}
	if left, _ := os.ReadDir(filepath.Join(dir, "reltmp")); len(left) != 0 {
		t.Errorf("deox build left %d entries in the relative TMPDIR", len(left))
	}
	for _, d := range []string{"rc", "relhome", "relxdg"} {
		if _, err := os.Lstat(filepath.Join(dir, d)); err == nil {
			t.Errorf("%s was made in the current directory", d)
		}
	}
}
