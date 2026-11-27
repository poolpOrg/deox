// C calling back into aljunalang: qsort with a comparator written here.
// A top-level function whose types all have C's representation converts
// to an extern "c" fn pointer; C's untyped pointers are cast with
// ffi.as_ptr and ffi.as_void inside unsafe.
import "ffi"

mut comparisons = 0

// The callback runs on the task's stack even though qsort called it on
// the thread's; the call to abs inside it goes back to the thread's.
fn by_value(a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int {
    comparisons += 1
    unsafe {
        let x = *ffi.as_ptr[ffi.c_int](a)
        let y = *ffi.as_ptr[ffi.c_int](b)
        if abs(x - y) == ffi.c_int(0) { return ffi.c_int(0) }
        if x < y { return ffi.c_int(-1) }
        return ffi.c_int(1)
    }
}

extern "c" fn abs(x: ffi.c_int) -> ffi.c_int
extern "c" fn qsort(base: *ffi.c_void, n: size, width: size, cmp: extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int)

fn apply(cb: extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int, a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int {
    unsafe { return cb(a, b) }
}

fn main() {
    mut xs: [5]ffi.c_int = [5, 3, 9, 1, 7]
    unsafe {
        qsort(ffi.as_void[ffi.c_int](&xs[0]), 5, 4, by_value)
        let first = ffi.as_void[ffi.c_int](&xs[0])
        let second = ffi.as_void[ffi.c_int](&xs[1])
        let order = apply(by_value, first, second)
        print(f"{xs[0]} {xs[1]} {xs[2]} {xs[3]} {xs[4]} {comparisons > 0} {order}")
    }
}
