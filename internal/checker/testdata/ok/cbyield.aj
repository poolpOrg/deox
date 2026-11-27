// A callback from C cannot leave its task's stack, since C's frames
// lie under it: a sleep of no time, which only offers the processor
// to other tasks, offers nothing there and returns. Run with one
// worker, so that the task spawned before the sort runs only when
// main lets it: not inside the callbacks, then at the wait.
import "ffi"
import "sync"
import "time"

mut ran: int = 0
mut inside: int = 0

fn cmp(a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int {
    time.sleep(0 * time.millisecond)
    inside += ran
    mut x: ffi.c_int = 0
    mut y: ffi.c_int = 0
    unsafe {
        x = *ffi.as_ptr[ffi.c_int](a)
        y = *ffi.as_ptr[ffi.c_int](b)
    }
    if x < y { return ffi.c_int(-1) }
    if x > y { return ffi.c_int(1) }
    return ffi.c_int(0)
}

extern "c" fn qsort(base: *ffi.c_void, n: size, width: size, cmp: extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int)

fn mark(done: own sync.WaitGroup) {
    ran = 1
    done.done()
}

fn main() {
    let done = sync.wait_group()
    done.add(1)
    spawn mark(done.copy())
    mut xs: [8]ffi.c_int = [3, 1, 2, 8, 5, 7, 4, 6]
    unsafe { qsort(ffi.as_void[ffi.c_int](&xs[0]), 8, 4, cmp) }
    print(f"inside the callbacks: {inside}")
    done.wait()
    print(f"after the wait: {ran}")
    print(f"{int(xs[0])} {int(xs[1])} {int(xs[6])} {int(xs[7])}")
}
