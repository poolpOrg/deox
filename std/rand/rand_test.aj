import "io"

@test fn lengths_are_exact() {
    let sizes: [7]size = [0, 1, 2, 31, 256, 257, 1 << 20]
    for n in sizes {
        assert(bytes(n).len() == n, f"bytes({n})")
    }
    let digits: [4]size = [0, 1, 16, 257]
    for n in digits {
        let h = hex(n)
        assert(h.len() == 2 * n, f"hex({n}) is {h.len()} digits")
        for i in 0..h.len() {
            let c = h[i]
            assert((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'), f"hex({n}) holds the byte {c}")
        }
    }
}

@test fn successive_outputs_differ() {
    // Two equal draws of 32 bytes have a chance of one in 2^256.
    assert(bytes(32) != bytes(32), "two keys")
    assert(hex(16) != hex(16), "two tokens")
    // Two equal 64-bit draws, one in 2^64; four in a row all equal
    // would be a generator that is stuck.
    let a = uint64()
    assert(!(uint64() == a && uint64() == a && uint64() == a), "four equal numbers")
    let b = uint32()
    assert(!(uint32() == b && uint32() == b && uint32() == b && uint32() == b), "five equal 32-bit numbers")
    mut x = [32]u8{}
    mut y = [32]u8{}
    fill(&x)
    fill(&y)
    mut same = true
    mut zero = true
    for i in 0..size(32) {
        if x[i] != y[i] { same = false }
        if x[i] != 0 { zero = false }
    }
    assert(!same && !zero, "fill writes fresh bytes")
}

@test fn fill_takes_any_length() {
    mut none = [0]u8{}
    fill(&none)
    mut one = [1]u8{}
    fill(&one)
    // 300 bytes all left at zero: one chance in 256^300.
    mut many = [300]u8{}
    fill(&many)
    mut set = 0
    for i in 0..size(300) { if many[i] != 0 { set += 1 } }
    assert(set > 200, f"{set} of 300 bytes are not zero")
}

@test fn the_reader_never_runs_short() -> Result[(), Error] {
    mut r = reader()
    let sizes: [5]size = [0, 1, 257, 4096, 100000]
    for n in sizes {
        let got = r.read(n)?
        assert(got.len() == n, f"read({n}) gave {got.len()} bytes")
    }
    assert(r.read(32)? != r.read(32)?, "two reads differ")
    // It is an io.Reader, to the code that takes any.
    assert(counted(&r, 1000)? == 1000, "a counted read through io.Reader")
    return Ok(())
}

// Reads n bytes from any Reader in pieces of up to 64, and says how
// many came.
fn counted[R: io.Reader](r: inout R, n: size) -> Result[size, io.Error] {
    mut got: size = 0
    while got < n {
        let left = n - got
        let piece = r.read(if left < 64 { left } else { 64 })?
        if piece.len() == 0 { break }
        got += piece.len()
    }
    return Ok(got)
}

// The chi-square statistic of counts against a uniform expectation.
fn chi_square(counts: List[int], draws: int) -> f64 {
    let expected = f64(draws) / f64(counts.len())
    mut chi = 0.0
    for c in counts {
        let d = f64(c) - expected
        chi += d * d / expected
    }
    return chi
}

@test fn below_stays_in_range() {
    let bounds: [8]u64 = [1, 2, 3, 255, 256, 257, 0x1_0000_0001, 0xFFFF_FFFF_FFFF_FFFF]
    for n in bounds {
        for _ in 0..200 {
            let x = below(n)
            assert(x < n, f"below({n}) gave {x}")
        }
    }
    for _ in 0..50 { assert(below(1) == 0, "below(1) is 0") }
    // Above 2^32 the high half is used too: 200 draws below 2^32 + 1
    // that all fit in 16 bits would be one chance in 2^3200.
    mut high = false
    for _ in 0..200 { if below(0x1_0000_0001) > 0xFFFF { high = true } }
    assert(high, "below(2^32 + 1) reaches past 16 bits")
    // Every value of a small range turns up: missing one of three in
    // 400 draws is one chance in 10^70.
    mut seen = [3]bool{}
    for _ in 0..400 { seen[size(below(3))] = true }
    assert(seen[0] && seen[1] && seen[2], "below(3) gives 0, 1 and 2")
}

// What makes below unbiased is arithmetic, and is checked as such: the
// draws it keeps are a whole number of n's. No statistic over 64-bit
// draws could see a modulo bias, which is at most n in 2^64.
@test fn below_keeps_a_whole_number_of_ranges() {
    let bounds: [12]u64 = [
        1, 2, 3, 5, 6, 255, 256, 257, 0x1_0000_0001,
        0x7FFF_FFFF_FFFF_FFFF, 0x8000_0000_0000_0001, 0xFFFF_FFFF_FFFF_FFFF,
    ]
    for n in bounds {
        let extra = surplus(n)
        assert(u128(extra) == (u128(1) << 64) % u128(n), f"surplus({n}) is {extra}")
        assert(((u128(1) << 64) - u128(extra)) % u128(n) == 0, f"the draws kept for {n} divide evenly")
        assert(extra < n, "fewer than n draws are thrown away")
    }
}

// A sanity check on top of that, for the gross mistakes: a range off
// by one, a stuck bit, bytes that are not random at all. With k
// equally likely outcomes the statistic has mean k - 1 and standard
// deviation sqrt(2 (k - 1)); each bound is more than fifteen
// deviations above the mean, which a true generator passes with a
// probability so close to one that a failure is a bug.
@test fn below_is_uniform_enough() {
    // 3 is the bound a modulo would bias; 6 a die; 257 one past a byte.
    let bounds: [3]u64 = [3, 6, 257]
    let limits: [3]f64 = [60.0, 80.0, 600.0]
    for i in 0..bounds.len() {
        let n = bounds[i]
        let draws = 40000
        mut counts = List[int]()
        for _ in 0..n { counts.push(0) }
        for _ in 0..draws {
            let x = size(below(n))
            counts[x] += 1
        }
        let chi = chi_square(counts, draws)
        assert(chi < limits[i], f"below({n}): chi-square is {chi} over {draws} draws")
    }
}

@test fn bytes_are_uniform_enough() {
    // A megabyte over 256 values: mean 255, deviation 22.6.
    let data = bytes(1 << 20)
    mut counts = List[int]()
    for _ in 0..256 { counts.push(0) }
    mut ones = 0
    for i in 0..data.len() {
        counts[size(data[i])] += 1
        mut b = data[i]
        while b != 0 {
            ones += int(b & 1)
            b = b >> 1
        }
    }
    let chi = chi_square(counts, 1 << 20)
    assert(chi < 600.0, f"chi-square of a megabyte of bytes is {chi}")
    // Half the bits are ones: 4194304 of 8388608, deviation 1448.
    let off = if ones > 4194304 { ones - 4194304 } else { 4194304 - ones }
    assert(off < 30000, f"{ones} of 8388608 bits are ones")
}

@bench fn bytes_32(n: int) {
    for _ in 0..n { discard bytes(32) }
}

@bench fn bytes_64k(n: int) {
    for _ in 0..n { discard bytes(65536) }
}

@bench fn below_6(n: int) {
    for _ in 0..n { discard below(6) }
}
