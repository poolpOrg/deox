package cgen

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// secretCollectionsSource keeps secret arrays in a Map and a List and
// takes the address where each lies before an operation that moves it
// away or empties its slot: a Map's rehash (the old table is freed), a
// Map's removal (the slot is emptied), its clear and drop, and a List's pop,
// remove and clear, and its sort's scratch. Each address must then lie in a wiped range (the
// wipe log, wipeLogged). values() of the Map grows its List as a List
// of secrets grows (dx_list_grow_wipe), which the C says.
const secretCollectionsSource = `import "ffi"

extern "c" fn dxtest_wiped(addr: u64, n: u64) -> ffi.c_int
extern "c" fn dxtest_wipe_reset()
extern "c" fn dxtest_wiped_atleast(n: u64) -> ffi.c_int

// A record sorted by its public id, with a secret field.
struct Rec {
    id: int
    @secret
    k: string
}

// The log emptied before each operation: a freed range that was wiped
// may be reused by the next allocation.
fn reset() { unsafe { dxtest_wipe_reset() } }

fn key(i: int) -> [4]Secret[u8] => [i as u8, 1, 2, 3]

fn wiped(at: int) -> bool {
    let mut r: ffi.c_int = 0
    unsafe { r = dxtest_wiped(at as u64, 4) }
    return r == 1
}

// The address of the value of k in m, through update's mut access.
fn at_of(m: mut Map[int, [4]Secret[u8]], k: int) -> int {
    let mut at = 0
    discard m.update(k, fn(v: mut [4]Secret[u8]) {
        unsafe { at = ffi.address(&v[0]) }
    })
    return at
}

// A Map dropped at the end of its scope: the address one of its values
// lay at.
fn dropped() -> int {
    let mut d = [int, [4]Secret[u8]]{}
    d.insert(5, key(5))
    let at = at_of(&d, 5)
    reset()
    return at
}

fn main() {
    let mut m = [int, [4]Secret[u8]]{}
    m.insert(1, key(1))
    let before = at_of(&m, 1)
    reset()
    for i in 2..40 { m.insert(i, key(i)) }
    println(f"rehash {wiped(before)}")
    let vals = m.values()
    println(f"values {vals.len()}")
    let gone = at_of(&m, 7)
    reset()
    discard m.remove(7)
    println(f"remove {wiped(gone)}")
    let kept = at_of(&m, 8)
    reset()
    m.clear()
    println(f"clear {wiped(kept)}")
    println(f"drop {wiped(dropped())}")

    let mut l = [[4]Secret[u8]][key(1), key(2), key(3)]
    let mut last = 0
    unsafe { last = ffi.address(&l[2][0]) }
    reset()
    discard l.pop()
    println(f"pop {wiped(last)}")
    unsafe { last = ffi.address(&l[1][0]) }
    reset()
    discard l.remove(0)
    println(f"list remove {wiped(last)}")
    unsafe { last = ffi.address(&l[0][0]) }
    reset()
    l.clear()
    println(f"list clear {wiped(last)}")

    // Past one run of 16, the sort merges through a scratch buffer of
    // the whole list, which holds a copy of every record.
    let mut rs: List[Rec] = []
    for i in 0..40 { rs.push(Rec{ id: (i * 7) % 40, k: f"key{i}" }) }
    reset()
    rs.sort(fn(a: Rec, b: Rec) -> bool => a.id < b.id)
    let mut big: ffi.c_int = 0
    unsafe { big = dxtest_wiped_atleast(40 * 8) }
    println(f"sort {big == 1} {rs[0].id} {rs[39].id}")
    // And through a comparator that is not a literal at the call, on a
    // list out of order again (a sorted one is a single run, reversed
    // in place with no scratch).
    let desc = fn(a: Rec, b: Rec) -> bool => b.id < a.id
    rs.clear()
    for i in 0..40 { rs.push(Rec{ id: (i * 7) % 40, k: f"key{i}" }) }
    reset()
    rs.sort(desc)
    unsafe { big = dxtest_wiped_atleast(40 * 8) }
    println(f"sort by value {big == 1} {rs[0].id}")
}
`

// TestSecretCollectionWipes runs secretCollectionsSource under both
// backends: every storage was wiped, and values() grows by the wiping
// growth.
func TestSecretCollectionWipes(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "colls.dx", []byte(secretCollectionsSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	const want = "rehash true\nvalues 39\nremove true\nclear true\ndrop true\npop true\nlist remove true\nlist clear true\nsort true 0 39\nsort by value true 39\n"
	run := func(t *testing.T, bin string) {
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if string(got) != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	}
	values := func(t *testing.T, c string) {
		// values() and keys() build their List in out; a split does
		// too, of strings, which grows plainly.
		if !strings.Contains(c, "dx_list_grow_wipe((dx_list_raw *)&out, sizeof(dxt_arr4_u8))") {
			t.Errorf("values() of a Map of secrets does not grow by dx_list_grow_wipe")
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		values(t, c)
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
		// The IR's own wipes go through the log too.
		ll = strings.ReplaceAll(ll, "@dx_rt_wipe(", "@dxtest_rt_wipe(")
		run(t, compileLLVM(t, wipeLogged(bc), ll, Links(info)...))
	})
}
