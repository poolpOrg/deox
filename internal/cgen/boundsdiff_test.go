package cgen

import (
	"fmt"
	"math/rand"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestBoundsProofsDifferential holds the bounds pass's proofs of product
// indices and equal lengths (#1592) to what the program does with every
// check made. It generates a program of small functions over the shapes
// productIndex and sameLength prove and their near misses (an offset of
// k, a divisor below k, a range one past k, the operands in either
// order, lengths tested equal, unequal or not at all, a length that
// shrinks after the test, a collection compared with a view of
// itself, a list that a closure in the loop shrinks), and builds it twice on each backend: as the checker proves
// it, and with Info.InBounds and Info.IndexArith emptied, so that every
// index and every product and sum keeps its check. Each function then
// runs over a range of lengths in both builds, which must print the
// same and stop on the same panic: a proof that removed a check an
// access needed would read past the end where the checked build stops.
func TestBoundsProofsDifferential(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a generated program four times and runs it thousands of times")
	}
	needCC(t)
	const cases = 150
	src, shapes := genBoundsCases(rand.New(rand.NewSource(1592)), cases)
	proven, base := checkTwice(t, src)
	if base.proven != 0 {
		t.Fatalf("the unproven build still proves %d indices", base.proven)
	}
	if proven.proven == 0 {
		t.Fatal("the generated program has no proven index: the generator tests nothing")
	}
	t.Logf("%d functions, %d indices proven, %d products and sums unchecked", cases, proven.proven, proven.arith)
	lengths := [][2]int{}
	for n := 0; n <= 19; n++ {
		lengths = append(lengths, [2]int{n, n}, [2]int{n, n + 1})
		if n > 0 {
			lengths = append(lengths, [2]int{n, n - 1})
		}
	}
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if _, err := exec.LookPath(clangPath()); backend == "llvm" && err != nil {
				t.Skip("no clang")
			}
			on, off := build(t, backend, proven.info), build(t, backend, base.info)
			var mu sync.Mutex
			runs, panics := 0, 0
			sem := make(chan struct{}, 4)
			var wg sync.WaitGroup
			for c := 0; c < cases; c++ {
				for _, l := range lengths {
					wg.Add(1)
					sem <- struct{}{}
					go func(c int, l [2]int) {
						defer wg.Done()
						defer func() { <-sem }()
						args := []string{fmt.Sprint(c), fmt.Sprint(l[0]), fmt.Sprint(l[1])}
						a, aerr := exec.Command(on, args...).CombinedOutput()
						b, berr := exec.Command(off, args...).CombinedOutput()
						mu.Lock()
						defer mu.Unlock()
						runs++
						if berr != nil {
							panics++
						}
						if noFrames(a) != noFrames(b) || (aerr == nil) != (berr == nil) {
							t.Errorf("case %d (%s), lengths %d and %d: proven build %v:\n%s\nevery check made %v:\n%s",
								c, shapes[c], l[0], l[1], aerr, a, berr, b)
						}
					}(c, l)
				}
			}
			wg.Wait()
			t.Logf("%d runs, %d stopped on a panic in both builds", runs, panics)
		})
	}
}

// noFrames is a run's output without its backtrace's frames, "  at
// main.f": the two builds inline differently, and a panic's message is
// what they must agree on.
func noFrames(out []byte) string {
	var keep []string
	for _, l := range strings.Split(string(out), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "at ") {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}

type checked struct {
	info          *checker.Info
	proven, arith int
}

// checkTwice checks src twice: once as the checker proves it, and once
// with every proof of an index or of its product and sum taken out.
func checkTwice(t *testing.T, src string) (checked, checked) {
	t.Helper()
	var out [2]checked
	for i := range out {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "diff.dx", []byte(src))
		if len(errs) > 0 {
			t.Fatalf("check: %v\n%s", errs[0], src)
		}
		if i == 1 {
			info.InBounds = map[*ast.IndexExpr]bool{}
			info.IndexArith = map[*ast.BinaryExpr]bool{}
		}
		out[i] = checked{info: info, proven: len(info.InBounds), arith: len(info.IndexArith)}
	}
	return out[0], out[1]
}

func build(t *testing.T, backend string, info *checker.Info) string {
	t.Helper()
	if backend == "c" {
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		return compileCWith(t, target.HostCCEnv(target.OnPath), nil, c)
	}
	c, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	return compileLLVM(t, c, ll)
}

// genBoundsCases writes n functions f0 .. fn-1(xs, ys) -> int, each a
// shape the bounds pass may prove or one just past what it may, and a
// main that runs the one its arguments name on two slices of the
// lengths they give. Each function sums index * element, so a read of
// anything but the element at its index changes what it prints.
func genBoundsCases(r *rand.Rand, n int) (string, []string) {
	var b strings.Builder
	shapes := make([]string, n)
	pick := func(xs ...int) int { return xs[r.Intn(len(xs))] }
	for c := 0; c < n; c++ {
		k := pick(2, 3, 4, 8)
		d := pick(k-1, k, k, k+1, 2*k)
		if d < 1 {
			d = 1
		}
		m := pick(k-1, k, k, k+1)
		w := pick(0, 1, k-1, k)
		if w < 0 {
			w = 0
		}
		// The collection indexed, and what its length is known by.
		coll := pick(0, 1, 2, 3, 4, 5)
		var pre, x string
		switch coll {
		case 0: // xs itself
			x = "xs"
		case 1: // ys, tested equal to xs
			pre, x = "    if xs.len() != ys.len() { return -1 }\n", "ys"
		case 2: // ys, not tested: the near miss
			x = "ys"
		case 3: // ys tested equal, then a list of it shrunk after the test
			pre = "    let mut zs: List[int] = []\n    for v in ys { zs.push(v) }\n" +
				"    if xs.len() != zs.len() { return -1 }\n    if zs.len() > 0 { zs.truncate(zs.len() - 1) }\n"
			x = "zs"
		case 4: // a view of xs, tested equal to xs: the same memory
			pre, x = "    let vs = xs[..]\n    if xs.len() != vs.len() { return -1 }\n", "vs"
		case 5: // a list that a closure in the loop shrinks, passed where it is called
			pre, x = "    let mut zs: List[int] = []\n    for v in xs { zs.push(v) }\n", "zs"
		}
		form := pick(0, 1, 2, 3)
		var idx, loop string
		switch form {
		case 0: // xs[i * k + w], a constant w
			idx = fmt.Sprintf("i * %d + %d", k, w)
		case 1: // xs[w + k * i]
			idx = fmt.Sprintf("%d + %d * i", w, k)
		case 2: // xs[i * k + j], j over 0..m
			idx, loop = fmt.Sprintf("i * %d + j", k), fmt.Sprint(m)
		case 3: // xs[j + i * k]
			idx, loop = fmt.Sprintf("j + i * %d", k), fmt.Sprint(m)
		}
		shapes[c] = fmt.Sprintf("%s[%s], i in 0..xs.len() / %d", x, idx, d)
		if loop != "" {
			shapes[c] += ", j in 0.." + loop
		}
		fmt.Fprintf(&b, "fn f%d(xs: []int, ys: []int) -> int {\n%s    let mut s = 0\n", c, pre)
		fmt.Fprintf(&b, "    for i in 0..xs.len() / %d {\n", d)
		if coll == 5 {
			b.WriteString("        call_it(fn() { if zs.len() > 0 { discard zs.pop() } })\n")
		}
		if loop != "" {
			fmt.Fprintf(&b, "        for j in 0..%s { s += (%s) * %s[%s] }\n", loop, idx, x, idx)
		} else {
			fmt.Fprintf(&b, "        s += (%s) * %s[%s]\n", idx, x, idx)
		}
		b.WriteString("    }\n    return s\n}\n\n")
	}
	b.WriteString("fn call_it(f: fn()) { f() }\n\n")
	b.WriteString("fn make(n: int, at: int) -> List[int] {\n    let mut xs: List[int] = []\n    for i in 0..n { xs.push(i * 7 + at) }\n    return xs\n}\n\n")
	b.WriteString("fn main() {\n    let args = os.args()\n")
	b.WriteString("    let c = strings.parse_int(args[1]) or 0\n    let xs = make(strings.parse_int(args[2]) or 0, 1)\n    let ys = make(strings.parse_int(args[3]) or 0, 2)\n")
	b.WriteString("    let mut r = 0\n")
	for c := 0; c < n; c++ {
		fmt.Fprintf(&b, "    if c == %d { r = f%d(xs[..], ys[..]) }\n", c, c)
	}
	b.WriteString("    println(f\"{r}\")\n}\n")
	return "import \"os\"\nimport \"strings\"\n\n" + b.String(), shapes
}
