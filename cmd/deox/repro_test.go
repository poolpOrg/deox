package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// reproProgram panics on demand, so that its trace can be read, and
// uses a standard package, so that a debug build names files of two
// trees.
const reproProgram = `import "os"
import "strings"

fn shout(s: string) -> string {
    if s.len() == 0 {
        panic("nothing to shout")
    }
    return strings.to_upper(s)
}

fn main() {
    let args = os.args()
    println(shout(args.get(1) or ""))
}
`

// TestReproducibleBuilds builds one program twice, in two directories,
// with two caches, the second source written later, and a third time
// over the warm cache: the executables are the same bytes. That holds
// for a release build of either backend as it is, with no path of the
// build in it, and for a debug build with -trimpath; a debug build
// without it names its sources where they are, which is its purpose.
func TestReproducibleBuilds(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	for _, backend := range backends {
		for _, mode := range []struct {
			name  string
			flags []string
			same  bool
		}{
			{"release", nil, true},
			{"debug-trimpath", []string{"-g", "-trimpath"}, true},
			{"debug", []string{"-g"}, false},
		} {
			t.Run(backend+"/"+mode.name, func(t *testing.T) {
				t.Parallel()
				if testing.Short() && mode.name != "release" {
					t.Skip("a debug build of each backend, twice: skipped with -short")
				}
				root := t.TempDir()
				build := func(dir, cache, out string) []byte {
					t.Helper()
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
					src := filepath.Join(dir, "prog.dx")
					if _, err := os.Stat(src); err != nil {
						if err := os.WriteFile(src, []byte(reproProgram), 0o644); err != nil {
							t.Fatal(err)
						}
					}
					args := append([]string{"build", "-backend=" + backend}, mode.flags...)
					cmd := exec.Command(driver(t), append(args, "-o", out, "prog.dx")...)
					cmd.Dir = dir
					cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
					if msg, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("deox %s: %v\n%s", strings.Join(args, " "), err, msg)
					} else if len(msg) > 0 {
						// A warning (of dsymutil's, say) explains a trace
						// without lines further down.
						t.Logf("deox %s said:\n%s", strings.Join(args, " "), msg)
					}
					bin, err := os.ReadFile(out)
					if err != nil {
						t.Fatal(err)
					}
					return bin
				}
				one, two := filepath.Join(root, "one", "deeper", "still"), filepath.Join(root, "two")
				a := build(one, filepath.Join(root, "cache-one"), filepath.Join(root, "a"))
				// The second tree is older than the first by its clock.
				if err := os.MkdirAll(two, 0o755); err != nil {
					t.Fatal(err)
				}
				src := filepath.Join(two, "prog.dx")
				if err := os.WriteFile(src, []byte(reproProgram), 0o644); err != nil {
					t.Fatal(err)
				}
				old := time.Now().Add(-400 * 24 * time.Hour)
				if err := os.Chtimes(src, old, old); err != nil {
					t.Fatal(err)
				}
				b := build(two, filepath.Join(root, "cache-two"), filepath.Join(root, "b"))
				c := build(two, filepath.Join(root, "cache-two"), filepath.Join(root, "c"))
				if !bytes.Equal(b, c) {
					t.Errorf("a build over a warm cache differs from the build that filled it")
				}
				holdsPath := bytes.Contains(a, []byte(root))
				if mode.same {
					if !bytes.Equal(a, b) {
						t.Errorf("builds in two directories, with two caches, differ (%d and %d bytes)\n%s", len(a), len(b), describeDiff(a, b))
					}
					if holdsPath {
						t.Errorf("the executable holds the directory it was built in")
					}
				} else if !holdsPath {
					t.Errorf("a debug build without -trimpath does not name its sources where they are")
				}
				// What a panic prints: no file in a release build, the
				// file under its trimmed name with -trimpath.
				cmd := exec.Command(filepath.Join(root, "a"))
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				_ = cmd.Run()
				trace := stderr.String()
				if !strings.Contains(trace, "panic: nothing to shout") {
					t.Fatalf("the program did not panic as asked:\n%s", trace)
				}
				switch mode.name {
				case "release":
					if strings.Contains(trace, "prog.dx") || strings.Contains(trace, root) {
						t.Errorf("the trace of a release build names a file:\n%s", trace)
					}
				case "debug-trimpath":
					// Relative to the module's root: ./prog.dx from the C
					// compiler's debug information, prog.dx from the IR's.
					if !(strings.Contains(trace, "at main.shout (prog.dx:6)") || strings.Contains(trace, "at main.shout (./prog.dx:6)")) || strings.Contains(trace, root) {
						t.Errorf("the trace of a -trimpath build does not name prog.dx:6 by its trimmed name:\n%s", trace)
					}
				case "debug":
					// The directory as the system names it: macOS keeps
					// its temporary files behind a symbolic link.
					real := one
					if r, err := filepath.EvalSymlinks(one); err == nil {
						real = r
					}
					if !strings.Contains(trace, "at main.shout ("+filepath.Join(one, "prog.dx")+":6)") && !strings.Contains(trace, "at main.shout ("+filepath.Join(real, "prog.dx")+":6)") {
						t.Errorf("the trace of a debug build does not name the file where it is:\n%s", trace)
					}
				}
			})
		}
	}
}

// TestReproducibleCacheInside: a -g -trimpath build names no cache,
// wherever it lies. Under the build directory, ./CACHE-A against
// ./CACHE-B, the runtime's compile directory and file were named in
// the line table by their path relative to it, since -trimpath's map
// of the directory the compiler ran in came after the cache's own maps
// and the last map that matches wins (#2503). The cache is given
// absolute and relative, on both backends; the executables are the
// same bytes, and neither holds a cache's name.
func TestReproducibleCacheInside(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("two debug builds of each backend: skipped with -short")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	for _, backend := range backends {
		for _, rel := range []bool{false, true} {
			name := backend + "/absolute"
			if rel {
				name = backend + "/relative"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "prog.dx"), []byte(reproProgram), 0o644); err != nil {
					t.Fatal(err)
				}
				build := func(cache, out string) []byte {
					t.Helper()
					if !rel {
						cache = filepath.Join(dir, cache)
					}
					cmd := exec.Command(driver(t), "build", "-backend="+backend, "-g", "-trimpath", "-o", out, "prog.dx")
					cmd.Dir = dir
					cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
					if msg, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("deox build -g -trimpath with DEOX_CACHE=%s: %v\n%s", cache, err, msg)
					}
					bin, err := os.ReadFile(out)
					if err != nil {
						t.Fatal(err)
					}
					return bin
				}
				a := build("trim-cache-a", filepath.Join(dir, "a"))
				b := build("trim-cache-b", filepath.Join(dir, "b"))
				for _, c := range []string{"trim-cache-a", "trim-cache-b"} {
					for _, bin := range [][]byte{a, b} {
						if bytes.Contains(bin, []byte(c)) {
							t.Errorf("an executable names its cache, %s", c)
						}
					}
				}
				if bytes.Contains(a, []byte(dir)) {
					t.Errorf("the executable holds the directory it was built in")
				}
				if !bytes.Equal(a, b) {
					t.Errorf("builds with two caches under the build directory differ (%d and %d bytes)\n%s", len(a), len(b), describeDiff(a, b))
				}
			})
		}
	}
}
