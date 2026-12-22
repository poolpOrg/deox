package repl

import "testing"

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
