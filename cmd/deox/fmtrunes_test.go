package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestStringSpecCountsRunes: a string's width and precision under an
// f-string spec count runes, as strings.pad_left does, and a precision
// never cuts one: {"été":.1} once gave the lone byte 0xC3, valid UTF-8
// made invalid, and a width padded "été" by bytes, to fewer columns
// than pad_left. The same on the C and LLVM backends and wasi/wasm32.
func TestStringSpecCountsRunes(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program with each backend")
	}
	want := strings.Join([]string{
		"195.169",
		"195.169.116",
		"240.159.152.128",
		"",
		"[   été] [été   ] [    ét] [😀   ]",
		"[   été]",
		"195.124.32.32.195.122.124",
		"[   ab] [ab   ] [ab]",
	}, "\n") + "\n"
	cache := sharedCache(t)
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs(filepath.Join("testdata", "fmtrunes.dx"))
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
			bin := filepath.Join(t.TempDir(), "fmtrunes")
			if e.wasm {
				bin += ".wasm"
			}
			args := append(append([]string{"build"}, e.flags...), "-o", bin, src)
			build := exec.Command(driver(t), args...)
			build.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("deox %s: %v\n%s", strings.Join(args, " "), err, out)
			}
			run := exec.Command(bin)
			if e.wasm {
				run = exec.Command("wasmtime", "run", bin)
			}
			out, err := run.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if string(out) != want {
				t.Errorf("got\n%s\nwant\n%s", out, want)
			}
		})
	}
}
