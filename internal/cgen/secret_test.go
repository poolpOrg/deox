package cgen

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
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
		{"uint", false, "u128"}, {"size", false, "u128"},
		{"i8", true, "i128"}, {"i16", true, "i128"}, {"i32", true, "i128"}, {"i64", true, "i128"}, {"i128", true, "i128"},
		{"int", true, "i128"}, {"offset", true, "i128"},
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
		fmt.Fprintf(&b, "fn mask_%s(c: bool) -> %s { return %s.wrapping_sub(0, %s(c)) }\n", t.name, t.name, t.name, t.name)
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
		fmt.Fprintf(&b, "    if declassify(Secret[%s](sa)) != %s(a) { bad += 1 }\n", t.wide, t.wide)
		if t.name != t.wide {
			// A widening written as the public conversion stays secret.
			fmt.Fprintf(&b, "    if declassify(%s(sa)) != %s(a) { bad += 1 }\n", t.wide, t.wide)
			n++
		}
		fmt.Fprintf(&b, "    if declassify(u8.truncate(sa)) != u8.truncate(a) { bad += 1 }\n")
		fmt.Fprintf(&b, "    let mut m = sa\n    m ^= b\n    m >>= 2\n")
		fmt.Fprintf(&b, "    if declassify(m) != (a ^ b) >> 2 { bad += 1 }\n")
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
