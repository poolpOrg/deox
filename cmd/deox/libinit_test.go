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

// libInitOverflowed is the panic of a join while the record of tasks
// waiting for the start could not grow (#2312, its overflow branch).
const libInitOverflowed = "panic: the library's initialisers wait while more tasks wait for the start than the runtime had memory to note"

// libInitWaited is the panic of the initialisers' task waiting for a
// task of a group that called the library back through C, which waits
// for the start that waits for the initialisers (#2293).
const libInitWaited = "panic: the library's initialisers wait for a task that called the library back through C"

// TestLibInitCallsBack builds testdata/carchive/pinit, whose
// initialiser calls C that calls one of its exports back, as a static
// and as a shared library under both backends, and runs a host that
// calls an export. The library's start is still running when the
// export is entered from the initialisers' own task, so the call
// panics, saying so; it waited for that same start for ever, with no
// message, before (SPEC §9, docs/mobile.md). testdata/carchive/pinitbg's
// initialiser starts a task it does not wait for, whose call back
// through C waits for the start to end and then runs: the host ends
// well, as on main. testdata/carchive/pinitwaita and pinitwaitb's
// initialisers join a group whose task calls back through C, in either
// order (#2293): the task recorded before the initialisers' task parks
// in the join (a), and the initialisers' task parked before the task
// records itself (b, whose C hook waits first). Each panics, where it
// hung with no message, and each runs plain and under ThreadSanitizer,
// which must report nothing of the check's own. testdata/carchive/
// pinitwaitmany has 65 tasks wait for the start, 64 in a group the
// initialiser does not join and the last in one it joins: the record
// of them grows, so the last is seen too, where a list of 64 left it
// out and the join waited for good (the leader's review).
func TestLibInitCallsBack(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the host is linked with cc")
	}
	std, _ := filepath.Abs("../../std")
	// site refuses an allocation by its function (DEOX_TEST_ALLOC_SITE),
	// in a build with the test runtime's refusal, and want is then the
	// panic it must still come to (#2320).
	type variant struct{ name, san, site, want string }
	var variants []variant
	for _, name := range []string{"pinit", "pinitbg", "pinitwaita", "pinitwaitb", "pinitwaitmany"} {
		variants = append(variants, variant{name: name})
	}
	for _, name := range []string{"pinitwaita", "pinitwaitb"} {
		variants = append(variants, variant{name: name, san: "tsan"})
	}
	if runtime.GOOS == "linux" {
		variants = append(variants,
			// A spare thread refused once: tried again, and the waited
			// case is still said (#2320).
			variant{name: "pinitwaitmany", site: "dx_mon_hand@1!", want: libInitWaited},
			// The record of waiting tasks cannot grow: the join says so
			// (#2312's overflow branch, which nothing reached before).
			variant{name: "pinitwaita", site: "dx_lib_note", want: libInitOverflowed},
		)
	}
	for _, vr := range variants {
		name := vr.name
		pkg, _ := filepath.Abs("testdata/carchive/" + name)
		host, _ := filepath.Abs("testdata/carchive/" + name + "_host.c")
		for _, backend := range []string{"c", "llvm"} {
			for _, mode := range []string{"c-archive", "c-shared"} {
				t.Run(name+"/"+backend+"/"+mode+"/"+vr.san+vr.site, func(t *testing.T) {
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
					var sanFlags []string
					if vr.san == "tsan" {
						build.Env = append(build.Env, "DEOX_CFLAGS=-fsanitize=thread -g")
						sanFlags = []string{"-fsanitize=thread", "-g"}
					}
					if vr.site != "" {
						build.Env = append(build.Env, "DEOX_CFLAGS=-DDX_TEST_ALLOC_FAIL")
					}
					if out, err := build.CombinedOutput(); err != nil {
						if vr.san != "" && strings.Contains(string(out), "sanitize") {
							t.Skipf("no ThreadSanitizer to build with:\n%s", out)
						}
						t.Fatalf("deox build: %v\n%s", err, out)
					}
					bin := filepath.Join(dir, "host")
					args := append([]string{"-Wall", "-Werror", "-std=c11", "-I", dir, "-o", bin, host}, sanFlags...)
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
					run := exec.CommandContext(ctx, bin)
					if vr.site != "" {
						run.Env = append(os.Environ(), "DEOX_TEST_ALLOC_SITE="+vr.site)
					}
					out, err := run.CombinedOutput()
					if name == "pinitbg" {
						if ctx.Err() != nil || err != nil || !strings.Contains(string(out), "hook: seven 7") || !strings.Contains(string(out), "bg task: hook gave 7") {
							t.Errorf("the host: %v, want the background task's call back to wait for the start and run:\n%s", err, out)
						}
						return
					}
					want := libInitCallsBack
					if strings.HasPrefix(name, "pinitwait") {
						want = libInitWaited
					}
					if vr.want != "" {
						want = vr.want
					}
					switch {
					case ctx.Err() != nil:
						t.Fatalf("the host hung, as it did when the start and the task it waited for waited for each other:\n%s", out)
					case err == nil:
						t.Errorf("the host ended well, where it should panic:\n%s", out)
					case strings.Count(string(out), want) != 1:
						// Once: the drop of a group on the way out of the
						// panicking wait meets the same wait, and is not to
						// say it again (#2334).
						t.Errorf("the host's output says %q %d times, want once:\n%s", want, strings.Count(string(out), want), out)
					case strings.Contains(string(out), "WARNING: ThreadSanitizer"):
						t.Errorf("ThreadSanitizer reports:\n%s", out)
					}
					if strings.Contains(string(out), "hook: seven") {
						t.Errorf("the export ran inside the initialiser:\n%s", out)
					}
				})
			}
		}
	}
}
