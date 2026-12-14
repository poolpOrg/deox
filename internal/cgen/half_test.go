package cgen

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/types"
)

// halfWant is what ok/half.dx prints.
const halfWant = "0.0999756 0.100098 2e66 3dcd 2e66\n" +
	"65504 -65504 0.000976562 3.38953e+38 0.0078125\n" +
	"3f800000 c000000000000000 3.14159 31743\n" +
	"3c01 5381\n" +
	"3c00 3c01\n" +
	"1.09961 0.899902 0.0999756 10 -0.0999756 true true true\n" +
	"0.0999756 0.0999756 0.100098 0.100098 300 255\n" +
	"2048 1.09951e+12 inf -inf 5.96046e-08\n" +
	"false inf -inf inf\n" +
	"6.5 1.5 2.5 true 0.1      0.1\n" +
	"2 true\n" +
	"1 true\n" +
	"0 0 5 2\n" +
	"0.75 0.300781 1.5 1.5 0.0999756 -1 -3 3\n" +
	"same\n"

// halfHarness runs the runtime's conversions and arithmetic of the
// 16-bit floats (deox_core.h) on records read from standard input: an
// operation and a 64-bit operand, answered with a 64-bit result.
const halfHarness = `#include <stdio.h>
#include <string.h>
#include "deox_core.h"
#if DX_HALF_HW != FORM
#error "not the form asked for"
#endif
void dx_panic_cstr(const char *msg) { (void)msg; __builtin_trap(); }

static uint64_t f32b(dx_f32 f) { uint32_t u; memcpy(&u, &f, 4); return u; }
static dx_f32 bf32(uint64_t u) { uint32_t w = (uint32_t)u; dx_f32 f; memcpy(&f, &w, 4); return f; }
static dx_f64 bf64(uint64_t u) { dx_f64 d; memcpy(&d, &u, 8); return d; }

int main(void) {
	unsigned char rec[9];
	while (fread(rec, 1, 9, stdin) == 9) {
		uint64_t v, r = 0;
		memcpy(&v, rec + 1, 8);
		dx_f16 ha = { (uint16_t)v }, hb = { (uint16_t)(v >> 16) };
		dx_bf16 ba = { (uint16_t)v }, bb = { (uint16_t)(v >> 16) };
		switch (rec[0]) {
		case 0: r = f32b(dx_f16_to_f32(ha)); break;
		case 1: r = dx_f16_from_f32(bf32(v)).bits; break;
		case 2: r = f32b(dx_bf16_to_f32(ba)); break;
		case 3: r = dx_bf16_from_f32(bf32(v)).bits; break;
		case 4: r = dx_f16_from_f64(bf64(v)).bits; break;
		case 5: r = dx_bf16_from_f64(bf64(v)).bits; break;
		case 6: r = dx_f16_from_i128((int64_t)v).bits; break;
		case 7: r = dx_bf16_from_i128((int64_t)v).bits; break;
		case 8: r = dx_bf16_from_u128(v).bits; break;
		case 10: r = dx_f16_add(ha, hb).bits; break;
		case 11: r = dx_f16_sub(ha, hb).bits; break;
		case 12: r = dx_f16_mul(ha, hb).bits; break;
		case 13: r = dx_f16_div(ha, hb).bits; break;
		case 14: r = dx_bf16_add(ba, bb).bits; break;
		case 15: r = dx_bf16_sub(ba, bb).bits; break;
		case 16: r = dx_bf16_mul(ba, bb).bits; break;
		case 17: r = dx_bf16_div(ba, bb).bits; break;
		}
		fwrite(&r, 8, 1, stdout);
	}
	return 0;
}
`

type halfCase struct {
	op byte
	v  uint64
}

// halfCases are the operands: every 16-bit value each way, every
// halfway point between two neighbours with the values just beside it,
// in f32, in f64 and as integers, and random operations.
func halfCases() []halfCase {
	var cs []halfCase
	rng := rand.New(rand.NewSource(79))
	add := func(op byte, v uint64) { cs = append(cs, halfCase{op, v}) }
	for _, k := range []types.BasicKind{types.F16, types.BF16} {
		from32, from64, toF32 := byte(1), byte(4), byte(0)
		if k == types.BF16 {
			from32, from64, toF32 = 3, 5, 2
		}
		for u := 0; u < 1<<16; u++ {
			add(toF32, uint64(u))
			x := types.HalfFromBits(k, uint16(u))
			if math.IsNaN(x) || math.IsInf(x, 0) || math.Signbit(x) {
				continue
			}
			next := types.HalfFromBits(k, uint16(u+1))
			if math.IsInf(next, 0) {
				next = x + (x - types.HalfFromBits(k, uint16(u-1)))
			}
			// The code is the same for either sign: negative values on
			// a stride.
			signs := []float64{1}
			if u%7 == 0 {
				signs = append(signs, -1)
			}
			for _, sign := range signs {
				mid := sign * (x + next) / 2
				f := float32(mid)
				for _, g := range []float32{float32(sign * x), f, math.Nextafter32(f, float32(math.Inf(1))), math.Nextafter32(f, float32(math.Inf(-1)))} {
					add(from32, uint64(math.Float32bits(g)))
				}
				for _, d := range []float64{math.Nextafter(mid, math.Inf(1)), math.Nextafter(mid, math.Inf(-1))} {
					add(from64, math.Float64bits(d))
				}
			}
		}
		for _, d := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64, -math.MaxFloat64, math.SmallestNonzeroFloat64, 0, math.Copysign(0, -1), math.MaxFloat32, 1e-45} {
			add(from32, uint64(math.Float32bits(float32(d))))
			add(from64, math.Float64bits(d))
		}
		for i := 0; i < 20000; i++ {
			add(from32, uint64(rng.Uint32()))
			add(from64, rng.Uint64())
		}
	}
	// Integers: around the halfway points of bf16 above 2^24, where an
	// integer rounded to f32 first would round twice.
	for e := 24; e < 64; e++ {
		for i := 0; i < 64; i++ {
			m := uint64(rng.Intn(128)|128)<<1 | 1 // 8 bits and the half
			if e-8 < 0 {
				continue
			}
			mid := m << (e - 8)
			for _, d := range []int64{-1, 0, 1} {
				n := mid + uint64(d)
				add(8, n)
				if n < 1<<63 {
					add(7, n)
					add(7, uint64(-int64(n)))
					add(6, n)
				}
			}
		}
	}
	for _, n := range []int64{0, 1, -1, 2049, 65519, 65520, -65520, math.MaxInt64, math.MinInt64} {
		add(6, uint64(n))
		add(7, uint64(n))
	}
	add(8, math.MaxUint64)
	for op := byte(10); op <= 17; op++ {
		special := []uint16{0, 0x8000, 0x3c00, 0x7c00, 0xfc00, 0x7e00, 0x0001, 0x7bff, 0x3f80, 0x7f80, 0x7f7f, 0x0080}
		for _, a := range special {
			for _, b := range special {
				add(op, uint64(a)|uint64(b)<<16)
			}
		}
		for i := 0; i < 30000; i++ {
			add(op, uint64(rng.Uint32()))
		}
	}
	return cs
}

// halfRef is the reference answer for a case, written with math/big;
// ok is false where only a NaN is required, whatever its bits.
func halfRef(c halfCase) (uint64, bool) {
	k := types.F16
	switch c.op {
	case 2, 3, 5, 7, 8, 14, 15, 16, 17:
		k = types.BF16
	}
	round := func(x float64) (uint64, bool) {
		if math.IsNaN(x) {
			return 0, false
		}
		return uint64(types.HalfBits(k, x)), true
	}
	switch c.op {
	case 0, 2:
		x := types.HalfFromBits(k, uint16(c.v))
		if math.IsNaN(x) {
			return 0, false
		}
		return uint64(math.Float32bits(float32(x))), true
	case 1, 3:
		return round(types.RoundHalfFloat64(k, float64(math.Float32frombits(uint32(c.v)))))
	case 4, 5:
		return round(types.RoundHalfFloat64(k, math.Float64frombits(c.v)))
	case 6, 7:
		return round(types.RoundHalf(k, new(big.Rat).SetInt64(int64(c.v))))
	case 8:
		return round(types.RoundHalf(k, new(big.Rat).SetInt(new(big.Int).SetUint64(c.v))))
	}
	a, b := types.HalfFromBits(k, uint16(c.v)), types.HalfFromBits(k, uint16(c.v>>16))
	var fl float64 // for what is not finite, and the sign of a zero
	op := (c.op - 10) % 4
	switch op {
	case 0:
		fl = a + b
	case 1:
		fl = a - b
	case 2:
		fl = a * b
	case 3:
		fl = a / b
	}
	if math.IsNaN(a) || math.IsNaN(b) || math.IsInf(a, 0) || math.IsInf(b, 0) || (op == 3 && b == 0) {
		return round(fl)
	}
	ra, rb := new(big.Rat).SetFloat64(a), new(big.Rat).SetFloat64(b)
	var r *big.Rat
	switch op {
	case 0:
		r = ra.Add(ra, rb)
	case 1:
		r = ra.Sub(ra, rb)
	case 2:
		r = ra.Mul(ra, rb)
	case 3:
		r = ra.Quo(ra, rb)
	}
	x := types.RoundHalf(k, r)
	if x == 0 {
		x = math.Copysign(0, fl)
	}
	return round(x)
}

// TestHalfConversions holds the runtime's conversions and arithmetic
// of the 16-bit floats to a reference written with math/big, in each
// form the C compilers present build: the processor's conversions
// where they are, and the integer code.
func TestHalfConversions(t *testing.T) {
	needCC(t)
	cases := halfCases()
	if testing.Short() {
		// A quick run takes one case in eight.
		var some []halfCase
		for i := 0; i < len(cases); i += 8 {
			some = append(some, cases[i])
		}
		cases = some
	}
	var in bytes.Buffer
	for _, c := range cases {
		in.WriteByte(c.op)
		binary.Write(&in, binary.LittleEndian, c.v)
	}
	include, err := filepath.Abs("runtime")
	if err != nil {
		t.Fatal(err)
	}
	type form struct {
		name  string
		flags []string
		hw    int
	}
	forms := []form{{"portable", []string{"-DDX_HALF_PORTABLE"}, 0}}
	switch runtime.GOARCH {
	case "arm64":
		forms = append(forms, form{"hardware", nil, 1})
	case "amd64":
		forms = append(forms, form{"integer", nil, 0}, form{"f16c", []string{"-mf16c"}, 1})
	}
	compilers := []string{target.HostCCEnv(target.OnPath)}
	for _, cc := range []string{"gcc", "clang"} {
		if p, err := exec.LookPath(cc); err == nil && p != compilers[0] {
			compilers = append(compilers, cc)
		}
	}
	type ref struct {
		v     uint64
		exact bool
	}
	refs := make([]ref, len(cases))
	for i, c := range cases {
		refs[i].v, refs[i].exact = halfRef(c)
	}
	for _, cc := range compilers {
		for _, f := range forms {
			cc, f := cc, f
			t.Run(filepath.Base(cc)+"/"+f.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				src, bin := filepath.Join(dir, "h.c"), filepath.Join(dir, "h")
				if err := os.WriteFile(src, []byte(halfHarness), 0o644); err != nil {
					t.Fatal(err)
				}
				args := append([]string{"-std=gnu11", "-O1", fmt.Sprintf("-DFORM=%d", f.hw), "-I", include, "-o", bin, src}, f.flags...)
				if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
					if f.hw == 1 {
						t.Skipf("no _Float16 in %s (gcc before 12): %s", cc, out)
					}
					t.Fatalf("%v\n%s", err, out)
				}
				cmd := exec.Command(bin)
				cmd.Stdin = bytes.NewReader(in.Bytes())
				out, err := cmd.Output()
				if err != nil || len(out) != 8*len(cases) {
					t.Fatalf("%v, %d bytes", err, len(out))
				}
				bad := 0
				for i, c := range cases {
					got := binary.LittleEndian.Uint64(out[8*i:])
					if refs[i].exact && got == refs[i].v {
						continue
					}
					if !refs[i].exact && halfIsNaN(c.op, got) {
						// Any NaN: which payload an operation keeps is
						// the processor's, as for every float.
						continue
					}
					if bad++; bad <= 10 {
						t.Errorf("op %d of %#x: got %#x, want %#x", c.op, c.v, got, refs[i].v)
					}
				}
			})
		}
	}
}

// halfIsNaN reports whether the result of operation op is a NaN.
func halfIsNaN(op byte, got uint64) bool {
	switch {
	case op == 0 || op == 2:
		return math.IsNaN(float64(math.Float32frombits(uint32(got))))
	case op == 2 || op == 3 || op == 5 || op == 7 || op == 8 || (op >= 14 && op <= 17):
		return math.IsNaN(types.HalfFromBits(types.BF16, uint16(got)))
	}
	return math.IsNaN(types.HalfFromBits(types.F16, uint16(got)))
}

// TestHalfLLVM reads the IR of ok/half.dx (docs/f16.md, step 2): its
// functions are the IR's, not left to the C unit; on arm64 an f16
// converts through the IR's half, which is the processor's fcvt, and
// elsewhere through the runtime's conversions, as the C backend's do;
// a bf16 converts in integer instructions everywhere; a conversion
// from 64 bits rounds once, in the runtime; and a debug build
// describes both as 16-bit floats. TestLLVMBackend runs the program
// against the C backend's build, and cmd/deox's TestCrossBuildRuns
// under the other architecture's qemu.
func TestHalfLLVM(t *testing.T) {
	src, err := os.ReadFile("../checker/testdata/ok/half.dx")
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"arm64", "amd64"} {
		cfg := checker.Config{StdRoot: "../../std", Target: target.Target{OS: "linux", Arch: arch}}
		info, errs := checker.Check(cfg, "half.dx", src)
		if len(errs) > 0 {
			t.Fatalf("check: %v", errs[0])
		}
		_, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		for _, f := range []string{"f_main", "f_sum", "f_same", "f_halves", "f_found", "f_apply", "f_twice", "Gain_m_scale"} {
			if !regexp.MustCompile(`(?m)^define .*@ll_dxe_main_` + f + `\(`).MatchString(ll) {
				t.Errorf("%s: %s is not in the IR", arch, f)
			}
		}
		native := strings.Contains(ll, "fpext half") && strings.Contains(ll, "fptrunc float")
		bridged := strings.Contains(ll, "@dxb_rt_f16_to_f32(") && strings.Contains(ll, "@dxb_rt_f16_from_f32(")
		if arch == "arm64" && (!native || bridged) {
			t.Errorf("arm64: f16 does not convert through the IR's half alone (half: %v, the runtime's: %v)", native, bridged)
		}
		if arch == "amd64" && (native || !bridged) {
			t.Errorf("amd64: f16 does not convert through the runtime alone (half: %v, the runtime's: %v)", native, bridged)
		}
		for _, want := range []string{"@dxb_rt_f16_from_f64(", "@dxb_rt_bf16_from_f64(", "@dxb_rt_bf16_from_i128(", "@dxb_rt_f16_from_i128(", "@dxb_rt_bf16_from_u128("} {
			if !strings.Contains(ll, want) {
				t.Errorf("%s: the IR does not round through %s", arch, strings.Trim(want, "@("))
			}
		}
		if strings.Contains(ll, "bfloat") || strings.Contains(ll, "dxb_rt_bf16_to_f32") || strings.Contains(ll, "dxb_rt_bf16_from_f32") {
			t.Errorf("%s: a bf16 converts through LLVM's bfloat or the runtime, not integer instructions", arch)
		}
		if arch == "arm64" {
			_, dl, _, err := GenerateLLVMDebug(info)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"f16", "bf16"} {
				if !strings.Contains(dl, `!DIBasicType(name: "`+name+`", size: 16, encoding: DW_ATE_float)`) {
					t.Errorf("the debug IR does not describe %s as a 16-bit float", name)
				}
			}
		}
	}
}

// TestHalfToF32Hardware holds the runtime's portable f16 to f32
// conversion, the integer code a build without the processor's
// conversion runs (-DDX_HALF_PORTABLE), to the processor's own
// conversion bit for bit, for each of the 65,536 inputs: NaNs' payloads,
// quietened as the instruction quietens them, and both zeros included.
// TestHalfConversions holds both to a reference that takes any NaN for
// another; this one does not. It runs where the processor converts:
// F16C on x86-64, every arm64.
func TestHalfToF32Hardware(t *testing.T) {
	needCC(t)
	var flags []string
	switch runtime.GOARCH {
	case "amd64":
		// Built with -mf16c, the binary dies of SIGILL on a processor
		// without it: only where /proc/cpuinfo lists it.
		if info, err := os.ReadFile("/proc/cpuinfo"); err != nil || !strings.Contains(string(info), " f16c") {
			t.Logf("no F16C on this processor to compare with")
			return
		}
		flags = []string{"-mf16c"}
	case "arm64":
	default:
		t.Logf("no f16 conversion instruction on %s to compare with", runtime.GOARCH)
		return
	}
	include, err := filepath.Abs("runtime")
	if err != nil {
		t.Fatal(err)
	}
	const src = `#include <stdio.h>
#include <string.h>
#include "deox_core.h"
void dx_panic_cstr(const char *msg) { (void)msg; __builtin_trap(); }
static uint32_t hw(uint16_t b) { _Float16 x; memcpy(&x, &b, 2); return dx_f32_bits_((dx_f32)x); }
int main(void) {
	int bad = 0;
	for (uint32_t u = 0; u < 0x10000; u++) {
		uint32_t a = dx_f32_bits_(dx_f16_to_f32((dx_f16){ (uint16_t)u })), b = hw((uint16_t)u);
		if (a != b && bad++ < 10) printf("%04x: %08x, the processor %08x\n", u, a, b);
	}
	printf("%d\n", bad);
	return 0;
}
`
	dir := t.TempDir()
	c, bin := filepath.Join(dir, "h.c"), filepath.Join(dir, "h")
	if err := os.WriteFile(c, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-std=gnu11", "-O2", "-DDX_HALF_PORTABLE", "-I", include, "-o", bin, c}, flags...)
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), args...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := exec.Command(bin).Output()
	if err != nil || string(out) != "0\n" {
		t.Errorf("%v: inputs the portable conversion gives other bits for than the processor:\n%s", err, out)
	}
}
