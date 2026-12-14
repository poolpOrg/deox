package cgen

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// secretFlowStages are the flows of a value that holds a secret that no
// other residue test measures (secret-coverage map, 2026-12-14): a
// scalar Secret passed, captured and sent; a trivial aggregate (Words)
// received, received in a select, passed to a closure, through an
// interface method, through a generic, and as a user enum's payload; a
// value with a drop (Cipher) captured by a closure, by a task and, an
// owned parameter, by a closure in the callee, received in a select and
// passed through an interface method; and an
// Option of one passed to a function and to a builtin, or sent. Each
// stage reports the words of its key left in the live frames at its
// end, and main what is left anywhere once it has returned. Every
// function that reads the words is @noinline and compares by xor, so
// that it spills nothing into the measured frame; the control leaves
// the words in a plain array whose address escapes, and must be found.
const secretFlowStages = `
import "task"

struct Words {
    @secret k: [60]u64
}

struct Cipher {
    keys: Words
    id: int
}

fn (c: own Cipher) drop() {
    if c.id < 0 { println("never") }
}

@noinline fn words(b: u64) -> Words {
    let mut w = Words{ k: [60]u64{} }
    for i in 0..60 { w.k[i] = b | (i as u64) }
    return w
}

@noinline fn mk(b: u64) -> Cipher => Cipher{ keys: words(b), id: 1 }

@noinline fn sec(b: u64, i: int) -> Secret[u64] => (b | (i as u64)) as Secret[u64]

// The readers: by xor, so that no word is compared through a branch
// that keeps it, and each in a frame of its own.
@noinline fn wbad(w: Words, b: u64) -> int {
    let mut n = 0
    for i in 0..60 { n += ((w.k[i] ^ (b | (i as u64))) != 0) as int }
    return n
}

@noinline fn cbad(c: Cipher, b: u64) -> int => wbad(c.keys, b)

@noinline fn sbad(s: Secret[u64], b: u64, i: int) -> int => ((declassify(s) ^ (b | (i as u64))) != 0) as int

@noinline fn obad(o: Option[Words], b: u64) -> int {
    match o {
        Some(w) => return wbad(w, b)
        None    => return 60
    }
}

@noinline fn olbad(l: List[Option[Words]], b: u64) -> int => obad(l[0], b)

interface Check {
    fn words(b: u64) -> Words
    fn check(w: Words, b: u64) -> int
    fn check_cipher(c: Cipher, b: u64) -> int
}

struct Plain {
    n: int
}

fn (p: Plain) words(b: u64) -> Words => words(b)

fn (p: Plain) check(w: Words, b: u64) -> int => wbad(w, b)

fn (p: Plain) check_cipher(c: Cipher, b: u64) -> int => cbad(c, b)

@noinline fn through[T](x: T) -> T => x

enum Slot {
    Key(w: Words)
    Empty
}

@noinline fn slot(b: u64) -> Slot => Slot.Key(w: words(b))

// The control: the key's words in a plain array, which nothing wipes,
// whose address escapes to the probe's global (note) before the scan.
@noinline fn control_stage(b: u64) -> (int, u64) {
    let mut plain = [60]u64{}
    for i in 0..60 { plain[i] = b | (i as u64) }
    discard note(&plain)
    let live = scan(b)
    discard note(&plain)
    return (0, live)
}

@noinline fn scalar_fn_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    for i in 1..60 {
        let s = sec(b, i)
        bad += sbad(s, b, i)
    }
    return (bad, scan(b))
}

@noinline fn scalar_closure_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    for i in 1..60 {
        let s = sec(b, i)
        let f = fn() -> int => sbad(s, b, i)
        bad += f()
    }
    return (bad, scan(b))
}

@noinline fn scalar_chan_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let ch = chan Secret[u64](64)
        for i in 1..60 { ch <- sec(b, i) }
        for i in 1..60 {
            let s = <-ch or panic("closed")
            bad += sbad(s, b, i)
        }
    }
    return (bad, scan(b))
}

@noinline fn recv_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let ch = chan Words(1)
        ch <- words(b)
        let w = <-ch or panic("closed")
        bad = wbad(w, b)
    }
    return (bad, scan(b))
}

@noinline fn select_stage(b: u64) -> (int, u64) {
    let mut bad = 60
    {
        let ch = chan Words(1)
        ch <- words(b)
        select {
            v = <-ch => { bad = obad(v, b) }
            _        => { bad = 60 }
        }
    }
    return (bad, scan(b))
}

@noinline fn closure_arg_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let f = fn(w: Words) -> int => wbad(w, b)
        bad = f(words(b))
    }
    return (bad, scan(b))
}

@noinline fn iface_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let c: Check = Plain{ n: 1 }
        bad = c.check(c.words(b), b)
    }
    return (bad, scan(b))
}

@noinline fn generic_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let w = through(words(b))
        bad = wbad(w, b)
    }
    return (bad, scan(b))
}

@noinline fn enum_stage(b: u64) -> (int, u64) {
    let mut bad = 60
    {
        match slot(b) {
            Slot.Key(w) => { bad = wbad(w, b) }
            Slot.Empty  => { bad = 60 }
        }
    }
    return (bad, scan(b))
}

@noinline fn cipher_closure_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let c = mk(b)
        let f = fn() -> int => wbad(c.keys, b)
        bad = f()
        drop(f)
    }
    return (bad, scan(b))
}

// The capture of an owned parameter (the capture consumes c, so the
// checker infers it owned), which the C backend takes by
// address (#1509): the capture's source is the caller's temporary,
// (*p_c), wiped by the move as a local's slot is (#1725).
@noinline fn cipher_param_body(c: Cipher, b: u64) -> int {
    let f = fn() -> int => wbad(c.keys, b)
    let bad = f()
    drop(f)
    return bad
}

@noinline fn cipher_param_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        bad = cipher_param_body(mk(b), b)
    }
    return (bad, scan(b))
}

@noinline fn cipher_task_stage(b: u64) -> (int, u64) {
    let got = chan int(1)
    {
        let c = mk(b)
        with s = task.scope() {
            s.start(fn() {
                got <- wbad(c.keys, b)
                return Ok
            })
            s.wait() or panic("the task failed")
        }
    }
    let bad = <-got or panic("closed")
    return (bad, scan(b))
}

@noinline fn cipher_select_stage(b: u64) -> (int, u64) {
    let mut bad = 60
    {
        let ch = chan Cipher(1)
        ch <- mk(b)
        select {
            v = <-ch => {
                let c = v or panic("closed")
                bad = cbad(c, b)
            }
            _ => { bad = 60 }
        }
    }
    return (bad, scan(b))
}

@noinline fn cipher_iface_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let c: Check = Plain{ n: 1 }
        bad = c.check_cipher(mk(b), b)
    }
    return (bad, scan(b))
}

@noinline fn option_fn_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let o = Some(words(b))
        bad = obad(o, b)
    }
    return (bad, scan(b))
}

@noinline fn option_push_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let o = Some(words(b))
        let mut l = [Option[Words]][]
        l.push(o)
        bad = olbad(l, b)
    }
    return (bad, scan(b))
}

@noinline fn option_chan_stage(b: u64) -> (int, u64) {
    let mut bad = 0
    {
        let ch = chan Option[Cipher](1)
        ch <- Some(mk(b))
        let o = <-ch or panic("closed")
        let c = o or panic("none")
        bad = cbad(c, b)
    }
    return (bad, scan(b))
}

// The probe's note and left, which the stages do not need, on a value
// of the base b, which no stage's scan counts.
@noinline fn probe(b: u64) {
    let mut w = words(b)
    discard note(&w)
    discard left(b)
}

fn main() {
    let b = seed(0xC0FFEE5E5EC00000 as u64)
    probe(b)
    let names = ["control", "scalar_fn", "scalar_closure", "scalar_chan", "recv", "select", "closure_arg", "iface", "generic", "enum", "cipher_closure", "cipher_task", "cipher_select", "cipher_iface", "option_fn", "option_push", "option_chan", "cipher_param"]
    for k in 0..18 {
        let bk = b ^ ((k as u64 + 1) << 12)
        let (bad, live) = match k {
            0 => control_stage(bk)
            1 => scalar_fn_stage(bk)
            2 => scalar_closure_stage(bk)
            3 => scalar_chan_stage(bk)
            4 => recv_stage(bk)
            5 => select_stage(bk)
            6 => closure_arg_stage(bk)
            7 => iface_stage(bk)
            8 => generic_stage(bk)
            9 => enum_stage(bk)
            10 => cipher_closure_stage(bk)
            11 => cipher_task_stage(bk)
            12 => cipher_select_stage(bk)
            13 => cipher_iface_stage(bk)
            14 => option_fn_stage(bk)
            15 => option_push_stage(bk)
            16 => option_chan_stage(bk)
            _ => cipher_param_stage(bk)
        }
        let r = scan(bk)
        println(f"{names[k]} wrong {bad} live {live / 1000000} returned {r / 1000000} {r / 1000 % 1000} {r % 1000}")
    }
}
`

// TestSecretFlows measures the flows the other residue tests leave out
// (secretFlowStages), on both backends at -O0 and -O2, under the C
// compiler the run has, whose --version line it logs. It holds that the
// words arrived whole and that the control's scan finds the words left
// on purpose; that nothing of the key is left anywhere once each stage
// has returned; and that the flows #1725 fixed leave nothing in the live
// frames at the stage's end (heldFlows, heldAtO2). The scalar flows'
// counts at the stage's end are logged: a Secret of a number is left to
// the scrub. Linux only, as TestStackScrub.
func TestSecretFlows(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the scan reads /proc/self (TestStackScrub)")
	}
	if underASan() {
		t.Skip("under AddressSanitizer: the stack is not read (TestStackScrub)")
	}
	needCC(t)
	t.Parallel()
	decls := secretMoveSource[:strings.Index(secretMoveSource, "struct Keys")]
	src := strings.Replace(decls+secretFlowStages, "\nimport \"task\"\n", "\n", 1)
	src = "import \"task\"\n" + src
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretflows.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	version := func(name string) string {
		out, err := exec.Command(name, "--version").Output()
		if err != nil {
			return name + ": " + err.Error()
		}
		return strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
	}
	t.Logf("cc is %s; clang is %s", version(target.HostCC(target.OnPath)), version(clangPath()))
	line := regexp.MustCompile(`^(\w+) wrong (-?\d+) live (\d+) returned (\d+) (\d+) (\d+)$`)
	// The flows held to leaving none of the key in the live frames at the
	// stage's end, not only once it has returned: a value received from a
	// channel, picked by select, a Cipher's included (#1725, group 1), and
	// a Cipher captured by a closure or a task's (group 2, #1743), an
	// owned parameter's among them. A struct of secrets or a Cipher
	// through an interface method, its result and its argument (group
	// 3), is held at -O2: at -O0 the C compilers keep a copy of a
	// Cipher's, as the threat model says, and with clang as cc the
	// LLVM build at -O0 leaves one word, located on 2026-12-14: key
	// word 55, 16 bytes over sm_scan's frame pointer, in the frame of
	// the C bridge that calls it, a slot the bridge never writes. It
	// is a dead callee's word, the check's chain having run at that
	// depth, not the argument's or the result's in the stage's frame,
	// 1.3 KiB higher; closure_arg's word 58 lies in the same slot.
	// Holding it at -O0 would take the scan not counting its own
	// bridge's frame (sm_scan, #1754).
	// An Option of one passed to a function, a builtin or a channel,
	// and an enum's payload, are held at every level since group 4,
	// and a closure's argument and a generic at the type at -O2: at
	// -O0, clang keeps a copy of a closure's argument, and the LLVM
	// build under clang leaves one word of each in the same dead slot
	// as iface's. The scalar flows stay logged: a Secret of a number
	// travels in registers and is not wiped copy by copy, the scrub
	// taking it when the holder returns. The one word scalar_chan
	// leaves at -O2, located on 2026-12-14, is key word 59, the last
	// scalar the stage received, 96 to 552 bytes over sm_scan's frame
	// pointer and above the scan's bridge: a copy in the holder's own
	// frame or a register it saved, under gcc and clang on both
	// backends, not a slot of the scan's (#1725).
	heldFlows := map[string]bool{"recv": true, "select": true, "cipher_select": true, "cipher_closure": true, "cipher_task": true, "cipher_param": true, "option_fn": true, "option_push": true, "option_chan": true, "enum": true}
	heldAtO2 := map[string]bool{"iface": true, "cipher_iface": true, "closure_arg": true, "generic": true}
	const stages = 18
	check := func(t *testing.T, bin string) {
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		seen := 0
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			m := line.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("unexpected line %q in:\n%s", l, out)
			}
			bad, _ := strconv.Atoi(m[2])
			live, _ := strconv.Atoi(m[3])
			seen++
			if m[1] == "control" {
				// 59 at most: a word whose low byte is 0, the key's first,
				// is not counted (sm_key).
				if live < 50 {
					t.Errorf("%s: control: the scan found %d of the 59 words left in the live frames on purpose", t.Name(), live)
				}
				continue
			}
			if bad != 0 {
				t.Errorf("%s: %s: %d of the key's words arrived wrong", t.Name(), m[1], bad)
			}
			if (heldFlows[m[1]] || (heldAtO2[m[1]] && strings.HasSuffix(t.Name(), "-O2"))) && live != 0 {
				t.Errorf("%s: %s: %d of the key's words left in the live frames at the stage's end", t.Name(), m[1], live)
			}
			if m[4] != "0" || m[5] != "0" || m[6] != "0" {
				// Once the stage has returned, its scrub has zeroed the
				// frames it held the key in: nothing is left anywhere,
				// a scalar's last copy, which the flows above log,
				// included (#1725).
				t.Errorf("%s: %s: once returned, %s of the key's words left in the live frames, %s in the dead stack and %s elsewhere", t.Name(), m[1], m[4], m[5], m[6])
			}
			t.Logf("%s: %s: live %d; once returned: live %s, dead %s, elsewhere %s", t.Name(), m[1], live, m[4], m[5], m[6])
		}
		if seen != stages {
			t.Fatalf("%d lines of %d:\n%s", seen, stages, out)
		}
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(fmt.Sprintf("c%s", level), func(t *testing.T) {
			t.Parallel()
			c, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			check(t, compileCAt(t, []string{level, "-Wl,-z,now"}, secretMoveProbe(t, c)))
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
			check(t, compileLLVMAt(t, level, []string{"-Wl,-z,now"}, secretMoveProbe(t, c), ll))
		})
	}
}
