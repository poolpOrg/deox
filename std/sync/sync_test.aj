fn count_up(m: own Mutex[int], w: own WaitGroup) {
    for _ in 0..1000 {
        m.lock(fn(v) { v += 1 })
    }
    w.done()
}

@test fn mutex_serialises_tasks() {
    let m = mutex(0)
    let w = wait_group()
    w.add(8)
    for _ in 0..8 {
        spawn count_up(m.copy(), w.copy())
    }
    w.wait()
    assert(m.get(fn(v) => v) == 8000, f"count {m.get(fn(v) => v)}")
    let old = m.swap(1)
    assert(old == 8000 && m.get(fn(v) => v) == 1, "swap")
}

@test fn mutex_holds_collections() {
    let names = mutex(List[string]())
    names.lock(fn(l) { l.push("a") })
    names.lock(fn(l) { l.push("b") })
    assert(names.get(fn(l) => l.len()) == 2, "two names")
    let joined = names.get(fn(l) => (l.get(0) or "") + (l.get(1) or ""))
    assert(joined == "ab", joined)
}

fn bump(a: own AtomicInt, w: own WaitGroup) {
    for _ in 0..1000 { a.add(1) }
    w.done()
}

@test fn atomics_count_across_tasks() {
    let a = atomic(0)
    let w = wait_group()
    w.add(8)
    for _ in 0..8 {
        spawn bump(a.copy(), w.copy())
    }
    w.wait()
    assert(a.load() == 8000, f"count {a.load()}")
    assert(a.compare_swap(8000, 1) && !a.compare_swap(8000, 2) && a.load() == 1, "compare and swap")
    a.store(5)
    assert(a.add(-2) == 3, "add returns the new value")
}

@test fn wait_group_with_nothing_outstanding() {
    let w = wait_group()
    w.wait()
    w.add(1)
    w.done()
    w.wait()
}
