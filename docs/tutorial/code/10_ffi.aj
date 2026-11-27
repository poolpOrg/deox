import "ffi"
link "m"

extern "c" fn hypot(x: f64, y: f64) -> f64
extern "c" fn strlen(s: *ffi.c_char) -> ffi.c_size_t
extern "c" fn toupper(c: ffi.c_int) -> ffi.c_int
extern "c" fn getenv(name: *ffi.c_char) -> *ffi.c_char
extern "c" fn qsort(base: *ffi.c_void, n: size, width: size, cmp: extern "c" fn(*ffi.c_void, *ffi.c_void) -> ffi.c_int)

// A struct with C's layout, for a C function that returns one by value.
@c struct Div {
    quot: ffi.c_int
    rem: ffi.c_int
}

extern "c" fn div(a: ffi.c_int, b: ffi.c_int) -> Div

// C calls this back: its parameters and result have C's representation.
fn descending(a: *ffi.c_void, b: *ffi.c_void) -> ffi.c_int {
    unsafe {
        let x = *ffi.as_ptr[ffi.c_int](a)
        let y = *ffi.as_ptr[ffi.c_int](b)
        if x < y { return 1 }
        if x > y { return -1 }
        return 0
    }
}

// The safe face of an unsafe call: callers of env never see a pointer.
fn env(name: string) -> Option[string] {
    let cname = ffi.to_cstring(name)
    unsafe {
        let p = getenv(cname.ptr())
        if p == nil { return None }
        return Some(ffi.from_cstring(p))
    }
}

fn main() {
    unsafe {
        print(f"hypot(3, 4) = {hypot(3.0, 4.0)}")

        let text = ffi.to_cstring("hello")  // owned, NUL-terminated
        print(f"strlen = {strlen(text.ptr())}")
        print(f"toupper('a') = {toupper(97)}")

        let d = div(17, 5)
        print(f"17 / 5 = {d.quot} remainder {d.rem}")

        mut xs: [5]ffi.c_int = [3, 1, 4, 1, 5]  // a literal adapts to the named type
        qsort(ffi.as_void[ffi.c_int](&xs[0]), 5, 4, descending)
        print(f"sorted by C: {xs[0]} {xs[1]} {xs[2]} {xs[3]} {xs[4]}")
    }
    print(f"NO_SUCH_VARIABLE is set: {if let Some(_) = env("NO_SUCH_VARIABLE") { "yes" } else { "no" }}")
}
