// xs[a..=b] ends after b, and there is nothing after the largest size:
// the bound traps like any other arithmetic, in both backends, where
// it once wrapped to an empty slice in one of them.
fn upto(xs: []int, b: size) -> size {
    return xs[0..=b].len()
}

fn main() {
    let xs = [1, 2, 3]
    print(f"{upto(xs, 0)} {upto(xs, 2)}")
    let s = "hello"
    let b = size.max
    print(f"{s[1..=3]}")
    print(f"{upto(xs, b)}")
    print("not reached")
}
