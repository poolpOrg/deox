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
    print(shout(args.get(1) or ""))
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
	if _, err := exec.LookPath("clang"); err == nil {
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
					src := filepath.Join(dir, "prog.aj")
					if _, err := os.Stat(src); err != nil {
						if err := os.WriteFile(src, []byte(reproProgram), 0o644); err != nil {
							t.Fatal(err)
						}
					}
					args := append([]string{"build", "-backend=" + backend}, mode.flags...)
					cmd := exec.Command(driver(t), append(args, "-o", out, "prog.aj")...)
					cmd.Dir = dir
					cmd.Env = append(os.Environ(), "ALJUNA_CACHE="+cache, "ALJUNA_STD="+std)
					if msg, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("aljuna %s: %v\n%s", strings.Join(args, " "), err, msg)
					} else if len(msg) > 0 {
						// A warning (of dsymutil's, say) explains a trace
						// without lines further down.
						t.Logf("aljuna %s said:\n%s", strings.Join(args, " "), msg)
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
				src := filepath.Join(two, "prog.aj")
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
					if strings.Contains(trace, "prog.aj") || strings.Contains(trace, root) {
						t.Errorf("the trace of a release build names a file:\n%s", trace)
					}
				case "debug-trimpath":
					// Relative to the module's root: ./prog.aj from the C
					// compiler's debug information, prog.aj from the IR's.
					if !(strings.Contains(trace, "at main.shout (prog.aj:6)") || strings.Contains(trace, "at main.shout (./prog.aj:6)")) || strings.Contains(trace, root) {
						t.Errorf("the trace of a -trimpath build does not name prog.aj:6 by its trimmed name:\n%s", trace)
					}
				case "debug":
					// The directory as the system names it: macOS keeps
					// its temporary files behind a symbolic link.
					real := one
					if r, err := filepath.EvalSymlinks(one); err == nil {
						real = r
					}
					if !strings.Contains(trace, "at main.shout ("+filepath.Join(one, "prog.aj")+":6)") && !strings.Contains(trace, "at main.shout ("+filepath.Join(real, "prog.aj")+":6)") {
						t.Errorf("the trace of a debug build does not name the file where it is:\n%s", trace)
					}
				}
			})
		}
	}
}
