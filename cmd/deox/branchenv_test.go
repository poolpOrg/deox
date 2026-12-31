package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestBranchEnv runs testdata/branchenv's cells under AddressSanitizer
// on both backends (#2329): a capturing closure that is an if's, a
// match's or a block's value, used where it does not escape, has its
// environment on the stack, which must live as long as the expression
// the branch is part of. On the C backend the environment was declared
// in the branch's own C block, so a closure passed on as an argument,
// in a struct literal's field or to a method was called after its
// environment's scope had ended: a stack-use-after-scope, in every
// branch form but the block, since the tree's first commit. A list
// literal's element, a call of the value itself and a let escape, and
// take a heap environment. The LLVM backend allocates at the
// function's entry, and was clean.
func TestBranchEnv(t *testing.T) {
	if testing.Short() {
		t.Skip("builds programs")
	}
	if runtime.GOOS != "linux" {
		t.Skip("AddressSanitizer's use-after-scope is checked on Linux")
	}
	positions := []string{"arg", "struct", "list", "method", "direct", "let"}
	forms := []string{"if_cl_fn", "if_fn_cl", "if_cl_cl", "match", "block", "nested_if"}
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs(filepath.Join("testdata", "branchenv", "branchenv.dx"))
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "prog")
			build := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
			build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address -g")
			if out, err := build.CombinedOutput(); err != nil {
				if strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize") {
					t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
				}
				t.Fatalf("build: %v\n%s", err, out)
			}
			for _, p := range positions {
				for _, f := range forms {
					cell := p + "__" + f
					// The closure adds the string's length, 5, to 10;
					// the struct's n is 1 more, and the block's t 2.
					want := 15
					if p == "struct" {
						want++
					}
					if f == "block" {
						want += 2
					}
					cmd := exec.Command(bin, cell)
					cmd.Env = append(os.Environ(), "ASAN_OPTIONS=detect_leaks=0:detect_stack_use_after_return=0")
					out, err := cmd.CombinedOutput()
					if err != nil || string(out) != fmt.Sprintf("%s %d\n", cell, want) {
						t.Errorf("%s: %v, want %q:\n%s", cell, err, fmt.Sprintf("%s %d", cell, want), lastLines(string(out), 12))
					}
				}
			}
		})
	}
}
