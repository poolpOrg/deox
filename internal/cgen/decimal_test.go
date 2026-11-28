package cgen

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"math"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// runNumbers compiles testdata/numbers.dx once for a test and returns
// a function that runs it over requests and returns its answers.
func runNumbers(t *testing.T) func(t *testing.T, reqs []string) []string {
	t.Helper()
	src, err := os.ReadFile("testdata/numbers.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "numbers.dx", src)
	dir := t.TempDir()
	return func(t *testing.T, reqs []string) []string {
		t.Helper()
		file := filepath.Join(dir, "requests")
		if err := os.WriteFile(file, []byte(strings.Join(reqs, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(bin, file).Output()
		if err != nil {
			t.Fatalf("numbers: %v", err)
		}
		got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		if len(got) != len(reqs) {
			t.Fatalf("%d answers to %d requests", len(got), len(reqs))
		}
		return got
	}
}

var decModes = []string{"half_even", "half_up", "down", "up", "ceiling", "floor"}

// randomDecimal writes a number the way people and programs do: plain,
// with an exponent, with the shapes that carry and tie.
func randomDecimal(rng *rand.Rand) string {
	digits := 1 + rng.Intn(38)
	if rng.Intn(3) == 0 {
		digits = 1 + rng.Intn(9)
	}
	var b strings.Builder
	if rng.Intn(2) == 0 {
		b.WriteByte('-')
	}
	point := rng.Intn(digits + 1)
	for i := 0; i < digits; i++ {
		if i == point && rng.Intn(4) != 0 {
			b.WriteByte('.')
		}
		switch rng.Intn(8) {
		case 0:
			b.WriteByte('9')
		case 1:
			b.WriteByte('0')
		case 2:
			b.WriteByte('5')
		default:
			b.WriteByte(byte('0' + rng.Intn(10)))
		}
	}
	if rng.Intn(5) == 0 {
		fmt.Fprintf(&b, "%c%+d", "eE"[rng.Intn(2)], rng.Intn(60)-40)
	}
	return b.String()
}

// TestDecimalInterop compares std/math/decimal with Python's decimal
// module, through the model of the library's rules in
// scripts/decimal_vectors.py, on operations drawn at random: every
// rounding mode and scale, operands of up to 38 digits written plainly
// and with exponents, text that is not a number, and floats both ways.
func TestDecimalInterop(t *testing.T) {
	slow(t, "compares decimals with python")
	t.Parallel()
	needCC(t)
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed: std/math/decimal is compared here with the decTest files alone")
	}
	run := runNumbers(t)
	rng := rand.New(rand.NewSource(38))
	ops := []string{"add", "sub", "mul", "mulr", "div", "divrem", "cmp", "round", "quant", "norm", "sci", "f64", "int", "addr", "subr"}
	var reqs []string
	add := func(op string, scale int, a, b string) {
		reqs = append(reqs, fmt.Sprintf("%s %s %d %s %s", op, decModes[rng.Intn(len(decModes))], scale, a, b))
	}
	for i := 0; i < 20000; i++ {
		scale := rng.Intn(40)
		if rng.Intn(2) == 0 {
			scale = rng.Intn(5)
		}
		add(ops[rng.Intn(len(ops))], scale, randomDecimal(rng), randomDecimal(rng))
	}
	// Text that may or may not be a number.
	alphabet := "0123456789..eE+-_,xnaif"
	for i := 0; i < 5000; i++ {
		var b strings.Builder
		for j := rng.Intn(50); j > 0; j-- {
			if rng.Intn(8) == 0 {
				b.WriteByte(alphabet[rng.Intn(len(alphabet))])
			} else {
				b.WriteByte(byte('0' + rng.Intn(10)))
			}
		}
		add("parse", 0, b.String(), "0")
	}
	// Floats: round numbers, random bits, the ends of the range.
	floats := []float64{0, 0.1, 0.2, 0.3, 2.675, 1e22, 1e23, 5e-324, 1.7976931348623157e308, 1e37, 9.999999999999999e37, 1e38, 1e-38, 1.5e-38, 123456.789}
	for i := 0; i < 3000; i++ {
		x := math.Float64frombits(rng.Uint64())
		if rng.Intn(2) == 0 {
			x = float64(rng.Int63n(1e9)) / math.Pow(10, float64(rng.Intn(12)))
		}
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			floats = append(floats, x)
		}
	}
	for _, x := range floats {
		add("fromf", 0, strconv.FormatFloat(x, 'g', -1, 64), "0")
	}

	dir := t.TempDir()
	file := filepath.Join(dir, "requests")
	if err := os.WriteFile(file, []byte(strings.Join(reqs, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(py, "-I", "../../scripts/decimal_vectors.py", "answer", file)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python3: %v\n%s", err, stderr.String())
	}
	want := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(want) != len(reqs) {
		t.Fatalf("Python gave %d answers to %d requests", len(want), len(reqs))
	}
	mine := make([]string, len(reqs))
	for i, r := range reqs {
		mine[i] = "dec " + r
	}
	got := run(t, mine)
	bad, errors := 0, 0
	for i := range reqs {
		if strings.HasPrefix(want[i], "error:") {
			errors++
		}
		if got[i] != want[i] {
			if bad++; bad <= 10 {
				t.Errorf("%s\n got %s\nwant %s", reqs[i], got[i], want[i])
			}
		}
	}
	if bad > 10 {
		t.Errorf("and %d more", bad-10)
	}
	// Most requests must have a result, or the comparison says little.
	if errors > len(reqs)/2 {
		t.Errorf("%d of %d requests are errors", errors, len(reqs))
	}
}

// A decNumber is an operand or a result of a decTest line.
type decNumber struct {
	neg   bool
	coeff *big.Int
	exp   int
}

var decLimit = new(big.Int).Exp(big.NewInt(10), big.NewInt(38), nil)

// parseDecNumber reads a finite number of a decTest file; ok is false
// for a NaN, an infinity, and the notations for bits and for "any".
func parseDecNumber(s string) (n decNumber, ok bool) {
	s = strings.Trim(s, `'"`)
	if s == "" || strings.ContainsAny(s, "#?") {
		return n, false
	}
	if s[0] == '-' || s[0] == '+' {
		n.neg = s[0] == '-'
		s = s[1:]
	}
	mant, exp, hasExp := strings.Cut(strings.ToLower(s), "e")
	if hasExp {
		e, err := strconv.Atoi(exp)
		if err != nil {
			return n, false
		}
		n.exp = e
	}
	whole, frac, _ := strings.Cut(mant, ".")
	digits := whole + frac
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return n, false
	}
	n.exp -= len(frac)
	n.coeff, _ = new(big.Int).SetString(digits, 10)
	return n, true
}

// text writes n as the library prints it, when the library can hold
// it: a scale from 0 to 38, at most 38 digits, no negative zero.
func (n decNumber) text() (string, bool) {
	coeff, scale := new(big.Int).Set(n.coeff), -n.exp
	if scale < 0 {
		if scale < -40 {
			return "", false
		}
		coeff.Mul(coeff, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(-scale)), nil))
		scale = 0
	}
	if scale > 38 || coeff.Cmp(decLimit) >= 0 {
		return "", false
	}
	digits := coeff.String()
	if scale > 0 {
		for len(digits) <= scale {
			digits = "0" + digits
		}
		digits = digits[:len(digits)-scale] + "." + digits[len(digits)-scale:]
	}
	if n.neg && coeff.Sign() != 0 {
		digits = "-" + digits
	}
	return digits, true
}

// trimFraction drops the zeros at the end of a fraction, and a zero's
// sign with them.
func trimFraction(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// decTestFields splits a line of a decTest file into its tokens; a
// quoted token keeps its spaces, and `--` outside quotes starts a
// comment.
func decTestFields(line string) []string {
	var out []string
	for i := 0; i < len(line); {
		c := line[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case strings.HasPrefix(line[i:], "--"):
			return out
		case c == '\'' || c == '"':
			end := strings.IndexByte(line[i+1:], c)
			if end < 0 {
				return out
			}
			out = append(out, line[i+1:i+1+end])
			i += end + 2
		default:
			j := i
			for j < len(line) && line[j] != ' ' && line[j] != '\t' {
				j++
			}
			out = append(out, line[i:j])
			i = j
		}
	}
	return out
}

// TestDecimalDecTest runs the General Decimal Arithmetic test suite
// (the .decTest files of Mike Cowlishaw's decNumber, taken from
// CPython's Lib/test/decimaltestdata) over std/math/decimal, for the cases
// that apply to a decimal of 38 digits and a scale: finite operands
// the library can hold, a rounding mode it has, and a result whose
// digits end at or after the point. A case rounded to the context's
// precision is asked at the scale of the expected result, which is the
// same rounding.
func TestDecimalDecTest(t *testing.T) {
	slow(t, "runs the decimal test vectors")
	t.Parallel()
	needCC(t)
	run := runNumbers(t)
	files := []string{"add", "subtract", "multiply", "divide", "divideint", "remainder", "compare",
		"quantize", "rescale", "tointegral", "tointegralx", "rounding"}
	type testCase struct {
		id, req, want string
		field         int // which of the fields of the answer; -1 for all of it
		mayOverflow   bool
		// An operand or the result was written with a positive
		// exponent, which the library holds as zeros: the values are
		// compared, not the scales.
		valueOnly bool
	}
	var cases []testCase
	skipped := map[string]int{}
	total := 0
	for _, name := range files {
		f, err := os.Open(filepath.Join("testdata", "dectest", name+".decTest.gz"))
		if err != nil {
			t.Fatal(err)
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(io.LimitReader(zr, 16<<20))
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		mode := "half_up"
		sc := bufio.NewScanner(bytes.NewReader(data))
		for sc.Scan() {
			f := decTestFields(sc.Text())
			if len(f) == 2 && strings.EqualFold(f[0], "rounding:") {
				mode = strings.ToLower(f[1])
				continue
			}
			arrow := -1
			for i, tok := range f {
				if tok == "->" {
					arrow = i
				}
			}
			if arrow < 3 || arrow+1 >= len(f) {
				continue
			}
			total++
			id, op, operands, result := f[0], strings.ToLower(f[1]), f[2:arrow], f[arrow+1]
			conds := map[string]bool{}
			for _, c := range f[arrow+2:] {
				conds[strings.ToLower(c)] = true
			}
			skip := func(why string) { skipped[why]++ }
			modeOK := false
			for _, m := range decModes {
				modeOK = modeOK || m == mode
			}
			if !modeOK {
				skip("a rounding mode the library does not have (" + mode + ")")
				continue
			}
			var texts []string
			var nums []decNumber
			ok := true
			for _, o := range operands {
				n, good := parseDecNumber(o)
				if !good {
					ok = false
					break
				}
				s, fits := n.text()
				if !fits {
					ok = false
					break
				}
				nums = append(nums, n)
				texts = append(texts, s)
			}
			if !ok {
				skip("an operand that is not finite or does not fit 38 digits and a scale")
				continue
			}
			divZero := conds["division_by_zero"] || conds["division_undefined"]
			if conds["division_impossible"] || conds["subnormal"] || conds["underflow"] || conds["overflow"] ||
				conds["clamped"] || (conds["invalid_operation"] && !divZero) {
				skip("a condition of the context: exponent limits, precision exceeded")
				continue
			}
			want, wantOK := "", false
			var res decNumber
			if !divZero {
				var good bool
				res, good = parseDecNumber(result)
				if good {
					want, wantOK = res.text()
				}
				if !good || !wantOK {
					skip("a result that is not finite or does not fit 38 digits and a scale")
					continue
				}
			}
			scale := 0
			if res.exp < 0 {
				scale = -res.exp
			}
			rounded := conds["rounded"] || conds["inexact"]
			if rounded && res.exp > 0 {
				skip("a result rounded left of the point")
				continue
			}
			c := testCase{id: id, want: want, field: -1, valueOnly: res.exp > 0}
			for _, n := range nums {
				c.valueOnly = c.valueOnly || n.exp > 0
			}
			two := len(texts) == 2
			switch {
			case (op == "add" || op == "subtract" || op == "multiply") && two:
				short := map[string]string{"add": "add", "subtract": "sub", "multiply": "mul"}[op]
				if rounded {
					short += "r"
					c.mayOverflow = true
				}
				c.req = fmt.Sprintf("dec %s %s %d %s %s", short, mode, scale, texts[0], texts[1])
			case op == "divide" && two:
				if divZero {
					c.want = "error: div0"
				}
				c.req = fmt.Sprintf("dec div %s %d %s %s", mode, scale, texts[0], texts[1])
			case (op == "divideint" || op == "remainder") && two:
				if rounded {
					skip("a result rounded left of the point")
					continue
				}
				c.req = fmt.Sprintf("dec divrem %s 0 %s %s", mode, texts[0], texts[1])
				if divZero {
					c.want = "error: div0"
				} else if op == "divideint" {
					c.field = 0
				} else {
					c.field = 1
				}
			case op == "compare" && two:
				c.req = fmt.Sprintf("dec cmp %s 0 %s %s", mode, texts[0], texts[1])
			case op == "quantize" && two:
				if nums[1].exp > 0 || nums[1].exp != res.exp {
					skip("a quantum left of the point")
					continue
				}
				c.req = fmt.Sprintf("dec quant %s %d %s 0", mode, -nums[1].exp, texts[0])
			case op == "rescale" && two:
				n, err := strconv.Atoi(strings.Trim(operands[1], `'"`))
				if err != nil || n > 0 || n < -38 || n != res.exp {
					skip("a quantum left of the point")
					continue
				}
				c.req = fmt.Sprintf("dec quant %s %d %s 0", mode, -n, texts[0])
			case (op == "tointegral" || op == "tointegralx") && len(texts) == 1:
				if nums[0].exp >= 0 {
					skip("an operand with nothing after the point to round")
					continue
				}
				c.req = fmt.Sprintf("dec quant %s 0 %s 0", mode, texts[0])
			default:
				skip("an operation the library does not have (" + op + ")")
				continue
			}
			cases = append(cases, c)
		}
		if err := sc.Err(); err != nil {
			t.Fatal(err)
		}
	}

	reqs := make([]string, len(cases))
	for i, c := range cases {
		reqs[i] = c.req
	}
	got := run(t, reqs)
	ran, bad := 0, 0
	for i, c := range cases {
		g := got[i]
		if c.mayOverflow && g == "error: overflow" {
			skipped["an exact sum or product of more than 38 digits, which the library does not round"]++
			continue
		}
		if c.field >= 0 && !strings.HasPrefix(g, "error:") {
			parts := strings.Fields(g)
			if len(parts) != 2 {
				t.Fatalf("%s: %s answered %q", c.id, c.req, g)
			}
			g = parts[c.field]
		}
		ran++
		if c.valueOnly {
			g, c.want = trimFraction(g), trimFraction(c.want)
		}
		if g != c.want {
			if bad++; bad <= 15 {
				t.Errorf("%s: %s\n got %s\nwant %s", c.id, c.req, g, c.want)
			}
		}
	}
	if bad > 15 {
		t.Errorf("and %d more", bad-15)
	}
	t.Logf("decTest: %d cases in %d files, %d applied and compared, %d agree", total, len(files), ran, ran-bad)
	for why, n := range skipped {
		t.Logf("  %5d skipped: %s", n, why)
	}
	if ran < 4000 {
		t.Errorf("only %d cases of the suite were compared", ran)
	}
}
