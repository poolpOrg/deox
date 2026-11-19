import "hex"
import "sha256"
import "strings"

// The test input: n bytes of a 32-bit linear congruential generator,
// the same that the script behind vectors_test.aj runs.
fn input(n: size) -> string {
    var sb = strbuf()
    var x: u32 = 0x20261119
    for _ in 0..n {
        x = u32.wrapping_add(u32.wrapping_mul(x, 1664525), 1013904223)
        sb.push_byte(u8.truncate(x >> 24))
    }
    return sb.into_string()
}

fn kind_of(name: string) -> Kind {
    return match name {
        "d" => Kind.D
        "i" => Kind.I
        _   => Kind.Id
    }
}

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("hex in the vectors")
}

fn tag_of(p: Params, password: string, salt: string, n: size) -> string {
    return match derive(p, password, salt, n) {
        Ok(tag) => tag
        Err(e)  => panic(e.message())
    }
}

@test fn rfc_9106_vectors() {
    for v in rfc {
        var p = params(kind_of(v.kind), v.time, v.memory, v.lanes)
        p.secret = unhex(v.secret)
        p.data = unhex(v.data)
        let got = hex.encode(tag_of(p, unhex(v.password), unhex(v.salt), 32))
        assert(got == v.tag, f"RFC 9106, argon2{v.kind}: {got}")
        p.tasks = false
        assert(hex.encode(tag_of(p, unhex(v.password), unhex(v.salt), 32)) == v.tag, f"RFC 9106, argon2{v.kind}, lanes in turn")
    }
}

// A List of the numbers: a loop over one is a loop in the program,
// where one over an array of a few elements is unrolled, and six of
// those nested are a thousand copies of the body.
fn list(xs: []size) -> List[size] {
    var out = List[size]()
    for x in xs { out.push(x) }
    return out
}

// The grid of the script for one kind, with the lanes in tasks or in
// turn.
fn grid(kind: Kind, tasks: bool, data: string) -> string {
    let memories = list([8, 9, 16, 37, 64])
    let lanes = list([1, 2, 3, 4, 8])
    let tags = list([4, 16, 32, 64, 65, 128, 1000])
    let passes = list([1, 2, 3])
    let extras = list([0, 1])
    var acc = sha256.new()
    var i: size = 0
    for t in passes {
        for mem in memories {
            for l in lanes {
                if mem < 8 * l { continue }
                for n in tags {
                    for extra in extras {
                        var p = params(kind, t, mem, l)
                        p.secret = data[3000..3000 + extra * (1 + i % 40)].copy()
                        p.data = data[4000..4000 + extra * (1 + i % 53)].copy()
                        p.tasks = tasks
                        let tag = tag_of(p, data[1000..1000 + (i * 7) % 67], data[2000..2000 + 8 + i % 25], n)
                        assert(tag.len() == n, "the tag length asked for")
                        acc.update(tag)
                        i += 1
                    }
                }
            }
        }
    }
    return acc.hex_sum()
}

@test fn the_grid_with_lanes_in_turn() {
    let data = input(5000)
    for g in grids {
        let got = grid(kind_of(g.kind), false, data)
        assert(got == g.digest, f"the grid of argon2{g.kind}: {got}")
    }
}

@test fn the_grid_with_lanes_in_tasks() {
    let data = input(5000)
    for g in grids {
        let got = grid(kind_of(g.kind), true, data)
        assert(got == g.digest, f"the grid of argon2{g.kind} in tasks: {got}")
    }
}

@test fn cases_up_to_a_megabyte() {
    let data = input(5000)
    for c in cases {
        var p = params(kind_of(c.kind), c.time, c.memory, c.lanes)
        p.secret = data[3000..3000 + c.secret].copy()
        p.data = data[4000..4000 + c.data].copy()
        let password = data[1000..1000 + c.password]
        let salt = data[2000..2000 + c.salt]
        let got = hex.encode(tag_of(p, password, salt, c.n))
        assert(got == c.tag, f"argon2{c.kind} t={c.time} m={c.memory} p={c.lanes} n={c.n}: {got}")
        p.tasks = false
        assert(hex.encode(tag_of(p, password, salt, c.n)) == c.tag, f"argon2{c.kind} t={c.time} m={c.memory} p={c.lanes}, lanes in turn")
    }
}

@test fn the_named_functions() {
    let data = input(5000)
    let password = data[1000..1008]
    let salt = data[2000..2016]
    // The fourth case of each kind is t=1, m=1024, p=1, n=32.
    assert(hex.encode(d(password, salt, 1, 1024, 1, 32) or "") == cases[3].tag, "argon2.d")
    assert(hex.encode(i(password, salt, 1, 1024, 1, 32) or "") == cases[9].tag, "argon2.i")
    assert(hex.encode(id(password, salt, 1, 1024, 1, 32) or "") == cases[15].tag, "argon2.id")
    assert(Kind.Id.name() == "argon2id" && Kind.I.name() == "argon2i" && Kind.D.name() == "argon2d", "the names")
    assert(size(Kind.D) == 0 && size(Kind.I) == 1 && size(Kind.Id) == 2, "the type numbers of the RFC")
}

@test fn tasks_and_turns_agree_again_and_again() {
    // Races show as a tag that differs from one run to the next.
    let data = input(5000)
    let lanes = list([2, 3, 4, 8])
    let rounds = list([0, 1, 2, 3, 4, 5, 6, 7, 8, 9])
    for l in lanes {
        var p = params(Kind.Id, 2, 256, l)
        p.tasks = false
        let want = tag_of(p, data[..20], data[100..116], 32)
        p.tasks = true
        for round in rounds {
            assert(tag_of(p, data[..20], data[100..116], 32) == want, f"{l} lanes in tasks, round {round}")
        }
    }
}

fn refused(r: Result[string, Error], want: string) -> bool {
    return match r {
        Ok(_)  => false
        Err(e) => strings.contains(e.message(), want)
    }
}

@test fn parameters_out_of_range_are_errors() {
    let salt = "0123456789abcdef"
    assert(refused(id("pw", salt, 0, 64, 1, 32), "0 passes"), "no passes")
    assert(refused(id("pw", salt, 0x1_0000_0000, 64, 1, 32), "passes"), "too many passes")
    assert(refused(id("pw", salt, 1, 7, 1, 32), "7 KiB"), "less than 8 KiB")
    assert(refused(id("pw", salt, 1, 15, 2, 32), "15 KiB of memory for 2 lanes"), "less than 8 KiB per lane")
    assert(refused(id("pw", salt, 1, 0x1_0000_0000, 1, 32), "KiB"), "more memory than the RFC allows")
    assert(refused(id("pw", salt, 1, 64, 0, 32), "0 lanes"), "no lanes")
    assert(refused(id("pw", salt, 1, 0xFFFF_FFFF, 0x100_0000, 32), "16777216 lanes"), "too many lanes")
    assert(refused(id("pw", salt, 1, 64, 1, 3), "tag of 3"), "a tag too short")
    assert(refused(id("pw", salt, 1, 64, 1, 0), "tag of 0"), "no tag")
    assert(refused(id("pw", salt, 1, 64, 1, 0x1_0000_0000), "tag of 4294967296"), "a tag too long")
    assert(!refused(id("", "", 1, 8, 1, 4), ""), "the smallest request is in range")
    assert(!refused(id("pw", salt, 1, 16, 2, 4), ""), "8 KiB per lane is in range")
    var p = params(Kind.Id, 1, 64, 1)
    assert(match check(p, 32) { Ok(_) => true, Err(_) => false }, "check accepts what derive would")
    p.time = 0
    assert(match check(p, 32) { Ok(_) => false, Err(_) => true }, "check refuses what derive would")
}

@test fn every_input_counts() {
    let salt = "0123456789abcdef"
    var p = params(Kind.Id, 1, 64, 2)
    let base = tag_of(p, "password", salt, 32)
    assert(tag_of(p, "password", salt, 32) == base, "the same inputs give the same tag")
    assert(tag_of(p, "passwore", salt, 32) != base, "the password")
    assert(tag_of(p, "password", "0123456789abcdeg", 32) != base, "the salt")
    assert(tag_of(p, "password", salt, 33)[..32] != base, "the tag length is hashed")
    p.secret = "k"
    assert(tag_of(p, "password", salt, 32) != base, "the secret")
    p.secret = ""
    p.data = "d"
    assert(tag_of(p, "password", salt, 32) != base, "the associated data")
    p.data = ""
    p.time = 2
    assert(tag_of(p, "password", salt, 32) != base, "the passes")
    p.time = 1
    p.memory_kib = 65
    assert(tag_of(p, "password", salt, 32) != base, "the memory, even when it rounds to the same blocks")
    p.memory_kib = 64
    p.parallelism = 1
    assert(tag_of(p, "password", salt, 32) != base, "the lanes")
    p.parallelism = 2
    p.kind = Kind.I
    assert(tag_of(p, "password", salt, 32) != base, "the kind")
}

@bench fn argon2id_1_mib_1_pass(n: int) {
    for _ in 0..n { discard id("password", "0123456789abcdef", 1, 1024, 1, 32) }
}

@bench fn argon2id_1_mib_1_pass_4_lanes(n: int) {
    for _ in 0..n { discard id("password", "0123456789abcdef", 1, 1024, 4, 32) }
}

@bench fn argon2id_64_kib_3_passes(n: int) {
    for _ in 0..n { discard id("password", "0123456789abcdef", 3, 64, 1, 32) }
}
