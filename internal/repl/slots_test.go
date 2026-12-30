package repl

import (
	"runtime"
	"strings"
	"testing"
)

// TestSessionSlotsKept runs sessions in which a value the host holds
// leaves the session's view without leaving the host's frame: a later
// input's fast path hides it (let k = 0), or an input that took it
// fails. The next input reads the session's values from that frame by
// position, and read the one after it in its place before (#2253): a
// closure called after a later input hid the name it captured killed
// the host, and a value after one a failed input took was read from the
// freed one.
func TestSessionSlotsKept(t *testing.T) {
	cases := []struct {
		name, in, out, errs string
		fast                bool
	}{
		{"a closure called after its capture is hidden", `let k = 1
let f = fn() -> int { return k }
let k = 0
f()
`, "k: int = 1\nf: fn() -> int = <fn() -> int>\nk: int = 0\nint = 1\n", "", true},
		{"a closure called before and after its capture is hidden", `let k = 1
let f = fn() -> int { return k }
f()
let k = 0
f()
k
`, "k: int = 1\nf: fn() -> int = <fn() -> int>\nint = 1\nk: int = 0\nint = 1\nint = 0\n", "", true},
		{"a captured string hidden", `let k = [string]["a string the host holds, 39 bytes long."][0]
let f = fn() -> int { return k.len() }
let k = "short"
f()
k.len()
`, "k: string = \"a string the host holds, 39 bytes long.\"\nf: fn() -> int = <fn() -> int>\nk: string = \"short\"\nint = 39\nint = 5\n", "", true},
		{"a captured struct hidden", `struct P { s: string }
let k = P{ s: "a struct's string" }
let f = fn() -> string { return k.s }
let k = 0
f()
`, "struct P\nk: P = P{s: \"a struct's string\"}\nf: fn() -> string = <fn() -> string>\nk: int = 0\nstring = \"a struct's string\"\n", "", true},
		{"a type a hidden value holds is kept until an input runs", `struct P { s: string }
let k = P{ s: "a struct's string" }
let k = 0
struct P { s: string, t: int }
println("a unit runs")
struct P { s: string, t: int }
`, "struct P\nk: P = P{s: \"a struct's string\"}\nk: int = 0\na unit runs\n",
			// Once a unit has run, the earlier k is in no frame the next
			// input reads, and the redefinition is judged as any.
			"[4]: P cannot be redefined while an earlier k holds one: its bytes are laid out for the old P; choose another name, or :reset\n" +
				"[6]: P cannot be redefined so, since an earlier input no longer checks with it: [2]:1:10: missing field t in P literal; every field must be given; keep what the earlier inputs use, choose another name, or :reset\n", true},
		{"a value read after one a failed input took", dropsDecls + `let a = D{n: 1}
let c = D{n: 3}
let z = small(5)?; drop(a)
c
`, dropsShown + "a: D = D{n: 1}\nc: D = D{n: 3}\ndrop 1\nD = D{n: 3}\ndrop 3\n", "error: 5 is too big\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, errs, _ := runSessionFast(t, c.in+":quit\n", c.fast)
			if out != c.out || errs != c.errs {
				t.Errorf("printed\n%s\nand\n%s\nwant\n%s\nand\n%s", out, errs, c.out, c.errs)
			}
		})
	}
}

// TestSessionSignalSaid: a host that a signal ends says which in the
// restart line, beside the values that are gone (#2253); before, it
// said only that the session restarted, as after a panic, whose own
// text says why.
func TestSessionSignalSaid(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no signals on Windows")
	}
	out, errs := runSession(t, `import "os"
let n = [int][1, 2]
os.kill(os.pid(), os.Signal.User1)?
n
:quit
`)
	if out != "n: List[int] = [1, 2]\n" {
		t.Errorf("printed %q", out)
	}
	want := "the session restarted, its process killed by a signal (user defined signal 1): n is gone, and :replay runs again the inputs that made them; its declarations are kept\n"
	if !strings.HasPrefix(errs, want) {
		t.Errorf("said\n%s\nwant it to begin with\n%s", errs, want)
	}
}
