package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// secretOpsSource is a program that runs every comparison, wrapping
// form, bitwise operator, shift and conversion on secrets of each
// integer type, over the pairs of a set of edge values, and compares
// each result with the same operation on public values. A comparison of
// secrets is a mask, so it is compared with the public comparison made
// a mask. The program prints, per type, how many checks it made and how
// many failed.
func secretOpsSource() (string, map[string]int) {
	type ty struct {
		name   string
		signed bool
		wide   string // the 128-bit type it widens to
	}
	tys := []ty{
		{"u8", false, "u128"}, {"u16", false, "u128"}, {"u32", false, "u128"}, {"u64", false, "u128"}, {"u128", false, "u128"},
		{"i8", true, "i128"}, {"i16", true, "i128"}, {"i32", true, "i128"}, {"i64", true, "i128"}, {"i128", true, "i128"},
		{"int", true, "i128"},
	}
	// The comparisons on secrets beside each other, and beside a public
	// value on either side.
	cmps := []string{"==", "!=", "<", "<=", ">", ">="}
	checks := map[string]int{}
	var b strings.Builder
	for _, t := range tys {
		vals := []string{t.name + ".min", t.name + ".min + 1", "0", "1", "2", "42", t.name + ".max - 1", t.name + ".max"}
		if t.signed {
			vals = append(vals, "-1", "-2", "-42")
		} else {
			vals = append(vals, t.name+".max / 2", t.name+".max / 2 + 1")
		}
		n := 0
		fmt.Fprintf(&b, "fn mask_%s(c: bool) -> %s { return %s.wrapping_sub(0, c as %s) }\n", t.name, t.name, t.name, t.name)
		fmt.Fprintf(&b, "fn check_%s(a: %s, b: %s) -> int {\n", t.name, t.name, t.name)
		fmt.Fprintf(&b, "    let sa: Secret[%s] = a\n    let sb: Secret[%s] = b\n    let mut bad = 0\n", t.name, t.name)
		for _, op := range cmps {
			for _, form := range []string{"sa %s sb", "sa %s b", "a %s sb"} {
				e := fmt.Sprintf(form, op)
				fmt.Fprintf(&b, "    if declassify(%s) != mask_%s(a %s b) { bad += 1 }\n", e, t.name, op)
				n++
			}
		}
		for _, op := range []string{"add", "sub", "mul"} {
			fmt.Fprintf(&b, "    if declassify(%s.wrapping_%s(sa, sb)) != %s.wrapping_%s(a, b) { bad += 1 }\n", t.name, op, t.name, op)
			fmt.Fprintf(&b, "    if declassify(%s.wrapping_%s(sa, b)) != %s.wrapping_%s(a, b) { bad += 1 }\n", t.name, op, t.name, op)
			n += 2
		}
		for _, op := range []string{"&", "|", "^"} {
			fmt.Fprintf(&b, "    if declassify(sa %s sb) != (a %s b) { bad += 1 }\n", op, op)
			fmt.Fprintf(&b, "    if declassify(sa %s b) != (a %s b) { bad += 1 }\n", op, op)
			n += 2
		}
		fmt.Fprintf(&b, "    if declassify(~sa) != ~a { bad += 1 }\n")
		fmt.Fprintf(&b, "    if declassify(sa >> 1) != a >> 1 { bad += 1 }\n")
		fmt.Fprintf(&b, "    if declassify(sa << 3) != a << 3 { bad += 1 }\n")
		fmt.Fprintf(&b, "    if declassify(sa as Secret[%s]) != a as %s { bad += 1 }\n", t.wide, t.wide)
		if t.name != t.wide {
			// A widening written as the public conversion stays secret.
			fmt.Fprintf(&b, "    if declassify(sa as %s) != a as %s { bad += 1 }\n", t.wide, t.wide)
			n++
		}
		fmt.Fprintf(&b, "    if declassify(u8.truncate(sa)) != u8.truncate(a) { bad += 1 }\n")
		fmt.Fprintf(&b, "    let mut m = sa\n    m ^= b\n    m >>= 2\n")
		fmt.Fprintf(&b, "    if declassify(m) != (a ^ b) >> 2 { bad += 1 }\n")
		n += 6
		fmt.Fprintf(&b, "    return bad\n}\n")
		fmt.Fprintf(&b, "fn run_%s() {\n    let vs: [%d]%s = [%s]\n    let mut bad = 0\n    let mut n = 0\n", t.name, len(vals), t.name, strings.Join(vals, ", "))
		fmt.Fprintf(&b, "    for a in vs {\n        for b in vs {\n            bad += check_%s(a, b)\n            n += %d\n        }\n    }\n", t.name, n)
		fmt.Fprintf(&b, "    println(f\"%s {n} {bad}\")\n}\n", t.name)
		checks[t.name] = n * len(vals) * len(vals)
	}
	b.WriteString("fn main() {\n")
	for _, t := range tys {
		fmt.Fprintf(&b, "    run_%s()\n", t.name)
	}
	b.WriteString("}\n")
	return b.String(), checks
}

// TestSecretOps runs secretOpsSource under both backends, and wants
// every check to pass in each.
func TestSecretOps(t *testing.T) {
	needCC(t)
	t.Parallel()
	src, checks := secretOpsSource()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretops.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	var want strings.Builder
	for _, line := range strings.Split(strings.TrimSpace(src), "\n") {
		if name, ok := strings.CutPrefix(line, "    run_"); ok {
			name = strings.TrimSuffix(name, "()")
			fmt.Fprintf(&want, "%s %d 0\n", name, checks[name])
		}
	}
	run := func(t *testing.T, bin string) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		if string(out) != want.String() {
			t.Errorf("got (type, checks, failures):\n%s\nwant:\n%s", out, want.String())
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileC(t, c, Links(info)...))
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileLLVM(t, bc, ll))
	})
}

// secretSelectSource is a program of functions that select by a mask
// made by a comparison of secrets: of each width and signedness, with
// expensive arms, with loaded arms, a table lookup that reads every
// entry, and a swap. None has a loop, so that every conditional branch
// in the code made of them is one the compiler made of a mask. For the
// C backend each is @noinline, called by an @export("ct_NAME") wrapper
// of public values, without which it would be inlined and its
// arguments folded; the LLVM backend keeps an exported function in C,
// so there they are plain, and the test makes them external in the IR.
func secretSelectSource(t *testing.T, export bool) (string, []string) {
	var b strings.Builder
	var names []string
	fn := func(name, params, result, body string) {
		if !export {
			fmt.Fprintf(&b, "fn %s(%s) -> %s {\n%s}\n", name, params, result, body)
			names = append(names, name)
			return
		}
		// For C, the function is kept whole and out of line by an
		// exported wrapper of public values, which calls it with what C
		// gives it: a Secret of a number crosses to C only declassified
		// (#1793), so the wrapper classifies what C passes and
		// declassifies what it returns, and the test reads the secret
		// function's own body, not the wrapper's.
		fmt.Fprintf(&b, "@noinline fn %s(%s) -> %s {\n%s}\n", name, params, result, body)
		var pub, args []string
		for _, p := range splitParams(params) {
			n, ty, _ := strings.Cut(p, ": ")
			if m := secretScalar.FindStringSubmatch(ty); m != nil {
				pub = append(pub, n+": "+m[1])
				args = append(args, n+" as "+ty)
			} else {
				pub = append(pub, p)
				args = append(args, n)
			}
		}
		call := fmt.Sprintf("%s(%s)", name, strings.Join(args, ", "))
		res := result
		if m := secretScalar.FindStringSubmatch(result); m != nil {
			res, call = m[1], "declassify("+call+")"
		}
		fmt.Fprintf(&b, "@export(\"ct_%s\") fn %s_pub(%s) -> %s => %s\n", name, name, strings.Join(pub, ", "), res, call)
		names = append(names, name)
	}
	for _, c := range []struct{ name, ty, op string }{
		{"eq_u64", "u64", "=="}, {"ne_u8", "u8", "!="}, {"lt_u32", "u32", "<"},
		{"le_i64", "i64", "<="}, {"gt_i16", "i16", ">"}, {"ge_u128", "u128", ">="}, {"lt_int", "int", "<"},
	} {
		s := "Secret[" + c.ty + "]"
		fn("sel_"+c.name, fmt.Sprintf("a: %s, b: %s, x: %s, y: %s", s, s, s, s), s,
			fmt.Sprintf("    let m = a %s b\n    return (m & x) | (~m & y)\n", c.op))
	}
	b.WriteString(`fn mix(x: Secret[u64]) -> Secret[u64] {
    let mut h = u64.wrapping_mul(x ^ (x >> 33), 0xff51afd7ed558ccd)
    h = u64.wrapping_mul(h ^ (h >> 33), 0xc4ceb9fe1a85ec53)
    h = u64.wrapping_mul(h ^ (h >> 29), 0x9e3779b97f4a7c15)
    return h ^ (h >> 31)
}
`)
	fn("heavy", "a: Secret[u64], b: Secret[u64], x: Secret[u64], y: Secret[u64]", "Secret[u64]",
		"    let m = a == b\n    return (m & mix(x)) | (~m & mix(mix(y)))\n")
	fn("loaded", "a: Secret[u64], b: Secret[u64], p: [8]Secret[u64], q: [8]Secret[u64]", "Secret[u64]",
		"    let m = a < b\n    return (m & p[3]) | (~m & q[5])\n")
	var lookup strings.Builder
	lookup.WriteString("    let mut acc: Secret[u64] = 0\n")
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&lookup, "    acc = acc | ((k == %d) & t[%d])\n", i, i)
	}
	lookup.WriteString("    return acc\n")
	fn("lookup", "t: [16]Secret[u64], k: Secret[u64]", "Secret[u64]", lookup.String())
	var swap strings.Builder
	swap.WriteString("    let m = s == 1\n    let mut a = f\n    let mut b = g\n")
	for i := 0; i < 5; i++ {
		fmt.Fprintf(&swap, "    let t%d = m & (a[%d] ^ b[%d])\n    a[%d] = a[%d] ^ t%d\n    b[%d] = b[%d] ^ t%d\n", i, i, i, i, i, i, i, i, i)
	}
	swap.WriteString("    return a[0] ^ b[1] ^ a[2] ^ b[3] ^ a[4]\n")
	fn("swap", "f: [5]Secret[u64], g: [5]Secret[u64], s: Secret[u64]", "Secret[u64]", swap.String())
	// A mask made by arithmetic, which no comparison's barrier covers,
	// through subtle.barrier: the body of subtle.choose_secret written
	// out, since a call of that generic function is no leaf, and the
	// stack check it carries is a branch, on the frame's address. Both
	// backends open-code the barrier.
	fn("barriered", "c: Secret[u64], x: Secret[u64], y: Secret[u64]", "Secret[u64]",
		"    let k = subtle.barrier(u64.wrapping_sub(0, c & 1))\n    return (k & x) | (~k & y)\n")
	// Exercise the library's actual reduction body (#1817), not a copy
	// of its formula that could stay protected while the library changes.
	src, err := os.ReadFile("../../std/crypto/mldsa/mldsa.dx")
	if err != nil {
		t.Fatal(err)
	}
	reduction := regexp.MustCompile(`(?s)fn reduce_once\(a: Secret\[u32\]\) -> Secret\[u32\] \{\n(.*?)\n\}`).FindSubmatch(src)
	modulus := regexp.MustCompile(`(?m)^let q: u32 = ([0-9]+)$`).FindSubmatch(src)
	if reduction == nil || modulus == nil {
		t.Fatal("ML-DSA reduction source anchor missing")
	}
	fmt.Fprintf(&b, "let q: u32 = %s\n", modulus[1])
	fn("mldsa_reduce", "a: Secret[u32]", "Secret[u32]", string(reduction[1])+"\n")
	// ML-KEM's reduction and compression, of the same shape (#1862):
	// their bodies as the library has them, its q renamed, as the two
	// packages' q differ.
	kem, err := os.ReadFile("../../std/crypto/mlkem/mlkem.dx")
	if err != nil {
		t.Fatal(err)
	}
	kemReduction := regexp.MustCompile(`(?s)fn reduce_once\(a: Secret\[u16\]\) -> Secret\[u16\] \{\n(.*?)\n\}`).FindSubmatch(kem)
	kemCompress := regexp.MustCompile(`(?s)fn compress\(x: Secret\[u16\], d: int\) -> Secret\[u16\] \{\n(.*?)\n\}`).FindSubmatch(kem)
	kemModulus := regexp.MustCompile(`(?m)^let q: u16 = ([0-9]+)$`).FindSubmatch(kem)
	kemBarrett := regexp.MustCompile(`(?m)^let barrett_multiplier: u64 = ([0-9]+)$`).FindSubmatch(kem)
	if kemReduction == nil || kemCompress == nil || kemModulus == nil || kemBarrett == nil {
		t.Fatal("ML-KEM reduction or compression source anchor missing")
	}
	kemQ := regexp.MustCompile(`\bq\b`)
	fmt.Fprintf(&b, "let kem_q: u16 = %s\nlet barrett_multiplier: u64 = %s\n", kemModulus[1], kemBarrett[1])
	fn("mlkem_reduce", "a: Secret[u16]", "Secret[u16]", kemQ.ReplaceAllString(string(kemReduction[1]), "kem_q")+"\n")
	// compress's d is public, a constant at every call (du, dv, 1), and
	// a parameter here would bring the shifts' public range checks: it
	// is fixed at 10, ML-KEM-768's du.
	fn("mlkem_compress", "x: Secret[u16]", "Secret[u16]", "    let d: int = 10\n"+kemQ.ReplaceAllString(string(kemCompress[1]), "kem_q")+"\n")
	// ML-KEM's lanes' reduction (#1862), which cbd, add_to and the
	// encryption's and decryption's sums take: its body and its helpers'
	// as lanes.dx has them, @inline with them so that their code is one
	// body (a function of lanes still carries the prologue's stack
	// check, which selectsIn knows), on eight lanes, which the C compiler sees as vectors or, with
	// DX_SIMD_PORTABLE, as eight scalars, each held to the same rule.
	lanes, err := os.ReadFile("../../std/crypto/mlkem/lanes.dx")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"vadd", "vsub", "lanes_reduce_once"} {
		m := regexp.MustCompile(`(?s)((?:@[a-z][^\n]*\n)*fn ` + h + `\(.*?\n\}\n)`).FindSubmatch(lanes)
		if m == nil {
			t.Fatalf("ML-KEM lanes source anchor %s missing", h)
		}
		b.Write(m[1])
	}
	fn("mlkem_lanes_reduce", "x: Simd[Secret[u32], 8]", "Simd[Secret[u32], 8]", "    return lanes_reduce_once(x)\n")
	// The control of the stack-check rule (selectsIn): a function that
	// takes lanes, so carries the prologue's check, and selects on a
	// secret comparison's mask, whose select must still be reported
	// where the barrier is taken away.
	fn("lanes_control", "x: Simd[Secret[u32], 8], a: Secret[u32], b: Secret[u32], p: Secret[u32], q: Secret[u32]", "Simd[Secret[u32], 8]",
		"    let m = a < b\n    return Simd[Secret[u32], 8].wrapping_add(x, Simd[Secret[u32], 8].splat((m & p) | (~m & q)))\n")
	// AES-GCM's tag check on the one-pass path (#1916): its body as
	// aesgcm.dx has it, over the two words of each tag. Without the
	// barrier clang tested the words one at a time, with a branch on
	// the first 8 bytes; the control below holds that the test sees it.
	gcm, err := os.ReadFile("../../std/crypto/aesgcm/aesgcm.dx")
	if err != nil {
		t.Fatal(err)
	}
	tagCheck := regexp.MustCompile(`(?s)fn tag_matches\(y: \[2\]u64, t: string\) -> bool \{\n(.*?)\n\}`).FindSubmatch(gcm)
	if tagCheck == nil {
		t.Fatal("AES-GCM tag check source anchor missing")
	}
	// ct.defined is the identity outside Valgrind; the guard's program
	// does without internal/ct. The tag's two words are read from
	// memory, as open reads them from the sealed string, but from two
	// of the package's words, which have no bounds to check.
	tagBody := regexp.MustCompile(`return ct\.defined\((.*)\)\n?$`).ReplaceAllString(string(tagCheck[1]), "let ok = $1")
	tagBody = strings.NewReplacer("word(t, 0)", "tag_w0", "word(t, 8)", "tag_w8").Replace(tagBody)
	if strings.Contains(tagBody, "ct.") || strings.Contains(tagBody, "return") || strings.Contains(tagBody, "word(") || !strings.Contains(tagBody, "let ok = ") {
		t.Fatalf("AES-GCM tag check: the body changed shape, the guard's renaming missed some of it:\n%s", tagBody)
	}
	// Alone, returning the bool, no compiler splits it: clang does
	// where the verdict decides a branch that does something, as open's
	// wipes and returns. So the entry branches on it to a call, and the
	// one conditional branch that leaves is the verdict's, public; a
	// second is the split (verdictBranchOnly).
	fmt.Fprintf(&b, "let mut tag_refusals: u64 = 0\n@noinline fn tag_refused() { tag_refusals = tag_refusals + 1 }\n")
	// The check is in the entry's own body: a function that holds a
	// secret is called through its scrub's entry, which no compiler
	// inlines, and it is open's branch on the verdict that clang splits.
	fmt.Fprintf(&b, "let mut tag_w0: u64 = 0\nlet mut tag_w8: u64 = 0\n")
	fn("aesgcm_tag", "y0: u64, y1: u64", "u64",
		"    let y: [2]u64 = [y0, y1]\n"+tagBody+"\n    if !ok {\n        tag_refused()\n        return 1\n    }\n    return 0\n")
	// subtle.equal, under every hmac.equal (#1916): its body as
	// subtle.dx has it, inlined at a known length, 16 and 32 bytes, into
	// a consumer that branches on the answer to a call, as a tag check
	// does. Its verdict is the call of none_differ, @noinline, so that
	// no compiler can test the joined difference in parts. The test
	// holds that the call is there and that none_differ is one test,
	// no branch (subtleEqualChecks); the same body with the verdict
	// written inline, diff == 0, is built beside it, and each build logs
	// what it makes of that. The strings are made from two of the
	// package's words that eq_refused writes, which no compiler knows at
	// the start: made from constants, a compiler knew they differed and
	// left no comparison at all.
	sub, err := os.ReadFile("../../std/crypto/subtle/subtle.dx")
	if err != nil {
		t.Fatal(err)
	}
	eqBody := regexp.MustCompile(`(?s)pub fn equal\(a: string, b: string\) -> bool \{\n(.*?)\n\}`).FindSubmatch(sub)
	// Whatever its attributes, so that without @noinline it is the
	// call's check below that fails, not this anchor.
	eqVerdict := regexp.MustCompile(`(?m)^(?:@\w+ )*fn none_differ\(diff: u8\) -> bool => .*$`).Find(sub)
	if eqBody == nil || eqVerdict == nil {
		t.Fatal("subtle.equal or none_differ source anchor missing")
	}
	body := strings.Replace(string(eqBody[1]), "return false", "return 2", 1)
	body = regexp.MustCompile(`return ct\.defined\((.*)\)\n?$`).ReplaceAllString(body, "let ok = $1")
	if strings.Contains(body, "ct.") || strings.Contains(body, "return true") || !strings.Contains(body, "let ok = none_differ(diff)") {
		t.Fatalf("subtle.equal: the body changed shape, the guard's renaming missed some of it:\n%s", body)
	}
	fmt.Fprintf(&b, "%s\nlet mut eq_refusals: u64 = 0\nlet mut eq_misses: u64 = 0\n@noinline fn eq_refused(k: u64) {\n    eq_refusals = eq_refusals + k\n    eq_misses = eq_misses ^ k\n}\n", eqVerdict)
	fmt.Fprintf(&b, "@noinline fn eq_bytes(seed: int) -> string {\n    let mut s = \"\"\n    for i in 0..48 as int { s.push_byte(u8.truncate(i + seed)) }\n    return s\n}\nlet eq_x = eq_bytes(eq_refusals as int)\nlet eq_y = eq_bytes(eq_misses as int)\n")
	for _, n := range []int{16, 32} {
		for _, form := range []struct{ suffix, verdict string }{{"", "none_differ(diff)"}, {"_inline", "diff == 0"}} {
			fn(fmt.Sprintf("subtle_equal%d%s", n, form.suffix), "k: u64", "u64",
				fmt.Sprintf("    let a = eq_x[0..%d]\n    let b = eq_y[0..%d]\n%s\n    if !ok {\n        eq_refused(k)\n        return 1\n    }\n    return 0\n",
					n, n, strings.Replace(body, "none_differ(diff)", form.verdict, 1)))
		}
	}
	// The positive controls (#1931): a conditional branch and a select
	// on public values, planted in the program every build compiles, so
	// that a spelling of either the matcher does not know fails the
	// build loudly instead of letting it pass. The branch decides a
	// call, which no compiler makes a select of; the select picks
	// between two values and nothing else.
	fmt.Fprintf(&b, "let mut planted_calls: u64 = 0\n@noinline fn planted_side(x: u64) { planted_calls = planted_calls + x }\n")
	fn("planted_branch", "a: u64, b: u64", "u64", "    if a < b {\n        planted_side(a)\n        return 1\n    }\n    return 0\n")
	fn("planted_select", "a: u64, b: u64, x: u64, y: u64", "u64", "    return if a < b { x } else { y }\n")
	// A jump table: a match of sixteen arms on a public value, each a
	// call of a function of its own, which compilers make an indirect
	// jump through a table, and isaChecks must report as one (#1939,
	// asm's review). Eight arms were a chain of compares under clang on
	// arm64, which makes a table only for more cases.
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&b, "@noinline fn planted_arm%d(x: u64) { planted_calls = planted_calls ^ (x + %d) }\n", i, 2*i+1)
	}
	var arms strings.Builder
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&arms, "        %d => planted_arm%d(k)\n", i, i)
	}
	fn("planted_switch", "k: u64", "u64", "    match k {\n"+arms.String()+"        _ => planted_side(k)\n    }\n    return k\n")
	// A conditional negate, which arm64 compilers write as cneg, the
	// alias selectLike must know too (#1935).
	fn("planted_negate", "a: u64, b: u64, x: u64", "u64", "    return if a < b { u64.wrapping_sub(0, x) } else { x }\n")
	b.WriteString("fn main() { }\n")
	return "import \"crypto/subtle\"\n" + b.String(), names
}

// secretScalar matches a Secret of a number, the type a C crossing
// declassifies (#1793).
var secretScalar = regexp.MustCompile(`^Secret\[(\w+)\]$`)

// splitParams splits a parameter list at its top-level commas.
func splitParams(params string) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range params {
		switch r {
		case '[', '(':
			depth++
		case ']', ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(params[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(params[start:]))
}

// secretSelectProbe is C that every compiler at -O2 makes a select or a
// branch of: the control of a build whose compiler keeps the arithmetic
// of a mask even without the barriers.
const secretSelectProbe = "unsigned long dx_probe_select(unsigned long a, unsigned long b, unsigned long x, unsigned long y) { return a == b ? x : y; }\n"

// selectLike reports whether an instruction is a conditional branch or
// a conditional move or select, on amd64 or arm64: what a compiler
// makes of a mask it has seen through. A set-from-flags (setcc, cset,
// csetm) is no branch and takes the same time, and is allowed.
func selectLike(mnemonic string) bool {
	m := strings.ToLower(mnemonic)
	switch {
	case strings.HasPrefix(m, "j"):
		return !strings.HasPrefix(m, "jmp")
	case strings.HasPrefix(m, "cmov"), strings.HasPrefix(m, "b."):
		return true
	case arm64BareConds[m]:
		return true
	}
	switch m {
	case "cbz", "cbnz", "tbz", "tbnz", "csel", "csinc", "csinv", "csneg", "fcsel",
		// csinc, csinv and csneg as gcc and objdump print them when both
		// sources are one register: a select still (#1935, asm's review).
		"cinc", "cinv", "cneg",
		// amd64's conditional branches that do not start with a j.
		"loop", "loope", "loopz", "loopne", "loopnz":
		return true
	}
	// Not reported: cset and csetm, and amd64's setcc, which make a
	// flag into a value without choosing between values or paths, as a
	// mask is made; and ccmp and ccmn, which only set the flags.
	return false
}

// arm64BareConds are arm64's conditional branches as gcc writes them,
// without the dot clang puts after the b: bcc where clang writes b.cc
// (#1931). The fourteen conditions that branch on the flags, with the
// aliases hs and lo (bhs is bcs, blo is bcc); bal and bnv always
// branch. Spelled out rather than matched as b and a suffix, which
// would take bl, blr, bic, bit, bif, bsl, bfi and the rest.
var arm64BareConds = map[string]bool{
	"beq": true, "bne": true, "bcs": true, "bhs": true, "bcc": true, "blo": true,
	"bmi": true, "bpl": true, "bvs": true, "bvc": true, "bhi": true, "bls": true,
	"bge": true, "blt": true, "bgt": true, "ble": true,
}

// plantedChecks holds the positive controls (#1931): in each build the
// planted conditional branch is reported as a branch, and the planted
// select as a select or a branch, so that a spelling of either that
// selectLike does not know, as gcc's bcc for b.cc was on arm64, fails
// the build instead of letting it pass with nothing found.
func plantedChecks(t *testing.T, build, asm string, funcs []string) {
	t.Helper()
	n := 0
	for _, fn := range funcs {
		if !strings.Contains(fn, "planted_") {
			continue
		}
		n++
		found, seen := selectsIn(asm, []string{fn})
		if !seen[fn] {
			t.Errorf("%s: %s is not in the code made", build, fn)
			continue
		}
		branches := 0
		for _, m := range found[fn] {
			if !isSelectInsn(m) {
				branches++
			}
		}
		switch {
		case strings.Contains(fn, "planted_branch") && branches == 0:
			t.Errorf("%s: the planted conditional branch is not reported (%v): this build's spelling of a branch is one selectLike does not know\n%s", build, found[fn], funcAsm(asm, fn))
		case strings.Contains(fn, "planted_select") && len(found[fn]) == 0:
			t.Errorf("%s: the planted select is not reported: this build's spelling of a select or a branch is one selectLike does not know\n%s", build, funcAsm(asm, fn))
		case strings.Contains(fn, "planted_switch"):
			// isaChecks holds it: its jump table is an indirect jump.
			t.Logf("%s: %s branches: %s", build, fn, strings.Join(found[fn], " "))
		case strings.Contains(fn, "planted_negate") && len(found[fn]) == 0:
			t.Errorf("%s: the planted conditional negate is not reported: this build's spelling of it is one selectLike does not know\n%s", build, funcAsm(asm, fn))
		default:
			t.Logf("%s: %s reported: %s", build, fn, strings.Join(found[fn], " "))
		}
	}
	if n != 4 {
		t.Errorf("%s: %d planted controls in the code made, want 4", build, n)
	}
}

// isSelectInsn reports whether m, which selectLike reports, is a select
// (cmov, csel and its kind) rather than a conditional branch.
func isSelectInsn(m string) bool {
	m = strings.ToLower(m)
	switch m {
	case "fcsel", "cinc", "cinv", "cneg":
		return true
	}
	return strings.HasPrefix(m, "cmov") || strings.HasPrefix(m, "cs")
}

// subtleEqualChecks holds subtle.equal's verdict out of line (#1916):
// in each consumer that inlines equal at 16 and 32 bytes, the answer is
// a call of none_differ, and none_differ is one test of one value, with
// no branch or select, so no compiler tests the joined difference in
// parts. The consumers with the verdict written inline, diff == 0,
// equal's form before #1916, are logged: what each build makes of
// them is the record of whether the split was there to stop.
func subtleEqualChecks(t *testing.T, build, asm string, funcs []string) {
	t.Helper()
	verdict := ""
	for _, fn := range funcs {
		if strings.Contains(fn, "subtle_equal") {
			verdict = fn[:strings.Index(fn, "subtle_equal")] + "none_differ"
			break
		}
	}
	if verdict == "" {
		t.Errorf("%s: no subtle.equal consumer in the code made", build)
		return
	}
	body := funcAsm(asm, verdict)
	if body == "" {
		t.Errorf("%s: %s is not in the code made: the verdict was inlined", build, verdict)
	} else if sel, _ := selectsIn(asm, []string{verdict}); len(sel) > 0 {
		t.Errorf("%s: %s branches or selects: %s", build, verdict, strings.Join(sel[verdict], " "))
	}
	for _, fn := range funcs {
		if !strings.Contains(fn, "subtle_equal") {
			continue
		}
		code := funcAsm(asm, fn)
		calls := false
		for _, line := range strings.Split(code, "\n") {
			f := strings.Fields(line)
			if len(f) > 1 && (f[0] == "call" || f[0] == "callq" || f[0] == "bl" || f[0] == "b" || f[0] == "jmp") && strings.Contains(f[1], "none_differ") {
				calls = true
			}
		}
		inline := strings.HasSuffix(fn, "_inline") || strings.HasSuffix(fn, "_inline_sb")
		sel, _ := selectsIn(asm, []string{fn})
		switch {
		case inline:
			t.Logf("%s, the verdict inline (diff == 0): %s", fn, strings.Join(sel[fn], " "))
		case !calls:
			t.Errorf("%s: no call of none_differ: the verdict is in the consumer, where a compiler may test the difference in parts\n%s", fn, code)
		default:
			t.Logf("%s, the verdict out of line: %s", fn, strings.Join(sel[fn], " "))
		}
	}
}

// verdictBranchOnly reports whether ins, what selectsIn found in a
// function, is at most one conditional branch and no select: the
// branch on a public verdict, as aesgcm_tag has (#1916). Two are the
// verdict tested in parts.
func verdictBranchOnly(ins []string) bool {
	if len(ins) > 1 {
		return false
	}
	for _, m := range ins {
		m = strings.ToLower(m)
		if strings.HasPrefix(m, "cmov") || strings.HasPrefix(m, "cs") || m == "fcsel" {
			return false
		}
	}
	return true
}

// funcAsm is the assembly of the function name in asm: from its label to
// the next function's, or to the end.
func funcAsm(asm, name string) string {
	var b strings.Builder
	in := false
	for _, line := range strings.Split(asm, "\n") {
		if f := strings.Fields(line); len(f) > 0 && strings.HasSuffix(f[0], ":") && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, " ") {
			label := strings.TrimPrefix(strings.TrimSuffix(f[0], ":"), "_")
			if label == name {
				in = true
				continue
			}
			if in && !strings.HasPrefix(label, ".L") && !strings.HasPrefix(label, "L") {
				break
			}
		}
		if in {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

// overflowJumpExempted reports whether fn's assembly in asm has a
// conditional jump that selectsIn exempts as the stack check's: some
// select-like jump of fn that the full reader reports and the reader
// told to report every jump does not, which only a target whose block is
// the call of dx_stack_overflow alone can make.
func overflowJumpExempted(asm, fn string) bool {
	all := 0
	for _, line := range strings.Split(funcAsm(asm, fn), "\n") {
		if f := strings.Fields(line); len(f) > 0 && !strings.HasPrefix(f[0], ".") && !strings.HasPrefix(f[0], "#") && selectLike(f[0]) {
			all++
		}
	}
	found, _ := selectsIn(asm, []string{fn})
	return len(found[fn]) < all
}

// selectsIn finds, in assembly text, the instructions of each named
// function that selectLike reports, and which of the functions it saw.
func selectsIn(asm string, names []string) (map[string][]string, map[string]bool) {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	found := map[string][]string{}
	seen := map[string]bool{}
	// The blocks that report a stack overflow: a jump to one is the
	// prologue's check of the frame's address against the stack's limit,
	// public, which a function of lanes carries (#1862), not a select. A
	// block counts only when its first instruction, past directives and
	// comments, is the call of dx_stack_overflow: a block that does
	// anything first, or that a function's code falls into, is not one,
	// and a jump to it is reported as any other.
	overflow := map[string]bool{}
	block, first := "", false
	for _, line := range strings.Split(asm, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && strings.HasSuffix(f[0], ":") && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, " ") {
			block, first = strings.TrimSuffix(f[0], ":"), true
			continue
		}
		if !first || len(f) == 0 || strings.HasPrefix(f[0], ".") || strings.HasPrefix(f[0], "#") || strings.HasPrefix(f[0], "//") {
			continue
		}
		first = false
		switch f[0] {
		case "call", "callq", "bl", "b", "jmp":
			if len(f) > 1 && strings.Contains(f[1], "dx_stack_overflow") {
				overflow[block] = true
			}
		}
	}
	cur := ""
	for _, line := range strings.Split(asm, "\n") {
		if f := strings.Fields(line); len(f) > 0 && strings.HasSuffix(f[0], ":") && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, " ") {
			// A label, which clang follows with a comment.
			label := strings.TrimSuffix(f[0], ":")
			// Native Darwin gcc uses Mach-O's leading underscore.
			if !want[label] && want[strings.TrimPrefix(label, "_")] {
				label = strings.TrimPrefix(label, "_")
			}
			if want[label] {
				cur = label
				seen[label] = true
				continue
			}
			if !strings.HasPrefix(label, ".L") && !strings.HasPrefix(label, "L") {
				cur = "" // another function
			}
			continue
		}
		f := strings.Fields(line)
		if cur == "" || len(f) == 0 {
			continue
		}
		if f[0] == ".size" || f[0] == ".cfi_endproc" {
			cur = ""
			continue
		}
		if !strings.HasPrefix(f[0], ".") && !strings.HasPrefix(f[0], "#") && !strings.HasPrefix(f[0], "//") && selectLike(f[0]) {
			if len(f) > 1 && overflow[strings.TrimSuffix(f[len(f)-1], ",")] {
				continue
			}
			found[cur] = append(found[cur], f[0])
		}
	}
	return found, seen
}

// TestSecretNoBranch holds the backends to the checker (docs/secrets.md,
// step 2): a function that selects by a mask of secrets is compiled at
// -O2 by gcc and clang through the C backend and by clang through the
// LLVM backend, for amd64 and arm64, and the code made has no
// conditional branch, conditional move or select. The same functions
// built without the value barriers are the control: there the
// compilers see that a mask is all ones or zero and make selects and
// branches of it, which shows the test can fail. A C compiler that keeps
// the arithmetic even then, as gcc 13 does, is held to a plain ?:
// instead, which it makes a select of. The C is that of a
// freestanding build (-target none/ARCH), which needs no C library's
// headers, so clang builds it for either architecture on any machine.
func TestSecretNoBranch(t *testing.T) {
	t.Parallel()
	gcc, gccErr := exec.LookPath("gcc")
	clang, clangErr := exec.LookPath(clangPath())
	if gccErr != nil && clangErr != nil {
		t.Skip("no gcc and no clang")
	}
	gccArch := ""
	if gccErr == nil {
		if out, err := exec.Command(gcc, "-dumpmachine").Output(); err == nil {
			switch m := strings.TrimSpace(string(out)); {
			case strings.HasPrefix(m, "x86_64"):
				gccArch = "amd64"
			case strings.HasPrefix(m, "aarch64"):
				gccArch = "arm64"
			}
		}
	}
	triples := map[string]string{"amd64": "x86_64-linux-gnu", "arm64": "aarch64-linux-gnu"}
	for _, arch := range []string{"amd64", "arm64"} {
		tg, err := target.Parse("none/" + arch)
		if err != nil {
			t.Fatal(err)
		}
		check := func(src string) *checker.Info {
			info, errs := checker.Check(checker.Config{StdRoot: "../../std", Target: tg}, "select.dx", []byte(src))
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			return info
		}
		cSrc, cNames := secretSelectSource(t, true)
		c, err := Generate(check(cSrc))
		if err != nil {
			t.Fatal(err)
		}
		var cFuncs []string
		for _, n := range cNames {
			if strings.HasPrefix(n, "subtle_equal") || strings.HasPrefix(n, "planted_") {
				// subtle.equal's consumers hold no secret: no scrub's
				// entry, the body is the function.
				cFuncs = append(cFuncs, "dxe_main_f_"+n)
				continue
			}
			cFuncs = append(cFuncs, "dxe_main_f_"+n+"_sb") // the body behind the scrub's entry (scrub.go), which the exported ct_ wrapper calls
		}
		llSrc, llNames := secretSelectSource(t, false)
		_, ll, err := GenerateLLVM(check(llSrc))
		if err != nil {
			t.Fatal(err)
		}
		var llFuncs []string
		for _, n := range llNames {
			llFuncs = append(llFuncs, "ll_dxe_main_f_"+n)
		}
		// The functions are uncalled, and internal: made external, they
		// stay in the code with arguments nothing is known of.
		ll = strings.ReplaceAll(ll, "define internal ", "define ")
		// The scrub's mark (scrub.go) takes the lower of two addresses,
		// which are public, with a select: kept as it is.
		ll = regexp.MustCompile(`call i64 @llvm\.umin\.i64\(i64 ([^,]+), i64 ([^)]+)\)`).ReplaceAllString(ll, "or i64 $2, 0")
		if n := strings.Count(ll, `asm ""`); n == 0 {
			t.Fatalf("%s: the IR has no value barrier", arch)
		}
		// The control's IR: each barrier replaced by the value itself.
		llBare := regexp.MustCompile(`call i64 asm "", "=r,0"\(i64 ([^)]+)\)`).ReplaceAllString(ll, "or i64 $1, 0")

		type build struct {
			name  string
			cc    string
			args  []string
			file  string
			text  string
			funcs []string
		}
		var builds []build
		header, _ := FreestandingRuntime()
		// Without the scrub's mark, a comparison of two addresses,
		// which are public, that may compile to a branch (scrub.go).
		cflags := append([]string{"-std=gnu11", "-O2", "-S", "-o", "-", "-DDX_SCRUB_MARK()=do {} while (0)"}, target.FreestandingFlags(tg)...)
		// And Simd as scalars, as a target without vectors has it (#1862).
		portable := append(append([]string{}, cflags...), "-DDX_SIMD_PORTABLE")
		if gccErr == nil && gccArch == arch {
			builds = append(builds, build{"gcc", gcc, cflags, "select.c", c, cFuncs},
				build{"gcc-portable", gcc, portable, "select.c", c, cFuncs})
		}
		if clangErr == nil {
			builds = append(builds,
				build{"clang", clang, append([]string{"--target=" + triples[arch]}, cflags...), "select.c", c, cFuncs},
				build{"clang-portable", clang, append([]string{"--target=" + triples[arch]}, portable...), "select.c", c, cFuncs},
				build{"llvm", clang, []string{"--target=" + triples[arch], "-O2", "-S", "-o", "-", "-Wno-override-module"}, "select.ll", ll, llFuncs})
		}
		for _, b := range builds {
			t.Run(arch+"/"+b.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "deox.h"), []byte(header), 0o644); err != nil {
					t.Fatal(err)
				}
				compile := func(text string, extra ...string) string {
					in := filepath.Join(dir, b.file)
					if err := os.WriteFile(in, []byte(text), 0o644); err != nil {
						t.Fatal(err)
					}
					args := append(append(append([]string{}, b.args...), "-I"+dir), extra...)
					out, err := exec.Command(b.cc, append(args, in)...).CombinedOutput()
					if err != nil {
						t.Fatalf("%s: %v\n%s", b.cc, err, out)
					}
					return string(out)
				}
				found, seen := selectsIn(compile(b.text), b.funcs)
				for _, fn := range b.funcs {
					if !seen[fn] {
						t.Errorf("%s is not in the code made", fn)
					}
				}
				isaChecks(t, arch, b.name, compile(b.text), b.funcs)
				subtleEqualChecks(t, b.name, compile(b.text), b.funcs)
				plantedChecks(t, b.name, compile(b.text), b.funcs)
				for fn, ins := range found {
					if strings.Contains(fn, "aesgcm_tag") && verdictBranchOnly(ins) {
						continue
					}
					if strings.Contains(fn, "subtle_equal") {
						continue // its slices' bounds are checked; subtleEqualChecks holds it
					}
					if strings.Contains(fn, "planted_") {
						continue // the positive controls: plantedChecks holds them
					}
					t.Errorf("%s selects on a secret mask: %s", fn, strings.Join(ins, " "))
				}
				control := ""
				if b.name == "llvm" {
					control = compile(llBare)
				} else {
					control = compile(b.text, "-DDX_CT_NO_BARRIER")
				}
				// The stack-check rule hides no select: lanes_control
				// carries the check, and its select is still reported
				// without the barrier, by every compiler that makes one.
				for _, fn := range b.funcs {
					if !strings.Contains(fn, "lanes_control") {
						continue
					}
					if !strings.Contains(funcAsm(control, fn), "dx_stack_overflow") {
						t.Errorf("%s carries no stack check: it does not test the rule", fn)
					}
					if !overflowJumpExempted(control, fn) {
						t.Errorf("%s: no jump to a block that is only the call of dx_stack_overflow: the rule exempts nothing here, or its block holds more\n%s", fn, funcAsm(control, fn))
					}
					if bare, _ := selectsIn(control, []string{fn}); len(bare) == 0 && !strings.HasPrefix(b.name, "gcc") {
						t.Errorf("%s: without the barrier its select is not reported: the stack-check rule hides it", fn)
					}
				}
				// The negative check of #1916: without the barrier, clang
				// splits AES-GCM's tag check into a branch per word, and
				// the test reports it.
				// Every build says what it makes of it without the barrier.
				for _, fn := range b.funcs {
					if !strings.Contains(fn, "aesgcm_tag") {
						continue
					}
					bare, _ := selectsIn(control, []string{fn})
					t.Logf("%s without the barrier: %s", fn, strings.Join(bare[fn], " "))
					if strings.HasPrefix(b.name, "clang") && verdictBranchOnly(bare[fn]) {
						t.Errorf("%s: without the barrier the tag check is one branch (%s): the test would not see #1916's split\n%s", fn, strings.Join(bare[fn], " "), funcAsm(control, fn))
					}
				}
				var masks []string
				for _, fn := range b.funcs {
					if !strings.Contains(fn, "aesgcm_tag") && !strings.Contains(fn, "subtle_equal") && !strings.Contains(fn, "planted_") {
						masks = append(masks, fn)
					}
				}
				if bare, _ := selectsIn(control, masks); len(bare) == 0 {
					if b.name == "llvm" {
						t.Errorf("without the barriers too the code has no select or branch: the control does not show that this test can fail")
						return
					}
					// Some compilers keep the arithmetic of these masks
					// even without the barriers, gcc 13 at -O2 among them:
					// they never see that it is a comparison. A plain ?:
					// is a select to any of them, and the test must see
					// it there, built by the same compiler with the same
					// flags.
					probe, _ := selectsIn(compile(secretSelectProbe), []string{"dx_probe_select"})
					if len(probe) == 0 {
						t.Errorf("without the barriers too the code has no select or branch, and a plain ?: has none either: the control does not show that this test can fail")
						return
					}
					t.Logf("%s makes no select of these masks even without the barriers; its select of a plain ?: (%s) shows the test sees one", b.name, strings.Join(probe["dx_probe_select"], " "))
				}
			})
		}
	}
}

// secretWipeSource holds functions whose locals hold secrets, left by
// each way out of a scope: the end of a block, a return, an early
// return, a ? that returns the error, a break and a continue.
const secretWipeSource = `struct Fe { v: [5]Secret[u64] }

fn fail(n: int) -> Result[int, string] {
    if n < 0 { return Err("negative") }
    return Ok(n)
}

// The end of a block: one wipe.
fn block(x: u64) -> u64 {
    let mut out: u64 = 0
    {
        let k: [4]Secret[u64] = [x, x, x, x]
        out = declassify(k[2])
    }
    return out
}

// A return, and an early one: a wipe on each.
fn returns(x: u64) -> u64 {
    let f = Fe{ v: [x, x, x, x, x] }
    if x == 0 { return 1 }
    return declassify(f.v[3])
}

// A ? that returns the error, and the return after it.
fn try_(n: int) -> int {
    let r = tried(n) or -1
    return r
}
fn tried(n: int) -> Result[int, string] {
    let k: [2]Secret[u8] = [1, 2]
    let v = fail(n)?
    return Ok(v + declassify(k[0]) as int)
}

// A break, a continue and the end of each round.
fn loop_(n: int) -> u64 {
    let mut total: u64 = 0
    for i in 0..n {
        let t: [3]Secret[u64] = [i as u64, 1, 2]
        if i == 1 { continue }
        if i == 3 { break }
        total = total + declassify(t[0])
    }
    return total
}

// A declared local, assigned later.
fn later(x: u8) -> u8 {
    let mut k: [2]Secret[u8]
    k = [x, x]
    return declassify(k[1])
}

// Nothing to wipe: a scalar secret, one vector of secret lanes, a
// parameter, a public array.
fn none(p: [4]Secret[u8], x: u64) -> u64 {
    let s: Secret[u64] = x
    let pub_: [2]u64 = [x, x]
    let v = Simd[Secret[u64], 2].splat(s)
    return declassify(v[1] ^ p[0] as u64) ^ pub_[1]
}

// A List of secrets grows by dx_list_grow_wipe and is wiped when
// dropped; a channel of them wipes the slot a value is received from.
fn lists() -> u32 {
    let mut l = [Secret[u32]][]
    for i in 0..20 { l.push(i as u32) }
    return declassify(l[19])
}
fn chans() -> u8 {
    let c = chan [2]Secret[u8](2)
    c <- [1, 2]
    let zero: [2]Secret[u8] = [0, 0]
    let got = <-c or zero
    return declassify(got[1])
}
// A box of secrets is wiped before it is freed.
struct Ks { rk: [2]Simd[Secret[u32], 4] }
fn boxed() -> u32 {
    let mut k = Ks()
    k.rk[1] = Simd[Secret[u32], 4].splat(7)
    let r = ref k
    return declassify(r.rk[1][2])
}

fn main() {
    println(f"{block(5)} {returns(6)} {returns(0)} {try_(3)} {try_(-3)} {loop_(5)} {later(8)} {none([1, 2, 3, 4], 9)} {lists()} {chans()} {boxed()}")
}
`

// funcText cuts the definition of the function whose header contains
// name out of a C or IR unit: from the header to the next line that is
// a lone closing brace.
func funcText(unit, name string) string {
	at := -1
	for i := 0; ; {
		j := strings.Index(unit[i:], name+"(")
		if j < 0 {
			break
		}
		j += i
		lineStart := strings.LastIndex(unit[:j], "\n") + 1
		lineEnd := strings.Index(unit[j:], "\n") + j
		if strings.HasSuffix(strings.TrimSpace(unit[lineStart:lineEnd]), "{") {
			at = lineStart
			break
		}
		i = j + len(name)
	}
	if at < 0 {
		return ""
	}
	end := strings.Index(unit[at:], "\n}\n")
	if end < 0 {
		return unit[at:]
	}
	return unit[at : at+end+3]
}

// TestSecretWipe holds both backends to the wipe of docs/secrets.md
// (step 4): a local array or struct that holds secrets is overwritten
// with zeros (dx_ct_wipe in C, a volatile memset in the IR) on every path out of its scope, the end
// of a block, a return, a ? and a break and a continue included, and
// nothing else is: not a scalar secret, not a parameter, not a public
// array. The C and the IR are read for the calls, a wipe for each exit
// of each scope, and for the wiping growth and drop of a List of
// secrets, the wiping channel and the wipe of a box of secrets before
// it is freed; and the program is run under both
// backends, to show
// that a returned value is computed before the local it came from is
// wiped.
func TestSecretWipe(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "wipe.dx", []byte(secretWipeSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	// Each function, and the wipes the exits of its scopes make; and,
	// in the C backend's code, the wipe of the temporary a let of a
	// literal that holds a value copies from, at once (#1796).
	want := []struct {
		fn    string
		wipes int
		lits  int
	}{
		{"block", 1, 1}, {"returns", 2, 1}, {"tried", 2, 0}, {"loop_", 3, 1}, {"later", 1, 0}, {"none", 0, 0},
	}
	const out = "5 6 1 4 -1 2 8 1 19 2 7\n"
	count := func(t *testing.T, unit, prefix, call string, lits bool) {
		for _, w := range want {
			text := bodyText(unit, prefix+w.fn)
			if text == "" {
				t.Errorf("%s%s is not in the code made", prefix, w.fn)
				continue
			}
			n, wipes := strings.Count(text, call), w.wipes
			if lits {
				wipes += w.lits
			}
			if n != wipes {
				t.Errorf("%s wipes %d times, want %d:\n%s", w.fn, n, wipes, text)
			}
		}
	}
	run := func(t *testing.T, bin string) {
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if string(got) != out {
			t.Errorf("got %q, want %q", got, out)
		}
	}
	// The C of either backend: the list's drop and the channel's
	// making, and the C backend's push; the LLVM backend's is IR.
	containers := func(t *testing.T, c string, more ...string) {
		for _, s := range append([]string{"(dx_size)b * sizeof(dxt_Secret_u32));", "dx_chan_wiping(dx_chan_new(", "dx_rt_wipe(&p->val, sizeof p->val); dx_box_dead(&p->hdr);"}, more...) {
			if !strings.Contains(c, s) {
				t.Errorf("the C has no %s", s)
			}
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		count(t, c, "dxe_main_f_", "dx_ct_wipe(&", true)
		containers(t, c, "dx_list_grow_wipe((dx_list_raw *)")
		run(t, compileC(t, c, Links(info)...))
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		count(t, ll, "@ll_dxe_main_f_", "i1 true)", false)
		containers(t, bc)
		if !strings.Contains(ll, "call void @dx_list_grow_wipe(") {
			t.Errorf("the IR's push does not grow by dx_list_grow_wipe")
		}
		run(t, compileLLVM(t, bc, ll))
	})
}

// secretHasherSource hashes with a local Hasher and Shake of sha3,
// whose state is secret lanes (docs/postquantum.md, step 1).
const secretHasherSource = `import "crypto/sha3"
import "encoding/hex"

fn digest(s: string) -> string {
    let mut h = sha3.new()
    h.update(s)
    return hex.encode(h.sum())
}

fn squeezed(s: string) -> string {
    let mut x = sha3.new_shake128()
    x.update(s)
    return hex.encode(x.sum_len(8))
}

fn main() {
    let d = sha3.hash
    println(f"{digest("abc")} {squeezed("")} {d.digest_size()}")
}
`

// secretForeignSource has the system's random bytes written straight
// into an array of secrets, through a foreign function that takes a
// *mut Secret[u8] (docs/secrets.md, step 8).
const secretForeignSource = `import "ffi"
import "crypto/subtle"
extern "c" fn getentropy(buf: *mut Secret[u8], n: ffi.c_size_t) -> ffi.c_int
fn main() {
    let mut key = [32]Secret[u8]{}
    let mut rc: ffi.c_int = 0
    unsafe { rc = getentropy(&key[0], 32 as ffi.c_size_t) }
    let zeros = [32]Secret[u8]{}
    println(f"{rc} {declassify(subtle.equal_secrets(key[..], zeros[..]))}")
}
`

// TestSecretForeign runs secretForeignSource under both backends: the
// C function fills the secrets, which are then not all zero.
func TestSecretForeign(t *testing.T) {
	needCC(t)
	if runtime.GOOS == "windows" {
		t.Skip("getentropy is not Windows'")
	}
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "foreign.dx", []byte(secretForeignSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	run := func(t *testing.T, bin string) {
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if string(got) != "0 0\n" {
			t.Errorf("got %q, want the call to succeed and the key not to be zeros", got)
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileC(t, c, Links(info)...))
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileLLVM(t, bc, ll))
	})
}

// TestSecretHasher holds sha3 to what its secret state promises: a
// local Hasher or Shake is wiped where its scope ends, under both
// backends; the package's descriptors, Hashers built by functions,
// are still static data; and the digests are SHA3-256 and SHAKE128's.
func TestSecretHasher(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "hasher.dx", []byte(secretHasherSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	const out = "3a985da74fe225b2045c172d6bd390bd855f086e3e9d525b46bfe24511431532 7f9c2ba4e88f827d 32\n"
	run := func(t *testing.T, bin string) {
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if string(got) != out {
			t.Errorf("got %q, want %q", got, out)
		}
	}
	wiped := func(t *testing.T, unit, prefix, call string) {
		for _, fn := range []string{"digest", "squeezed"} {
			text := bodyText(unit, prefix+fn)
			if text == "" {
				t.Errorf("%s%s is not in the code made", prefix, fn)
			} else if !strings.Contains(text, call) {
				t.Errorf("%s does not wipe its hasher:\n%s", fn, text)
			}
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		wiped(t, c, "dxe_main_f_", "dx_ct_wipe(&")
		if !strings.Contains(c, "static const dxt_crypto_sha3_Hasher dxg_hash = {") {
			t.Errorf("sha3.hash is not static data")
		}
		run(t, compileC(t, c, Links(info)...))
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		wiped(t, ll, "@ll_dxe_main_f_", "i1 true)")
		run(t, compileLLVM(t, bc, ll))
	})
}

// secretArraysSource takes public arrays where arrays of secrets are
// wanted: in a let, a field, an argument and a returned value.
const secretArraysSource = `let limbs: [3]u64 = [1, 2, 3]
struct Fe { v: [3]Secret[u64] }
fn sum(b: [4]Secret[u8]) -> Secret[u8] { return u8.wrapping_add(u8.wrapping_add(b[0], b[1]), u8.wrapping_add(b[2], b[3])) }
fn wide() -> [4]Secret[u8] {
    let b: [4]u8 = [9, 8, 7, 6]
    return b
}
fn main() {
    let f = Fe{ v: limbs }
    let mut b: [4]u8 = [10, 20, 30, 40]
    let s: [4]Secret[u8] = b
    b[0] = 0
    let w = wide()
    println(f"{declassify(f.v[2])} {declassify(sum(b))} {declassify(s[0])} {declassify(sum(w))}")
}
`

// TestSecretArrays runs secretArraysSource under both backends: a public
// array is copied into an array of secrets, which the C backend gives
// the same C type.
func TestSecretArrays(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "arrays.dx", []byte(secretArraysSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	const out = "3 90 10 30\n"
	run := func(t *testing.T, bin string) {
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if string(got) != out {
			t.Errorf("got %q, want %q", got, out)
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileC(t, c, Links(info)...))
	})
	t.Run("llvm", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath(clangPath()); err != nil {
			t.Skip("no clang")
		}
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatal(err)
		}
		run(t, compileLLVM(t, bc, ll))
	})
}

// TestSelectLikeArm64Bare holds selectLike to arm64's conditions as gcc
// writes them, and to nothing else that starts with a b (#1931).
func TestSelectLikeArm64Bare(t *testing.T) {
	for _, m := range []string{"beq", "bne", "bcs", "bhs", "bcc", "blo", "bmi", "bpl", "bvs", "bvc", "bhi", "bls", "bge", "blt", "bgt", "ble", "b.ne", "b.cc", "cinc", "cinv", "cneg", "loop", "loopne"} {
		if !selectLike(m) {
			t.Errorf("%s is a conditional branch and is not reported", m)
		}
	}
	for _, m := range []string{"b", "bl", "blr", "br", "bal", "bic", "bics", "bit", "bif", "bsl", "bfi", "bfxil", "bfm", "brk", "bcax", "bswap", "bsf", "bsr", "bt", "btc", "bts", "btr", "cset", "csetm", "sete", "ccmp", "ccmn"} {
		if selectLike(m) {
			t.Errorf("%s is not a conditional branch and is reported", m)
		}
	}
}

// TestSelectsInOverflowRule holds selectsIn's one exemption to what it
// is (#1862): a conditional jump to a block that is the call of
// dx_stack_overflow alone is the stack check's, public, and not
// reported; a jump to a block that does real work before that call, or
// that code falls into, is reported as any other, on amd64 and arm64.
func TestSelectsInOverflowRule(t *testing.T) {
	for _, c := range []struct {
		name, asm string
		want      int
	}{
		{"amd64, the call alone", "f:\n\tcmpq\t%rbp, %rcx\n\tja\t.LBB0_2\n\taddq\t$1, %rax\n\tretq\n.LBB0_2:\n\t.cfi_offset %rbp, -16\n\tcallq\tdx_stack_overflow@PLT\n", 0},
		{"amd64, real code before the call", "f:\n\tcmpq\t%rsi, %rdi\n\tja\t.LBB0_2\n\taddq\t$1, %rax\n\tretq\n.LBB0_2:\n\taddq\t%rdx, %rax\n\tcallq\tdx_stack_overflow@PLT\n", 1},
		{"amd64, a loop that falls into the call", "f:\n.LBB0_1:\n\taddq\t$1, %rax\n\tcmpq\t%rsi, %rax\n\tjb\t.LBB0_1\n\tcallq\tdx_stack_overflow@PLT\n", 1},
		{"arm64, the call alone", "f:\n\tcmp\tx9, x8\n\tb.hi\t.LBB0_2\n\tadd\tx0, x0, #1\n\tret\n.LBB0_2:\n\tbl\tdx_stack_overflow\n", 0},
		{"arm64, real code before the call", "f:\n\tcmp\tx1, x0\n\tb.hi\t.LBB0_2\n\tret\n.LBB0_2:\n\tadd\tx0, x0, x2\n\tbl\tdx_stack_overflow\n", 1},
		// gcc on arm64 writes its conditions without the dot (#1931):
		// the stack check of lanes_control_sb as the native gcc made it,
		// then the same jump to a block that does more, and a branch on
		// a value, which must be reported.
		{"arm64 gcc, the call alone", "f:\n\tcmp\tx29, x5\n\tbcc\t.L92\n\tuxtw\tx2, w2\n\tret\n.L92:\n\tbl\tdx_stack_overflow\n", 0},
		{"arm64 gcc, real code before the call", "f:\n\tcmp\tx29, x5\n\tbcc\t.L92\n\tret\n.L92:\n\tadd\tx0, x0, x2\n\tbl\tdx_stack_overflow\n", 1},
		{"arm64 gcc, a branch on a value", "f:\n\tcmp\tw1, w2\n\tbne\t.L3\n\tmov\tw0, w3\n\tret\n.L3:\n\tmov\tw0, w4\n\tret\n", 1},
	} {
		found, seen := selectsIn(c.asm, []string{"f"})
		if !seen["f"] {
			t.Fatalf("%s: f not seen", c.name)
		}
		if len(found["f"]) != c.want {
			t.Errorf("%s: %d jumps reported (%v), want %d", c.name, len(found["f"]), found["f"], c.want)
		}
	}
}
