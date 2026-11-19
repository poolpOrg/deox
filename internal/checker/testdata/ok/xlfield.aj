// An inout method on a field of the object behind a ref mut handle
// holds the object for the call (SPEC §2.9): a closure that changes
// the object through the handle meanwhile traps instead of pulling
// the list out from under the sort.
struct Bag {
    xs: List[int]
    n: int
}

fn (b: inout Bag) next() -> int {
    b.n += 1
    return b.n
}

fn main() {
    let h = ref mut Bag{ xs: List[int](), n: 10 }
    h.xs.push(3)
    h.xs.push(1)
    // An argument is evaluated before the hold, so it may use the handle.
    h.xs.push(h.next())
    h.xs.sort(fn(a, b) => a < b)
    print(f"{h.xs[0]} {h.xs[1]} {h.xs[2]} {h.n}")
    let other = h.copy()
    h.xs.sort(fn(a, b) {
        for i in 0..1000 { other.xs.push(i) }
        return a < b
    })
    print("not reached")
}
