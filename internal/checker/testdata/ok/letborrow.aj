// A let that destructures a borrowed tuple and binds only its trivial
// elements: the checker accepts it, and the C backend drops the
// element under `_`, which the caller still owns.
fn first(pair: (int, List[int])) -> int {
    let (n, _) = pair
    return n
}

fn main() {
    mut xs = List[int]()
    xs.push(7)
    let pair = (1, xs)
    print(f"{first(pair)}")
    print(f"{first(pair)}")
    let (_, ys) = pair
    print(f"{ys.len()}")
}
