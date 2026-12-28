package repl

import (
	"strings"
	"testing"
)

// TestHandleAcrossInputs keeps an ffi.Handle made in one input and finds
// its value in later ones (#2074). Each input's unit had a copy of
// std/ffi's table of its own, so the next input's get found no handle 1,
// panicked and restarted the session; the table is the runtime's now,
// one for the host. What is left at the end is c's count of the first
// value: the table let both go.
func TestHandleAcrossInputs(t *testing.T) {
	in := `import "runtime"
import "ffi"
struct Counter { n: int }
let base = runtime.live_boxes()
let h = ffi.Handle[Counter].new(shared Counter{ n: 3 })
let c = ffi.Handle[Counter].get(h.ptr()); c.n += 1
ffi.Handle[Counter].get(h.ptr()).n
let k = ffi.Handle[Counter].new(shared Counter{ n: 9 })
ffi.Handle[Counter].get(k.ptr()).n
ffi.Handle[Counter].from_ptr(h.ptr()).release()
k.release()
runtime.live_boxes() - base
`
	out, errs := runSession(t, in)
	want := "struct Counter\nbase: int = 0\nh: ffi.Handle[Counter] = Handle{id: 1}\nc: shared Counter = Counter{n: 4}\nint = 4\nk: ffi.Handle[Counter] = Handle{id: 2}\nint = 9\nint = 1\n"
	if out != want || errs != "" {
		t.Errorf("printed\n%s\nand\n%s\nwant\n%s", out, errs, want)
	}
}

// TestTapesAcrossInputs makes a gradient tape in each of two inputs and
// gives the second a Var of the first (#2075). Each input's unit had a
// copy of std/tensor/grad's counter, so both tapes were number 1: the
// check that refuses a Var of another tape passed, the second tape read
// its own node 0 for it, and the gradient came out wrong with no error.
// The tapes' numbers are the runtime's now, and the check panics.
func TestTapesAcrossInputs(t *testing.T) {
	in := `import "tensor"
import "tensor/grad"
let mut g1 = grad.host[float]()
let x = g1.param(tensor.from[float]([1.0, 2.0], [2]))
let mut g2 = grad.host[float]()
let y = g2.param(tensor.from[float]([10.0, 20.0], [2]))
g2.value(x)
`
	out, errs := runSession(t, in)
	if !strings.Contains(errs, "panic: value of a Var of another tape: each tape's operations take the Vars it made") || strings.Contains(out, "[10 20]") {
		t.Errorf("printed\n%s\nand\n%s\nwant the other tape's panic", out, errs)
	}
}
