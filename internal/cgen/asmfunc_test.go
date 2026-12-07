package cgen

import (
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestAsmFuncEmitted holds the C of a function written in assembly to
// what docs/asm.md says of it (#963): a top-level assembly with the
// symbol, its label and the template, in .text or in the section its
// declaration names; an interrupt entry emitted as a function under
// C's convention is, since both are the text that was written; a sym
// printed as the C compiler spells a symbol and a const as its number;
// and each of the six architectures.
func TestAsmFuncEmitted(t *testing.T) {
	src := `const frame: u64 = 8 * 5

@export("on_timer")
fn handler() { }

@section(".text.boot")
extern "interrupt" fn entry() asm {
    amd64 {
        "sub rsp, {frame}"
        "1:"
        "call {h}"
        "jnz 1b"
        "jz 1f"
        "1:"
        "add rsp, {frame}"
        "iretq"
        h = sym(handler)
        frame = const(frame)
    }
    arm64 {
        "bl {h}"
        "eret"
        h = sym(handler)
    }
    riscv64 {
        "call {h}"
        "sret"
        h = sym(handler)
    }
    386 {
        "call {h}"
        "iretd"
        h = sym(handler)
    }
    arm {
        "push {{r4, lr}}"
        "bl {h}"
        "pop {{r4, pc}}"
        h = sym(handler)
    }
    riscv32 {
        "call {h}"
        "mret"
        h = sym(handler)
    }
}

extern "c" fn plain() asm {
    amd64 { "ret" }
    arm64 { "ret" }
    riscv64 { "ret" }
    386 { "ret" }
    arm { "bx lr" }
    riscv32 { "ret" }
}

fn main() {
    unsafe { plain() }
}
`
	for arch, call := range map[string]string{
		"amd64":   `"\011call " DX_FN_SYM(on_timer) "\012"`,
		"arm64":   `"\011bl " DX_FN_SYM(on_timer) "\012"`,
		"riscv64": `"\011call " DX_FN_SYM(on_timer) "\012"`,
		"386":     `"\011call " DX_FN_SYM(on_timer) "\012"`,
		"arm":     `"\011bl " DX_FN_SYM(on_timer) "\012"`,
		"riscv32": `"\011call " DX_FN_SYM(on_timer) "\012"`,
	} {
		t.Run(arch, func(t *testing.T) {
			tg := target.Target{OS: "none", Arch: arch}
			if arch == "386" {
				tg.OS = "linux" // there is no none/386
			}
			cfg := checker.Config{StdRoot: "../../std", Target: tg}
			info, errs := checker.Check(cfg, "entry.dx", []byte(src))
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{
				`".pushsection .text.boot, \"ax\"\012"`,
				`".globl " DX_FN_SYM(entry) "\n"`,
				`DX_FN_SYM(entry) ":\n"`,
				call,
				`".popsection\n"`,
				`".text\n"`,
				`DX_FN_SYM(plain) ":\n"`,
			}
			if arch == "amd64" || arch == "386" {
				// The text says its dialect, since not every clang
				// gives -masm=intel to a top-level assembly.
				want = append(want, "\tDX_ASM_INTEL\n", "\tDX_ASM_END\n", `#define DX_ASM_INTEL ".intel_syntax noprefix\n"`)
			} else if strings.Contains(c, "DX_ASM_INTEL") {
				t.Errorf("the C for %s names a dialect of x86", arch)
			}
			switch arch {
			case "amd64":
				// The numeric labels are names of the function's own:
				// 1b the one before, 1f the one after.
				want = append(want, `"\011sub rsp, 40\012"`, `"\011.Ldx1_0_entry:\012"`, `"\011jnz .Ldx1_0_entry\012"`, `"\011jz .Ldx1_1_entry\012"`, `"\011.Ldx1_1_entry:\012"`)
				if strings.Contains(c, "1b") || strings.Contains(c, "1f\\012") {
					t.Errorf("the C for amd64 still has a numeric label reference")
				}
			case "arm":
				// Thumb, marked so, and a template's braces as written.
				want = append(want, `".syntax unified\n"`, `".thumb\n"`, `".thumb_func\n"`, `".type " DX_FN_SYM(entry) ", %function\n"`, `"\011push {r4, lr}\012"`)
			}
			for _, w := range want {
				if !strings.Contains(c, w) {
					t.Errorf("the C for %s has no %s", arch, w)
				}
			}
			if (arch == "amd64" || arch == "386") != (len(AsmFlags(info.Target, c)) == 1) {
				t.Errorf("AsmFlags for %s: %v", arch, AsmFlags(info.Target, c))
			}
		})
	}
}
