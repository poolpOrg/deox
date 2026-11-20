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

fn set_up(o: own Once, runs: own AtomicInt, seen: own AtomicInt, w: own WaitGroup) {
    for _ in 0..100 {
        o.run(fn() {
            // Long enough for the other tasks to arrive while it runs.
            for _ in 0..1000 { discard runs.load() }
            discard runs.add(1)
        })
        // Whoever returns from run finds the work done.
        if runs.load() == 1 { discard seen.add(1) }
    }
    w.done()
}

@test fn once_runs_once() {
    let o = once()
    let runs = atomic(0)
    let seen = atomic(0)
    let w = wait_group()
    w.add(16)
    for _ in 0..16 { spawn set_up(o.copy(), runs.copy(), seen.copy(), w.copy()) }
    w.wait()
    assert(runs.load() == 1, f"ran {runs.load()} times")
    assert(seen.load() == 1600, f"{seen.load()} of 1600 calls returned after it had run")
    o.run(fn() { discard runs.add(1) })
    assert(runs.load() == 1, "and never again")
    let fresh = once()
    fresh.run(fn() { discard runs.add(10) })
    assert(runs.load() == 11, "another Once is another")
}
