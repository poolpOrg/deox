package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// headerProgram is a program that prints what a C function returns,
// the function defined by the header $DEOX_CFLAGS names with -include:
// an edit of the header changes what it prints.
const headerProgram = `import "ffi"

extern "c" fn deox_hdr_value() -> ffi.c_int

fn main() {
    let mut v: ffi.c_int = 0
    unsafe { v = deox_hdr_value() }
    println(f"{v as int}")
}
`

// headerTest is that program's test, which passes only when every
// object of its program was compiled with the header saying 2: each
// object's constructor sets the bit of the value it was compiled with,
// so one object of the header before, the runtime's among them, sets
// another bit whichever the link chose of the weak function.
const headerTest = `import "ffi"

extern "c" fn deox_hdr_seen() -> ffi.c_int

@test fn the_header_says_two_in_every_object() {
    let mut seen: ffi.c_int = 0
    unsafe { seen = deox_hdr_seen() }
    assert(seen as int == 4, f"the values the objects were compiled with, as bits: {seen as int}")
}
`

// writeHeader writes the header with value v, of the same size for every
// v, and gives it the time it had before when it had one: an edit that
// leaves the file's size and time as they were, which only its bytes
// tell from the one before.
func writeHeader(t *testing.T, path string, v int) {
	t.Helper()
	var keep time.Time
	if st, err := os.Stat(path); err == nil {
		keep = st.ModTime()
	}
	d := string(rune('0' + v))
	text := "__attribute__((weak)) int deox_hdr_value(void) { return " + d + "; }\n" +
		"__attribute__((weak)) int deox_hdr_mask;\n" +
		"__attribute__((constructor)) static void deox_hdr_note(void) { deox_hdr_mask |= 1 << " + d + "; }\n" +
		"__attribute__((weak)) int deox_hdr_seen(void) { return deox_hdr_mask; }\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if !keep.IsZero() {
		if err := os.Chtimes(path, keep, keep); err != nil {
			t.Fatal(err)
		}
	}
}

// settle waits past the cache's slack for a file changed just before a
// compile (target's changeSlack, 2 s), which would leave the build's
// objects uncached and the next build compiling them whatever it reads.
func settle() { time.Sleep(2500 * time.Millisecond) }

// TestEditedHeaderRebuilds: a header that $DEOX_CFLAGS names, -include
// x.h, is read by every compile of a build, and an edit of it changes
// the program, so a build after the edit compiles again where the cache
// held objects of the header before it (#2426: the key held the flag,
// not the file, and the old program came back). The header is edited in
// place, its size and time as they were. Both backends, and deox test,
// which builds the test program with the same flags.
func TestEditedHeaderRebuilds(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			if backend == "llvm" {
				if _, err := llvmClang(); err != nil {
					t.Skipf("no clang for the LLVM backend: %v", err)
				}
			}
			root := t.TempDir()
			pkg := filepath.Join(root, "prog")
			if err := os.MkdirAll(pkg, 0o755); err != nil {
				t.Fatal(err)
			}
			for name, text := range map[string]string{"main.dx": headerProgram, "main_test.dx": headerTest} {
				if err := os.WriteFile(filepath.Join(pkg, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			hdr := filepath.Join(root, "x.h")
			env := append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "DEOX_CFLAGS=-include "+hdr)
			run := func(args ...string) (string, error) {
				cmd := exec.Command(driver(t), args...)
				cmd.Dir = root
				cmd.Env = env
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			bin := filepath.Join(root, "prog.bin")
			for _, v := range []int{1, 2} {
				writeHeader(t, hdr, v)
				settle()
				if out, err := run("build", "-backend="+backend, "-o", bin, pkg); err != nil {
					t.Fatalf("build with the header at %d: %v\n%s", v, err, out)
				}
				out, err := exec.Command(bin).CombinedOutput()
				if want := string(rune('0'+v)) + "\n"; err != nil || string(out) != want {
					t.Errorf("with the header edited to return %d, the program printed %q (%v), want %q: the cache gave the objects of the header before", v, out, err, want)
				}
				// deox test: the test passes with the header at 2 in every
				// object of the test program, its cached runtime's too.
				out2, err := run("test", "-backend="+backend, pkg)
				if passed := err == nil; passed != (v == 2) {
					t.Errorf("deox test with the header at %d: passed %v, want %v\n%s", v, passed, v == 2, strings.TrimSpace(out2))
				}
				// deox run: its script cache gives the program of the
				// header as it is.
				out3, err := run("run", "-backend="+backend, filepath.Join(pkg, "main.dx"))
				if want := string(rune('0'+v)) + "\n"; err != nil || out3 != want {
					t.Errorf("deox run with the header at %d printed %q (%v), want %q: the script cache gave the program of the header before", v, out3, err, want)
				}
			}
		})
	}
}

// TestHeaderEditedDuringCompile: a header edited while the compile that
// reads it runs leaves that compile's object out of the cache, so that
// the build after it compiles the header as it is (#2426, asm's review:
// the object of the header as the compiler read it went into the cache
// under the digest of the header as it was after, for good). A stand-in
// compiler runs cc and then, on the runtime's compile, edits the header,
// its size and time kept. The header is named by -include (checked by
// its bytes before and after), or reached from one along -I (checked by
// its change time).
func TestHeaderEditedDuringCompile(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	realCC, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no cc")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []string{"named", "reached"} {
		t.Run(row, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			pkg, inc := filepath.Join(root, "prog"), filepath.Join(root, "inc")
			for _, d := range []string{pkg, inc} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(pkg, "main.dx"), []byte(headerProgram), 0o644); err != nil {
				t.Fatal(err)
			}
			named := filepath.Join(root, "x.h")
			edited := named
			if row == "reached" {
				edited = filepath.Join(inc, "y.h")
				if err := os.WriteFile(named, []byte("#include \"y.h\"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			writeHeader(t, edited, 1)
			// What the stand-in writes over it mid-compile: the header at 2.
			next := filepath.Join(root, "next.h")
			writeHeader(t, next, 2)
			cc := filepath.Join(root, "cc")
			script := "#!/bin/sh\n\"$DX_CC\" \"$@\" || exit\ncase \" $* \" in *deox.c*) if [ -n \"$DX_EDIT\" ]; then t=$(mktemp); touch -r \"$DX_FILE\" \"$t\"; cat \"$DX_NEXT\" > \"$DX_FILE\"; touch -r \"$t\" \"$DX_FILE\"; rm -f \"$t\"; fi ;; esac\n"
			if err := os.WriteFile(cc, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			// The files stand still well before the first build's start:
			// a file changed just before a compile is never cached from
			// (changeSlack), which would hide what this test looks at.
			settle()
			env := append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "CC="+cc, "DX_CC="+realCC, "DX_FILE="+edited, "DX_NEXT="+next,
				"DEOX_CFLAGS=-I "+inc+" -include "+named)
			bin := filepath.Join(root, "prog.bin")
			build := func(extra ...string) {
				cmd := exec.Command(driver(t), "build", "-backend=c", "-o", bin, pkg)
				cmd.Dir = root
				cmd.Env = append(env, extra...)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("build: %v\n%s", err, out)
				}
			}
			build("DX_EDIT=1")
			if b, _ := os.ReadFile(edited); !strings.Contains(string(b), "return 2") {
				t.Fatalf("the stand-in did not edit %s during the build", edited)
			}
			build()
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil || string(out) != "2\n" {
				t.Errorf("after %s's edit during the runtime's compile, the next build's program printed %q (%v), want \"2\\n\": the cache kept the object of the header before the edit", row, out, err)
			}
		})
	}
}

// TestShadowingHeaderRebuilds: a header put ahead of the one a build
// read, earlier along -I, is compiled in the next build (rename's review
// of #2426): with DEOX_CFLAGS='-I a -I b -include x.h' and x.h in b
// alone, the program prints b's value; a/x.h added, b's unchanged, the
// next build into the same cache prints a's. Both backends.
func TestShadowingHeaderRebuilds(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	// The flags in the compiler's order, and -isystem b before -I a,
	// which the compiler still searches after a (rename's review).
	for _, order := range []string{"I-then-I", "isystem-first"} {
		for _, backend := range []string{"c", "llvm"} {
			t.Run(order+"/"+backend, func(t *testing.T) {
				shadowRow(t, std, order, backend)
			})
		}
	}
}

// shadowRow is one row of TestShadowingHeaderRebuilds.
func shadowRow(t *testing.T, std, order, backend string) {
	t.Parallel()
	if backend == "llvm" {
		if _, err := llvmClang(); err != nil {
			t.Skipf("no clang for the LLVM backend: %v", err)
		}
	}
	root := t.TempDir()
	pkg, a, b := filepath.Join(root, "prog"), filepath.Join(root, "a"), filepath.Join(root, "b")
	for _, d := range []string{pkg, a, b} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(pkg, "main.dx"), []byte(headerProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	writeHeader(t, filepath.Join(b, "x.h"), 1)
	flags := "-I " + a + " -I " + b + " -include x.h"
	if order == "isystem-first" {
		flags = "-isystem " + b + " -I " + a + " -include x.h"
	}
	env := append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "DEOX_CFLAGS="+flags)
	bin := filepath.Join(root, "prog.bin")
	for i, want := range []string{"1\n", "2\n"} {
		if i == 1 {
			writeHeader(t, filepath.Join(a, "x.h"), 2)
		}
		settle()
		cmd := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, pkg)
		cmd.Dir = root
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build: %v\n%s", err, out)
		}
		if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != want {
			t.Errorf("build %d printed %q (%v), want %q: with a/x.h put ahead of b/x.h, the cache gave the object of b's", i+1, out, err, want)
		}
	}
}
