package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TestLibraryBoundary runs testdata/carchive/boundary's host against the
// library built both ways and on both backends (#2391, the clean rows of
// gpu's probe sweep of the export boundary, w-gpu-boundary-probes):
//   - structs by value in and out, around the register limits;
//   - small integers' extension, and ten int and ten float arguments;
//   - structs by value from the library into a C function pointer;
//   - callbacks that call an export again, 20 deep, and one with a channel;
//   - sixteen threads of the host's making the first call at once,
//     all created before it;
//   - tasks that outlive the export that started them and call the host
//     back.
func TestLibraryBoundary(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("a DLL is not built yet, and the host is POSIX")
	}
	const want = "first calls: ok\nby value: ok\ncallbacks: ok\ntasks after return: ok\n"
	for _, backend := range []string{"c", "llvm"} {
		for _, mode := range []string{"c-archive", "c-shared"} {
			t.Run(backend+"/"+mode, func(t *testing.T) {
				t.Parallel()
				if backend == "llvm" {
					if _, err := exec.LookPath("clang"); err != nil {
						t.Skip("no clang for the LLVM backend")
					}
				}
				bin := libraryHost(t, backend, mode, "testdata/carchive/boundary", "boundary", "testdata/carchive/boundary.c")
				if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != want {
					t.Errorf("the host: %v\n%s\nwant\n%s", err, out, want)
				}
			})
		}
	}
}

// libraryHost builds the package at pkg as libNAME in the given mode and
// backend, links the C host src with it, and returns the host.
func libraryHost(t *testing.T, backend, mode, pkg, name, src string) string {
	t.Helper()
	cache := sharedCache(t)
	std, _ := filepath.Abs("../../std")
	abs, _ := filepath.Abs(pkg)
	host, _ := filepath.Abs(src)
	dir := t.TempDir()
	ext := ".a"
	if mode == "c-shared" {
		ext = ".so"
		if runtime.GOOS == "darwin" {
			ext = ".dylib"
		}
	}
	lib := filepath.Join(dir, "lib"+name+ext)
	cmd := exec.Command(driver(t), "build", "-buildmode="+mode, "-backend="+backend, "-o", lib, abs)
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("deox build: %v\n%s", err, out)
	}
	bin := filepath.Join(dir, "host")
	args := []string{"-Wall", "-Werror", "-std=c11", "-I", dir, "-o", bin, host}
	if mode == "c-shared" {
		args = append(args, "-L"+dir, "-l"+name, "-Wl,-rpath,"+dir)
	} else {
		args = append(args, lib)
	}
	args = append(args, "-lm", "-lpthread")
	if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
		t.Fatalf("linking the host: %v\n%s", err, out)
	}
	return bin
}
