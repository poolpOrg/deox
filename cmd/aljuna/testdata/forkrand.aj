// A process forks with random bytes waiting in its thread's page
// (std/rand), and parent and child each draw sixteen more.
import "ffi"
import "rand"

extern "c" fn fork() -> ffi.c_int
extern "c" fn _exit(code: ffi.c_int)
extern "c" fn waitpid(pid: ffi.c_int, status: *mut ffi.c_int, options: ffi.c_int) -> ffi.c_int

fn main() {
    // The page is filled by the first draw and has about a thousand
    // bytes left.
    let before = rand.hex(8)
    var pid = 0
    unsafe { pid = int(fork()) }
    if pid == 0 {
        print("child " + rand.hex(16))
        unsafe { _exit(ffi.c_int(0)) }
    }
    var status = ffi.c_int(0)
    unsafe { discard waitpid(ffi.c_int(pid), &status, ffi.c_int(0)) }
    print("parent " + rand.hex(16))
    print(f"before {before.len()}")
}
