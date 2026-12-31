package cgen

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// secretDropSource holds a key schedule in public lanes behind @secret
// (a local, a box, a List that grows, a channel), and a keyed type with
// a drop. An @secret field is secret storage whatever its type (SPEC
// §3.8, §4.6): wiped where it ends as a Secret[T] is. A drop method has
// its receiver by value, so what its body wipes is a copy: the value
// where it lies is zeroed by the drop's caller once the drop has run.
const secretDropSource = `struct Sched {
    @secret
    rk: [4]u64
    n: int
}

struct Keyed {
    @secret
    rk: [4]u64
    uses: int
}

fn (k: own Keyed) drop() {
    println(f"dropped after {k.uses}")
}

fn sum(s: Sched) -> u64 => s.rk[0] + s.rk[1] + s.rk[2] + s.rk[3]

// A local of a struct with an @secret field: one wipe.
fn local_(x: u64) -> u64 {
    let s = Sched{ rk: [x, x, x, x], n: 1 }
    return sum(s)
}

// Public lanes, no @secret: nothing to wipe.
struct Plain {
    rk: [4]u64
}
fn plain_(x: u64) -> u64 {
    let p = Plain{ rk: [x, 0, 0, 0] }
    return p.rk[0]
}

// A box of one is wiped before it is freed.
fn boxed(x: u64) -> u64 {
    let b = ref Sched{ rk: [x, 1, 1, 1], n: 2 }
    return b.rk[0]
}

// A List of them grows by dx_list_grow_wipe and is wiped when dropped.
fn lists() -> u64 {
    let mut l = [Sched][]
    for i in 0..20 { l.push(Sched{ rk: [i as u64, 0, 0, 0], n: i }) }
    return l[19].rk[0]
}

// A channel of them wipes the slot a value is received from.
fn chans(x: u64) -> u64 {
    let c = chan Sched(1)
    c <- Sched{ rk: [x, 0, 0, 0], n: 0 }
    let got = (<-c) or Sched{ rk: [0, 0, 0, 0], n: 0 }
    return got.rk[0]
}

// A keyed type with a drop: its drop runs, then its storage is zeroed.
fn keyed(x: u64) -> u64 {
    let k = Keyed{ rk: [x, 2, 3, 4], uses: 3 }
    return k.rk[0]
}

// A type that can form a cycle, with a key and a drop: a collected
// value's last phase zeroes it once its fields are let go.
struct Ring {
    @secret
    k: [4]u64
    next: shared Ring?
}

fn (r: own Ring) drop() {
    println("ring dropped")
}

fn rings(x: u64) -> u64 {
    let a = shared Ring{ k: [x, 0, 0, 0], next: None }
    discard a
    return x
}

// A generic struct's @secret field stays secret in each instance:
// a local of one is wiped, and a generic keyed type's drop helper
// zeroes it once its drop has run, as for the non-generic ones.
struct GSched[T] {
    @secret
    rk: T
    n: int
}

struct GKeyed[T] {
    @secret
    rk: T
    uses: int
}

fn (k: own GKeyed[T]) drop() {
    println(f"generic dropped after {k.uses}")
}

fn glocal_(x: u64) -> u64 {
    let s = GSched[u64]{ rk: x, n: 1 }
    return s.rk + x
}

fn gkeyed(x: u64) -> u64 {
    let k = GKeyed[u64]{ rk: x, uses: 4 }
    return k.rk
}

fn main() {
    println(f"{local_(2)} {plain_(3)} {boxed(4)} {lists()} {chans(5)} {keyed(6)} {rings(7)} {glocal_(8)} {gkeyed(9)}")
}
`

// TestSecretFieldWipes builds secretDropSource under both backends:
// the local of a struct with an @secret field is wiped where its scope
// ends and the plain one is not; the box, the List and the channel of
// it are wiped; the keyed type's drop helper zeroes the value after its
// drop method has run.
func TestSecretFieldWipes(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "drops.dx", []byte(secretDropSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	// wipes is the IR's count, the local's alone; cwipes the C's, which
	// also wipes the temporary of the literal a let copies from, which
	// holds the secret too (#1796).
	want := []struct {
		fn            string
		wipes, cwipes int
	}{
		{"local_", 1, 2}, {"plain_", 0, 0}, {"glocal_", 1, 2},
	}
	const out = "dropped after 3\nring dropped\ngeneric dropped after 4\n8 3 4 19 5 6 7 16 9\n"
	count := func(t *testing.T, unit, prefix, call string) {
		for _, w := range want {
			text := bodyText(unit, prefix+w.fn)
			if text == "" {
				t.Errorf("%s%s is not in the code made", prefix, w.fn)
				continue
			}
			wipes := w.wipes
			if prefix == "dxe_main_f_" {
				wipes = w.cwipes
			}
			if n := strings.Count(text, call); n != wipes {
				t.Errorf("%s wipes %d times, want %d:\n%s", w.fn, n, wipes, text)
			}
		}
	}
	run := func(t *testing.T, bin string) {
		got, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, got)
		}
		if string(got) != out {
			t.Errorf("got %q, want %q", got, out)
		}
	}
	// The C of either backend: the List's drop, the channel's making,
	// the box's drop, and the keyed type's drop helper, which zeroes the
	// value once the drop method has run. drop is how the helper calls
	// the drop method: by address (#1509, byPtr), from the LLVM
	// backend's C too, whose methods are LLVM functions behind C faces
	// that take it so since #2395; by value there before, a copy of
	// the secret in the helper's frame.
	containers := func(t *testing.T, c, drop string) {
		after := drop + "\n\tdx_rt_wipe(&(*v), sizeof (*v));"
		for _, s := range []string{
			"(dx_size)b * sizeof(dxt_Sched));",
			"dx_chan_wiping(dx_chan_new(",
			// The box's drop, by its job helper (dropJob, #1377): its
			// value wiped, then the box let go.
			"dx_rt_wipe(&p->val, sizeof p->val); dx_box_dead(&p->hdr);",
			after,
			"dx_rt_wipe(&b->val, sizeof b->val); }",
		} {
			if !strings.Contains(c, s) {
				t.Errorf("the C has no %s", s)
			}
		}
		// Keyed's and GKeyed[u64]'s drop helpers both zero the value
		// after the drop: the generic instance's @secret is kept (Subst).
		if n := strings.Count(c, after); n < 2 {
			t.Errorf("%d drop helpers wipe after the drop, want Keyed's and GKeyed's", n)
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		count(t, c, "dxe_main_f_", "dx_ct_wipe(&")
		containers(t, c, "_drop(&(*v));")
		if !strings.Contains(c, "dx_list_grow_wipe((dx_list_raw *)") {
			t.Errorf("the C's push does not grow by dx_list_grow_wipe")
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
		count(t, ll, "@ll_dxe_main_f_", "i1 true)")
		containers(t, bc, "_drop(&(*v));")
		if !strings.Contains(ll, "call void @dx_list_grow_wipe(") {
			t.Errorf("the IR's push does not grow by dx_list_grow_wipe")
		}
		run(t, compileLLVM(t, bc, ll))
	})
}
