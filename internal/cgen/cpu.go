package cgen

import (
	"fmt"
	"slices"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// @cpu functions (docs/hwcrypto.md). Each is compiled with the C
// compiler's target attribute for its features, and where the unit has
// no kernels (DX_CPU_KERNELS in deox_core.h: tcc, the portable form, a
// target that is neither amd64 nor arm64) as its panic. The intrinsics
// of std/internal/cpu are open-coded at each call, inside a @cpu
// function that has their features, the checker saw to that: an
// immediate operand is then the literal the call was written with. A
// call the checker marked (Info.CpuTests) tests the runtime's word
// first.

// cpuTargets are the target attribute's words for each feature, by
// architecture. On amd64, SHA's and AES's kernels need SSSE3's and
// SSE4.1's shuffles, which every CPU with SHA or AES-NI has (without
// them gcc writes a byte shuffle a byte at a time); sha512 is Intel's
// SHA512 with AVX's state, whose word only gcc 14 and clang 18 know, and
// which cpuTargetC writes as DX_T_SHA512 (deox_core.h). On arm64 the words are
// extensions, joined with no separator, which gcc and clang both read.
var cpuTargets = map[string]map[string]string{
	"amd64": {"aes": "aes,ssse3,sse4.1", "clmul": "pclmul", "sha1": "sha,ssse3,sse4.1", "sha2": "sha,ssse3,sse4.1", "sha512": "avx,avx2,sha512",
		"vaes": "vaes,avx2", "vclmul": "vpclmulqdq,avx2", "avx512": "avx512f,avx512bw,avx512vl", "avx2": "avx2",
		"bmi2": "bmi2", "adx": "adx"},
	"arm64": {"aes": "+aes", "clmul": "+aes", "sha1": "+sha2", "sha2": "+sha2", "sha512": "+sha3", "sha3": "+sha3"},
}

// cpuFeatures is the @cpu mask of fn, 0 for a function without one.
func (g *Gen) cpuFeatures(fn *types.Func) uint64 {
	if fn == nil {
		return 0
	}
	return g.info.CpuFeatures[fn]
}

// cpuTargetC is the attribute of a @cpu function's declarations.
func (g *Gen) cpuTargetC(inst *fnInst) string {
	mask := g.cpuFeatures(inst.fn)
	if mask == 0 {
		return ""
	}
	words := cpuTargets[g.info.Target.Resolve().Arch]
	sep := ","
	if g.info.Target.Resolve().Arch == "arm64" {
		sep = ""
	}
	var out []string
	seen := map[string]bool{}
	sha512 := false
	for _, n := range checker.CpuNames(mask) {
		for _, w := range strings.Split(words[n], ",") {
			if w == "sha512" && sep == "," {
				// Not a word an older compiler knows: the header's
				// macro adds it where the compiler does.
				sha512 = true
				continue
			}
			if w != "" && !seen[w] {
				seen[w] = true
				out = append(out, w)
			}
		}
	}
	if len(out) == 0 {
		return ""
	}
	if sha512 {
		return fmt.Sprintf("DX_CPU_TARGET(%q DX_T_SHA512) ", strings.Join(out, sep))
	}
	return fmt.Sprintf("DX_CPU_TARGET(%q) ", strings.Join(out, sep))
}

// cpuBody is the definition of a @cpu function, text, compiled where
// the unit has kernels; elsewhere header's body is the panic.
func (g *Gen) cpuBody(inst *fnInst, header, text string) string {
	mask := g.cpuFeatures(inst.fn)
	if mask == 0 {
		return text
	}
	msg := fmt.Sprintf("this build has no kernels for @cpu functions, and %s is one: test %s before calling it", inst.fn.Name(), cpuTestText(mask))
	cond := "DX_CPU_KERNELS"
	if g.info.Target.Resolve().Arch == "amd64" && slices.Contains(checker.CpuNames(mask), "sha512") {
		// Intel's SHA512 needs a compiler with its builtins, gcc 14 or
		// clang 18 (deox_core.h, DX_CPU_SHA512_X86).
		cond += " && DX_CPU_SHA512_X86"
	}
	if g.cpuZeroUpper(inst, mask) {
		// First in the body, so that it is the last cleanup to run.
		open := header + " {\n"
		if strings.HasPrefix(text, open) {
			text = open + "\tDX_CPU_ZEROUPPER;\n" + text[len(open):]
		}
	}
	return fmt.Sprintf("#if %s\n%s#else\n%s {\n\tdx_panic_cstr(%s);\n}\n#endif\n\n", cond, text, header, cString(msg))
}

// cpuHelper reports whether fn is an @inline function that a wide
// @cpu function of amd64 reaches, through calls of such functions: a
// kernel's helper, written without @cpu so that the portable path
// calls it too. It is inlined at every level (DX_INLINE_KERNEL), where
// @inline is a hint in a build that is not optimised: out of line it
// is compiled without AVX, and its SSE instructions run between the
// kernel's 256-bit ones, with their upper halves dirty, which on
// Intel's CPUs made ML-DSA's kernels six times slower than the
// portable code (#971).
func (g *Gen) cpuHelper(fn *types.Func) bool {
	if g.cpuHelpers == nil {
		g.cpuHelpers = map[*types.Func]bool{}
		if g.info.Target.Resolve().Arch == "amd64" {
			var reach func(f *types.Func)
			reach = func(f *types.Func) {
				if f == nil || f.Decl == nil || f.Decl.Body == nil {
					return
				}
				walkNodes(f.Decl.Body, func(n any) {
					c, ok := n.(*ast.CallExpr)
					if !ok {
						return
					}
					ci := g.info.Calls[c]
					if ci == nil || ci.Fn == nil || g.cpuHelpers[ci.Fn] || g.cpuFeatures(ci.Fn) != 0 {
						return
					}
					if fnAttr(ci.Fn, "inline") && !g.recursive(ci.Fn) {
						g.cpuHelpers[ci.Fn] = true
						reach(ci.Fn)
					}
				})
			}
			for f, mask := range g.info.CpuFeatures {
				wide := false
				for _, n := range checker.CpuNames(mask) {
					wide = wide || slices.Contains(cpuWide, n)
				}
				if wide {
					reach(f)
				}
			}
		}
	}
	return g.cpuHelpers[fn]
}

// cpuWide are amd64's features whose kernels use the ymm or zmm
// registers.
var cpuWide = []string{"avx2", "avx512", "vaes", "vclmul", "sha512"}

// cpuZeroUpper reports whether a @cpu function ends with vzeroupper
// (DX_CPU_ZEROUPPER in deox_core.h): one for amd64 with a feature of
// the wide registers, whose result is not a vector, which comes back
// in one of them.
func (g *Gen) cpuZeroUpper(inst *fnInst, mask uint64) bool {
	if g.info.Target.Resolve().Arch != "amd64" {
		return false
	}
	wide := false
	for _, n := range checker.CpuNames(mask) {
		wide = wide || slices.Contains(cpuWide, n)
	}
	if !wide {
		return false
	}
	if r := inst.sig.Result; r != nil && strings.Contains(fmt.Sprint(r), "Simd[") {
		return false
	}
	return true
}

// cpuTestText is the test a caller writes for the features of mask.
func cpuTestText(mask uint64) string {
	var tests []string
	for _, n := range checker.CpuNames(mask) {
		tests = append(tests, "cpu."+n+"()")
	}
	return strings.Join(tests, " && ")
}

// cpuNeedMsg is the panic of a call that tests the CPU, of callee's
// features missing.
func cpuNeedMsg(callee string, missing uint64) string {
	names := checker.CpuNames(missing)
	what := fmt.Sprintf("this CPU has no %s instructions", names[0])
	if len(names) > 1 {
		what = fmt.Sprintf("this CPU lacks the %s instructions", strings.Join(names, " or "))
	}
	return fmt.Sprintf("%s: test %s before calling %s", what, cpuTestText(missing), callee)
}

// cpuNeedC is the test before the call x, if it has one.
func (g *Gen) cpuNeedC(x *ast.CallExpr, callee *types.Func) {
	if m := g.info.CpuTests[x]; m != 0 && callee != nil {
		g.w("DX_CPU_NEED(%dull, %s);", m, cString(cpuNeedMsg(callee.Name(), m)))
	}
}

// cpuIntrinsic reports whether fn is one of std/internal/cpu's
// intrinsics.
func (g *Gen) cpuIntrinsic(fn *types.Func) bool {
	return fn != nil && fn.Builtin && fn.Pkg != nil && fn.Pkg.Path == "internal/cpu" && g.cpuFeatures(fn) != 0
}

// cpuIntrinsicCall is the C of a call of an intrinsic, its arguments'
// C in args: each argument in a local, then the instruction on them.
func (g *Gen) cpuIntrinsicCall(inst *fnInst, args []string) string {
	sig := inst.sig
	var sb strings.Builder
	sb.WriteString("({ ")
	names := make([]string, len(args))
	for i, a := range args {
		names[i] = fmt.Sprintf("a%d_", i)
		if _, imm := cpuImmediate(inst.fn.Name(), i); imm {
			names[i] = a // a literal, which the instruction encodes
			continue
		}
		fmt.Fprintf(&sb, "%s %s = %s; ", g.cType(sig.Params[i].Type), names[i], a)
	}
	expr := g.cpuInstrC(inst.fn.Name(), names)
	if types.IsSimd(sig.Result) {
		fmt.Fprintf(&sb, "%s r_; r_.a = (__typeof__(r_.a))(%s); r_; })", g.cType(sig.Result), expr)
	} else {
		fmt.Fprintf(&sb, "(%s)(%s); })", g.cType(sig.Result), expr)
	}
	return sb.String()
}

// cpuImmediate reports whether argument i of the intrinsic name is
// encoded in the instruction.
func cpuImmediate(name string, i int) (int, bool) {
	switch name {
	case "clmul64", "clmul256", "clmul512", "sha1rnds4", "xar":
		return 2, i == 2
	case "aeskeygenassist":
		return 1, i == 1
	}
	return 0, false
}

// cpuInstrC is the C of one intrinsic on its operands, a vector's lanes
// as v.a: on amd64 the compilers' __builtin_ia32 functions, which need
// no header, on arm64 arm_neon.h's, over the types they take.
func (g *Gen) cpuInstrC(name string, a []string) string {
	v := func(i int, t string) string { return fmt.Sprintf("(%s)%s.a", t, a[i]) }
	if g.info.Target.Resolve().Arch == "amd64" {
		q := func(i int) string { return v(i, "dx_v2di") }
		d := func(i int) string { return v(i, "dx_v4si") }
		switch name {
		case "aesenc", "aesenclast", "aesdec", "aesdeclast":
			return fmt.Sprintf("__builtin_ia32_%s128(%s, %s)", name, q(0), q(1))
		case "aesimc":
			return fmt.Sprintf("__builtin_ia32_aesimc128(%s)", q(0))
		case "aeskeygenassist":
			return fmt.Sprintf("DX_AESKEYGEN(%s, %s)", q(0), a[1])
		case "clmul64":
			return fmt.Sprintf("__builtin_ia32_pclmulqdq128(%s, %s, %s)", q(0), q(1), a[2])
		case "sha256rnds2":
			return fmt.Sprintf("__builtin_ia32_sha256rnds2(%s, %s, %s)", d(0), d(1), d(2))
		case "sha256msg1", "sha256msg2", "sha1nexte", "sha1msg1", "sha1msg2":
			return fmt.Sprintf("__builtin_ia32_%s(%s, %s)", name, d(0), d(1))
		case "sha1rnds4":
			return fmt.Sprintf("__builtin_ia32_sha1rnds4(%s, %s, %s)", d(0), d(1), a[2])
		case "aesenc256", "aesenclast256", "aesenc512", "aesenclast512":
			return fmt.Sprintf("DX_V%s(%s.a, %s.a)", strings.ToUpper(name), a[0], a[1])
		case "clmul256", "clmul512":
			return fmt.Sprintf("DX_V%s(%s.a, %s.a, %s)", strings.ToUpper(name), a[0], a[1], a[2])
		case "mul32_256":
			return fmt.Sprintf("DX_PMULUDQ256(%s.a, %s.a)", a[0], a[1])
		case "sha512rnds2":
			return fmt.Sprintf("DX_VSHA512RNDS2(%s.a, %s.a, %s.a)", a[0], a[1], a[2])
		case "sha512msg1", "sha512msg2":
			return fmt.Sprintf("DX_V%s(%s.a, %s.a)", strings.ToUpper(name), a[0], a[1])
		case "mul32_512":
			return fmt.Sprintf("DX_PMULUDQ512(%s.a, %s.a)", a[0], a[1])
		}
	} else {
		b := func(i int) string { return v(i, "uint8x16_t") }
		w := func(i int) string { return v(i, "uint32x4_t") }
		q := func(i int) string { return v(i, "uint64x2_t") }
		switch name {
		case "aese", "aesd":
			return fmt.Sprintf("v%sq_u8(%s, %s)", name, b(0), b(1))
		case "aesmc", "aesimc":
			return fmt.Sprintf("v%sq_u8(%s)", name, b(0))
		case "clmul64":
			// PCLMULQDQ's selector: bit 0 picks a's word, bit 4 b's.
			return fmt.Sprintf("vreinterpretq_u64_p128(vmull_p64(vgetq_lane_u64(%s, (%s) & 1), vgetq_lane_u64(%s, ((%s) >> 4) & 1)))", q(0), a[2], q(1), a[2])
		case "sha256h", "sha256h2", "sha256su1":
			return fmt.Sprintf("v%sq_u32(%s, %s, %s)", name, w(0), w(1), w(2))
		case "sha256su0", "sha1su1":
			return fmt.Sprintf("v%sq_u32(%s, %s)", name, w(0), w(1))
		case "sha1c", "sha1p", "sha1m":
			return fmt.Sprintf("v%sq_u32(%s, %s, %s)", name, w(0), a[1], w(2))
		case "sha1h":
			return fmt.Sprintf("vsha1h_u32(%s)", a[0])
		case "sha1su0":
			return fmt.Sprintf("vsha1su0q_u32(%s, %s, %s)", w(0), w(1), w(2))
		case "sha512h", "sha512h2", "sha512su1":
			return fmt.Sprintf("v%sq_u64(%s, %s, %s)", name, q(0), q(1), q(2))
		case "sha512su0", "rax1":
			return fmt.Sprintf("v%sq_u64(%s, %s)", name, q(0), q(1))
		case "eor3", "bcax":
			return fmt.Sprintf("v%sq_u64(%s, %s, %s)", name, q(0), q(1), q(2))
		case "xar":
			return fmt.Sprintf("vxarq_u64(%s, %s, %s)", q(0), q(1), a[2])
		}
	}
	g.errorf("internal: no instruction for cpu.%s on %s", name, g.info.Target.Resolve().Arch)
	return "0"
}
