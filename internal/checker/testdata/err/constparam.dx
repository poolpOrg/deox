// A constant parameter is a value of its declared type and nothing
// more: not a place, not another type; a type parameter is no value.
fn bad[N: size, T](buf: [N]u8, x: own T) {
    N = 3               // ERROR "cannot assign to N"
    let t = T           // ERROR "T is a type, not a value"
    let s: string = N   // ERROR "cannot use a value of type size as string"
    let n: int = N + 1  // ERROR "cannot use a value of type size as int"
    discard x
}

fn main() { }
