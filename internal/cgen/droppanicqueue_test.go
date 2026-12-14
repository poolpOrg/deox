package cgen

import (
	"os"
	"os/exec"
	"runtime"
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

// Slot can hold another Slot, so its drops can nest without a bound
// and carry the stack test (dropMayNest): its boxes wait on the list.
struct Slot {
    kind: int
    @secret
    k: [4]u64
    more: Option[shared Slot]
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
    slots: List[shared Slot]
}

fn chain(n: int) -> int {
    let first = shared Slot{ kind: 0, k: [1, 1, 1, 1], more: None }
    let key = shared Slot{ kind: 1, k: [7, 7, 7, 7], more: None }
    unsafe { at = ffi.address(&key.k) as u64 }
    let guard = shared Slot{ kind: 2, k: [2, 2, 2, 2], more: None }
    let mut head: Option[ref Link] = Some(ref Link{ next: None, slots: [first, key, guard] })
    for i in 0..n { head = Some(ref Link{ next: head, slots: [shared Slot][] }) }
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
//
// The two wait on the stack of the dx_drop_low that started the list,
// and the panic's cleanup drains them from a second one above it
// (#1677): so under AddressSanitizer as well, on Linux, with a frame's
// stack kept apart once it returns, where a read of one gone would be
// reported.
func TestDropQueuePanics(t *testing.T) {
	needCC(t)
	t.Parallel()
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "queue.dx", []byte(dropQueueSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	run := func(t *testing.T, bin string) {
		for _, on := range []string{"task", "main"} {
			cmd := exec.Command(bin, on)
			cmd.Env = append(os.Environ(), "ASAN_OPTIONS=detect_leaks=0:detect_stack_use_after_return=1")
			got, err := cmd.CombinedOutput()
			out := string(got)
			if err == nil || !strings.Contains(out, "panic: the first waiting drop panics") ||
				strings.Count(out, "the guard is released, the key wiped true") != 1 ||
				strings.Contains(out, "not reached") || strings.Contains(out, "signal") || strings.Contains(out, "AddressSanitizer") {
				t.Errorf("on %s: want the panic, then the guard released and the key wiped once (err %v):\n%s", on, err, out)
			}
		}
	}
	for _, asan := range []bool{false, true} {
		var extra []string
		suffix := ""
		if asan {
			if runtime.GOOS != "linux" {
				continue
			}
			extra = []string{"-fsanitize=address", "-g"}
			suffix = "/asan"
		}
		t.Run("c"+suffix, func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			run(t, compileCAt(t, extra, wipeLogged(c), Links(info)...))
		})
		t.Run("llvm"+suffix, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(clangPath()); err != nil {
				t.Skip("no clang")
			}
			bc, ll, err := GenerateLLVM(info)
			if err != nil {
				t.Fatal(err)
			}
			run(t, compileLLVMAt(t, "", extra, wipeLogged(bc), ll, Links(info)...))
		})
	}
}

// dropNestSource has a box, a List and a Map of types whose drops
// cannot reach themselves, and a box and a List of types whose drops
// can: a recursive struct, and one holding an interface value.
const dropNestSource = `interface Shape {
    fn area() -> int
}

struct Sq {
    s: int
}

fn (q: Sq) area() -> int => q.s * q.s

struct Plain {
    name: string
    tags: List[string]
}

struct Tree {
    kids: List[Tree]
}

struct Holder {
    s: Shape
}

fn main() {
    let p = ref Plain{ name: "p", tags: ["a"] }
    let ps = [Plain{ name: "q", tags: [] }]
    let m = [string, Plain]{}
    let t = ref Tree{ kids: [Tree{ kids: [] }] }
    let hs = [Holder{ s: Sq{ s: 2 } }]
    println(f"{p.name} {ps.len()} {m.len()} {t.kids.len()} {hs[0].s.area()}")
}
`

// TestDropTestOnlyWhereNests: only a drop that can nest without a bound
// carries the stack test (dropMayNest, #1377): the box, the List and the
// Map of Plain call their helpers at once; the box and the List of Tree,
// and the List of Holder, go through DX_DROP_JOB.
func TestDropTestOnlyWhereNests(t *testing.T) {
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "nest.dx", []byte(dropNestSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"dxh_dropbox_Plain", "dxh_droplist_Plain", "dxh_dropmap_Map_string_Plain", "dxh_droplist_string"} {
		if strings.Contains(c, "DX_DROP_JOB("+h+",") || !strings.Contains(c, ") "+h+"(") {
			t.Errorf("%s: want called at once, with no stack test", h)
		}
	}
	for _, h := range []string{"dxh_dropbox_Tree", "dxh_droplist_Tree", "dxh_droplist_Holder"} {
		if !strings.Contains(c, "DX_DROP_JOB("+h+",") {
			t.Errorf("%s: want the stack test (DX_DROP_JOB)", h)
		}
	}
}
