package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestCStrdupExport: an export hands C a string to keep with
// ffi.c_strdup (#2269), where a pointer into a string of its own
// would dangle once it returns. A C host linked with the library
// calls each export, reads the string with strlen and printf after the
// call has returned, and frees it with free(), under AddressSanitizer
// for both backends: no read of freed memory, no free of memory not
// malloc's, nothing leaked.
func TestCStrdupExport(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	if runtime.GOOS != "linux" {
		t.Skip("LeakSanitizer is Linux's")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pkg := filepath.Join(dir, "plib")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "plib.dx"), []byte(strdupLibrary), 0o644); err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(dir, "host.c")
	if err := os.WriteFile(host, []byte(strdupHost), 0o644); err != nil {
		t.Fatal(err)
	}
	const want = "19 a name made in deox\n7 hello 7\n0 []\n"
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "llvm" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("no clang")
				}
			}
			out := filepath.Join(dir, backend)
			if err := os.MkdirAll(out, 0o755); err != nil {
				t.Fatal(err)
			}
			lib := filepath.Join(out, "libplib.a")
			build := exec.Command(driver(t), "build", "-buildmode=c-archive", "-backend="+backend, "-o", lib, pkg)
			build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address -g")
			if b, err := build.CombinedOutput(); err != nil {
				t.Fatalf("deox build: %v\n%s", err, b)
			}
			bin := filepath.Join(out, "host")
			cc := exec.Command("cc", "-fsanitize=address", "-g", "-Wall", "-Werror", "-std=c11", "-I", out, "-o", bin, host, lib, "-lm", "-lpthread")
			if b, err := cc.CombinedOutput(); err != nil {
				if strings.Contains(string(b), "asan") || strings.Contains(string(b), "sanitize") {
					t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", b)
				}
				t.Fatalf("linking the host: %v\n%s", err, b)
			}
			b, err := exec.Command(bin).CombinedOutput()
			if text := string(b); err != nil || strings.Contains(text, "Sanitizer") || text != want {
				t.Errorf("the host: %v\n%s\nwant\n%s", err, text, want)
			}
		})
	}
}

const strdupLibrary = `import "ffi"

@export("plib_name")
fn name() -> *mut ffi.c_char => ffi.c_strdup("a name made in deox")

@export("plib_greet")
fn greet(n: ffi.c_int) -> *mut ffi.c_char => ffi.c_strdup(f"hello {n}")

@export("plib_empty")
fn empty() -> *mut ffi.c_char => ffi.c_strdup("")
`

const strdupHost = `#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "libplib.h"

int main(void) {
	char *s = plib_name();
	char *g = plib_greet(7);
	char *e = plib_empty();
	printf("%zu %s\n%zu %s\n%zu [%s]\n", strlen(s), s, strlen(g), g, strlen(e), e);
	free(s);
	free(g);
	free(e);
	return 0;
}
`
