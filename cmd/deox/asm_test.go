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

// TestAsmFuncSwitch builds testdata/asmswitch.dx as a hosted program
// under both backends and runs it: two contexts on two stacks, switched
// by a function written in assembly (docs/asm.md, #963). A call of
// such a function is a plain call, where the caller runs, and not one
// made on the thread's stack as a call into C is: the program asserts
// that the stack pointer such a function reads is beside main's
// locals. TestFreestanding runs the same switch with no runtime.
func TestAsmFuncSwitch(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skipf("a function written in assembly is compiled for amd64 and arm64, not %s", runtime.GOARCH)
	}
	if runtime.GOOS == "windows" {
		t.Skip("the program's assembly reads its arguments where the System V convention puts them")
	}
	t.Parallel()
	cache, dir := sharedCache(t), t.TempDir()
	const want = "1000 switches each way, counter 3000, main total 499500, 1 2\n"
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "switch-"+backend)
		if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-o", bin, "testdata/asmswitch.dx"); err != nil {
			t.Fatalf("build (%s backend): %v\n%s", backend, err, out)
		}
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil || string(out) != want {
			t.Errorf("%s backend: %v\n%s\nwant\n%s", backend, err, out, want)
		}
	}
}

// TestAsmFuncSym builds testdata/asmsym.dx as a hosted program under
// both backends and runs it: a function written in assembly calls a
// function of the program by its exported name (docs/asm.md, #963). It
// is called where its caller runs, so the exported function is entered
// on the task's stack with no C in between, and runs there; the second
// half does it from a callback of qsort's, where a foreign call is open
// underneath and the entry used to take the call for one from C, and
// run it over the callback's own frames: the array came out unsorted.
func TestAsmFuncSym(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skipf("a function written in assembly is compiled for amd64 and arm64, not %s", runtime.GOARCH)
	}
	if runtime.GOOS == "windows" {
		t.Skip("the program's assembly reads its arguments where the System V convention puts them")
	}
	t.Parallel()
	cache, dir := sharedCache(t), t.TempDir()
	const want = "tick 15, ticks 15\nsorted 1 2 3 4 5 6 7 8, one tick a comparison: true\n"
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "sym-"+backend)
		if out, err := deox(t, cache, nil, "build", "-backend="+backend, "-o", bin, "testdata/asmsym.dx"); err != nil {
			t.Fatalf("build (%s backend): %v\n%s", backend, err, out)
		}
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil || string(out) != want {
			t.Errorf("%s backend: %v\n%s\nwant\n%s", backend, err, out, want)
		}
	}
}

// TestAsmTrap386 builds testdata/asmtrap.dx for linux/386 (docs/asm.md,
// step 7) under both backends, and runs it as TestCrossBuildRuns runs
// what it builds for 386: ud2 must end it by a signal.
func TestAsmTrap386(t *testing.T) {
	asmTrapCross(t, target.Target{OS: "linux", Arch: "386"})
}

// TestAsmTrapArm: the same for linux/arm (step 8), whose block is
// udf #0, under qemu-arm.
func TestAsmTrapArm(t *testing.T) {
	asmTrapCross(t, target.Target{OS: "linux", Arch: "arm"})
}

// TestAsmFuncSwitch386 builds testdata/asmswitch.dx for linux/386
// (docs/asm.md, #963 step 5) under both backends and runs it as
// TestAsmTrap386 runs its program: the switch, its second context and
// the reading of the stack pointer are the program's 386 blocks, with
// their arguments on the stack.
func TestAsmFuncSwitch386(t *testing.T) {
	asmSwitchCross(t, target.Target{OS: "linux", Arch: "386"})
}

// TestAsmFuncSwitchArm: the same for linux/arm, in Thumb, under
// qemu-arm; its switch saves d8 to d15 as well.
func TestAsmFuncSwitchArm(t *testing.T) {
	asmSwitchCross(t, target.Target{OS: "linux", Arch: "arm"})
}

func asmSwitchCross(t *testing.T, tg target.Target) {
	slow(t, "cross-builds for "+tg.String()+" and runs the result")
	if target.Host().OS != "linux" {
		t.Skip("cross-running is tested from Linux")
	}
	cache, dir := sharedCache(t), t.TempDir()
	runner, runArgs := crossRunArgs(tg)
	const want = "1000 switches each way, counter 3000, main total 499500, 1 2\n"
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "switch-"+backend)
		asmCrossBuild(t, cache, tg, backend, bin, "testdata/asmswitch.dx")
		if runner == "" {
			t.Skipf("built for %s, but nothing is installed to run it", tg)
		}
		out, err := exec.Command(runner, runArgs(bin)...).CombinedOutput()
		if err != nil || string(out) != want {
			t.Errorf("%s backend: %v\n%s\nwant\n%s", backend, err, out, want)
		}
	}
}

// asmCrossBuild builds src for tg with a backend, and skips where this
// machine has no toolchain for tg.
func asmCrossBuild(t *testing.T, cache string, tg target.Target, backend, bin, src string) {
	out, err := deox(t, cache, nil, "build", "-backend="+backend, "-target", tg.String(), "-o", bin, src)
	if err != nil {
		if strings.Contains(out, "cannot build for") || strings.Contains(out, "cannot link for") {
			t.Skipf("no cross toolchain for %s on this machine:\n%s", tg, firstLines(out, 2))
		}
		t.Fatalf("build for %s (%s backend): %v\n%s", tg, backend, err, out)
	}
}

func asmTrapCross(t *testing.T, tg target.Target) {
	slow(t, "cross-builds for "+tg.String()+" and runs the result")
	if target.Host().OS != "linux" {
		t.Skip("cross-running is tested from Linux")
	}
	cache, dir := sharedCache(t), t.TempDir()
	runner, runArgs := crossRunArgs(tg)
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "trap-"+backend)
		asmCrossBuild(t, cache, tg, backend, bin, "testdata/asmtrap.dx")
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

// TestAsmArmThumb: both backends compile linux/arm's functions in
// Thumb state, so that an arm block means the same under either
// (docs/asm.md, step 8). testdata/asmthumb.dx has a cbz, which Arm
// state has not: it builds under each backend, and runs under qemu-arm.
func TestAsmArmThumb(t *testing.T) {
	tg := target.Target{OS: "linux", Arch: "arm"}
	slow(t, "cross-builds for "+tg.String()+" and runs the result")
	if target.Host().OS != "linux" {
		t.Skip("cross-running is tested from Linux")
	}
	cache, dir := sharedCache(t), t.TempDir()
	runner, runArgs := crossRunArgs(tg)
	for _, backend := range []string{"c", "llvm"} {
		bin := filepath.Join(dir, "thumb-"+backend)
		asmCrossBuild(t, cache, tg, backend, bin, "testdata/asmthumb.dx")
		if runner == "" {
			t.Skipf("built for %s, but nothing is installed to run it", tg)
		}
		got, err := exec.Command(runner, runArgs(bin)...).CombinedOutput()
		if err != nil || string(got) != "thumb 1 0\n" {
			t.Errorf("%s backend: %v\n%s", backend, err, got)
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
