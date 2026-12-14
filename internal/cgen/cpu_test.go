package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// cBody is the body of the C function whose definition's name ends in
// name, or "" when there is none.
func cBody(c, name string) string {
	m := regexp.MustCompile(`(?m)^static [^\n;]*_` + regexp.QuoteMeta(name) + `\([^\n;]*\) \{\n`).FindStringIndex(c)
	if m == nil {
		return ""
	}
	body := c[m[1]:]
	return body[:strings.Index(body, "\n}\n")]
}

// TestCpuProven checks the C of @cpu functions and their calls
// (docs/hwcrypto.md) for linux/arm64: the target attribute of each,
// the intrinsics open-coded on arm_neon.h's, and a test of the CPU
// before a call from a function without the features, and not before
// one from a function that has them or under if cpu.X() for each.
func TestCpuProven(t *testing.T) {
	src, err := os.ReadFile("../checker/testdata/cpu/calls_arm64_test.dx")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.Abs("../../std/internal/cpu")
	if err != nil {
		t.Fatal(err)
	}
	tg := target.Target{OS: "linux", Arch: "arm64"}
	info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Target: tg, Test: true, Overlay: map[string][]byte{filepath.Join(dir, "zz_calls_arm64_test.dx"): src}}, dir)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := GenerateTests(info)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c, "#include <arm_neon.h>") {
		t.Errorf("the unit calls an intrinsic and includes no arm_neon.h")
	}
	if !strings.Contains(c, `DX_CPU_TARGET("+aes+sha2")`) {
		t.Errorf("wide is not compiled for +aes+sha2")
	}
	if k := cBody(c, "kernel"); !strings.Contains(k, "vaesmcq_u8(") || !strings.Contains(k, "vaeseq_u8(") {
		t.Errorf("kernel does not open-code its intrinsics:\n%s", k)
	}
	for name, tests := range map[string]int{"direct": 1, "half": 1, "other": 1, "proven": 0, "wide": 0, "kernel": 0} {
		b := cBody(c, name)
		if b == "" {
			t.Errorf("no %s in the C", name)
			continue
		}
		if got := strings.Count(b, "DX_CPU_NEED("); got != tests {
			t.Errorf("%s tests the CPU %d times, want %d:\n%s", name, got, tests, b)
		}
	}
	if !strings.Contains(cBody(c, "direct"), `DX_CPU_NEED(1ull, "this CPU has no aes instructions: test cpu.aes() before calling kernel")`) {
		t.Errorf("direct's test does not say what to write:\n%s", cBody(c, "direct"))
	}
	if !strings.Contains(cBody(c, "half"), `DX_CPU_NEED(8ull, "this CPU has no sha2 instructions: test cpu.sha2() before calling wide")`) {
		t.Errorf("half tests for more than sha2:\n%s", cBody(c, "half"))
	}
}

// TestCpuEntry runs a program whose main calls a @cpu function on the
// host, amd64 or arm64: as the CPU has it, then with DEOX_CPU=none and
// in the portable form, where the call's test panics with what to
// write; a call from another @cpu function with the feature tests
// nothing. main touches no vector, so that the LLVM backend compiles
// it, and the test, to IR.
func TestCpuEntry(t *testing.T) {
	needCC(t)
	host := target.Host()
	if host.Arch != "amd64" && host.Arch != "arm64" {
		t.Skipf("@cpu has no features on %s", host.Arch)
	}
	src := `@cpu("aes") fn twice(x: Simd[u8, 16]) -> Simd[u8, 16] {
    return x + x
}

@cpu("aes") fn four() -> u8 {
    return twice(twice(Simd[u8, 16].splat(3)))[0]
}

fn main() {
    println(f"{four()}")
}
`
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "entry_"+host.Arch+".dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(c, "DX_CPU_NEED("); n != 1 {
		t.Errorf("%d tests of the CPU, want main's alone", n)
	}
	const panicked = "panic: this CPU has no aes instructions: test cpu.aes() before calling four"
	for _, form := range []struct {
		name  string
		flags []string
		env   string
	}{{"vectors", nil, ""}, {"none", nil, "DEOX_CPU=none"}, {"portable", []string{"-DDX_SIMD_PORTABLE"}, ""}} {
		t.Run(form.name, func(t *testing.T) {
			bin := compileCWith(t, target.HostCCEnv(target.OnPath), form.flags, c)
			cmd := exec.Command(bin)
			cmd.Env = os.Environ()
			if form.env != "" {
				cmd.Env = append(cmd.Env, form.env)
			}
			out, err := cmd.CombinedOutput()
			if form.name == "vectors" && err == nil {
				if string(out) != "12\n" {
					t.Errorf("got %q, want 12", out)
				}
				return
			}
			if err == nil || !strings.Contains(string(out), panicked) {
				t.Errorf("got %v:\n%s\nwant %q", err, out, panicked)
			}
		})
	}
	// The LLVM backend calls the @cpu functions in its C unit, and tests
	// the CPU itself.
	t.Run("llvm", func(t *testing.T) {
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		lc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(ll, "call void @dx_cpu_need(i64 1,") {
			t.Errorf("main's IR does not test the CPU")
		}
		bin := compileLLVM(t, lc, ll)
		cmd := exec.Command(bin)
		cmd.Env = append(os.Environ(), "DEOX_CPU=none")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), panicked) {
			t.Errorf("got %v:\n%s\nwant %q", err, out, panicked)
		}
	})
}

// TestCpuZeroUpper: on amd64 a @cpu function of the wide registers
// (avx2, avx512, vaes, vclmul, sha512) begins with DX_CPU_ZEROUPPER,
// whose cleanup is vzeroupper in a build that is not optimised, where
// gcc writes none itself (deox_core.h): std/crypto/sha512's kernels
// have it, but for the one that returns vectors, whose upper halves are
// its result; std/crypto/sha256's, on xmm registers alone, have none,
// and neither has arm64's unit.
func TestCpuZeroUpper(t *testing.T) {
	unit := func(pkg string, tg target.Target) string {
		dir, err := filepath.Abs("../../std/crypto/" + pkg)
		if err != nil {
			t.Fatal(err)
		}
		info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Target: tg, Test: true}, dir)
		if len(errs) > 0 {
			t.Fatalf("check %s for %s: %v", pkg, tg, errs[0])
		}
		c, err := GenerateTests(info)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	amd64 := target.Target{OS: "linux", Arch: "amd64"}
	c := unit("sha512", amd64)
	for name, want := range map[string]bool{"blocks_avx2": true, "compress_avx2": true, "blocks_ni": true, "compress_ni": true, "rounds_ni": false} {
		b := cBody(c, name)
		if b == "" {
			t.Errorf("no %s in sha512's C", name)
			continue
		}
		if got := strings.Contains(b, "\tDX_CPU_ZEROUPPER;\n"); got != want {
			t.Errorf("%s: DX_CPU_ZEROUPPER %v, want %v", name, got, want)
		}
	}
	if strings.Contains(unit("sha256", amd64), "DX_CPU_ZEROUPPER;") {
		t.Errorf("sha256's kernels, on xmm registers, zero the upper halves")
	}
	if strings.Contains(unit("sha512", target.Target{OS: "linux", Arch: "arm64"}), "DX_CPU_ZEROUPPER;") {
		t.Errorf("arm64's kernels zero upper halves they do not have")
	}
}

// TestCpuHelpersInlined: what a kernel on the wide registers calls is
// its own code at every level, not only where the C compiler
// optimises (#971): the lane operations of Simd and Mask, and the
// @inline helpers the kernel reaches, are DX_INLINE_KERNEL, which is
// always_inline. Out of line each is compiled without AVX, and its SSE
// instructions would run between the kernel's 256-bit ones. An @inline
// function no kernel reaches keeps DX_INLINE, a hint at -O0.
func TestCpuHelpersInlined(t *testing.T) {
	dir, err := filepath.Abs("../../std/crypto/mldsa")
	if err != nil {
		t.Fatal(err)
	}
	unit := func(tg target.Target) string {
		info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Target: tg, Test: true}, dir)
		if len(errs) > 0 {
			t.Fatalf("check for %s: %v", tg, errs[0])
		}
		c, err := GenerateTests(info)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	header := func(c, name string) string {
		// Its prototype, whatever the package's prefix in a test
		// unit: the definitions are its variants' (_np, _sb).
		return regexp.MustCompile(`(?m)^static [^\n;]*` + regexp.QuoteMeta(name) + `\([^\n;]*\);$`).FindString(c)
	}
	c := unit(target.Target{OS: "linux", Arch: "amd64"})
	for _, name := range []string{"dxf_Simd_wrapping_add__Secret_u64_4", "dxf_Simd_splat__u64_4", "_f_vadd", "_f_lanes_reduce_once"} {
		h := header(c, name)
		if h == "" {
			t.Errorf("no %s in mldsa's C", name)
			continue
		}
		if !strings.Contains(h, "DX_INLINE_KERNEL ") {
			t.Errorf("%s is not DX_INLINE_KERNEL: %s", name, h)
		}
	}
	// ntt_lanes is @inline and calls a kernel, which does not make it
	// one's helper.
	if h := header(c, "_f_ntt_lanes"); h == "" || strings.Contains(h, "DX_INLINE_KERNEL") || !strings.Contains(h, "DX_INLINE ") {
		t.Errorf("ntt_lanes: %q, want DX_INLINE", h)
	}
	// arm64 has no wide registers: its helpers keep the hint, and the
	// lane operations are inlined there as everywhere.
	a := unit(target.Target{OS: "linux", Arch: "arm64"})
	if h := header(a, "_f_vadd"); h == "" || strings.Contains(h, "DX_INLINE_KERNEL") {
		t.Errorf("arm64's vadd: %q, want DX_INLINE", h)
	}
}
