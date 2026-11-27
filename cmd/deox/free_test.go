package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// freeWant is what testdata/freestanding/prog.dx prints and what its
// host is told: the panic's message after the destructor has run.
const freeWant = `a=3 b=2 n=3
len=10 last=81
name=deox tags=2 n_is_42_5=true
["a","b"]
{"n":42.5,"name":"deox","tags":["a","b"]}
42.5 14.1667 1e-07 6.022141e+23 1.4142135623730951
true true true
cleanup: the guard
host: panic: integer overflow in +
`

// TestFreestanding builds a program for none/ARCH and links the object
// with a host that has no C library either (testdata/freestanding/
// host.c: system calls by hand, a bump allocator, the five hooks) into
// a static executable, which it runs: on this machine for its own
// architecture, under qemu for the other when clang, lld and qemu are
// there. The object must leave undefined only the hooks, the program
// must print what a hosted build prints, and its panic must reach the
// host's dx_host_panic with the message, after the cleanup.
func TestFreestanding(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the host is written for Linux's system calls")
	}
	cache, dir := t.TempDir(), t.TempDir()
	prog, _ := filepath.Abs("testdata/freestanding/prog.dx")
	hostC, _ := filepath.Abs("testdata/freestanding/host.c")
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			native := arch == runtime.GOARCH
			var cc, ld, run []string
			if native {
				cc = []string{"cc"}
			} else {
				for _, tool := range []string{"clang", "ld.lld", "qemu-aarch64"} {
					if _, err := exec.LookPath(tool); err != nil {
						t.Skipf("no %s to build and run for %s", tool, arch)
					}
				}
				if arch != "arm64" {
					t.Skip("qemu-aarch64 runs arm64 only")
				}
				probe := exec.Command("clang", "--target=aarch64-unknown-none", "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-")
				probe.Stdin = strings.NewReader("int x;\n")
				if probe.Run() != nil {
					t.Skip("this clang has no backend for arm64")
				}
				cc = []string{"clang", "--target=aarch64-linux-gnu"}
				ld = []string{"ld.lld", "-static"}
				run = []string{"qemu-aarch64"}
			}
			obj := filepath.Join(dir, arch+".o")
			if out, errs, code := cli(t, cache, dir, "", "build", "-target", "none/"+arch, "-o", obj, prog); code != 0 {
				t.Fatalf("deox build -target none/%s: exit %d\n%s%s", arch, code, out, errs)
			}
			nm := "nm"
			if p, err := exec.LookPath("llvm-nm"); err == nil {
				nm = p
			}
			undef, err := exec.Command(nm, "-u", obj).Output()
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, line := range strings.Split(strings.TrimSpace(string(undef)), "\n") {
				if f := strings.Fields(line); len(f) > 0 {
					names = append(names, f[len(f)-1])
				}
			}
			if got := strings.Join(names, " "); got != "dx_host_alloc dx_host_free dx_host_panic dx_host_realloc dx_host_write" {
				t.Errorf("the object leaves undefined %s, and should leave only the hooks", got)
			}
			hostObj := filepath.Join(dir, arch+"-host.o")
			args := append(append([]string{}, cc[1:]...), "-std=gnu11", "-O1", "-ffreestanding", "-nostdlib", "-fno-stack-protector", "-c", hostC, "-o", hostObj)
			if out, err := exec.Command(cc[0], args...).CombinedOutput(); err != nil {
				t.Fatalf("compiling the host: %v\n%s", err, out)
			}
			bin := filepath.Join(dir, arch+".elf")
			var link *exec.Cmd
			if native {
				link = exec.Command("cc", "-nostdlib", "-static", "-no-pie", "-o", bin, hostObj, obj, "-lgcc")
			} else {
				link = exec.Command(ld[0], append(ld[1:], "-o", bin, hostObj, obj)...)
			}
			if out, err := link.CombinedOutput(); err != nil {
				t.Fatalf("linking: %v\n%s", err, out)
			}
			var out bytes.Buffer
			cmd := exec.Command(bin)
			if run != nil {
				cmd = exec.Command(run[0], bin)
			}
			cmd.Stdout, cmd.Stderr = &out, &out
			err = cmd.Run()
			if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 3 {
				t.Errorf("the program ended with %v, want the host's exit 3 for a panic", err)
			}
			if out.String() != freeWant {
				t.Errorf("the program printed:\n%s\nwant:\n%s", out.String(), freeWant)
			}
		})
	}
}
