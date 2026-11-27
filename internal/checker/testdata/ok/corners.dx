// Corners the LLVM backend refused at first: rune literals and their
// formatting, indexing a slice, variables declared before their value,
// and integer literals wider than 64 bits.
fn total(xs: []int) -> int {
    mut t = 0
    for x in xs { t += x }
    return t + int(xs.len()) + xs[0]
}

fn main() {
    let c = 'a'
    let d: rune = 'é'
    let e = '\n'
    mut n = 0
    if c == 'a' { n += 1 }
    if d > c { n += 1 }
    let s = f"{c}{d}{e}"
    print(f"{c} {d} {c == 'a'} {n} {s.len()}")

    mut arr: [4]int = [1, 2, 3, 4]
    mut l = List[int]()
    l.push(5)
    l.push(6)
    print(f"{total(arr[..])} {total(l[..])} {total(arr[1..3])}")
    let whole = arr[..]
    let tail = whole[1..]
    print(f"{tail.len()} {tail[0]}")

    mut x: int
    mut text: string
    mut items: List[int]
    x = 3
    text = "later"
    items = List[int]()
    items.push(x)
    print(f"{x} {text} {items.len()}")

    let big: u128 = 340282366920938463463374607431768211455
    let neg: i128 = -170141183460469231731687303715884105727
    let hex: u64 = 0xFFFF_FFFF_FFFF_FFFF
    let oct = 0o777
    let bin = 0b1010
    let wide: u128 = 0x1_0000_0000_0000_0000
    let folded: i128 = -(170141183460469231731687303715884105727 - 1)
    let product: u128 = 18446744073709551616 * 3
    print(f"{big} {neg} {hex} {oct} {bin} {wide} {big - 1} {wide / 2} {folded} {product}")
}
