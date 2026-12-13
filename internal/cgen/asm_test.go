package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// asmWant is what testdata/inlineasm.dx prints on each architecture.
const asmWant = `swap64 578437695752307201
swap32 67305985
clz 63 56 0
popcount 0 16 64
add 4 4 4 0
modifiers 8590065664
mulhi 3 18446744073709551614
fadd 3.5 3
store 42
bits 710 42
machine true
labels 105 100 103
`

// TestAsmCompilers builds testdata/inlineasm.dx with gcc and with clang, each
// that this machine has, and runs it: the two read the same extended
// asm, and each must print what deox can check. TestPrograms runs
// it with the host's cc, and cmd/deox under qemu for the other
// architecture.
func TestAsmCompilers(t *testing.T) {
	needCC(t)
	if a := target.Host().Arch; a != "amd64" && a != "arm64" && a != "riscv64" {
		t.Skipf("inline assembly is compiled for amd64, arm64 and riscv64, not %s", a)
	}
	src, err := os.ReadFile("testdata/inlineasm.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "inlineasm.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	ran := map[string]bool{}
	for _, cc := range []string{"gcc", "clang"} {
		p, err := exec.LookPath(cc)
		if err != nil {
			continue
		}
		// Apple's gcc is clang.
		id, _ := exec.Command(p, "--version").Output()
		kind := "gcc"
		if strings.Contains(string(id), "clang") {
			kind = "clang"
		}
		if ran[kind] {
			continue
		}
		ran[kind] = true
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			out, err := exec.Command(compileCWith(t, cc, nil, c)).CombinedOutput()
			if err != nil {
				t.Fatalf("run: %v\n%s", err, out)
			}
			if string(out) != asmWant {
				t.Errorf("got:\n%s\nwant:\n%s", out, asmWant)
			}
		})
	}
	if len(ran) == 0 {
		t.Skip("neither gcc nor clang is installed")
	}
}

// TestAsmLowering holds the C of a block to the rules of docs/asm.md:
// an explicit register is a local register variable, out is early
// clobber and lateout is not, memory and flags are clobbered unless an
// option says not, amd64 steps over the red zone unless nostack says
// the block leaves the stack alone, a placeholder is printed in the
// width of its type, and a brace is escaped where C reads it as a
// choice of dialects.
func TestAsmLowering(t *testing.T) {
	src := `fn f(a: u32, b: u64) -> u64 {
    let mut x: u64
    let mut y: u64
    unsafe {
        asm {
            amd64 {
                "op {a} {b} {x:e} {y} {{}} 1%"
                a = in(reg) a
                b = in(reg) b
                x = out(reg) x
                y = lateout(reg) y
                out("r8") _
                clobber("rcx")
            }
            arm64 {
                "op {a} x9 {x:w} {y} {{}} 1%"
                a = in(reg) a
                in("x9") b
                x = out(reg) x
                y = lateout(reg) y
                options(nomem, preserves_flags)
            }
            riscv64 {
                "op {a} a1 {x} {y} {f} {{}} 1%"
                a = in(reg) a
                in("a1") b
                x = out(reg) x
                y = lateout(reg) y
                f = out(freg) _
            }
        }
    }
    return x + y
}

fn main() { discard f(1, 2) }
`
	for _, tc := range []struct {
		arch string
		want []string
	}{
		{"amd64", []string{
			`"lea rsp, [rsp - 128]\012\011op %k[o_a] %q[o_b] %k[o_x] %q[o_y] %{%} 1%%\012\011lea rsp, [rsp + 128]"`,
			`[o_x] "=&r"(`, `[o_y] "=r"(`, `[o_a] "r"(`,
			`: "r8", "rcx", "memory", "cc");`,
		}},
		{"arm64", []string{
			`"op %w[o_a] x9 %w[o_x] %x[o_y] {} 1%%"`,
			`register dx_u64 a`, `__asm__("x9") = ai`,
			`, "r"(a`, `) : );`,
		}},
		{"riscv64", []string{
			`"op %[o_a] a1 %[o_x] %[o_y] %[o_f] {} 1%%"`,
			`register dx_u64 a`, `__asm__("a1") = ai`, `[o_f] "=&f"(`,
			`: "memory", "cc");`,
		}},
	} {
		t.Run(tc.arch, func(t *testing.T) {
			cfg := checker.Config{StdRoot: "../../std", Target: target.Target{OS: "linux", Arch: tc.arch}}
			info, errs := checker.Check(cfg, "f.dx", []byte(src))
			if len(errs) != 0 {
				t.Fatal(errs)
			}
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			var line string
			for _, l := range strings.Split(c, "\n") {
				if strings.Contains(l, AsmMark) {
					line = l
				}
			}
			for _, w := range tc.want {
				if !strings.Contains(c, w) {
					t.Errorf("the C has no %s:\n%s", w, line)
				}
			}
			if got := AsmFlags(info.Target, c); (tc.arch == "amd64") != (len(got) == 1 && got[0] == "-masm=intel") {
				t.Errorf("AsmFlags for %s: %v", tc.arch, got)
			}
		})
	}
}

// TestAsmInIR: the LLVM backend compiles a function with an asm
// statement itself, as a call of an asm value, and the C unit has none.
func TestAsmInIR(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("testdata", "inlineasm.dx"))
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64", "riscv64", "386", "arm"} {
		t.Run(arch, func(t *testing.T) {
			cfg := checker.Config{StdRoot: "../../std", Target: target.Target{OS: "linux", Arch: arch}}
			info, errs := checker.Check(cfg, "inlineasm.dx", src)
			if len(errs) != 0 {
				t.Fatal(errs)
			}
			c, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(c, AsmMark) {
				t.Error("the C unit has an asm")
			}
			defined := false
			for _, line := range strings.Split(ll, "\n") {
				defined = defined || (strings.HasPrefix(line, "define") && strings.Contains(line, "swap64"))
			}
			if !defined {
				t.Error("the IR does not define swap64")
			}
			if !strings.Contains(ll, " asm sideeffect ") {
				t.Error("the IR has no asm")
			}
		})
	}
}

// TestAsmLLVMLowering holds the IR of a block to the rules of
// docs/asm.md: outputs, then inputs, then the inputs tied to the
// inouts; an explicit register in braces, out early clobber and lateout
// not; memory and flags clobbered unless an option says not, nomem as
// memory the program cannot see and readonly as nothing, so that two
// reads of a register stay two; Intel's dialect and the red
// zone on amd64; a placeholder by its index and width, a $ doubled.
func TestAsmLLVMLowering(t *testing.T) {
	src := `fn f(a: u32, b: u64) -> u64 {
    let mut x: u64
    let mut y: u64
    let mut z = b
    unsafe {
        asm {
            amd64 {
                "op {a} {b} {x:e} {y} {z} {{}} $1"
                a = in(reg) a
                b = in(reg) b
                x = out(reg) x
                y = lateout(reg) y
                z = inout(reg) z
                out("r8") _
                clobber("rcx")
            }
            arm64 {
                "op {a} x9 {x:w} {y} {z} {{}} $1"
                a = in(reg) a
                in("x9") b
                x = out(reg) x
                y = lateout(reg) y
                z = inout(reg) z
                options(nomem, preserves_flags)
            }
            riscv64 {
                "op {a} a1 {x} {y} {z} {{}} $1"
                a = in(reg) a
                in("a1") b
                x = out(reg) x
                y = lateout(reg) y
                z = inout(reg) z
                in("f10") 1.5 as f64
            }
        }
        asm {
            amd64 {
                "nop"
                options(readonly, nostack)
            }
            arm64 {
                "nop"
                options(readonly, nostack)
            }
            riscv64 {
                "nop"
                options(readonly)
            }
        }
    }
    return x + y + z
}

fn main() { discard f(1, 2) }
`
	for _, tc := range []struct {
		arch string
		want []string
	}{
		{"amd64", []string{
			`asm sideeffect inteldialect "lea rsp, [rsp - 128]\0A\09op ${3:k} ${4:q} ${0:k} ${1:q} ${2:q} {} $$1\0A\09lea rsp, [rsp + 128]", "=&r,=r,=r,r,r,2,~{r8},~{rcx},~{memory},~{dirflag},~{fpsr},~{flags}"(i32 `,
			`asm sideeffect inteldialect "nop", "~{dirflag},~{fpsr},~{flags}"() nounwind`,
		}},
		{"arm64", []string{
			`asm sideeffect "op ${3:w} x9 ${0:w} ${1:x} ${2:x} {} $$1", "=&r,=r,=r,r,{x9},2"(i32 `,
			`) nounwind memory(inaccessiblemem: readwrite)`,
			`asm sideeffect "nop", "~{cc}"() nounwind`,
		}},
		{"riscv64", []string{
			`asm sideeffect "op ${3} a1 ${0} ${1} ${2} {} $$1", "=&r,=r,=r,r,{a1},{f10},2,~{memory}"(i32 `,
			`asm sideeffect "nop", ""() nounwind`,
		}},
	} {
		t.Run(tc.arch, func(t *testing.T) {
			cfg := checker.Config{StdRoot: "../../std", Target: target.Target{OS: "linux", Arch: tc.arch}}
			info, errs := checker.Check(cfg, "f.dx", []byte(src))
			if len(errs) != 0 {
				t.Fatal(errs)
			}
			_, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tc.want {
				if !strings.Contains(ll, w) {
					t.Errorf("the IR has no %s", w)
				}
			}
			if t.Failed() {
				for _, l := range strings.Split(ll, "\n") {
					if strings.Contains(l, " asm ") {
						t.Log(l)
					}
				}
			}
		})
	}
}

// TestAsm32Compiled: both backends compile a Cortex-M's arm block and a
// riscv32 one (docs/asm.md, step 9), which they refused before it: no
// dialect, no red zone, _ in a word of 32 bits, and on riscv32 no flags
// in the IR.
func TestAsm32Compiled(t *testing.T) {
	src := `fn f(a: u32) -> u32 {
    let mut s: u32 = 0
    unsafe {
        asm {
            arm {
                "op {s} {a} {t}"
                s = out(reg) s
                a = in(reg) a
                t = out(reg) _
            }
            riscv32 {
                "op {s} {a} {t}"
                s = out(reg) s
                a = in(reg) a
                t = out(reg) _
            }
        }
    }
    return s
}

fn main() { discard f(1) }
`
	for _, c := range []struct {
		tg    target.Target
		flags string
	}{
		{target.Target{OS: "none", Arch: "arm"}, ",~{cpsr}"},
		{target.Target{OS: "none", Arch: "arm", Board: "cortexm33"}, ",~{cpsr}"},
		{target.Target{OS: "none", Arch: "arm", Board: "cortexm0p"}, ",~{cpsr}"},
		{target.Target{OS: "none", Arch: "riscv32"}, ""},
		{target.Target{OS: "none", Arch: "riscv32", Board: "esp32c3"}, ""},
	} {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: c.tg}, "f.dx", []byte(src))
		if len(errs) != 0 {
			t.Fatalf("%s: %v", c.tg, errs)
		}
		cc, err := Generate(info)
		if err != nil {
			t.Fatalf("%s, the C backend: %v", c.tg, err)
		}
		if w := `"op %[o_s] %[o_a] %[o_t]" : [o_s] "=&r"(`; !strings.Contains(cc, w) {
			t.Errorf("%s: the C has no %s", c.tg, w)
		}
		if len(AsmFlags(c.tg, cc)) != 0 {
			t.Errorf("%s: AsmFlags: %v", c.tg, AsmFlags(c.tg, cc))
		}
		_, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("%s, the LLVM backend: %v", c.tg, err)
		}
		if w := `call { i32, i32 } asm sideeffect "op ${0} ${2} ${1}", "=&r,=&r,r,~{memory}` + c.flags + `"(i32 `; !strings.Contains(ll, w) {
			t.Errorf("%s: the IR has no %s", c.tg, w)
		}
	}
}

// TestAsmCompilers386: the C of testdata/inlineasm.dx for linux/386
// (docs/asm.md, step 7), compiled to an object by each C compiler for
// i686 that is installed with the target's C library: Intel syntax
// under -masm=intel, the 32-bit registers' modifiers, and the blocks'
// constraints within what i686 has. TestCrossBuildRuns runs the
// program under both backends.
func TestAsmCompilers386(t *testing.T) {
	tg := target.Target{OS: "linux", Arch: "386"}
	c := asmCrossCompilers(t, tg, "i686-linux-gnu")
	if got := AsmFlags(tg, c); len(got) != 1 || got[0] != "-masm=intel" {
		t.Errorf("AsmFlags for linux/386: %v", got)
	}
}

// TestAsmCompilersArm: the same for linux/arm (step 8), by
// arm-linux-gnueabihf-gcc and by clang for armv7: the unified syntax in
// Thumb-2, the s and d registers' constraints, and a d register printed
// by its own name.
func TestAsmCompilersArm(t *testing.T) {
	tg := target.Target{OS: "linux", Arch: "arm"}
	c := asmCrossCompilers(t, tg, "arm-linux-gnueabihf")
	if got := AsmFlags(tg, c); len(got) != 0 {
		t.Errorf("AsmFlags for linux/arm: %v", got)
	}
}

// asmCrossCompilers compiles the C of testdata/inlineasm.dx for tg to
// an object with TRIPLE-gcc and with clang --target=TRIPLE, each that
// is installed with the target's C library, and returns the C.
func asmCrossCompilers(t *testing.T, tg target.Target, triple string) string {
	src, err := os.ReadFile("testdata/inlineasm.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, "inlineasm.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	h, _ := Runtime()
	if err := os.WriteFile(filepath.Join(dir, "deox.h"), []byte(h), 0o644); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "prog.c")
	if err := os.WriteFile(prog, []byte(c), 0o644); err != nil {
		t.Fatal(err)
	}
	flags := append([]string{"-std=gnu11", "-O1", "-c", "-Wno-unused", "-Wno-parentheses-equality"}, tg.CFlags()...)
	flags = append(flags, AsmFlags(tg, c)...)
	ran := 0
	for _, cc := range [][]string{{triple + "-gcc"}, {"clang", "--target=" + triple}} {
		if _, err := exec.LookPath(cc[0]); err != nil {
			continue
		}
		args := append(append(append([]string{}, cc[1:]...), flags...), "-I", dir, "-o", filepath.Join(dir, "prog.o"), prog)
		out, err := exec.Command(cc[0], args...).CombinedOutput()
		if err != nil {
			if strings.Contains(string(out), ".h' file not found") || strings.Contains(string(out), ".h: No such file") {
				t.Logf("%s: no C library for %s here", strings.Join(cc, " "), tg)
				continue
			}
			t.Errorf("%s: %v\n%s", strings.Join(cc, " "), err, out)
		}
		ran++
	}
	if ran == 0 {
		t.Skipf("no C compiler for %s with its C library is installed", tg)
	}
	return c
}

// TestAsm386Lowering: a 386 block as both backends lower it (docs/asm.md,
// step 7): Intel syntax, a placeholder printed in 32 bits by default and
// in 16 with x, an xmm register for a float, an explicit register, _ in
// a register of 32 bits, the flags clobbered, and no step over a red
// zone, which the i386 psABI has not.
func TestAsm386Lowering(t *testing.T) {
	src := `fn f(a: u32, b: u16, p: *mut u32, x: f64) -> u32 {
    let mut s: u32 = 0
    let mut y: f64 = 0.0
    unsafe {
        asm {
            386 {
                "op {s} {b} {s:x} {p} {y} {t} {{}}"
                s = inout(reg) a => s
                b = in(reg) b
                p = in(reg) p
                y = out(xmm_reg) y
                in("xmm1") x
                inout("eax") 1 as u32 => _
                t = out(reg) _
            }
        }
    }
    return s + y as u32
}

fn main() {
    let mut cell: u32 = 0
    unsafe { discard f(1, 2, &cell, 1.0) }
}
`
	cfg := checker.Config{StdRoot: "../../std", Target: target.Target{OS: "linux", Arch: "386"}}
	info, errs := checker.Check(cfg, "f.dx", []byte(src))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{
		`"op %k[o_s] %w[o_b] %w[o_s] %k[o_p] %[o_y] %k[o_t] %{%}"`,
		`[o_y] "=&x"(`, `__asm__("xmm1")`, `register dx_u32`, `__asm__("eax")`, `[o_t] "=&r"(`,
		`: "memory", "cc");`,
	} {
		if !strings.Contains(c, w) {
			t.Errorf("the C has no %s", w)
		}
	}
	if strings.Contains(c, "rsp - 128") || strings.Contains(c, "esp - 128") {
		t.Errorf("the C steps over a red zone on 386")
	}
	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{
		`asm sideeffect inteldialect "op ${0:k} ${4:w} ${0:w} ${5:k} ${1} ${3:k} {}"`,
		`=r,=&x,={eax},=&r,r,r,{xmm1},0,2,~{memory},~{dirflag},~{fpsr},~{flags}`,
		`{ i32, double, i32, i32 }`,
	} {
		if !strings.Contains(ll, w) {
			t.Errorf("the IR has no %s", w)
		}
	}
}

// TestAsmArmLowering: an arm block as both backends lower it for
// linux/arm (docs/asm.md, step 8): a placeholder with no width to
// print, but a d register by its own name (P); the s registers as t and
// the d ones as w; an explicit register, lr among them; _ in a word, an
// s or a d register; the flags as cc in C and cpsr in the IR; no step
// over a red zone and no dialect.
func TestAsmArmLowering(t *testing.T) {
	src := `fn f(a: u32, b: u16, p: *mut u32, x: f64, w: f32) -> u32 {
    let mut s: u32 = 0
    let mut y: f64 = 0.0
    let mut v: f32 = 0.0
    unsafe {
        asm {
            arm {
                "op {s} {b} {p} {y} {v} {t} {u} {{}}"
                s = inout(reg) a => s
                b = in(reg) b
                p = in(reg) p
                y = out(dreg) y
                v = inout(sreg) w => v
                in("d1") x
                inout("r0") 1 as u32 => _
                t = out(reg) _
                u = out(dreg) _
                out("s4") _
                clobber("lr")
            }
        }
    }
    return s + y as u32 + v as u32
}

fn main() {
    let mut cell: u32 = 0
    unsafe { discard f(1, 2, &cell, 1.0, 2.0) }
}
`
	cfg := checker.Config{StdRoot: "../../std", Target: target.Target{OS: "linux", Arch: "arm"}}
	info, errs := checker.Check(cfg, "f.dx", []byte(src))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{
		`"op %[o_s] %[o_b] %[o_p] %P[o_y] %[o_v] %[o_t] %P[o_u] {}"`,
		`[o_y] "=&w"(`, `[o_v] "+t"(`, `__asm__("d1")`, `"w"(`, `__asm__("r0")`, `[o_t] "=&r"(`, `[o_u] "=&w"(`,
		`: "s4", "lr", "memory", "cc");`,
	} {
		if !strings.Contains(c, w) {
			t.Errorf("the C has no %s", w)
		}
	}
	if strings.Contains(c, "sp - 128") || strings.Contains(c, "-masm") {
		t.Errorf("the C steps over a red zone or names a dialect on arm")
	}
	_, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{
		`asm sideeffect "op ${0} ${6} ${7} ${1:P} ${2} ${4} ${5:P} {}"`,
		`=r,=&w,=t,={r0},=&r,=&w,r,r,{d1},0,2,3,~{s4},~{lr},~{memory},~{cpsr}`,
		`{ i32, double, float, i32, i32, double }`,
	} {
		if !strings.Contains(ll, w) {
			t.Errorf("the IR has no %s", w)
		}
	}
	if t.Failed() {
		for _, l := range strings.Split(c+ll, "\n") {
			if strings.Contains(l, "asm") && strings.Contains(l, "op ") {
				t.Log(l)
			}
		}
	}
}

// TestAsmLocalLabels: an Intel-syntax block's numeric labels renamed to
// local ones of their own (#823): a backward reference to the last
// definition before it, a forward one to the next after it, 1 defined
// twice, a definition and a reference in one statement, and what is no
// label left as written: a hex constant, and a reference to no label.
func TestAsmLocalLabels(t *testing.T) {
	got := asmLocalLabels([]string{
		"1: dec eax",
		"jnz 1b",
		"jz 2f; mov eax, 0x1b",
		"2: jmp 2b",
		"1: add eax, 9f",
		"jmp 1b",
	})
	u := asmUID
	want := []string{
		".Ldx1_0_" + u + ": dec eax",
		"jnz .Ldx1_0_" + u,
		"jz .Ldx2_0_" + u + "; mov eax, 0x1b",
		".Ldx2_0_" + u + ": jmp .Ldx2_0_" + u,
		".Ldx1_1_" + u + ": add eax, 9f",
		"jmp .Ldx1_1_" + u,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
	if lines := []string{"nop", "mov eax, 1"}; strings.Join(asmLocalLabels(lines), "\n") != strings.Join(lines, "\n") {
		t.Errorf("a block with no label changed")
	}
}
