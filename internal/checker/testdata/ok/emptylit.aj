fn total(xs: []int) -> int {
    var n = 0
    for x in xs { n += x }
    return n
}

fn join(parts: []string, sep: string) -> string {
    var out = ""
    for p in parts {
        if out.len() > 0 { out = out + sep }
        out = out + p
    }
    return out
}

fn count[T](xs: []T) -> size {
    return xs.len()
}

struct Holder {
    none: [0]u8
    n: int
}

fn empty() -> [0]string {
    return []
}

fn main() {
    let e: [0]int = []
    var v: [0]int = [0]int{}
    v = []
    let h = Holder{ none: [], n: 2 }
    print(f"{e.len()} {v.len()} {total(e)} {total([])} {total([1, 2])} {h.none.len()} {h.n}")
    print(f"[{join([], ", ")}] [{join(["a", "b"], ", ")}] {count[u8]([])} {empty().len()}")
    let pick: [0]int = if h.n > 5 { e } else { [] }
    print(f"{pick.len()}")
    for x in e { print(f"{x}") }
}
