package main

import (
	"crypto/sha256"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
// compiler ran in. A fourth build is of another program, which shares
// the runtime's key and the standard library's: the same holds (asm's
// review: a debug build compiled the runtime in the program's directory
// of sources). Under both backends, for DEOX_CFLAGS=-g, -g, and -g
// -trimpath, and for a plain build, which asks for no debug information
// (#2453): the C unit's bitcode named its file of the build's directory
// (source_filename), the hardening probe's IR its own temporary
// directory (ModuleID), and every frame report the build's directory, a
// different content under one key each build. The objects, the bitcode,
// the probe's IR and the frame reports are compared.
func TestDebugObjectsOneContent(t *testing.T) {
	slow(t, "forty-eight builds, each compiling every object")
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
		{"plain", nil, nil},
	}
	// The C backend with the system's cc and with clang: the maps are
	// read the same by both, the later one winning where two match.
	for _, backend := range []string{"c", "c-clang", "llvm"} {
		for _, m := range modes {
			t.Run(backend+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				var ccEnv []string
				switch backend {
				case "llvm":
					if _, err := llvmClang(); err != nil {
						t.Skipf("no clang for the LLVM backend: %v", err)
					}
				case "c-clang":
					if _, err := exec.LookPath("clang"); err != nil {
						t.Skip("no clang")
					}
					ccEnv = []string{"CC=clang"}
				}
				be := strings.TrimSuffix(backend, "-clang")
				root := t.TempDir()
				cache := filepath.Join(root, "cache")
				here := filepath.Join(root, "a")
				there := filepath.Join(root, "another-working-directory")
				for _, d := range []string{here, there} {
					if err := os.MkdirAll(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				other := filepath.Join(root, "other.dx")
				if err := os.WriteFile(other, []byte("import \"os\"\n\nfn main() {\n    println(f\"{os.args().len()}\")\n}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				build := func(i int, wd, prog string) map[string][32]byte {
					// Every object compiled again: the last build's go.
					for _, sub := range []string{"obj", "rt", "bin"} {
						os.RemoveAll(filepath.Join(cache, sub))
					}
					args := append(append([]string{"build", "-backend=" + be}, m.flags...), "-o", filepath.Join(root, "prog"+string(rune('0'+i))), prog)
					cmd := exec.Command(driver(t), args...)
					cmd.Dir = wd
					cmd.Env = append(append(append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "TMPDIR="+wd), m.env...), ccEnv...)
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("%v in %s: %v\n%s", args, wd, err, out)
					}
					sums := map[string][32]byte{}
					for _, sub := range []string{"obj", "rt"} {
						filepath.WalkDir(filepath.Join(cache, sub), func(p string, d fs.DirEntry, err error) error {
							if err != nil || d.IsDir() {
								return nil
							}
							if ext := filepath.Ext(p); ext != ".o" && ext != ".bc" && ext != ".su" && ext != ".ll" {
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
				first, again, elsewhere, another := build(0, here, prog), build(1, here, prog), build(2, there, prog), build(3, here, other)
				for _, pair := range []struct {
					what string
					b    map[string][32]byte
				}{{"a second build from the same directory", again}, {"a build from another directory", elsewhere}, {"another program's build", another}} {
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

// TestDebugMapsKeepProgramsApart: mapping the directories out of the
// debug information does not make two programs one (#2417, the leader's
// review). Two different programs, each main.dx in a directory of its
// own, are built from there into one cache, with every way of asking for
// debug information: each program prints its own line.
func TestDebugMapsKeepProgramsApart(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []struct {
		name  string
		env   []string
		flags []string
	}{
		{"cflags", []string{"DEOX_CFLAGS=-g"}, nil},
		{"g", nil, []string{"-g"}},
		{"trimpath", nil, []string{"-g", "-trimpath"}},
		{"plain", nil, nil},
	} {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			cache := filepath.Join(root, "cache")
			for _, word := range []string{"first", "second"} {
				dir := filepath.Join(root, word)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte("fn main() {\n    println(\""+word+"\")\n}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				bin := filepath.Join(dir, "prog")
				args := append(append([]string{"build"}, m.flags...), "-o", bin, "main.dx")
				cmd := exec.Command(driver(t), args...)
				cmd.Dir = dir
				cmd.Env = append(append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "TMPDIR="+dir), m.env...)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v in %s: %v\n%s", args, dir, err, out)
				}
				out, err := exec.Command(bin).CombinedOutput()
				if err != nil || string(out) != word+"\n" {
					t.Errorf("the program of %s printed %q (%v), want %q: it was given another's object", dir, out, err, word+"\n")
				}
			}
		})
	}
}

// TestDebugMapsNotGivenToTCC: a fast build whose $DEOX_CFLAGS asks for
// debug information hands tcc no path map (#2417, the leader's review).
// tcc is given only the -D, -U and -I flags and -pthread
// (target.TCCFlags), so its objects carry no debug information and no
// path. A stand-in tcc that refuses -fdebug-prefix-map, and -g with it,
// compiles what it is given with cc and logs each run; the build must
// end well, and the log must hold neither. Where the driver does not
// use tcc at all, the log is empty, and the test says so.
func TestDebugMapsNotGivenToTCC(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("tcc is used for ELF hosts, and the stand-in is a shell script")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no cc")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	prog, err := filepath.Abs("testdata/debug.dx")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	log := filepath.Join(root, "tcc.log")
	tcc := filepath.Join(root, "tcc")
	script := `#!/bin/sh
for a in "$@"; do
	case "$a" in
	-print-search-dirs) exit 1 ;;
	-fdebug-prefix-map=*|-g|-g[0-9a-z]*) echo "refused $a" >> '` + log + `'; echo "tcc: error: invalid option -- '$a'" >&2; exit 1 ;;
	esac
done
echo "ran $*" >> '` + log + `'
exec cc "$@"
`
	if err := os.WriteFile(tcc, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(driver(t), "build", "-fast", "-o", filepath.Join(root, "prog"), prog)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "DEOX_TCC="+tcc, "DEOX_CFLAGS=-g", "TMPDIR="+root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the fast build: %v\n%s", err, out)
	}
	data, _ := os.ReadFile(log)
	if strings.Contains(string(data), "refused ") {
		t.Errorf("tcc was handed a path map or -g:\n%s", data)
	}
	if strings.Count(string(data), "ran ") == 0 {
		t.Logf("the driver did not use tcc for this build: nothing was handed to it")
	} else {
		t.Logf("tcc compiled %d objects, without a path map", strings.Count(string(data), "ran "))
	}
}

// TestDebugFlagsKeepRelativePaths: a relative path in $DEOX_CFLAGS is
// read from where the user stands in every compile of a build that asks
// for debug information, the LLVM backend's bitcode of the C unit among
// them, which is read from standard input for its name (#2417, rename's
// review: compiled in the build's directory, it found no inc/pre.h, and
// the driver compiled the unit with cc instead, saying nothing).
func TestDebugFlagsKeepRelativePaths(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	prog, err := filepath.Abs("testdata/debug.dx")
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
			if err := os.MkdirAll(filepath.Join(root, "inc"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "inc", "pre.h"), []byte("#define DX_TEST_PRE 1\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			// A header written just before a compile leaves its object,
			// the bitcode looked for below, out of the cache (#2426's
			// changeSlack).
			settle()
			cmd := exec.Command(driver(t), "build", "-backend="+backend, "-o", filepath.Join(root, "prog"), prog)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "DEOX_CFLAGS=-g -include inc/pre.h")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("a build with -include inc/pre.h, relative to %s: %v\n%s", root, err, out)
			}
			// A bitcode compile that fails leaves the C unit to cc, with
			// no word: the bitcode must be in the cache.
			if bc, _ := filepath.Glob(filepath.Join(root, "cache", "obj", "*.bc")); backend == "llvm" && len(bc) == 0 {
				t.Errorf("the C unit's bitcode was not built: its compile did not find inc/pre.h, relative to %s", root)
			}
		})
	}
}
