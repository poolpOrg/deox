package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestFreestandingQemuUser runs on the other architectures, under
// qemu's Linux emulation, what TestFreestanding holds on this machine
// alone (#2374): a host that goes on after a panic, with cleanups and
// without (panicscan.dx's scrub, collectagain.dx, holdpanic.dx,
// nocleanup.dx), on arm64 and riscv64, whose host goes on by its own
// setjmp (host.c, HOST_GOES_ON); runtime.stack_context's refusals and
// the state it makes, on arm64, riscv64, the Cortex-M4 and rv32imac; and
// a build under -mgeneral-regs-only on arm64. The host and the link are
// TestFreestanding's. Each case is built by both backends.
func TestFreestandingQemuUser(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the host is written for Linux's system calls")
	}
	cache, dir := t.TempDir(), t.TempDir()
	src := func(name string) string {
		p, _ := filepath.Abs("testdata/freestanding/" + name + ".dx")
		return p
	}
	noCleanWant := strings.Replace(freeWant, "cleanup: the guard\n", "", 1)
	cases := []struct {
		name, arch, cflags, cpu string
		// goesOn: the programs of a host that goes on after a panic;
		// contexts: stack_context's.
		goesOn, contexts bool
	}{
		{"arm64", "arm64", "", "", true, true},
		{"riscv64", "riscv64", "", "", true, true},
		{"arm", "arm", "", "cortex-m4", false, true},
		{"riscv32", "riscv32", "", "", false, true},
		{"no-cleanup-arm64", "arm64", "-DDX_PANIC_NO_CLEANUP", "", true, false},
		{"no-cleanup-riscv64", "riscv64", "-DDX_PANIC_NO_CLEANUP", "", true, false},
		{"general-regs-arm64", "arm64", "-mgeneral-regs-only", "", false, false},
	}
	hooks := "dx_host_alloc dx_host_free dx_host_panic dx_host_realloc dx_host_write"
	for _, c := range cases {
		for _, backend := range []string{"c", "llvm"} {
			t.Run(c.name+"/"+backend, func(t *testing.T) {
				if c.cflags != "" {
					t.Setenv("DEOX_CFLAGS", c.cflags)
				}
				build := qemuUserBuilder(t, cache, dir, c.name, c.arch, c.cpu, backend)
				skipsCleanup := c.cflags == "-DDX_PANIC_NO_CLEANUP"
				if c.cflags == "-mgeneral-regs-only" {
					// A kernel that saves no vector registers: lanes.dx's
					// integer vectors build and print what they print
					// anywhere, and the runtime leaves out its floats' text
					// and math (DX_GENERAL_REGS_ONLY), so the object leaves
					// only the hooks undefined.
					if out, err := build(src("lanes"), c.name, hooks); err != nil || out != lanesWant {
						t.Errorf("lanes.dx ended with %v and printed:\n%s\nwant:\n%s", err, out, lanesWant)
					}
					return
				}
				if skipsCleanup {
					// prog.dx's panic reaches the host with no cleanup run.
					out, err := build(src("prog"), c.name, hooks)
					if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 3 || out != noCleanWant {
						t.Errorf("prog.dx ended with %v and printed:\n%s\nwant the host's exit 3 and:\n%s", err, out, noCleanWant)
					}
				}
				if c.goesOn {
					out, err := build(src("panicscan"), c.name+"-panicscan", hooks)
					checkPanicScan(t, c.arch, out, err)
					out, err = build(src("collectagain"), c.name+"-collectagain", hooks)
					checkCollectAgain(t, c.arch, out, err, skipsCleanup)
					if skipsCleanup {
						out, err = build(src("nocleanup"), c.name+"-nocleanup", hooks)
						checkNoCleanup(t, c.arch, out, err)
					} else {
						out, err = build(src("holdpanic"), c.name+"-holdpanic", hooks)
						checkHoldPanic(t, c.arch, out, err)
					}
				}
				if c.contexts {
					checkStackContext(t, dir, c.name, hooks, build)
				}
			})
		}
	}
}

// qemuUserBuilder is TestFreestanding's build for another architecture:
// the host compiled by clang for ARCH, and a build func that builds src
// for none/ARCH, checks that its object leaves only undefined (less
// what libgcc resolves on a 32-bit core), links it with the host by
// ld.lld and runs it under qemu-ARCH with cpu, or as it is on this
// machine's architecture. It skips where a tool is
// missing, as TestFreestanding does.
func qemuUserBuilder(t *testing.T, cache, dir, name, arch, cpu, backend string) func(src, name, undefined string) (string, error) {
	t.Helper()
	for _, tool := range []string{"clang", "ld.lld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s to build and run for %s", tool, arch)
		}
	}
	free := target.Target{OS: "none", Arch: arch}
	// On the machine's own architecture (an arm64 runner) the program
	// runs as it is, built and linked the same way.
	emu := ""
	if arch != runtime.GOARCH {
		emu = qemuUser(map[string]string{"arm64": "aarch64", "riscv64": "riscv64", "arm": "arm", "riscv32": "riscv32"}[arch])
		if emu == "" {
			t.Skipf("no qemu user emulator to build and run for %s", arch)
		}
	}
	probe := exec.Command("clang", append([]string{"--target=" + free.Triple(), "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-"}, target.FreeArchFlags(free)...)...)
	probe.Stdin = strings.NewReader("int x;\n")
	if probe.Run() != nil {
		t.Skipf("this clang has no backend for %s", arch)
	}
	var cc []string
	libgcc := ""
	if free.PointerBits() == 32 {
		gcc := map[string]string{"arm": "arm-none-eabi-gcc", "riscv32": "riscv64-unknown-elf-gcc"}[arch]
		lib, err := exec.Command(gcc, append(target.FreeArchFlags(free), "-print-libgcc-file-name")...).Output()
		if err != nil || !filepath.IsAbs(strings.TrimSpace(string(lib))) {
			t.Skipf("no %s for the libgcc of %s", gcc, arch)
		}
		libgcc = strings.TrimSpace(string(lib))
		cc = append([]string{"--target=" + free.Triple()}, target.FreeArchFlags(free)...)
	} else {
		cc = append([]string{"--target=" + target.Target{OS: "linux", Arch: arch}.Triple()}, target.FreeArchFlags(free)...)
	}
	hostC, _ := filepath.Abs("testdata/freestanding/host.c")
	hostObj := filepath.Join(dir, "qemu-"+name+"-"+backend+"-host.o")
	args := append(cc, "-std=gnu11", "-O1", "-ffreestanding", "-nostdlib", "-fno-stack-protector", "-c", hostC, "-o", hostObj)
	if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
		t.Fatalf("compiling the host: %v\n%s", err, out)
	}
	nm := "nm"
	if p := llvmTool("llvm-nm"); p != "" {
		nm = p
	}
	return func(src, name, undefined string) (string, error) {
		obj := filepath.Join(dir, "qemu-"+backend+"-"+name+".o")
		if bout, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "none/"+arch, "-o", obj, src); code != 0 {
			t.Fatalf("deox build -target none/%s %s: exit %d\n%s%s", arch, filepath.Base(src), code, bout, errs)
		}
		undef, err := exec.Command(nm, "-u", obj).Output()
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, line := range strings.Split(strings.TrimSpace(string(undef)), "\n") {
			if f := strings.Fields(line); len(f) > 0 && (libgcc == "" || !strings.HasPrefix(f[len(f)-1], "__")) {
				names = append(names, f[len(f)-1])
			}
		}
		if got := strings.Join(names, " "); got != undefined {
			t.Errorf("the object of %s leaves undefined %s, and should leave only %s", filepath.Base(src), got, undefined)
		}
		bin := filepath.Join(dir, "qemu-"+backend+"-"+name+".elf")
		link := []string{"-static", "-o", bin, hostObj, obj}
		if libgcc != "" {
			link = append(link, libgcc)
		}
		if out, err := exec.Command("ld.lld", link...).CombinedOutput(); err != nil {
			t.Fatalf("linking: %v\n%s", err, out)
		}
		cmd := exec.Command(bin)
		if emu != "" {
			run := []string{}
			if cpu != "" {
				run = append(run, "-cpu", cpu)
			}
			cmd = exec.Command(emu, append(run, bin)...)
		}
		var out bytes.Buffer
		// qemu writes a core file where it runs when the program dies
		// of a signal: not in the package.
		cmd.Dir = dir
		cmd.Stdout, cmd.Stderr = &out, &out
		err = cmd.Run()
		return out.String(), err
	}
}

// cannotGoOn reports a host that did not go on after a panic: on the
// architectures these checks run on, it goes on (host.c, HOST_GOES_ON).
func cannotGoOn(t *testing.T, prog, arch, out string) bool {
	t.Helper()
	if strings.Contains(out, "host: this compiler cannot go on after a panic") {
		t.Errorf("%s: the host for %s did not go on after the panic (host.c's HOST_GOES_ON):\n%s", prog, arch, out)
		return true
	}
	return false
}

// checkPanicScan checks panicscan.dx on a host that goes on after a
// panic under a holder (#1792), as TestFreestanding does on this
// machine. dx_panic_scrub called with another stack's limit writes
// nothing: the key's 32 words are all still there. Called on the
// panicked stack, none of the key, nor of the vault whose drop ran as a
// pad, is left below the host, and the control it plants, at least as
// deep as the key lay, is seen. A second panic, recorded within 1 KiB
// above the limit, is scrubbed from the floor up, its guard below the
// limit kept.
func checkPanicScan(t *testing.T, arch, out string, err error) {
	t.Helper()
	if cannotGoOn(t, "panicscan.dx", arch, out) {
		return
	}
	before := regexp.MustCompile(`host: residue after it (\d+), the deepest (\d+) bytes down; vault (\d+)\n`).FindStringSubmatch(out)
	after := regexp.MustCompile(`host: residue (\d+), vault (\d+)\n`).FindStringSubmatch(out)
	control := regexp.MustCompile(`host: control (\d+), the deepest (\d+) bytes down\n`).FindStringSubmatch(out)
	near := regexp.MustCompile(`host: guard below the limit (\d+) of 128, above the floor (\d+) of 64\n`).FindStringSubmatch(out)
	switch {
	case err != nil || !strings.Contains(out, "host: panic: boom, with a key held above\n") || before == nil || after == nil || control == nil:
		t.Errorf("panicscan.dx ended with %v and printed:\n%s", err, out)
	case !strings.Contains(out, "host: another stack refused\n") || keyWords(before[1]) < 32 || !strings.Contains(out, "host: the key's words after it, each once: 32 of 32\n"):
		// Each of the key's 32 words still there, counted once each: on
		// riscv64 the call that is passed k[7] by itself leaves a copy
		// of it deeper down, a 33rd word, which the scrub zeroes with
		// the rest; a refused call that zeroed one word would read 31
		// of 32 there, whatever the copies.
		t.Errorf("panicscan.dx: dx_panic_scrub from another stack was not refused, or wrote:\n%s", out)
	case !strings.Contains(out, "host: scrubbed\n") || after[1] != "0" || after[2] != "0":
		t.Errorf("panicscan.dx: words of the key or the vault are left below a host that went on and called dx_panic_scrub:\n%s", out)
	case control[1] != "32":
		t.Errorf("panicscan.dx: the control's words are not all seen, so the count does not read there:\n%s", out)
	case !strings.Contains(out, "host: panic: near the limit\n") || !strings.Contains(out, "host: near the limit scrubbed\n") || near == nil || near[1] != "128" || near[2] != "0":
		t.Errorf("panicscan.dx: dx_panic_scrub after a panic near the stack's limit wrote below the limit, or not from the floor up:\n%s", out)
	default:
		keyDeep, _ := strconv.Atoi(before[2])
		ctlDeep, _ := strconv.Atoi(control[2])
		if ctlDeep < keyDeep {
			t.Errorf("panicscan.dx: the control lies %d bytes down, above the key's deepest word at %d:\n%s", ctlDeep, keyDeep, out)
		}
	}
}

// keyWords is a count panicscan.dx's host printed.
func keyWords(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// checkCollectAgain checks collectagain.dx (#2112, #2121): a member's
// drop that panics in a collection, on a host that goes on; the
// collections after_panic's cycles start drop 975 of the 1000. With
// cleanups the panic drops the 64 other cycles it found; without, the
// frames are left as they are, the members with them.
func checkCollectAgain(t *testing.T, arch, out string, err error, skipsCleanup bool) {
	t.Helper()
	if cannotGoOn(t, "collectagain.dx", arch, out) {
		return
	}
	m := regexp.MustCompile(`after the panic: (\d+) dropped\n`).FindStringSubmatch(out)
	by := "by the panic: 65 dropped\n"
	if skipsCleanup {
		by = "by the panic: 1 dropped\n"
	}
	if err != nil || !strings.Contains(out, "host: panic: the drop of cycle ") || m == nil || m[1] != "975" || !strings.Contains(out, by) || strings.Contains(out, "not reached") {
		t.Errorf("collectagain.dx ended with %v and printed:\n%s\nwant the panic, then cycles dropped after it", err, out)
	}
}

// checkHoldPanic checks holdpanic.dx (SPEC §11.14, #2118): a hold a
// panic left is not given back, so the collector keeps h and p.
func checkHoldPanic(t *testing.T, arch, out string, err error) {
	t.Helper()
	if cannotGoOn(t, "holdpanic.dx", arch, out) {
		return
	}
	if err != nil || !strings.Contains(out, "host: panic: boom") || !strings.Contains(out, "after the panic: h and p, 0 dropped\n") || strings.Contains(out, "not reached") {
		t.Errorf("holdpanic.dx ended with %v and printed:\n%s\nwant the panic, then h and p kept by the hold it left", err, out)
	}
}

// checkNoCleanup checks nocleanup.dx (#1677, #1699): a panic in a drop
// run from the list, its cleanups not run, leaves the list empty, a
// second chain is dropped whole, and the scrub's mark is clear.
func checkNoCleanup(t *testing.T, arch, out string, err error) {
	t.Helper()
	if cannotGoOn(t, "nocleanup.dx", arch, out) {
		return
	}
	const want = "host: mark clear\nafter the panic: 100000 of 100000 dropped\na closure that holds a key: 1\nhost: mark clear\n"
	if err != nil || !strings.HasPrefix(out, "host: panic: the drop of 50000 panics") || !strings.HasSuffix(out, want) || strings.Contains(out, "not reached") {
		t.Errorf("nocleanup.dx ended with %v and printed:\n%s\nwant the panic, then %q", err, out, want)
	}
}

// checkStackContext checks runtime.stack_context (#1057), as
// TestFreestanding does on this machine: the state a context's roots
// and cells are kept in, its fifth word, made by stack_context and left
// to the first switch by context(0); and its refusals of a stack at 0,
// one not 16-aligned and one no larger than the margin, each a panic
// the host is given.
func checkStackContext(t *testing.T, dir, name, hooks string, build func(src, name, undefined string) (string, error)) {
	t.Helper()
	src := filepath.Join(dir, name+"-state.dx")
	text := "import \"ffi\"\nimport \"runtime\"\n\n@align(16) let mut stack: [8192]u64 = [8192]u64{}\n\n" +
		"fn state(c: runtime.Context) -> u64 {\n    let mut k = c\n    let mut v: u64 = 0\n    unsafe { v = *ffi.ptr_at[u64](ffi.address(&k) + 32) }\n    return v\n}\n\n" +
		"fn main() {\n    let mut made = runtime.context(0)\n    unsafe { made = runtime.stack_context(ffi.address(&stack[0]), 65536) }\n    println(f\"stack_context made its state: {state(made) != 0}; context(0): {state(runtime.context(0)) == 0}\")\n}\n"
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	const want = "stack_context made its state: true; context(0): true\n"
	if out, err := build(src, name+"-state", hooks); err != nil || out != want {
		t.Errorf("state.dx ended with %v and printed:\n%s\nwant:\n%s", err, out, want)
	}
	for i, r := range []struct{ call, want string }{
		{"runtime.stack_context(0, 65536)", "a stack at address 0"},
		{"runtime.stack_context(ffi.address(&stack[0]) + 8, 65536)", "not a multiple of 16"},
		{"runtime.stack_context(ffi.address(&stack[0]), runtime.stack_margin())", "not above the runtime's margin"},
	} {
		src := filepath.Join(dir, fmt.Sprintf("%s-refuse%d.dx", name, i))
		text := "import \"ffi\"\nimport \"runtime\"\n\n@align(16) let mut stack: [8192]u64 = [8192]u64{}\n\nfn main() {\n    unsafe { discard " + r.call + " }\n    println(\"made\")\n}\n"
		if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := build(src, fmt.Sprintf("%s-refuse%d", name, i), hooks)
		ee, ok := err.(*exec.ExitError)
		if !ok || ee.ExitCode() != 3 || !strings.Contains(out, "host: panic: runtime.stack_context: ") || !strings.Contains(out, r.want) {
			t.Errorf("%s ended with %v and printed:\n%s\nwant the host's exit 3 for a panic that says %q", r.call, err, out, r.want)
		}
	}
}
