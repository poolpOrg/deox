// An ordered map: sorted keys, logarithmic operations, in-order walks,
// and a long random workload checked for order and size.
fn main() {
    mut m = ordered_map[int, string]()
    for i in [50, 20, 70, 10, 30, 60, 80, 25, 35, 65] { m.insert(i, f"v{i}") }
    m.insert(30, "thirty")
    print(f"{m.len()} {m.get(30) or "none"} {m.get(99) or "none"} {m.contains(65)} {m.first() or "-"} {m.last() or "-"}")
    mut keys = List[int]()
    m.each(fn(k, v) { keys.push(k) })
    mut line = ""
    for k in keys { line = line + f"{k} " }
    print(line)
    mut inrange = ""
    m.each_range(25, 65, fn(k, v) { inrange = inrange + f"{k}:{v} " })
    print(inrange)
    print(f"{m.remove(50) or "none"} {m.remove(10) or "none"} {m.remove(99) or "none"} {m.len()}")
    mut after = ""
    m.each(fn(k, v) { after = after + f"{k} " })
    print(after)
    mut big = ordered_map[int, int]()
    mut seed = 7
    for _ in 0..2000 {
        seed = (seed * 1103515245 + 12345) % 2147483648
        big.insert(seed % 1000, seed)
    }
    mut prev = -1
    mut ordered = true
    mut n = 0
    big.each(fn(k, v) { if k <= prev { ordered = false }; prev = k; n += 1 })
    mut removed = 0
    for k in 0..1000 {
        match big.remove(k * 3) {
            Some(_) => { removed += 1 }
            None    => { }
        }
    }
    mut prev2 = -1
    mut still = true
    mut left = 0
    big.each(fn(k, v) { if k <= prev2 { still = false }; prev2 = k; left += 1 })
    print(f"{n == int(big.len()) + removed} {ordered} {still} {left == int(big.len())}")
}
