package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// needAsmHost skips where the host's architecture has no inline
// assembly compiled yet (docs/asm.md).
func needAsmHost(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" && runtime.GOARCH != "riscv64" {
		t.Skipf("inline assembly is compiled for amd64, arm64 and riscv64, not %s", runtime.GOARCH)
	}
}

// TestAsmTrap: a block with options(noreturn) that traps ends the
// program by the signal of its instruction, ud2, brk or ebreak, after what came
// before it and before anything after, with either backend.
func TestAsmTrap(t *testing.T) {
	needAsmHost(t)
	if runtime.GOOS == "windows" {
		t.Skip("a trap is a signal on the systems with them")
	}
	t.Parallel()
	cache, dir := sharedCache(t), t.TempDir()
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "trap-"+backend)
		if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-o", bin, "testdata/asmtrap.dx"); err != nil {
			t.Fatalf("build (%s backend): %v\n%s", backend, err, out)
		}
		out, err := exec.Command(bin).Output()
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("%s backend: the trap did not end the program: %v\n%s", backend, err, out)
		}
		if ws, ok := ee.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() {
			t.Errorf("%s backend: the program ended by %v, not by a signal", backend, err)
		}
		if string(out) != "before the trap\n" {
			t.Errorf("%s backend: stdout: %q", backend, out)
		}
	}
}

// TestAsmTrap386 builds testdata/asmtrap.dx for linux/386 (docs/asm.md,
// step 7) under both backends, and runs it as TestCrossBuildRuns runs
// what it builds for 386: ud2 must end it by a signal.
func TestAsmTrap386(t *testing.T) {
	slow(t, "cross-builds for linux/386 and runs the result")
	if target.Host().OS != "linux" {
		t.Skip("cross-running is tested from Linux")
	}
	tg := target.Target{OS: "linux", Arch: "386"}
	cache, dir := sharedCache(t), t.TempDir()
	runner, runArgs := crossRunArgs(tg)
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "trap-"+backend)
		out, err := deox(t, cache, nil, "build", "-backend="+backend, "-target", tg.String(), "-o", bin, "testdata/asmtrap.dx")
		if err != nil {
			if strings.Contains(out, "cannot build for") || strings.Contains(out, "cannot link for") {
				t.Skipf("no cross toolchain for %s on this machine:\n%s", tg, firstLines(out, 2))
			}
			t.Fatalf("build for %s (%s backend): %v\n%s", tg, backend, err, out)
		}
		if runner == "" {
			t.Skipf("built for %s, but nothing is installed to run it", tg)
		}
		got, err := exec.Command(runner, runArgs(bin)...).Output()
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("%s backend: the trap did not end the program: %v\n%s", backend, err, got)
		}
		if ws, ok := ee.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() {
			t.Errorf("%s backend: the program ended by %v, not by a signal", backend, err)
		}
		if string(got) != "before the trap\n" {
			t.Errorf("%s backend: stdout: %q", backend, got)
		}
	}
}

// TestAsmFast: a fast build compiles a unit with asm with cc, which
// reads Intel syntax and arm64's inline assembly, where tcc reads
// neither: it says nothing about tcc, and runs as a release build does.
func TestAsmFast(t *testing.T) {
	needAsmHost(t)
	t.Parallel()
	cache, dir := sharedCache(t), t.TempDir()
	src := "../../internal/cgen/testdata/inlineasm.dx"
	bin := filepath.Join(dir, "asm")
	if out, err := deox(t, cache, nil, "build", "-o", bin, src); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	want, err := exec.Command(bin).Output()
	if err != nil || !strings.HasSuffix(string(want), "labels 105 100 103\n") {
		t.Fatalf("release build: %v\n%s", err, want)
	}
	stdout, stderr, code := cli(t, cache, ".", "", "run", "-fast", src)
	if code != 0 || stdout != string(want) {
		t.Errorf("run -fast: exit %d\n%s%s\nwant:\n%s", code, stdout, stderr, want)
	}
	if strings.Contains(stderr, "tcc") {
		t.Errorf("run -fast tried tcc on the asm:\n%s", stderr)
	}
}
