package main

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestDebugBuildKeepsRelativePaths: a relative path in $DEOX_CFLAGS is
// the user's, read from the directory deox is run from, in a debug
// build too (#2420). A debug build compiles its units, and since #2419
// its runtime and gdb's script, in directories of the cache, so the C
// compiler read the path from there: -include rel.h, and a header found
// only through -I inc, beside the user and not in the cache. Each row
// is a build from that directory, with -g and without, the build
// without it the control: its compiles run where the user stands. On
// main the -g builds failed, "compiling the runtime failed" at
// "fatal error: rel.h: No such file or directory", which names no
// directory. On the LLVM backend a build without -g must build the C
// unit's bitcode too, as a bitcode compile that fails leaves the unit to
// cc with no word (TestDebugFlagsKeepRelativePaths); a debug build makes
// none.
func TestDebugBuildKeepsRelativePaths(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	prog, err := filepath.Abs("testdata/debug.dx")
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		name, cflags string
	}{
		{"include", "-include rel.h"},
		{"I", "-I inc -include only.h"},
	}
	for _, backend := range []string{"c", "llvm"} {
		for _, r := range rows {
			for _, g := range []bool{true, false} {
				mode := "g"
				if !g {
					mode = "plain"
				}
				t.Run(backend+"/"+r.name+"/"+mode, func(t *testing.T) {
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
					for name, text := range map[string]string{"rel.h": "#define DX_TEST_REL 1\n", "inc/only.h": "#define DX_TEST_ONLY 1\n"} {
						if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
							t.Fatal(err)
						}
					}
					// A header written just before a compile leaves its
					// object, the bitcode looked for below, out of the
					// cache (#2426's changeSlack).
					settle()
					args := []string{"build", "-backend=" + backend, "-o", filepath.Join(root, "prog"), prog}
					if g {
						args = append([]string{"build", "-g"}, args[1:]...)
					}
					cmd := exec.Command(driver(t), args...)
					cmd.Dir = root
					cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "DEOX_CFLAGS="+r.cflags)
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("deox %v with DEOX_CFLAGS=%q, run from %s: %v\n%s", args[:len(args)-3], r.cflags, root, err, out)
					}
					// A debug build makes no bitcode of its unit (whole).
					if bc, _ := filepath.Glob(filepath.Join(root, "cache", "obj", "*.bc")); backend == "llvm" && !g && len(bc) == 0 {
						t.Errorf("DEOX_CFLAGS=%q: the C unit's bitcode was not built, so its compile did not find the header the flags name, relative to %s", r.cflags, root)
					}
					if out, err := exec.Command(filepath.Join(root, "prog")).CombinedOutput(); err != nil {
						t.Errorf("the program built: %v\n%s", err, out)
					}
				})
			}
		}
	}
}

// TestTrimpathKeepsUserPathsOut: a relative path in $DEOX_CFLAGS, made
// absolute where deox runs (#2420), is not in the objects of a -trimpath
// build: two builds -g -trimpath from two directories, each holding
// the same rel.h, with -include rel.h, make the same program, and
// neither directory's path is in it or in an object either cached. And
// the cache's keys hold the flag as resolved: a build from a third
// directory into the first's cache, its rel.h an #error, compiles
// again and stops at it, where a key of the flag as written would have
// handed it the first build's objects.
func TestTrimpathKeepsUserPathsOut(t *testing.T) {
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
			build := func(dir, header, cache string) ([]byte, error) {
				wd := filepath.Join(root, dir)
				if err := os.MkdirAll(wd, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(wd, "rel.h"), []byte(header), 0o644); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(driver(t), "build", "-g", "-trimpath", "-backend="+backend, "-o", filepath.Join(root, dir+".prog"), prog)
				cmd.Dir = wd
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, cache), "DEOX_STD="+std, "DEOX_CFLAGS=-include rel.h")
				return cmd.CombinedOutput()
			}
			// A variable, so that the debug information names the header
			// by its path (a #define alone names no file); weak, as each
			// object holds it.
			const header = "__attribute__((weak, used)) int dx_test_rel = 1;\n"
			for _, d := range []string{"first", "second"} {
				if out, err := build(d, header, d+"-cache"); err != nil {
					t.Fatalf("deox build -g -trimpath from %s: %v\n%s", d, err, out)
				}
			}
			a, errA := os.ReadFile(filepath.Join(root, "first.prog"))
			b, errB := os.ReadFile(filepath.Join(root, "second.prog"))
			if errA != nil || errB != nil {
				t.Fatal(errA, errB)
			}
			if !bytes.Equal(a, b) {
				t.Errorf("the two -trimpath programs differ")
			}
			for _, d := range []string{"first", "second"} {
				dir := []byte(filepath.Join(root, d))
				files := []string{filepath.Join(root, d+".prog")}
				filepath.WalkDir(filepath.Join(root, d+"-cache"), func(p string, e fs.DirEntry, err error) error {
					if err == nil && !e.IsDir() && (strings.HasSuffix(p, ".o") || strings.HasSuffix(p, ".bc")) {
						files = append(files, p)
					}
					return nil
				})
				for _, f := range files {
					if data, err := os.ReadFile(f); err == nil && bytes.Contains(data, dir) {
						t.Errorf("%s holds the directory the build was run from, %s", f, dir)
					}
				}
			}
			out, err := build("third", "#error \"the third directory's rel.h\"\n", "first-cache")
			if err == nil || !strings.Contains(string(out), "the third directory's rel.h") {
				t.Errorf("a build from another directory into the same cache, its rel.h an #error, was not compiled again: %v\n%s", err, out)
			}
		})
	}
}

// TestScriptCacheResolvesRelativeFlags: deox run's cache of programs
// keys $DEOX_CFLAGS as the build reads it, each relative path resolved
// where deox runs (#2420, syntax's review). One script and one cache,
// DEOX_CFLAGS=-include rel.h, run from two directories: from the first,
// whose rel.h is a comment, it prints its line; from the second, whose
// rel.h is an #error, it builds again and stops there. A key of the
// flags as written handed the second the first one's program, which
// printed the line.
func TestScriptCacheResolvesRelativeFlags(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	script := filepath.Join(root, "s.dx")
	if err := os.WriteFile(script, []byte("fn main() {\n    println(\"hi\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(dir, header string) (string, error) {
		wd := filepath.Join(root, dir)
		if err := os.MkdirAll(wd, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wd, "rel.h"), []byte(header), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(driver(t), "run", script)
		cmd.Dir = wd
		var env []string
		for _, e := range os.Environ() {
			if k, _, _ := strings.Cut(e, "="); k != "DEOX_CFLAGS" && k != "DEOX_CACHE" {
				env = append(env, e)
			}
		}
		cmd.Env = append(env, "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_CFLAGS=-include rel.h")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("a", "/* a's header */\n"); err != nil || out != "hi\n" {
		t.Fatalf("deox run from a: %v\n%s", err, out)
	}
	out, err := run("b", "#error \"b's rel.h\"\n")
	if err == nil || !strings.Contains(out, "b's rel.h") {
		t.Errorf("deox run from b, its rel.h an #error, ran the program cached from a: %v\n%s", err, out)
	}
}

// TestTrimpathMapsFileMacros: under -trimpath, a header named by a path
// that #2420 made absolute keeps the user's directory out of __FILE__
// as well as out of the debug information (asm's review). A header
// whose constructor prints __FILE__, given by -include rel.h or found
// through -I inc, built -trimpath with -g and without on both backends:
// the program prints the header's name without the directory it was
// built from, and holds no copy of that directory. -fdebug-prefix-map
// maps the debug information only; on main the name was relative,
// "./rel.h", and the absolute -include made it the directory's.
func TestTrimpathMapsFileMacros(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	prog, err := filepath.Abs("testdata/debug.dx")
	if err != nil {
		t.Fatal(err)
	}
	// No system header: one before the runtime's own feature macros
	// would take them away from deox.c. puts as C declares it.
	const header = "int puts(const char *);\n__attribute__((constructor)) static void dx_test_file(void) { puts(\"HEADER \" __FILE__); }\n"
	rows := []struct{ name, cflags, file string }{
		{"include", "-include rel.h", "rel.h"},
		{"I", "-I inc -include inc.h", "inc/inc.h"},
	}
	for _, backend := range []string{"c", "llvm"} {
		for _, r := range rows {
			for _, g := range []bool{false, true} {
				name := backend + "/" + r.name + "/plain"
				if g {
					name = backend + "/" + r.name + "/g"
				}
				t.Run(name, func(t *testing.T) {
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
					if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(r.file)), []byte(header), 0o644); err != nil {
						t.Fatal(err)
					}
					args := []string{"build", "-trimpath", "-backend=" + backend, "-o", filepath.Join(root, "prog"), prog}
					if g {
						args = append([]string{"build", "-g"}, args[1:]...)
					}
					cmd := exec.Command(driver(t), args...)
					cmd.Dir = root
					cmd.Env = append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "DEOX_CFLAGS="+r.cflags)
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("deox %v with DEOX_CFLAGS=%q: %v\n%s", args[:len(args)-3], r.cflags, err, out)
					}
					out, _ := exec.Command(filepath.Join(root, "prog")).CombinedOutput()
					if !strings.Contains(string(out), "HEADER ") {
						t.Fatalf("the header's constructor did not run:\n%s", out)
					}
					if strings.Contains(string(out), root) {
						t.Errorf("__FILE__ names the directory the build was run from:\n%s", out)
					}
					if data, err := os.ReadFile(filepath.Join(root, "prog")); err == nil && bytes.Contains(data, []byte(root)) {
						t.Errorf("the -trimpath program holds the directory the build was run from, %s", root)
					}
				})
			}
		}
	}
}
