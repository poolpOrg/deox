package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestCacheWhy: `deox cache why PATH` after a build of PATH into one
// cache, with one thing changed between, says which key misses and the
// reason the cache can tell (#2506), and writes nothing into the cache:
// every row's cache holds the same files with the same times after it.
// Rows:
//   - hit: nothing changed;
//   - text: the program edited: its unit misses, and the executable is
//     not looked up;
//   - secret: DEOX_CFLAGS=-DSECRET_TOKEN=hunter2, then hunter3: the
//     units miss, and neither value nor a digest of one is printed,
//     in the text or the JSON (the leader's review);
//   - header: an -include'd header edited in place, its size and time
//     kept: named;
//   - shadowing: a header put ahead along -I of the one read: named;
//   - link: the archive's directory given in a linker response file,
//     which the search does not read: the executable is never kept,
//     and the library is named;
//   - archive: the archive replaced with its flags the same: every
//     object a hit, the executable a miss;
//   - trimpath: a -trimpath build and why -trimpath, the header edited:
//     no path of the test's directories is printed whole.
func TestCacheWhy(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the pkg-config stand-in is a shell script")
	}
	for _, tool := range []string{"cc", "ar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []string{"hit", "text", "secret", "header", "shadowing", "link", "archive", "trimpath"} {
		t.Run(row, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			write := func(name, text string) string {
				t.Helper()
				p := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				return p
			}
			prog := write("main.dx", "fn main() {\n    println(\"one\")\n}\n")
			cflags := ""
			var buildFlags []string
			pc := ""
			switch row {
			case "secret":
				cflags = "-DSECRET_TOKEN=hunter2"
			case "header", "trimpath":
				cflags = "-include " + write("x.h", "#define DEOX_X 1\n")
				if row == "trimpath" {
					buildFlags = []string{"-trimpath"}
				}
			case "shadowing":
				write("b/y.h", "#define DEOX_Y 1\n")
				if err := os.MkdirAll(filepath.Join(root, "a"), 0o755); err != nil {
					t.Fatal(err)
				}
				cflags = "-include " + write("top.h", "#include <y.h>\n") + " -I " + filepath.Join(root, "a") + " -I " + filepath.Join(root, "b")
			case "link", "archive":
				lib := filepath.Join(root, "lib")
				src := write("lib/own.c", "int deox_own_value(void) { return 1; }\n")
				obj := filepath.Join(lib, "own.o")
				for _, args := range [][]string{{"cc", "-c", "-o", obj, src}, {"ar", "rcs", filepath.Join(lib, "libdeoxown.a"), obj}} {
					if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
						t.Fatalf("%v: %v\n%s", args, err, out)
					}
				}
				libs := "-L" + lib + " -ldeoxown"
				if row == "link" {
					libs = "-Wl,@" + write("ld.rsp", "-L"+lib+"\n") + " -ldeoxown"
				}
				pc = write("pkg-config", "#!/bin/sh\ncase \" $* \" in *--libs*) printf '%s\\n' '"+libs+"' ;; *) printf '\\n' ;; esac\nexit 0\n")
				if err := os.Chmod(pc, 0o755); err != nil {
					t.Fatal(err)
				}
				prog = write("main.dx", "import \"ffi\"\n\nlink \"pkg-config:deoxown\"\n\nextern \"c\" fn deox_own_value() -> ffi.c_int\n\nfn main() {\n    let mut v: ffi.c_int = 0\n    unsafe { v = deox_own_value() }\n    println(f\"{v as int}\")\n}\n")
			}
			cache := filepath.Join(root, "cache")
			env := func() []string {
				e := append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "DEOX_CFLAGS="+cflags)
				if pc != "" {
					e = append(e, "PKG_CONFIG="+pc)
				}
				return e
			}
			deox := func(args ...string) string {
				t.Helper()
				cmd := exec.Command(driver(t), args...)
				cmd.Dir, cmd.Env = root, env()
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("deox %s: %v\n%s", strings.Join(args, " "), err, out)
				}
				return string(out)
			}
			// Past the slack within which a file's change keeps a
			// compile out of the cache (target's changeSlack).
			settle()
			deox(append(append([]string{"build"}, buildFlags...), "-o", filepath.Join(root, "prog"), prog)...)
			switch row {
			case "text":
				write("main.dx", "fn main() {\n    println(\"two\")\n}\n")
			case "secret":
				cflags = "-DSECRET_TOKEN=hunter3"
			case "header", "trimpath":
				x := filepath.Join(root, "x.h")
				st, err := os.Stat(x)
				if err != nil {
					t.Fatal(err)
				}
				write("x.h", "#define DEOX_X 2\n")
				if err := os.Chtimes(x, st.ModTime(), st.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "shadowing":
				write("a/y.h", "#define DEOX_Y 2\n")
			case "archive":
				a := filepath.Join(root, "lib", "libdeoxown.a")
				os.Remove(a)
				write("lib/own.c", "int deox_own_value(void) { return 2; }\n")
				obj := filepath.Join(root, "lib", "own.o")
				for _, args := range [][]string{{"cc", "-c", "-o", obj, filepath.Join(root, "lib", "own.c")}, {"ar", "rcs", a, obj}} {
					if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
						t.Fatalf("%v: %v\n%s", args, err, out)
					}
				}
			}
			before := cacheState(t, cache)
			why := append(append([]string{"cache", "why"}, buildFlags...), prog)
			out := deox(why...)
			js := deox(append([]string{"cache", "why", "-json"}, why[2:]...)...)
			if after := cacheState(t, cache); after != before {
				t.Errorf("deox cache why changed the cache:\nbefore:\n%s\nafter:\n%s", before, after)
			}
			var rep struct {
				Objects, Hits int
				Entries       []struct {
					What    string
					Hit     bool
					Reasons []string
				}
			}
			if err := json.Unmarshal([]byte(js), &rep); err != nil {
				t.Fatalf("-json: %v\n%s", err, js)
			}
			exe := ""
			for _, e := range rep.Entries {
				if e.What == "the executable" {
					exe = fmt.Sprintf("hit=%v %s", e.Hit, strings.Join(e.Reasons, "; "))
				}
			}
			has := func(s string) {
				t.Helper()
				if !strings.Contains(out, s) {
					t.Errorf("the report does not say %q:\n%s", s, out)
				}
			}
			switch row {
			case "hit":
				if rep.Hits != rep.Objects || rep.Objects < 2 || !strings.HasPrefix(exe, "hit=true") {
					t.Errorf("nothing changed: %d of %d objects hit, the executable %s:\n%s", rep.Hits, rep.Objects, exe, out)
				}
			case "text":
				has("package main: miss")
				has("no object under its key")
				if !strings.Contains(exe, "not looked up") {
					t.Errorf("the executable: %s, want not looked up", exe)
				}
			case "secret":
				has("miss")
				digest := sha256.Sum256([]byte("hunter2"))
				for _, s := range []string{"hunter2", "hunter3", hex.EncodeToString(digest[:])[:8]} {
					if strings.Contains(out, s) || strings.Contains(js, s) {
						t.Errorf("the report prints %q, a value of the environment or a digest of one:\n%s\n%s", s, out, js)
					}
				}
			case "header":
				has(filepath.Join(root, "x.h") + " was written after the object was")
			case "shadowing":
				has(filepath.Join(root, "a", "y.h") + " appeared")
			case "link":
				if rep.Hits != rep.Objects || !strings.Contains(exe, "never kept") || !strings.Contains(exe, "-ldeoxown") {
					t.Errorf("an incomplete link: %d of %d objects hit, the executable %s", rep.Hits, rep.Objects, exe)
				}
			case "archive":
				if rep.Hits != rep.Objects || !strings.HasPrefix(exe, "hit=false") || !strings.Contains(exe, "a library") {
					t.Errorf("the archive replaced: %d of %d objects hit, the executable %s", rep.Hits, rep.Objects, exe)
				}
			case "trimpath":
				has("x.h was written after the object was")
				if strings.Contains(out, root) || strings.Contains(js, root) {
					t.Errorf("-trimpath: the report prints the test's directory %s:\n%s", root, out)
				}
			}
		})
	}
}

// TestCacheWhyNoCache: with no cache there, why and ls say so, and make
// none (#2506).
func TestCacheWhyNoCache(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	prog := filepath.Join(root, "main.dx")
	if err := os.WriteFile(prog, []byte("fn main() {\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(root, "cache")
	for _, args := range [][]string{{"cache", "why", prog}, {"cache", "ls"}} {
		cmd := exec.Command(driver(t), args...)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "no cache there yet") {
			t.Errorf("deox %s with no cache: %v\n%s", strings.Join(args, " "), err, out)
		}
		if _, err := os.Stat(cache); err == nil {
			t.Fatalf("deox %s made the cache", strings.Join(args, " "))
		}
	}
}

// TestCacheLs: deox cache ls lists the directories a build filled, and
// -json is the same as one object (#2506).
func TestCacheLs(t *testing.T) {
	t.Parallel()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	prog := filepath.Join(root, "main.dx")
	if err := os.WriteFile(prog, []byte("fn main() {\n    println(\"ls\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "DEOX_CFLAGS=")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(driver(t), args...)
		cmd.Dir, cmd.Env = root, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("deox %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	run("build", "-o", filepath.Join(root, "prog"), prog)
	out := run("cache", "ls")
	for _, d := range []string{"bin/", "obj/", "rt/"} {
		if !strings.Contains(out, "  "+d) {
			t.Errorf("ls does not list %s:\n%s", d, out)
		}
	}
	var rep struct {
		Dirs []struct {
			Dir   string
			Files int
		}
	}
	if err := json.Unmarshal([]byte(run("cache", "ls", "-json")), &rep); err != nil {
		t.Fatal(err)
	}
	files := map[string]int{}
	for _, d := range rep.Dirs {
		files[d.Dir] = d.Files
	}
	if files["bin"] != 1 || files["obj"] == 0 {
		t.Errorf("ls -json: %v, want one executable and objects", files)
	}
	cmd := exec.Command(driver(t), "cache", "why", "-g", prog)
	cmd.Dir, cmd.Env = root, env
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "-g") {
		t.Errorf("why -g: %v, want refused:\n%s", err, out)
	}
}

// cacheState is every file of the cache with its size and time of last
// write, for a test that it is unchanged.
func cacheState(t *testing.T, cache string) string {
	t.Helper()
	var b strings.Builder
	filepath.WalkDir(cache, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		fmt.Fprintf(&b, "%s %d %s\n", p, info.Size(), info.ModTime().Format(time.RFC3339Nano))
		return nil
	})
	return b.String()
}
