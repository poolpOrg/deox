package repl

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// dropsDecls are the declarations of TestSessionDropsOnce's sessions:
// a type whose drop prints, a holder of one, a function that takes one,
// one that fails through an error and one that panics.
const dropsDecls = dropper + `struct H { d: D }
fn eat(d: D) { drop(d) }
fn boom() { panic("boom") }
struct Big { n: int }
fn (b: Big) message() -> string { return f"{b.n} is too big" }
fn small(x: int) -> Result[int, Big] {
    if x > 1 { return Err(Big{n: x}) }
    return Ok(x)
}
`

// dropsShown is what the session shows for dropsDecls.
const dropsShown = "struct D\nfn (d: own D) drop()\nstruct H\nfn eat(d: D)\nfn boom()\nstruct Big\nfn (b: Big) message() -> string\nfn small(x: int) -> Result[int, Big]\n"

// TestSessionDropsOnce runs sessions in which a later input takes a
// value an earlier one declared, and checks that each value is dropped
// once (#2046). Before, the input that declared a value dropped it when
// the session ended whatever later inputs did with it: a value dropped,
// moved into another or given to a function by a later input was
// dropped twice, the second time freed memory read again.
func TestSessionDropsOnce(t *testing.T) {
	cases := []struct {
		name, in, out, errs string
	}{
		{"a value dropped by a later input", `let a = D{n: 1}
drop(a)
:quit
`, "a: D = D{n: 1}\ndrop 1\n", ""},
		{"a value moved into another by a later input", `let a = D{n: 1}
let h = H{d: a}
:quit
`, "a: D = D{n: 1}\nh: H = H{d: D{n: 1}}\ndrop 1\n", ""},
		{"a value given to a function that takes it", `let a = D{n: 1}
eat(a)
let b = D{n: 2}
:quit
`, "a: D = D{n: 1}\ndrop 1\nb: D = D{n: 2}\ndrop 2\n", ""},
		// let b = a alone dropped once before too: nothing took b, so
		// the input's parameter a was borrowed and b lent from it,
		// passed on borrowed, and only a's input dropped it. A later
		// drop(b) took b and dropped it, and a's input again at the
		// end. Now next takes b, so the input takes a and moves it into
		// b, and b's next drops it unless a later input takes it.
		{"a value moved into a let of a later input", `let a = D{n: 1}
let b = a
:quit
`, "a: D = D{n: 1}\nb: D = D{n: 1}\ndrop 1\n", ""},
		{"a value moved into a let, then dropped", `let a = D{n: 1}
let b = a
drop(b)
let c = D{n: 3}
:quit
`, "a: D = D{n: 1}\nb: D = D{n: 1}\ndrop 1\nc: D = D{n: 3}\ndrop 3\n", ""},
		{"a let mut assigned by a later input", `let mut a = D{n: 1}
a = D{n: 2}
:quit
`, "a: D = D{n: 1}\ndrop 1\ndrop 2\n", ""},
		// :reset is :quit, then a new session: the values still held
		// are dropped last declared first, a taken one not again.
		{"a value taken before :reset", `let a = D{n: 1}
let b = D{n: 2}
let c = D{n: 3}; let d = D{n: 4}
drop(b)
:reset
` + dropper + `let e = D{n: 5}
:quit
`, "a: D = D{n: 1}\nb: D = D{n: 2}\nc: D = D{n: 3}\nd: D = D{n: 4}\ndrop 2\ndrop 4\ndrop 3\ndrop 1\nstruct D\nfn (d: own D) drop()\ne: D = D{n: 5}\ndrop 5\n", ""},
		// A panic ends the host, each input's frame unwinding, the last
		// first: the one that panicked drops k, which it took from a,
		// and b's next drops b; a's next no longer holds a. Before, k
		// was lent from a, and b's input then a's dropped them.
		{"an input that takes a value and panics", `let a = D{n: 1}
let b = D{n: 2}
let k = a; boom()
:quit
`, "a: D = D{n: 1}\nb: D = D{n: 2}\ndrop 1\ndrop 2\n",
			"panic: boom\nthe session restarted: a and b are gone, and :replay runs again the inputs that made them; its declarations are kept\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, errs := runSession(t, dropsDecls+c.in)
			if out != dropsShown+c.out || errs != c.errs {
				t.Errorf("printed\n%s\nand\n%s\nwant\n%s\nand\n%s", out, errs, dropsShown+c.out, c.errs)
			}
		})
	}
}

// TestSessionFailedInputTakes runs inputs that take a value of an
// earlier one and then fail through an error (#2046, the second hole):
// the failing input's function ended the value, as its own parameter,
// and the session, which keeps its values as they were after a failed
// input, handed the freed value on to the next input and dropped it
// again at the end. It is gone from the session now, and an input that
// names it is told so.
func TestSessionFailedInputTakes(t *testing.T) {
	cases := []struct {
		name, in, out, errs string
	}{
		// An input that took a value and failed ended it: its own
		// parameter, dropped as the function returned the error.
		{"an input that takes a value and fails through ? before using it", `let a = D{n: 1}
let z = small(5)?; drop(a)
a
let b = D{n: 2}
:quit
`, "a: D = D{n: 1}\ndrop 1\nb: D = D{n: 2}\ndrop 2\n",
			"error: 5 is too big\n[11]:1:1: this input cannot be run yet: a is gone: input 10 took it and failed, which ended it; compute it again\n"},
		{"an input that gives a value away and then fails through ?", `let a = D{n: 1}
eat(a); let z = small(5)?
let a = D{n: 6}
:quit
`, "a: D = D{n: 1}\ndrop 1\na: D = D{n: 6}\ndrop 6\n", "error: 5 is too big\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, errs := runSession(t, dropsDecls+c.in)
			if out != dropsShown+c.out || errs != c.errs {
				t.Errorf("printed\n%s\nand\n%s\nwant\n%s\nand\n%s", out, errs, dropsShown+c.out, c.errs)
			}
		})
	}
}

// TestSessionNamesTakenValue is what an input that names a value a
// later input dropped or moved is told: the session's own check refuses
// it, as a block refuses a moved local, before and after #2046.
func TestSessionNamesTakenValue(t *testing.T) {
	cases := []struct {
		name, in, out, errs string
	}{
		{"a value dropped by a later input", `let a = D{n: 1}
drop(a)
a
:quit
`, "a: D = D{n: 1}\ndrop 1\n", "[11]:1:1: a was dropped at [10]:1 and cannot be used again; drop(a) ends a there: use it before, or take the drop out and a lives to the end of its scope\n"},
		{"a value moved into another by a later input", `let a = D{n: 1}
let h = H{d: a}
a.n
:quit
`, "a: D = D{n: 1}\nh: H = H{d: D{n: 1}}\ndrop 1\n", "[11]:1:1: a was moved at [10]:1 and cannot be used again; D cannot be copied, so a can be used once: borrow it at [10]:1 instead, or restructure so that the move is its last use\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, errs := runSession(t, dropsDecls+c.in)
			if out != dropsShown+c.out || errs != c.errs {
				t.Errorf("printed\n%s\nand\n%s\nwant\n%s\nand\n%s", out, errs, dropsShown+c.out, c.errs)
			}
		})
	}
}

// TestSessionDropsOnceASan runs under AddressSanitizer, host and inputs
// (#2046): a value dropped by a later input, then by the input that
// declared it at the end, read its shared field after the first drop had
// freed it; a shared cycle was released twice; and a value an input took
// before failing was handed on, freed, to the next input. It builds its
// own host, about 4 s, and is not skipped by -short, so that CI's shares
// run it.
func TestSessionDropsOnceASan(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("AddressSanitizer is run on Linux")
	}
	cc, err := HostCompiler(t.TempDir())
	if err != nil {
		hostUnavailable(t, err)
		return
	}
	cc.Flags = append(cc.Flags, "-fsanitize=address", "-g", "-fno-omit-frame-pointer")
	// Whether this compiler has AddressSanitizer, asked of a unit of its
	// own; then the session's host, whose failure is this program's
	// (#2504: a skip on any error of the host's build read a broken host
	// as a compiler without the sanitizer).
	_, hostErr := cc.Host()
	if asanUnavailable(t, asanProbe(t, cc), hostErr) {
		return
	}
	cases := []struct {
		name, in string
		want     []string // the lines of the program's output, in order
		errs     string
	}{
		{"a value holding a shared one, dropped by a later input", `struct C { n: string }
fn (c: own C) drop() => println(f"drop C {c.n}")
struct R { n: string, h: shared C }
fn (r: own R) drop() => println(f"drop R {r.n} holding {r.h.n}")
let r = R{ n: "session", h: shared C{ n: "inner, a heap string long enough" } }
drop(r)
println("end of inputs")
:quit
`, []string{"drop R session holding inner, a heap string long enough", "drop C inner, a heap string long enough", "end of inputs"}, ""},
		{"a value holding a shared cycle, dropped by a later input", `import "runtime"
struct N { name: string, next: Option[shared N] }
fn (n: own N) drop() => println(f"drop {n.name}")
struct Owner { n: shared N }
fn (o: own Owner) drop() => println(f"drop owner of {o.n.name}")
fn ring(name: string) -> Owner { let h = shared N{ name: name, next: None }; h.next = Some(h.copy()); return Owner{ n: h } }
let base = runtime.live_boxes()
let o = ring("cycle")
drop(o)
runtime.collect_cycles()
runtime.live_boxes() - base
println("end of inputs")
:quit
`, []string{"drop owner of cycle", "drop cycle", "int = 0", "end of inputs"}, ""},
		{"a value taken by an input that failed, named after", `struct R { n: string }
fn (r: own R) drop() => println(f"drop {r.n}")
struct Big { n: int }
fn (b: Big) message() -> string { return f"{b.n} is too big" }
fn small(x: int) -> Result[int, Big] {
    if x > 1 { return Err(Big{n: x}) }
    return Ok(x)
}
let r = R{ n: f"a string made at run time, {40 + 2} bytes and more" }
let z = small(5)?; drop(r)
println(r.n)
println("end of inputs")
:quit
`, []string{"drop a string made at run time, 42 bytes and more", "end of inputs"}, "error: 5 is too big\n[8]:1:9: this input cannot be run yet: r is gone: input 7 took it and failed, which ended it; compute it again\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSession(t)
			s.noFast = true
			dir := t.TempDir()
			out, err := os.Create(filepath.Join(dir, "out"))
			if err != nil {
				t.Fatal(err)
			}
			errs, err := os.Create(filepath.Join(dir, "errs"))
			if err != nil {
				t.Fatal(err)
			}
			s.Start(cc, out, errs)
			Run(s, strings.NewReader(c.in), out, errs, false, nil)
			out.Close()
			errs.Close()
			o, _ := os.ReadFile(out.Name())
			e, _ := os.ReadFile(errs.Name())
			var got []string
			for _, l := range strings.Split(string(o), "\n") {
				if strings.HasPrefix(l, "drop ") || strings.HasPrefix(l, "int = ") || l == "end of inputs" {
					got = append(got, l)
				}
			}
			if string(e) != c.errs || strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("printed\n%s\nwant\n%s\nsession:\n%s\nerrors:\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"), o, e)
			}
		})
	}
}

// TestSessionTakeWithNoHolder runs, through the host, an input written
// by hand whose dx_repl_enter takes a value no waiting input holds: a
// miss that the generator never makes, and that would otherwise be a
// value dropped twice. The host says so and stops.
func TestSessionTakeWithNoHolder(t *testing.T) {
	cc := compiler(t)
	exe, err := cc.Host()
	if err != nil {
		t.Fatal(err)
	}
	so, err := cc.Input("void dx_repl_take(void *p);\nint dx_repl_enter(void **slots) {\n\t(void)slots;\n\tint x = 0;\n\tdx_repl_take(&x);\n\treturn 0;\n}\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	out, err := os.Create(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	errs, err := os.Create(filepath.Join(dir, "errs"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := startHost(exe, out, errs, false)
	if err != nil {
		t.Fatal(err)
	}
	_, res, _ := h.run(so)
	h.quit()
	out.Close()
	errs.Close()
	e, _ := os.ReadFile(errs.Name())
	if res != ended || !strings.Contains(string(e), "deox repl: an input took a value that no earlier input holds; the session stops rather than drop it twice") {
		t.Errorf("the host went on (outcome %d), or said otherwise:\n%s", res, e)
	}
}

// asanProbe compiles and links an empty program with cc's flags, the
// sanitizer's among them: an error says the sanitizer is not here.
func asanProbe(t *testing.T, cc *Compiler) error {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "probe.c")
	if err := os.WriteFile(src, []byte("int main(void) { return 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := append(append(append([]string{}, cc.CC[1:]...), cc.Flags...), "-o", filepath.Join(dir, "probe"), src)
	if out, err := exec.Command(cc.CC[0], args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%v\n%s", err, out)
	}
	return nil
}

// asanUnavailable decides a test that needs AddressSanitizer: a probe
// that does not build skips it, the sanitizer not being here; a host that
// does not build once the probe did fails it. It says whether the test
// goes no further.
func asanUnavailable(t skipper, probeErr, hostErr error) bool {
	t.Helper()
	if probeErr != nil {
		t.Skipf("no AddressSanitizer here: %v", probeErr)
		return true
	}
	if hostErr != nil {
		t.Fatalf("the session's host with AddressSanitizer, which an empty program builds with: %v", hostErr)
		return true
	}
	return false
}
