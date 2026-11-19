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

fn is_hex_digit(c: u8) -> bool {
    return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
}

// uuid() and entropy_bytes() take their bytes from the system's
// cryptographic generator: a UUID is version 4 in the variant of RFC
// 9562, its other 122 bits vary, and no two are the same.
@test fn uuids_and_bytes_from_the_system() {
    var seen = Map[string, bool]()
    // Which digits turned up where: a bit per digit, for each position.
    var digits = [36]u32{}
    for _ in 0..2000 {
        let u = uuid()
        assert(u.len() == 36, f"length of {u}")
        for i in 0..size(36) {
            if i == 8 || i == 13 || i == 18 || i == 23 {
                assert(u[i] == '-', f"a hyphen at {i} of {u}")
            } else {
                assert(is_hex_digit(u[i]), f"a lowercase hex digit at {i} of {u}")
                let d = if u[i] <= '9' { u32(u[i] - '0') } else { u32(u[i] - 'a') + 10 }
                digits[i] = digits[i] | (u32(1) << d)
            }
        }
        assert(u[14] == '4', f"version 4: {u}")
        assert(u[19] == '8' || u[19] == '9' || u[19] == 'a' || u[19] == 'b', f"the variant 10xx: {u}")
        assert(!seen.contains(u), f"{u} twice in 2000")
        seen.insert(u, true)
    }
    for i in 0..size(36) {
        if i == 8 || i == 13 || i == 18 || i == 23 || i == 14 { continue }
        // The variant digit has two free bits, every other one four.
        let want: u32 = if i == 19 { 0x0F00 } else { 0xFFFF }
        assert(digits[i] == want, f"position {i} took the digits {digits[i]} over 2000 UUIDs")
    }

    let a = entropy_bytes(32)
    let b = entropy_bytes(32)
    assert(a.len() == 32 && b.len() == 32 && a != b, "two draws of 32 bytes")
    let big = entropy_bytes(8192)
    var values = [256]bool{}
    for i in 0..big.len() { values[size(big[i])] = true }
    var distinct = 0
    for i in 0..size(256) { if values[i] { distinct += 1 } }
    assert(big.len() == 8192 && distinct == 256, f"{distinct} byte values in 8192 bytes")
}
