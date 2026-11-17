import "ffi"

extern "c" fn getpid() -> ffi.c_int
struct Pair { a: ffi.c_int, b: ffi.c_int }

fn main() {
    let pid = getpid()                              // ERROR "needs an unsafe block"
    let x: ffi.c_int = 1
    var p = Pair{ a: ffi.c_int(1), b: ffi.c_int(2) }
    let q = &p                                      // ERROR "& is only used"
    unsafe {
        let r = &p
        let a = r.a
        let plain: int = a                          // ERROR "cannot use a value of type ffi.c_int as int"
        let np = nil                                // ERROR "nil has no type here"
    }
}
