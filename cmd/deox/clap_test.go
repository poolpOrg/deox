package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// clapExample is examples/clap: not a program but a CLAP plug-in, a
// shared library (docs/audio.md, step 4), which a test that builds
// every example for a target builds as a library.
const clapExample = "clap"

// clapLibrary is the package of examples/clap.
func clapLibrary(t *testing.T) string {
	t.Helper()
	pkg, err := filepath.Abs("../../examples/clap")
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

// TestCLAPPlugin builds examples/clap as a shared library under both
// backends, and testdata/clap/host.c, compiled over CLAP's own headers
// and holding them to the figures examples/clap/clap.dx asserts, loads
// it as a CLAP host does: clap_entry read before any code of the
// library has run, which is a constant table of C function pointers;
// the factory, the descriptor,
// the ports and the parameter; and three blocks, each processed on a
// thread of the host's, with the gain at its default, changed by two
// events inside the block at their frames, and set by a flush outside
// processing and held to its range.
func TestCLAPPlugin(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("a DLL is not built yet")
	}
	const want = "clap 1.2.0\n" +
		"no other factory=1\n" +
		"plugins=1 id=org.deoxlang.example.gain name=deox gain feature=audio-effect end=1\n" +
		"unknown id refused=1\n" +
		"same descriptor=1\n" +
		"ports in=1 out=1 name=in channels=2 type=stereo main=1\n" +
		"params=1 name=Gain range=0..2 default=1\n" +
		"no other extension=1\n" +
		"unity status=1 ok=1\n" +
		"events status=1 ok=1\n" +
		"flushed=2 text=0.5 back=0.5 ok=1\n" +
		"held status=1 ok=1\n" +
		"done\n"
	dir := t.TempDir()
	host := filepath.Join(dir, "host")
	src, _ := filepath.Abs("testdata/clap/host.c")
	// CLAP's own headers, vendored beside the example (CLAP 1.2.10).
	include, _ := filepath.Abs("../../examples/clap/include")
	args := []string{"-Wall", "-Werror", "-pedantic", "-std=c11", "-I", include, "-o", host, src, "-lpthread", "-lm"}
	if runtime.GOOS != "darwin" {
		args = append(args, "-ldl")
	}
	if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
		t.Fatalf("building the host: %v\n%s", err, out)
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang for the LLVM backend")
				}
			}
			lib := buildShared(t, backend, clapLibrary(t), t.TempDir(), "gain")
			// A host loads it by its name, gain.clap; the library is the
			// same file.
			plugin := filepath.Join(filepath.Dir(lib), "gain.clap")
			if err := os.Rename(lib, plugin); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(host, plugin).CombinedOutput(); err != nil || string(out) != want {
				t.Errorf("the host: %v\n%s\nwant\n%s", err, out, want)
			}
		})
	}
}
