package cgen

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// dropQueueSource drops a chain a million long whose deepest link holds
// a List of three boxes, so that the List is dropped where the stack is
// low and its three boxes wait on the list of drops (#1377): the first
// one's drop panics; the second holds a key behind @secret; the third
// is a guard, whose drop says it is released and asks the wipe log
// whether the second's key was wiped where it lay. The panic's cleanup
// must run both, on a task or on main as the argument says.
const dropQueueSource = `import "ffi"
import "os"
import "task"

extern "c" fn dxtest_wiped(addr: u64, n: u64) -> ffi.c_int

/// Where the second box's key lies.
let mut at: u64 = 0

struct Slot {
    kind: int
    @secret
    k: [4]u64
}

fn (s: own Slot) drop() {
    if s.kind == 0 { panic("the first waiting drop panics") }
    if s.kind == 2 {
        let mut wiped: ffi.c_int = 0
        unsafe { wiped = dxtest_wiped(at, 32) }
        eprintln(f"the guard is released, the key wiped {wiped == 1}")
    }
}

struct Link {
    next: Option[ref Link]
    slots: List[ref mut Slot]
}

fn chain(n: int) -> int {
    let first = ref mut Slot{ kind: 0, k: [1, 1, 1, 1] }
    let key = ref mut Slot{ kind: 1, k: [7, 7, 7, 7] }
    unsafe { at = ffi.address(&key.k) as u64 }
    let guard = ref mut Slot{ kind: 2, k: [2, 2, 2, 2] }
    let mut head: Option[ref Link] = Some(ref Link{ next: None, slots: [first, key, guard] })
    for i in 0..n { head = Some(ref Link{ next: head, slots: [ref mut Slot][] }) }
    return n
}

fn main() {
    let on = os.args().get(1) or "main"
    if on == "task" {
        let g = task.group()
        let out = chan int(1)
        g.start(fn() { out <- chain(1000000) })
        discard <-out
        g.wait()
    } else {
        discard chain(1000000)
    }
    println("not reached")
}
`

// TestDropQueuePanics runs dropQueueSource under both backends, on a
// task and on main: the panic of the first waiting drop ends the
// program with its message, and before that its cleanup drops the two
// that wait after it, the key wiped and the guard released.
func TestDropQueuePanics(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "queue.dx", []byte(dropQueueSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	run := func(t *testing.T, bin string) {
		for _, on := range []string{"task", "main"} {
			got, err := exec.Command(bin, on).CombinedOutput()
			out := string(got)
			if err == nil || !strings.Contains(out, "panic: the first waiting drop panics") ||
				strings.Count(out, "the guard is released, the key wiped true") != 1 ||
				strings.Contains(out, "not reached") || strings.Contains(out, "signal") {
				t.Errorf("on %s: want the panic, then the guard released and the key wiped once (err %v):\n%s", on, err, out)
			}
		}
	}
	t.Run("c", func(t *testing.T) {
		t.Parallel()
		c, err := Generate(info)
		if err != nil {
			t.Fatal(err)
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
		run(t, compileLLVM(t, wipeLogged(bc), ll, Links(info)...))
	})
}
