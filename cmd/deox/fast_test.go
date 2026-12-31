package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/framesplit"
)

// TestFastCache checks that a fast build and a release build of one
// program share no object: the level is in every object's key, so each
// compiles its own, and building either again compiles nothing.
func TestFastCache(t *testing.T) {
	t.Parallel()
	cache := t.TempDir()
	count := func() int {
		n := 0
		for _, sub := range []string{"obj", "rt"} {
			entries, _ := os.ReadDir(filepath.Join(cache, sub))
			n += len(entries)
		}
		return n
	}
	release, _ := buildProgram(t, cache, "-O")
	objects := count()
	if objects == 0 {
		t.Fatal("the release build cached no object")
	}
	fast, _ := buildProgram(t, cache, "-fast")
	if got := count(); got != 2*objects {
		t.Errorf("%d objects after the fast build, want %d: every unit and the runtime compiled again", got, 2*objects)
	}
	buildProgram(t, cache, "-O")
	buildProgram(t, cache, "-fast")
	if got := count(); got != 2*objects {
		t.Errorf("%d objects after rebuilding both, want %d: nothing new", got, 2*objects)
	}
	a, _ := os.ReadFile(release)
	b, _ := os.ReadFile(fast)
	if string(a) == string(b) {
		t.Error("the fast and the release build are the same executable")
	}
}

// TestModeFlags checks the flags that choose the mode, and what is
// refused.
func TestModeFlags(t *testing.T) {
	for _, tc := range []struct {
		cmd  string
		args []string
		env  string
		want string
		err  string
	}{
		{cmd: "build", want: "release"},
		{cmd: "test", want: "fast"},
		{cmd: "run", want: "fast"},
		{cmd: "build", env: "fast", want: "fast"},
		{cmd: "test", env: "release", want: "release"},
		{cmd: "build", args: []string{"-fast"}, env: "release", want: "fast"},
		{cmd: "test", args: []string{"-O"}, want: "release"},
		{cmd: "test", args: []string{"-release"}, want: "release"},
		{cmd: "build", args: []string{"-fast", "-O"}, err: "give one of -fast and -O"},
		{cmd: "build", env: "quick", err: "$DEOX_MODE"},
	} {
		t.Setenv("DEOX_MODE", tc.env)
		var f buildFlags
		f.backend = "c"
		_, err := parseBuildFlags(tc.cmd, append(tc.args, "x.dx"), &f)
		var got string
		if err == nil {
			got, err = buildMode(tc.cmd, f.mode)
		}
		switch {
		case tc.err != "":
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s %v with DEOX_MODE=%q: error %v, want one saying %q", tc.cmd, tc.args, tc.env, err, tc.err)
			}
		case err != nil:
			t.Errorf("%s %v with DEOX_MODE=%q: %v", tc.cmd, tc.args, tc.env, err)
		case got != tc.want:
			t.Errorf("%s %v with DEOX_MODE=%q: %s, want %s", tc.cmd, tc.args, tc.env, got, tc.want)
		}
	}
}

// TestFastTCC checks the two ways a fast build goes with tcc, using a
// stand-in for it: one that compiles (gcc under tcc's name), whose
// objects are linked with its support library, and one that fails,
// after which cc builds the program and the build says so in one line.
func TestFastTCC(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the stand-ins are shell scripts, and tcc builds for ELF systems")
	}
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("the stand-in is gcc")
	}
	t.Parallel()
	dir := t.TempDir()
	lib := filepath.Join(dir, "lib")
	if err := os.Mkdir(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	// An archive with no member: what the link is given, not what it
	// needs from it.
	if err := os.WriteFile(filepath.Join(lib, "libtcc1.a"), []byte("!<arch>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "log")
	good := filepath.Join(dir, "tcc")
	script := "#!/bin/sh\nif [ \"$1\" = -print-search-dirs ]; then echo \"install: " + lib + "/\"; exit 0; fi\necho \"$*\" >> " + log + "\nexec gcc \"$@\"\n"
	if err := os.WriteFile(good, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "badtcc")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\necho 'deox.h:78: error: no __int128' >&2\necho 'more' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	src, _ := filepath.Abs("testdata/debug.dx")
	std, _ := filepath.Abs("../../std")
	build := func(tcc string) string {
		t.Helper()
		cmd := exec.Command(driver(t), "build", "-fast", "-o", filepath.Join(dir, "prog"), src)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(dir, "cache"), "DEOX_STD="+std, "DEOX_TCC="+tcc)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("deox build -fast with DEOX_TCC=%s: %v\n%s", tcc, err, out)
		}
		return string(out)
	}
	if !framesplit.TCCMeasured {
		// tcc's frames are not measured, so a fast build leaves it out
		// and says so, even for a tcc that compiles (#2358): it compiles
		// nothing, and cc builds the program.
		for _, tcc := range []string{good, bad} {
			out := build(tcc)
			if strings.Count(out, "\n") != 1 || !strings.Contains(out, "warning: tcc cannot compile "+framesplit.TCCNotMeasured+"; compiling with cc -O0 instead") {
				t.Errorf("the build with DEOX_TCC=%s said:\n%s", tcc, out)
			}
		}
		if data, _ := os.ReadFile(log); len(data) != 0 {
			t.Errorf("tcc compiled, though its frames are not measured:\n%s", data)
		}
		// With no tcc found ($DEOX_TCC empty and $CC set, which
		// target.TCC reads as none, whatever PATH holds), the build
		// says nothing: the line is for a tcc that would have been used.
		cmd := exec.Command(driver(t), "build", "-fast", "-o", filepath.Join(dir, "prog"), src)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(dir, "cache"), "DEOX_STD="+std, "DEOX_TCC=", "CC=gcc")
		if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
			t.Errorf("deox build -fast with no tcc found: %v, said:\n%s", err, out)
		}
		return
	}
	if out := build(good); out != "" {
		t.Errorf("the build with tcc said:\n%s", out)
	}
	data, _ := os.ReadFile(log)
	if n := strings.Count(string(data), " -c "); n < 2 {
		t.Errorf("tcc compiled %d files, want the runtime and the units:\n%s", n, data)
	}
	if strings.Contains(string(data), "-O") || strings.Contains(string(data), "-std=") {
		t.Errorf("tcc was given flags it does not read:\n%s", data)
	}
	for range 2 {
		// The second time the failure is the one remembered.
		out := build(bad)
		if strings.Count(out, "\n") != 1 || !strings.Contains(out, "warning: tcc cannot compile the runtime: deox.h:78: error: no __int128; compiling with cc -O0 instead") {
			t.Errorf("the build with a tcc that fails said:\n%s", out)
		}
	}
}
