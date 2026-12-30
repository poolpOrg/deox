package cgen

import (
	"sort"
	"strings"
	"testing"
)

// The instructions TestSecretNoBranch allows in a function it reads
// (#1939). Each mnemonic it finds falls in one of four classes:
//
//  1. a branch or a select (selectLike): reported, as before;
//  2. an instruction whose time depends on its data (isaTiming):
//     reported like a select;
//  3. allowed: in isaBase, or in isaLanes for the functions of lanes;
//  4. anything else: the test fails, naming it and quoting the line.
//
// So a spelling the guard does not know fails by construction, on the
// first toolchain that emits it, instead of passing quietly, as gcc's
// bcc (#1931) and the csel family's cinc (#1938) did.
//
// "Allowed" says only that an instruction is neither a branch nor a
// select, and that its time is not known to depend on its data. It does
// not say constant time: that is the timing tests' to measure. Nor does
// it say anything of addresses: a load or a store through a secret
// index is a cache-timing leak these tables cannot see, which the
// checker's refusal of a secret index covers.
//
// Where the line is drawn: at the instruction, not the computation; the
// rule is about selects, not every function of a flag. A flag made into
// a value (amd64's setcc, arm64's cset and csetm) is allowed, as a mask
// is the library's intended form. But a mask then added is how a
// conditional increment is spelled without one: #1938's cinc, reported
// on arm64, is cmp; setge; add on amd64, which passes, as arithmetic
// whose time does not depend on the flag. So a compiler can move a
// select across this line, from a cmov or a csel, reported, to a mask
// and arithmetic, allowed; a green result covers the instructions, not
// every way the same choice can be computed. An entry
// is added only with the reason it belongs, from the architecture's
// reference (Intel's SDM and AMD's APM for amd64, the Arm ARM for
// arm64), in the comment beside it; the failure message says so. A
// select added here to make a red test green would hide what the guard
// is for.
//
// Every reason in the tables below is from memory of those references,
// not checked against a copy of them: none is a citation yet (#1939,
// 2026-12-21). Each is marked "from memory" until it has been checked
// against the reference and the section named.
//
// Normalisation: amd64's AT&T suffixes are folded only for the
// families in isaSuffixed, one by one, after the select and timing
// checks, so a cmov is a cmov whatever its suffix.

// isaTiming are the instructions whose time depends on their operands'
// values on common cores, from memory (see above): integer division and the square root and
// division of floating point. The checker refuses a division on a
// secret; this holds the machine code to the same.
var isaTiming = map[string]map[string]bool{
	// bsf and bsr: the bit scans, whose time depended on the operand on
	// older cores.
	"amd64": set("bsf", "bsfl", "bsfq", "bsr", "bsrl", "bsrq",
		"div", "divb", "divw", "divl", "divq", "idiv", "idivb", "idivw", "idivl", "idivq",
		"divss", "divsd", "divps", "divpd", "sqrtss", "sqrtsd", "sqrtps", "sqrtpd", "fdiv", "fsqrt"),
	"arm64": set("udiv", "sdiv", "fdiv", "fsqrt"),
}

// isaSuffixed are amd64's families that AT&T syntax writes with a size
// suffix, b, w, l or q: addq is add on 64 bits. Only these are folded.
var isaSuffixed = set("add", "adc", "sub", "sbb", "and", "or", "xor", "not", "neg", "inc", "dec",
	"imul", "mul", "lea", "mov", "cmp", "test", "push", "pop", "shl", "sal", "shr", "sar",
	"rol", "ror", "xchg", "call", "ret")

// isaBase are the instructions allowed in every function the guard
// reads, by architecture. Each group says why it is neither a branch nor
// a select, from memory (see above).
var isaBase = map[string]map[string]bool{
	"amd64": set(
		// Integer arithmetic and logic, on registers and memory: data in,
		// data out, no choice between values or paths (SDM vol. 2).
		"add", "adc", "sub", "sbb", "and", "or", "xor", "not", "neg", "inc", "dec",
		"imul", "mul", "lea", "cmp", "test", "shl", "sal", "shr", "sar", "rol", "ror",
		// Moves, extensions and sign fills: no condition.
		"mov", "movabsq", "movzbl", "movzwl", "movzbq", "movzwq", "movsbl", "movswl", "movsbq",
		"movswq", "movslq", "cwtl", "cltq", "cqto", "cltd", "xchg",
		// Calls, jumps and returns to a fixed target, and the frame. A
		// jmp or a call through a register or memory takes its target
		// from data: isaIndirect reports it.
		"call", "ret", "push", "pop", "leave", "jmp", "nop", "endbr64",
		// A flag made into 0 or 1: a mask, as a secret comparison makes
		// one, not a choice between values (the same rule as arm64's
		// cset and csetm).
		"sete", "setne", "setge", "setg", "setle", "setl", "setae", "seta", "setbe", "setb",
		"setns", "sets", "setnb", "setnbe", "setnae", "setna",
		// SSE moves, logic, shuffles and the masks of a compare, which
		// the compilers use for arrays in scalar code: lane by lane, no
		// choice (pcmpeq* makes a mask, pmovmskb and movmskps gather it).
		"movd", "movq", "movdqa", "movdqu", "movaps", "movups",
		"pand", "pandn", "por", "pxor", "xorps", "andps", "orps",
		"pshufd", "pslld", "psrld", "psrldq", "pslldq", "psrlw", "psllw", "psrlq", "psllq",
		"punpcklbw", "punpcklwd", "punpckldq", "punpcklqdq",
		// punpckhqdq, the high quadwords of the two sources interleaved,
		// punpcklqdq's twin: which lanes go where is fixed by the opcode,
		// so nothing of a value chooses a path or a source, and it runs at
		// one latency on the shuffle unit whatever the lanes hold. It is
		// in Table 1 of Intel's list of data operand independent timing
		// instructions, as PUNPCKHQDQ 0x6d, beside the other PUNPCKH and
		// PUNPCKL forms: checked against "Data Operand Independent Timing
		// Instructions" (Intel), 2026-12-30. That list does not promise
		// resistance to power, thermal or frequency side channels. First seen
		// in Apple clang's swap_sb on the macOS frames job (#2197 box 5,
		// run 52666399729).
		"punpckhqdq",
		"pcmpeqb", "pcmpeqw", "pcmpeqd", "pmovmskb", "movmskps",
	),
	"arm64": set(
		// Integer arithmetic and logic: no condition (Arm ARM, C6).
		"add", "sub", "neg", "adc", "sbc", "mul", "madd", "msub", "umull", "smull", "umulh",
		"smulh", "and", "orr", "orn", "eor", "eon", "bic", "mvn", "lsl", "lsr", "asr", "ror",
		"ubfx", "ubfiz", "sbfx", "sbfiz", "bfi", "bfxil", "extr", "sxtb", "sxth", "sxtw",
		"uxtb", "uxth", "uxtw", "cmp", "cmn", "tst",
		// Moves and addresses.
		"mov", "movk", "movz", "movn", "adrp", "adr", "fmov",
		// Loads and stores.
		"ldr", "ldrb", "ldrh", "ldrsw", "ldp", "ldur", "str", "strb", "strh", "stp", "stur",
		// Calls, jumps and returns to a fixed target. br and blr take
		// their target from a register: isaIndirect reports them.
		"b", "bl", "blr", "br", "ret", "nop",
		// A flag made into 0 or 1, or into all ones: a mask, not a choice
		// between values (cset is csinc with zero sources, csetm csinv;
		// the same rule as amd64's setcc).
		"cset", "csetm",
		// NEON that scalar code is vectorised into: moves, logic, the
		// masks of a compare, and the pairwise add that folds them.
		"movi", "mvni", "dup", "umov", "ins", "cmeq", "addp",
		// Seen first on the arm64 host's own toolchains (#1939, run
		// 50745360597), from memory like the rest: ext takes bytes of
		// two vectors from a fixed offset; st1 stores vectors; cmge is
		// a compare against zero made into a mask, as cmeq is.
		"ext", "st1", "cmge",
		// umaxv, the largest lane, which clang uses to test whether any
		// byte of subtle.equal's difference is non-zero: a fixed-latency
		// reduction over the lanes, as addp is, whose result depends on
		// the values as an OR's does, with no path or source chosen by a
		// flag (values's and asm's review of #1946). Its membership of
		// Arm's DIT list is from memory, and to verify.
		"umaxv",
		// zip1 and zip2, the lower and the upper halves of two vectors'
		// lanes interleaved: a permutation the opcode fixes, so no value
		// chooses a lane, a path or a source, as ext's offset is fixed.
		// Arm ARM C7.2, ZIP1 and ZIP2 (vector), and in FEAT_DIT's list of
		// data-independent-timing instructions, both from memory, to
		// verify. First seen in Apple clang's swap_sb on the macOS frames
		// job (#2197 box 5, run 52666399729).
		"zip1", "zip2",
	),
}

// isaLanes are allowed only in the functions that take or return
// lanes (Simd), from memory (see above): vector arithmetic and shifts, so that adding a lanes
// kernel to the guard does not widen what scalar code may hold.
var isaLanes = map[string]map[string]bool{
	"amd64": set("paddd", "paddq", "psubd", "psubq", "pmuludq", "psrad"),
	"arm64": set("ushr", "sshr", "shl", "mla", "mls", "umlal", "umull2"),
}

func set(ms ...string) map[string]bool {
	s := map[string]bool{}
	for _, m := range ms {
		s[m] = true
	}
	return s
}

// isaIndirect reports whether the instruction at lines[i], fields f, on
// arch, takes its target from a register or memory: a jump table on a
// secret index, or a call of a function a secret chose. amd64 writes
// such an operand with a star; arm64's br and blr always take one. The
// one exemption: a call whose register the instruction before loaded
// with a symbol's address (lea SYM(%rip) on amd64, adrp and add, or a
// load from the GOT, on arm64), which is a fixed target, as the scrub's
// entry calls its body (DX_SCRUB_CALL). No function the guard reads
// calls through a function value today; one that does fails here, and
// gets its own named exemption with its reason, as the scrub's call has.
// objdump and the compilers spell these jmp or jmpq, call or callq,
// across versions; both are read.
func isaIndirect(arch string, f []string, prev string) bool {
	m := strings.ToLower(f[0])
	switch arch {
	case "amd64":
		if !(m == "jmp" || m == "jmpq" || m == "call" || m == "callq") || len(f) < 2 || !strings.HasPrefix(f[1], "*") {
			return false
		}
		if m == "call" || m == "callq" {
			reg := strings.TrimPrefix(f[1], "*")
			p := strings.Fields(prev)
			if len(p) == 3 && strings.HasPrefix(p[0], "lea") && strings.Contains(p[1], "(%rip)") && strings.TrimSuffix(p[2], ",") == reg {
				return false
			}
		}
		return true
	case "arm64":
		if m != "br" && m != "blr" {
			return false
		}
		if m == "blr" && len(f) > 1 {
			p := strings.Fields(strings.ReplaceAll(prev, ",", " "))
			if len(p) >= 3 && (p[0] == "add" || p[0] == "ldr" || p[0] == "adrp") && p[1] == f[1] && strings.Contains(prev, ":") {
				return false
			}
		}
		return true
	}
	return false
}

// isaPrefixes are amd64's instruction prefixes, which come before the
// mnemonic: the mnemonic is the next field.
var isaPrefixes = set("lock", "rep", "repz", "repe", "repnz", "repne", "notrack", "bnd", "data16", "cs")

// isaAllowed reports whether m, a mnemonic in a function of the given
// scope ("lanes" or not), is allowed (class 3) on arch.
func isaAllowed(arch, m string, lanes bool) bool {
	if isaBase[arch][m] || (lanes && isaLanes[arch][m]) {
		return true
	}
	if arch == "amd64" && len(m) > 1 && strings.ContainsRune("bwlq", rune(m[len(m)-1])) {
		base := m[:len(m)-1]
		if isaSuffixed[base] && (isaBase[arch][base] || (lanes && isaLanes[arch][base])) {
			return true
		}
	}
	return false
}

// isaFindings classifies the instructions of funcs in asm: those whose
// time depends on their data, and those the tables do not know, each
// with the first line it was seen on. Branches and selects are
// selectsIn's.
func isaFindings(arch, asm string, funcs []string) (timing, indirect []string, unknown map[string]string) {
	unknown = map[string]string{}
	for _, fn := range funcs {
		lanes := strings.Contains(fn, "lanes")
		prev := ""
		for _, line := range strings.Split(funcAsm(asm, fn), "\n") {
			f := strings.Fields(line)
			if len(f) == 0 || strings.HasPrefix(f[0], ".") || strings.HasPrefix(f[0], "#") || strings.HasPrefix(f[0], "//") || strings.HasSuffix(f[0], ":") {
				continue
			}
			if arch == "amd64" && isaPrefixes[strings.ToLower(f[0])] && len(f) > 1 {
				f = f[1:]
			}
			m := strings.ToLower(f[0])
			ind := isaIndirect(arch, f, prev)
			prev = strings.TrimSpace(line)
			switch {
			case ind:
				indirect = append(indirect, fn+": "+strings.TrimSpace(line))
			case selectLike(m):
				// selectsIn reports it, or exempts the stack check's.
			case isaTiming[arch][m]:
				timing = append(timing, fn+": "+strings.TrimSpace(line))
			case isaAllowed(arch, m, lanes):
			default:
				if _, ok := unknown[m]; !ok {
					unknown[m] = fn + ": " + strings.TrimSpace(line)
				}
			}
		}
	}
	return timing, indirect, unknown
}

// isaChecks holds the functions of one build to the four classes: an
// instruction whose time depends on its data is reported, and one the
// tables do not know fails the build, all of them listed.
func isaChecks(t *testing.T, arch, build, asm string, funcs []string) {
	t.Helper()
	timing, indirect, unknown := isaFindings(arch, asm, funcs)
	for _, l := range timing {
		t.Errorf("%s: takes a time that depends on its data: %s", build, l)
	}
	// planted_switch, the positive control: its jump table must be
	// reported, so that a spelling of an indirect jump the guard does
	// not read fails here and does not pass quietly.
	planted := false
	for _, l := range indirect {
		if strings.Contains(l, "planted_switch") {
			planted = true
			t.Logf("%s: the planted jump table, reported as an indirect jump: %s", build, l)
			continue
		}
		t.Errorf("%s: jumps or calls through a register or memory, a branch whose target is data: %s", build, l)
	}
	for _, fn := range funcs {
		if strings.Contains(fn, "planted_switch") && !planted {
			t.Errorf("%s: the planted jump table is not reported as an indirect jump: this build's spelling of one is one isaIndirect does not know\n%s", build, funcAsm(asm, fn))
		}
	}
	if len(unknown) == 0 {
		return
	}
	var ms []string
	for m := range unknown {
		ms = append(ms, m)
	}
	sort.Strings(ms)
	var b strings.Builder
	for _, m := range ms {
		b.WriteString("\n\t" + m + ", first at " + unknown[m])
	}
	t.Errorf("%s (%s): %d instructions the guard does not know (isa_classes_test.go). Add one only with the reason it is neither a branch nor a select, from the %s reference, beside it:%s",
		build, arch, len(ms), arch, b.String())
}

// TestIsaClasses holds isaFindings to its classes on written assembly:
// an unknown mnemonic is found, a division is reported, a jump or call
// through a register is reported but for a call of a symbol's address,
// a select is left to selectsIn and never folded into an allowed form,
// a suffix folds only for its families, an amd64 prefix is skipped, and
// the lanes' instructions are allowed only in a function of lanes.
func TestIsaClasses(t *testing.T) {
	for _, c := range []struct {
		name, arch, fn, asm string
		timing, indirect    int
		unknown             []string
	}{
		{"amd64 allowed, suffixes folded", "amd64", "f", "f:\n\taddq\t%rax, %rbx\n\tmovl\t$1, %eax\n\tsete\t%al\n\tjmp\t.L2\n\tretq\n", 0, 0, nil},
		{"amd64 unknown", "amd64", "f", "f:\n\tvpternlogq\t$0x96, %zmm0, %zmm1, %zmm2\n\tretq\n", 0, 0, []string{"vpternlogq"}},
		{"amd64 division", "amd64", "f", "f:\n\tdivq\t%rcx\n\tretq\n", 1, 0, nil},
		{"amd64 bit scan", "amd64", "f", "f:\n\tbsfq\t%rcx, %rax\n\tretq\n", 1, 0, nil},
		{"amd64 jump table", "amd64", "f", "f:\n\tjmpq\t*.LJTI0_0(,%rcx,8)\n", 0, 1, nil},
		{"amd64 jump through a register", "amd64", "f", "f:\n\tjmp\t*%rax\n", 0, 1, nil},
		{"amd64 call of a function value", "amd64", "f", "f:\n\tmovq\t(%rdi), %rax\n\tcallq\t*%rax\n\tretq\n", 0, 1, nil},
		{"amd64 the scrub entry's call", "amd64", "f", "f:\n\tleaq\tdxe_main_f_g_sb(%rip), %rax\n\tcallq\t*%rax\n\tretq\n", 0, 0, nil},
		{"amd64 select left to selectsIn", "amd64", "f", "f:\n\tcmovaeq\t%rax, %rbx\n\tretq\n", 0, 0, nil},
		{"amd64 suffix only for its families", "amd64", "f", "f:\n\tpxorq\t%xmm0, %xmm1\n\tretq\n", 0, 0, []string{"pxorq"}},
		{"amd64 prefix skipped", "amd64", "f", "f:\n\tlock addq\t$1, (%rax)\n\tretq\n", 0, 0, nil},
		{"amd64 lanes' add in scalar code", "amd64", "f", "f:\n\tpaddd\t%xmm0, %xmm1\n\tretq\n", 0, 0, []string{"paddd"}},
		{"amd64 lanes' add in lanes", "amd64", "f_lanes", "f_lanes:\n\tpaddd\t%xmm0, %xmm1\n\tretq\n", 0, 0, nil},
		{"arm64 allowed", "arm64", "f", "f:\n\tadd\tx0, x0, x1\n\tcsetm\tx2, hi\n\tb\t.L2\n\tret\n", 0, 0, nil},
		{"arm64 unknown", "arm64", "f", "f:\n\tsmaddl\tx0, w1, w2, x3\n\tret\n", 0, 0, []string{"smaddl"}},
		{"arm64 division", "arm64", "f", "f:\n\tudiv\tx0, x0, x1\n\tret\n", 1, 0, nil},
		{"arm64 jump through a register", "arm64", "f", "f:\n\tbr\tx9\n", 0, 1, nil},
		{"arm64 call of a function value", "arm64", "f", "f:\n\tldr\tx8, [x0]\n\tblr\tx8\n\tret\n", 0, 1, nil},
		{"arm64 the scrub entry's call", "arm64", "f", "f:\n\tadrp\tx8, dxe_main_f_g_sb\n\tadd\tx8, x8, :lo12:dxe_main_f_g_sb\n\tblr\tx8\n\tret\n", 0, 0, nil},
		{"arm64 select left to selectsIn", "arm64", "f", "f:\n\tcinc\tw9, w9, gt\n\tbcc\t.L1\n\tret\n", 0, 0, nil},
		{"arm64 lanes' shift in scalar code", "arm64", "f", "f:\n\tushr\tv0.4s, v0.4s, #31\n\tret\n", 0, 0, []string{"ushr"}},
	} {
		timing, indirect, unknown := isaFindings(c.arch, c.asm, []string{c.fn})
		if len(timing) != c.timing {
			t.Errorf("%s: %d timing findings %v, want %d", c.name, len(timing), timing, c.timing)
		}
		if len(indirect) != c.indirect {
			t.Errorf("%s: %d indirect findings %v, want %d", c.name, len(indirect), indirect, c.indirect)
		}
		var got []string
		for m := range unknown {
			got = append(got, m)
		}
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(c.unknown, ",") {
			t.Errorf("%s: unknown %v, want %v", c.name, got, c.unknown)
		}
	}
}
