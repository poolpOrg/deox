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

// TestWasmExamples runs the examples that only read and write files
// under wasmtime and natively: the selftests of diff, md, csv and gz
// print the same, line for line, and tar's archive made under WASI
// lists and extracts to the tree it was made of. (tar's own selftest
// sets permissions and an absolute symbolic link, which WASI has
// neither of.)
func TestWasmExamples(t *testing.T) {
	wasmReady(t)
	if testing.Short() {
		t.Skip("builds five examples twice")
	}
	cache, dir := t.TempDir(), t.TempDir()
	tmp := filepath.Join(dir, "tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	build := func(name string) string {
		t.Helper()
		src, _ := filepath.Abs(filepath.Join("..", "..", "examples", name+".dx"))
		mod := filepath.Join(dir, name+".wasm")
		if out, errs, code := cli(t, cache, dir, "", "build", "-target", "wasi/wasm32", "-o", mod, src); code != 0 {
			t.Fatalf("deox build -target wasi/wasm32 %s: exit %d\n%s%s", name, code, out, errs)
		}
		return mod
	}
	for _, name := range []string{"diff", "md", "csv", "gz"} {
		t.Run(name, func(t *testing.T) {
			src, _ := filepath.Abs(filepath.Join("..", "..", "examples", name+".dx"))
			want, errs, code := cli(t, cache, dir, "", "run", src, "selftest")
			if code != 0 {
				t.Fatalf("deox run %s selftest: exit %d\n%s", name, code, errs)
			}
			mod := build(name)
			cmd := exec.Command("wasmtime", "run", "--dir="+tmp+"::/tmp", mod, "selftest")
			cmd.Dir = dir
			got, err := cmd.CombinedOutput()
			if err != nil || string(got) != want {
				t.Errorf("%s selftest under wasmtime: %v\n%s\nwant:\n%s", name, err, got, want)
			}
		})
	}
	t.Run("tar", func(t *testing.T) {
		mod := build("tar")
		tree := filepath.Join(dir, "work")
		for name, text := range map[string]string{"src/a.txt": "hello\n", "src/sub/b.txt": strings.Repeat("deox ", 400), "src/sub/c.txt": ""} {
			p := filepath.Join(tree, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		run := func(args ...string) string {
			t.Helper()
			cmd := exec.Command("wasmtime", append([]string{"run", "--dir=.::.", mod}, args...)...)
			cmd.Dir = tree
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("tar %v under wasmtime: %v\n%s", args, err, out)
			}
			return string(out)
		}
		run("c", "out.tar", "src")
		list := run("t", "out.tar")
		for _, name := range []string{"src/a.txt", "src/sub/b.txt", "src/sub/c.txt"} {
			if !strings.Contains(list, name) {
				t.Errorf("the listing has no %s:\n%s", name, list)
			}
		}
		if err := os.Mkdir(filepath.Join(tree, "x"), 0o755); err != nil {
			t.Fatal(err)
		}
		run("x", "out.tar", "x")
		for _, name := range []string{"a.txt", "sub/b.txt", "sub/c.txt"} {
			a, _ := os.ReadFile(filepath.Join(tree, "src", name))
			b, err := os.ReadFile(filepath.Join(tree, "x", "src", name))
			if err != nil || string(a) != string(b) {
				t.Errorf("%s extracted as %q, %v, want %q", name, b, err, a)
			}
		}
	})
}

// TestWasmSystem checks what a program asks of WASI besides files: the
// arguments, the environment, the clock and sleeping, randomness, the
// exit status, and an error of a file that is not there.
func TestWasmSystem(t *testing.T) {
	wasmReady(t)
	cache, dir := t.TempDir(), t.TempDir()
	src := filepath.Join(dir, "sys.dx")
	text := `import "os"
import "rand"
import "time"

fn main() {
    let start = time.now()
    time.sleep(time.milliseconds(20))
    let slept = time.since(start) >= time.milliseconds(20)
    let a = rand.bytes(16)
    let b = rand.bytes(16)
    print(f"args={os.args().len()} first={os.args()[1]} env={os.env("DEOX_WASI_TEST") or "none"}")
    print(f"slept={slept} year_ok={time.now_utc().year >= 2024} random={a.len() == 16 && a != b}")
    match os.read_file("/nowhere/at/all") {
        Ok(_)  => print("read a file that is not there")
        Err(e) => print(f"missing: {e.message()}")
    }
    os.exit(7)
}
`
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	mod := filepath.Join(dir, "sys.wasm")
	if out, errs, code := cli(t, cache, dir, "", "build", "-target", "wasi/wasm32", "-o", mod, src); code != 0 {
		t.Fatalf("deox build: exit %d\n%s%s", code, out, errs)
	}
	cmd := exec.Command("wasmtime", "run", "--env", "DEOX_WASI_TEST=yes", mod, "hello")
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 7 {
		t.Errorf("exit: %v, want 7", err)
	}
	want := "args=2 first=hello env=yes\nslept=true year_ok=true random=true\nmissing: "
	if !strings.HasPrefix(string(out), want) {
		t.Errorf("printed:\n%s\nwant it to begin:\n%s", out, want)
	}
}
