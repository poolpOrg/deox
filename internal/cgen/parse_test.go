package cgen

import (
	"bufio"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/types"
)

// parseHarness reads a float as strings.parse_f16, parse_bf16 and
// parse_f32 do (deox_parse.c), one line of standard input at a time,
// "op text", and writes the bits, or "none" for text that is no float.
const parseHarness = `#include <stdio.h>
#include <string.h>
#include "deox_core.h"
void dx_panic_cstr(const char *msg) { (void)msg; __builtin_trap(); }
#include "deox_parse.c"

int main(void) {
	static char line[4096];
	while (fgets(line, sizeof line, stdin)) {
		size_t n = strlen(line);
		if (n > 0 && line[n - 1] == '\n') line[--n] = 0;
		int op = line[0] - '0';
		const char *text = line + 2;
		size_t len = n - 2;
		static union { dx_strbuf s; char space[sizeof(dx_strbuf) + 4096]; } u;
		dx_strbuf *b = &u.s;
		b->len = len;
		memcpy(b->data, text, len);
		dx_string s = { b, 0, len };
		dx_f64 v;
		if (!dx_rt_parse_odd(s, &v)) {
			puts("none");
		} else if (op == 0) {
			printf("%x\n", dx_f16_from_f64(v).bits);
		} else if (op == 1) {
			printf("%x\n", dx_bf16_from_f64(v).bits);
		} else {
			dx_f32 f = (dx_f32)v;
			uint32_t u;
			memcpy(&u, &f, 4);
			printf("%x\n", u);
		}
	}
	return 0;
}
`

// parseCase is a text for one of the formats: 0 f16, 1 bf16, 2 f32.
type parseCase struct {
	op   int
	text string
}

// parseRef is the bits a text rounds to, once, from its exact value.
func parseRef(c parseCase) string {
	r, ok := new(big.Rat).SetString(c.text)
	if !ok {
		return "none"
	}
	if c.op == 2 {
		f, _ := r.Float32()
		if f == 0 && strings.HasPrefix(c.text, "-") {
			f = float32(math.Copysign(0, -1))
		}
		return strconv.FormatUint(uint64(math.Float32bits(f)), 16)
	}
	k := types.F16
	if c.op == 1 {
		k = types.BF16
	}
	x := types.RoundHalf(k, r)
	if x == 0 && strings.HasPrefix(c.text, "-") { // a rational has no -0
		x = math.Copysign(0, -1)
	}
	return strconv.FormatUint(uint64(types.HalfBits(k, x)), 16)
}

// decimal is r written exactly: a binary fraction has a finite decimal
// expansion, of at most as many digits after the point as its
// denominator has twos.
func decimal(r *big.Rat) string {
	return r.FloatString(r.Denom().BitLen())
}

// halfwayCases are the halfway points between neighbours of each
// format, written exactly and with a digit just above and just below:
// every pair of f16 and bf16 values, and of f32 a random sample with
// its subnormals and the ends of its range. Rounding the decimal to an
// f64 first would put many of them exactly on the halfway point.
func halfwayCases(rng *rand.Rand) []parseCase {
	var cs []parseCase
	add := func(op int, lo, hi *big.Rat, neg bool) {
		mid := new(big.Rat).Add(lo, hi)
		mid.Quo(mid, big.NewRat(2, 1))
		text := decimal(mid)
		sign := ""
		if neg {
			sign = "-"
		}
		cs = append(cs, parseCase{op, sign + text}, parseCase{op, sign + text + "000001"}, parseCase{op, sign + strings.TrimRight(decimal(new(big.Rat).Sub(mid, new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Lsh(mid.Denom(), 40)))), "0")})
	}
	for op, k := range []types.BasicKind{types.F16, types.BF16} {
		for u := 0; u < 0x7c00 || (k == types.BF16 && u < 0x7f80); u++ {
			x, next := types.HalfFromBits(k, uint16(u)), types.HalfFromBits(k, uint16(u+1))
			if math.IsInf(next, 0) {
				// Past the largest: the halfway point to the next power.
				next = x + (x - types.HalfFromBits(k, uint16(u-1)))
			}
			if k == types.BF16 && u%3 != 0 {
				continue // a third of bf16's, all of f16's
			}
			add(op, new(big.Rat).SetFloat64(x), new(big.Rat).SetFloat64(next), u%5 == 0)
		}
	}
	f32s := []uint32{0, 1, 2, 0x7fffff, 0x800000, 0x7f7ffffe, 0x7f7fffff, 0x3f800000}
	for i := 0; i < 20000; i++ {
		f32s = append(f32s, rng.Uint32()&0x7f7fffff)
	}
	for i, u := range f32s {
		x := float64(math.Float32frombits(u))
		next := float64(math.Float32frombits(u + 1))
		if math.IsInf(next, 0) {
			next = x + (x - float64(math.Float32frombits(u-1)))
		}
		add(2, new(big.Rat).SetFloat64(x), new(big.Rat).SetFloat64(next), i%5 == 0)
	}
	// What is no float, and what is one in another spelling.
	for op := 0; op < 3; op++ {
		for _, s := range []string{"x", "", " 1", "1 ", "0x1.8p0", "1e5", "-0", "65519.99", "65520", "3.4e38", "1e-50", "1e400"} {
			cs = append(cs, parseCase{op, s})
		}
	}
	return cs
}

// TestParseNarrow holds strings.parse_f16, parse_bf16 and parse_f32
// (docs/f16.md, step 5), which read the text exactly and round to odd
// at 53 bits, to the exact value rounded once, written with math/big,
// over the halfway points of each format.
func TestParseNarrow(t *testing.T) {
	needCC(t)
	cases := halfwayCases(rand.New(rand.NewSource(79)))
	if testing.Short() {
		var some []parseCase
		for i := 0; i < len(cases); i += 8 {
			some = append(some, cases[i])
		}
		cases = some
	}
	dir := t.TempDir()
	src, bin := filepath.Join(dir, "p.c"), filepath.Join(dir, "p")
	if err := os.WriteFile(src, []byte(parseHarness), 0o644); err != nil {
		t.Fatal(err)
	}
	include, _ := filepath.Abs("runtime")
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), "-std=gnu11", "-O1", "-I", include, "-o", bin, src).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var in strings.Builder
	for _, c := range cases {
		fmt.Fprintf(&in, "%d %s\n", c.op, c.text)
	}
	cmd := exec.Command(bin)
	cmd.Stdin = strings.NewReader(in.String())
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	bad := 0
	for i := 0; sc.Scan(); i++ {
		if i >= len(cases) {
			t.Fatalf("more answers than cases")
		}
		want := parseRef(cases[i])
		if strings.HasPrefix(cases[i].text, "0x") && want == "none" {
			want = sc.Text() // big.Rat does not read a hex float; the syntax is parse_float's
		}
		if got := sc.Text(); got != want {
			if bad++; bad <= 10 {
				t.Errorf("format %d of %q: got %s, want %s", cases[i].op, cases[i].text, got, want)
			}
		}
	}
	if bad > 10 {
		t.Errorf("%d texts in all are not rounded once", bad)
	}
}
