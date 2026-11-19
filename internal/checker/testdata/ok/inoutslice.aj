// &xs[a..b] hands an inout slice parameter a view of the caller's own
// storage to write through: of an array, a List, a field, another
// slice, or what lies behind a ref mut handle.
fn zero(buf: inout []u8) {
    for i in 0..buf.len() { buf[i] = 0 }
}

fn fill(buf: inout []u8, v: u8) -> size {
    for i in 0..buf.len() { buf[i] = v }
    return buf.len()
}

fn skip(buf: inout []u8) {
    buf = buf[1..]
}

struct S {
    data: [4]u8
    list: List[u8]
}

fn sum(xs: []u8) -> int {
    var n = 0
    for x in xs { n += int(x) }
    return n
}

fn main() {
    var a = [8]u8{ 1, 2, 3 }
    zero(&a[..])
    discard fill(&a[2..4], 7)
    print(f"{a[0]} {a[2]} {a[3]} {a[4]}")
    var l = List[u8]()
    for i in 0..6 { l.push(u8(i)) }
    discard fill(&l[1..3], 9)
    print(f"{sum(l)}")
    var s = S{ data: [1, 2, 3, 4], list: List() }
    s.list.push(5)
    discard fill(&s.data[..2], 8)
    discard fill(&s.list[..], 6)
    print(f"{sum(s.data)} {sum(s.list)}")
    var v = a[..]
    skip(&v)
    discard fill(&v, 1)
    discard fill(&v[5..], 2)
    print(f"{sum(a)} {v.len()}")
    let h = ref mut S{ data: [1, 1, 1, 1], list: List() }
    discard fill(&h.data[1..], 3)
    print(f"{sum(h.data)}")
}
