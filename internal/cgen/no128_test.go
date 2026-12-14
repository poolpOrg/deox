package cgen

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// no128Flags build the runtime and a program as a C compiler without
// __int128 would: the runtime's own switch, and the keyword made a name
// nothing declares, so that any use left is an error. Such a compiler
// has no __SIZEOF_INT128__ either, which the system's headers test
// (linux/types.h's __s128) before they use the keyword.
var no128Flags = []string{"-DDX_NO_INT128", "-U__SIZEOF_INT128__", "-D__int128=dx_no_int128"}

// TestProgramsWithoutInt128 builds the programs of TestPrograms that
// compute with i128 and u128 a second time with no128Flags, where the
// two types are two words (docs/targets.md, step 5), and runs both
// builds with each of the arguments TestPrograms gives them: the
// output, the exit status and a trap's message must be the same.
func TestProgramsWithoutInt128(t *testing.T) {
	needCC(t)
	cases := map[string][][]string{
		"wide128.dx":       {nil, {"umul"}, {"iadd"}, {"iminus"}, {"ineg"}, {"idiv"}, {"udiv0"}, {"ushl"}, {"uconv"}, {"iconv"}},
		"mixedints.dx":     {nil},
		"negindex.dx":      {nil, {"sub"}, {"add"}},
		"powers.dx":        {nil, {"i128"}, {"u64"}},
		"convert.dx":       {nil},
		"limits.dx":        {nil},
		"intops.dx":        {nil},
		"corners.dx":       {nil},
		"exactconst.dx":    {nil},
		"bits.dx":          {nil},
		"boolint.dx":       {nil},
		"ordinals.dx":      {nil},
		"backendsagree.dx": {nil},
		"clayout.dx":       {nil},
		// The standard packages that compute in u128: bigint and
		// decimal, poly1305 under chacha20poly1305.
		"bignum.dx":  {nil},
		"ciphers.dx": {nil},
	}
	cc := target.HostCCEnv(target.OnPath)
	for file, runs := range cases {
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join("../checker/testdata/ok", file)
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, path, src)
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			c, err := Generate(info)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			with := compileCWith(t, cc, nil, c)
			without := compileCWith(t, cc, no128Flags, c)
			for _, args := range runs {
				want, wantCode := runFor(t, with, args)
				got, gotCode := runFor(t, without, args)
				if got != want || gotCode != wantCode {
					t.Errorf("%s %s: without __int128, exit %d:\n%s\nwith it, exit %d:\n%s", file, strings.Join(args, " "), gotCode, got, wantCode, want)
				}
			}
		})
	}
}

// runFor runs bin with args and returns what it printed on both
// streams and its exit status, -1 for a signal.
func runFor(t *testing.T, bin string, args []string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	cmd := exec.Command(bin, args...)
	cmd.Dir = t.TempDir()
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("%s: %v", bin, err)
	}
	return out.String(), code
}

// wideOpsSrc computes with i128 and u128 where TestPrograms does not:
// a range loop, literal and negative patterns, a sorted list, a map's
// keys, a struct's equality, compound assignments of the bit operators,
// and conversions to and from the floats where a sticky bit decides
// the rounding.
const wideOpsSrc = `import "strings"

struct Pair {
    a: i128
    b: u128
}

fn pick(n: i128) -> string {
    match n {
        0 => return "zero"
        1 => return "one"
        -5 => return "minus five"
        _ => return "other"
    }
}

fn main() {
    let mut total: i128 = 0
    for i in (-3 as i128)..(4 as i128) { total += i * i }
    println(f"{total} {pick(0)} {pick(-5)} {pick(9)}")
    let mut xs = [i128][]
    xs.push(170141183460469231731687303715884105727)
    xs.push(-170141183460469231731687303715884105728)
    xs.push(42)
    xs.sort(fn(a, b) => a < b)
    println(f"{xs[0]} {xs[1]} {xs[2]} {xs.contains(42)}")
    let mut m = [u128, string]{}
    m[340282366920938463463374607431768211455] = "max"
    m[18446744073709551616] = "2^64"
    println(f"{m[18446744073709551616]} {m.len()} {m.contains(1)}")
    let p = Pair{ a: -1, b: 1 << 100 }
    let q = Pair{ a: -1, b: 1 << 100 }
    println(f"{p.a} {p.b} {p.a == q.a && p.b == q.b}")
    let big: u128 = 1 << 127
    let up: u128 = (1 << 64) + (1 << 11) + 1
    let tie: u128 = (1 << 64) + (1 << 11)
    let neg: i128 = -((1 << 100) + 1)
    let f: f64 = 1e30
    let g: f64 = -2.5e20
    println(f"{big as f64 == 170141183460469231731687303715884105728.0} {(big - 1) as f32 == 1.7014118346046923e38} {up as f64 == 18446744073709555712.0} {tie as f64 == 18446744073709551616.0}")
    println(f"{neg as f64 == -1267650600228229401496703205376.0} {neg as f32 == -1.2676506e30} {(f as i128) as f64 == 1e30} {(g as i128)} {(g as i128) as f32 == -2.5e20}")
    let h: i128 = 3
    println(f"{-h} {h % -2} {-h / 2} {h * h * h}")
    let mut z: u128 = 0
    z |= 1 << 64
    z ^= 3
    z &= ~(1 as u128)
    z <<= 1
    z >>= 2
    println(f"{z}")
    println(f"{i128.max} {u128.max} {i128.min}")
    let parsed = strings.parse_int("12") or 0
    println(f"{parsed as i128 * 10}")
}
`

const wideOpsWant = `28 zero minus five other
-170141183460469231731687303715884105728 42 170141183460469231731687303715884105727 true
2^64 2 false
-1 1267650600228229401496703205376 true
true true true true
true true true -250000000000000000000 true
-3 1 -1 27
9223372036854775809
170141183460469231731687303715884105727 340282366920938463463374607431768211455 -170141183460469231731687303715884105728
120
`

// TestWideOpsWithoutInt128 runs wideOpsSrc with __int128 and without:
// both print wideOpsWant.
func TestWideOpsWithoutInt128(t *testing.T) {
	needCC(t)
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "wideops.dx", []byte(wideOpsSrc))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	cc := target.HostCCEnv(target.OnPath)
	for _, flags := range [][]string{nil, no128Flags} {
		out, code := runFor(t, compileCWith(t, cc, flags, c), nil)
		if out != wideOpsWant || code != 0 {
			t.Errorf("built with %v: exit %d\n%s\nwant:\n%s", flags, code, out, wideOpsWant)
		}
	}
}
