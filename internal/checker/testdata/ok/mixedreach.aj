// A borrow joined with a value made in the other branch lives to the
// end of the statement. Within the statement it may be reached into;
// what must outlive the statement is copied, or is a number.
struct P {
    name: string
    items: List[string]
}

fn strs(n: int) -> List[string] {
    var xs = List[string]()
    for i in 0..n { xs.push(f"made-{n}-{i}") }
    return xs
}

fn mk(n: int) -> P { return P{ name: f"p{n}", items: strs(n) } }

fn first(xs: List[string]) -> borrow string { return xs[0] }

fn reach(xs: List[string], p: P, c: bool) {
    print((if c { xs } else { strs(3) })[0])
    print(first(if c { xs } else { strs(4) }))
    let n = (if c { p } else { mk(3) }).items.len()
    let name = (if c { p } else { mk(5) }).name.copy()
    let last = (if c { xs } else { strs(3) })[1..][0].copy()
    let both = if c { xs[0] } else { xs[1] }  // two borrows of one source: no temporary
    print(f"{n} {name} {last} {both}")
}

fn main() {
    let xs = strs(2)
    let p = mk(2)
    reach(xs, p, false)
    reach(xs, p, true)
}
