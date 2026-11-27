// Where a type is written only a type can stand, so a function or a
// variable of the same name does not hide it there (SPEC §8): a
// package may offer `fn u64() -> u64` beside the type it returns.
struct Pair {
    lo: u64
    hi: u64
}

fn u64() -> u64 { return 7 }

fn string(n: u64) -> string { return f"<{n}>" }

fn total(xs: List[u64]) -> u64 {
    mut sum: u64 = 0
    for x in xs { sum += x }
    return sum
}

fn widen(n: u32) -> u64 {
    let wide: u64 = 0
    return wide + u64() + 1
}

fn main() {
    let bool = 3  // a local named like a type: bool the type is still written below
    let yes: bool = bool > 2
    let p = Pair{ lo: u64(), hi: widen(1) }
    let name: string = string(p.lo)
    mut xs = List[u64]()
    xs.push(p.lo)
    xs.push(p.hi)
    print(f"{name} {total(xs)} {p.hi} {yes}")
}
