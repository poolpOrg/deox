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

// TestAesKernelsNoSelect looks at the object code of std/crypto/aes's
// kernels on the CPU's instructions (docs/hwcrypto.md, step 5), built
// by clang at -O2 for amd64 and arm64 from a freestanding build's C:
// each has its instructions, and no conditional move or select, which
// is what a compiler makes of a choice it could take on data. Their
// branches are the loops over the blocks and the rounds, whose counts
// are public.
func TestAesKernelsNoSelect(t *testing.T) {
	clang, err := exec.LookPath(clangPath())
	if err != nil {
		t.Skip("no clang")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	triples := map[string]string{"amd64": "x86_64-linux-gnu", "arm64": "aarch64-linux-gnu"}
	want := map[string][]string{"amd64": {"aesenc", "aesdec"}, "arm64": {"aese", "aesd"}}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			tg, err := target.Parse("none/" + arch)
			if err != nil {
				t.Fatal(err)
			}
			info, errs := checker.CheckDir(checker.Config{StdRoot: std, Target: tg, Test: true, FreestandingTests: true}, filepath.Join(std, "crypto/aes"))
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			c, err := GenerateTests(info)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			header, _ := FreestandingRuntime()
			if err := os.WriteFile(filepath.Join(dir, "deox.h"), []byte(header), 0o644); err != nil {
				t.Fatal(err)
			}
			in := filepath.Join(dir, "aes.c")
			if err := os.WriteFile(in, []byte(c), 0o644); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"--target=" + triples[arch], "-std=gnu11", "-O2", "-S", "-o", "-", "-I" + dir}, target.FreestandingFlags(tg)...)
			out, err := exec.Command(clang, append(args, in)...).CombinedOutput()
			if err != nil {
				t.Fatalf("clang: %v\n%s", err, out)
			}
			for _, k := range []string{"enc_ni", "dec_ni"} {
				body := asmOf(string(out), k)
				if body == "" {
					t.Errorf("no %s in the code made", k)
					continue
				}
				found := false
				for _, line := range strings.Split(body, "\n") {
					f := strings.Fields(line)
					if len(f) == 0 {
						continue
					}
					m := strings.ToLower(f[0])
					for _, w := range want[arch] {
						found = found || strings.HasPrefix(m, w)
					}
					if strings.HasPrefix(m, "cmov") || strings.HasPrefix(m, "set") && arch == "amd64" {
						t.Errorf("%s/%s: %s", arch, k, strings.TrimSpace(line))
					}
					switch m {
					case "csel", "csinc", "csinv", "csneg", "cset", "csetm", "fcsel":
						t.Errorf("%s/%s: %s", arch, k, strings.TrimSpace(line))
					}
				}
				if !found {
					t.Errorf("%s has none of %v:\n%s", k, want[arch], body)
				}
			}
		})
	}
}

// asmOf is the code of the function whose label ends in _name, to the
// next function's label or the end of the section: the body behind the
// scrubbing entry, name_sb, when the function holds secrets (scrub.go),
// as bodyText reads it in C.
func asmOf(asm, name string) string {
	if body := asmLabel(asm, name+"_sb"); body != "" {
		return body
	}
	return asmLabel(asm, name)
}

// asmFuncs are the functions of an assembly listing, by their labels.
func asmFuncs(asm string) []string {
	var out []string
	for _, line := range strings.Split(asm, "\n") {
		if f := strings.Fields(line); len(f) == 1 && strings.HasSuffix(f[0], ":") && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, " ") && !strings.HasPrefix(f[0], ".L") && !strings.HasPrefix(f[0], "L") {
			out = append(out, strings.TrimSuffix(f[0], ":"))
		}
	}
	return out
}

// asmLabel is asmOf for the one label that ends in _name.
func asmLabel(asm, name string) string {
	var sb strings.Builder
	in := false
	for _, line := range strings.Split(asm, "\n") {
		if f := strings.Fields(line); len(f) > 0 && strings.HasSuffix(f[0], ":") && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, " ") {
			label := strings.TrimSuffix(f[0], ":")
			if strings.HasSuffix(label, "_"+name) {
				in = true
				continue
			}
			if !strings.HasPrefix(label, ".L") && !strings.HasPrefix(label, "L") {
				in = false
			}
			continue
		}
		if in {
			if f := strings.Fields(line); len(f) > 0 && (f[0] == ".size" || f[0] == ".cfi_endproc") {
				in = false
				continue
			}
			sb.WriteString(line + "\n")
		}
	}
	return sb.String()
}

// TestWideKernelsRegisters looks at the object code of the 256- and
// 512-bit kernels of std/crypto/internal/aesgcm_hw (#456), built
// by clang at -O2 for amd64 from a freestanding build's C: each has its
// instruction on the registers of its width, ymm or zmm, which is what
// says a Simd[u8, 32] or a Simd[u8, 64] is one register in a @cpu
// function compiled for vaes, vclmul and avx512; and gcm128, @cpu("aes",
// "clmul"), shuffles its bytes with pshufb, which `aes` brings SSSE3 for;
// SHA-512's compress_avx2 rotates with BMI2's rorx, and its rounds_ni
// runs Intel's SHA512 instructions on ymm; ML-DSA's and ML-KEM's
// NTTs multiply on ymm, VPMULUDQ and VPMULLD; and X25519's ladder in
// radix 2^64 has ADX's two carry chains.
func TestWideKernelsRegisters(t *testing.T) {
	clang, err := exec.LookPath(clangPath())
	if err != nil {
		t.Skip("no clang")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	tg, err := target.Parse("none/amd64")
	if err != nil {
		t.Fatal(err)
	}
	kernels := map[string][][3]string{
		"crypto/internal/aesgcm_hw": {
			{"ctr512", "vaesenc", "%zmm"}, {"ctr256", "vaesenc", "%ymm"},
			{"ghash512", "vpclmulqdq", "%zmm"}, {"ghash256", "vpclmulqdq", "%ymm"},
			{"seal512", "vaesenc", "%zmm"}, {"seal512", "vpclmulqdq", "%zmm"},
			{"open512", "vaesenc", "%zmm"}, {"open512", "vpclmulqdq", "%zmm"},
			{"seal256", "vaesenc", "%ymm"}, {"seal256", "vpclmulqdq", "%ymm"},
			{"open256", "vaesenc", "%ymm"}, {"open256", "vpclmulqdq", "%ymm"},
			{"gcm128", "pshufb", "%xmm"},
			{"ctrle512", "vaesenc", "%zmm"}, {"ctrle256", "vaesenc", "%ymm"},
		},
		"crypto/internal/polyval": {{"blocks512", "vpclmulqdq", "%zmm"}, {"blocks256", "vpclmulqdq", "%ymm"}},
		// rounds_ni, or the caller Apple's clang 17 inlines it into.
		"crypto/sha512":           {{"compress_avx2", "rorx", "%r"}, {"rounds_ni|compress_ni|blocks_ni", "vsha512rnds2", "%ymm"}, {"rounds_ni|compress_ni|blocks_ni", "vsha512msg2", "%ymm"}},
		"crypto/internal/keccak4": {{"permute_avx2", "vpxor", "%ymm"}},
		"crypto/mldsa":            {{"ntt_avx2", "vpmuludq", "%ymm"}, {"inverse_ntt_avx2", "vpmuludq", "%ymm"}},
		"crypto/mlkem":            {{"ntt_avx2", "vpmulld", "%ymm"}, {"inverse_ntt_avx2", "vpmulld", "%ymm"}, {"mul_acc_public_avx2", "vpmulld", "%ymm"}},
		// The ladder in radix 2^64, its asm blocks inlined: both carry
		// chains of the products.
		"crypto/curve25519": {{"x25519_adx", "adcx", "r"}, {"x25519_adx", "adox", "r"}, {"x25519_adx", "mulx", "r"}},
	}
	// ML-DSA's and ML-KEM's tests import task, which a freestanding
	// build has not: their kernels are reached from a program instead.
	mains := map[string]string{
		"crypto/mldsa": `import "crypto/mldsa"
fn main() {
    let sk = mldsa.private_key65("0123456789abcdef0123456789abcdef") or panic("seed")
    let sig = sk.sign_deterministic("message", "") or panic("sign")
    if !sk.public_key().verify("message", sig, "") { panic("verify") }
}
`,
		"crypto/mlkem": `import "crypto/mlkem"
fn main() {
    let dk = mlkem.decapsulation_key768("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef") or panic("seed")
    let mut ct = ""
    for i in 0..1088 as int { ct.push_byte(u8.truncate(i)) }
    discard dk.decapsulate(ct) or panic("decapsulate")
}
`,
	}
	for pkg, ks := range kernels {
		var c string
		if src, ok := mains[pkg]; ok {
			info, errs := checker.Check(checker.Config{StdRoot: std, Target: tg}, "main.dx", []byte(src))
			if len(errs) > 0 {
				t.Fatalf("check %s: %v", pkg, errs[0])
			}
			c, err = Generate(info)
		} else {
			info, errs := checker.CheckDir(checker.Config{StdRoot: std, Target: tg, Test: true, FreestandingTests: true}, filepath.Join(std, pkg))
			if len(errs) > 0 {
				t.Fatalf("check %s: %v", pkg, errs[0])
			}
			c, err = GenerateTests(info)
		}
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		header, _ := FreestandingRuntime()
		if err := os.WriteFile(filepath.Join(dir, "deox.h"), []byte(header), 0o644); err != nil {
			t.Fatal(err)
		}
		in := filepath.Join(dir, "k.c")
		if err := os.WriteFile(in, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
		args := append([]string{"--target=x86_64-linux-gnu", "-std=gnu11", "-O2", "-S", "-o", "-", "-I" + dir}, target.FreestandingFlags(tg)...)
		// curve25519's asm blocks are in Intel's syntax, which makes
		// the listing Intel's too; the others' registers are read in
		// AT&T's.
		args = append(args, AsmFlags(tg, c)...)
		out, err := exec.Command(clang, append(args, in)...).CombinedOutput()
		if err != nil {
			t.Fatalf("clang %s: %v\n%s", pkg, err, out)
		}
		for _, k := range ks {
			// k[0] names the kernel, then the functions it may be
			// inlined into, which hold its instructions instead.
			var body string
			for _, name := range strings.Split(k[0], "|") {
				if body = asmOf(string(out), name); body != "" {
					break
				}
			}
			if body == "" {
				t.Errorf("no %s in the code made for %s; its functions are %s", k[0], pkg, strings.Join(asmFuncs(string(out)), " "))
				continue
			}
			found := false
			for _, line := range strings.Split(body, "\n") {
				f := strings.Fields(line)
				if len(f) > 1 && strings.HasPrefix(f[0], k[1]) && strings.Contains(line, k[2]) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s has no %s on %s registers", k[0], k[1], k[2])
			}
		}
	}
}
