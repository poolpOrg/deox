// A slice parameter is a borrowed parameter: a borrowed result may
// derive from it, and from nothing else.

fn first(xs: []string) -> borrow string {
    return xs[0]
}

fn tail(xs: []string) -> borrow []string {
    return xs[1..]
}

fn made(xs: []string) -> borrow string {
    let own_one = ["mine"]
    return own_one[0]  // ERROR "a borrowed result must derive from parameter xs, and this derives from own_one"
}

fn made_slice(xs: []string) -> borrow []string {
    let own_one = ["mine"]
    return own_one[..]  // ERROR "a borrowed result must derive from parameter xs, and this derives from own_one"
}

fn other(a: []string, b: []string) -> borrow string from b {
    return a[0]  // ERROR "a borrowed result must derive from parameter b, and this derives from a"
}

fn other_slice(a: []string, b: []string) -> borrow []string from b {
    return a  // ERROR "a borrowed result must derive from parameter b, and this derives from a"
}

fn which(a: []string, b: []string) -> borrow string {  // ERROR "which returns a borrow and has several borrowed parameters; say which with 'from a' or 'from b'"
    return a[0]
}

// A slice held in a local borrows what it was given: returned, it
// derives from that, the parameter or something else.
fn held(xs: []string) -> borrow []string {
    let rest = xs[1..]
    return rest
}

fn held_other(xs: []string, ys: List[string]) -> borrow []string from xs {
    var rest = xs[1..]
    rest = ys[..]
    return rest  // ERROR "a borrowed result must derive from parameter xs, and this derives from what rest borrows, which is not that parameter alone"
}

fn fresh() -> List[string] {
    return List[string]()
}

fn main() {
    var list = List[string]()
    list.push("x")
    let f = first(list)
    list.push("y")  // ERROR "cannot call push on list while f borrows from it"
    print(f)
    let g = first(fresh())  // ERROR "this borrows a temporary that is destroyed at the end of the statement"
    print(g)
    print(first(tail(list)))
}
