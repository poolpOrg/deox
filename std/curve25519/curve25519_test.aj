// The limb arithmetic against Python's integers: every table of
// vectors_test.aj is computed by scripts/crypto_vectors.py, on edge
// cases and on seeded random inputs, and the package must agree.
import "hex"
import "strings"

fn arr32(h: string) -> [32]u8 {
    let raw = hex.decode(h) or panic(f"not hex: {h}")
    assert(raw.len() == 32, f"{raw.len()} bytes, not 32")
    mut out = [32]u8{}
    for i in 0..size(32) { out[i] = raw[i] }
    return out
}

fn arr64(h: string) -> [64]u8 {
    let raw = hex.decode(h) or panic(f"not hex: {h}")
    assert(raw.len() == 64, f"{raw.len()} bytes, not 64")
    mut out = [64]u8{}
    for i in 0..size(64) { out[i] = raw[i] }
    return out
}

fn hex32(b: [32]u8) -> string {
    mut sb = strbuf()
    for i in 0..size(32) { sb.push_byte(b[i]) }
    return hex.encode(sb.into_string())
}

fn fe_hex(f: Fe) -> string {
    return hex32(fe_to_bytes(f))
}

fn scalar(h: string) -> Scalar {
    return scalar_canonical(arr32(h)) or panic(f"not below L: {h}")
}

@test fn field_against_python() {
    for line in field_vectors {
        let f = strings.split(line, " ")
        let a = fe_from_bytes(arr32(f[0]))
        let b = fe_from_bytes(arr32(f[1]))
        assert(fe_hex(fe_add(a, b)) == f[2], f"{f[0]} + {f[1]}")
        assert(fe_hex(fe_sub(a, b)) == f[3], f"{f[0]} - {f[1]}")
        assert(fe_hex(fe_mul(a, b)) == f[4], f"{f[0]} * {f[1]}")
        assert(fe_hex(fe_mul(b, a)) == f[4], f"{f[1]} * {f[0]}")
        assert(fe_hex(fe_sq(a)) == f[5], f"{f[0]} squared")
        assert(fe_hex(fe_invert(a)) == f[6], f"1/{f[0]}")
        // Sums of four elements go into a multiplication unreduced.
        let s = fe_add(fe_add(a, b), fe_add(a, b))
        let chain = fe_sub(fe_sq(s), fe_mul(fe_sub(a, b), fe_add(fe_add(a, a), b)))
        assert(fe_hex(chain) == f[7], f"the chain of {f[0]} and {f[1]}")
        assert(fe_hex(fe_mul(s, s)) == fe_hex(fe_sq(s)), f"the square of 2({f[0]} + {f[1]})")
        assert(fe_hex(fe_mul_small(a, 121665)) == f[8], f"121665 * {f[0]}")
        assert(fe_hex(fe_pow_p58(a)) == f[9], f"{f[0]}^((p - 5)/8)")
        // The predicates and the masked moves.
        assert(fe_eq(a, b) == u64(if f[3] == fe_hex(fe_zero()) { 1 } else { 0 }), f"{f[0]} == {f[1]}")
        assert(fe_hex(fe_select(a, b, 0)) == fe_hex(a) && fe_hex(fe_select(a, b, 1)) == fe_hex(b), "select")
        mut x = a
        mut y = b
        fe_cswap(&x, &y, 0)
        assert(fe_hex(x) == fe_hex(a) && fe_hex(y) == fe_hex(b), "a swap that is not one")
        fe_cswap(&x, &y, 1)
        assert(fe_hex(x) == fe_hex(b) && fe_hex(y) == fe_hex(a), "a swap")
        assert(fe_hex(fe_add(a, fe_neg(a))) == fe_hex(fe_zero()), f"{f[0]} - itself")
    }
}

@test fn scalars_against_python() {
    for line in reduce_vectors {
        let f = strings.split(line, " ")
        assert(hex32(scalar_reduce(arr64(f[0])).bytes()) == f[1], f"{f[0]} modulo L")
    }
    for line in muladd_vectors {
        let f = strings.split(line, " ")
        let got = scalar_mul_add(scalar(f[0]), scalar(f[1]), scalar(f[2]))
        assert(hex32(got.bytes()) == f[3], f"{f[0]} * {f[1]} + {f[2]}")
    }
    for line in canonical_vectors {
        let f = strings.split(line, " ")
        match scalar_canonical(arr32(f[0])) {
            Some(s) => assert(f[1] == "yes" && hex32(s.bytes()) == f[0], f"{f[0]} taken for a scalar")
            None    => assert(f[1] == "no", f"{f[0]} refused")
        }
    }
}

@test fn base_multiples_against_python() {
    for line in base_vectors {
        let f = strings.split(line, " ")
        let s = scalar(f[0])
        let p = base_mul(s)
        assert(hex32(p.encode()) == f[1], f"{f[0]} * B")
        // The variable-time multiplication agrees, and the point comes
        // back from its encoding.
        let zero = scalar_reduce([64]u8{})
        assert(hex32(double_base_mul(zero, identity(), s).encode()) == f[1], f"{f[0]} * B, the fast way")
        let q = decode(p.encode()) or panic(f"{f[1]} does not decode")
        assert(q.equal(p) && hex32(q.encode()) == f[1], f"{f[1]} decoded")
        assert(p.plus(p.negate()).equal(identity()), "p - p")
    }
}

@test fn double_multiples_against_python() {
    for line in double_vectors {
        let f = strings.split(line, " ")
        let p = decode(arr32(f[1])) or panic(f"{f[1]} does not decode")
        let got = double_base_mul(scalar(f[0]), p, scalar(f[2]))
        assert(hex32(got.encode()) == f[3], f"{f[0]} * {f[1]} + {f[2]} * B")
    }
}

@test fn small_order_and_bad_encodings() {
    for line in small_order_vectors {
        let f = strings.split(line, " ")
        let p = decode(arr32(f[0])) or panic(f"{f[0]} does not decode")
        assert(p.is_small_order(), f"{f[0]} is of order {f[1]}")
        assert(hex32(p.encode()) == f[0], f"{f[0]} encoded again")
    }
    for line in base_vectors {
        let f = strings.split(line, " ")
        let p = decode(arr32(f[1])) or panic("a multiple of B")
        // 0 * B is the neutral element; no other multiple is of small order.
        assert(p.is_small_order() == p.equal(identity()), f"{f[1]}")
    }
    for b in bad_encodings {
        match decode(arr32(b)) {
            Some(_) => panic(f"{b} decoded")
            None    => { }
        }
    }
}

// The public key by the ladder and by the table are the same number.
@test fn x25519_base_is_the_ladder() {
    mut nine = [32]u8{}
    nine[0] = 9
    for line in base_vectors {
        let f = strings.split(line, " ")
        let k = arr32(f[0])
        assert(hex32(x25519_base(k)) == hex32(x25519(k, nine)), f"the public key of {f[0]}")
    }
    for line in field_vectors {
        let k = arr32(strings.split(line, " ")[0])
        assert(hex32(x25519_base(k)) == hex32(x25519(k, nine)), "the public key of a field vector")
    }
}

@bench fn ladder(n: int) {
    mut k = [32]u8{}
    mut u = [32]u8{}
    k[0] = 9
    u[0] = 9
    for _ in 0..n { u = x25519(k, u) }
}

@bench fn base_multiplication(n: int) {
    mut wide = [64]u8{}
    wide[0] = 7
    mut s = scalar_reduce(wide)
    for _ in 0..n {
        let p = base_mul(s)
        s = scalar_mul_add(s, s, s)
        discard p
    }
}

@bench fn double_base_multiplication(n: int) {
    mut wide = [64]u8{}
    for i in 0..size(64) { wide[i] = u8.truncate(3 * i + 1) }
    let a = scalar_reduce(wide)
    wide[0] = 99
    let b = scalar_reduce(wide)
    let p = base_mul(a)
    for _ in 0..n { discard double_base_mul(a, p, b) }
}
