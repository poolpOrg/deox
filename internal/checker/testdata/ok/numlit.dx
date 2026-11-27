fn sum(xs: []f64) -> f64 {
    mut t = 0.0
    for x in xs { t += x }
    return t
}

fn bytes_of(xs: []u8) -> int {
    mut t = 0
    for x in xs { t += int(x) }
    return t
}

fn main() {
    let a = [1, 2.5]
    let b = [1, 2, 3.0, -4]
    let c = [2.5, 1]
    let d = [1, 2]
    let small: u8 = 7
    let e = [1, small, 255]
    let f = [1 + 1, 0.5 * 3]
    print(f"{a[0]} {a[1]} {sum(a)} {sum(b)} {sum(c)} {d[0] + d[1]} {bytes_of(e)} {f[0]} {f[1]}")
    let g = if a[0] > 0.0 { [1, 2] } else { [0.5, 0.25] }
    print(f"{g[0]} {g[1]} {[1, 2.5] == a}")
}
