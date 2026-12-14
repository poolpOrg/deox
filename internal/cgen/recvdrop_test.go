package cgen

import (
	"fmt"
	"os/exec"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// recvDropSource receives a value that holds a secret and has something
// to drop, a ref beside the key, without consuming it: discarded, and
// read for whether it is Some. The Option it came in is dropped where
// the statement ends, and wiped after (#1725): a wipe before the drop
// zeroed its tag, which reads as Some, and the drop followed a null ref.
// A value received into a let, which adopts the Option, is read after
// the statement too.
const recvDropSource = `struct Box {
    n: int
}

struct K {
    k: [4]Secret[u64]
    r: ref Box
}

fn mk(n: int) -> K => K{ k: [4]Secret[u64]{}, r: ref Box{ n: n } }

fn main() {
    let ch = chan K(4)
    ch <- mk(1)
    ch <- mk(2)
    ch <- mk(3)
    discard <-ch
    let some = if (<-ch).is_some() { 1 } else { 0 }
    let got = <-ch
    let n = match got {
        Some(x) => x.r.n
        None => 0
    }
    close(ch)
    let none = if (<-ch).is_none() { 1 } else { 0 }
    println(f"{some} {n} {none}")
}
`

// TestRecvDropThenWipe runs recvDropSource on both backends at -O0 and
// -O2: a received value that is not consumed is dropped, then its
// Option wiped, and one a let takes is read whole.
func TestRecvDropThenWipe(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "recvdrop.dx", []byte(recvDropSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	const want = "1 3 1\n"
	run := func(t *testing.T, bin string) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil || string(out) != want {
			t.Errorf("run: %v\n%s\nwant %q", err, out, want)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			run(t, compileCAt(t, []string{level}, c, Links(info)...))
		})
		t.Run(fmt.Sprintf("llvm%s", level), func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(clangPath()); err != nil {
				t.Skip("no clang")
			}
			c, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			run(t, compileLLVMAt(t, level, nil, c, ll, Links(info)...))
		})
	}
}
