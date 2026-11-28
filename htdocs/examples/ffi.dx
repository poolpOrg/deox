// Calling C: libm, libc, a struct returned by value, a struct passed by
// pointer, C strings, and a variadic function. Every foreign call sits
// in an unsafe block.
import "ffi"
link "m"

extern "c" fn cos(x: f64) -> f64
extern "c" fn strlen(s: *ffi.c_char) -> ffi.c_size_t
extern "c" fn getpid() -> ffi.c_int
extern "c" fn malloc(n: size) -> *ffi.c_void
extern "c" fn free(p: *ffi.c_void)
extern "c" fn memset(p: *ffi.c_void, c: ffi.c_int, n: size) -> *ffi.c_void
extern "c" fn div(a: ffi.c_int, b: ffi.c_int) -> Div
extern "c" fn gettimeofday(tv: *mut Timeval, tz: *ffi.c_void) -> ffi.c_int
extern "c" fn snprintf(buf: *mut ffi.c_char, n: size, fmt: *ffi.c_char, ...) -> ffi.c_int

@c struct Div {
    quot: ffi.c_int
    rem: ffi.c_int
}
@c struct Timeval {
    sec: ffi.c_long
    usec: ffi.c_suseconds_t
}

fn main() {
    unsafe {
        let c = cos(0.0)
        let cs = ffi.to_cstring("hello")
        let n = strlen(cs.ptr())
        let d = div(ffi.c_int(17), ffi.c_int(5))
        let p = malloc(16)
        discard memset(p, ffi.c_int(0), 16)
        free(p)
        let back = ffi.from_cstring(cs.ptr())
        mut tv = Timeval{ sec: ffi.c_long(0), usec: ffi.c_suseconds_t(0) }
        let rc = gettimeofday(&tv, nil)
        let recent = tv.sec > ffi.c_long(1700000000)
        // The variadic part takes values with C's representation, each
        // with its own type: an int is C's long long, so %lld; an
        // untyped float is f64, C's double.
        let buf = ffi.as_ptr[ffi.c_char](malloc(64))
        let fmt = ffi.to_cstring("%s=%d %.1f %lld")
        let len = snprintf(buf, 64, fmt.ptr(), cs.ptr(), ffi.c_int(42), 2.5, 1 << 40)
        let formatted = ffi.from_cstring(buf)
        free(ffi.as_void[ffi.c_char](buf))
        print(f"{c} {n} {d.quot} {d.rem} {back} {getpid() > ffi.c_int(0)} {rc} {recent} {formatted} {len}")
    }
}
