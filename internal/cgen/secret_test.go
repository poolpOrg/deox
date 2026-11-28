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

// secretOpsSource is a program that runs every comparison, wrapping
// form, bitwise operator, shift and conversion on secrets of each
// integer type, and subtle's pick, equal_secrets and lookup, over the pairs of a set of edge values, and compares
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
		{"uint", false, "u128"}, {"size", false, "u128"},
		{"i8", true, "i128"}, {"i16", true, "i128"}, {"i32", true, "i128"}, {"i64", true, "i128"}, {"i128", true, "i128"},
		{"int", true, "i128"}, {"offset", true, "i128"},
	}
	// The comparisons on secrets beside each other, and beside a public
	// value on either side.
	cmps := []string{"==", "!=", "<", "<=", ">", ">="}
	checks := map[string]int{}
	var b strings.Builder
	b.WriteString("import \"crypto/subtle\"\n")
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
		// subtle's forms: a pick by a mask from a comparison, the mask of
		// two arrays' equality, and a lookup by a secret index.
		fmt.Fprintf(&b, "    if declassify(subtle.pick(sa < sb, sa, sb)) != (if a < b { a } else { b }) { bad += 1 }\n")
		fmt.Fprintf(&b, "    if declassify(subtle.pick(sa != sb, a, 0)) != (if a != b { a } else { 0 }) { bad += 1 }\n")
		fmt.Fprintf(&b, "    let xs: [2]Secret[%s] = [sa, sb]\n    let ys: [2]Secret[%s] = [a, b]\n    let zs: [2]Secret[%s] = [b, a]\n", t.name, t.name, t.name)
		fmt.Fprintf(&b, "    if declassify(subtle.equal_secrets(xs, ys)) != mask_%s(true) { bad += 1 }\n", t.name)
		fmt.Fprintf(&b, "    if declassify(subtle.equal_secrets(xs, zs)) != mask_%s(a == b) { bad += 1 }\n", t.name)
		fmt.Fprintf(&b, "    let one: Secret[size] = 1\n")
		fmt.Fprintf(&b, "    if declassify(subtle.lookup(xs, one)) != b || declassify(subtle.lookup(xs, 0)) != a { bad += 1 }\n")
		fmt.Fprintf(&b, "    if declassify(subtle.lookup(xs, 2)) != 0 { bad += 1 }\n")
		n += 6
		fmt.Fprintf(&b, "    return bad\n}\n")
		fmt.Fprintf(&b, "fn run_%s() {\n    let vs: [%d]%s = [%s]\n    let mut bad = 0\n    let mut n = 0\n", t.name, len(vals), t.name, strings.Join(vals, ", "))
		fmt.Fprintf(&b, "    for a in vs {\n        for b in vs {\n            bad += check_%s(a, b)\n            n += %d\n        }\n    }\n", t.name, n)
		fmt.Fprintf(&b, "    print(f\"%s {n} {bad}\")\n}\n", t.name)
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
// entry, a swap, and subtle.pick by a mask made by arithmetic. None
// has a loop, so that every conditional branch
// in the code made of them is one the compiler made of a mask. For the
// C backend each is @export("ct_NAME"), which it would otherwise inline
// and fold the arguments of; the LLVM backend keeps an exported
// function in C, so there they are plain, and the test makes them
// external in the IR.
func secretSelectSource(export bool) (string, []string) {
	var b strings.Builder
	var names []string
	fn := func(name, params, result, body string) {
		attr := ""
		if export {
			attr = fmt.Sprintf("@export(\"ct_%s\") ", name)
		}
		fmt.Fprintf(&b, "%sfn %s(%s) -> %s {\n%s}\n", attr, name, params, result, body)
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
	// subtle.pick by a mask made by arithmetic, the last step of
	// Poly1305: g's top bit taken as a mask, which a compiler can tell
	// is all ones or zero but for the barrier pick puts on it.
	fn("pick_arith", "g: Secret[u64], x: Secret[u64], y: Secret[u64]", "Secret[u64]",
		"    let keep = u64.wrapping_sub(g >> 63, 1)\n    return subtle.pick(keep, mix(x), y)\n")
	b.WriteString("fn main() { }\n")
	return "import \"crypto/subtle\"\n" + b.String(), names
}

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
	}
	switch m {
	case "cbz", "cbnz", "tbz", "tbnz", "csel", "csinc", "csinv", "csneg", "fcsel":
		return true
	}
	return false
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
	cur := ""
	for _, line := range strings.Split(asm, "\n") {
		if f := strings.Fields(line); len(f) > 0 && strings.HasSuffix(f[0], ":") && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, " ") {
			// A label, which clang follows with a comment.
			label := strings.TrimSuffix(f[0], ":")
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
// branches of it, which shows the test can fail. The C is that of a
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
		cSrc, cNames := secretSelectSource(true)
		c, err := Generate(check(cSrc))
		if err != nil {
			t.Fatal(err)
		}
		var cFuncs []string
		for _, n := range cNames {
			cFuncs = append(cFuncs, "ct_"+n)
		}
		llSrc, llNames := secretSelectSource(false)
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
		cflags := append([]string{"-std=gnu11", "-O2", "-S", "-o", "-"}, target.FreestandingFlags(tg)...)
		if gccErr == nil && gccArch == arch {
			builds = append(builds, build{"gcc", gcc, cflags, "select.c", c, cFuncs})
		}
		if clangErr == nil {
			builds = append(builds,
				build{"clang", clang, append([]string{"--target=" + triples[arch]}, cflags...), "select.c", c, cFuncs},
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
				for fn, ins := range found {
					t.Errorf("%s selects on a secret mask: %s", fn, strings.Join(ins, " "))
				}
				control := ""
				if b.name == "llvm" {
					control = compile(llBare)
				} else {
					control = compile(b.text, "-DDX_CT_NO_BARRIER")
				}
				if bare, _ := selectsIn(control, b.funcs); len(bare) == 0 {
					t.Errorf("without the barriers too the code has no select or branch: the control does not show that this test can fail")
				}
			})
		}
	}
}
