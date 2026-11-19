// An assignment evaluates its right side before it locates its target,
// so a right side that grows the list the target lives in is safe, and
// an index is evaluated once.
struct Table {
    rows: List[string]
    calls: int
}

fn (t: inout Table) grow() -> string {
    for i in 0..1000 { t.rows.push(f"filler {i}") }
    return "grown"
}

fn (t: inout Table) next() -> size {
    t.calls += 1
    return size(t.calls)
}

fn more(xs: inout List[int]) -> int {
    for i in 0..1000 { xs.push(i) }
    return 5
}

fn main() {
    var t = Table{ rows: List[string](), calls: 0 }
    t.rows.push("zero")
    t.rows[0] = t.grow()
    print(f"{t.rows[0]} {t.rows.len()}")

    var xs = List[int]()
    xs.push(1)
    xs[0] += more(&xs)
    print(f"{xs[0]} {xs.len()}")

    var counts = List[int]()
    for _ in 0..4 { counts.push(0) }
    counts[t.next()] += 10
    counts[t.next()] = 7
    print(f"{counts[0]} {counts[1]} {counts[2]} {counts[3]} {t.calls}")
}
