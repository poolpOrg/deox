import "ffi"

extern "c" fn getpid() -> ffi.c_int
struct Pair { a: ffi.c_int, b: ffi.c_int }

fn main() {
    let pid = getpid()                              // ERROR "needs an unsafe block"
    let x: ffi.c_int = 1
    mut p = Pair{ a: ffi.c_int(1), b: ffi.c_int(2) }
    let q = &p                                      // ERROR "& is only used"
    unsafe {
        let r = &p
        let a = r.a
        let plain: int = a                          // ERROR "cannot use a value of type ffi.c_int as int"
        let np = nil                                // ERROR "nil has no type here"
    }
}

fn takes_owned(s: own string) -> ffi.c_int { return ffi.c_int(0) }
fn (p: Pair) method(x: *ffi.c_void) -> ffi.c_int { return p.a }
extern "c" fn register(cb: extern "c" fn(*ffi.c_void) -> ffi.c_int)

fn callbacks() {
    unsafe {
        register(takes_owned)                       // ERROR "C's representation"
        let f = fn(x: *ffi.c_void) -> ffi.c_int { return ffi.c_int(1) }
        register(f)                                 // ERROR "-> ffi.c_int as extern"
    }
    let cb: extern "c" fn(*ffi.c_void) -> ffi.c_int = fine
    discard cb(nil)                                 // ERROR "needs an unsafe block" // ERROR "nil exists only"
}

fn fine(x: *ffi.c_void) -> ffi.c_int { return ffi.c_int(1) }

fn plain(a: ffi.c_int, ...) { }                     // ERROR "only an extern"
extern "c" fn bare(...) -> ffi.c_int                // ERROR "at least one fixed parameter"
extern "c" fn printf(fmt: *ffi.c_char, ...) -> ffi.c_int

fn variadic() {
    let s = "x"
    mut n: ffi.c_int = 1
    unsafe {
        let f = ffi.to_cstring("%s")
        discard printf(f.ptr(), s)                  // ERROR "C's representation"
        discard printf(f.ptr(), &n)                 // ERROR "take the pointer into a variable first"
        discard getpid(ffi.c_int(1))                // ERROR "too many arguments"
    }
}
