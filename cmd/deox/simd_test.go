package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestSimdWasm builds ok/simd.dx for wasi/wasm32, whose Simd is
// WebAssembly's 128-bit vectors (-msimd128, docs/simd.md), and runs it
// under wasmtime: it prints what the build for this machine prints. So
// does ok/simdhalf.dx, whose lanes of f16 and bf16 convert in integer
// code there (docs/f16.md, step 3).
func TestSimdWasm(t *testing.T) {
	wasmReady(t)
	cache, dir := t.TempDir(), t.TempDir()
	for _, name := range []string{"simd", "simdhalf"} {
		src, _ := filepath.Abs("../../internal/checker/testdata/ok/" + name + ".dx")
		native, mod := filepath.Join(dir, name), filepath.Join(dir, name+".wasm")
		if out, errs, code := cli(t, cache, dir, "", "build", "-o", native, src); code != 0 {
			t.Fatalf("deox build %s: exit %d\n%s%s", name, code, out, errs)
		}
		want, err := exec.Command(native).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, want)
		}
		for _, backend := range wasmBackends {
			if out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", mod, src); code != 0 {
				t.Fatalf("deox build -backend=%s -target wasi/wasm32 %s: exit %d\n%s%s", backend, name, code, out, errs)
			}
			got, err := exec.Command("wasmtime", "run", mod).CombinedOutput()
			if err != nil || string(got) != string(want) {
				t.Errorf("%s under wasmtime, -backend=%s (%v):\n%s\nwant:\n%s", name, backend, err, got, want)
			}
		}
	}
}

// TestCPULevel checks -cpu: a level the driver does not know, and a
// level for a target that is not amd64, are refused; a program built
// for x86-64-v3 runs under qemu on a CPU that has AVX2, and on one that
// has only x86-64-v2's, under either backend, panics before main
// with what the CPU lacks instead of dying of an illegal instruction.
func TestCPULevel(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	hello, _ := filepath.Abs("../../examples/hello/hello.dx")
	if _, errs, code := cli(t, cache, dir, "", "build", "-cpu=x86-64-v9", "-o", filepath.Join(dir, "x"), hello); code != 2 || !strings.Contains(errs, "x86-64-v2, x86-64-v3 or x86-64-v4") {
		t.Errorf("-cpu=x86-64-v9: exit %d\n%s", code, errs)
	}
	if _, errs, code := cli(t, cache, dir, "", "build", "-cpu=x86-64-v3", "-target", "linux/arm64", "-o", filepath.Join(dir, "x"), hello); code != 2 || !strings.Contains(errs, "names an x86-64 level, and the target is linux/arm64") {
		t.Errorf("-cpu=x86-64-v3 -target linux/arm64: exit %d\n%s", code, errs)
	}
	tgt, run := amd64Levels(t)
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if _, err := exec.LookPath("clang"); backend == "llvm" && err != nil {
				t.Skip("no clang")
			}
			bin := filepath.Join(dir, "hello-v3-"+backend)
			if out, errs, code := cli(t, cache, dir, "", append(append([]string{"build", "-backend=" + backend, "-cpu=x86-64-v3"}, tgt...), "-o", bin, hello)...); code != 0 {
				skipNoCross(t, errs)
				t.Fatalf("deox build -cpu=x86-64-v3: exit %d\n%s%s", code, out, errs)
			}
			out, err := run("max", bin).CombinedOutput()
			if err != nil || !strings.Contains(string(out), "hello") {
				t.Errorf("on a CPU with AVX2 (%v):\n%s", err, out)
			}
			out, err = run("Nehalem", bin).CombinedOutput()
			if err == nil || !strings.Contains(string(out), "panic: this program is built for x86-64-v3 (deox build -cpu), and this CPU has no avx") {
				t.Errorf("on an x86-64-v2 CPU (%v):\n%s", err, out)
			}
		})
	}
}

// amd64Levels is how this host builds a program for linux/amd64 and
// runs it as a CPU of a given level under qemu-x86_64: the deox build
// arguments that choose the target, none on linux/amd64 itself and
// -target linux/amd64 on another Linux host, which its cross toolchain
// builds and qemu runs with the cross C library (crossRunArgs), and the
// command that runs a binary as a given CPU. It skips, saying so, where
// there is no qemu-x86_64: the x86-64 levels are then untested here.
func amd64Levels(t *testing.T) ([]string, func(cpu, bin string) *exec.Cmd) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the x86-64 levels are run under qemu-x86_64 from Linux: untested on this host")
	}
	tg := target.Target{OS: "linux", Arch: "amd64"}
	if runtime.GOARCH == "amd64" {
		emu := crossRunner(tg)
		if emu == "" {
			t.Skip("no qemu-x86_64 to run the x86-64 levels under: untested on this host")
		}
		return nil, func(cpu, bin string) *exec.Cmd { return exec.Command(emu, "-cpu", cpu, bin) }
	}
	emu, runArgs := crossRunArgs(tg)
	if emu == "" {
		t.Skip("no qemu-x86_64 to run linux/amd64's x86-64 levels under: untested on this host")
	}
	return []string{"-target", "linux/amd64"}, func(cpu, bin string) *exec.Cmd {
		return exec.Command(emu, append([]string{"-cpu", cpu}, runArgs(bin)...)...)
	}
}

// skipNoCross skips a test whose build for another architecture failed
// for want of its cross toolchain, as crossBuildRuns does; any other
// failure is the caller's to report.
func skipNoCross(t *testing.T, errs string) {
	t.Helper()
	if strings.Contains(errs, "cannot build for") || strings.Contains(errs, "cannot link for") {
		t.Skipf("no cross toolchain for linux/amd64 on this host: untested here\n%s", errs)
	}
}

// TestClones runs internal/cgen/testdata/clones.dx, whose mix is
// compiled for the baseline, x86-64-v3 and x86-64-v4 (docs/simd.md,
// step 9), under qemu as CPUs of each level, under both backends: the
// copy the constructor picks gives the same result on each.
func TestClones(t *testing.T) {
	tgt, run := amd64Levels(t)
	cache, dir := t.TempDir(), t.TempDir()
	src, _ := filepath.Abs("../../internal/cgen/testdata/clones.dx")
	const want = "1.64393 1117573250168466243 true 45\n"
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if _, err := exec.LookPath("clang"); backend == "llvm" && err != nil {
				t.Skip("no clang")
			}
			bin := filepath.Join(dir, "clones-"+backend)
			if out, errs, code := cli(t, cache, dir, "", append(append([]string{"build", "-backend=" + backend}, tgt...), "-o", bin, src)...); code != 0 {
				skipNoCross(t, errs)
				t.Fatalf("deox build: exit %d\n%s%s", code, out, errs)
			}
			// x86-64-v1, v2, v3 and whatever qemu has at most.
			// The output is stdout's alone: qemu's TCG warns on stderr
			// of the features of a model it lacks, Haswell's TSX.
			for _, cpu := range []string{"qemu64", "Nehalem", "Haswell", "max"} {
				var stderr strings.Builder
				cmd := run(cpu, bin)
				cmd.Stderr = &stderr
				out, err := cmd.Output()
				if err != nil || string(out) != want {
					t.Errorf("under -cpu %s (%v):\n%s%s\nwant:\n%s", cpu, err, out, stderr.String(), want)
				}
			}
		})
	}
}
