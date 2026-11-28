package cgen

import (
	"fmt"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pyNumbers answers the requests of testdata/numbers.dx with Python's
// integers. It does not answer `prime`: Python has no test for that,
// and Go's math/big does.
const pyNumbers = `
import sys
sys.set_int_max_str_digits(0)

def iroot(x, n):
    if x < 0:
        return -iroot(-x, n)
    if x < 2:
        return x
    lo, hi = 0, 1 << ((x.bit_length() + n - 1) // n)
    while lo < hi:
        mid = (lo + hi + 1) // 2
        if mid ** n <= x:
            lo = mid
        else:
            hi = mid - 1
    return lo

def gcd(a, b):
    a, b = abs(a), abs(b)
    while b:
        a, b = b, a % b
    return a

def base36(x):
    digits = '0123456789abcdefghijklmnopqrstuvwxyz'
    if x == 0:
        return '0'
    s, n = '', abs(x)
    while n:
        s = digits[n % 36] + s
        n //= 36
    return ('-' if x < 0 else '') + s

def trunc(a, b):
    q = abs(a) // abs(b)
    if (a < 0) != (b < 0):
        q = -q
    return q, a - q * b

def low(x):
    return str(x).lower()

def answer(op, a, b, c):
    small = abs(c) % 300
    if op == 'add': return str(a + b)
    if op == 'sub': return str(a - b)
    if op == 'mul': return str(a * b)
    if op == 'cmp': return '%d %s %s' % ((a > b) - (a < b), low(a == b), low(a < b))
    if op == 'gcd':
        g = gcd(a, b)
        return '%d %d' % (g, abs(a * b) // g if g else 0)
    if op == 'and': return str(a & b)
    if op == 'or': return str(a | b)
    if op == 'xor': return str(a ^ b)
    if op == 'not': return '%d %d %d %d' % (~a, -a, abs(a), a.bit_length())
    if op == 'shl': return str(a << small)
    if op == 'shr': return str(a >> small)
    if op == 'pow': return str(a ** (small % 9))
    if op == 'sqrt': return 'none' if a < 0 else str(iroot(a, 2))
    if op == 'root':
        n = small % 7
        if n == 0 or (a < 0 and n % 2 == 0): return 'none'
        return str(iroot(a, n))
    if op in ('modpow', 'modinv'):
        if c <= 0: return 'none'
        try:
            return str(pow(a, b if op == 'modpow' else -1, c))
        except ValueError:
            return 'none'
    if op == 'hex': return '%s %s %s' % (format(a, 'x'), format(a, 'b'), base36(a))
    if op == 'egcd': return str(gcd(a, b))
    if b == 0: return 'none'
    if op == 'divt': return '%d %d' % trunc(a, b)
    if op == 'divf': return '%d %d' % divmod(a, b)
    if op == 'dive':
        q, r = trunc(a, b)
        if r < 0:
            q, r = (q + 1, r - b) if b < 0 else (q - 1, r + b)
        return '%d %d' % (q, r)
    if op == 'divc': return str(-((-a) // b))
    return 'error: unknown operation ' + op

for line in open(sys.argv[1]):
    f = line.split()
    if f:
        print(answer(f[1], int(f[2]), int(f[3]), int(f[4])))
`

// randomBig draws an integer whose 64-bit limbs are random or one of
// the values that make carries and borrows run: 0, 1, 2^63, 2^64-1.
func randomBig(rng *rand.Rand, maxLimbs int) *big.Int {
	n := rng.Intn(maxLimbs + 1)
	if rng.Intn(4) == 0 {
		// Around the limb boundaries and the Karatsuba threshold.
		n = []int{0, 1, 2, 3, 39, 40, 41, 64, 79, 80, 81}[rng.Intn(11)]
		if n > maxLimbs {
			n = maxLimbs
		}
	}
	x := new(big.Int)
	for i := 0; i < n; i++ {
		var limb uint64
		switch rng.Intn(6) {
		case 0:
		case 1:
			limb = ^uint64(0)
		case 2:
			limb = 1 << 63
		case 3:
			limb = 1
		default:
			limb = rng.Uint64()
		}
		x.Lsh(x, 64).Or(x, new(big.Int).SetUint64(limb))
	}
	if rng.Intn(2) == 0 {
		x.Neg(x)
	}
	return x
}

// TestBigintInterop compares std/math/bigint with Python's integers on
// operations drawn at random, operands up to 5000 bits with the shapes
// that carry, and its primality test with Go's math/big.
func TestBigintInterop(t *testing.T) {
	slow(t, "compares big integers with python")
	t.Parallel()
	needCC(t)
	src, err := os.ReadFile("testdata/numbers.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "numbers.dx", src)
	dir := t.TempDir()
	run := func(t *testing.T, reqs []string) []string {
		t.Helper()
		file := filepath.Join(dir, "requests")
		if err := os.WriteFile(file, []byte(strings.Join(reqs, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(bin, file).Output()
		if err != nil {
			t.Fatalf("numbers: %v", err)
		}
		got := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
		if len(got) != len(reqs) {
			t.Fatalf("%d answers to %d requests", len(got), len(reqs))
		}
		return got
	}
	short := func(s string) string {
		if len(s) > 300 {
			return s[:300] + "..."
		}
		return s
	}

	t.Run("python", func(t *testing.T) {
		py, err := exec.LookPath("python3")
		if err != nil {
			t.Skip("python3 is not installed: std/math/bigint is compared here with nothing but Go's primality test")
		}
		rng := rand.New(rand.NewSource(2026))
		ops := []string{"add", "sub", "mul", "cmp", "gcd", "and", "or", "xor", "not", "shl", "shr", "pow",
			"sqrt", "root", "hex", "egcd", "divt", "divf", "dive", "divc"}
		var reqs []string
		for i := 0; i < 6000; i++ {
			op := ops[rng.Intn(len(ops))]
			limbs := 80
			if op == "pow" || op == "egcd" {
				limbs = 20
			}
			reqs = append(reqs, fmt.Sprintf("big %s %s %s %s", op, randomBig(rng, limbs), randomBig(rng, limbs), randomBig(rng, 2)))
		}
		for i := 0; i < 300; i++ {
			op := []string{"modpow", "modinv"}[rng.Intn(2)]
			e := randomBig(rng, 4)
			if rng.Intn(4) != 0 {
				e.Abs(e)
			}
			reqs = append(reqs, fmt.Sprintf("big %s %s %s %s", op, randomBig(rng, 34), e, randomBig(rng, 33)))
		}
		got := run(t, reqs)
		script := filepath.Join(dir, "numbers.py")
		if err := os.WriteFile(script, []byte(pyNumbers), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(py, "-I", script, filepath.Join(dir, "requests")).Output()
		if err != nil {
			t.Fatalf("python3: %v", err)
		}
		want := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
		if len(want) != len(reqs) {
			t.Fatalf("Python gave %d answers to %d requests", len(want), len(reqs))
		}
		bad := 0
		for i := range reqs {
			if got[i] != want[i] {
				if bad++; bad <= 5 {
					t.Errorf("%s\n got %s\nwant %s", short(reqs[i]), short(got[i]), short(want[i]))
				}
			}
		}
		if bad > 5 {
			t.Errorf("and %d more", bad-5)
		}
	})

	t.Run("primes", func(t *testing.T) {
		rng := rand.New(rand.NewSource(7))
		var nums []*big.Int
		for i := 0; i < 400; i++ {
			x := randomBig(rng, 1+i%6)
			nums = append(nums, x)
			// The prime that follows, and its product with another.
			p := new(big.Int).Abs(x)
			p.SetBit(p, 0, 1)
			for !p.ProbablyPrime(20) {
				p.Add(p, big.NewInt(2))
			}
			nums = append(nums, p, new(big.Int).Mul(p, nums[rng.Intn(len(nums))]))
		}
		// Carmichael numbers and strong pseudoprimes to small bases.
		for _, s := range []string{"561", "41041", "9746347772161", "3215031751", "3825123056546413051",
			"318665857834031151167461", "3317044064679887385961981", "18446744073709551557", "18446744073709551559"} {
			x, _ := new(big.Int).SetString(s, 10)
			nums = append(nums, x)
		}
		var reqs []string
		for _, x := range nums {
			reqs = append(reqs, fmt.Sprintf("big prime %s 0 0", x))
		}
		got := run(t, reqs)
		for i, x := range nums {
			if want := fmt.Sprint(x.Sign() > 0 && x.ProbablyPrime(30)); got[i] != want {
				t.Errorf("is_prime(%s) is %s, math/big says %s", short(x.String()), got[i], want)
			}
		}
	})
}
