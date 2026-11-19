// &xs[a..b] hands an inout slice parameter a view to write through. It
// is a mutable borrow of xs: xs must be the caller's to change, and no
// other operand or live borrow may use it meanwhile.
fn zero(buf: inout []u8) {
    for i in 0..buf.len() { buf[i] = 0 }
}

fn copy_into(dst: inout []u8, src: []u8) {
    for i in 0..dst.len() { dst[i] = src[i] }
}

fn set(dst: inout []u8, v: u8) {
    for i in 0..dst.len() { dst[i] = v }
}

fn two(a: inout []u8, b: inout []u8) {
    a[0] = 1
    b[0] = 2
}

fn borrowed(xs: []u8, l: List[u8]) {
    zero(&xs[..])  // ERROR "cannot borrow xs mutably"
    zero(&l[..])   // ERROR "cannot borrow l mutably"
}

fn main() {
    let fixed = [4]u8{ 1, 2, 3, 4 }
    zero(&fixed[..])  // ERROR "cannot borrow fixed mutably: it is immutable; declare it with var"
    var a = [8]u8{ 1, 2, 3 }
    zero(&a)                    // ERROR "cannot pass &a of type [8]u8 as inout []u8; pass a view of it, &a[..]"
    copy_into(&a[..4], a[4..])  // ERROR "a is borrowed mutably and used again in the same call"
    two(&a[..4], &a[4..])       // ERROR "a is borrowed mutably and used again in the same call"
    if a[0] == 0 {
        let view = a[2..]
        zero(&a[..2])  // ERROR "cannot borrow mutably a while view borrows from it"
        print(f"{view[0]}")
    }
    // Allowed: an array of numbers may be changed by a loop over it.
    for x in a {
        zero(&a[..])
        print(f"{x}")
    }
    // Allowed: a number is read first, another array is another place.
    var b = [4]u8{}
    set(&a[..], a[0])
    copy_into(&a[..4], b)
    two(&a[..], &b[..])
    borrowed(a, List())
}
