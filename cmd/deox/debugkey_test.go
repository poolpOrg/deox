package main

import (
	"crypto/sha256"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestDebugObjectsOneContent: one cache key holds one content, with
// debug information too (#2417). A program is built three times into
// one cache, each build compiling afresh (the objects of the one before
// are moved out of the cache first): twice from one working directory,
// and once from another. Wherever two builds put an object under the
// same key, its bytes must be the same. The debug information names
// paths: the build's own temporary directory, random each time, where
// the sources of a build with DEOX_CFLAGS=-g sit, and the directory the
// compiler ran in. Under both backends, for DEOX_CFLAGS=-g, -g, and -g
// -trimpath.
func TestDebugObjectsOneContent(t *testing.T) {
	slow(t, "eighteen builds, each compiling every object")
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	prog, err := filepath.Abs("testdata/debug.dx")
	if err != nil {
		t.Fatal(err)
	}
	modes := []struct {
		name  string
		env   []string
		flags []string
	}{
		{"cflags", []string{"DEOX_CFLAGS=-g"}, nil},
		{"g", nil, []string{"-g"}},
		{"trimpath", nil, []string{"-g", "-trimpath"}},
	}
	for _, backend := range []string{"c", "llvm"} {
		for _, m := range modes {
			t.Run(backend+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				if backend == "llvm" {
					if _, err := llvmClang(); err != nil {
						t.Skipf("no clang for the LLVM backend: %v", err)
					}
				}
				root := t.TempDir()
				cache := filepath.Join(root, "cache")
				here := filepath.Join(root, "a")
				there := filepath.Join(root, "another-working-directory")
				for _, d := range []string{here, there} {
					if err := os.MkdirAll(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				build := func(i int, wd string) map[string][32]byte {
					// Every object compiled again: the last build's go.
					for _, sub := range []string{"obj", "rt", "bin"} {
						os.RemoveAll(filepath.Join(cache, sub))
					}
					args := append(append([]string{"build", "-backend=" + backend}, m.flags...), "-o", filepath.Join(root, "prog"+string(rune('0'+i))), prog)
					cmd := exec.Command(driver(t), args...)
					cmd.Dir = wd
					cmd.Env = append(append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "TMPDIR="+wd), m.env...)
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("%v in %s: %v\n%s", args, wd, err, out)
					}
					sums := map[string][32]byte{}
					for _, sub := range []string{"obj", "rt"} {
						filepath.WalkDir(filepath.Join(cache, sub), func(p string, d fs.DirEntry, err error) error {
							if err != nil || d.IsDir() || !strings.HasSuffix(p, ".o") && !strings.HasSuffix(p, ".bc") {
								return nil
							}
							data, err := os.ReadFile(p)
							if err != nil {
								t.Fatal(err)
							}
							rel, _ := filepath.Rel(cache, p)
							sums[rel] = sha256.Sum256(data)
							return nil
						})
					}
					if len(sums) == 0 {
						t.Fatalf("the build in %s cached no object", wd)
					}
					return sums
				}
				first, again, elsewhere := build(0, here), build(1, here), build(2, there)
				for _, pair := range []struct {
					what string
					b    map[string][32]byte
				}{{"a second build from the same directory", again}, {"a build from another directory", elsewhere}} {
					var differ []string
					for key, sum := range first {
						if other, ok := pair.b[key]; ok && other != sum {
							differ = append(differ, key)
						}
					}
					sort.Strings(differ)
					if len(differ) > 0 {
						t.Errorf("%s put %d of %d objects under the first build's keys with other bytes: %s", pair.what, len(differ), len(first), strings.Join(differ, " "))
					}
				}
				// The same directory and the same flags are the same
				// keys: the comparison above is not empty.
				for key := range first {
					if _, ok := again[key]; !ok {
						t.Errorf("a second build from the same directory cached %s under another key", key)
					}
				}
			})
		}
	}
}
