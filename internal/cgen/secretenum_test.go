package cgen

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// secretEnumSource holds secrets in enums: an Option and a Result of a
// secret array, an enum of the program's with one variant that carries
// one and one with several, an Option inside a struct, and the same in
// a List that grows, a box and a channel. Each is storage that holds
// secrets (SPEC §4.6) and is wiped where it ends, as a struct of them
// is (types.StoresSecret); an enum that carries none is not.
const secretEnumSource = `enum Slot {
    Empty
    Key(k: [4]Secret[u8])
}

enum Many {
    A(k: [2]Secret[u8])
    B(n: int, k: [3]Secret[u8])
    C
}

struct Holder {
    o: Option[[4]Secret[u8]]
    n: int
}

fn first(o: Option[[4]Secret[u8]]) -> u8 {
    return match o {
        Some(k) => declassify(k[0])
        None    => 0
    }
}

// An Option of a secret array: one wipe, at the return.
fn opt_(x: u8) -> u8 {
    let o: Option[[4]Secret[u8]] = Some([x, x, x, x])
    return first(o)
}

// A Result whose Ok carries one.
fn res_(x: u8) -> u8 {
    let r: Result[[4]Secret[u8], int] = Ok([x, 1, 2, 3])
    return match r {
        Ok(k)  => first(Some(k))
        Err(_) => 0
    }
}

// An enum of the program's, one variant carrying secrets.
fn one_(x: u8) -> u8 {
    let s = Slot.Key(k: [x, 2, 3, 4])
    return match s {
        Key(k) => first(Some(k))
        Empty  => 0
    }
}

// An enum with several variants, two carrying secrets.
fn many_(x: u8) -> int {
    let m = Many.B(n: 5, k: [x, x, x])
    return match m {
        B(n, _) => n
        A(_)    => 1
        C       => 2
    }
}

// An Option of secrets inside a struct.
fn nested(x: u8) -> u8 {
    let h = Holder{ o: Some([x, x, 9, 9]), n: 2 }
    return first(h.o) + h.n as u8
}

// An enum that carries no secret: nothing to wipe.
fn none_(x: int) -> int {
    let e: Option[int] = Some(x)
    return e or 0
}

// A List of them grows by dx_list_grow_wipe and is wiped when dropped.
fn lists() -> u8 {
    let mut l = [Option[[4]Secret[u8]]][]
    for i in 0..20 { l.push(Some([i as u8, 0, 0, 0])) }
    return first(l[19])
}

// A box of one is wiped before it is freed.
fn boxed(x: u8) -> u8 {
    let b = ref Slot.Key(k: [x, 0, 0, 0])
    return match b {
        Key(k) => first(Some(k))
        Empty  => 0
    }
}

// A channel of them wipes the slot a value is received from.
fn chans(x: u8) -> u8 {
    let c = chan Slot(1)
    c <- Slot.Key(k: [x, 0, 0, 0])
    let got = (<-c) or Slot.Empty
    return match got {
        Key(k) => first(Some(k))
        Empty  => 0
    }
}

fn main() {
    println(f"{opt_(7)} {res_(8)} {one_(9)} {many_(1)} {nested(3)} {none_(4)} {lists()} {boxed(6)} {chans(5)}")
}
`

// TestSecretEnumWipes builds secretEnumSource under both backends and
// counts, in each function, the wipes its scope's exits make, then
// looks for the wipes of the List, the box and the channel: none of
// them was made when an enum hid its payload's secrets (HoldsSecret
// has no enum case).
func TestSecretEnumWipes(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "enums.dx", []byte(secretEnumSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	// wipes is the IR's count, the local's alone; cwipes the C's, which
	// also wipes the copy a match takes of its subject and the payload
	// a pattern binds out of it, each a copy that holds the secret
	// (#1623): res_ and one_ bind k, many_ binds only n, a number;
	// and nested's the temporary of the literal its let copies from,
	// which holds the secret too (#1796).
	want := []struct {
		fn            string
		wipes, cwipes int
	}{
		{"opt_", 1, 1}, {"res_", 1, 3}, {"one_", 1, 3}, {"many_", 1, 2}, {"nested", 1, 2}, {"none_", 0, 0},
	}
	const out = "7 8 9 5 5 4 19 6 5\n"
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
	// The C of either backend: the List's drop, the box's and the
	// channel's making.
	containers := func(t *testing.T, c string) {
		for _, s := range []string{
			"(dx_size)b * sizeof(dxt_Option_arr4_Secret_u8));",
			"dx_chan_wiping(dx_chan_new(",
			"dx_rt_wipe(&p->val, sizeof p->val); dx_box_dead(&p->hdr);",
		} {
			if !strings.Contains(c, s) {
				t.Errorf("the C has no %s", s)
			}
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
		}
		count(t, c, "dxe_main_f_", "dx_ct_wipe(&")
		containers(t, c)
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
		containers(t, bc)
		if !strings.Contains(ll, "call void @dx_list_grow_wipe(") {
			t.Errorf("the IR's push does not grow by dx_list_grow_wipe")
		}
		run(t, compileLLVM(t, bc, ll))
	})
}
