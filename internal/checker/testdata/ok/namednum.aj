// A named number with its own equals() and compare(): the operators go
// through them, as they do for a named string.
type Mod3 = int

fn (a: Mod3) equals(b: Mod3) -> bool {
    return int(a) % 3 == int(b) % 3
}

fn (a: Mod3) hash() -> u64 {
    return u64(int(a) % 3)
}

// Ordered backwards, so that the method is seen to decide.
type Desc = u8

fn (a: Desc) compare(b: Desc) -> int {
    return int(u8(b)) - int(u8(a))
}

// Without a method the number itself is compared.
type Plain = i32

struct Cell {
    m: Mod3
    tag: string
}

fn same[T: equatable](a: T, b: T) -> bool {
    return a == b
}

fn least[T: ordered + copyable](a: T, b: T) -> T {
    if a < b { return a.copy() }
    return b.copy()
}

fn main() {
    let a = Mod3(1)
    let b = Mod3(4)
    let c = Mod3(5)
    print(f"{a == b} {a != b} {a == c} {a.equals(b)} {a == 7} {same(a, b)} {same(a, c)}")

    let x = Desc(1)
    let y = Desc(9)
    print(f"{x < y} {x > y} {y <= x} {x >= x} {u8(least(x, y))}")

    let p = Plain(3)
    print(f"{p == 3} {p < 4} {same(p, Plain(6))}")

    print(f"{Cell{ m: 2, tag: "t" } == Cell{ m: 8, tag: "t" }} {[a, b] == [b, c]} {(a, 1) == (b, 1)}")
    var seen = Map[Mod3, string]()
    seen[a] = "one"
    var ds = List[Desc]()
    ds.push(3)
    ds.push(7)
    ds.push(5)
    ds.sort(fn(l, r) => l < r)
    print(f"{seen.contains(b)} {seen.contains(c)} {u8(ds[0])} {u8(ds[2])}")
}
