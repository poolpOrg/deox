package main

import (
	"bytes"
	"cmp"
	"context"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/board"
	"github.com/poolpOrg/deox/internal/espimage"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/wasmbuild"
)

// freeWant is what testdata/freestanding/prog.dx prints and what its
// host is told: the panic's message after the destructor has run.
const freeWant = `irq 78
a=3 b=2 n=3
len=10 last=81
name=deox tags=2 n_is_42_5=true
["a","b"]
{"n":42.5,"name":"deox","tags":["a","b"]}
42.5 14.1667 1e-07 6.022141e+23 1.4142135623730951
true true true
log: 2 lines, 15 bytes
frozen: 7
cleanup: the guard
host: panic: integer overflow in +
`

// pteWant is what testdata/freestanding/pte.dx prints and its host
// prints between: a @bits struct's entry as the program reads it and as
// the host's C shifts do, which agree bit for bit, then the one the
// host built with them, its reserved bits kept by from_bits.
const pteWant = `pte present=true writable=false user=true frame=508218708139 avail=93 key=-3 nx=true
host pte present=true writable=false user=true frame=508218708139 avail=93 key=-3 nx=true
pte present=true writable=false user=false frame=508218708140 avail=93 key=3 nx=true
11373670722939047929 11373670722939047929
`

// lanesWant is what testdata/freestanding/lanes.dx prints.
const atomicsWant = "u8 250 4, i16 -300 7, u32 true false 5, i64 1099511627776 2199023255550\n"

const lanesWant = "[11, 12, 13, 14] [10, 20, 30, 40] [3, 6, 9, 12] 4\n[49, 49, 49, 49, 49, 49, 49, 49] 56 true\n"

// TestFreestanding builds a program for none/ARCH and links the object
// with a host that has no C library either (testdata/freestanding/
// host.c: system calls by hand, a bump allocator, the five hooks) into
// a static executable, which it runs: on this machine for its own
// architecture, under qemu for arm64 and riscv64 when clang, lld and
// qemu are there. The object must leave undefined only the hooks, the program
// must print what a hosted build prints, and its panic must reach the
// host's dx_host_panic with the message, after the cleanup. With the
// same host, pte.dx, whose object leaves host_pte undefined as well,
// must read an entry as host_pte's C shifts read it (docs/layout.md).
// Under -mgeneral-regs-only, lanes.dx's integer vectors must build and
// print what they print anywhere. Each case is built by both backends
// (docs/microcontrollers.md, step 3).
// switchWant is what testdata/freestanding/switch.dx prints: a thousand
// switches each way between main and a worker on a stack of its own,
// what the worker summed, and what main kept across every switch.
const switchWant = "1000 switches each way, worker sum 1501500, main total 499500, 1 2\n"

// symConstWant is what testdata/freestanding/symconst.dx prints: a
// handler written in deox called from assembly by its symbol, a value
// of the program read by its symbol, and the numbers of two consts.
const symConstWant = "tick 55, total 15, again 67, ticks 27\n"

// fnValuesWant is what testdata/freestanding/fnvalues.dx prints.
const fnValuesWant = "3 18 7 1\n"

// ifaceCyclesWant is what testdata/freestanding/ifacecycles.dx prints on
// the checking host: every value kept from a cycle through an interface
// value reads back whole (#2010), and the object leaves only the host's
// functions undefined, no _GLOBAL_OFFSET_TABLE_.
const ifaceCyclesWant = "kept 200, read back 200\nfirst named 0, a heap string long enough\n"

// closureCyclesWant is what testdata/freestanding/closurecycles.dx prints
// on the checking host: every kept holder's closure, its environment
// traced through its descriptor while cycles around it were collected,
// reads back whole (#1995).
const closureCyclesWant = "kept 200, read back 200\n"

// ifaceNodesWant is what testdata/freestanding/ifacenodes.dx prints on
// the checking host: every value kept from a layer whose holder died in
// a cycle through a forwarding box or a wrapped error reads back whole
// (#2042).
const ifaceNodesWant = "kept 200, read back 200\nfirst forwarded 0, a heap string long enough\n"

// endChainsWant is what testdata/freestanding/endchains.dx prints: the
// cycles main left, collected before dx_start returns (#2047).
const endChainsWant = "main returns\ndrop main 1\ndrop main 2\ndrop main 3\ndrop round 999\ndrop round 1000\n"

// lentShapesWant is what testdata/freestanding/lentshapes.dx prints, on
// the checking host as on any other: values taken from what they borrow,
// none of them read after its free.
const lentShapesWant = `block first 1, a heap string long enough | name 1, a heap string long enough
try opt opt 2, a heap string long enough
try err err 2, a heap string long enough
still err err 2, a heap string long enough
match second 3, a heap string long enough
tuple first 3, a heap string long enough
kept first 3, a heap string long enough | first 3, a heap string long enough
end
`

// hostFlags are what a case's host is compiled with besides the
// freestanding flags: "checked" builds the checking allocator of
// host.c (HOST_CHECKED), which fills each freed block and reports a
// free of a block that is not live, where the bump allocator sees
// neither.
var hostFlags = map[string][]string{"checked": {"-DHOST_CHECKED"}}

func TestFreestanding(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the host is written for Linux's system calls")
	}
	cache, dir := t.TempDir(), t.TempDir()
	prog, _ := filepath.Abs("testdata/freestanding/prog.dx")
	pte, _ := filepath.Abs("testdata/freestanding/pte.dx")
	lanes, _ := filepath.Abs("testdata/freestanding/lanes.dx")
	atomics, _ := filepath.Abs("testdata/freestanding/atomics.dx")
	switchSrc, _ := filepath.Abs("testdata/freestanding/switch.dx")
	symConst, _ := filepath.Abs("testdata/freestanding/symconst.dx")
	fnValues, _ := filepath.Abs("testdata/freestanding/fnvalues.dx")
	noCleanup, _ := filepath.Abs("testdata/freestanding/nocleanup.dx")
	stackAgain, _ := filepath.Abs("testdata/freestanding/stackagain.dx")
	interruptNest, _ := filepath.Abs("testdata/freestanding/interruptnest.dx")
	irqOverflow, _ := filepath.Abs("testdata/freestanding/irqoverflow.dx")
	collectAgain, _ := filepath.Abs("testdata/freestanding/collectagain.dx")
	holdPanic, _ := filepath.Abs("testdata/freestanding/holdpanic.dx")
	irqPanicPads, _ := filepath.Abs("testdata/freestanding/irqpanicpads.dx")
	panicScan, _ := filepath.Abs("testdata/freestanding/panicscan.dx")
	lentShapes, _ := filepath.Abs("testdata/freestanding/lentshapes.dx")
	ifaceCycles, _ := filepath.Abs("testdata/freestanding/ifacecycles.dx")
	closureCycles, _ := filepath.Abs("testdata/freestanding/closurecycles.dx")
	ifaceNodes, _ := filepath.Abs("testdata/freestanding/ifacenodes.dx")
	endChains, _ := filepath.Abs("testdata/freestanding/endchains.dx")
	hostC, _ := filepath.Abs("testdata/freestanding/host.c")
	cases := []struct{ name, arch, cflags, want, cpu string }{
		{"amd64", "amd64", "", freeWant, ""},
		{"arm64", "arm64", "", freeWant, ""},
		{"riscv64", "riscv64", "", freeWant, ""},
		// The microcontrollers, 32-bit, under qemu's Linux emulation,
		// which runs a Cortex-M4's Thumb and rv32imac (docs/targets.md,
		// step 7).
		{"arm", "arm", "", freeWant, "cortex-m4"},
		{"riscv32", "riscv32", "", freeWant, ""},
		// The ESP32-C3, none-esp32c3/riscv32: rv32imc, without the A
		// extension, under a qemu CPU without it, where every atomic is
		// the runtime's __atomic_*_N (docs/microcontrollers.md, step 4).
		{"esp32c3", "riscv32", "", freeWant, "rv32,a=false,zawrs=false"},
		// The Cortex-M0+, none-cortexm0p/arm: ARMv6-M, without LDREX
		// or a floating-point unit, on qemu's Cortex-M0, which traps an
		// exclusive load; and the Cortex-M33, none-cortexm33/arm,
		// ARMv8-M Mainline (docs/microcontrollers.md, step 4).
		{"cortexm0p", "arm", "", freeWant, "cortex-m0"},
		{"cortexm33", "arm", "", freeWant, "cortex-m33"},
		// A host that would have the panic leave every frame as it is.
		{"no-cleanup", runtime.GOARCH, "-DDX_PANIC_NO_CLEANUP", strings.Replace(freeWant, "cleanup: the guard\n", "", 1), ""},
		// More room below a checked frame is the host's to give, less is
		// refused when the runtime is compiled.
		{"margin", runtime.GOARCH, "-DDX_STACK_MARGIN=65536", freeWant, ""},
		// A kernel that saves no vector registers: a Simd of integers
		// is lanes in general registers (docs/simd.md), where gcc
		// refuses to return a vector. prog.dx computes with floats,
		// which the flag refuses; lanes.dx is built alone.
		{"general-regs", runtime.GOARCH, "-mgeneral-regs-only", lanesWant, ""},
		// This machine's, on the checking host (hostFlags): prog.dx,
		// switch.dx, symconst.dx, fnvalues.dx and the stack_context
		// programs as on the plain host, lentshapes.dx, the values the
		// audit of #2020 and #2021 found read after their free,
		// ifacecycles.dx, cycles through an interface value (#2010), and
		// ifacenodes.dx, cycles through forwarding and wrap boxes
		// (#2042). A read after a free fails the case only where the
		// fill it reads reaches the output; a free of a block that is
		// not live, or of a size that is not the block's, always does.
		{"checked", runtime.GOARCH, "", freeWant, ""},
	}
	for _, c := range cases {
		for _, backend := range []string{"c", "llvm"} {
			arch := c.arch
			t.Run(c.name+"/"+backend, func(t *testing.T) {
				if c.cflags != "" {
					t.Setenv("DEOX_CFLAGS", c.cflags)
				}
				native := arch == runtime.GOARCH
				var cc, ld, run []string
				libgcc := ""
				if native {
					cc = []string{"cc"}
				} else {
					for _, tool := range []string{"clang", "ld.lld"} {
						if _, err := exec.LookPath(tool); err != nil {
							t.Skipf("no %s to build and run for %s", tool, arch)
						}
					}
					free := target.Target{OS: "none", Arch: arch}
					if slices.Contains(target.Boards[arch], c.name) {
						// The host is built for the chip's or the core's ISA.
						free.Board = c.name
					}
					// qemu-ARCH, or Debian's qemu-ARCH-static.
					emu := qemuUser(map[string]string{"amd64": "x86_64", "arm64": "aarch64", "riscv64": "riscv64", "arm": "arm", "riscv32": "riscv32"}[arch])
					if emu == "" {
						t.Skipf("no qemu user emulator to build and run for %s", arch)
					}
					probe := exec.Command("clang", append([]string{"--target=" + free.Triple(), "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-"}, target.FreeArchFlags(free)...)...)
					probe.Stdin = strings.NewReader("int x;\n")
					if probe.Run() != nil {
						t.Skipf("this clang has no backend for %s", arch)
					}
					if free.PointerBits() == 32 {
						// Built for no system, as the object is; the 64-bit
						// floats and divisions are libgcc's, from the
						// bare-metal gcc of the architecture.
						gcc := map[string]string{"arm": "arm-none-eabi-gcc", "riscv32": "riscv64-unknown-elf-gcc"}[arch]
						lib, err := exec.Command(gcc, append(target.FreeArchFlags(free), "-print-libgcc-file-name")...).Output()
						if err != nil || !filepath.IsAbs(strings.TrimSpace(string(lib))) {
							t.Skipf("no %s for the libgcc of %s", gcc, arch)
						}
						libgcc = strings.TrimSpace(string(lib))
						cc = append([]string{"clang", "--target=" + free.Triple()}, target.FreeArchFlags(free)...)
					} else {
						cc = append([]string{"clang", "--target=" + target.Target{OS: "linux", Arch: arch}.Triple()}, target.FreeArchFlags(free)...)
					}
					ld = []string{"ld.lld", "-static"}
					run = []string{emu}
					if c.cpu != "" {
						run = append(run, "-cpu", c.cpu)
					}
				}
				hostObj := filepath.Join(dir, c.name+"-host.o")
				args := append(append(append([]string{}, cc[1:]...), hostFlags[c.name]...), "-std=gnu11", "-O1", "-ffreestanding", "-nostdlib", "-fno-stack-protector", "-c", hostC, "-o", hostObj)
				if out, err := exec.Command(cc[0], args...).CombinedOutput(); err != nil {
					t.Fatalf("compiling the host: %v\n%s", err, out)
				}
				// build builds src for none/ARCH, checks what its object
				// leaves undefined, links it with the host and runs it.
				buildErrs := ""
				build := func(src, name, undefined string) (string, error) {
					obj := filepath.Join(dir, backend+"-"+name+".o")
					tgt := "none/" + arch
					if slices.Contains(target.Boards[arch], c.name) {
						tgt = "none-" + c.name + "/" + arch
					}
					bout, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", tgt, "-o", obj, src)
					if code != 0 {
						t.Fatalf("deox build -target %s %s: exit %d\n%s%s", tgt, filepath.Base(src), code, bout, errs)
					}
					buildErrs = errs
					if re := noAtomicInsns[c.name]; re != nil {
						// No instruction of the atomics the core lacks.
						// A skip, not a log: scripts/test.sh fails the
						// driver job on a skip it does not list.
						objdump := objdumpFor(arch)
						if objdump == "" {
							t.Skipf("no objdump for %s to look for the atomics %s lacks", arch, c.name)
						}
						dis, err := exec.Command(objdump, "-d", obj).Output()
						if err != nil {
							t.Fatalf("%s: %v", objdump, err)
						}
						if m := re.Find(dis); m != nil {
							t.Errorf("the object of %s for %s has an atomic instruction it lacks: %s", filepath.Base(src), c.name, m)
						}
					}
					// llvm-nm reads any architecture's object; the host's
					// binutils may read its own only.
					nm := "nm"
					if p := llvmTool("llvm-nm"); p != "" {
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
					if libgcc != "" {
						// What the compiler calls on its own, which the link
						// with libgcc must resolve.
						var own []string
						for _, n := range names {
							if !strings.HasPrefix(n, "__") {
								own = append(own, n)
							}
						}
						names = own
					}
					if got := strings.Join(names, " "); got != undefined {
						t.Errorf("the object of %s leaves undefined %s, and should leave only %s", filepath.Base(src), got, undefined)
					}
					bin := filepath.Join(dir, backend+"-"+name+".elf")
					var link *exec.Cmd
					if native {
						link = exec.Command("cc", "-nostdlib", "-static", "-no-pie", "-o", bin, hostObj, obj, "-lgcc")
					} else {
						args := append(ld[1:], "-o", bin, hostObj, obj)
						if libgcc != "" {
							args = append(args, libgcc)
						}
						link = exec.Command(ld[0], args...)
					}
					if out, err := link.CombinedOutput(); err != nil {
						t.Fatalf("linking: %v\n%s", err, out)
					}
					var out bytes.Buffer
					cmd := exec.Command(bin)
					if run != nil {
						cmd = exec.Command(run[0], append(run[1:], bin)...)
					}
					// qemu writes a core file where it runs when the
					// program dies of a signal: not in the package.
					cmd.Dir = dir
					cmd.Stdout, cmd.Stderr = &out, &out
					err = cmd.Run()
					return out.String(), err
				}
				hooks := "dx_host_alloc dx_host_free dx_host_panic dx_host_realloc dx_host_write"
				if c.name == "general-regs" {
					out, err := build(lanes, c.name, hooks)
					if err != nil || out != c.want {
						t.Errorf("lanes.dx ended with %v and printed:\n%s\nwant:\n%s", err, out, c.want)
					}
					return
				}
				out, err := build(prog, c.name, hooks)
				if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 3 {
					t.Errorf("the program ended with %v, want the host's exit 3 for a panic", err)
				}
				// The handler's bound, which the host's stack must have.
				if !regexp.MustCompile(`deox: on_tick is @nopanic and checks no stack: it and its calls use at most [1-9][0-9]* bytes below its caller\n`).MatchString(buildErrs) {
					t.Errorf("the build does not report on_tick's stack:\n%s", buildErrs)
				}
				if out != c.want {
					t.Errorf("the program printed:\n%s\nwant:\n%s", out, c.want)
				}
				if arch == "riscv32" || arch == "arm" {
					// Every width of std/atomic, which rv32 and the
					// Cortex-Ms do through the runtime where they have no
					// instruction.
					out, err := build(atomics, c.name+"-atomics", hooks)
					if err != nil || out != atomicsWant {
						t.Errorf("atomics.dx ended with %v and printed:\n%s\nwant:\n%s", err, out, atomicsWant)
					}
				}
				if c.name == "no-cleanup" || c.name == runtime.GOARCH {
					// A host that goes on after a panic under a holder, with
					// cleanups and without (#1792). dx_panic_scrub called with
					// another stack's limit writes nothing: the key's 32 words
					// are all still there. Called on the panicked stack, none
					// of the key, nor of the vault whose drop ran as a pad, is
					// left below the host, and the control it plants, at least
					// as deep as the key lay, is seen. A second panic,
					// recorded within 1 KiB above the limit, is scrubbed
					// from the floor up, its guard below the limit kept.
					out, err := build(panicScan, c.name+"-panicscan", hooks)
					before := regexp.MustCompile(`host: residue after it (\d+), the deepest (\d+) bytes down; vault (\d+)\n`).FindStringSubmatch(out)
					after := regexp.MustCompile(`host: residue (\d+), vault (\d+)\n`).FindStringSubmatch(out)
					control := regexp.MustCompile(`host: control (\d+), the deepest (\d+) bytes down\n`).FindStringSubmatch(out)
					near := regexp.MustCompile(`host: guard below the limit (\d+) of 128, above the floor (\d+) of 64\n`).FindStringSubmatch(out)
					switch {
					case strings.Contains(out, "host: this compiler cannot go on after a panic"):
						t.Logf("panicscan.dx: %s", strings.TrimSpace(out))
					case err != nil || !strings.Contains(out, "host: panic: boom, with a key held above\n") || before == nil || after == nil || control == nil:
						t.Errorf("panicscan.dx ended with %v and printed:\n%s", err, out)
					case !strings.Contains(out, "host: another stack refused\n") || before[1] != "32":
						// Called with another stack's limit, it writes nothing
						// and keeps the record: the key is still all there.
						t.Errorf("panicscan.dx: dx_panic_scrub from another stack was not refused, or wrote:\n%s", out)
					case !strings.Contains(out, "host: scrubbed\n") || after[1] != "0" || after[2] != "0":
						t.Errorf("panicscan.dx: words of the key or the vault are left below a host that went on and called dx_panic_scrub:\n%s", out)
					case control[1] != "32":
						t.Errorf("panicscan.dx: the control's words are not all seen, so the count does not read there:\n%s", out)
					case !strings.Contains(out, "host: panic: near the limit\n") || !strings.Contains(out, "host: near the limit scrubbed\n") || near == nil || near[1] != "128" || near[2] != "0":
						// A panic recorded within 1 KiB above the limit:
						// the scrub zeroes from the floor up and writes
						// nothing below the limit.
						t.Errorf("panicscan.dx: dx_panic_scrub after a panic near the stack's limit wrote below the limit, or not from the floor up:\n%s", out)
					default:
						keyDeep, _ := strconv.Atoi(before[2])
						ctlDeep, _ := strconv.Atoi(control[2])
						if ctlDeep < keyDeep {
							t.Errorf("panicscan.dx: the control lies %d bytes down, above the key's deepest word at %d:\n%s", ctlDeep, keyDeep, out)
						}
					}
				}
				if c.name == "no-cleanup" || c.name == runtime.GOARCH {
					// A member's drop that panics in a collection, on a
					// host that goes on, with cleanups and without: the
					// collections after_panic's cycles start run and drop
					// them, 975 of the 1000 (#2112). Before, none ran: 0 dropped.
					out, err := build(collectAgain, c.name+"-collectagain", hooks)
					m := regexp.MustCompile(`after the panic: (\d+) dropped\n`).FindStringSubmatch(out)
					// With cleanups the panic's drops the collection's other
					// members, the 64 cycles it found with the one whose drop
					// panicked (#2121); without, the frames are left as they
					// are, the members with them.
					by := "by the panic: 65 dropped\n"
					if c.name == "no-cleanup" {
						by = "by the panic: 1 dropped\n"
					}
					switch {
					case strings.Contains(out, "host: this compiler cannot go on after a panic"):
						t.Logf("collectagain.dx: %s", strings.TrimSpace(out))
					case err != nil || !strings.Contains(out, "host: panic: the drop of cycle ") || m == nil || m[1] != "975" || !strings.Contains(out, by) || strings.Contains(out, "not reached"):
						t.Errorf("collectagain.dx ended with %v and printed:\n%s\nwant the panic, then cycles dropped after it", err, out)
					default:
						t.Logf("collectagain.dx: %s", strings.TrimSpace(out))
					}
				}
				if c.name == runtime.GOARCH {
					// A hold a panic left, on a host that goes on with the
					// cleanups run: not given back (SPEC §11.14, #2118), so
					// the collector keeps h as held, and with it p: the
					// collections after_panic's cycles start drop neither.
					out, err := build(holdPanic, c.name+"-holdpanic", hooks)
					switch {
					case strings.Contains(out, "host: this compiler cannot go on after a panic"):
						t.Logf("holdpanic.dx: %s", strings.TrimSpace(out))
					case err != nil || !strings.Contains(out, "host: panic: boom") || !strings.Contains(out, "after the panic: h and p, 0 dropped\n") || strings.Contains(out, "not reached"):
						t.Errorf("holdpanic.dx ended with %v and printed:\n%s\nwant the panic, then h and p kept by the hold it left", err, out)
					}
				}
				if c.name == runtime.GOARCH {
					// An interrupt's panic, on a host that goes on, with a
					// cleanup of main's on the chain (#2447): it lets the
					// chain go, so after_panic's own panic runs its cleanup
					// alone. Before, it ran main's, of a frame written over.
					out, err := build(irqPanicPads, c.name+"-irqpanicpads", hooks)
					want := "host: panic: an interrupt panics\nhost: mark clear\nthe drop of after_panic's\nhost: panic: after the panic, with after_panic's held\n"
					switch {
					case strings.Contains(out, "host: this compiler cannot go on after a panic"):
						t.Logf("irqpanicpads.dx: %s", strings.TrimSpace(out))
					case err == nil || !strings.Contains(out, want) || strings.Contains(out, "main's") || strings.Contains(out, "not reached"):
						t.Errorf("irqpanicpads.dx ended with %v and printed:\n%s\nwant %q", err, out, want)
					}
				}
				if c.name == runtime.GOARCH {
					// Two overflows in turn on a host that goes on (#2358):
					// the first lowers the limit for its panic's way to the
					// host, the host sets its limit again, and the second
					// is an overflow's panic again, not the straight path
					// a limit left lowered gives.
					out, err := build(stackAgain, c.name+"-stackagain", hooks)
					const want = "start\nhost: panic: stack overflow\nhost: mark clear\nafter the panic\nhost: panic: stack overflow\n"
					if strings.Contains(out, "host: this compiler cannot go on after a panic") {
						t.Logf("stackagain.dx: %s", strings.TrimSpace(out))
					} else if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 3 || out != want {
						t.Errorf("stackagain.dx ended with %v and printed:\n%s\nwant exit 3 and\n%s", err, out, want)
					}
				}
				if c.name == runtime.GOARCH {
					// runtime.dx_interrupt_enter and dx_interrupt_leave
					// nested (#2447): each leave puts back its enter's
					// limit, innermost first; a panic under the outer mark
					// does not unwind main, whose cleanup does not run; and
					// the host that goes on is out of every interrupt, so a
					// panic in after_panic unwinds and its cleanup runs.
					out, err := build(interruptNest, c.name+"-interruptnest", hooks)
					const want = "limits back, innermost first: true\nhost: panic: in the outer handler\n"
					if strings.Contains(out, "host: this compiler cannot go on after a panic") {
						t.Logf("interruptnest.dx: %s", strings.TrimSpace(out))
					} else if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 3 || !strings.HasPrefix(out, want) || !strings.Contains(out, "after the panic\nafter_panic's cleanup ran\nhost: panic: after the handler\n") || strings.Contains(out, "main's") {
						t.Errorf("interruptnest.dx ended with %v and printed:\n%s\nwant exit 3, %q first, main's cleanup not run, and after_panic's panic unwinding its own", err, out, want)
					}
					// An overflow in the handler, then one after it on the
					// host that goes on (#2470's review): the first does not
					// unwind main; the second is out of every interrupt and
					// unwinds after_panic.
					out, err = build(irqOverflow, c.name+"-irqoverflow", hooks)
					if strings.Contains(out, "host: this compiler cannot go on after a panic") {
						t.Logf("irqoverflow.dx: %s", strings.TrimSpace(out))
					} else if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 3 || !strings.HasPrefix(out, "in the handler\nhost: panic: stack overflow\n") || !strings.Contains(out, "after the panic\nafter_panic's cleanup ran\nhost: panic: stack overflow\n") || strings.Contains(out, "main's") || strings.Contains(out, "while panicking") {
						t.Errorf("irqoverflow.dx ended with %v and printed:\n%s\nwant exit 3, the handler's overflow told at once with main's cleanup not run, and after_panic's overflow unwinding its own", err, out)
					}
				}
				if c.name == "no-cleanup" {
					// A panic in a drop run from the list, its cleanups
					// not run, on a host that goes on: the list it left is
					// empty, and a second chain dropped through it after
					// the panic is dropped whole (#1677).
					out, err := build(noCleanup, c.name+"-nocleanup", hooks)
					// The scrub's mark, which the holder's entry the panic
					// left set, is clear after it, and a closure that holds
					// a key scrubs for itself there and leaves it so
					// (DX_SCRUB_HELD, #1699).
					const want = "host: mark clear\nafter the panic: 100000 of 100000 dropped\na closure that holds a key: 1\nhost: mark clear\n"
					if strings.Contains(out, "host: this compiler cannot go on after a panic") {
						// A clang without __builtin_setjmp for this
						// architecture: not a skip, which scripts/test.sh
						// fails the driver job on.
						t.Logf("nocleanup.dx: %s", strings.TrimSpace(out))
					} else if err != nil || !strings.HasPrefix(out, "host: panic: the drop of 50000 panics") || !strings.HasSuffix(out, want) || strings.Contains(out, "not reached") {
						t.Errorf("nocleanup.dx ended with %v and printed:\n%s\nwant the panic, then %q", err, out, want)
					}
				}
				// The cycles main leaves, collected before dx_start
				// returns (#2047): on this machine, on the checking host,
				// and on the other architectures under qemu.
				switch c.name {
				case "amd64", "arm64", "riscv64", "arm", "riscv32", "checked":
					out, err := build(endChains, c.name+"-endchains", hooks)
					if err != nil || out != endChainsWant {
						t.Errorf("endchains.dx ended with %v and printed:\n%s\nwant:\n%s", err, out, endChainsWant)
					}
				}
				if c.name == "checked" {
					out, err := build(lentShapes, c.name+"-lentshapes", hooks)
					if err != nil || out != lentShapesWant {
						t.Errorf("lentshapes.dx on the checking host ended with %v and printed:\n%s\nwant:\n%s", err, out, lentShapesWant)
					}
					out, err = build(ifaceCycles, c.name+"-ifacecycles", hooks)
					if err != nil || out != ifaceCyclesWant {
						t.Errorf("ifacecycles.dx on the checking host ended with %v and printed:\n%s\nwant:\n%s", err, out, ifaceCyclesWant)
					}
					out, err = build(closureCycles, c.name+"-closurecycles", hooks)
					if err != nil || out != closureCyclesWant {
						t.Errorf("closurecycles.dx on the checking host ended with %v and printed:\n%s\nwant:\n%s", err, out, closureCyclesWant)
					}
					out, err = build(ifaceNodes, c.name+"-ifacenodes", hooks)
					if err != nil || out != ifaceNodesWant {
						t.Errorf("ifacenodes.dx on the checking host ended with %v and printed:\n%s\nwant:\n%s", err, out, ifaceNodesWant)
					}
				}
				if c.cflags != "" {
					return
				}
				{
					// A whole function in assembly (docs/asm.md, #963):
					// two contexts on two stacks, switched by a function
					// written in deox, with no .S file.
					out, err := build(switchSrc, c.name+"-switch", hooks)
					if err != nil || out != switchWant {
						t.Errorf("switch.dx ended with %v and printed:\n%s\nwant:\n%s", err, out, switchWant)
					}
					// Its template names a symbol and a constant.
					out, err = build(symConst, c.name+"-symconst", hooks)
					if err != nil || out != symConstWant {
						t.Errorf("symconst.dx ended with %v and printed:\n%s\nwant:\n%s", err, out, symConstWant)
					}
					// Function values and scrubbing entries across C and
					// IR, whose objects left _GLOBAL_OFFSET_TABLE_ to the
					// link under LLVM on amd64 (#1735): build checks
					// they leave only the hooks.
					out, err = build(fnValues, c.name+"-fnvalues", hooks)
					if err != nil || out != fnValuesWant {
						t.Errorf("fnvalues.dx ended with %v and printed:\n%s\nwant:\n%s", err, out, fnValuesWant)
					}
				}
				if native && c.cflags == "" {
					// runtime.stack_context's refusals (#1057): a stack at
					// 0, one not 16-aligned, one no larger than the margin,
					// each a panic the host is given.
					// The state a context's roots and cells are kept in
					// is made by stack_context, its fifth word, so that its
					// first switch, an interrupt entry's, allocates
					// nothing; context(0) leaves it to that switch.
					{
						src := filepath.Join(dir, "state.dx")
						text := "import \"ffi\"\nimport \"runtime\"\n\n@align(16) let mut stack: [8192]u64 = [8192]u64{}\n\n" +
							"fn state(c: runtime.Context) -> u64 {\n    let mut k = c\n    let mut v: u64 = 0\n    unsafe { v = *ffi.ptr_at[u64](ffi.address(&k) + 32) }\n    return v\n}\n\n" +
							"fn main() {\n    let mut made = runtime.context(0)\n    unsafe { made = runtime.stack_context(ffi.address(&stack[0]), 65536) }\n    println(f\"stack_context made its state: {state(made) != 0}; context(0): {state(runtime.context(0)) == 0}\")\n}\n"
						if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
							t.Fatal(err)
						}
						const want = "stack_context made its state: true; context(0): true\n"
						if out, err := build(src, c.name+"-state", hooks); err != nil || out != want {
							t.Errorf("state.dx ended with %v and printed:\n%s\nwant:\n%s", err, out, want)
						}
					}
					for i, r := range []struct{ call, want string }{
						{"runtime.stack_context(0, 65536)", "a stack at address 0"},
						{"runtime.stack_context(ffi.address(&stack[0]) + 8, 65536)", "not a multiple of 16"},
						{"runtime.stack_context(ffi.address(&stack[0]), runtime.stack_margin())", "not above the runtime's margin"},
					} {
						src := filepath.Join(dir, fmt.Sprintf("refuse%d.dx", i))
						text := "import \"ffi\"\nimport \"runtime\"\n\n@align(16) let mut stack: [8192]u64 = [8192]u64{}\n\nfn main() {\n    unsafe { discard " + r.call + " }\n    println(\"made\")\n}\n"
						if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
							t.Fatal(err)
						}
						out, err := build(src, fmt.Sprintf("%s-refuse%d", c.name, i), hooks)
						ee, ok := err.(*exec.ExitError)
						if !ok || ee.ExitCode() != 3 || !strings.Contains(out, "host: panic: runtime.stack_context: ") || !strings.Contains(out, r.want) {
							t.Errorf("%s ended with %v and printed:\n%s\nwant the host's exit 3 for a panic that says %q", r.call, err, out, r.want)
						}
					}
				}
				out, err = build(pte, c.name+"-pte", hooks+" host_pte")
				if err != nil || out != pteWant {
					t.Errorf("pte.dx ended with %v and printed:\n%s\nwant:\n%s", err, out, pteWant)
				}
			})
		}
	}
	t.Run("small-margin", func(t *testing.T) {
		t.Setenv("DEOX_CFLAGS", "-DDX_STACK_MARGIN=4096")
		_, errs, code := cli(t, cache, dir, "", "build", "-target", "none/"+runtime.GOARCH, "-o", filepath.Join(dir, "small.o"), prog)
		if code == 0 || !strings.Contains(errs, "below the 8 KiB an unchecked leaf and an interrupt's saves may use") {
			t.Errorf("a 4 KiB margin built (exit %d):\n%s", code, errs)
		}
	})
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

// llvmObjdump is the path of llvm-objdump, or of the newest
// llvm-objdump-N where only the versioned name is installed, as on
// GitHub's Ubuntu runners with the llvm-20 package; "" without either.
func llvmObjdump() string { return llvmTool("llvm-objdump") }

// llvmTool is the LLVM tool called name: on the PATH, unversioned or
// versioned, or else beside the clang the driver uses ($DEOX_CLANG,
// else the PATH's), which Debian's and Ubuntu's clang packages keep in
// /usr/lib/llvm-N/bin and off the PATH; "" where none is found. Unlike
// the host's binutils, each reads every architecture LLVM builds for.
func llvmTool(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for v := 30; v >= 14; v-- {
		if p, err := exec.LookPath(name + "-" + strconv.Itoa(v)); err == nil {
			return p
		}
	}
	// The clang the driver would use: $DEOX_CLANG, else the PATH's.
	clang := os.Getenv("DEOX_CLANG")
	if clang == "" {
		clang = "clang"
	}
	if out, err := exec.Command(clang, "-print-prog-name="+name).Output(); err == nil {
		if p := strings.TrimSpace(string(out)); filepath.IsAbs(p) {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

// objdumpFor is a disassembler for objects of arch: llvm-objdump,
// else the bare-metal binutils' of the architecture, which
// TestFreestanding's 32-bit cases install for libgcc; "" without
// either.
func objdumpFor(arch string) string {
	if p := llvmObjdump(); p != "" {
		return p
	}
	if p, err := exec.LookPath(map[string]string{"arm": "arm-none-eabi-objdump", "riscv32": "riscv64-unknown-elf-objdump"}[arch]); err == nil {
		return p
	}
	return ""
}

// noAtomicInsns are the atomic instructions a chip or core lacks, which
// its objects must not hold: the ESP32-C3's rv32imc has no A extension
// (AMO, LR, SC), the Cortex-M0+'s ARMv6-M no exclusive access.
var noAtomicInsns = map[string]*regexp.Regexp{
	"esp32c3":   regexp.MustCompile(`(?m)\t(amo[a-z]+\.[wd]|lr\.[wd]|sc\.[wd])\b`),
	"cortexm0p": regexp.MustCompile(`(?m)\t(ldrex|strex|ldaex|stlex|clrex)[bhd]?\b`),
}

// TestOldCompilerOutlineAtomics builds for none/arm64 with $CC a
// compiler that refuses -mno-outline-atomics, as gcc before 10 and clang
// before 12 do (#1930): the build stops, and says why, rather than making
// an object that calls libgcc's outline atomics.
func TestOldCompilerOutlineAtomics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in compiler is a shell script")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no cc for the stand-in compiler to pass the rest to")
	}
	cache, dir := t.TempDir(), t.TempDir()
	old := filepath.Join(dir, "oldcc")
	script := "#!/bin/sh\nfor a in \"$@\"; do\n\tif [ \"$a\" = -mno-outline-atomics ]; then\n\t\techo \"oldcc: error: unrecognized command-line option '-mno-outline-atomics'\" >&2\n\t\texit 1\n\tfi\ndone\nexec cc \"$@\"\n"
	if err := os.WriteFile(old, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", old)
	prog, _ := filepath.Abs("testdata/freestanding/prog.dx")
	for _, backend := range []string{"c", "llvm"} {
		_, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "none/arm64", "-o", filepath.Join(dir, backend+".o"), prog)
		if code == 0 {
			t.Fatalf("%s: a compiler that refuses -mno-outline-atomics built an object", backend)
		}
		if !strings.Contains(errs, "gcc 10 and clang 12") {
			t.Errorf("%s: the build failed without saying why:\n%s", backend, errs)
		}
	}
}

// TestRV32Atomics runs atomics.dx under qemu-riscv32, built by both
// backends for none/riscv32 and for the ESP32 chips of
// docs/microcontrollers.md, step 4. The C3's build, rv32imc, runs on a
// CPU without the A extension, where an AMO would end it with SIGILL,
// and its object must hold none. It needs no
// bare-metal libgcc, as TestFreestanding's riscv32 cases do: the
// program uses no floats, and the link drops the sections that would
// call libgcc.
func TestRV32Atomics(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the host is written for Linux's system calls")
	}
	for _, tool := range []string{"clang", "ld.lld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	emu := qemuUser("riscv32")
	if emu == "" {
		t.Skip("no qemu-riscv32")
	}
	free := target.Target{OS: "none", Arch: "riscv32"}
	cache, dir := t.TempDir(), t.TempDir()
	src, _ := filepath.Abs("testdata/freestanding/atomics.dx")
	hostC, _ := filepath.Abs("testdata/freestanding/host.c")
	host := filepath.Join(dir, "host.o")
	args := append(append([]string{"--target=" + free.Triple()}, target.FreeArchFlags(free)...),
		"-std=gnu11", "-O1", "-ffreestanding", "-nostdlib", "-fno-stack-protector", "-ffunction-sections", "-c", hostC, "-o", host)
	if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
		t.Skipf("this clang does not build for riscv32: %v\n%s", err, out)
	}
	for _, isa := range []struct{ name, target, cpu string }{
		{"rv32imac", "none/riscv32", "rv32"},
		{"esp32c3", "none-esp32c3/riscv32", "rv32,a=false,zawrs=false"},
		{"esp32c6", "none-esp32c6/riscv32", "rv32"},
		{"esp32h2", "none-esp32h2/riscv32", "rv32"},
	} {
		for _, backend := range []string{"c", "llvm"} {
			t.Run(isa.name+"/"+backend, func(t *testing.T) {
				t.Setenv("DEOX_CFLAGS", "-ffunction-sections -fdata-sections")
				obj, bin := filepath.Join(dir, isa.name+"-"+backend+".o"), filepath.Join(dir, isa.name+"-"+backend+".elf")
				if out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", isa.target, "-o", obj, src); code != 0 {
					t.Fatalf("deox build -target %s: exit %d\n%s%s", isa.target, code, out, errs)
				}
				if isa.name == "esp32c3" {
					if p := objdumpFor("riscv32"); p != "" {
						dis, err := exec.Command(p, "-d", obj).Output()
						if err != nil {
							t.Fatal(err)
						}
						if m := regexp.MustCompile(`(?m)\t(amo[a-z]+\.[wd]|lr\.[wd]|sc\.[wd])\b`).Find(dis); m != nil {
							t.Errorf("the object for the ESP32-C3 has an A instruction: %s", m)
						}
					}
				}
				if out, err := exec.Command("ld.lld", "-static", "--gc-sections", "-e", "_start", "-o", bin, host, obj).CombinedOutput(); err != nil {
					t.Fatalf("linking: %v\n%s", err, out)
				}
				cmd := exec.Command(emu, "-cpu", isa.cpu, bin)
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				if err != nil || string(out) != atomicsWant {
					t.Errorf("under %s -cpu %s: %v\n%s\nwant:\n%s", filepath.Base(emu), isa.cpu, err, out, atomicsWant)
				}
			})
		}
	}
}

// TestArmAtomics runs atomics.dx under qemu-arm, built by both backends
// for the Cortex-M4 (none/arm), the M33 and the M0+
// (docs/microcontrollers.md, step 4), on qemu's CPU of each, with the
// runtime's own critical section: PRIMASK, which qemu's Linux emulation
// lets a program set. The M0+'s object must hold no exclusive access,
// and its CPU would trap one. Each links with arm-none-eabi-gcc's
// libgcc when it is installed; without it the M0+, with no divide
// instruction, skips its run, and the M4 and M33 skip theirs only if
// their link keeps a call to it.
func TestArmAtomics(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the host is written for Linux's system calls")
	}
	for _, tool := range []string{"clang", "ld.lld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	emu := qemuUser("arm")
	if emu == "" {
		t.Skip("no qemu-arm")
	}
	cache, dir := t.TempDir(), t.TempDir()
	src, _ := filepath.Abs("testdata/freestanding/atomics.dx")
	hostC, _ := filepath.Abs("testdata/freestanding/host.c")
	for _, core := range []struct{ name, target, cpu string }{
		{"cortexm4", "none/arm", "cortex-m4"},
		{"cortexm33", "none-cortexm33/arm", "cortex-m33"},
		{"cortexm0p", "none-cortexm0p/arm", "cortex-m0"},
	} {
		tg, err := target.Parse(core.target)
		if err != nil {
			t.Fatal(err)
		}
		host := filepath.Join(dir, core.name+"-host.o")
		args := append(append([]string{"--target=" + tg.Triple()}, target.FreeArchFlags(tg)...),
			"-std=gnu11", "-O1", "-ffreestanding", "-nostdlib", "-fno-stack-protector", "-ffunction-sections", "-c", hostC, "-o", host)
		if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
			t.Skipf("this clang does not build for %s: %v\n%s", core.target, err, out)
		}
		for _, backend := range []string{"c", "llvm"} {
			t.Run(core.name+"/"+backend, func(t *testing.T) {
				t.Setenv("DEOX_CFLAGS", "-ffunction-sections -fdata-sections")
				obj, bin := filepath.Join(dir, core.name+"-"+backend+".o"), filepath.Join(dir, core.name+"-"+backend+".elf")
				if out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", core.target, "-o", obj, src); code != 0 {
					t.Fatalf("deox build -target %s: exit %d\n%s%s", core.target, code, out, errs)
				}
				if re := noAtomicInsns[core.name]; re != nil {
					p := objdumpFor("arm")
					if p == "" {
						t.Skip("no objdump for arm")
					}
					dis, err := exec.Command(p, "-d", obj).Output()
					if err != nil {
						t.Fatal(err)
					}
					if m := re.Find(dis); m != nil {
						t.Errorf("the object for %s has an exclusive access: %s", core.name, m)
					}
				}
				// The compiler's helpers are libgcc's, of the core's
				// multilib, when arm-none-eabi-gcc is installed. The M0+,
				// with no divide instruction, always calls them; the M4
				// and M33 do where the link keeps a 64-bit division,
				// which depends on the compiler.
				link := []string{"-static", "--gc-sections", "-e", "_start", "-o", bin, host, obj}
				lib := freestandingLibgcc(tg)
				if lib != "" {
					link = append(link, lib)
				} else if core.name == "cortexm0p" {
					t.Skip("no arm-none-eabi-gcc for the M0+'s libgcc, to link its run")
				}
				if out, err := exec.Command("ld.lld", link...).CombinedOutput(); err != nil {
					if lib == "" && strings.Contains(string(out), "undefined symbol: __") {
						t.Skipf("no arm-none-eabi-gcc for the libgcc this link needs:\n%s", out)
					}
					t.Fatalf("linking: %v\n%s", err, out)
				}
				cmd := exec.Command(emu, "-cpu", core.cpu, bin)
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				if err != nil || string(out) != atomicsWant {
					t.Errorf("under %s -cpu %s: %v\n%s\nwant:\n%s", filepath.Base(emu), core.cpu, err, out, atomicsWant)
				}
			})
		}
	}
}

// freeAsmWant is what testdata/freestanding/asm.dx prints: the lines of
// internal/cgen/testdata/inlineasm.dx that hold no float.
const freeAsmWant = `swap64 578437695752307201
swap32 67305985
clz 63 56 0
popcount 0 16 64
add 4 4 4 0
modifiers 8590065664
mulhi 3 18446744073709551614
store 42
bits 710 42
machine true
labels 105 100 103
`

// TestFreeAsm runs inline assembly on the microcontrollers (docs/asm.md,
// step 9): asm.dx, whose arm blocks are written in what ARMv6-M has and
// whose riscv32 blocks in rv32imc, built by both backends for each
// Cortex-M core and each rv32 chip, prints under qemu's CPU of each what
// inlineasm.dx prints on a host. asmfpu.dx, a float in an s register,
// runs on the M4 and the M33, whose units are single-precision. As in
// TestArmAtomics, a link that needs the compiler's helpers takes them
// from the bare-metal gcc's libgcc: the M0+'s always does.
func TestFreeAsm(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the host is written for Linux's system calls")
	}
	for _, tool := range []string{"clang", "ld.lld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	cache, dir := t.TempDir(), t.TempDir()
	asm, _ := filepath.Abs("testdata/freestanding/asm.dx")
	asmfpu, _ := filepath.Abs("testdata/freestanding/asmfpu.dx")
	fmtWide, _ := filepath.Abs("testdata/freestanding/fmtwide.dx")
	hostC, _ := filepath.Abs("testdata/freestanding/host.c")
	for _, c := range []struct {
		name, target, emu, cpu string
		fpu                    bool
	}{
		{"cortexm4", "none/arm", "arm", "cortex-m4", true},
		{"cortexm33", "none-cortexm33/arm", "arm", "cortex-m33", true},
		{"cortexm0p", "none-cortexm0p/arm", "arm", "cortex-m0", false},
		{"rv32imac", "none/riscv32", "riscv32", "rv32", false},
		{"esp32c3", "none-esp32c3/riscv32", "riscv32", "rv32,a=false,zawrs=false", false},
		{"esp32c6", "none-esp32c6/riscv32", "riscv32", "rv32", false},
		{"esp32h2", "none-esp32h2/riscv32", "riscv32", "rv32", false},
	} {
		emu := qemuUser(c.emu)
		if emu == "" {
			t.Skipf("no qemu-%s", c.emu)
		}
		tg, err := target.Parse(c.target)
		if err != nil {
			t.Fatal(err)
		}
		host := filepath.Join(dir, c.name+"-host.o")
		args := append(append([]string{"--target=" + tg.Triple()}, target.FreeArchFlags(tg)...),
			"-std=gnu11", "-O1", "-ffreestanding", "-nostdlib", "-fno-stack-protector", "-ffunction-sections", "-c", hostC, "-o", host)
		if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
			t.Skipf("this clang does not build for %s: %v\n%s", c.target, err, out)
		}
		// The widest integers printed, release and -g (#2468's review),
		// linked with no library (nolib), as a host that links none: the
		// core's digits call no libgcc helper on a 32-bit target in
		// either mode, whatever the clang (fmtwide.dx says why). Not on
		// the M0+, which has no divide instruction and links libgcc in
		// every mode: it has no fmtwide rows.
		type prog struct {
			name, src, want, mode string
			nolib                 bool
		}
		progs := []prog{{"asm", asm, freeAsmWant, "", false}}
		if c.name != "cortexm0p" {
			progs = append(progs, prog{"fmtwide", fmtWide, fmtWideWant, "", true}, prog{"fmtwide-g", fmtWide, fmtWideWant, "-g", true})
		}
		if c.fpu {
			progs = append(progs, prog{"asmfpu", asmfpu, "asmfpu true true\n", "", false})
		}
		for _, backend := range []string{"c", "llvm"} {
			for _, p := range progs {
				t.Run(c.name+"/"+backend+"/"+p.name, func(t *testing.T) {
					t.Setenv("DEOX_CFLAGS", "-ffunction-sections -fdata-sections")
					stem := filepath.Join(dir, c.name+"-"+backend+"-"+p.name)
					obj, bin := stem+".o", stem+".elf"
					bargs := []string{"build", "-backend=" + backend, "-target", c.target, "-o", obj, p.src}
					if p.mode != "" {
						bargs = append([]string{"build", p.mode}, bargs[1:]...)
					}
					if out, errs, code := cli(t, cache, dir, "", bargs...); code != 0 {
						t.Fatalf("deox %s: exit %d\n%s%s", strings.Join(bargs, " "), code, out, errs)
					}
					link := []string{"-static", "--gc-sections", "-e", "_start", "-o", bin, host, obj}
					lib := ""
					if p.nolib {
						// No library: what the link must do without one.
					} else if lib = freestandingLibgcc(tg); lib != "" {
						link = append(link, lib)
					} else if c.name == "cortexm0p" {
						t.Skip("no arm-none-eabi-gcc for the M0+'s libgcc, to link its run")
					}
					if out, err := exec.Command("ld.lld", link...).CombinedOutput(); err != nil {
						if p.nolib {
							t.Fatalf("linking with no library, as a host that links none does: %v\n%s", err, out)
						}
						if lib == "" && strings.Contains(string(out), "undefined symbol: __") {
							t.Skipf("no bare-metal gcc for the libgcc this link needs:\n%s", out)
						}
						t.Fatalf("linking: %v\n%s", err, out)
					}
					cmd := exec.Command(emu, "-cpu", c.cpu, bin)
					cmd.Dir = dir
					out, err := cmd.CombinedOutput()
					if err != nil || string(out) != p.want {
						t.Errorf("under %s -cpu %s: %v\n%s\nwant:\n%s", filepath.Base(emu), c.cpu, err, out, p.want)
					}
				})
			}
		}
	}
}

// fmtWideWant is what fmtwide.dx prints: u64's most, u128's most,
// i64's least and i128's least; then an indexed element, i64's most
// parsed, and one past u64's most refused.
const fmtWideWant = "18446744073709551615 340282366920938463463374607431768211455 -9223372036854775808 -170141183460469231731687303715884105728\n4 true true\n"

// blinkWant is what blink.dx prints before its panic, the mask it set
// in inline assembly among it (docs/asm.md, step 10), and the panic's
// message, which the board host writes to the console too.
const blinkWant = "blink true\nblink false\nblink true\nmasked true false\npanic: integer overflow in +\n"

// stackWant is stackdeep.dx's and stackbig.dx's output on a board: the
// overflow's panic, and nothing written below the stack before it.
const stackWant = "start\npanic: stack overflow\n"

// TestCortexMBlink builds blink.dx as firmware for each Cortex-M core
// that has a board (internal/board), under both backends, and runs it
// on the core's qemu machine in system mode: the M33 on mps2-an505, the
// M0+ on microbit. The core resets through the board's vector table,
// which must sit where the machine finds it, and the program prints
// through semihosting; its panic must reach the console and end qemu
// with the status of a run-time error. atomics.dx then runs through the
// runtime's PRIMASK section, and fpu.dx on the M33's floating-point
// unit, which the board turns on at reset, where they link without
// libgcc, or with the bare-metal gcc's (docs/microcontrollers.md,
// step 4).
// irqSwitchWant is what testdata/freestanding/irqswitch prints: two
// contexts were switched twenty times by a timer's interrupt, the
// second counted meanwhile, and the first kept what it held.
const irqSwitchWant = "switched true, the worker counted true, main kept its locals true\n"

// switchPadsWant is what testdata/freestanding/switchpads.dx prints:
// main and a second context hold values whose drops print across a
// switch, and main then panics; only main's cleanups run, the later
// guard's first, and the board host writes the panic.
const switchPadsWant = "main is back, the worker holds its guard; main panics now\ncleanup: main's second guard\ncleanup: main's guard\npanic: integer overflow in +\n"

// switchScrubWant is what testdata/freestanding/switchscrub.dx prints
// (#1057 step 4): a pattern left in a dead frame under main's secrets,
// seen before any wipe, and gone after main's wipe whether or not the
// context it switched to held a secret too: the scrub's mark is the
// stack's (runtime.dx_context_switch), so the worker's does not cut
// main's short.
const switchScrubWant = "control: the probe sees 32 words of the stain before any wipe\nwords of the deepest frame left unwiped: 0 when the worker holds no secret, 0 when it holds one\n"

// withoutDiag is out without its "diag " lines, which a program prints
// for a failing run to be read by, and the test leaves out of what it
// compares.
func withoutDiag(out string) string {
	var keep []string
	for _, l := range strings.SplitAfter(out, "\n") {
		if !strings.HasPrefix(l, "diag ") {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "")
}

// switchWordsWant is what testdata/freestanding/switchwords.dx prints: a
// runtime.Context whose first word says it was made for a runtime of
// another layout is refused at the switch, not read past.
const switchWordsWant = "panic: a runtime.Context made for another runtime: 3 words, want 5\n"

// preemptedWant is the first line testdata/freestanding/irqswitchdx
// prints: two contexts of compiled code, switched by a timer's
// interrupt 600 times, each found every answer right.
const preemptedWant = "switched true, both worked true, wrong answers 0"

// sharedGlobalWant is what testdata/freestanding/sharedglobal prints
// when the package's box, copied by two preempted contexts, is never
// freed (#1575).
const sharedGlobalWant = "switched true, both worked true, drops 0\n"

// irqIcount is the clock irqswitchdx runs under: qemu's -icount, one
// instruction a nanosecond, so that its timer's interrupts land at the
// same instructions on every run, and sleep=off, so that the clock never
// jumps ahead to a timer while the guest waits on nothing. Without it a
// riscv32 virt run's places differed run to run from one ELF (#2060).
var irqIcount = []string{"-icount", "shift=0,sleep=off"}

// irqPhaseOffsets are the timer phases irqswitchdx runs at, ticks added
// to its tick_base: each run lands its interrupts at a set of places
// fixed by the program's layout, one sample, and their union is judged
// (checkPreempted). Measured over 8 more phases on both boards and
// backends (#2060), three runs a tick apart read 28 to 42 places in
// dx_cbox_release, where one run read 17 to 34; a build masking
// interrupts across it reads 4 to 10. A run cannot simply be longer,
// nor its ticks much longer: the boards' hosts allocate by bumping,
// and twice the interrupts, or a tick_base past about 15 on virt, run
// out of memory.
var irqPhaseOffsets = []int{0, 1, 2}

// irqPhases makes a copy of irqswitchdx's ELF at bin for each of
// irqPhaseOffsets, its word tick_base_run, the timer's base the program
// starts it at, moved by that many ticks, and returns the copies'
// paths. One build, so that every run has the same code byte for byte
// and the union of their places by offset is exact: phases made by
// building the program again with another tick_base moved its code on
// one toolchain (#2066's run on CI, with the same size).
func irqPhases(t *testing.T, bin, tickSrc string) []string {
	t.Helper()
	src, err := os.ReadFile(tickSrc)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`const tick_base: u32 = (\d+)`).FindSubmatch(src)
	if m == nil {
		t.Fatalf("no tick_base in %s", tickSrc)
	}
	want, _ := strconv.Atoi(string(m[1]))
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.Open(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	var at uint64
	found := false
	for _, s := range syms {
		if s.Name != "tick_base_run" {
			continue
		}
		if s.Size != 4 || int(s.Section) >= len(f.Sections) {
			t.Fatalf("tick_base_run in %s: %d bytes in section %d, want a word with initial data", bin, s.Size, s.Section)
		}
		// The word patched is the program's initial data, in .data and
		// nowhere else: not code (the guard of checkPreemptedRun holds
		// the windows' bytes), nor zeroed or read-only memory.
		sec := f.Sections[s.Section]
		if sec.Type != elf.SHT_PROGBITS || !strings.HasPrefix(sec.Name, ".data") || sec.Flags&elf.SHF_WRITE == 0 || sec.Flags&elf.SHF_EXECINSTR != 0 || s.Value < sec.Addr || s.Value+4 > sec.Addr+sec.Size {
			t.Fatalf("tick_base_run in %s is in %s (%v), not in .data's initial data", bin, sec.Name, sec.Flags)
		}
		at, found = sec.Offset+s.Value-sec.Addr, true
	}
	if !found {
		t.Fatalf("no tick_base_run in %s", bin)
	}
	base := binary.LittleEndian.Uint32(data[at:])
	if base != uint32(want) {
		t.Fatalf("tick_base_run in %s holds %d, want tick_base, %d (%s)", bin, base, want, tickSrc)
	}
	var out []string
	for i, off := range irqPhaseOffsets {
		copy := bytes.Clone(data)
		binary.LittleEndian.PutUint32(copy[at:], base+uint32(off))
		p := fmt.Sprintf("%s-%d.elf", strings.TrimSuffix(bin, ".elf"), i)
		if err := os.WriteFile(p, copy, 0o644); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// elfBytes is the code at [w[0], w[1]) of f, from the section that
// holds it.
func elfBytes(t *testing.T, f *elf.File, w [2]uint64) []byte {
	t.Helper()
	for _, s := range f.Sections {
		if s.Type == elf.SHT_PROGBITS && w[0] >= s.Addr && w[1] <= s.Addr+s.Size {
			data, err := s.Data()
			if err != nil {
				t.Fatal(err)
			}
			return data[w[0]-s.Addr : w[1]-s.Addr]
		}
	}
	t.Fatalf("no section holds %#x to %#x", w[0], w[1])
	return nil
}

// preempted is one run of irqswitchdx: its ELF, what it printed and how
// it exited.
type preempted struct {
	elf, out string
	code     int
}

// checkPreempted holds irqswitchdx's runs on machine to what #1057's
// step 3 is for. Each run's first line says both contexts computed
// right across 600 switches; the lines after it are where each
// interrupt found the program (a "hit" a line), which the entry records
// and moves a tick further each time, under qemu's -icount (irqIcount),
// so that the places step across the code rather than fall where the
// host's timing puts them. The interrupts must have landed inside
// dx_cell_release, a cell's release, and inside dx_cbox_release, where
// a box released with a count left is pushed on the collector's roots:
// the windows the runtime keeps per context for. A run's places are one
// sample, fixed by the program's layout, that a change elsewhere moves
// (one run of the llvm leg on virt read 15, 19 and 24 at three commits,
// #2060); the runs start at different phases of the timer
// (irqPhases), and the union of their places, each an offset into the
// function, is held to the minimum. A build that masks interrupts
// across a window lands them at its edges only, a few places however
// many runs. The count of distinct places is logged per run and for
// the union.
func checkPreempted(t *testing.T, machine string, runs []preempted) {
	t.Helper()
	places := map[string]map[uint64]bool{"dx_cell_release": {}, "dx_cbox_release": {}}
	codes := map[string][]byte{}
	hits := make([]string, len(runs))
	for i, r := range runs {
		if !checkPreemptedRun(t, machine, i, r, places, codes, &hits[i]) {
			return
		}
		// One sample three times is no union: each run's phase must
		// move where its interrupts land (irqPhases).
		if i > 0 && hits[i] == hits[0] {
			t.Errorf("irqswitchdx on %s: run %d's interrupts landed exactly where run 0's did: its phase did not change", machine, i)
		}
	}
	for name, min := range map[string]int{"dx_cell_release": 16, "dx_cbox_release": 16} {
		t.Logf("irqswitchdx on %s: %d runs, %d distinct places in %s (%d bytes)", machine, len(runs), len(places[name]), name, len(codes[name]))
		if len(places[name]) < min {
			t.Errorf("irqswitchdx on %s: the interrupts of %d runs landed at %d places in %s, want %d at least: the switch is not shown in the middle of it", machine, len(runs), len(places[name]), name, min)
		}
	}
}

// checkPreemptedRun checks run i of irqswitchdx (checkPreempted), and
// adds the places its interrupts landed at in each window, as offsets
// from the window's start, to places, whose code it records in codes
// to hold every run's to the first's, and sets hits to the run's hit
// lines: false when the run did not print what it must.
func checkPreemptedRun(t *testing.T, machine string, i int, r preempted, places map[string]map[uint64]bool, codes map[string][]byte, hits *string) bool {
	t.Helper()
	lines := strings.Split(strings.TrimRight(r.out, "\n"), "\n")
	if r.code != 0 || len(lines) == 0 || lines[0] != preemptedWant {
		head := r.out
		if len(head) > 2000 {
			head = head[:2000]
		}
		t.Errorf("irqswitchdx on %s, run %d: exit %d\n%s\nwant exit 0 and %q first", machine, i, r.code, head, preemptedWant)
		return false
	}
	f, err := elf.Open(r.elf)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	windows := map[string][2]uint64{}
	for _, s := range syms {
		if s.Name == "dx_cell_release" || s.Name == "dx_cbox_release" {
			windows[s.Name] = [2]uint64{s.Value &^ 1, s.Value&^1 + s.Size}
		}
	}
	for name := range places {
		w, ok := windows[name]
		if !ok {
			t.Errorf("irqswitchdx on %s: no %s in the ELF", machine, name)
			return false
		}
		// The runs are one build with one data word changed
		// (irqPhases): a window's offsets are comparable only while each
		// run's is the same code, byte for byte.
		code := elfBytes(t, f, w)
		if first, seen := codes[name]; seen && !bytes.Equal(first, code) {
			at := 0
			for at < len(code) && at < len(first) && code[at] == first[at] {
				at++
			}
			t.Fatalf("irqswitchdx on %s: %s's code in run %d (%d bytes) is not the first run's (%d bytes): first difference at +%#x, % x against % x", machine, name, i, len(code), len(first), at, code[at:min(at+8, len(code))], first[at:min(at+8, len(first))])
		}
		codes[name] = code
	}
	// The collection runs with interrupts masked (deox_free.c,
	// DX_COLLECT_ENTER): no interrupt may land inside its walk, and
	// the run must have collected, so that none landing there means
	// something. dx_collect_cycles itself is left out: its first
	// instructions run before the mask.
	collector := map[string]bool{"dx_collect_cycles_masked": true, "dx_mark_gray": true, "dx_mark_gray_child": true,
		"dx_scan": true, "dx_scan_child": true, "dx_scan_black": true, "dx_scan_black_child": true,
		"dx_collect_white": true, "dx_collect_white_child": true, "dx_keep": true, "dx_keep_child": true}
	var walk [][2]uint64
	for _, s := range syms {
		if collector[s.Name] && s.Size > 0 {
			walk = append(walk, [2]uint64{s.Value &^ 1, s.Value&^1 + s.Size})
		}
	}
	if len(walk) == 0 {
		t.Errorf("irqswitchdx on %s: none of the collector's functions in the ELF", machine)
	}
	collected := -1
	if len(lines) > 1 {
		fmt.Sscanf(lines[1], "collected %d", &collected)
	}
	if collected <= 0 {
		t.Errorf("irqswitchdx on %s, run %d: %q, want the collector to have freed nodes", machine, i, lines[min(1, len(lines)-1)])
	}
	inWalk, walkPlaces := 0, map[uint64]bool{}
	own := map[string]map[uint64]bool{"dx_cell_release": {}, "dx_cbox_release": {}}
	n := 0
	var seq strings.Builder
	for _, l := range lines[1:] {
		var pc uint64
		if _, err := fmt.Sscanf(l, "hit %x", &pc); err != nil {
			continue
		}
		seq.WriteString(l)
		n++
		for name, w := range windows {
			if pc&^1 >= w[0] && pc&^1 < w[1] {
				own[name][pc&^1-w[0]] = true
				places[name][pc&^1-w[0]] = true
			}
		}
		for _, w := range walk {
			if pc&^1 >= w[0] && pc&^1 < w[1] {
				inWalk++
				walkPlaces[pc&^1] = true
			}
		}
	}
	*hits = seq.String()
	t.Logf("irqswitchdx on %s, run %d: %d interrupts; the collector freed %d nodes; %d interrupts inside its walk; %d places in dx_cell_release, %d in dx_cbox_release", machine, i, n, collected, inWalk, len(own["dx_cell_release"]), len(own["dx_cbox_release"]))
	if inWalk != 0 {
		t.Errorf("irqswitchdx on %s, run %d: %d interrupts landed inside the collector's walk, at %d places: the collection is not masked", machine, i, inWalk, len(walkPlaces))
	}
	return true
}

func TestCortexMBlink(t *testing.T) {
	for _, tool := range []string{"clang", "ld.lld", "qemu-system-arm"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	cache, dir := t.TempDir(), t.TempDir()
	blink, _ := filepath.Abs("testdata/freestanding/blink.dx")
	atomics, _ := filepath.Abs("testdata/freestanding/atomics.dx")
	fpu, _ := filepath.Abs("testdata/freestanding/fpu.dx")
	symConst, _ := filepath.Abs("testdata/freestanding/symconst.dx")
	asmSwitch, _ := filepath.Abs("testdata/asmswitch.dx")
	irqSwitch, _ := filepath.Abs("testdata/freestanding/irqswitch")
	switchSrc, _ := filepath.Abs("testdata/freestanding/switch.dx")
	switchPads, _ := filepath.Abs("testdata/freestanding/switchpads.dx")
	switchWords, _ := filepath.Abs("testdata/freestanding/switchwords.dx")
	switchScrub, _ := filepath.Abs("testdata/freestanding/switchscrub.dx")
	irqSwitchDx, _ := filepath.Abs("testdata/freestanding/irqswitchdx")
	irqSwitchFp, _ := filepath.Abs("testdata/freestanding/irqswitchfp")
	sharedGlobal, _ := filepath.Abs("testdata/freestanding/sharedglobal")
	scrubMark, _ := filepath.Abs("testdata/freestanding/scrubmark.dx")
	panicMask, _ := filepath.Abs("testdata/freestanding/panicmask")
	// Where each machine's core finds its vector table at reset (qemu's
	// model: INITSVTOR0 on the AN505, address 0 on the micro:bit).
	for core, vtor := range map[string]uint32{"cortexm33": 0x1000_0000, "cortexm0p": 0} {
		chip, err := board.Lookup(core)
		if err != nil {
			t.Fatal(err)
		}
		tg, err := target.Parse("none-" + core + "/arm")
		if err != nil {
			t.Fatal(err)
		}
		for _, backend := range []string{"c", "llvm"} {
			t.Run(core+"/"+backend, func(t *testing.T) {
				// build builds src as the board's firmware, checked against
				// its vector table; boot runs an ELF under qemu.
				build := func(src, name string) string {
					t.Helper()
					bin := filepath.Join(dir, core+"-"+backend+"-"+name+".elf")
					if out, errs, code := cli(t, cache, dir, "", "build", "-buildmode=firmware", "-backend="+backend, "-target", "none-"+core+"/arm", "-o", bin, src); code != 0 {
						t.Fatalf("deox build -buildmode=firmware %s: exit %d\n%s%s", name, code, out, errs)
					}
					f, err := elf.Open(bin)
					if err != nil {
						t.Fatal(err)
					}
					defer f.Close()
					// The vector table: the initial stack pointer, at the
					// top of the board's RAM, then the reset handler, a
					// Thumb address, which is the ELF's entry.
					vec := f.Section(".vectors")
					if vec == nil || vec.Addr != uint64(vtor) {
						t.Fatalf("no vector table at %#x: %v", vtor, vec)
					}
					words, err := vec.Data()
					if err != nil || len(words) < 8 {
						t.Fatalf("the vector table: %v", err)
					}
					sp, reset := binary.LittleEndian.Uint32(words), binary.LittleEndian.Uint32(words[4:])
					if ram := chip.Region("ram"); uint64(sp) != ram.End() {
						t.Errorf("the initial stack pointer is %#x, and ram ends at %#x", sp, ram.End())
					}
					if reset&1 == 0 || uint64(reset&^1) != f.Entry&^1 {
						t.Errorf("the reset vector is %#x, the entry %#x", reset, f.Entry)
					}
					return bin
				}
				boot := func(bin string, qemuArgs ...string) (string, int) {
					t.Helper()
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					defer cancel()
					cmd := exec.CommandContext(ctx, "qemu-system-arm", append([]string{"-M", chip.Machine, "-display", "none", "-serial", "none", "-monitor", "none",
						"-semihosting-config", "enable=on,target=native", "-kernel", bin}, qemuArgs...)...)
					cmd.Dir = dir
					out, err := cmd.CombinedOutput()
					code := 0
					if ee, ok := err.(*exec.ExitError); ok {
						code = ee.ExitCode()
					} else if err != nil {
						t.Fatalf("qemu-system-arm -M %s: %v\n%s", chip.Machine, err, out)
					}
					return string(out), code
				}
				run := func(src, name string, qemuArgs ...string) (string, int) {
					t.Helper()
					return boot(build(src, name), qemuArgs...)
				}
				if out, code := run(blink, "blink"); out != blinkWant || code != 1 {
					t.Errorf("blink.dx on %s: exit %d\n%s\nwant exit 1 and\n%s", chip.Machine, code, out, blinkWant)
				}
				// A deep recursion and a frame larger than the check's
				// margin: each ends in the overflow's panic with the stack
				// below it untouched (#2358). The micro:bit's frame is
				// larger than its whole stack.
				for _, name := range []string{"stackdeep", "stackbig"} {
					src, _ := filepath.Abs("testdata/freestanding/" + name + ".dx")
					if out, code := run(src, name); out != stackWant || code != 1 {
						t.Errorf("%s.dx on %s: exit %d\n%s\nwant exit 1 and\n%s", name, chip.Machine, code, out, stackWant)
					}
				}
				// Two contexts switched by the system timer through
				// PendSV, whose handlers are interrupt entries written in
				// assembly that the board's vector table names. It prints
				// no integer, so the M0+ runs it without libgcc.
				if out, code := run(irqSwitch, "irqswitch"); out != irqSwitchWant || code != 0 {
					t.Errorf("irqswitch on %s: exit %d\n%s\nwant exit 0 and\n%s", chip.Machine, code, out, irqSwitchWant)
				}
				if core == "cortexm0p" && freestandingLibgcc(tg) == "" {
					t.Skip("no arm-none-eabi-gcc for the M0+'s libgcc, which atomics.dx's digits and fpu.dx's soft floats need")
				}
				if out, code := run(atomics, "atomics"); out != atomicsWant || code != 0 {
					t.Errorf("atomics.dx on %s: exit %d\n%s\nwant exit 0 and\n%s", chip.Machine, code, out, atomicsWant)
				}
				if out, code := run(fpu, "fpu"); out != "fpu true true\n" || code != 0 {
					t.Errorf("fpu.dx on %s: exit %d\n%s\nwant exit 0 and fpu true true", chip.Machine, code, out)
				}
				// Functions written in assembly, in Thumb (docs/asm.md,
				// #963 step 5): one that calls a deox handler by its
				// symbol, and, where the core has the instructions of
				// the hosted program's arm blocks, two contexts switched
				// by one, on the core itself and not under an emulated
				// Linux.
				if out, code := run(symConst, "symconst"); out != symConstWant || code != 0 {
					t.Errorf("symconst.dx on %s: exit %d\n%s\nwant exit 0 and\n%s", chip.Machine, code, out, symConstWant)
				}
				if core == "cortexm33" {
					const want = "1000 switches each way, counter 3000, main total 499500, 1 2\n"
					if out, code := run(asmSwitch, "asmswitch"); out != want || code != 0 {
						t.Errorf("asmswitch.dx on %s: exit %d\n%s\nwant exit 0 and\n%s", chip.Machine, code, out, want)
					}
				}
				// Two contexts whose second is compiled deox code, on a
				// stack of the program's, on a board whose host sets the
				// stack limit at reset: what the runtime keeps for a
				// stack is switched with the registers
				// (runtime.dx_context_switch, #1057), or the second
				// context's first frame is "stack overflow". Then the
				// cleanups: a panic in main runs main's and not the
				// other context's, whose frame is live on its own stack.
				// On the M33: the micro:bit's 16 KiB of RAM has no room
				// for a second stack above the runtime's 8 KiB margin
				// and the board's own.
				if core == "cortexm33" {
					if out, code := run(switchSrc, "switch"); out != switchWant || code != 0 {
						t.Errorf("switch.dx on %s: exit %d\n%s\nwant exit 0 and\n%s", chip.Machine, code, out, switchWant)
					}
					if out, code := run(switchPads, "switchpads"); out != switchPadsWant || code != 1 {
						t.Errorf("switchpads.dx on %s: exit %d\n%s\nwant exit 1 and\n%s", chip.Machine, code, out, switchPadsWant)
					}
					// The secret scrub's mark is switched with the stack.
					if out, code := run(switchScrub, "switchscrub"); withoutDiag(out) != switchScrubWant || code != 0 {
						t.Errorf("switchscrub.dx on %s: exit %d\n%s\nwant exit 0 and\n%s", chip.Machine, code, out, switchScrubWant)
					}
				}
				if out, code := run(switchWords, "switchwords"); out != switchWordsWant || code != 1 {
					t.Errorf("switchwords.dx on %s: exit %d\n%s\nwant exit 1 and\n%s", chip.Machine, code, out, switchWordsWant)
				}
				if core == "cortexm33" {
					// A panic masks interrupts from its start: the timer
					// counts before it and not during its cleanup.
					const want = "ticks before the panic: true\nticks during the panic's cleanup: 0\npanic: integer overflow in +\n"
					if out, code := run(panicMask, "panicmask", "-icount", "shift=0"); out != want || code != 1 {
						t.Errorf("panicmask on %s: exit %d\n%s\nwant exit 1 and\n%s", chip.Machine, code, out, want)
					}
					var runs []preempted
					for _, bin := range irqPhases(t, build(irqSwitchDx, "irqswitchdx"), filepath.Join(irqSwitchDx, "tick_arm.dx")) {
						out, code := boot(bin, irqIcount...)
						runs = append(runs, preempted{bin, out, code})
					}
					checkPreempted(t, chip.Machine, runs)
					// The scrub's mark leaves dx_pads alone (#1629).
					if out, code := run(scrubMark, "scrubmark"); out != "ab\n" || code != 0 {
						t.Errorf("scrubmark.dx on %s: exit %d\n%s\nwant exit 0 and ab", chip.Machine, code, out)
					}
					// A package-level box both contexts copy keeps its
					// count: it is frozen at init (#1575, #1455).
					if out, code := run(sharedGlobal, "sharedglobal", "-icount", "shift=0"); out != sharedGlobalWant || code != 0 {
						t.Errorf("sharedglobal on %s: exit %d\n%s\nwant exit 0 and\n%s", chip.Machine, code, out, sharedGlobalWant)
					}
					// The freestanding runtime's allocations refused in
					// turn, and every one after (#1594): the program
					// panics "out of memory" and exits 1, never faults;
					// with none refused it ends as it does.
					// -DDX_TEST_ALLOC_FAIL=N is compiled in, one build
					// for each N, a fourth of them and the last.
					allocSrc, _ := filepath.Abs("testdata/allocfail/board.dx")
					for _, n := range []int{0, 3, 6, 9, 12, 15, 18, 21, 23, 1000} {
						bin := filepath.Join(dir, fmt.Sprintf("%s-%s-allocfail-%d.elf", core, backend, n))
						allocBuild(t, cache, dir, fmt.Sprintf("-DDX_TEST_ALLOC_FAIL=%d", n), "-buildmode=firmware", "-backend="+backend, "-target", "none-"+core+"/arm", "-o", bin, allocSrc)
						ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
						got, err := exec.CommandContext(ctx, "qemu-system-arm", "-M", chip.Machine, "-display", "none", "-serial", "none", "-monitor", "none",
							"-semihosting-config", "enable=on,target=native", "-kernel", bin, "-icount", "shift=0").CombinedOutput()
						cancel()
						code := 0
						if ee, ok := err.(*exec.ExitError); ok {
							code = ee.ExitCode()
						} else if err != nil {
							t.Fatal(err)
						}
						want, wantCode := "panic: out of memory\n", 1
						if n == 1000 {
							want, wantCode = "made boxes 190 1\n", 0
						}
						if !strings.Contains(string(got), want) || code != wantCode {
							t.Errorf("allocfail on %s, allocation %d on refused: exit %d\n%s\nwant exit %d and %q", chip.Machine, n, code, got, wantCode, want)
						}
					}
					// Both contexts compute in floats: the entry saves
					// s16 to s31 for code that used the FPU (#1057 step
					// 5, docs/asm.md).
					const fpWant = "switched true, both worked true, wrong answers 0\n"
					if out, code := run(irqSwitchFp, "irqswitchfp", "-icount", "shift=0"); out != fpWant || code != 0 {
						t.Errorf("irqswitchfp on %s: exit %d\n%s\nwant exit 0 and\n%s", chip.Machine, code, out, fpWant)
					}
					// And the same program with the saving taken out of
					// PendSV must go wrong: what shows that the sums are
					// in s16 to s31, which a compiler that put them
					// elsewhere would make the test above pass without.
					// The entry is std/runtime/switch's (#1455): the
					// program is built against a copy of std with the
					// saving cut from it, and a cache of its own.
					std := filepath.Join(dir, core+"-"+backend+"-std-bare")
					copyTree(t, filepath.Join("..", "..", "std"), std)
					entry := filepath.Join(std, "runtime", "switch", "entry_none_arm.dx")
					text, err := os.ReadFile(entry)
					if err != nil {
						t.Fatal(err)
					}
					// On the process stack since #2447, through r0: vstmdb and vldmia.
					cut := regexp.MustCompile(`(?m)^\s*"tst lr, #0x10"\n\s*"it eq"\n\s*"v(push|pop|stmdb|ldmia)eq (r0!, )?\{\{s16-s31\}\}"\n`)
					if n := len(cut.FindAllIndex(text, -1)); n != 2 {
						t.Fatalf("std/runtime/switch's entry has %d of the saving's two places, want 2", n)
					}
					if err := os.WriteFile(entry, cut.ReplaceAll(text, nil), 0o644); err != nil {
						t.Fatal(err)
					}
					t.Setenv("DEOX_STD", std)
					saved := cache
					cache = t.TempDir()
					out, code := run(irqSwitchFp, "irqswitchfp-bare", "-icount", "shift=0")
					cache = saved
					m := regexp.MustCompile(`wrong answers (\d+)`).FindStringSubmatch(out)
					if code != 0 || m == nil || m[1] == "0" {
						t.Errorf("irqswitchfp with no saving in PendSV on %s: exit %d\n%s\nwant wrong answers: the sums are not where the test means them to be", chip.Machine, code, out)
					}
				}
			})
		}
	}
}

// TestRV32VirtBlink runs the ESP32-C3's firmware path on an emulated
// machine: blink.dx and atomics.dx, built by both backends for
// none-esp32c3/riscv32, linked under the C3's script with the C3's board
// host, its figures those of qemu's riscv32 virt machine (board.Virt:
// a 16550 for the UART, SiFive's test device to end it), and run by
// qemu-system-riscv32 on a CPU without the A extension. The entry sets
// the stack and zeroes .bss in machine mode, and the runtime's atomics
// take its own critical section, mstatus.MIE, which user-mode qemu
// never runs. blink.dx's panic must reach the UART and end the machine
// with status 1; atomics.dx must print what a hosted build does and end
// it with 0 (docs/microcontrollers.md, step 4).
func TestRV32VirtBlink(t *testing.T) {
	for _, tool := range []string{"clang", "ld.lld", "qemu-system-riscv32"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	tg, err := target.Parse("none-esp32c3/riscv32")
	if err != nil {
		t.Fatal(err)
	}
	chip := board.Virt()
	cache, dir := t.TempDir(), t.TempDir()
	script, hostC, host := filepath.Join(dir, "virt.ld"), filepath.Join(dir, "virt.c"), filepath.Join(dir, "virt.o")
	if err := os.WriteFile(script, []byte(chip.Script()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hostC, []byte(chip.Host()), 0o644); err != nil {
		t.Fatal(err)
	}
	args := append(append([]string{"--target=" + tg.Triple()}, target.FreeArchFlags(tg)...),
		"-std=gnu11", "-O2", "-ffreestanding", "-nostdlib", "-fno-stack-protector", "-ffunction-sections", "-fdata-sections", "-c", hostC, "-o", host)
	if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
		t.Skipf("this clang does not build for riscv32: %v\n%s", err, out)
	}
	libgcc := freestandingLibgcc(tg)
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			t.Setenv("DEOX_CFLAGS", "-ffunction-sections -fdata-sections")
			// build builds and links a program of testdata/freestanding;
			// boot runs an ELF under qemu.
			build := func(name string) string {
				t.Helper()
				src, _ := filepath.Abs("testdata/freestanding/" + name + ".dx")
				if _, err := os.Stat(src); err != nil {
					src = strings.TrimSuffix(src, ".dx") // a package
				}
				obj, bin := filepath.Join(dir, backend+"-"+name+".o"), filepath.Join(dir, backend+"-"+name+".elf")
				if out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", tg.String(), "-o", obj, src); code != 0 {
					t.Fatalf("deox build %s: exit %d\n%s%s", name, code, out, errs)
				}
				link := []string{"-static", "--gc-sections", "-T", script, "-o", bin, host, obj}
				if libgcc != "" {
					link = append(link, libgcc)
				}
				if out, err := exec.Command("ld.lld", link...).CombinedOutput(); err != nil {
					if libgcc == "" && strings.Contains(string(out), "undefined symbol: __") {
						t.Skipf("no riscv64-unknown-elf-gcc for the libgcc this link needs:\n%s", out)
					}
					t.Fatalf("linking %s: %v\n%s", name, err, out)
				}
				return bin
			}
			boot := func(bin string, qemuArgs ...string) (string, int) {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				cmd := exec.CommandContext(ctx, "qemu-system-riscv32", append([]string{"-M", chip.Machine, "-cpu", "rv32,a=false,zawrs=false", "-bios", "none",
					"-display", "none", "-serial", "stdio", "-monitor", "none", "-kernel", bin}, qemuArgs...)...)
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				code := 0
				if ee, ok := err.(*exec.ExitError); ok {
					code = ee.ExitCode()
				} else if err != nil {
					t.Fatalf("qemu-system-riscv32 -M %s: %v\n%s", chip.Machine, err, out)
				}
				return string(out), code
			}
			run := func(name string, qemuArgs ...string) (string, int) {
				t.Helper()
				return boot(build(name), qemuArgs...)
			}
			if out, code := run("blink"); out != blinkWant || code != 1 {
				t.Errorf("blink.dx on virt: exit %d\n%s\nwant exit 1 and\n%s", code, out, blinkWant)
			}
			for _, name := range []string{"stackdeep", "stackbig"} {
				if out, code := run(name); out != stackWant || code != 1 {
					t.Errorf("%s.dx on virt: exit %d\n%s\nwant exit 1 and\n%s", name, code, out, stackWant)
				}
			}
			if out, code := run("atomics"); out != atomicsWant || code != 0 {
				t.Errorf("atomics.dx on virt: exit %d\n%s\nwant exit 0 and\n%s", code, out, atomicsWant)
			}
			// A function written in assembly that calls a deox handler
			// by its symbol, in machine mode (docs/asm.md, #963 step 5).
			if out, code := run("symconst"); out != symConstWant || code != 0 {
				t.Errorf("symconst.dx on virt: exit %d\n%s\nwant exit 0 and\n%s", code, out, symConstWant)
			}
			// Two contexts switched by the machine timer's interrupt,
			// whose entry is written in assembly.
			if out, code := run("irqswitch"); out != irqSwitchWant || code != 0 {
				t.Errorf("irqswitch on virt: exit %d\n%s\nwant exit 0 and\n%s", code, out, irqSwitchWant)
			}
			// Two contexts whose second is compiled deox code, and a
			// panic's cleanups with two, on a host that sets the stack
			// limit (TestCortexMBlink says why).
			if out, code := run("switch"); out != switchWant || code != 0 {
				t.Errorf("switch.dx on virt: exit %d\n%s\nwant exit 0 and\n%s", code, out, switchWant)
			}
			if out, code := run("switchpads"); out != switchPadsWant || code != 1 {
				t.Errorf("switchpads.dx on virt: exit %d\n%s\nwant exit 1 and\n%s", code, out, switchPadsWant)
			}
			if out, code := run("switchwords"); out != switchWordsWant || code != 1 {
				t.Errorf("switchwords.dx on virt: exit %d\n%s\nwant exit 1 and\n%s", code, out, switchWordsWant)
			}
			if out, code := run("switchscrub"); withoutDiag(out) != switchScrubWant || code != 0 {
				t.Errorf("switchscrub.dx on virt: exit %d\n%s\nwant exit 0 and\n%s", code, out, switchScrubWant)
			}
			// A body that holds a secret lowers the scrub's mark, which
			// must not reach the word after it, dx_pads (#1629).
			if out, code := run("scrubmark"); out != "ab\n" || code != 0 {
				t.Errorf("scrubmark.dx on virt: exit %d\n%s\nwant exit 0 and ab", code, out)
			}
			var runs []preempted
			tickSrc, _ := filepath.Abs("testdata/freestanding/irqswitchdx/tick_riscv32.dx")
			for _, bin := range irqPhases(t, build("irqswitchdx"), tickSrc) {
				out, code := boot(bin, irqIcount...)
				runs = append(runs, preempted{bin, out, code})
			}
			checkPreempted(t, chip.Machine, runs)
			// A package-level box both contexts copy keeps its
			// count: it is frozen at init (#1575, #1455).
			if out, code := run("sharedglobal", "-icount", "shift=0"); out != sharedGlobalWant || code != 0 {
				t.Errorf("sharedglobal on virt: exit %d\n%s\nwant exit 0 and\n%s", code, out, sharedGlobalWant)
			}
		})
	}
}

// TestESP32Link links atomics.dx as firmware for each ESP32 chip that
// has a board (internal/board), under both backends, and holds the ELF
// to the chip's memory as its reference manual gives it, not as the
// board's script chose to use it: every allocated section inside one
// region of the manual, the entry in SRAM on the instruction bus, and
// the SRAM that iram takes through the instruction bus apart from what
// dram takes through the data bus. Nothing here runs the firmware:
// upstream qemu has no ESP32 machine, and that waits for a board
// (docs/microcontrollers.md, step 4).
func TestESP32Link(t *testing.T) {
	for _, tool := range []string{"clang", "ld.lld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	type span struct{ lo, hi uint64 } // hi excluded
	// ESP32-C3 Technical Reference Manual, version 1.4: Internal SRAM 1
	// on each bus (Table 3.3-1), and flash through the cache on each
	// bus (Table 3.3-2).
	manual := map[string]struct {
		iram, dram, irom, drom span
	}{
		"esp32c3": {span{0x4038_0000, 0x403E_0000}, span{0x3FC8_0000, 0x3FCE_0000}, span{0x4200_0000, 0x4280_0000}, span{0x3C00_0000, 0x3C80_0000}},
	}
	cache, dir := t.TempDir(), t.TempDir()
	src, _ := filepath.Abs("testdata/freestanding/atomics.dx")
	for chip, m := range manual {
		for _, backend := range []string{"c", "llvm"} {
			t.Run(chip+"/"+backend, func(t *testing.T) {
				bin := filepath.Join(dir, chip+"-"+backend+".elf")
				if out, errs, code := cli(t, cache, dir, "", "build", "-buildmode=firmware", "-backend="+backend, "-target", "none-"+chip+"/riscv32", "-o", bin, src); code != 0 {
					t.Fatalf("deox build -buildmode=firmware: exit %d\n%s%s", code, out, errs)
				}
				f, err := elf.Open(bin)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if f.Machine != elf.EM_RISCV || f.Class != elf.ELFCLASS32 || f.Type != elf.ET_EXEC {
					t.Errorf("not a 32-bit RISC-V executable: %v %v %v", f.Machine, f.Class, f.Type)
				}
				in := func(lo, hi uint64, s span) bool { return lo >= s.lo && hi <= s.hi }
				// The SRAM iram uses, as data-bus addresses, against dram's.
				var iramLo, iramHi, dramLo, dramHi uint64 = ^uint64(0), 0, ^uint64(0), 0
				for _, sec := range f.Sections {
					if sec.Flags&elf.SHF_ALLOC == 0 || sec.Size == 0 {
						continue
					}
					lo, hi := sec.Addr, sec.Addr+sec.Size
					switch {
					case in(lo, hi, m.iram):
						iramLo, iramHi = min(iramLo, lo), max(iramHi, hi)
					case in(lo, hi, m.dram):
						dramLo, dramHi = min(dramLo, lo), max(dramHi, hi)
					case in(lo, hi, m.irom) && sec.Flags&elf.SHF_WRITE == 0:
					case in(lo, hi, m.drom) && sec.Flags&(elf.SHF_WRITE|elf.SHF_EXECINSTR) == 0:
					default:
						t.Errorf("%s at %#x to %#x is in no region of the manual where it may be", sec.Name, lo, hi)
					}
				}
				if !in(f.Entry, f.Entry+4, m.iram) {
					t.Errorf("the entry %#x is not in SRAM on the instruction bus", f.Entry)
				}
				syms, err := f.Symbols()
				if err != nil {
					t.Fatal(err)
				}
				for _, sym := range syms {
					if sym.Name == "_stack_top" {
						dramHi = max(dramHi, sym.Value)
						if !in(sym.Value-1, sym.Value, m.dram) {
							t.Errorf("the stack's top %#x is not in SRAM on the data bus", sym.Value)
						}
					}
				}
				alias := iramLo - m.iram.lo + m.dram.lo
				if iramHi > iramLo && dramHi > dramLo && alias < dramHi && alias+(iramHi-iramLo) > dramLo {
					t.Errorf("iram (%#x to %#x) and dram (%#x to %#x) use the same SRAM", iramLo, iramHi, dramLo, dramHi)
				}
				// The app image beside it, for the chip (esptool's
				// IMAGE_CHIP_ID: 5 for the C3), entering where the ELF
				// does, its app descriptor first in its first segment.
				// internal/espimage holds its bytes to esptool's.
				img, err := os.ReadFile(strings.TrimSuffix(bin, ".elf") + ".bin")
				if err != nil {
					t.Fatal(err)
				}
				im, err := espimage.Parse(img)
				if err != nil {
					t.Fatal(err)
				}
				if im.ChipID != 5 || im.Entry != uint32(f.Entry) || !im.Digest {
					t.Errorf("the image's header: chip %d, entry %#x, hash %v", im.ChipID, im.Entry, im.Digest)
				}
				if s := im.Segments[0]; !in(uint64(s.Addr), uint64(s.Addr)+4, m.drom) || len(s.Data) < 4 || binary.LittleEndian.Uint32(s.Data) != 0xABCD5432 {
					t.Errorf("the image's first segment, at %#x, does not start with the app descriptor", s.Addr)
				}
			})
		}
	}
	t.Run("refused", func(t *testing.T) {
		if _, errs, code := cli(t, cache, dir, "", "build", "-buildmode=firmware", "-target", "none/riscv32", "-o", filepath.Join(dir, "x.elf"), src); code != 2 || !strings.Contains(errs, "build for a chip") {
			t.Errorf("-buildmode=firmware for none/riscv32: exit %d\n%s", code, errs)
		}
		if _, errs, code := cli(t, cache, dir, "", "build", "-buildmode=firmware", "-target", "none-esp32c3/riscv32", "-o", filepath.Join(dir, "x.bin"), src); code == 0 || !strings.Contains(errs, "names the image") {
			t.Errorf("-buildmode=firmware -o x.bin: exit %d\n%s", code, errs)
		}
		// The C6 and H2 have targets but no board until their manuals
		// are read (docs/microcontrollers.md, step 4).
		for _, chip := range []string{"esp32c6", "esp32h2"} {
			if _, errs, code := cli(t, cache, dir, "", "build", "-buildmode=firmware", "-target", "none-"+chip+"/riscv32", "-o", filepath.Join(dir, "x.elf"), src); code == 0 || !strings.Contains(errs, "no firmware for") {
				t.Errorf("-buildmode=firmware for %s: exit %d\n%s", chip, code, errs)
			}
		}
	})
}

// wasmBackends are the backends that build for wasi/wasm32: the LLVM
// backend's IR takes the target's pointer width (docs/targets.md,
// #462 step 1).
var wasmBackends = []string{"c", "llvm"}

// TestWasm builds the freestanding program for wasi/wasm32 and runs it
// under wasmtime: it prints what it prints everywhere, and its panic
// says the same and ends in a trap, as a hosted panic ends in an abort.
func TestWasm(t *testing.T) {
	wasmReady(t)
	for _, backend := range wasmBackends {
		t.Run(backend, func(t *testing.T) { testWasm(t, backend) })
	}
}

func testWasm(t *testing.T, backend string) {
	for _, debug := range []bool{false, true} {
		t.Run(map[bool]string{false: "release", true: "debug"}[debug], func(t *testing.T) { testWasmProg(t, backend, debug) })
	}
}

// testWasmProg is TestWasm for one backend, built with -g or without.
func testWasmProg(t *testing.T, backend string, debug bool) {
	cache, dir := t.TempDir(), t.TempDir()
	prog, _ := filepath.Abs("testdata/freestanding/prog.dx")
	mod := filepath.Join(dir, "prog.wasm")
	args := []string{"build", "-backend=" + backend, "-target", "wasi/wasm32", "-o", mod}
	if debug {
		args = append(args, "-g")
	}
	if out, errs, code := cli(t, cache, dir, "", append(args, prog)...); code != 0 {
		t.Fatalf("deox build -target wasi/wasm32: exit %d\n%s%s", code, out, errs)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("wasmtime", "run", mod)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() == 0 {
		t.Errorf("the panic did not end the program: %v", err)
	}
	// No host.c here: nothing calls on_tick, and the panic goes to stderr.
	want := strings.TrimPrefix(freeWant, "irq 78\n")
	want = strings.TrimSuffix(want, "host: panic: integer overflow in +\n")
	if stdout.String() != want {
		t.Errorf("the program printed:\n%s\nwant:\n%s", stdout.String(), want)
	}
	if !strings.HasPrefix(stderr.String(), "panic: integer overflow in +\n") {
		t.Errorf("the panic said:\n%s", stderr.String())
	}
}

// TestWasmEndCollect: a WebAssembly task's end, and main's, collect
// until no cycle is left, each task's own roots, and a group or scope
// counts its task out only after (#2047, as #2045 for a hosted build).
// The programs are cycledrop's that need no runtime package, and
// wasmend/taskend.dx, cycledrop's taskend.dx without live_boxes, which
// a wasm build has not.
func TestWasmEndCollect(t *testing.T) {
	wasmReady(t)
	for _, backend := range wasmBackends {
		t.Run(backend, func(t *testing.T) {
			cache, dir := t.TempDir(), t.TempDir()
			for _, c := range []struct{ src, out, panic string }{
				{"wasmend/taskend.dx", wasmTaskEndOut, ""},
				{"cycledrop/taskstart.dx", taskStartOut, ""},
				{"cycledrop/endnotrap.dx", "drop 999\ndrop 1000\nwaited\n", ""},
				{"cycledrop/endtrap.dx", "drop 998\ndrop 999\ndrop 1000\n", "panic: a task's end: its destructors kept closing cycles after 1000 collections\n"},
				// A drop that panics mid-release: the unwind drops what the
				// release had queued and clears the slot (#2101).
				{"wasmend/cellunwind.dx", "keep 100 of 100; the panicking chain 24 of 50\n", "panic: an item's drop panics\n"},
				{"wasmend/cellqueued.dx", "keep 100 of 100; the panicking chain 48 of 50\n", "panic: an item's drop panics\n"},
			} {
				src, _ := filepath.Abs(filepath.Join("testdata", c.src))
				mod := filepath.Join(dir, strings.ReplaceAll(c.src, "/", "-")+".wasm")
				if out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", mod, src); code != 0 {
					t.Fatalf("deox build -target wasi/wasm32 %s: exit %d\n%s%s", c.src, code, out, errs)
				}
				var stdout, stderr bytes.Buffer
				cmd := exec.Command("wasmtime", "run", mod)
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				if c.panic != "" {
					if err == nil || !strings.HasPrefix(stderr.String(), c.panic) {
						t.Errorf("%s: want the panic %q, got %v:\n%s", c.src, c.panic, err, stderr.String())
					}
				} else if err != nil {
					t.Errorf("%s: %v\n%s", c.src, err, stderr.String())
				}
				if stdout.String() != c.out {
					t.Errorf("%s printed:\n%s\nwant:\n%s", c.src, stdout.String(), c.out)
				}
			}
		})
	}
}

// wasmTaskEndOut is what testdata/wasmend/taskend.dx prints, under
// wasmtime and in a page (TestWebJSPI).
const wasmTaskEndOut = "drop group 1\ndrop group 2\ndrop group 3\ngroup waited\ndrop scope 1\ndrop scope 2\ndrop scope 3\nscope waited\ntask holds capture\ndrop capture 1\ndrop capture 2\ndrop capture 3\ncapture waited\nmain returns\ndrop main 1\ndrop main 2\ndrop main 3\n"

// TestWasmTests runs a package's tests under wasmtime: one that passes,
// one that fails, each reported as the hosted tests are; and two of the
// standard library's packages, which pass.
func TestWasmTests(t *testing.T) {
	wasmReady(t)
	for _, backend := range wasmBackends {
		t.Run(backend, func(t *testing.T) { testWasmTests(t, backend) })
	}
}

func testWasmTests(t *testing.T, backend string) {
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
	out, errs, code := cli(t, cache, dir, "", "test", "-backend="+backend, "-target", "wasi/wasm32", "p")
	if code != 1 || !strings.Contains(out, "ok   doubles") || !strings.Contains(out, "FAIL fails") ||
		!strings.Contains(out, "twice one is not three") || !strings.Contains(out, "FAIL: 1 passed, 1 failed") {
		t.Errorf("deox test -target wasi/wasm32: exit %d\n%s%s", code, out, errs)
	}
	// Two packages of the standard library: stats calls through
	// interfaces' tables, json through maps and closures.
	for _, p := range []string{"stats", "encoding/json"} {
		std, _ := filepath.Abs(filepath.Join("..", "..", "std", p))
		if out, errs, code := cli(t, cache, dir, "", "test", "-backend="+backend, "-target", "wasi/wasm32", std); code != 0 || !strings.Contains(out, "ok: ") {
			t.Errorf("deox test -target wasi/wasm32 std/%s: exit %d\n%s%s", p, code, out, errs)
		}
	}
}

// TestWasmSim runs the simulator under wasmtime (docs/simulation.md,
// step 8): the lost update between two atomic operations of
// internal/testrun/testdata/atomicrace passes without -sched and is
// found under one of the seeds 1 to 200, whose rerun names the target;
// std/time's tests pass under three seeds on the virtual clock; and
// strict, which watches foreign calls, is refused.
func TestWasmSim(t *testing.T) {
	wasmReady(t)
	cache, dir := t.TempDir(), t.TempDir()
	race, _ := filepath.Abs("../../internal/testrun/testdata/atomicrace")
	std, _ := filepath.Abs("../../std")
	if out, errs, code := cli(t, cache, dir, "", "test", "-target", "wasi/wasm32", race); code != 0 || !strings.Contains(out, "ok   keeps_every_increment") {
		t.Errorf("without -sched: exit %d\n%s%s", code, out, errs)
	}
	out, errs, code := cli(t, cache, dir, "", "test", "-target", "wasi/wasm32", "-sched=seeds:200", race)
	m := regexp.MustCompile(`(?m)^FAIL keeps_every_increment \(seed ([0-9]+) of 200, `).FindStringSubmatch(out)
	if code != 1 || m == nil || !strings.Contains(out, "panic: assertion failed: two tasks of fifty increments left ") ||
		!strings.Contains(out, "rerun: deox test -sched=seed:"+m[1]+" -target wasi/wasm32 "+race+"\n") {
		t.Errorf("-sched=seeds:200: exit %d\n%s%s", code, out, errs)
	}
	if out, errs, code := cli(t, cache, dir, "", "test", "-target", "wasi/wasm32", "-sched=seeds:3", filepath.Join(std, "time")); code != 0 || !strings.Contains(out, "ok: ") {
		t.Errorf("std/time under -sched=seeds:3: exit %d\n%s%s", code, out, errs)
	}
	if _, errs, code := cli(t, cache, dir, "", "test", "-target", "wasi/wasm32", "-sched=strict", race); code == 0 || !strings.Contains(errs, "-sched=strict watches a native run's foreign calls") {
		t.Errorf("-sched=strict under wasi/wasm32: exit %d\n%s", code, errs)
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
	for _, backend := range wasmBackends {
		t.Run(backend, func(t *testing.T) { testWasmExamples(t, backend) })
	}
}

func testWasmExamples(t *testing.T, backend string) {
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
		if out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", mod, src); code != 0 {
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
	for _, backend := range wasmBackends {
		t.Run(backend, func(t *testing.T) { testWasmSystem(t, backend) })
	}
}

func testWasmSystem(t *testing.T, backend string) {
	cache, dir := t.TempDir(), t.TempDir()
	src := filepath.Join(dir, "sys.dx")
	text := `import "os"
import "crypto/rand"
import "time"

fn main() {
    let start = time.now()
    time.sleep(time.milliseconds(20))
    let slept = time.since(start) >= time.milliseconds(20)
    let a = rand.bytes(16)
    let b = rand.bytes(16)
    println(f"args={os.args().len()} first={os.args()[1]} env={os.env("DEOX_WASI_TEST") or "none"}")
    println(f"slept={slept} year_ok={time.now_utc().year >= 2024} random={a.len() == 16 && a != b}")
    match os.read_file("/nowhere/at/all") {
        Ok(_)  => println("read a file that is not there")
        Err(e) => println(f"missing: {e.message()}")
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

// TestWasmTasks runs programs with tasks under wasmtime: pipe's
// selftest prints what it prints natively, wordcount counts the same
// files (in the order its tasks finish), and a program that spawns,
// sends and receives on buffered and unbuffered channels, selects,
// sleeps, locks and waits, then panics in a task, does all of it on
// one thread; a deadlock is said to be one.
// TestParkDropNative runs testdata/parkdrop.dx natively on 4 and on 32
// workers, under both backends, plainly and under ThreadSanitizer: a
// drop that parks while drops wait on the list comes back, on another
// thread as it may, with the list's first jobs where the drop that
// drains it left them, on its task's stack (#1677). TestWasmTasks runs
// it under Asyncify.
func TestParkDropNative(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program four times")
	}
	std, _ := filepath.Abs(filepath.Join("..", "..", "std"))
	src, _ := filepath.Abs(filepath.Join("testdata", "parkdrop.dx"))
	dir := t.TempDir()
	for _, backend := range []string{"c", "llvm"} {
		if backend == "llvm" {
			if _, err := exec.LookPath("clang"); err != nil {
				continue
			}
		}
		for _, cflags := range []string{"", "-fsanitize=thread -g"} {
			name := backend
			if cflags != "" {
				if runtime.GOOS != "linux" {
					continue
				}
				name += "/tsan"
			}
			t.Run(name, func(t *testing.T) {
				bin := filepath.Join(dir, strings.ReplaceAll(name, "/", "-"))
				cmd := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS="+cflags)
				if out, err := cmd.CombinedOutput(); err != nil {
					if cflags != "" && (strings.Contains(string(out), "tsan") || strings.Contains(string(out), "sanitize")) {
						t.Skipf("this C compiler has no ThreadSanitizer to link:\n%s", out)
					}
					t.Fatalf("build: %v\n%s", err, out)
				}
				for _, workers := range []string{"4", "32"} {
					run := exec.Command(bin)
					run.Env = append(os.Environ(), "DEOX_WORKERS="+workers)
					out, err := run.CombinedOutput()
					if err != nil || string(out) != "18000 items dropped, 12 parks came back\n" {
						t.Errorf("on %s workers: %v\n%s", workers, err, out)
					}
				}
			})
		}
	}
}

func TestWasmTasks(t *testing.T) {
	wasmReady(t)
	for _, backend := range wasmBackends {
		t.Run(backend, func(t *testing.T) { testWasmTasks(t, backend) })
	}
}

func testWasmTasks(t *testing.T, backend string) {
	if _, err := exec.LookPath("wasm-opt"); err != nil {
		t.Skip("no binaryen, for Asyncify")
	}
	cache, dir := t.TempDir(), t.TempDir()
	build := func(src, name string) string {
		t.Helper()
		mod := filepath.Join(dir, name+".wasm")
		if out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "wasi/wasm32", "-o", mod, src); code != 0 {
			t.Fatalf("deox build -target wasi/wasm32 %s: exit %d\n%s%s", name, code, out, errs)
		}
		return mod
	}
	examples, _ := filepath.Abs(filepath.Join("..", "..", "examples"))
	t.Run("pipe", func(t *testing.T) {
		src := filepath.Join(examples, "pipe.dx")
		want, errs, code := cli(t, cache, dir, "", "run", src, "selftest")
		if code != 0 {
			t.Fatalf("deox run pipe selftest: exit %d\n%s", code, errs)
		}
		got, err := exec.Command("wasmtime", "run", build(src, "pipe"), "selftest").CombinedOutput()
		if err != nil || string(got) != want {
			t.Errorf("pipe selftest under wasmtime: %v\n%s\nwant:\n%s", err, got, want)
		}
	})
	t.Run("wordcount", func(t *testing.T) {
		src := filepath.Join(examples, "wordcount.dx")
		files := []string{"diff.dx", "md.dx", "csv.dx", "lisp.dx"}
		cmd := exec.Command(driver(t), append([]string{"run", src}, files...)...)
		cmd.Dir = examples
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache)
		want, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		w := exec.Command("wasmtime", append([]string{"run", "--dir=" + examples + "::.", build(src, "wordcount")}, files...)...)
		got, err := w.Output()
		if err != nil {
			t.Fatalf("wordcount under wasmtime: %v", err)
		}
		sorted := func(b []byte) string {
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			sort.Strings(lines)
			return strings.Join(lines, "\n")
		}
		if sorted(got) != sorted(want) {
			t.Errorf("wordcount under wasmtime:\n%s\nwant (in any order):\n%s", got, want)
		}
	})
	// A drop that parks while drops wait on the list (#1677): the list's
	// first jobs are on the stack of the drop that drains it, which
	// Asyncify unwinds and rewinds and the scheduler keeps the task's.
	t.Run("parkdrop", func(t *testing.T) {
		src, _ := filepath.Abs(filepath.Join("testdata", "parkdrop.dx"))
		const want = "18000 items dropped, 12 parks came back\n"
		got, err := exec.Command("wasmtime", "run", build(src, "parkdrop")).CombinedOutput()
		if err != nil || string(got) != want {
			t.Errorf("parkdrop under wasmtime: %v\n%s\nwant:\n%s", err, got, want)
		}
	})
	t.Run("everything", func(t *testing.T) {
		src := filepath.Join(dir, "tasks.dx")
		text := `import "sync"
import "task"
import "time"

fn main() {
    let tasks = task.group()
    // An unbuffered channel: each send waits for its receiver.
    let c = chan int()
    let tx = c
    tasks.start(fn() {
        for i in 0..5 { tx <- i * i }
        close(tx)
    })
    let mut sum = 0
    loop {
        let v = <-c or break
        sum += v
    }
    // Workers through a buffered channel, a wait group and a mutex.
    let total = sync.mutex(0)
    let done = sync.wait_group()
    let jobs = chan int(4)
    for w in 0..3 {
        done.add(1)
        let rx = jobs
        let t = total.copy()
        let d = done.copy()
        tasks.start(fn() {
            loop {
                let j = <-rx or break
                time.sleep(time.milliseconds(1))
                t.lock(fn(n) { n += j })
            }
            d.done()
        })
    }
    for j in 1..21 { jobs <- j }
    close(jobs)
    done.wait()
    // A select with a timer.
    let quiet = chan int()
    let timeout = time.after(time.milliseconds(20))
    let mut timed_out = false
    select {
        v = <-quiet => { discard v }
        <-timeout => timed_out = true
    }
    println(f"sum={sum} total={total.get(fn(n) => n)} timed_out={timed_out}")
    let boom = chan ()()
    let b = boom
    tasks.start(fn() {
        let xs = [1, 2, 3]
        let i: int = 7
        println(f"{xs[i]}")
        b <- ()
    })
    discard <-boom
}
`
		if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("wasmtime", "run", build(src, "tasks")).CombinedOutput()
		if err == nil || !strings.HasPrefix(string(out), "sum=30 total=210 timed_out=true\npanic: index out of range") {
			t.Errorf("under wasmtime: %v\n%s", err, out)
		}
		dead := filepath.Join(dir, "dead.dx")
		if err := os.WriteFile(dead, []byte("fn main() {\n    let c = chan int()\n    discard <-c\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err = exec.Command("wasmtime", "run", build(dead, "dead")).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "panic: every task is waiting, and nothing can wake one: a deadlock") {
			t.Errorf("a deadlock under wasmtime: %v\n%s", err, out)
		}
	})
}

// qemuUser is qemu's user-mode emulator of a CPU, or Debian's static
// one, or "".
func qemuUser(cpu string) string {
	for _, name := range []string{"qemu-" + cpu + "-static", "qemu-" + cpu} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// TestLoop32 puts a number on the size model of the 32-bit targets
// (docs/targets.md, step 7): a sum over a slice indexed by a size,
// 64 bits there as everywhere, against the same loop counted in u32,
// built for none/arm and none/riscv32. It logs how many instructions
// each function is, with llvm-objdump, and fails only where a build
// does.
func TestLoop32(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang")
	}
	// What joins the objects of another architecture (deox build
	// -target none/...), which Apple's toolchain does not have.
	if _, err := exec.LookPath("ld.lld"); err != nil {
		t.Skip("no ld.lld")
	}
	cache, dir := t.TempDir(), t.TempDir()
	src, _ := filepath.Abs("testdata/freestanding/loop32.dx")
	for _, arch := range []string{"arm", "riscv32"} {
		free := target.Target{OS: "none", Arch: arch}
		probe := exec.Command("clang", "--target="+free.Triple(), "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-")
		probe.Stdin = strings.NewReader("int x;\n")
		if probe.Run() != nil {
			t.Logf("this clang has no backend for %s", arch)
			continue
		}
		obj := filepath.Join(dir, arch+".o")
		if out, errs, code := cli(t, cache, dir, "", "build", "-target", "none/"+arch, "-o", obj, src); code != 0 {
			t.Fatalf("deox build -target none/%s: exit %d\n%s%s", arch, code, out, errs)
		}
		for _, fn := range []string{"sum_size", "sum_u32"} {
			out, err := exec.Command(cmp.Or(llvmObjdump(), "llvm-objdump"), "-d", "--no-show-raw-insn", "--disassemble-symbols="+fn, obj).Output()
			if err != nil {
				t.Logf("no llvm-objdump to count %s's instructions: %v", fn, err)
				break
			}
			n := 0
			for _, line := range strings.Split(string(out), "\n") {
				if f := strings.Fields(line); len(f) > 1 && strings.HasSuffix(f[0], ":") && !strings.HasPrefix(f[0], "0000") {
					n++
				}
			}
			t.Logf("none/%s %s: %d instructions", arch, fn, n)
		}
	}
}

// TestSwitchOtherArch: std/runtime/switch has entries for arm and
// riscv32 alone (#1455), and no file for another architecture, as a
// std package builds on a target or is refused there whole
// (TestStdSortsForNone): a program that imports it, built for another
// freestanding architecture, stops when it is checked, not when it is
// linked.
func TestSwitchOtherArch(t *testing.T) {
	dir := t.TempDir()
	src := "import \"ffi\"\nimport \"runtime/switch\"\n\n@align(16) let mut stack: [4096]u32 = [4096]u32{}\n\nfn worker() {\n    loop { }\n}\n\nfn main() {\n    unsafe { discard switch.start(ffi.address(&stack[0]), 4096 * 4, worker) }\n    switch.run(1000, 0)\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.dx"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tg := range []string{"none-cortexm33/arm", "none/riscv32"} {
		if out, errs, code := cli(t, t.TempDir(), dir, "", "check", "-target", tg, "main.dx"); code != 0 {
			t.Errorf("deox check -target %s: exit %d\n%s%s", tg, code, out, errs)
		}
	}
	for _, tg := range []string{"none/riscv64", "none/arm64", "none/amd64"} {
		out, errs, code := cli(t, t.TempDir(), dir, "", "check", "-target", tg, "main.dx")
		arch := tg[strings.LastIndexByte(tg, '/')+1:]
		if want := "cannot import \"runtime/switch\": no .dx files in "; code == 0 || !strings.Contains(out+errs, want) || !strings.Contains(out+errs, "for none/"+arch) {
			t.Errorf("deox check -target %s: exit %d, want an error saying %q\n%s%s", tg, code, want, out, errs)
		}
	}
}
