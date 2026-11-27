// A type with a destructor is an owner even when it is made of
// scalars: it moves, and it cannot be copied, since a copy would
// release the same resource a second time.
import "ffi"

extern "c" fn malloc(n: size) -> *ffi.c_void
extern "c" fn free(p: *ffi.c_void)

struct Block {
    p: *ffi.c_void
}

fn (b: own Block) drop() {
    unsafe { free(b.p) }
}

struct Plain {
    p: *ffi.c_void
}

struct Named {
    name: string
}

fn (n: own Named) drop() { }

fn twice[T: copyable](x: T) -> (T, T) {
    return (x.copy(), x.copy())
}

fn main() {
    unsafe {
        let a = Block{ p: malloc(8) }
        let b = a
        let c = a                                   // ERROR "was moved at line 34"
        let d = b.copy()                            // ERROR "Block cannot be copied"
        let e = twice(b)                            // ERROR "Block does not satisfy copyable"
        // Without a destructor the same struct is a scalar like its field.
        let p = Plain{ p: nil }
        let q = p
        let r = p
        let n = Named{ name: "n" }
        let m = n.copy()                            // ERROR "Named cannot be copied"
    }
}
