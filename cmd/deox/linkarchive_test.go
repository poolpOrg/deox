package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// archiveProgram calls a C function of a static archive that a
// pkg-config package names, `-L lib0 -L lib1 -ldeoxown`, and prints it.
const archiveProgram = `import "ffi"

link "pkg-config:deoxown"

extern "c" fn deox_own_value() -> ffi.c_int

fn main() {
    let mut v: ffi.c_int = 0
    unsafe { v = deox_own_value() }
    println(f"{v as int}")
}
`

// TestStaticArchiveRebuilds: a static archive a link line names is in
// the key of the executable linked from it (#2475): the build after it
// is replaced in place, its size and time kept (edited), or after
// another is put ahead of it along the -L directories (shadowing),
// links again, under deox build and under deox run, whose record of the
// program finds the libraries again before it runs it. Before, the key
// held the flags alone, the same, and the program linked from the
// archive before came back from the cache. Two more rows:
//   - unmodelled: the archive's directory given in a linker response
//     file, -Wl,@FILE, which the search does not read: it finds no
//     library, and the executable is linked every time, never one of the
//     archive before (the leader's review of #2480);
//   - relative: the directory given as DEOX_CFLAGS=-L lib1, relative to
//     where deox runs (rename's review);
//   - wl-list: the library named inside -Wl,-Bstatic,-ldeoxown,-Bdynamic,
//     which the linker gets as it is (gpu's review).
func TestStaticArchiveRebuilds(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the pkg-config stand-in is a shell script")
	}
	for _, tool := range []string{"cc", "ar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []string{"edited", "shadowing", "unmodelled", "relative", "wl-list"} {
		for _, cmdName := range []string{"build", "run"} {
			t.Run(row+"/"+cmdName, func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				lib0, lib1 := filepath.Join(root, "lib0"), filepath.Join(root, "lib1")
				for _, d := range []string{lib0, lib1} {
					if err := os.MkdirAll(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				pc := filepath.Join(root, "pkg-config")
				libs := "-L" + lib0 + " -L" + lib1 + " -ldeoxown"
				switch row {
				case "unmodelled":
					// A linker response file holding -L lib1: the linker
					// reads it, the search does not.
					rsp := filepath.Join(root, "ld.rsp")
					if err := os.WriteFile(rsp, []byte("-L"+lib1+"\n"), 0o644); err != nil {
						t.Fatal(err)
					}
					libs = "-Wl,@" + rsp + " -ldeoxown"
				case "relative":
					libs = "-ldeoxown"
				case "wl-list":
					// A -l inside a -Wl, list, with its toggles (gpu's review).
					// The toggles are GNU ld's and lld's; ld64 has none
					// ("ld: unknown options: -Bstatic -Bdynamic", run
					// 53028303228), so on darwin the list holds the -l alone,
					// which ld64 takes.
					libs = "-L" + lib1 + " -Wl,-Bstatic,-ldeoxown,-Bdynamic"
					if runtime.GOOS == "darwin" {
						libs = "-L" + lib1 + " -Wl,-ldeoxown"
					}
				}
				script := "#!/bin/sh\ncase \" $* \" in *--libs*) printf '%s\\n' '" + libs + "' ;; *--cflags*) printf '\\n' ;; *) ;; esac\nexit 0\n"
				if err := os.WriteFile(pc, []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
				prog := filepath.Join(root, "main.dx")
				if err := os.WriteFile(prog, []byte(archiveProgram), 0o644); err != nil {
					t.Fatal(err)
				}
				// The archive in dir at v, of the same size for every v,
				// its time kept as it was where it was there before. ar
				// rcs, which Apple's ar takes too: its D, which zeroes
				// the members' times, is GNU's alone (run 53027717310),
				// and they are fixed-width fields, so the size is the
				// object's, the same for 1 and 2. That is held below: a
				// size that differed would make the edited row a test of
				// the size, not of the change time.
				var keep time.Time
				var size int64
				archive := func(dir string, v int) {
					src, obj, a := filepath.Join(dir, "own.c"), filepath.Join(dir, "own.o"), filepath.Join(dir, "libdeoxown.a")
					if err := os.WriteFile(src, []byte(fmt.Sprintf("int deox_own_value(void) { return %d; }\n", v)), 0o644); err != nil {
						t.Fatal(err)
					}
					if out, err := exec.Command("cc", "-c", "-o", obj, src).CombinedOutput(); err != nil {
						t.Fatalf("cc: %v\n%s", err, out)
					}
					os.Remove(a)
					if out, err := exec.Command("ar", "rcs", a, obj).CombinedOutput(); err != nil {
						t.Fatalf("ar: %v\n%s", err, out)
					}
					if st, err := os.Stat(a); err != nil {
						t.Fatal(err)
					} else if size == 0 {
						size = st.Size()
					} else if st.Size() != size {
						t.Fatalf("the archive returning %d is %d bytes, the first %d: the rows need one size", v, st.Size(), size)
					}
					if !keep.IsZero() {
						if err := os.Chtimes(a, keep, keep); err != nil {
							t.Fatal(err)
						}
					} else if st, err := os.Stat(a); err == nil {
						keep = st.ModTime()
					}
				}
				cflags := ""
				if row == "relative" {
					cflags = "-L lib1"
				}
				env := append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "DEOX_CFLAGS="+cflags, "PKG_CONFIG="+pc)
				bin := filepath.Join(root, "prog.bin")
				run := func() string {
					t.Helper()
					args := []string{"build", "-o", bin, prog}
					if cmdName == "run" {
						args = []string{"run", prog}
					}
					cmd := exec.Command(driver(t), args...)
					cmd.Dir = root
					cmd.Env = env
					// The program's standard output alone: what the
					// compiles say goes to standard error, as clang's
					// "argument unused during compilation" for the
					// relative row's DEOX_CFLAGS=-L lib1, which reaches
					// every compile as DEOX_CFLAGS does (run 53028303228).
					var stdout, stderr strings.Builder
					cmd.Stdout, cmd.Stderr = &stdout, &stderr
					if err := cmd.Run(); err != nil {
						t.Fatalf("deox %s: %v\n%s%s", cmdName, err, stdout.String(), stderr.String())
					}
					if cmdName == "run" {
						return stdout.String()
					}
					got, err := exec.Command(bin).CombinedOutput()
					if err != nil {
						t.Fatalf("the program: %v\n%s", err, got)
					}
					return string(got)
				}
				archive(lib1, 1)
				if got := run(); got != "1\n" {
					t.Fatalf("the first %s printed %q, want \"1\\n\"", cmdName, got)
				}
				if row == "shadowing" {
					archive(lib0, 2)
				} else {
					archive(lib1, 2)
				}
				if got := run(); got != "2\n" {
					what := map[string]string{"edited": "replaced in place, its size and time kept", "shadowing": "put ahead of it along -L", "unmodelled": "replaced in place in a directory the search does not read", "relative": "replaced in place in a relative -L directory", "wl-list": "replaced in place, named by a -l inside -Wl,"}[row]
					t.Errorf("after an archive was %s, deox %s printed %q, want \"2\\n\": the cache gave the program linked from the archive before", what, cmdName, got)
				}
			})
		}
	}
}

// TestDefaultLinkIsKept: the driver's own link of a program with no
// link line, its -lm and the target's libraries, finds every library it
// names, so its executable is kept in the cache: the fail-safe for a
// library the search does not find (LinkInputs' complete) must never
// hold the default link out, or every build of every program would
// link again (rename's review of #2480). On each runner: ubuntu's gcc
// and clang, and macOS's ld64, whose libraries are the SDK's.
func TestDefaultLinkIsKept(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	prog := filepath.Join(root, "hello.dx")
	if err := os.WriteFile(prog, []byte("fn main() {\n    println(\"hello\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(root, "cache")
	cmd := exec.Command(driver(t), "build", "-o", filepath.Join(root, "hello"), prog)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "DEOX_CFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	bins, _ := os.ReadDir(filepath.Join(cache, "bin"))
	if len(bins) != 1 {
		t.Errorf("the default link of a program with no link line kept %d executables, want 1: a library it names was not found, and it would link again every build", len(bins))
	}
}
