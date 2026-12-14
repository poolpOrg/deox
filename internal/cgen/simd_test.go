package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// simdSecretWant is what ok/simdsecret.dx prints: the lanes of a
// quarter round on secret lanes, a byte of them reinterpreted, a lane
// truncated and one written, as the scalar computation gives them.
const simdSecretWant = "55050498 52166914 2 3 4 16909060\n"

// simdWant is what ok/simd.dx prints: each operation's vector result
// beside the scalar loop's verdict, the same under every lowering.
const simdWant = "[1.5, 3, 4.5, 6] true 4.5\n" +
	"[1, 2, 3, 4] true [-1, -2, -3, -4]\n" +
	"[5, -8, 150, 2147482400] true [21, -9, 300, 0]\n" +
	"[2, 5, 68, 88] [7, -3, -18, 2147483512] [5, -8, -86, 2147483424] [-8, 2, -101, -2147483001]\n" +
	"[28, -12, 400, -2592] [3, -2, 50, 1073741500] [2, 5, -50, 600]\n" +
	"[9, 2, 50, 2147483600] [9, 2, 50, 2147483600] false\n" +
	"[5, -8, 150, 2147482400] [49, 9, 10000, 419904]\n" +
	"[true, true, false, false] true false 2 3 0\n" +
	"[1, 2, 0.5, 0.5] [0.5, 0.5, 3, 4] [false, false, false, false] [true, true, true, true] [false, false, false, false]\n" +
	"true 4 false 15 true\n" +
	"[255, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 255] true\n" +
	"[240, 247, 248, 249, 250, 251, 252, 253, 254, 255, 0, 1, 2, 3, 4, 245] [0, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0, 0, 0, 0, 0, 0]\n" +
	"[1, 2, 3, 4] [10, 20, 30, 40] [127, -128, 5, -5] [0, 1, 255, 65]\n" +
	"[true, true, false, false] true false\n" +
	"[2.25, 1.5625] [8, 9, 10, 77] 85\n" +
	"false [false, true] [true, false] true true\n" +
	"-159.03 true true\n" +
	"[3, 9, 9, 0, 10, 20, 30, 40] 41\n" +
	"[4, 4, 1, 2, 3, 3, 2, 1] true [1, 10, 2, 20] true\n" +
	"[4, 3, 2, 1] true [3, 2] [7, 7]\n" +
	"0 true 1\n" +
	"3.6 true 0.1 0.8\n" +
	"[1, 3, -2.5, -7.25] true [1, 3, 0.5, 2.5] true [nan, nan, -3.75, -15.625] true\n" +
	"-2.5 3 nan 1\n" +
	"true [-0, -0] [0, 0] -0 0\n" +
	"[-8.67362e-19, -8.67362e-19] [0, 0] [3.25, 3.25]\n" +
	"[2.5, 2.5, 0, 1] [nan, 1.58114, -0, nan] [-3, 2, -0, -1] [-2, 3, -0, -1] [-2, 2, -0, -1] [-3, 3, -0, -1]\n" +
	"true true true true true true\n" +
	"[1.41421, 1.73205, 0.316228, 1e+15] true [1073741824, 1077936128, 1036831949, 1900671690] true true\n" +
	"[1, 2, 256, 305419896] true [8589934593, 1311768464867721472] [1, 1, 1, 1]\n" +
	"[5, 7, 32767, 3, 0, 1, 1, 100] [-5, -1, -32767, 0, 0, -32767, -1, -5] [100, 7, 1, 3, 3, 1, 7, 100] true -32662 true -32767 100\n" +
	"240 3 -120\n"

// simdFirstWant is what ok/simdfirst.dx prints: load_first, store_first
// and Mask.prefix agreed with the scalar loop for every count, offset,
// lane type and width (docs/simd-masked.md).
const simdFirstWant = "62146 cases agree\n"

// simdHalfWant is what ok/simdhalf.dx prints: a few lanes of f16 and
// bf16, after the random lanes agreed with their scalars.
const simdHalfWant = "[0.0999756, 1.5, -2, inf] [inf, -2, 1.5, 0.0999756] [1.5, 0.0999756] 0.800781 [11878, 15872, 49152, 31744]\n" +
	"[nan, nan, nan, nan] [-0, -0, -0, -0] [0.0999756, 1.5, -2, inf] true\n" +
	"same\n"

// tensorKernelsWant is what ok/tensorkernels.dx prints: checksums of
// the bits of std/tensor's f32 and f64 kernels, which fix the order of
// their sums (docs/tensors.md, step 4) and so are the same everywhere,
// and of the f16 and bf16 ones around them (step 6).
const tensorKernelsWant = "matmul 3x5x7: 15801413559033353050 11124528859260021459\n" +
	"matmul 5x17x9: 5433758561079570114 5735586077352583029\n" +
	"matmul 2x9x130: 11706094075840299965 16334182942152989472\n" +
	"matmul 64x256x128: 10656567071985681950 11941369280436084494\n" +
	"sum 9354104958390137991 5956443836349751799\n" +
	"max 270.162 270.162\n" +
	"softmax 632319071136286869 15022700282594027528\n" +
	"f16 matmul 3043192038733179840 10448547605487165848\n" +
	"f16 to f32 9041514931657505789 12231234424695069693\n"

// TestSimdLowerings builds ok/simd.dx with every C compiler there is,
// gcc and clang where they are both installed, once as GNU C vector
// code and once in the portable form, a loop over the lanes, which is
// what a compiler without vectors gets (docs/simd.md). Each build
// prints what the scalar loops say it must, so the two forms agree bit
// for bit with each other and with the scalars. The C of the vector
// form is checked to use vectors, and each build to be the form asked
// for. ok/tensorkernels.dx, std/tensor's vector kernels, is built the
// same ways and prints the same bits in each, as does ok/simdhalf.dx,
// lanes of f16 and bf16 against their scalars (docs/f16.md, step 3).
func TestSimdLowerings(t *testing.T) {
	needCC(t)
	compilers := []string{target.HostCCEnv(target.OnPath)}
	for _, cc := range []string{"gcc", "clang"} {
		if p, err := exec.LookPath(cc); err == nil && !strings.Contains(strings.Join(compilers, " "), p) {
			compilers = append(compilers, cc)
		}
	}
	for _, prog := range []struct{ file, want string }{
		{"simd.dx", simdWant},
		{"tensorkernels.dx", tensorKernelsWant},
		{"simdhalf.dx", simdHalfWant},
		{"simdsecret.dx", simdSecretWant},
		{"simdfirst.dx", simdFirstWant},
	} {
		src, err := os.ReadFile("../checker/testdata/ok/" + prog.file)
		if err != nil {
			t.Fatal(err)
		}
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, prog.file, src)
		if len(errs) > 0 {
			t.Fatalf("check %s: %v", prog.file, errs[0])
		}
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		if prog.file == "simd.dx" && !strings.Contains(c, "vector_size(16), aligned(4)") {
			t.Errorf("the C declares no Simd[f32, 4] as a vector aligned as its lane")
		}
		for _, cc := range compilers {
			for _, form := range []struct {
				name    string
				flags   []string
				vectors int
			}{
				{"vectors", nil, 1},
				{"portable", []string{"-DDX_SIMD_PORTABLE"}, 0},
			} {
				t.Run(strings.TrimSuffix(prog.file, ".dx")+"/"+filepath.Base(cc)+"/"+form.name, func(t *testing.T) {
					t.Parallel()
					// The build is the form asked for, or it does not build.
					unit := c + fmt.Sprintf("\n#if DX_SIMD_VECTORS != %d\n#error \"not the %s form\"\n#endif\n", form.vectors, form.name)
					bin := compileCWith(t, cc, form.flags, unit)
					out, err := exec.Command(bin).CombinedOutput()
					if err != nil {
						t.Fatalf("run: %v\n%s", err, out)
					}
					if string(out) != prog.want {
						t.Errorf("got:\n%s\nwant:\n%s", out, prog.want)
					}
				})
			}
		}
	}
}

// TestSimdTraps checks that an integer lane traps as a scalar does, in
// both forms of the C backend and under the LLVM backend: an
// overflowing add, a negation of the minimum, a shift
// past the lane's width, a lane index out of range, the abs of the
// minimum and a sum that does not fit its lane.
func TestSimdTraps(t *testing.T) {
	needCC(t)
	cases := []struct {
		name, body, panic string
	}{
		{"add", "let a = [2147483647, 0, 0, 0] as Simd[i32, 4]\n    println(f\"{a + Simd[i32, 4].splat(1)}\")", "integer overflow in +"},
		{"sub", "let a = Simd[u16, 8].splat(1)\n    println(f\"{a - Simd[u16, 8].splat(2)}\")", "integer overflow in -"},
		{"mul", "let a = Simd[i8, 16].splat(16)\n    println(f\"{a * a}\")", "integer overflow in *"},
		{"neg", "let a = [0, -9223372036854775807 - 1] as Simd[i64, 2]\n    println(f\"{-a}\")", "integer overflow in -"},
		{"shift", "let a = Simd[u32, 4].splat(1)\n    let n = 32\n    println(f\"{a << n}\")", "shift count out of range"},
		{"lane", "let a = Simd[f64, 2].splat(1.0)\n    let i: int = 2\n    println(f\"{a[i]}\")", "index out of range"},
		{"load", "let xs = List.filled(7, 1 as u8)\n    println(f\"{Simd[u8, 4].load(xs[..], 4)}\")", "index out of range"},
		{"load-wrap", "let xs = List.filled(7, 1 as u8)\n    let i = int.wrapping_sub(0, 1)\n    println(f\"{Simd[u8, 4].load(xs[..], i)}\")", "index out of range"},
		{"abs", "let a = [-32768, 1] as Simd[i16, 2]\n    println(f\"{a.abs()}\")", "integer overflow in -"},
		{"sum", "let a = Simd[i8, 4].splat(-60)\n    println(f\"{a.reduce_sum()}\")", "integer overflow in reduce_sum"},
		{"sum-unsigned", "let a = Simd[u64, 2].splat(9223372036854775808)\n    println(f\"{a.reduce_sum()}\")", "integer overflow in reduce_sum"},
		{"store", "let mut xs: List[f64] = List.filled(7, 0.0)\n    let mut s: []f64 = xs[1..]\n    Simd[f64, 2].splat(1.0).store(&s, 5)", "index out of range"},
		{"load_first-count", "let xs = List.filled(9, 1 as u8)\n    let n = 5\n    println(f\"{Simd[u8, 4].load_first(xs[..], 0, n)}\")", "lane count out of range"},
		{"load_first-negative", "let xs = List.filled(9, 1 as u8)\n    let n = -1\n    println(f\"{Simd[u8, 4].load_first(xs[..], 0, n)}\")", "lane count out of range"},
		{"load_first-past", "let xs = List.filled(9, 1 as u8)\n    let i = 7\n    println(f\"{Simd[u8, 4].load_first(xs[..], i, 3)}\")", "index out of range"},
		{"load_first-below", "let xs = List.filled(9, 1 as u8)\n    let i = -1\n    println(f\"{Simd[u8, 4].load_first(xs[..], i, 1)}\")", "index out of range"},
		{"load_first-wrap", "let xs = List.filled(9, 1 as u8)\n    let i = 9223372036854775807\n    println(f\"{Simd[u8, 4].load_first(xs[..], i, 2)}\")", "index out of range"},
		{"store_first-past", "let mut xs: List[f64] = List.filled(7, 0.0)\n    let i = 6\n    Simd[f64, 2].splat(1.0).store_first(&xs[..], i, 2)", "index out of range"},
		{"store_first-count", "let mut xs: List[f64] = List.filled(7, 0.0)\n    let n = 3\n    Simd[f64, 2].splat(1.0).store_first(&xs[..], 0, n)", "lane count out of range"},
		{"prefix-count", "let n = 9\n    println(f\"{Mask[u16, 8].prefix(n)}\")", "lane count out of range"},
	}
	for _, tc := range cases {
		for _, form := range []struct {
			name  string
			flags []string
		}{{"vectors", nil}, {"portable", []string{"-DDX_SIMD_PORTABLE"}}, {"llvm", nil}} {
			t.Run(tc.name+"/"+form.name, func(t *testing.T) {
				t.Parallel()
				if _, err := exec.LookPath(clangPath()); form.name == "llvm" && err != nil {
					t.Skip("no clang")
				}
				src := "fn main() {\n    " + tc.body + "\n}\n"
				info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "trap.dx", []byte(src))
				if len(errs) > 0 {
					t.Fatalf("check: %v", errs[0])
				}
				var bin string
				if form.name == "llvm" {
					c, ll, err := GenerateLLVM(info)
					if err != nil {
						t.Fatal(err)
					}
					bin = compileLLVM(t, c, ll)
				} else {
					c, err := Generate(info)
					if err != nil {
						t.Fatal(err)
					}
					bin = compileCWith(t, target.HostCCEnv(target.OnPath), form.flags, c)
				}
				out, err := exec.Command(bin).CombinedOutput()
				if err == nil {
					t.Fatalf("ran to the end:\n%s", out)
				}
				if !strings.Contains(string(out), "panic: "+tc.panic) {
					t.Errorf("got:\n%s\nwant a panic %q", out, tc.panic)
				}
			})
		}
	}
}

// TestSimdLoadsProven checks that the loads of ok/simd.dx's dot, which
// the checker proves within their slices (docs/simd.md, "Bounds"), are
// compiled as copies with no check: dot's C calls no load, whose body
// is the check, and has no dx_bounds.
func TestSimdLoadsProven(t *testing.T) {
	src, err := os.ReadFile("../checker/testdata/ok/simd.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "simd.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(c, "dot(dxt_slice_f32 p_xs, dxt_slice_f32 p_ys) {")
	if start < 0 {
		t.Fatalf("no dot in the C")
	}
	body := c[start:]
	body = body[strings.Index(body, "{"):]
	body = body[:strings.Index(body, "\n}\n")]
	if strings.Contains(body, "dx_bounds") || strings.Contains(body, "dxf_Simd_load") {
		t.Errorf("dot checks a load it was proven to need no check for:\n%s", body)
	}
	if !strings.Contains(body, "__builtin_memcpy(&r_.a") {
		t.Errorf("dot loads no lanes with a copy:\n%s", body)
	}
	if !strings.Contains(c, "dxf_Simd_load__f32_4(") {
		t.Errorf("the load main checks is not a call of the checked builtin")
	}
}

// compileCWith is compileC with a C compiler of the test's choosing and
// flags of its own.
func compileCWith(t *testing.T, cc string, extra []string, c string) string {
	t.Helper()
	host := target.Host()
	flags := append([]string{"-std=gnu11", "-O1"}, host.ThreadFlags()...)
	flags = append(flags, host.CFlags()...)
	flags = append(flags, "-Wno-unused", "-Wno-parentheses-equality")
	flags = append(flags, envCFlags()...)
	flags = append(flags, extra...)
	key := sharedKey("c", cc, strings.Join(flags, " "), c)
	return sharedBuild(t, key, func(dir, bin string) string {
		rtObj, include, fail := sharedRuntimeObject(cc, flags)
		if fail != "" {
			return fail
		}
		src := filepath.Join(dir, "prog.c")
		if err := os.WriteFile(src, []byte(c), 0o644); err != nil {
			return err.Error()
		}
		args := append(append([]string{}, flags...), AsmFlags(host, c)...)
		args = append(args, "-o", bin, src, rtObj, "-I", include, "-lm")
		args = append(args, host.LDFlags()...)
		if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
			return fmt.Sprintf("%s: %v\n%s", cc, err, out)
		}
		return ""
	})
}

// TestClonesC checks the C of testdata/clones.dx for linux/amd64: a
// copy of mix for the baseline and one for each level, under the
// target attribute, a pointer the constructor sets from the CPU's level
// (the highest first), and mix forwarding through it; and that a
// target with no x86-64 levels compiles mix once. TestPrograms and
// TestLLVMBackend run it.
func TestClonesC(t *testing.T) {
	src, err := os.ReadFile("testdata/clones.dx")
	if err != nil {
		t.Fatal(err)
	}
	gen := func(tg target.Target) string {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, "clones.dx", src)
		if len(errs) > 0 {
			t.Fatalf("check: %v", errs[0])
		}
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := gen(target.Target{OS: "linux", Arch: "amd64"})
	for _, want := range []string{
		"static dxt_tup_f64_u64 dxe_main_f_mix__base(",
		`DX_CPU_TARGET("arch=x86-64-v3") static dxt_tup_f64_u64 dxe_main_f_mix__v3(`,
		`DX_CPU_TARGET("arch=x86-64-v4") static dxt_tup_f64_u64 dxe_main_f_mix__v4(`,
		"*dxe_main_f_mix__ptr = dxe_main_f_mix__base;",
		"if (level >= 4) { dxe_main_f_mix__ptr = dxe_main_f_mix__v4; return; }\n\tif (level >= 3) { dxe_main_f_mix__ptr = dxe_main_f_mix__v3; return; }",
		"return dxe_main_f_mix__ptr(p_xs, p_k);",
		"dxe_main_Counter_m_bump__ptr(self, p_by);",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("the C for linux/amd64 has no %q", want)
		}
	}
	// The C unit decides by its macros: an arm64 build of the same C
	// takes the #else, the function as written.
	if !strings.Contains(c, "#if DX_CPU_KERNELS && defined(__x86_64__)") {
		t.Errorf("the copies are not kept to x86-64")
	}
}

// TestSimdHalfInIR reads the IR of ok/simdhalf.dx (docs/f16.md, step
// 3): its functions are the IR's, a vector of f16 widens and rounds
// through <N x half> on arm64 and through the runtime's conversions
// elsewhere, a vector of bf16 in integer instructions on both, and
// LLVM's bfloat is never used.
func TestSimdHalfInIR(t *testing.T) {
	src, err := os.ReadFile("../checker/testdata/ok/simdhalf.dx")
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"arm64", "amd64"} {
		cfg := checker.Config{StdRoot: "../../std", Target: target.Target{OS: "linux", Arch: arch}}
		info, errs := checker.Check(cfg, "simdhalf.dx", src)
		if len(errs) > 0 {
			t.Fatalf("check: %v", errs[0])
		}
		_, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		for _, f := range []string{"f_check16", "f_checkb", "f_check32"} {
			if !regexp.MustCompile(`(?m)^define .*@ll_dxe_main_` + f + `\(`).MatchString(ll) {
				t.Errorf("%s: %s is not in the IR", arch, f)
			}
		}
		native := strings.Contains(ll, "fpext <8 x half>") && strings.Contains(ll, "fptrunc <32 x float>")
		if arch == "arm64" && !native {
			t.Errorf("arm64: a Simd of f16 does not convert through <N x half>")
		}
		if arch == "amd64" && (native || !strings.Contains(ll, "@dxb_rt_f16_from_f32(")) {
			t.Errorf("amd64: a Simd of f16 does not convert through the runtime")
		}
		if !strings.Contains(ll, "shl <16 x i32>") || !strings.Contains(ll, "fadd <16 x float>") {
			t.Errorf("%s: a Simd of bf16 is not widened in integer instructions and added as floats", arch)
		}
		if strings.Contains(ll, "bfloat") {
			t.Errorf("%s: the IR uses LLVM's bfloat", arch)
		}
	}
}
