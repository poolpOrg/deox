package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/framesplit"
)

// TestBootIrqSum is the proof of the boot kernels' interrupt stack
// (#2447), computed from each kernel's object as TestSwitchIrqSum
// computes the switch's: the frames clang reports for each function
// (-fstack-size-section) along the calls its relocations name. Two sums
// per kernel, both backends, every mode a kernel is built in:
//   - the interrupt stack: what timer_entry saves there and the deepest
//     chain it calls into (on_timer, a panic's way to the host included,
//     and dx_interrupt_enter and dx_interrupt_leave), with the margin,
//     which every checked frame keeps under it, within irq_stack's size;
//   - a context's margin: the larger of the leaf budget and the
//     runtime's deepest C chain, with what the entry leaves on the
//     interrupted stack, within the margin.
//
// A call to a function the object does not define, the host's, counts
// nothing: the host's frames are the host's to budget. The object is
// not linked, so -g's build, whose link wants the compiler's division
// helpers, is summed too.
func TestBootIrqSum(t *testing.T) {
	tools := map[string]string{}
	for _, tool := range []string{"clang", "llvm-readobj", "llvm-objdump"} {
		p := tool
		if tool != "clang" {
			p = llvmTool(tool)
		} else if _, err := exec.LookPath(tool); err != nil {
			p = ""
		}
		if tools[tool] = p; p == "" {
			t.Skipf("no %s", tool)
		}
	}
	t.Parallel()
	kernel, _ := filepath.Abs("testdata/freestanding/boot/kernel")
	// What each kernel's timer_entry writes, constants of its own code
	// (boot_ARCH.dx): on the interrupted stack, the registers it frees
	// to move off it (and on amd64 the CPU's five words); on the
	// interrupt stack, the rest of the registers a call may change.
	type entry struct {
		triple      string
		interrupted int
		saves       int
		what        string
	}
	entries := map[string]entry{
		"amd64":   {"x86_64-none-elf", 40 + 16, 8*8 + 512 + 16, "the CPU's 40 and rax, rcx; 8 pushes, fxsave's 512 and the limit's 16"},
		"arm64":   {"aarch64-none-elf", 16, 544, "x0, x1; the 544 of the other registers, the limit and the stack pointer"},
		"riscv64": {"riscv64-unknown-elf", 32, 288, "t0 to t2; the 288 of the other registers, the limit and the stack pointer"},
	}
	margin := int(framesplit.FreeMargin(nil))
	// kernel.dx's irq_stack_bytes, read from the source.
	src, err := os.ReadFile(filepath.Join(kernel, "kernel.dx"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^const irq_stack_bytes: int = ([0-9]+)$`).FindSubmatch(src)
	if m == nil {
		t.Fatal("kernel.dx has no const irq_stack_bytes")
	}
	irqSize, _ := strconv.Atoi(string(m[1]))
	for _, arch := range []string{"amd64", "arm64", "riscv64"} {
		e := entries[arch]
		t.Run(arch, func(t *testing.T) {
			probe := exec.Command("clang", "--target="+e.triple, "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-")
			probe.Stdin = strings.NewReader("int x;\n")
			if probe.Run() != nil {
				t.Skipf("no clang backend for %s", arch)
			}
			// Another architecture's objects are joined by ld.lld
			// (freecmd.go), the host's by its own compiler.
			if _, err := exec.LookPath("ld.lld"); err != nil && arch != runtime.GOARCH {
				t.Skipf("no ld.lld to join the objects for none/%s", arch)
			}
			cache, dir := t.TempDir(), t.TempDir()
			for _, backend := range []string{"c", "llvm"} {
				for _, mode := range []string{"release", "-g", "-fast"} {
					obj := filepath.Join(dir, arch+"-"+backend+"-"+strings.TrimPrefix(mode, "-")+".o")
					args := []string{"build", "-backend=" + backend, "-target", "none/" + arch, "-o", obj, kernel}
					if mode != "release" {
						args = append([]string{"build", mode}, args[1:]...)
					}
					cmd := exec.Command(driver(t), args...)
					cmd.Dir = dir
					cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_CFLAGS=-ffunction-sections -fdata-sections -fstack-size-section")
					if arch == runtime.GOARCH {
						// clang, whose -fstack-size-section gcc lacks: on the
						// host's own architecture the build takes $CC, else cc;
						// elsewhere it is clang for the target already.
						cmd.Env = append(cmd.Env, "CC=clang")
					}
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("deox build %s: %v\n%s", strings.Join(args[1:], " "), err, out)
					}
					g := readFrames(t, obj, tools["llvm-readobj"], tools["llvm-objdump"])
					chain, path := 0, ""
					for _, f := range []string{"on_timer", "dx_interrupt_enter", "dx_interrupt_leave"} {
						if _, ok := g.calls[f]; !ok {
							t.Fatalf("%s, %s: the object has no %s", backend, mode, f)
						}
						if d, p := g.depth(f); d > chain {
							chain, path = d, p
						}
					}
					// on_timer is the export's face. Where it reaches the
					// handler's body through a function pointer (a build at
					// -O0: dx_callback_call and its thunk), no relocation names
					// the body, and its chain is added to the face's.
					if body := handlerBody(g); body != "" && !strings.Contains(path, body+":") {
						d, p := g.depth(body)
						chain, path = chain+d, path+" + (by pointer) "+p
					}
					irq := e.saves + chain + margin
					t.Logf("%s, %s, %s: the interrupt stack: the entry's saves %d, constants (%s), + its deepest chain %d, measured: %s, + the margin %d = %d, of irq_stack's %d: room %d", arch, backend, mode, e.saves, e.what, chain, path, margin, irq, irqSize, irqSize-irq)
					if irq > irqSize {
						t.Errorf("%s, %s, %s: the handler's stack needs %d bytes, %d over irq_stack's %d", arch, backend, mode, irq, irq-irqSize, irqSize)
					}
					// The runtime's C, along its calls into itself and the C
					// library, not into compiled deox code, whose frames check
					// their own room (dx_start, the entry, reaches main's).
					deepC, cPath := 0, ""
					c := &frameGraph{size: g.size, calls: map[string]map[string]bool{}, memo: map[string]int{}, path: map[string]string{}}
					for f, to := range g.calls {
						if !runtimeC(f) || f == "dx_start" {
							continue
						}
						c.calls[f] = map[string]bool{}
						for callee := range to {
							if runtimeC(callee) && callee != "dx_start" {
								c.calls[f][callee] = true
							}
						}
					}
					for f := range c.calls {
						if d, p := c.depth(f); d > deepC {
							deepC, cPath = d, p
						}
					}
					used := max(cgen.FreeLeafBudget, deepC) + e.interrupted
					t.Logf("%s, %s, %s: a context's margin: max(the leaf budget %d, cgen's constant; the runtime's deepest C chain %d, measured: %s) + what the entry leaves on the interrupted stack %d, constants = %d, of the margin %d: room %d", arch, backend, mode, cgen.FreeLeafBudget, deepC, cPath, e.interrupted, used, margin, margin-used)
					if used > margin {
						t.Errorf("%s, %s, %s: what may run in the interrupted code's margin, %d bytes, is %d over it, %d", arch, backend, mode, used, used-margin, margin)
					}
				}
			}
		})
	}
}

// handlerBody is the compiled body of the kernel's on_timer: a function
// named for it apart from the export itself, "" where it was folded
// into the face.
func handlerBody(g *frameGraph) string {
	best := ""
	for f := range g.size {
		if f != "on_timer" && strings.HasSuffix(f, "_f_on_timer") && (best == "" || g.size[f] > g.size[best]) {
			best = f
		}
	}
	return best
}

// runtimeC says whether f is the runtime's C or the C library's, as
// opposed to compiled deox code (dxe_, dxf_, dxb_, ll_, dxc_ and the
// rest).
func runtimeC(f string) bool {
	return strings.HasPrefix(f, "dx_") || strings.HasPrefix(f, "mem") || strings.HasPrefix(f, "str") || strings.HasPrefix(f, "__")
}
