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
// and each of the three architectures compiled so far.
func TestAsmFuncEmitted(t *testing.T) {
	src := `const frame: u64 = 8 * 5

@export("on_timer")
fn handler() { }

@section(".text.boot")
extern "interrupt" fn entry() asm {
    amd64 {
        "sub rsp, {frame}"
        "call {h}"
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
}

extern "c" fn plain() asm {
    amd64 { "ret" }
    arm64 { "ret" }
    riscv64 { "ret" }
}

fn main() {
    unsafe { plain() }
}
`
	for arch, call := range map[string]string{
		"amd64":   `"\011call " DX_FN_SYM(on_timer) "\012"`,
		"arm64":   `"\011bl " DX_FN_SYM(on_timer) "\012"`,
		"riscv64": `"\011call " DX_FN_SYM(on_timer) "\012"`,
	} {
		t.Run(arch, func(t *testing.T) {
			cfg := checker.Config{StdRoot: "../../std", Target: target.Target{OS: "none", Arch: arch}}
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
			if arch == "amd64" {
				want = append(want, `"\011sub rsp, 40\012"`)
			}
			for _, w := range want {
				if !strings.Contains(c, w) {
					t.Errorf("the C for %s has no %s", arch, w)
				}
			}
			if (arch == "amd64") != (len(AsmFlags(info.Target, c)) == 1) {
				t.Errorf("AsmFlags for %s: %v", arch, AsmFlags(info.Target, c))
			}
		})
	}
}
