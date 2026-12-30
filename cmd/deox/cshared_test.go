package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// buildShared builds the package at pkg as the shared library
// dir/libNAME with the given backend, and returns its path.
func buildShared(t *testing.T, backend, pkg, dir, name string) string {
	cache := sharedCache(t)
	std, _ := filepath.Abs("../../std")
	abs, _ := filepath.Abs(pkg)
	ext := ".so"
	if runtime.GOOS == "darwin" {
		ext = ".dylib"
	}
	lib := filepath.Join(dir, "lib"+name+ext)
	cmd := exec.Command(driver(t), "build", "-buildmode=c-shared", "-backend="+backend, "-o", lib, abs)
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("deox build: %v\n%s", err, out)
	}
	return lib
}

// TestCShared builds testdata/carchive/greet as a shared library
// (docs/mobile.md, step 3) under both backends. The host of
// TestCArchive links it and runs as it does with the static one; the
// header is that one's, but for its first line and the link and
// one-archive comments, which a shared library does not need. testdata/cshared/host.c then
// dlopens it beside testdata/cshared/tally, a library of another
// package, and calls both from five threads: each library has a
// runtime of its own, its initialiser run, and shows nothing of it.
func TestCShared(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("a DLL is not built yet")
	}
	// Nor the line that a program links one deox archive (#2274): a
	// process loads any number of shared ones.
	wantHeader := strings.Replace(strings.Replace(greetHeader, "c-archive", "c-shared", 1), "/* link with: -lm -lpthread */\n", "", 1)
	wantHeader = strings.Replace(wantHeader, "/* one deox c-archive per program: build any other deox library in it with -buildmode=c-shared */\n", "", 1)
	const want = "version=3 add=5 square=49 norm2=25 sum=4950\nthreads agree\nclosed write failed=1 handler kept=1 raised=0\n"
	const wantTwo = "version=3 square=49 sum=4950 count=10 tally=129 runtime hidden=1\nthreads agree\n"
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang for the LLVM backend")
				}
			}
			dir := t.TempDir()
			greet := buildShared(t, backend, "testdata/carchive/greet", dir, "greet")
			tally := buildShared(t, backend, "testdata/cshared/tally", dir, "tally")
			hdr, err := os.ReadFile(filepath.Join(dir, "libgreet.h"))
			if err != nil {
				t.Fatal(err)
			}
			if string(hdr) != wantHeader {
				t.Errorf("the header is\n%s\nwant\n%s", hdr, wantHeader)
			}
			// The host defines host_thread, which greet finds when it is
			// loaded: an ELF executable exports it with -rdynamic.
			hostFlags := []string{"-Wall", "-Werror", "-pedantic", "-std=c11"}
			var hostLibs []string
			if runtime.GOOS != "darwin" {
				hostFlags = append(hostFlags, "-rdynamic")
				hostLibs = append(hostLibs, "-ldl")
			}
			linked := filepath.Join(dir, "linked")
			src, _ := filepath.Abs("testdata/carchive/host.c")
			args := append(append([]string{}, hostFlags...), "-I", dir, "-o", linked, src, "-L"+dir, "-lgreet", "-Wl,-rpath,"+dir, "-lpthread")
			if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
				t.Fatalf("linking the host: %v\n%s", err, out)
			}
			if out, err := exec.Command(linked).CombinedOutput(); err != nil || string(out) != want {
				t.Errorf("the linked host: %v\n%s\nwant\n%s", err, out, want)
			}
			loader := filepath.Join(dir, "loader")
			src, _ = filepath.Abs("testdata/cshared/host.c")
			args = append(append(append([]string{}, hostFlags...), "-o", loader, src, "-lpthread"), hostLibs...)
			if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
				t.Fatalf("linking the loader: %v\n%s", err, out)
			}
			if out, err := exec.Command(loader, greet, tally).CombinedOutput(); err != nil || string(out) != wantTwo {
				t.Errorf("the loader: %v\n%s\nwant\n%s", err, out, wantTwo)
			}
		})
	}
}

// TestCSharedUnload: a host that opens a deox shared library, calls it,
// closes it and goes on, three times over, as a plug-in host does on a
// rescan (#2272). The runtime's workers and timer, started by the first
// call, never stop (docs/mobile.md, "Stopping"), so the library stays
// mapped once opened (-z nodelete on ELF): before, the host died of
// SIGSEGV in the threads' unmapped text, on both backends.
func TestCSharedUnload(t *testing.T) {
	t.Parallel()
	switch runtime.GOOS {
	case "windows":
		t.Skip("a DLL is not built yet")
	case "darwin":
		// The dylib is linked as before: ld64 has no -z nodelete, and
		// what would keep it there is the runtime's, a dlopen of its own
		// image with RTLD_NODELETE at the first call (#2272), which this
		// change leaves out. A host's dlclose may still unmap it.
		t.Skip("a dylib is not kept loaded yet (#2272)")
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang for the LLVM backend")
				}
			}
			dir := t.TempDir()
			lib := buildShared(t, backend, "testdata/cshared/churn", dir, "churn")
			host := filepath.Join(dir, "unload")
			src, _ := filepath.Abs("testdata/cshared/unload.c")
			args := []string{"-Wall", "-Werror", "-pedantic", "-std=c11", "-o", host, src}
			if runtime.GOOS != "darwin" {
				args = append(args, "-ldl")
			}
			if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
				t.Fatalf("linking the host: %v\n%s", err, out)
			}
			mapped := "yes"
			if runtime.GOOS != "linux" {
				mapped = "?" // no /proc/self/maps: the rounds alone say it (the BSDs)
			}
			want := ""
			for r := 1; r <= 3; r++ {
				want += fmt.Sprintf("round %d: 7890, mapped %s\n", r, mapped)
			}
			if out, err := exec.Command(host, lib).CombinedOutput(); err != nil || string(out) != want {
				t.Errorf("the host: %v\n%s\nwant\n%s", err, out, want)
			}
		})
	}
}

// TestCSharedRefused checks what a shared library build refuses beyond
// a static one's (TestCArchiveRefused), each message whole.
func TestCSharedRefused(t *testing.T) {
	t.Parallel()
	cache := sharedCache(t)
	std, _ := filepath.Abs("../../std")
	cases := []struct{ name, flag, pkg, want string }{
		{"main", "", "testdata/carchive/hasmain",
			"deox build -buildmode=c-shared: testdata/carchive/hasmain has a main function, and a library has none; remove it, or build an executable without -buildmode\n"},
		{"windows", "-target=windows/amd64", "testdata/carchive/greet",
			"deox build -buildmode=c-shared -target windows/amd64: a DLL is not built yet; build a static library with -buildmode=c-archive\n"},
		{"profile", "-profile", "testdata/carchive/greet",
			"deox build -buildmode=c-shared: -cover and -profile write their files when a program exits, and a library is not a program; build without them\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			args := []string{"build", "-buildmode=c-shared"}
			if c.flag != "" {
				args = append(args, c.flag)
			}
			args = append(args, "-o", filepath.Join(t.TempDir(), "lib.so"), c.pkg)
			cmd := exec.Command(driver(t), args...)
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
			out, err := cmd.CombinedOutput()
			if err == nil || string(out) != c.want {
				t.Errorf("deox %s: %v\n%s\nwant\n%s", strings.Join(args, " "), err, out, c.want)
			}
		})
	}
}
