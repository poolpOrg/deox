// SPEC §2.9: within one call, what borrows from a variable and what
// changes it may not meet, however deep the change is written.
struct Bag {
    items: List[List[int]]
}

fn (b: inout Bag) each_first(f: fn(inout List[int])) {
    if b.items.len() > 0 { f(&b.items[0]) }
}

fn grow(xs: inout List[List[int]]) -> int {
    for _ in 0..100 { xs.push(List[int]()) }
    return 1
}

fn total(row: List[int], extra: int) -> int { return int(row.len()) + extra }

fn bump(x: inout int, f: fn(inout int)) { f(&x) }

fn main() {
    var b = Bag{ items: List[List[int]]() }
    b.items.push(List[int]())
    b.each_first(fn(row) {
        b.items.push(List[int]())  // ERROR "this closure uses b, which the call holds by inout"
    })
    b.each_first(fn(row) {
        row.push(int(b.items.len()))  // ERROR "this closure uses b, which the call holds by inout"
    })
    b.each_first(fn(row) { row.push(1) })

    var n = 1
    bump(&n, fn(x) {
        x += n  // ERROR "this closure uses n, which the call holds by inout"
    })

    var xs = List[List[int]]()
    xs.push(List[int]())
    xs[0].push(grow(&xs))  // ERROR "xs is changed here while another operand of the same call borrows from it"
    print(f"{total(xs[0], grow(&xs))}")  // ERROR "xs is changed here while another operand of the same call borrows from it"
    xs[size(grow(&xs))].push(1)  // ERROR "xs is changed here while the collection being indexed, evaluated before it, still reads from it"

    // The arguments of a call on a plain variable are evaluated before
    // the call: this is fine.
    var ys = List[int]()
    ys.push(1)
    ys.push(ys.pop() or 0)
    ys.push(int(ys.len()))

    // A mutable borrow of an element of a local.
    grow_row(&xs[0])
    xs[0].push(2)
}

fn grow_row(row: inout List[int]) { row.push(1) }
