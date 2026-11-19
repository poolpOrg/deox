// Array literals indexed and sliced directly, next to typed literals
// whose element type starts with a bracket as well.

fn total(xs: []int) -> int {
    var t = 0
    for x in xs { t += x }
    return t
}

fn main() {
    let c = [1, 2, 3][1]
    let d = [7][0]
    let e = [[1, 2], [3, 4]][1][0]
    let f = [[5, 6]][0][1]
    let g = [2][2]int{ [1, 2], [3, 4] }
    let h = [1][]int{ g[1][..] }
    let i = [3]u8{ 1, 2 }
    let j = [9][0] * 2
    let k = [1][2](int, bool){ [(1, true), (2, false)] }
    print(f"{c} {d} {e} {f} {g[1][0]} {h[0].len()} {i[1]} {j} {k[0].len()}")
    print(f"{total([4][..])} {total([1, 2][..])} {total([4][..0])} {total([4, 5, 6][1..])}")
    for x in [5][..] { print(f"{x}") }
    if [1][0] == 1 { print("one") }
    var n = 0
    while [3][0] * n < 6 { n += 1 }
    print(f"{n} {[8][0]} {[0][..0].len()}")
}
