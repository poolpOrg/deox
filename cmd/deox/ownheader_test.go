package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestOwnHeaderRebuilds: a header a program brings itself, imported as
// a package (import "x.h"), edited in place between two builds into one
// cache, its size and time kept, gives the program of the header as it
// is (#2426's third box). The generated C does not include the header:
// what it declares reaches the unit as the binding clang reads at check
// (internal/bind), deox text in the unit, and so in its key. The rows:
//   - own: the header beside the package, its macro edited;
//   - included: a header it includes, beside it, edited, the macro the
//     package binds defined by expanding the other;
//   - pkg-config: the header in a directory a link line's pkg-config
//     names (-I), imported by its name;
//
// each with no flags naming a path, where the dependency lists of
// #2426 are not kept, and with one (DEOX_CFLAGS=-I EMPTY), where they
// are.
func TestOwnHeaderRebuilds(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the pkg-config stand-in is a shell script")
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skipf("no %s", "clang")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []string{"own", "included", "pkg-config"} {
		for _, flags := range []string{"none", "path"} {
			t.Run(row+"/"+flags, func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				pkg, lib, empty := filepath.Join(root, "prog"), filepath.Join(root, "lib"), filepath.Join(root, "empty")
				for _, d := range []string{pkg, lib, empty} {
					if err := os.MkdirAll(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				dir, imp, link := pkg, "x.h", ""
				env := append(os.Environ(), "DEOX_CACHE="+filepath.Join(root, "cache"), "DEOX_STD="+std, "DEOX_CFLAGS=")
				if row == "pkg-config" {
					dir, imp, link = lib, "fakehdr.h", "link \"pkg-config:fakehdr\"\n"
					pc := filepath.Join(root, "pkg-config")
					script := "#!/bin/sh\ncase \" $* \" in *--cflags*) printf '%s\\n' '-I" + lib + "' ;; *--libs*) printf '\\n' ;; *) ;; esac\nexit 0\n"
					if err := os.WriteFile(pc, []byte(script), 0o755); err != nil {
						t.Fatal(err)
					}
					env = append(env, "PKG_CONFIG="+pc)
				}
				if flags == "path" {
					env = append(env, "DEOX_CFLAGS=-I "+empty)
				}
				name := imp[:len(imp)-2]
				prog := fmt.Sprintf("import %q\n%s\nfn main() {\n    println(f\"{%s.DEOX_OWN_VALUE}\")\n}\n", imp, link, name)
				if err := os.WriteFile(filepath.Join(pkg, "main.dx"), []byte(prog), 0o644); err != nil {
					t.Fatal(err)
				}
				// The header at v, its size and time the same for each v.
				var keep time.Time
				header := func(v int) {
					path, text := filepath.Join(dir, imp), fmt.Sprintf("#define DEOX_OWN_VALUE %d\n", v)
					if row == "included" {
						path, text = filepath.Join(dir, "y.h"), fmt.Sprintf("#define DEOX_OWN_INNER %d\n", v)
						if err := os.WriteFile(filepath.Join(dir, imp), []byte("#include \"y.h\"\n#define DEOX_OWN_VALUE DEOX_OWN_INNER\n"), 0o644); err != nil {
							t.Fatal(err)
						}
					}
					if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
						t.Fatal(err)
					}
					if keep.IsZero() {
						st, err := os.Stat(path)
						if err != nil {
							t.Fatal(err)
						}
						keep = st.ModTime()
					}
					if err := os.Chtimes(path, keep, keep); err != nil {
						t.Fatal(err)
					}
				}
				bin := filepath.Join(root, "prog.bin")
				for _, v := range []int{1, 2} {
					header(v)
					settle()
					cmd := exec.Command(driver(t), "build", "-o", bin, pkg)
					cmd.Dir = root
					cmd.Env = env
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("build with the header at %d: %v\n%s", v, err, out)
					}
					out, err := exec.Command(bin).CombinedOutput()
					if want := fmt.Sprintf("%d\n", v); err != nil || string(out) != want {
						t.Errorf("with the header edited to %d, the program printed %q (%v), want %q: the cache gave the objects of the header before", v, out, err, want)
					}
				}
			})
		}
	}
}
