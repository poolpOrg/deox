package cgen

import (
	"fmt"
	"math/big"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestWideConstConversions: an integer constant past 64 bits, converted
// to a 128-bit type, keeps its value on both backends (#2523). The LLVM
// backend spelled a conversion's constant operand in its literal's
// type, int, where the negation or the parentheses around it had the
// target's: -9223372036854775809 as i128 kept its low word,
// (9223372036854775808) as u64 failed its range check, and a divisor of
// -2^127 became 0. Each row is a function of its own, so that its value
// is computed where the program runs it, and each is held to the value
// math/big gives: for i128 and u128, constants of both signs past 64
// bits, as `C as T` and `(C) as T`, as a divisor and a modulus of the
// type's largest value, shifted right by one, and compared with 0;
// (C) as u64 for C from 2^63 to 2^64-1; saturate and truncate of such
// constants to i128, u128 and u64; and C as f64, held to the nearest
// f64.
//
// The C backend spells `(C) as T` and `(C) as f64` from the literal's
// low 64 bits, sign-extended, and a saturate past int's range as a
// cast (#2520): the rows where that is not the value are held as its
// known failure, and one that passes says the exception is to go.
func TestWideConstConversions(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skipf("no %s", "clang")
	}
	src, rows := wideConstProgram()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "wide.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v\n%s", errs[0], src)
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			out, code := runFor(t, build(t, backend, info), nil)
			if code != 0 {
				t.Fatalf("exit %d\n%s", code, out)
			}
			got := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if len(got) != len(rows) {
				t.Fatalf("%d lines, want %d:\n%s", len(got), len(rows), out)
			}
			known := 0
			for i, r := range rows {
				line := r.name + " " + r.want
				if backend == "c" && r.c2520 {
					// #2520's shape on the C backend.
					if got[i] == line {
						t.Errorf("%s (%s) prints the right value on the C backend now: delete this row's #2520 exception", r.name, r.expr)
					}
					known++
					continue
				}
				if got[i] != line {
					t.Errorf("%s: %s printed %q, want %q", r.name, r.expr, got[i], line)
				}
			}
			t.Logf("%s: %d rows, %d held as #2520's", backend, len(rows), known)
		})
	}
}

type wideRow struct {
	name, expr, want string
	// c2520: the C backend's known failure, #2520.
	c2520 bool
	// global: a package-level initialiser, printed by name.
	global bool
}

// wideConstProgram writes the rows' functions and a main that prints
// each as "NAME VALUE", and the rows.
func wideConstProgram() (string, []wideRow) {
	p2 := func(n uint) *big.Int { return new(big.Int).Lsh(big.NewInt(1), n) }
	add := func(a *big.Int, d int64) *big.Int { return new(big.Int).Add(a, big.NewInt(d)) }
	neg := func(a *big.Int) *big.Int { return new(big.Int).Neg(a) }
	// lowWord is what #2520's C spelling gives for n in ty: its low 64
	// bits, sign-extended, then read as ty.
	lowWord := func(n *big.Int, ty string) *big.Int {
		lo := new(big.Int).And(n, add(p2(64), -1))
		if lo.Bit(63) == 1 {
			lo.Sub(lo, p2(64))
		}
		if ty == "u128" && lo.Sign() < 0 {
			lo.Add(lo, p2(128))
		}
		return lo
	}
	consts := map[string][]*big.Int{
		"i128": {p2(63), add(p2(63), 1), add(p2(64), -1), p2(64), add(p2(64), 1), p2(100), add(p2(127), -1),
			neg(add(p2(63), 1)), neg(p2(64)), neg(add(p2(64), 1)), neg(p2(100)), neg(add(p2(127), -1)), neg(p2(127))},
		"u128": {p2(63), add(p2(64), -1), p2(64), add(p2(64), 1), p2(100), p2(127), add(p2(128), -1)},
	}
	max := map[string]*big.Int{"i128": add(p2(127), -1), "u128": add(p2(128), -1)}
	var b strings.Builder
	var rows []wideRow
	b.WriteString("fn idi(x: i128) -> i128 => x\nfn idu(x: u128) -> u128 => x\nfn idf(x: f64) -> f64 => x\n")
	fn := func(ret, expr, want string, c2520 bool) {
		name := fmt.Sprintf("r%d", len(rows))
		fmt.Fprintf(&b, "fn %s() -> %s => %s\n", name, ret, expr)
		rows = append(rows, wideRow{name: name, expr: expr, want: want, c2520: c2520})
	}
	for _, ty := range []string{"i128", "u128"} {
		id := map[string]string{"i128": "idi", "u128": "idu"}[ty]
		for _, c := range consts[ty] {
			lit := c.String()
			fn(ty, lit+" as "+ty, lit, false)
			fn(ty, "("+lit+") as "+ty, lit, lowWord(c, ty).Cmp(c) != 0)
			m := max[ty]
			fn(ty, fmt.Sprintf("%s(%s) / (%s as %s)", id, m, lit, ty), new(big.Int).Quo(m, c).String(), false)
			fn(ty, fmt.Sprintf("%s(%s) %% (%s as %s)", id, m, lit, ty), new(big.Int).Rem(m, c).String(), false)
			fn(ty, fmt.Sprintf("(%s as %s) >> 1", lit, ty), new(big.Int).Rsh(c, 1).String(), false)
			fn("bool", fmt.Sprintf("%s(0) < (%s as %s)", id, lit, ty), fmt.Sprint(c.Sign() > 0), false)
		}
	}
	for _, c := range []*big.Int{p2(63), add(p2(63), 1), add(p2(64), -1)} {
		fn("u64", "("+c.String()+") as u64", c.String(), false)
	}
	// saturate and truncate of a constant past 64 bits, computed by the
	// LLVM backend from its value (constConvert). The C backend spells
	// a saturate past int's range as a cast, a truncation (#2520).
	i64min, i64max := neg(p2(63)), add(p2(63), -1)
	outInt := func(n *big.Int) bool { return n.Cmp(i64min) < 0 || n.Cmp(i64max) > 0 }
	limits := map[string][2]*big.Int{
		"i128": {neg(p2(127)), add(p2(127), -1)}, "u128": {big.NewInt(0), add(p2(128), -1)},
		"i64": {i64min, i64max}, "u64": {big.NewInt(0), add(p2(64), -1)},
	}
	bitsOf := map[string]uint{"i128": 128, "u128": 128, "i64": 64, "u64": 64}
	for _, ty := range []string{"i128", "u128", "u64"} {
		for _, c := range []*big.Int{p2(100), neg(p2(100)), add(p2(128), -1), neg(add(p2(64), 1)), p2(127), neg(add(p2(127), 1))} {
			lim := limits[ty]
			sat := new(big.Int).Set(c)
			if sat.Cmp(lim[0]) < 0 {
				sat.Set(lim[0])
			} else if sat.Cmp(lim[1]) > 0 {
				sat.Set(lim[1])
			}
			m := p2(bitsOf[ty])
			tr := new(big.Int).Mod(c, m)
			if ty[0] == 'i' && tr.Cmp(lim[1]) > 0 {
				tr.Sub(tr, m)
			}
			// C's cast is the truncation: wrong where that is not the
			// saturated value.
			fn(ty, fmt.Sprintf("%s.saturate(%s)", ty, c), sat.String(), outInt(c) && tr.Cmp(sat) != 0)
			fn(ty, fmt.Sprintf("%s.truncate(%s)", ty, c), tr.String(), false)
		}
	}
	// A constant past 64 bits as f64, compared at run time with the
	// nearest f64, so that no printed digits are read. The C backend
	// spells `(C) as f64` from C's low 64 bits, sign-extended (#2520).
	for _, c := range []*big.Int{p2(64), neg(add(p2(63), 1)), p2(100), neg(p2(100))} {
		f, _ := new(big.Float).SetInt(c).Float64()
		lo, _ := new(big.Float).SetInt(lowWord(c, "i128")).Float64()
		lit := strconv.FormatFloat(f, 'e', -1, 64)
		fn("bool", fmt.Sprintf("idf(%s as f64) == %s", c, lit), "true", false)
		fn("bool", fmt.Sprintf("idf((%s) as f64) == %s", c, lit), "true", lo != f)
	}
	b.WriteString("fn main() {\n")
	// The same shapes as package-level initialisers of constants alone,
	// which the backends emit through the same conversion as a
	// function's, held as the function rows are. (An initialiser that
	// calls a function is computed by the driver's eval, Info.Values,
	// which checker.Check here does not run: see the pull request's
	// probe, where its saturate past int's range is a truncation on both
	// backends, #2520.)
	for _, in := range []struct {
		ty, expr, want string
		// c2520: C's spelling wrong, as in the function rows.
		c2520 bool
	}{
		{"i128", "(-9223372036854775809) as i128", "-9223372036854775809", true},
		{"i128", "-9223372036854775809 as i128", "-9223372036854775809", false},
		{"u64", "(9223372036854775808) as u64", "9223372036854775808", false},
		{"u128", "(18446744073709551616) as u128", "18446744073709551616", true},
		{"u128", "u128.saturate(-18446744073709551617)", "0", true},
		{"i128", "i128.truncate(340282366920938463463374607431768211455)", "-1", false},
	} {
		name := fmt.Sprintf("g%d", len(rows))
		fmt.Fprintf(&b, "let %s: %s = %s\n", strings.ToUpper(name), in.ty, in.expr)
		rows = append(rows, wideRow{name: name, expr: "let " + in.expr, want: in.want, c2520: in.c2520, global: true})
	}
	for _, r := range rows {
		if r.global {
			fmt.Fprintf(&b, "    println(f\"%s {%s}\")\n", r.name, strings.ToUpper(r.name))
			continue
		}
		fmt.Fprintf(&b, "    println(f\"%s {%s()}\")\n", r.name, r.name)
	}
	b.WriteString("}\n")
	return b.String(), rows
}
