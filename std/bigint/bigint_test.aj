// Known answers, the identities that hold for any operands, and the
// comparison with Python's integers: vectors_test.aj holds what Python
// answers for cases this file draws again (scripts/bigint_vectors.py).
// internal/cgen compares random operations with a running python3.

fn n(s: string) -> Int {
    return parse(s) or panic(f"not a number: {s}")
}

fn h(s: string) -> Int {
    return parse_hex(s) or panic(f"not hex: {s}")
}

@test fn construction() {
    assert(zero().is_zero() && one().sign() == 1 && from_int(-5).sign() == -1, "signs")
    assert(f"{from_int(-42)}" == "-42" && f"{from_u64(18446744073709551615)}" == "18446744073709551615", "the ends of 64 bits")
    assert(f"{from_i128(-170141183460469231731687303715884105728)}" == "-170141183460469231731687303715884105728", "the least i128")
    assert(f"{from_u128(340282366920938463463374607431768211455)}" == "340282366920938463463374607431768211455", "the largest u128")
    assert(from_i8(-128) == from_int(-128) && from_u8(255) == from_u16(255) && from_i16(-1) == from_i32(-1), "the narrow types")
    assert(from_size(7) == from_uint(7) && from_u32(7) == from_i64(7), "and the rest")
}

@test fn text() {
    assert(n("0").is_zero() && n("-0").is_zero() && !n("-0").is_negative() && n("+17") == from_int(17), "signs and zero")
    assert(n("000123") == from_int(123), "leading zeros")
    assert(f"{n("123456789012345678901234567890")}" == "123456789012345678901234567890", "thirty digits")
    assert(h("ff") == from_int(255) && h("-FF") == from_int(-255) && from_int(255).to_hex() == "ff", "hex")
    assert(from_int(-255).to_string_base(2) == "-11111111" && from_int(35).to_string_base(36) == "z", "other bases")
    assert((parse_base("zz", 36) or zero()) == from_int(1295) && (parse_base("777", 8) or zero()) == from_int(511), "parsing them")
    assert(h("10000000000000000") == from_u64(18446744073709551615).add(one()), "2^64")
}

fn fails(s: string, base: int) -> bool {
    return match parse_base(s, base) {
        Ok(_)  => false
        Err(_) => true
    }
}

@test fn what_is_not_a_number() {
    assert(fails("", 10) && fails("-", 10) && fails("+", 10) && fails("--1", 10), "nothing to read")
    assert(fails("12a", 10) && fails("1 2", 10) && fails(" 12", 10) && fails("12\n", 10) && fails("1_000", 10), "a stray byte")
    assert(fails("0x10", 16) && fails("12", 2) && fails("g", 16) && fails("z", 35), "a digit too large for the base")
    assert(fails("1", 1) && fails("1", 37) && fails("1", 0) && fails("1", -10), "a base out of range")
    match parse("12345678901234567890x") {
        Err(Syntax(at)) => assert(at == 20, "the error says where")
        _               => panic("want a syntax error")
    }
    assert((parse("x") or zero()).is_zero(), "an error is a value")
}

@test fn bytes() {
    assert(from_bytes_be("\x01\x00") == from_int(256) && from_bytes_le("\x01\x00") == from_int(1), "both orders")
    assert(from_bytes_be("").is_zero() && zero().to_bytes_be() == "" && from_int(256).to_bytes_le() == "\x00\x01", "the empty string is zero")
    assert(from_bytes_be("\x00\x00\xff") == from_int(255) && from_int(-255).to_bytes_be() == "\xff", "leading zeros go; the sign is not written")
    assert((from_int(255).to_bytes_be_padded(4) or "") == "\x00\x00\x00\xff", "padded")
    assert(bad(from_int(65536).to_bytes_be_padded(2)), "and refused when too large")
    let big = h("0102030405060708090a0b0c0d0e0f1011")
    assert(big.to_bytes_be() == "\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f\x10\x11", "across limbs")
    assert(from_bytes_le(big.to_bytes_le()) == big, "and back")
}

@test fn conversions_that_fit_or_fail() {
    assert((from_int(-128).to_i8() or 0) == -128 && bad(from_int(-129).to_i8()) && bad(from_int(128).to_i8()), "i8")
    assert((from_int(255).to_u8() or 0) == 255 && bad(from_int(256).to_u8()) && bad(from_int(-1).to_u8()), "u8")
    assert((from_int(-32768).to_i16() or 0) == -32768 && bad(from_int(32768).to_i16()) && bad(from_int(65536).to_u16()), "16 bits")
    assert((from_int(-2147483648).to_i32() or 0) == -2147483648 && bad(from_int(2147483648).to_i32()), "i32")
    assert((from_u64(4294967295).to_u32() or 0) == 4294967295 && bad(from_u64(4294967296).to_u32()), "u32")
    let top = n("9223372036854775807")
    assert((top.to_i64() or 0) == 9223372036854775807 && bad(top.add(one()).to_i64()) && bad(top.add(one()).to_int()), "i64")
    assert((top.neg().sub(one()).to_i64() or 0) == -9223372036854775808 && bad(top.neg().sub(from_int(2)).to_i64()), "the least i64")
    assert((n("18446744073709551615").to_u64() or 0) == 18446744073709551615 && bad(n("18446744073709551616").to_u64()), "u64")
    assert(bad(n("18446744073709551616").to_size()) && bad(n("-1").to_uint()), "size and uint")
    let p127 = one().shl(127)
    assert(bad(p127.to_i128()) && (p127.neg().to_i128() or 0) == -170141183460469231731687303715884105728, "i128")
    assert((p127.sub(one()).to_i128() or 0) == 170141183460469231731687303715884105727, "the largest i128")
    assert((one().shl(128).sub(one()).to_u128() or 0) == 340282366920938463463374607431768211455 && bad(one().shl(128).to_u128()), "u128")
}

@test fn floats() {
    assert(from_int(3).to_f64() == 3.0 && from_int(-3).to_f64() == -3.0 && zero().to_f64() == 0.0, "small ones are exact")
    assert(one().shl(64).to_f64() == 18446744073709551616.0 && one().shl(100).neg().to_f64() == -1267650600228229401496703205376.0, "powers of two")
    // 2^53 + 1 is halfway between two floats: ties go to even.
    assert(n("9007199254740993").to_f64() == 9007199254740992.0 && n("9007199254740995").to_f64() == 9007199254740996.0, "ties to even")
    assert(one().shl(64).add(one().shl(11)).add(one()).to_f64() == 18446744073709555712.0, "a bit far below the cut still rounds up")
    assert(one().shl(2000).to_f64() > 1.0e308, "beyond the floats is an infinity")
    assert((from_f64(3.99) or zero()) == from_int(3) && (from_f64(-3.99) or zero()) == from_int(-3), "towards zero")
    assert((from_f64(1.0e30) or zero()) == n("1000000000000000019884624838656"), "the exact value of the float")
    assert(none(from_f64(0.0 / 0.0)) && none(from_f64(1.0e308 * 10.0)), "NaN and infinity")
}

@test fn comparison_hash_and_format() {
    let a = n("-123456789012345678901234567890")
    let b = n("123456789012345678901234567890")
    assert(a < b && b > a && a <= a && a != b && a == b.neg(), "the operators go through compare and equals")
    assert(a.compare(b) == -1 && b.compare(a) == 1 && a.compare(a) == 0, "compare")
    assert(n("-2") < n("-1") && n("-1") < zero() && zero() < one() && one().shl(64) > one().shl(63), "the order")
    var m = Map[Int, string]()
    m.insert(a.copy(), "minus")
    m.insert(b.copy(), "plus")
    m.insert(b.sub(one()).add(one()), "again")
    assert(m.len() == 2 && (m.get(b) or "") == "again" && (m.get(a) or "") == "minus", "a Map key")
    assert(a.hash() == b.neg().hash() && zero().hash() == n("-0").hash(), "equal numbers hash alike")
    assert(f"[{a}]" == "[-123456789012345678901234567890]", "an f-string")
}

// The operators are the methods: each side of every assertion is the
// same call, written both ways.
@test fn operators_are_the_methods() {
    let a = parse("123456789012345678901234567890") or zero()
    let b = from_int(-987654321)
    let c = from_int(42).pow(30)
    assert(a + b == a.add(b) && a - b == a.sub(b) && a * b == a.mul(b), "+ - *")
    assert(a / b == a.div(b) && a % b == a.rem(b) && -a == a.neg(), "/ % and unary -")
    assert(a * b + c == a.mul(b).add(c) && a + b * c == a.add(b.mul(c)), "precedence is that of the built-in integers")
    assert((a + b) * c == a.add(b).mul(c) && a - b - c == a.sub(b).sub(c), "parentheses, and - associates left")
    assert((a / b) * b + a % b == a, "q*b + r is a")
    assert(-(-a) == a && a - a == zero() && a + -a == zero(), "negation")
    var total = zero()
    for i in 1..=20 { total += from_int(i) * from_int(i) }
    assert(total == from_int(2870), "+= adds up the squares")
    var p = one()
    for i in 1..=25 { p *= from_int(i) }
    assert(f"{p}" == "15511210043330985984000000", "*= gives 25!")
    p -= p
    assert(p == zero(), "-=")
}

@test fn the_four_divisions() {
    // The table of every sign: trunc, floor, Euclid, ceiling.
    let cases: [4](int, int) = [(7, 2), (-7, 2), (7, -2), (-7, -2)]
    let want: [4][7]int = [
        [3, 1, 3, 1, 3, 1, 4],
        [-3, -1, -4, 1, -4, 1, -3],
        [-3, 1, -4, -1, -3, 1, -3],
        [3, -1, 3, -1, 4, 1, 4],
    ]
    for i in 0..cases.len() {
        let (x, y) = cases[i]
        let a = from_int(x)
        let b = from_int(y)
        let w = want[i]
        assert(a.div(b) == from_int(w[0]) && a.rem(b) == from_int(w[1]) && a.div_trunc(b) == a.div(b), f"{x} by {y}, truncated")
        assert(a.div_floor(b) == from_int(w[2]) && a.mod_floor(b) == from_int(w[3]), f"{x} by {y}, floored")
        assert(a.div_euclid(b) == from_int(w[4]) && a.rem_euclid(b) == from_int(w[5]), f"{x} by {y}, Euclidean")
        assert(a.div_ceil(b) == from_int(w[6]), f"{x} by {y}, ceiling")
    }
    assert(from_int(6).div_ceil(from_int(3)) == from_int(2) && from_int(-6).div_floor(from_int(3)) == from_int(-2), "exact divisions round nowhere")
    assert(none(one().checked_div_rem(zero())) && some(zero().checked_div_rem(one())), "by zero")
}

@test fn factorials() {
    var f = one()
    for i in 1..=100 { f = f.mul(from_int(i)) }
    assert(f"{f}" == "93326215443944152681699238856266700490715968264381621468592963895217599993229915608941463976156518286253697920827223758251185210916864000000000000000000000000", "100!")
    for i in 101..=3000 { f = f.mul(from_int(i)) }
    let s = f"{f}"
    assert(s.len() == 9131 && s[..24] == "414935960343785408555686" && s[s.len() - 760..s.len() - 740] == "42487204249600000000", "3000! has 9131 digits")
    assert(sum_of(s) == 0x4370473f107ecdb5, "all of them Python's")
    // And down again by division.
    var g = f.copy()
    var i = 3000
    while i > 100 {
        let (q, r) = g.div_rem(from_int(i))
        assert(r.is_zero(), "n! divides by n")
        g = q
        i -= 1
    }
    assert(f"{g}".len() == 158, "back at 100!")
}

fn sum_of(s: string) -> u64 {
    var x: u64 = 0xcbf29ce484222325
    for i in 0..s.len() { x = u64.wrapping_mul(x ^ u64(s[i]), 0x100000001b3) }
    return x
}

@test fn fibonacci() {
    var a = zero()
    var b = one()
    for _ in 0..10000 {
        let c = a.add(b)
        a = b
        b = c
    }
    let s = f"{a}"
    assert(s.len() == 2090 && s[..24] == "336447648764317832666216" && s[s.len() - 24..] == "233066073310059947366875", "the 10000th has 2090 digits")
    assert(sum_of(s) == 0xc27c7631134436e6, "all of them Python's")
    // gcd(F(n), F(n+1)) is 1 and takes the most steps Euclid ever does.
    assert(a.gcd(b) == one(), "neighbours share nothing")
}

@test fn powers_and_roots() {
    assert(from_int(2).pow(100) == one().shl(100) && from_int(-3).pow(3) == from_int(-27) && zero().pow(0) == one(), "pow")
    assert(from_int(10).pow(30).nth_root(3) == Some(from_int(10).pow(10)), "an exact cube root")
    assert(f"{(n("1").shl(0).mul(from_int(10).pow(100)).sub(one()).sqrt() or zero())}" == "99999999999999999999999999999999999999999999999999", "the root just under a square")
    assert((from_int(10).pow(100).sqrt() or zero()) == from_int(10).pow(50) && from_int(10).pow(100).is_square(), "and of the square")
    assert(!from_int(10).pow(100).add(one()).is_square() && zero().is_square() && !from_int(-4).is_square(), "is_square")
    assert(none(from_int(-1).sqrt()) && from_int(-8).nth_root(3) == Some(from_int(-2)) && none(from_int(8).nth_root(0)), "negative numbers")
    assert(none(from_int(-16).nth_root(4)) && from_int(15).nth_root(4) == Some(one()) && from_int(16).nth_root(4) == Some(from_int(2)), "fourth roots")
    assert(from_int(5).nth_root(1000) == Some(one()) && zero().nth_root(5) == Some(zero()), "a root larger than the number of bits")
}

@test fn modular() {
    let m = from_int(10).pow(40).add(from_int(3))
    assert(f"{(from_int(3).mod_pow(from_int(10).pow(30), m) or zero())}" == "9458723808797381362574243590920232787053", "an odd modulus")
    assert(f"{(from_int(7).mod_inv(from_int(10).pow(30).add(from_int(57))) or zero())}" == "428571428571428571428571428596", "an inverse")
    assert(from_int(4).mod_pow(from_int(13), from_int(497)) == Some(from_int(445)), "the textbook case")
    assert(from_int(3).mod_pow(from_int(5), from_int(16)) == Some(from_int(3)) && from_int(3).mod_pow(from_int(200), from_int(1000)) == Some(one()), "even moduli")
    assert(from_int(-2).mod_pow(from_int(3), from_int(7)) == Some(from_int(6)), "a negative base is reduced from 0 up")
    assert(from_int(3).mod_pow(from_int(-1), from_int(7)) == Some(from_int(5)) && none(from_int(2).mod_pow(from_int(-1), from_int(4))), "a negative exponent inverts")
    assert(from_int(5).mod_pow(zero(), from_int(7)) == Some(one()) && from_int(5).mod_pow(zero(), one()) == Some(zero()), "exponent zero")
    assert(none(from_int(5).mod_pow(one(), zero())) && none(from_int(5).mod_pow(one(), from_int(-7))), "the modulus must be above zero")
    assert(none(from_int(6).mod_inv(from_int(9))) && from_int(-1).mod_inv(from_int(9)) == Some(from_int(8)) && from_int(5).mod_inv(one()) == Some(zero()), "inverses")
    // Fermat: a^(p-1) is 1 modulo a prime p.
    let p = one().shl(521).sub(one())
    assert(from_int(123456789).mod_pow(p.sub(one()), p) == Some(one()), "Fermat's little theorem modulo 2^521 - 1")
}

@test fn gcds() {
    assert(from_int(12).gcd(from_int(-18)) == from_int(6) && zero().gcd(zero()).is_zero() && zero().gcd(from_int(-5)) == from_int(5), "gcd")
    assert(from_int(4).lcm(from_int(-6)) == from_int(12) && from_int(4).lcm(zero()).is_zero(), "lcm")
    let a = from_int(2).pow(200).mul(from_int(3).pow(50))
    let b = from_int(2).pow(100).mul(from_int(5).pow(70))
    assert(a.gcd(b) == from_int(2).pow(100), "large ones")
    let (g, s, t) = from_int(240).ext_gcd(from_int(46))
    assert(g == from_int(2) && s.mul(from_int(240)).add(t.mul(from_int(46))) == g, "Bezout")
    let (g2, s2, t2) = from_int(-240).ext_gcd(from_int(-46))
    assert(g2 == from_int(2) && s2.mul(from_int(-240)).add(t2.mul(from_int(-46))) == g2, "the gcd is never negative")
}

@test fn bits() {
    assert(from_int(-1).bit_and(from_int(255)) == from_int(255) && from_int(-256).bit_or(from_int(255)) == from_int(-1), "minus one is all ones")
    assert(from_int(-1).bit_xor(from_int(-1)).is_zero() && from_int(5).bit_not() == from_int(-6) && from_int(-6).bit_not() == from_int(5), "xor and not")
    assert(n("-12345678901234567890123").bit_and(h("ffffffffffffffffffffffff")) == h("fffffd62bd49b1898ebdbb35"), "the low 96 bits of a negative number")
    assert(one().shl(200).neg().shr(3) == one().shl(197).neg() && from_int(-5).shr(1) == from_int(-3) && from_int(-1).shr(1000) == from_int(-1), "shifting right rounds down")
    assert(from_int(5).shr(1) == from_int(2) && from_int(5).shr(64).is_zero() && zero().shl(1000).is_zero(), "and for the others")
    assert(zero().bit_len() == 0 && one().bit_len() == 1 && from_int(-1).bit_len() == 1 && from_int(255).bit_len() == 8 && one().shl(64).bit_len() == 65, "bit_len")
    assert(from_int(5).bit(0) && !from_int(5).bit(1) && from_int(5).bit(2) && !from_int(5).bit(1000), "bits of a positive number")
    assert(from_int(-1).bit(1000) && !from_int(-2).bit(0) && from_int(-2).bit(1), "bits of a negative one")
    assert(zero().with_bit(70, true) == one().shl(70) && from_int(-1).with_bit(0, false) == from_int(-2), "with_bit")
    assert(none(zero().trailing_zeros()) && from_int(8).trailing_zeros() == Some(size(3)) && one().shl(200).neg().trailing_zeros() == Some(size(200)), "trailing_zeros")
    assert(from_int(4).is_even() && from_int(-3).is_odd() && zero().is_even(), "parity")
}

@test fn primes() {
    let small: [10]int = [2, 3, 5, 7, 11, 13, 97, 101, 7919, 104729]
    for i in 0..small.len() { assert(from_int(small[i]).is_prime(), f"{small[i]} is prime") }
    let not: [12]int = [-7, 0, 1, 4, 9, 15, 91, 561, 41041, 9409, 104730, 2147483649]
    for i in 0..not.len() { assert(!from_int(not[i]).is_prime(), f"{not[i]} is not prime") }
    // Strong pseudoprimes to the first bases, below 2^64.
    assert(!n("3215031751").is_prime() && !n("3825123056546413051").is_prime() && !n("9746347772161").is_prime(), "pseudoprimes are caught")
    assert(n("18446744073709551557").is_prime() && !n("18446744073709551559").is_prime(), "the largest prime below 2^64")
    assert(one().shl(61).sub(one()).is_prime() && one().shl(89).sub(one()).is_prime() && one().shl(127).sub(one()).is_prime(), "Mersenne primes")
    assert(one().shl(521).sub(one()).is_prime() && !one().shl(523).sub(one()).is_prime(), "2^521 - 1 and not 2^523 - 1")
    assert(!n("1427247692705959880439315947500961989719490561").is_prime(), "a product of two Mersenne primes")
    // A Carmichael number of 397 digits that is a strong pseudoprime to
    // every prime base below 307 (Arnault, 1995): random bases catch it.
    let p1 = n("29674495668685510550154174642905332730771991799853043350995075531276838753171770199594238596428121188033664754218345562493168782883")
    let arnault = p1.mul(p1.sub(one()).mul(from_int(313)).add(one())).mul(p1.sub(one()).mul(from_int(353)).add(one()))
    assert(!arnault.is_prime(), "Arnault's pseudoprime")
    assert(n("-7").is_probable_prime(0) == false && one().shl(127).sub(one()).is_probable_prime(0), "no rounds leaves base 2")
}

@test fn random_numbers() {
    assert(none(random_below(zero())) && none(random_below(from_int(-3))) && random_below(one()) == Some(zero()), "the bound")
    let bound = from_int(10).pow(40)
    var seen = Set[Int]()
    for _ in 0..200 {
        let r = random_below(bound) or panic("a bound above zero")
        assert(r.sign() >= 0 && r < bound, "below the bound")
        discard seen.insert(r)
    }
    assert(seen.len() == 200, "and not twice the same in 200 draws from 10^40")
    for _ in 0..200 {
        let r = random_range(from_int(-3), from_int(3)) or panic("a range that is not empty")
        assert(r >= from_int(-3) && r < from_int(3), "inside the range")
    }
    assert(none(random_range(one(), one())) && random_bits(0).is_zero(), "empty ranges")
    for _ in 0..200 { assert(random_bits(70).bit_len() <= 70, "no more bits than asked") }
}

// ---------------------------------------------------------------------
// Python's answers

struct Xor { s: u64 }

fn (x: inout Xor) next() -> u64 {
    x.s = x.s ^ (x.s << 13)
    x.s = x.s ^ (x.s >> 7)
    x.s = x.s ^ (x.s << 17)
    return x.s
}

let sizes: [22]size = [
    0,
    1,
    1,
    1,
    2,
    2,
    3,
    4,
    5,
    8,
    16,
    31,
    32,
    33,
    39,
    40,
    41,
    64,
    79,
    80,
    81,
    120,
]

// The operand generator of scripts/bigint_vectors.py.
fn draw(r: inout Xor) -> Int {
    let count = sizes[size(r.next() % 22)]
    var m = List[u64]()
    for _ in 0..count {
        let k = r.next() % 6
        if k == 0 {
            m.push(0)
        } else if k == 1 {
            m.push(max64)
        } else if k == 2 {
            m.push(1 << 63)
        } else if k == 3 {
            m.push(1)
        } else {
            m.push(r.next())
        }
    }
    trim(&m)
    return make(r.next() & 1 == 1, m)
}

// The text of every result for one case, as the script writes it.
fn case_text(a: Int, b: Int, c: Int, k: size) -> string {
    var sb = strbuf()
    sb.push(f"{a.add(b).to_hex()} {a.sub(b).to_hex()} {a.mul(b).to_hex()} {a.compare(b)}")
    if b.is_zero() {
        sb.push(" div0")
    } else {
        let (qt, rt) = a.div_rem(b)
        let (qf, rf) = a.div_rem_floor(b)
        let (qe, re) = a.div_rem_euclid(b)
        sb.push(f" {qt.to_hex()} {rt.to_hex()} {qf.to_hex()} {rf.to_hex()} {qe.to_hex()} {re.to_hex()} {a.div_ceil(b).to_hex()}")
        assert(qt.mul(b).add(rt) == a && qf.mul(b).add(rf) == a && qe.mul(b).add(re) == a, "q*b + r is a")
        assert(rt.abs() < b.abs() && re.sign() >= 0 && re < b.abs(), "the remainder is smaller than the divisor")
        assert(a.div(b) == qt && a.rem(b) == rt && a.div_floor(b) == qf && a.mod_floor(b) == rf && a.rem_euclid(b) == re, "the single forms agree")
    }
    sb.push(f" {a.gcd(b).to_hex()} {a.lcm(b).to_hex()}")
    sb.push(f" {a.bit_and(b).to_hex()} {a.bit_or(b).to_hex()} {a.bit_xor(b).to_hex()} {a.bit_not().to_hex()}")
    sb.push(f" {a.shl(k).to_hex()} {a.shr(k).to_hex()} {a.bit_len()}")
    let root = a.abs().sqrt() or panic("a root of a magnitude")
    assert(root.mul(root) <= a.abs() && root.add(one()).mul(root.add(one())) > a.abs(), "the root is the floor")
    let cube = a.nth_root(3) or panic("a cube root")
    sb.push(f" {root.to_hex()} {cube.to_hex()} {a.pow(u64(k % 5)).to_hex()}")
    if c.sign() > 0 {
        let e = b.abs().bit_and(one().shl(128).sub(one()))
        let p = a.mod_pow(e, c) or panic("a modulus above zero")
        sb.push(f" {p.to_hex()}")
        match a.mod_inv(c) {
            Some(inv) => {
                sb.push(f" {inv.to_hex()}")
                assert(c == one() || a.mul(inv).rem_euclid(c) == one(), "a * 1/a is 1")
            }
            None      => sb.push(" none")
        }
    } else {
        sb.push(" nomod")
    }
    sb.push(f" {a}\n")
    // What needs no second opinion.
    assert((parse(f"{a}") or panic("parse")) == a && (parse_hex(a.to_hex()) or panic("parse")) == a, "text reads back")
    assert((parse_base(a.to_string_base(7), 7) or panic("parse")) == a, "in base 7 too")
    assert(from_bytes_be(a.to_bytes_be()) == a.abs() && from_bytes_le(a.to_bytes_le()) == a.abs(), "bytes read back")
    let (g, s, t) = a.ext_gcd(b)
    assert(g == a.gcd(b) && s.mul(a).add(t.mul(b)) == g, "Bezout")
    assert(a.add(b).sub(b) == a && a.add(b).hash() == b.add(a).hash(), "a + b - b is a")
    assert(a + b - b == a && s * a + t * b == g, "and with operators")
    assert(a.shl(k).shr(k) == a && a.bit_xor(b).bit_xor(b) == a && a.bit_and(b).bit_or(a.bit_xor(b)) == a.bit_or(b), "bit identities")
    return sb.into_string()
}

fn mix(x: u64, s: string) -> u64 {
    var v = x
    for i in 0..s.len() { v = u64.wrapping_mul(v ^ u64(s[i]), 0x100000001b3) }
    return v
}

@test fn agrees_with_python() {
    var edges = List[Int]()
    for i in 0..edge_values.len() { edges.push(h(edge_values[i])) }
    var sum: u64 = 0xcbf29ce484222325
    var count: size = 0
    var block: size = 0
    var bad: size = 0
    let e = edges.len()
    var r = Xor{ s: 0x9E3779B97F4A7C15 }
    while count < case_count {
        if count < e * e {
            let i = count / e
            let j = count % e
            sum = mix(sum, case_text(edges[i], edges[j], edges[(i + j) % e], (i * 7 + j) % 200))
        } else {
            let a = draw(&r)
            let b = draw(&r)
            let c = draw(&r)
            let k = size(r.next() % 200)
            sum = mix(sum, case_text(a, b, c, k))
        }
        count += 1
        if count % 50 == 0 || count == case_count {
            if sum != block_sums[block] {
                print(f"cases {count - 50}..{count}: the results differ from Python's")
                bad += 1
            }
            block += 1
            sum = 0xcbf29ce484222325
        }
    }
    assert(block == block_sums.len(), "every block was compared")
    assert(bad == 0, f"{bad} blocks differ")
}

@test fn divisions_that_add_back() {
    var i: size = 0
    while i < addback_cases.len() {
        let a = h(addback_cases[i])
        let b = h(addback_cases[i + 1])
        let (q, r) = a.div_rem(b)
        assert(q == h(addback_cases[i + 2]) && r == h(addback_cases[i + 3]), f"case {i / 4}: {a.to_hex()} / {b.to_hex()}")
        i += 4
    }
    assert(i >= 80, "at least twenty of them")
}

@test fn the_karatsuba_threshold() {
    // Products of every size around the threshold against the
    // schoolbook loop, which the smaller sizes of the Python cases
    // have checked.
    var r = Xor{ s: 77 }
    for la in karatsuba_limbs - 2..karatsuba_limbs + 3 {
        for lb in karatsuba_limbs - 2..2 * karatsuba_limbs + 3 {
            var a = List[u64]()
            var b = List[u64]()
            for _ in 0..la { a.push(r.next() | 1) }
            for _ in 0..lb { b.push(r.next() | 1) }
            var want = mul_school(a, b)
            trim(&want)
            assert(cmp_mag(mul_mag(a, b), want) == 0 && cmp_mag(mul_mag(b, a), want) == 0, f"{la} by {lb} limbs")
        }
    }
    // And far above it, with operands of very different sizes.
    var a = List[u64]()
    var b = List[u64]()
    for _ in 0..1000 { a.push(r.next() | 1) }
    for _ in 0..77 { b.push(r.next() | 1) }
    var want = mul_school(a, b)
    trim(&want)
    assert(cmp_mag(mul_mag(a, b), want) == 0, "1000 by 77 limbs")
    let sq = mul_mag(a, a)
    var want2 = mul_school(a, a)
    trim(&want2)
    assert(cmp_mag(sq, want2) == 0, "1000 limbs squared")
}

// Hostile text: seeded mutations of numbers. Whatever the bytes, parse
// returns, and what it accepts reads back as it prints.
@test fn hostile_text() {
    var r = Xor{ s: 4242 }
    let alphabet = "0123456789abcdefABCDEFzZ+-_ .xX\x00\xff\n"
    var accepted: size = 0
    for round in 0..20000 {
        var sb = strbuf()
        let len = size(r.next() % 80)
        if r.next() % 3 == 0 { sb.push_byte('-') }
        for _ in 0..len {
            if r.next() % 12 == 0 {
                sb.push_byte(alphabet[size(r.next() % u64(alphabet.len()))])
            } else {
                sb.push_byte(u8('0') + u8(r.next() % 10))
            }
        }
        let s = sb.into_string()
        let base = int(r.next() % 40)
        match parse_base(s, base) {
            Ok(v)  => {
                accepted += 1
                assert((parse_base(v.to_string_base(base), base) or panic("reparse")) == v, f"round {round}: {s} does not read back")
            }
            Err(e) => assert(e.message().len() > 0, "an error has a message")
        }
    }
    assert(accepted > 1000, "some of them are numbers")
    // A long text costs a multiplication, not its length squared.
    var long = strbuf()
    for i in 0..200000 { long.push_byte(u8('1') + u8(i % 9)) }
    let v = parse(long.into_string()) or panic("digits")
    assert(v.bit_len() == 664383, "200 000 digits")
}

@bench fn mul_256(n: int) {
    let a = random_bits(256)
    let b = random_bits(256)
    for _ in 0..n { discard a.mul(b) }
}

@bench fn mul_2048(n: int) {
    let a = random_bits(2048)
    let b = random_bits(2048)
    for _ in 0..n { discard a.mul(b) }
}

@bench fn mul_16384(n: int) {
    let a = random_bits(16384)
    let b = random_bits(16384)
    for _ in 0..n { discard a.mul(b) }
}

@bench fn div_256(n: int) {
    let a = random_bits(512)
    let b = random_bits(256).with_bit(255, true)
    for _ in 0..n { discard a.div(b) }
}

@bench fn div_2048(n: int) {
    let a = random_bits(4096)
    let b = random_bits(2048).with_bit(2047, true)
    for _ in 0..n { discard a.div(b) }
}

@bench fn div_16384(n: int) {
    let a = random_bits(32768)
    let b = random_bits(16384).with_bit(16383, true)
    for _ in 0..n { discard a.div(b) }
}

@bench fn modpow_256(n: int) {
    let m = random_bits(256).with_bit(255, true).with_bit(0, true)
    let b = random_bits(256)
    let e = random_bits(256)
    for _ in 0..n { discard b.mod_pow(e, m) }
}

@bench fn modpow_2048(n: int) {
    let m = random_bits(2048).with_bit(2047, true).with_bit(0, true)
    let b = random_bits(2048)
    let e = random_bits(2048)
    for _ in 0..n { discard b.mod_pow(e, m) }
}

fn none[T](o: Option[T]) -> bool {
    return match o {
        Some(_) => false
        None    => true
    }
}

fn some[T](o: Option[T]) -> bool { return !none(o) }

fn bad[T, E](r: Result[T, E]) -> bool {
    return match r {
        Ok(_)  => false
        Err(_) => true
    }
}
