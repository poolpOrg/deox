package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPathWithNulIsRefused: a path that holds a NUL byte names no file.
// C ends a string at its first NUL, so "dir/keep\0.txt" handed to the
// system as it was wrote over, renamed and removed dir/keep. Each file
// operation now answers invalid argument and keep is left as it was,
// on the C and LLVM backends and on wasi/wasm32; a variable's name
// with a NUL is no variable's.
func TestPathWithNulIsRefused(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program with each backend")
	}
	want := strings.Join([]string{
		"write keep: ok",
		"write: Invalid argument",
		"rename from: Invalid argument",
		"rename to: Invalid argument",
		"mkdir: Invalid argument",
		"remove: Invalid argument",
		"stat: Invalid argument",
		"read: Invalid argument",
		"exists: false",
		"env: None",
		"keep: precious",
	}, "\n") + "\n"
	cache := sharedCache(t)
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs(filepath.Join("testdata", "pathnul.dx"))
	if err != nil {
		t.Fatal(err)
	}
	type execution struct {
		name  string
		flags []string
		wasm  bool
	}
	execs := []execution{{name: "c"}}
	if _, err := llvmClang(); err == nil {
		execs = append(execs, execution{name: "llvm", flags: []string{"-backend=llvm"}})
	}
	if why := wasmMissing(); why == "" {
		execs = append(execs, execution{name: "wasm32", flags: []string{"-target", "wasi/wasm32"}, wasm: true})
	} else {
		t.Logf("%s: wasi/wasm32 is not run", why)
	}
	for _, e := range execs {
		t.Run(e.name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "pathnul")
			if e.wasm {
				bin += ".wasm"
			}
			args := append(append([]string{"build"}, e.flags...), "-o", bin, src)
			build := exec.Command(driver(t), args...)
			build.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("deox %s: %v\n%s", strings.Join(args, " "), err, out)
			}
			dir := t.TempDir()
			var run *exec.Cmd
			if e.wasm {
				run = exec.Command("wasmtime", "run", "--dir="+dir+"::/d", bin, "/d")
			} else {
				run = exec.Command(bin, dir)
			}
			out, err := run.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if string(out) != want {
				t.Errorf("got\n%s\nwant\n%s", out, want)
			}
			names, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(names) != 1 || names[0].Name() != "keep" {
				var got []string
				for _, n := range names {
					got = append(got, n.Name())
				}
				t.Errorf("the directory holds %v, want keep alone", got)
			}
		})
	}
}
