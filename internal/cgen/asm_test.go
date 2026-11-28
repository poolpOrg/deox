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

// asmWant is what testdata/inlineasm.dx prints on amd64 and on arm64.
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
`

// TestAsmCompilers builds testdata/inlineasm.dx with gcc and with clang, each
// that this machine has, and runs it: the two read the same extended
// asm, and each must print what deoxlang can check. TestPrograms runs
// it with the host's cc, and cmd/deox under qemu for the other
// architecture.
func TestAsmCompilers(t *testing.T) {
	needCC(t)
	if a := target.Host().Arch; a != "amd64" && a != "arm64" {
		t.Skipf("inline assembly is compiled for amd64 and arm64, not %s", a)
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

// TestAsmStaysInC: until docs/asm.md's step 3, the LLVM backend leaves
// a function with an asm statement to the C unit.
func TestAsmStaysInC(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("testdata", "inlineasm.dx"))
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "inlineasm.dx", src)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	c, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c, AsmMark) {
		t.Error("the C unit has no asm")
	}
	for _, line := range strings.Split(ll, "\n") {
		if strings.HasPrefix(line, "define") && strings.Contains(line, "swap64") {
			t.Errorf("the IR defines a function with asm: %s", line)
		}
	}
}
