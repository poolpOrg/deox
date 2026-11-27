// A callback from C runs on the task's stack but holds the thread's
// stack underneath it, so it cannot park: sleeping inside one is a
// panic, not a hang or a corrupted stack.
import "ffi"
import "time"

fn cmp(a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int {
    time.sleep(time.millisecond)
    return ffi.c_int(0)
}

extern "c" fn qsort(base: *ffi.c_void, n: size, width: size, cmp: extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int)

fn main() {
    mut xs: [3]ffi.c_int = [3, 1, 2]
    print("sorting")
    unsafe { qsort(ffi.as_void[ffi.c_int](&xs[0]), 3, 4, cmp) }
    print("unreachable")
}
