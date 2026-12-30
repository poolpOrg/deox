package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// libInitCallsBack is the panic of an export entered from the
// library's own initialisers, through C (#2273).
const libInitCallsBack = "panic: an export of this library was called while its initialisers run"

// TestLibInitCallsBack builds testdata/carchive/pinit, whose
// initialiser calls C that calls one of its exports back, as a static
// and as a shared library under both backends, and runs a host that
// calls an export. The library's start is still running when the
// export is entered from the initialisers' own task, so the call
// panics, saying so; it waited for that same start for ever, with no
// message, before (SPEC §9, docs/mobile.md). testdata/carchive/pinitbg's
// initialiser starts a task it does not wait for, whose call back
// through C waits for the start to end and then runs: the host ends
// well, as on main.
func TestLibInitCallsBack(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the host is linked with cc")
	}
	std, _ := filepath.Abs("../../std")
	for _, name := range []string{"pinit", "pinitbg"} {
		pkg, _ := filepath.Abs("testdata/carchive/" + name)
		host, _ := filepath.Abs("testdata/carchive/" + name + "_host.c")
		for _, backend := range []string{"c", "llvm"} {
			for _, mode := range []string{"c-archive", "c-shared"} {
				t.Run(name+"/"+backend+"/"+mode, func(t *testing.T) {
					t.Parallel()
					if backend == "llvm" {
						if _, err := exec.LookPath("clang"); err != nil {
							t.Skip("no clang for the LLVM backend")
						}
					}
					dir := t.TempDir()
					lib := filepath.Join(dir, "lib"+name+".a")
					if mode == "c-shared" {
						lib = filepath.Join(dir, "lib"+name+".so")
						if runtime.GOOS == "darwin" {
							lib = filepath.Join(dir, "lib"+name+".dylib")
						}
					}
					build := exec.Command(driver(t), "build", "-buildmode="+mode, "-backend="+backend, "-o", lib, pkg)
					build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
					if out, err := build.CombinedOutput(); err != nil {
						t.Fatalf("deox build: %v\n%s", err, out)
					}
					bin := filepath.Join(dir, "host")
					args := []string{"-Wall", "-Werror", "-std=c11", "-I", dir, "-o", bin, host}
					if mode == "c-archive" {
						args = append(args, lib, "-lm", "-lpthread")
					} else {
						// The library finds host_hook in the executable.
						if runtime.GOOS != "darwin" {
							args = append(args, "-rdynamic")
						}
						args = append(args, "-L"+dir, "-l"+name, "-Wl,-rpath,"+dir, "-lpthread")
					}
					if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
						t.Fatalf("linking the host: %v\n%s", err, out)
					}
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					out, err := exec.CommandContext(ctx, bin).CombinedOutput()
					if name == "pinitbg" {
						if ctx.Err() != nil || err != nil || !strings.Contains(string(out), "hook: seven 7") || !strings.Contains(string(out), "bg task: hook gave 7") {
							t.Errorf("the host: %v, want the background task's call back to wait for the start and run:\n%s", err, out)
						}
						return
					}
					switch {
					case ctx.Err() != nil:
						t.Fatalf("the host hung, as it did when the export waited for the start it was called from:\n%s", out)
					case err == nil:
						t.Errorf("the host ended well, where the export should panic:\n%s", out)
					case !strings.Contains(string(out), libInitCallsBack):
						t.Errorf("the host's output does not say %q:\n%s", libInitCallsBack, out)
					}
					if strings.Contains(string(out), "hook: seven") {
						t.Errorf("the export ran inside the initialiser:\n%s", out)
					}
				})
			}
		}
	}
}
