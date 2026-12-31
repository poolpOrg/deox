package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// coverProgram ends in three ways: by returning, through os.exit, and
// by a panic. Each must leave a profile.
const coverProgram = `import "os"

fn pick(mode: string) -> int {
    if mode == "exit" {
        os.exit(3)
    }
    if mode == "panic" {
        panic("asked to")
    }
    return 0
}

fn main() {
    let args = os.args()
    let mut mode = "plain"
    if args.len() > 1 {
        mode = args[1]
    }
    println(f"{pick(mode)}")
}
`

// The lines of coverProgram that only one way of ending runs.
const (
	coverLineExit   = 5
	coverLinePanic  = 8
	coverLineReturn = 10
)

// coverRun runs the driver with a cache and the tree's standard library
// and returns its combined output and exit code.
func coverRun(t *testing.T, cache, dir string, args ...string) (string, int) {
	t.Helper()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(driver(t), args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("deox %s: %v", strings.Join(args, " "), err)
		}
		code = ee.ExitCode()
	}
	return string(out), code
}

func listDir(t *testing.T, dir string) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		names[e.Name()] = true
	}
	return names
}

// cacheEntries is listDir of a cache directory without the stack usage
// reports (.su) that a measured object has beside it since #2396: the
// entries a build made, one per object or executable.
func cacheEntries(t *testing.T, dir string) map[string]bool {
	t.Helper()
	names := listDir(t, dir)
	for name := range names {
		if strings.HasSuffix(name, ".su") {
			delete(names, name)
		}
	}
	return names
}

// ranLines runs a coverage binary with a fresh $DEOX_COVERDIR and
// returns, per source line, whether the block starting there ran.
func ranLines(t *testing.T, bin, src string, args ...string) map[int]bool {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "DEOX_COVERDIR="+dir)
	cmd.Run() // one way of ending is a panic, another exit status 3
	profiles := listDir(t, dir)
	if len(profiles) != 1 {
		t.Fatalf("%v: %d profiles written, want 1", args, len(profiles))
	}
	ran := map[int]bool{}
	for name := range profiles {
		text, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(text)), "\n")
		if lines[0] != "mode: set" {
			t.Fatalf("%v: the profile starts with %q", args, lines[0])
		}
		for _, l := range lines[1:] {
			// A file outside any module goes by its absolute path.
			rest, ok := strings.CutPrefix(l, src+":")
			if !ok {
				t.Fatalf("%v: a block of another file: %s", args, l)
			}
			var l0, c0, l1, c1, stmts, count int
			if _, err := fmt.Sscanf(rest, "%d.%d,%d.%d %d %d", &l0, &c0, &l1, &c1, &stmts, &count); err != nil {
				t.Fatalf("%v: %q: %v", args, l, err)
			}
			ran[l0] = count > 0
		}
	}
	return ran
}

// TestBuildCover checks `deox build -cover`: no object or executable
// of a coverage build is one a plain build made or would use, with the
// same cache; the program writes a profile however it ends; and -cover
// composes with -g.
func TestBuildCover(t *testing.T) {
	t.Parallel()
	cache, work := t.TempDir(), t.TempDir()
	src := filepath.Join(work, "prog.dx")
	if err := os.WriteFile(src, []byte(coverProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	build := func(bin string, flags ...string) string {
		t.Helper()
		bin = filepath.Join(work, bin)
		args := append(append([]string{"build"}, flags...), "-o", bin, src)
		if out, code := coverRun(t, cache, work, args...); code != 0 {
			t.Fatalf("deox %s: exit %d\n%s", strings.Join(args, " "), code, out)
		}
		return bin
	}
	plain := build("plain")
	objs, bins, rts := cacheEntries(t, filepath.Join(cache, "obj")), cacheEntries(t, filepath.Join(cache, "bin")), cacheEntries(t, filepath.Join(cache, "rt"))
	if len(objs) < 2 || len(bins) != 1 || len(rts) != 1 {
		t.Fatalf("the plain build cached %d objects, %d executables, %d runtimes", len(objs), len(bins), len(rts))
	}
	covered := build("covered", "-cover")
	// Only the entry package is instrumented, so the units of the
	// standard packages have the same text in both builds: a key made of
	// the text alone would share their objects.
	objs2, bins2, rts2 := cacheEntries(t, filepath.Join(cache, "obj")), cacheEntries(t, filepath.Join(cache, "bin")), cacheEntries(t, filepath.Join(cache, "rt"))
	if len(objs2) != 2*len(objs) || len(bins2) != 2 || len(rts2) != 2 {
		t.Errorf("after the coverage build the cache holds %d objects, %d executables, %d runtimes; want %d, 2, 2: nothing shared with the plain build",
			len(objs2), len(bins2), len(rts2), 2*len(objs))
	}
	// A second coverage build is served from the cache.
	build("covered2", "-cover")
	if n := len(cacheEntries(t, filepath.Join(cache, "obj"))); n != len(objs2) {
		t.Errorf("a second coverage build compiled %d more objects", n-len(objs2))
	}

	for _, c := range []struct {
		arg  string
		line int
	}{{"", coverLineReturn}, {"exit", coverLineExit}, {"panic", coverLinePanic}} {
		var args []string
		if c.arg != "" {
			args = append(args, c.arg)
		}
		ran := ranLines(t, covered, src, args...)
		for _, line := range []int{coverLineExit, coverLinePanic, coverLineReturn} {
			got, ok := ran[line]
			if !ok || got != (line == c.line) {
				t.Errorf("ending by %q: line %d ran=%v listed=%v, want ran=%v", c.arg, line, got, ok, line == c.line)
			}
		}
	}

	// Without the directory there is nowhere to write, and the program
	// says so; a plain program writes nothing even with one.
	cmd := exec.Command(covered)
	cmd.Env = append(os.Environ(), "DEOX_COVERDIR=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil || !strings.Contains(stderr.String(), "DEOX_COVERDIR is not set") {
		t.Errorf("no warning without DEOX_COVERDIR: %v, %q", err, stderr.String())
	}
	dir := t.TempDir()
	cmd = exec.Command(plain)
	cmd.Env = append(os.Environ(), "DEOX_COVERDIR="+dir)
	if err := cmd.Run(); err != nil || len(listDir(t, dir)) != 0 {
		t.Errorf("a plain program wrote a profile, or failed: %v", err)
	}

	debug := build("debug", "-g", "-cover", "-covermode=count")
	if ran := profileText(t, debug, "exit"); !strings.Contains(ran, "mode: count\n") || !strings.Contains(ran, fmt.Sprintf(":%d.9,%d.19 1 1\n", coverLineExit, coverLineExit)) {
		t.Errorf("the profile of a -g -cover -covermode=count build:\n%s", ran)
	}
}

// TestCoverLLVMBuild checks that a program built with -cover under the
// LLVM backend writes the profile the C backend's build writes, however
// it ends, and that `deox test -cover -backend=llvm` prints the figure.
func TestCoverLLVMBuild(t *testing.T) {
	t.Parallel()
	if _, err := llvmClang(); err != nil {
		t.Skip("no clang")
	}
	cache, work := sharedCache(t), t.TempDir()
	src := filepath.Join(work, "prog.dx")
	if err := os.WriteFile(src, []byte(coverProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"set", "count"} {
		var bins []string
		for _, backend := range []string{"c", "llvm"} {
			bin := filepath.Join(work, backend+"-"+mode)
			if out, code := coverRun(t, cache, work, "build", "-backend="+backend, "-cover", "-covermode="+mode, "-o", bin, src); code != 0 {
				t.Fatalf("deox build -backend=%s -cover -covermode=%s: exit %d\n%s", backend, mode, code, out)
			}
			bins = append(bins, bin)
		}
		for _, arg := range []string{"", "exit", "panic"} {
			var args []string
			if arg != "" {
				args = append(args, arg)
			}
			want, got := profileText(t, bins[0], args...), profileText(t, bins[1], args...)
			if want == "" || got != want {
				t.Errorf("mode %s, ending by %q: the LLVM build's profile differs.\n--- llvm ---\n%s--- c ---\n%s", mode, arg, got, want)
			}
		}
	}
	module, err := filepath.Abs("../../internal/testrun/testdata/cover")
	if err != nil {
		t.Fatal(err)
	}
	out, code := coverRun(t, cache, module, "test", "-backend=llvm", "-cover", "fix")
	if code != 1 || !strings.Contains(out, "FAIL: 5 passed, 1 failed, coverage: ") {
		t.Errorf("deox test -backend=llvm -cover fix: exit %d\n%s", code, out)
	}
}

// profileText runs a coverage binary and returns its profile's text.
func profileText(t *testing.T, bin string, args ...string) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "DEOX_COVERDIR="+dir)
	cmd.Run()
	var text []byte
	for name := range listDir(t, dir) {
		var err error
		if text, err = os.ReadFile(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return string(text)
}

// TestCoverRefusals checks the combinations the driver refuses, each
// with a message that says what to do.
func TestCoverRefusals(t *testing.T) {
	cache, work := t.TempDir(), t.TempDir()
	src := filepath.Join(work, "prog.dx")
	if err := os.WriteFile(src, []byte(coverProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture, err := filepath.Abs("../../internal/testrun/testdata/cover/fix")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"build", "-covermode=fast", "-o", filepath.Join(work, "x"), src}, "unknown -covermode"},
		{[]string{"build", "-coverprofile=p.out", "-o", filepath.Join(work, "x"), src}, "-coverprofile is for deox test"},
		{[]string{"test", "-coverpkg=a,,b", fixture}, "an empty package pattern"},
		{[]string{"cover", "-html=p.out"}, "usage: deox cover"},
		{[]string{"cover", "-func=" + filepath.Join(work, "none.out")}, "coverage profile"},
	} {
		out, code := coverRun(t, cache, work, c.args...)
		if code == 0 || !strings.Contains(out, c.want) {
			t.Errorf("deox %s: exit %d, want a refusal saying %q:\n%s", strings.Join(c.args, " "), code, c.want, out)
		}
		if _, err := os.Stat(filepath.Join(work, "x")); err == nil {
			t.Errorf("deox %s built something", strings.Join(c.args, " "))
		}
	}
}

// TestCoverCommands runs the flow a user runs: test -coverprofile, then
// cover -func and cover -html on the profile, from inside the module.
func TestCoverCommands(t *testing.T) {
	cache, work := t.TempDir(), t.TempDir()
	module, err := filepath.Abs("../../internal/testrun/testdata/cover")
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(work, "cover.out")
	// The fixture has a test that panics, so the run fails; the figure
	// and the profile are there all the same.
	out, code := coverRun(t, cache, module, "test", "-coverprofile="+profile, "-coverpkg=./...", "fix")
	if code != 1 || !strings.Contains(out, "FAIL: 5 passed, 1 failed, coverage: ") || !strings.Contains(out, "% of statements in ./...\n") {
		t.Fatalf("deox test -coverprofile: exit %d\n%s", code, out)
	}
	// Without -cover the summary line is what it always was.
	if out, _ := coverRun(t, cache, module, "test", "fix"); !strings.HasSuffix(out, "FAIL: 5 passed, 1 failed\n") {
		t.Errorf("deox test without -cover:\n%s", out)
	}
	out, code = coverRun(t, cache, filepath.Join(module, "fix"), "cover", "-func="+profile)
	if code != 0 || !strings.Contains(out, "fix/fix.dx:17:") || !strings.Contains(out, "dep/dep.dx:7:") || !strings.Contains(out, "total:") {
		t.Errorf("deox cover -func: exit %d\n%s", code, out)
	}
	page := filepath.Join(work, "cover.html")
	out, code = coverRun(t, cache, module, "cover", "-html", profile, "-o", page)
	text, err := os.ReadFile(page)
	if code != 0 || err != nil || !strings.Contains(string(text), `<span class="miss">return 1</span>`) {
		t.Errorf("deox cover -html: exit %d, %v\n%s", code, err, out)
	}
	// Outside the module the sources are not found, and the error says
	// where to run.
	out, code = coverRun(t, cache, work, "cover", "-func="+profile)
	if code == 0 || !strings.Contains(out, "in the module the profile was made in") {
		t.Errorf("deox cover -func outside the module: exit %d\n%s", code, out)
	}
}
