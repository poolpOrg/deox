package main

import (
	"os"
	"os/exec"
	"path/filepath"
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

// headerTest is that program's test, which passes only when the header
// says 2.
const headerTest = `import "ffi"

@test fn the_header_says_two() {
    let mut v: ffi.c_int = 0
    unsafe { v = deox_hdr_value() }
    assert(v as int == 2, "the header's value")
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
	text := "__attribute__((weak)) int deox_hdr_value(void) { return " + string(rune('0'+v)) + "; }\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if !keep.IsZero() {
		if err := os.Chtimes(path, keep, keep); err != nil {
			t.Fatal(err)
		}
	}
}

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
				if out, err := run("build", "-backend="+backend, "-o", bin, pkg); err != nil {
					t.Fatalf("build with the header at %d: %v\n%s", v, err, out)
				}
				out, err := exec.Command(bin).CombinedOutput()
				if want := string(rune('0'+v)) + "\n"; err != nil || string(out) != want {
					t.Errorf("with the header edited to return %d, the program printed %q (%v), want %q: the cache gave the objects of the header before", v, out, err, want)
				}
				// deox test: the test passes with the header at 2 alone.
				out2, err := run("test", "-backend="+backend, pkg)
				if passed := err == nil; passed != (v == 2) {
					t.Errorf("deox test with the header at %d: passed %v, want %v\n%s", v, passed, v == 2, strings.TrimSpace(out2))
				}
			}
		})
	}
}
