// A borrow joined with a value made in the other branch lives to the
// end of the statement, and so does whatever is reached inside it: a
// field, an element, a slice, a borrowed result.
struct P {
    name: string
    items: List[string]
}

fn strs(n: int) -> List[string] {
    var xs = List[string]()
    for i in 0..n { xs.push(f"s{i}") }
    return xs
}

fn mk(n: int) -> P { return P{ name: f"p{n}", items: strs(n) } }

fn first(xs: List[string]) -> borrow string { return xs[0] }

fn reach(xs: List[string], p: P, c: bool) {
    let whole = if c { xs } else { strs(3) }                 // ERROR "one branch yields a borrow and another a new value"
    let a = (if c { xs } else { strs(3) })[0]                // ERROR "this borrows a temporary"
    let b = (if c { p } else { mk(3) }).name                 // ERROR "this borrows a temporary"
    let d = first(if c { xs } else { strs(3) })              // ERROR "this borrows a temporary"
    let e = (if c { p } else { mk(3) }).items[1]             // ERROR "this borrows a temporary"
    let f = (if c { xs } else { strs(3) })[1..]              // ERROR "this borrows a temporary"
    let g = (if c { xs } else { strs(3) }).get(0) or return  // ERROR "this borrows a temporary"
    let h = match c {                                        // ERROR "this borrows a temporary"
        true  => p
        false => mk(3)
    }.items
    print(f"{whole.len()} {a} {b} {d} {e} {f.len()} {g} {h.len()}")
}

fn main() {
    let xs = strs(2)
    let p = mk(2)
    reach(xs, p, false)
}
