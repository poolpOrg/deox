@test fn list_operations() {
    var xs = List[int]()
    xs.push(3)
    xs.push(1)
    xs.push(2)
    xs.sort(fn(a, b) => a < b)
    assert((xs.get(0) or 0) == 1 && (xs.get(2) or 0) == 3, "sorted")
    assert(xs.contains(2) && !xs.contains(9), "contains")
    assert((xs.pop() or 0) == 3, "pop returns the last")
    assert(xs.remove(0) == 1, "remove shifts")
    assert(xs.len() == 1, "one left")
    xs.clear()
    assert(xs.len() == 0, "cleared")
    let doubled = xs.map(fn(x) => x * 2)
    assert(doubled.len() == 0, "map of empty")
}

@test fn map_operations() {
    var m = Map[string, int]()
    m.insert("a", 1)
    m.insert("b", 2)
    m.insert("a", 3)
    assert((m.get("a") or 0) == 3, "insert replaces")
    assert(m.len() == 2, "two keys")
    assert(m.contains("b") && !m.contains("z"), "contains")
    assert((m.remove("a") or 0) == 3, "remove returns the value")
    assert(!m.contains("a") && m.len() == 1, "removed")
    for i in 0..200 { m.insert(f"k{i}", i) }
    assert(m.keys().len() == 201, "keys after growth")
    for i in 0..200 { assert((m.get(f"k{i}") or -1) == i, "lookup after growth") }
}

@test fn option_and_result() {
    let some = Some(5)
    let none: Option[int] = None
    assert((some or 0) == 5 && (none or 7) == 7, "or on Option")
    let ok: Result[int, string] = Ok(1)
    assert((ok or 0) == 1, "or on Result")
}

struct Keyed {
    k: int
    i: int
}

@test fn sort_large_and_stable() {
    // A hundred thousand pseudo-random values through the run-based
    // merge, then records sorted by key alone must keep their order.
    var xs = List[int]()
    var seed = 7
    for _ in 0..100000 {
        seed = (seed * 1103515245 + 12345) % 2147483648
        xs.push(seed % 1000)
    }
    xs.sort(fn(a, b) => a < b)
    var prev = -1
    var ok = true
    for x in xs { if x < prev { ok = false }; prev = x }
    assert(ok && xs.len() == 100000, "sorted")
    var ps = List[Keyed]()
    for i in 0..5000 { ps.push(Keyed{ k: i % 7, i: i }) }
    ps.sort(fn(a, b) => a.k < b.k)
    var stable = true
    var last_key = -1
    var last_pos = -1
    for p in ps {
        if p.k == last_key && p.i < last_pos { stable = false }
        if p.k < last_key { stable = false }
        last_key = p.k
        last_pos = p.i
    }
    assert(stable, "stable")
}
