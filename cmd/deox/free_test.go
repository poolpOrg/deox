package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deoxlang/internal/wasmbuild"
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

// wasmReady skips a test that needs wasmtime, wasi-libc and a clang
// that builds for wasm32.
func wasmReady(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("wasmtime"); err != nil {
		t.Skip("no wasmtime")
	}
	if wasmbuild.Sysroot() == "" {
		t.Skip("no wasi-libc")
	}
	probe := exec.Command("clang", "--target=wasm32-wasip1", "-c", "-o", os.DevNull, "-x", "c", "-")
	probe.Stdin = strings.NewReader("int x;\n")
	if probe.Run() != nil {
		t.Skip("no clang for wasm32")
	}
}

// TestWasm builds the freestanding program for wasi/wasm32 and runs it
// under wasmtime: it prints what it prints everywhere, and its panic
// says the same and ends in a trap, as a hosted panic ends in an abort.
func TestWasm(t *testing.T) {
	wasmReady(t)
	cache, dir := t.TempDir(), t.TempDir()
	prog, _ := filepath.Abs("testdata/freestanding/prog.dx")
	mod := filepath.Join(dir, "prog.wasm")
	if out, errs, code := cli(t, cache, dir, "", "build", "-target", "wasi/wasm32", "-o", mod, prog); code != 0 {
		t.Fatalf("deox build -target wasi/wasm32: exit %d\n%s%s", code, out, errs)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("wasmtime", "run", mod)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() == 0 {
		t.Errorf("the panic did not end the program: %v", err)
	}
	want := strings.TrimSuffix(freeWant, "host: panic: integer overflow in +\n")
	if stdout.String() != want {
		t.Errorf("the program printed:\n%s\nwant:\n%s", stdout.String(), want)
	}
	if !strings.HasPrefix(stderr.String(), "panic: integer overflow in +\n") {
		t.Errorf("the panic said:\n%s", stderr.String())
	}
}

// TestWasmTests runs a package's tests under wasmtime: one that passes,
// one that fails, each reported as the hosted tests are.
func TestWasmTests(t *testing.T) {
	wasmReady(t)
	cache, dir := t.TempDir(), t.TempDir()
	pkg := filepath.Join(dir, "p")
	if err := os.Mkdir(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"p.dx":      "pub fn twice(n: int) -> int { return 2 * n }\n",
		"p_test.dx": "@test fn doubles() {\n    assert(twice(21) == 42, \"twice\")\n}\n\n@test fn fails() {\n    assert(twice(1) == 3, \"twice one is not three\")\n}\n",
	} {
		if err := os.WriteFile(filepath.Join(pkg, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, errs, code := cli(t, cache, dir, "", "test", "-target", "wasi/wasm32", "p")
	if code != 1 || !strings.Contains(out, "ok   doubles") || !strings.Contains(out, "FAIL fails") ||
		!strings.Contains(out, "twice one is not three") || !strings.Contains(out, "FAIL: 1 passed, 1 failed") {
		t.Errorf("deox test -target wasi/wasm32: exit %d\n%s%s", code, out, errs)
	}
}
