package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/board"
	"github.com/poolpOrg/deox/internal/target"
)

// boardRig builds programs for one of the boards qemu emulates, linked
// by the test with the board's script and host (internal/board), and
// boots them: the Cortex-M33 (mps2-an505) and the micro:bit's Cortex-M0+
// through Arm semihosting, and the ESP32-C3's firmware path on
// riscv32's virt (TestRV32VirtBlink says how). Its host may be one
// that goes on after a panic (testdata/freestanding/goeson.c).
type boardRig struct {
	t              *testing.T
	name, backend  string
	tg             target.Target
	chip           board.Chip
	qemu           []string
	cache, dir     string
	libgcc, script string
	hosts          map[bool]string
}

// boardRigs are the rigs of the boards named, each under both backends,
// in a subtest of its own that f runs; a board whose tools this machine
// lacks skips.
func boardRigs(t *testing.T, names []string, f func(r *boardRig)) {
	for _, name := range names {
		for _, backend := range []string{"c", "llvm"} {
			t.Run(name+"/"+backend, func(t *testing.T) {
				r := newBoardRig(t, name, backend)
				f(r)
			})
		}
	}
}

func newBoardRig(t *testing.T, name, backend string) *boardRig {
	t.Helper()
	r := &boardRig{t: t, name: name, backend: backend, cache: t.TempDir(), dir: t.TempDir(), hosts: map[bool]string{}}
	emu := "qemu-system-arm"
	var err error
	switch name {
	case "virt":
		emu = "qemu-system-riscv32"
		r.tg, err = target.Parse("none-esp32c3/riscv32")
		r.chip = board.Virt()
	default:
		r.tg, err = target.Parse("none-" + name + "/arm")
		if err == nil {
			r.chip, err = board.Lookup(name)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"clang", "ld.lld", emu} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	if name == "virt" {
		r.qemu = []string{emu, "-M", r.chip.Machine, "-cpu", "rv32,a=false,zawrs=false", "-bios", "none", "-display", "none", "-serial", "stdio", "-monitor", "none"}
	} else {
		r.qemu = []string{emu, "-M", r.chip.Machine, "-display", "none", "-serial", "none", "-monitor", "none", "-semihosting-config", "enable=on,target=native"}
	}
	r.libgcc = freestandingLibgcc(r.tg)
	r.script = filepath.Join(r.dir, "board.ld")
	if err := os.WriteFile(r.script, []byte(r.chip.Script()), 0o644); err != nil {
		t.Fatal(err)
	}
	return r
}

// host is the board host's object: the board's own, or, for goesOn,
// the board's with its dx_host_panic and its call of dx_start renamed
// and goeson.c's in their place.
func (r *boardRig) host(goesOn bool) string {
	r.t.Helper()
	if o, ok := r.hosts[goesOn]; ok {
		return o
	}
	text := r.chip.Host()
	stem := "host"
	if goesOn {
		extra, err := os.ReadFile("testdata/freestanding/goeson.c")
		if err != nil {
			r.t.Fatal(err)
		}
		text = "#define dx_host_panic board_host_panic\n#define dx_start board_program\n" + text + "\n" + string(extra)
		stem = "host-goeson"
	}
	src, obj := filepath.Join(r.dir, stem+".c"), filepath.Join(r.dir, stem+".o")
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
	args := append(append([]string{"--target=" + r.tg.Triple(), "-std=gnu11", "-O2", "-ffunction-sections", "-fdata-sections"}, target.FreestandingFlags(r.tg)...), "-c", src, "-o", obj)
	if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
		r.t.Skipf("this clang does not build for %s: %v\n%s", r.tg, err, out)
	}
	r.hosts[goesOn] = obj
	return obj
}

// build builds src, a program or a package, with cflags in DEOX_CFLAGS,
// and links it with the board's host into the ELF it returns, named by
// name.
func (r *boardRig) build(src, name, cflags string, goesOn bool) string {
	r.t.Helper()
	return r.buildWith(src, name, cflags, r.host(goesOn))
}

// buildWith is build with host, a host's object, in the link.
func (r *boardRig) buildWith(src, name, cflags, host string) string {
	r.t.Helper()
	src, _ = filepath.Abs(src)
	obj, bin := filepath.Join(r.dir, name+".o"), filepath.Join(r.dir, name+".elf")
	cmd := exec.Command(driver(r.t), "build", "-backend="+r.backend, "-target", r.tg.String(), "-o", obj, src)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "DEOX_CACHE="+r.cache, "DEOX_CFLAGS="+strings.TrimSpace("-ffunction-sections -fdata-sections "+cflags))
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("deox build %s for %s: %v\n%s", name, r.tg, err, out)
	}
	link := []string{"-static", "--gc-sections", "-T", r.script, "-o", bin, host, obj}
	if r.libgcc != "" {
		link = append(link, r.libgcc)
	}
	if out, err := exec.Command("ld.lld", link...).CombinedOutput(); err != nil {
		if r.libgcc == "" && strings.Contains(string(out), "undefined symbol: __") {
			r.t.Skipf("no bare-metal gcc for the libgcc %s's link needs:\n%s", name, out)
		}
		r.t.Fatalf("linking %s for %s: %v\n%s", name, r.tg, err, out)
	}
	return bin
}

// boot runs bin on the board's machine: what it wrote and the status
// qemu ended with.
func (r *boardRig) boot(bin string, qemuArgs ...string) (string, int) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	args := append(append(append([]string{}, r.qemu[1:]...), "-kernel", bin), qemuArgs...)
	cmd := exec.CommandContext(ctx, r.qemu[0], args...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		r.t.Fatalf("%s -M %s: %v\n%s", r.qemu[0], r.chip.Machine, err, out)
	}
	return string(out), code
}

// TestBoardPanicReturn holds a host that goes on after a panic, on the
// cores whose interrupts the runtime masks: the Cortex-M33 and
// riscv32's virt (docs/freestanding.md, "Panics", #2374). The program
// lets interrupts in and panics; the panic masks them from its start,
// its cleanup runs masked, and the host, whose dx_host_panic leaves
// the panic's frames and goes on (testdata/freestanding/goeson.c),
// finds them masked where control came back to it, and ends the
// machine as a program's return does.
func TestBoardPanicReturn(t *testing.T) {
	const want = "masked before the panic: false\nmasked during the panic's cleanup: true\npanic: integer overflow in +\nthe host goes on with interrupts masked\n"
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		if out, code := r.boot(r.build("testdata/freestanding/panicreturn", "panicreturn", "", true)); out != want || code != 0 {
			t.Errorf("panicreturn on %s: exit %d\n%s\nwant exit 0 and\n%s", r.chip.Machine, code, out, want)
		}
	})
}

// TestRV32VirtPanicMask is TestCortexMBlink's panicmask on riscv32's
// virt (#2374): a panic masks interrupts, mstatus.MIE there, from its
// start, so the machine timer counts before it and not during its
// cleanup.
func TestRV32VirtPanicMask(t *testing.T) {
	const want = "ticks before the panic: true\nticks during the panic's cleanup: 0\npanic: integer overflow in +\n"
	boardRigs(t, []string{"virt"}, func(r *boardRig) {
		if out, code := r.boot(r.build("testdata/freestanding/panicmask", "panicmask", "", false), "-icount", "shift=0"); out != want || code != 1 {
			t.Errorf("panicmask on %s: exit %d\n%s\nwant exit 1 and\n%s", r.chip.Machine, code, out, want)
		}
	})
}

// TestBoardAllocFail is TestCortexMBlink's sweep of refused allocations
// on the micro:bit and riscv32's virt (docs/freestanding.md, "Out of
// memory is a panic", #1594, #2374): with the allocation numbered n
// refused, and every one after (-DDX_TEST_ALLOC_FAIL=n, one build for
// each), the program panics "out of memory" and exits 1, and never
// faults; with none refused it ends as it does. Every third n from 0
// until one that refuses none, then back down from it to the last
// that refuses one, so that the program's last allocation is among
// them.
func TestBoardAllocFail(t *testing.T) {
	const done = "made boxes, the sum right: true\n"
	boardRigs(t, []string{"cortexm0p", "virt"}, func(r *boardRig) {
		run := func(n int) (string, int) {
			t.Helper()
			bin := r.build("testdata/allocfail/nodigits.dx", fmt.Sprintf("allocfail-%d", n), fmt.Sprintf("-DDX_TEST_ALLOC_FAIL=%d", n), false)
			return r.boot(bin, "-icount", "shift=0")
		}
		refused := func(n int, out string, code int) bool {
			t.Helper()
			switch {
			case strings.Contains(out, "panic: out of memory\n") && !strings.Contains(out, "fault") && code == 1:
				return true
			case out == done && code == 0:
				return false
			}
			t.Fatalf("allocfail on %s, allocation %d on refused: exit %d\n%s\nwant exit 1 and \"panic: out of memory\", or exit 0 and %q", r.chip.Machine, n, code, out, done)
			return false
		}
		ok := -1
		for n := 0; n <= 90; n += 3 {
			if out, code := run(n); !refused(n, out, code) {
				ok = n
				break
			}
		}
		if ok <= 0 {
			t.Fatalf("allocfail on %s: refusing from allocation 0 to 90 never let it end, or allocation 0 did", r.chip.Machine)
		}
		last := ok - 3
		for n := ok - 1; n > ok-3; n-- {
			if out, code := run(n); refused(n, out, code) {
				last = n
				break
			}
		}
		t.Logf("allocfail on %s: %d allocations, every third refused and the last", r.chip.Machine, last+1)
	})
}

// TestSwitchReturnAndEmptyMask holds std/runtime/switch's choice of the
// next context on the Cortex-M33 and riscv32's virt (docs/freestanding.md,
// "A ready-made switch", #2374): a context whose entry returns is
// ready no more and never runs again, and an empty mask, or one with
// only the running context, keeps the running one
// (testdata/freestanding/switchreturn says how it reads them).
func TestSwitchReturnAndEmptyMask(t *testing.T) {
	const want = "the entry that returns ran 1 time; then main gave way to 1 in a row at most\n" +
		"an empty mask: main gave way to 0, the spinner moved false\n" +
		"main alone: main gave way to 0, the spinner moved false\n" +
		"the spinner ready again: main gave way to 1, the spinner moved true\n"
	boardRigs(t, []string{"cortexm33", "virt"}, func(r *boardRig) {
		if out, code := r.boot(r.build("testdata/freestanding/switchreturn", "switchreturn", "", false), "-icount", "shift=0"); out != want || code != 0 {
			t.Errorf("switchreturn on %s: exit %d\n%s\nwant exit 0 and\n%s", r.chip.Machine, code, out, want)
		}
	})
}
