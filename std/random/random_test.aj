@test fn seeded_sequences_repeat() {
    var a = seed(42)
    var b = seed(42)
    var c = seed(43)
    let x = a.next()
    assert(x == b.next(), "same seed, same first value")
    assert(a.next() == b.next(), "and the second")
    assert(c.next() != x, "another seed differs")
    var d = a.copy()
    assert(d.next() == a.next(), "a copy continues the sequence")
}

@test fn ranges_hold() {
    var r = seed(7)
    var seen_low = false
    var seen_high = false
    for _ in 0..2000 {
        let n = r.below(10)
        assert(n >= 0 && n < 10, f"below out of range: {n}")
        if n == 0 { seen_low = true }
        if n == 9 { seen_high = true }
        let m = r.between(-5, 5)
        assert(m >= -5 && m < 5, f"between out of range: {m}")
        let f = r.float()
        assert(f >= 0.0 && f < 1.0, f"float out of range: {f}")
    }
    assert(seen_low && seen_high, "both ends were drawn")
    var heads = 0
    for _ in 0..1000 { if r.chance(0.5) { heads += 1 } }
    assert(heads > 400 && heads < 600, f"{heads} heads in 1000")
}

@test fn shuffle_and_pick() {
    var r = seed(1)
    var xs = List[int]()
    for i in 0..20 { xs.push(i) }
    r.shuffle(&xs)
    var sum = 0
    var moved = false
    for i in 0..xs.len() {
        let v = xs.get(i) or -1
        sum += v
        if v != int(i) { moved = true }
    }
    assert(sum == 190 && moved, "a permutation that is not the identity")
    let p = r.pick(xs) or -1
    assert(p >= 0 && p < 20, "pick from the list")
    var empty = List[int]()
    assert((r.pick(empty) or -1) == -1, "pick from nothing")
}

@test fn entropy_varies() {
    let a = entropy()
    let b = entropy()
    let c = entropy()
    assert(a != b || b != c, "three draws are not all equal")
    var g = new()
    assert(g.below(100) < 100, "a generator seeded from entropy works")
}

@test fn gaussian_bytes_uuid() {
    var r = seed(42)
    var sum = 0.0
    var sumsq = 0.0
    for _ in 0..4000 {
        let g = r.gaussian()
        sum += g
        sumsq += g * g
    }
    let mean = sum / 4000.0
    let variance = sumsq / 4000.0 - mean * mean
    assert(mean > -0.1 && mean < 0.1 && variance > 0.8 && variance < 1.2, f"mean {mean} variance {variance}")
    let b = r.bytes(11)
    assert(b.len() == 11, "eleven bytes")
    assert(entropy_bytes(0).len() == 0 && entropy_bytes(3).len() == 3, "entropy bytes")
    let u = r.uuid()
    assert(u.len() == 36 && u[8] == 45 && u[13] == 45 && u[14] == 52 && u[18] == 45 && u[23] == 45, f"uuid shape: {u}")
    assert(uuid() != uuid(), "fresh uuids differ")
    var again = seed(42)
    var fresh = seed(42)
    assert(again.gaussian() == fresh.gaussian(), "deterministic from the seed")
}
