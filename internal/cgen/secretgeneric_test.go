package cgen

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// secretGenericSource keeps a secret in a generic struct's @secret field
// and checks that each instance is wiped where a non-generic one would
// be. By the address it lay at and the wipe log (wipeLogged): the table
// a Map rehashes from, the entry it removes, and a keyed type's value
// once its drop has run. In the code made: a local left by an early
// return (dx_ct_wipe) and the buffer a List outgrows
// (dx_list_grow_wipe), whose wipes the log does not see. types.Subst
// once dropped the field's @secret in an instance, and none of these
// was wiped.
const secretGenericSource = `import "ffi"

extern "c" fn dxtest_wiped(addr: u64, n: u64) -> ffi.c_int
extern "c" fn dxtest_wipe_reset()

struct G[T] {
    @secret
    k: T
    n: int
}

struct GK[T] {
    @secret
    k: T
    uses: int
}

fn (g: own GK[T]) drop() { }

fn reset() { unsafe { dxtest_wipe_reset() } }

fn wiped(at: int) -> bool {
    let mut r: ffi.c_int = 0
    unsafe { r = dxtest_wiped(at as u64, 8) }
    return r == 1
}

// An early return leaves the local behind: it is wiped on every way
// out (dx_ct_wipe, checked in the code made).
fn early(x: u64) -> u64 {
    let g = G[u64]{ k: x, n: 1 }
    if x > 1 { return x }
    return g.k
}

// A keyed instance, dropped at the end of its scope.
fn dropped(x: u64, at: mut int) -> u64 {
    let mut g = GK[u64]{ k: x, uses: 1 }
    unsafe { at = ffi.address(&g.k) }
    reset()
    return x
}

// The address of the value of k in m.
fn at_of(m: mut Map[int, G[u64]], k: int) -> int {
    let mut at = 0
    discard m.update(k, fn(v: mut G[u64]) {
        unsafe { at = ffi.address(&v.k) }
    })
    return at
}

fn main() {
    let mut at = 0
    println(f"early {early(7)}")
    discard dropped(8, &at)
    println(f"drop {wiped(at)}")

    // A List of them grows by dx_list_grow_wipe (checked in the code
    // made: the runtime's wipe is not in the log).
    let mut l: List[G[u64]] = []
    for i in 0..40 { l.push(G[u64]{ k: i as u64, n: 0 }) }
    println(f"list {l.len()}")

    let mut m = [int, G[u64]]{}
    m.insert(1, G[u64]{ k: 1, n: 0 })
    let before = at_of(&m, 1)
    reset()
    for i in 2..40 { m.insert(i, G[u64]{ k: i as u64, n: 0 }) }
    println(f"map rehash {wiped(before)}")
    let gone = at_of(&m, 7)
    reset()
    discard m.remove(7)
    println(f"map remove {wiped(gone)}")
}
`

// TestSecretGenericWipes runs secretGenericSource under both backends:
// every place an instance of a generic struct with an @secret field
// ends is wiped.
func TestSecretGenericWipes(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "generic.dx", []byte(secretGenericSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	const want = "early 7\ndrop true\nlist 40\nmap rehash true\nmap remove true\n"
	run := func(t *testing.T, bin string) {
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if string(got) != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(bodyText(c, "dxe_main_f_early"), "dx_ct_wipe(&"); n < 1 {
			t.Errorf("early's G[u64] local is not wiped on its ways out")
		}
		if !strings.Contains(c, "dx_list_grow_wipe((dx_list_raw *)") {
			t.Errorf("a List of G[u64] does not grow by dx_list_grow_wipe")
		}
		run(t, compileC(t, wipeLogged(c), Links(info)...))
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
		if !strings.Contains(ll, "call void @dx_list_grow_wipe(") {
			t.Errorf("the IR's List of G[u64] does not grow by dx_list_grow_wipe")
		}
		ll = strings.ReplaceAll(ll, "@dx_rt_wipe(", "@dxtest_rt_wipe(")
		run(t, compileLLVM(t, wipeLogged(bc), ll, Links(info)...))
	})
}
