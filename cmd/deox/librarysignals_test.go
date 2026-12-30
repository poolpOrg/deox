package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// librarySignalsDefault is what testdata/carchive/sighost.c prints when
// the library leaves every signal's action as the host set it: its own
// SIGQUIT handler runs when it raises the signal (#2375).
const librarySignalsDefault = "add=5 sum=4950\nchanged: none\nown quit handler ran=1\n"

// TestLibrarySignals: a deox library installs no signal handler its host
// did not ask for (docs/mobile.md, "What a library must not do to its
// host"). sighost.c installs its own SIGQUIT handler, notes every
// signal's action, calls greet (the runtime starts, tasks run), and
// says which actions changed, then raises SIGQUIT. Before #2375 the
// library took SIGQUIT for its task dump at its first call, by
// default. With DEOX_TASKDUMP set, which the host's environment asks
// for, the library arms the dump on that signal, and the host's handler
// is replaced: the dump is asked for, and it is the library's.
// Both modes, both backends; TestAndroidLibrary has the row on a device.
func TestLibrarySignals(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signals")
	}
	for _, backend := range []string{"c", "llvm"} {
		for _, mode := range []string{"c-archive", "c-shared"} {
			t.Run(backend+"/"+mode, func(t *testing.T) {
				t.Parallel()
				if backend == "llvm" {
					if _, err := exec.LookPath("clang"); err != nil {
						t.Skip("no clang for the LLVM backend")
					}
				}
				bin := sigHost(t, backend, mode)
				cmd := exec.Command(bin)
				cmd.Env = withoutEnv(os.Environ(), "DEOX_TASKDUMP")
				if out, err := cmd.CombinedOutput(); err != nil || string(out) != librarySignalsDefault {
					t.Errorf("the host, by default: %v\n%s\nwant\n%s", err, out, librarySignalsDefault)
				}
				cmd = exec.Command(bin)
				cmd.Env = append(withoutEnv(os.Environ(), "DEOX_TASKDUMP"), "DEOX_TASKDUMP=QUIT")
				out, err := cmd.CombinedOutput()
				if err != nil || !strings.Contains(string(out), "\nchanged: 3 (") || !strings.Contains(string(out), "own quit handler ran=0\n") {
					t.Errorf("the host, DEOX_TASKDUMP=QUIT: %v, want SIGQUIT changed and the host's handler not run:\n%s", err, out)
				}
			})
		}
	}
}

// sigHost builds testdata/carchive/greet as a library of the given mode
// and backend and links testdata/carchive/sighost.c with it.
func sigHost(t *testing.T, backend, mode string) string {
	t.Helper()
	cache := sharedCache(t)
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/carchive/sighost.c")
	pkg, _ := filepath.Abs("testdata/carchive/greet")
	dir := t.TempDir()
	ext := ".a"
	if mode == "c-shared" {
		ext = ".so"
		if runtime.GOOS == "darwin" {
			ext = ".dylib"
		}
	}
	lib := filepath.Join(dir, "libgreet"+ext)
	cmd := exec.Command(driver(t), "build", "-buildmode="+mode, "-backend="+backend, "-o", lib, pkg)
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("deox build: %v\n%s", err, out)
	}
	bin := filepath.Join(dir, "sighost")
	args := []string{"-Wall", "-Werror", "-std=c11", "-I", dir, "-o", bin, src}
	if mode == "c-shared" {
		args = append(args, "-L"+dir, "-lgreet", "-Wl,-rpath,"+dir)
	} else {
		args = append(args, lib)
	}
	args = append(args, "-lm", "-lpthread")
	if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
		t.Fatalf("linking the host: %v\n%s", err, out)
	}
	return bin
}

// withoutEnv is env less the variable name.
func withoutEnv(env []string, name string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, name+"=") {
			out = append(out, kv)
		}
	}
	return out
}
