package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPanicValues checks what a fast build's failed check says (deox
// run builds fast): the values it saw, and its place where it has one
// (deox_core.h, DX_SITES). A release build says only the fault, and
// once how to see the rest (TestPrograms holds those lines).
func TestPanicValues(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	for _, c := range []struct {
		name, body, want string
	}{
		{"index", "let xs = [1, 2, 3]\n    let i = xs.len()\n    println(f\"{xs[i]}\")", "panic: index out of range: 3 for length 3, at index.dx:4:19"},
		{"slice", "let s = \"hello\"\n    println(s[2..9])", "panic: slice bounds out of range: 2..9 for length 5, at slice.dx:3:14"},
		{"shift", "let n = 70\n    println(f\"{1 << n}\")", "panic: shift count out of range: 70 for a 64-bit value"},
		{"convint", "let n = 300\n    println(f\"{n as u8}\")", "panic: conversion to u8: value out of range: 300, at convint.dx:3:16"},
		{"convfloat", "let x = 3.0e10\n    println(f\"{x as i32}\")", "panic: conversion to i32: value out of range: 30000000000, at convfloat.dx:3:16"},
		{"keystr", "let m = [string, int]{ \"a\": 1 }\n    println(f\"{m[\"b\"]}\")", "panic: key not found: \"b\""},
		{"keyint", "let m = [int, string]{ 1: \"one\" }\n    println(m[7])", "panic: key not found: 7"},
		{"keyuint", "let m = [u64, string]{ 1: \"one\" }\n    println(m[18446744073709551615])", "panic: key not found: 18446744073709551615"},
		{"assert", "let x = 2\n    assert(x == 3, f\"x is {x}\")", "panic: assertion failed: x is 2"},
	} {
		src := "fn main() {\n    " + c.body + "\n}\n"
		if err := os.WriteFile(filepath.Join(dir, c.name+".dx"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		_, errs, code := cli(t, cache, dir, "", "run", c.name+".dx")
		first, _, _ := strings.Cut(errs, "\n")
		if code == 0 || first != c.want {
			t.Errorf("%s: exit %d, first line %q, want %q\n%s", c.name, code, first, c.want, errs)
		}
		// The keys on LLVM too, which calls the C map helper. deox run
		// builds fast on C only, so LLVM's is a -g build.
		if _, err := exec.LookPath("clang"); err != nil || !strings.HasPrefix(c.name, "key") {
			continue
		}
		bin := filepath.Join(dir, c.name+"-llvm")
		if out, err := deox(t, cache, nil, "build", "-g", "-backend=llvm", "-o", bin, filepath.Join(dir, c.name+".dx")); err != nil {
			t.Fatalf("%s (llvm): %v\n%s", c.name, err, out)
		}
		out, err := exec.Command(bin).CombinedOutput()
		first, _, _ = strings.Cut(string(out), "\n")
		if err == nil || first != c.want {
			t.Errorf("%s (llvm): %v, first line %q, want %q\n%s", c.name, err, first, c.want, out)
		}
	}
}
