// Known answers, and the comparison with Python's decimal module:
// vectors_test.aj holds what it answers for cases this file draws
// again (scripts/decimal_vectors.py). internal/cgen compares random
// operations with a running python3 and runs the General Decimal
// Arithmetic test suite.

fn d(s: string) -> Decimal {
    return parse(s) or panic(f"not a number: {s}")
}

fn show(r: Result[Decimal, Error]) -> string {
    return match r {
        Ok(v)  => f"{v}"
        Err(e) => word(e)
    }
}

fn word(e: Error) -> string {
    return match e {
        Syntax(_)      => "error: syntax"
        Overflow       => "error: overflow"
        DivisionByZero => "error: div0"
        Inexact        => "error: inexact"
        NotFinite      => "error: notfinite"
    }
}

@test fn text() {
    assert(f"{d("19.99")}" == "19.99" && f"{d("-0.50")}" == "-0.50" && f"{d("1500")}" == "1500", "plain numbers print as written")
    assert(f"{d(".5")}" == "0.5" && f"{d("5.")}" == "5" && f"{d("+7")}" == "7" && f"{d("007.10")}" == "7.10", "the forms parse takes")
    assert(f"{d("1.5e3")}" == "1500" && f"{d("25E-4")}" == "0.0025" && f"{d("1.50e1")}" == "15.0" && f"{d("1e+2")}" == "100", "exponents")
    assert(f"{d("-0")}" == "0" && f"{d("-0.00")}" == "0.00" && !d("-0.0").is_negative(), "there is no negative zero")
    assert(d("0.10").scale() == 2 && d("0.10").coefficient() == 10 && d("-19.99").coefficient() == -1999, "the parts")
    assert(d("123.450").to_scientific() == "1.23450E+2" && d("0.00015").to_scientific() == "1.5E-4" && d("-7").to_scientific() == "-7E+0", "scientific")
    assert(d("0.00").to_scientific() == "0E-2" && d("100").to_scientific() == "1.00E+2", "zero and trailing zeros")
    assert(f"{d("99999999999999999999999999999999999999")}" == "99999999999999999999999999999999999999", "38 nines")
    assert(f"{d("0.00000000000000000000000000000000000001")}" == "0.00000000000000000000000000000000000001", "the smallest step")
}

@test fn what_is_not_a_number() {
    let bad: [16]string = [
        "",
        "-",
        "+",
        ".",
        "e5",
        "1e",
        "1e+",
        "1.2.3",
        "1,5",
        " 1",
        "1 ",
        "1_000",
        "0x10",
        "inf",
        "NaN",
        "--1",
    ]
    for i in 0..bad.len() { assert(show(parse(bad[i])) == "error: syntax", f"{bad[i]} is not a number") }
    match parse("12.3x") {
        Err(Syntax(at)) => assert(at == 4, "the error says where")
        _               => panic("want a syntax error")
    }
    assert(show(parse("100000000000000000000000000000000000000")) == "error: overflow", "39 digits")
    assert(show(parse("0.000000000000000000000000000000000000001")) == "error: overflow", "39 places")
    assert(show(parse("1e38")) == "error: overflow" && show(parse("1e-39")) == "error: overflow" && show(parse("1e99999999999999999999")) == "error: overflow", "exponents too far")
    assert(show(parse("1.0000000000000000000000000000000000000000000")) == "1.0000000000000000000000000000000000000", "zeros beyond the 38th digit are dropped")
    assert(show(parse("0e99999999999999999999")) == "0" && show(parse("0e-99999999999999999999")) == "0.00000000000000000000000000000000000000", "zero is zero at any exponent")
    assert(show(parse("0.3333333333333333333333333333333333333333")) == "error: overflow", "nothing is rounded on the way in")
}

@test fn exact_arithmetic() {
    assert(show(d("0.1").add(d("0.2"))) == "0.3", "the sum floats get wrong")
    assert(show(d("1.50").add(d("2.5"))) == "4.00" && show(d("1.50").sub(d("1.5"))) == "0.00", "the larger scale is kept")
    assert(show(d("1.5").mul(d("0.25"))) == "0.375" && show(d("-2").mul(d("0.50"))) == "-1.00", "a product has the sum of the scales")
    assert(show(d("19.99").mul(from_int(3))) == "59.97", "money by a count")
    let top = d("99999999999999999999999999999999999999")
    assert(show(top.add(one())) == "error: overflow" && show(top.neg().sub(one())) == "error: overflow", "past 38 digits is an error")
    assert(show(top.add(top.neg())) == "0" && show(top.sub(one())) == "99999999999999999999999999999999999998", "and inside them exact")
    assert(show(d("1e19").mul(d("1e19"))) == "error: overflow" && show(d("1e18").mul(d("1e19"))) == "10000000000000000000000000000000000000", "products")
    assert(show(d("1.0000000000000000000").mul(d("1.0000000000000000000"))) == "1.0000000000000000000000000000000000000", "zeros give way before a result overflows")
    assert(show(d("0.0000000000000000001").mul(d("0.00000000000000000001"))) == "error: overflow", "a product too fine for 38 places")
    assert(show(d("1e30").add(d("0.00000010"))) == "1000000000000000000000000000000.0000001", "39 digits fit when the last is a zero to drop")
    assert(show(d("1e30").add(d("0.00000001"))) == "error: overflow", "and not otherwise")
}

@test fn division() {
    let third = one().div(from_int(3), 4, Rounding.HalfEven)
    assert(show(third) == "0.3333" && show(from_int(2).div(from_int(3), 4, Rounding.HalfEven)) == "0.6667", "to a scale")
    assert(show(from_int(1).div(from_int(8), 2, Rounding.HalfEven)) == "0.12" && show(from_int(3).div(from_int(8), 2, Rounding.HalfEven)) == "0.38", "ties to even")
    assert(show(from_int(1).div(from_int(8), 2, Rounding.HalfUp)) == "0.13" && show(from_int(-1).div(from_int(8), 2, Rounding.HalfUp)) == "-0.13", "ties away from zero")
    assert(show(d("59.97").div(from_int(7), 2, Rounding.HalfEven)) == "8.57", "money by a count")
    assert(show(one().div(zero(), 2, Rounding.Down)) == "error: div0" && show(zero().div(zero(), 2, Rounding.Down)) == "error: div0", "by zero")
    assert(show(one().div(from_int(3), 39, Rounding.Down)) == "error: overflow", "a scale above 38")
    assert(show(one().div(from_int(3), 38, Rounding.Down)) == "0.33333333333333333333333333333333333333", "38 threes")
    assert(show(d("1e37").div(d("0.01"), 0, Rounding.Down)) == "error: overflow", "a quotient too large")
    let (q, r) = d("7.5").div_rem(from_int(2)) or panic("div_rem")
    assert(f"{q} {r}" == "3 1.5", "the whole quotient and the rest")
    let (q2, r2) = d("-7.5").div_rem(from_int(2)) or panic("div_rem")
    assert(f"{q2} {r2}" == "-3 -1.5" && show(d("-7.5").rem(d("0.4"))) == "-0.3", "cut towards zero, the rest with the sign of the dividend")
    assert(show(d("1").rem(zero())) == "error: div0", "by zero")
}

@test fn rounding_modes() {
    // Python's table: each mode over the same numbers at one place.
    let xs: [8]string = ["2.5", "1.5", "0.5", "-0.5", "-1.5", "-2.5", "1.1", "-1.1"]
    let want: [6]string = [
        "2 2 0 0 -2 -2 1 -1",
        "3 2 1 -1 -2 -3 1 -1",
        "2 1 0 0 -1 -2 1 -1",
        "3 2 1 -1 -2 -3 2 -2",
        "3 2 1 0 -1 -2 2 -1",
        "2 1 0 -1 -2 -3 1 -2",
    ]
    for m in 0..Rounding.count() {
        let mode = Rounding.from_ordinal(m) or panic("mode")
        var sb = strbuf()
        for i in 0..xs.len() {
            if i > 0 { sb.push(" ") }
            sb.push(f"{d(xs[i]).round(0, mode)}")
        }
        assert(sb.into_string() == want[size(m)], f"mode {m}")
    }
    assert(f"{d("2.675").round(2, Rounding.HalfEven)}" == "2.68" && f"{d("2.665").round(2, Rounding.HalfEven)}" == "2.66", "the tie a float cannot hold")
    assert(f"{d("9.995").round(2, Rounding.HalfUp)}" == "10.00" && f"{d("1.5").round(5, Rounding.Up)}" == "1.5", "a carry; and nothing to round")
    assert(show(d("1.5").quantize(4, Rounding.Down)) == "1.5000" && show(d("1.23456").quantize(2, Rounding.Down)) == "1.23", "quantize sets the scale")
    assert(show(d("1e30").quantize(10, Rounding.Down)) == "error: overflow" && show(one().quantize(39, Rounding.Down)) == "error: overflow", "when it fits")
    assert(f"{d("1.500").normalize()}" == "1.5" && f"{d("200").normalize()}" == "200" && f"{d("0.000").normalize()}" == "0", "normalize")
    assert(f"{d("-1.5").trunc()} {d("-1.5").floor()} {d("-1.5").ceil()} {d("1.5").floor()} {d("1.5").ceil()}" == "-1 -2 -1 1 2", "to whole numbers")
    assert(show(d("1.005").mul_round(d("1.005"), 4, Rounding.HalfEven)) == "1.0100" && show(d("1.5").mul_round(d("1.5"), 1, Rounding.HalfEven)) == "2.2", "mul_round")
    assert(show(d("1e19").mul_round(d("1e19"), 0, Rounding.Down)) == "error: overflow", "and its overflow")
    assert(show(d("0.00000000000000000001").mul_round(d("0.0000000000000000000000001"), 38, Rounding.Up)) == "0.00000000000000000000000000000000000001", "a product far below the scale, rounded up")
}

@test fn comparison_hash_and_format() {
    assert(d("1.50") == d("1.5") && d("1.50") != d("1.51") && d("0.00") == zero() && d("-0") == zero(), "equal values at different scales")
    assert(d("1.5") < d("1.51") && d("-2") < d("-1.99") && d("-1") < d("0.000") && d("10") > d("9.99999"), "the order")
    assert(d("1e37").compare(d("0.00000000000000000000000000000000000001")) == 1, "the two ends against each other")
    assert(d("99999999999999999999999999999999999999") > d("9999999999999999999999999999999999999.9"), "38 digits against 38 digits at another scale")
    var m = Map[Decimal, string]()
    m.insert(d("1.50"), "a")
    m.insert(d("1.5"), "b")
    m.insert(d("-1.5"), "c")
    assert(m.len() == 2 && (m.get(d("1.500")) or "") == "b", "a Map key")
    assert(d("1.50").hash() == d("1.5").hash() && d("0.00").hash() == zero().hash(), "equal values hash alike")
    assert(f"[{d("-12.340")}]" == "[-12.340]", "an f-string")
}

@test fn integers_and_floats() {
    assert(f"{from_int(-42)}" == "-42" && f"{from_u64(18446744073709551615)}" == "18446744073709551615", "from integers")
    assert(f"{from_i64(-9223372036854775808)}" == "-9223372036854775808", "the least i64")
    assert(show(from_i128(170141183460469231731687303715884105727)) == "error: overflow" && show(from_u128(99999999999999999999999999999999999999)) == "99999999999999999999999999999999999999", "128 bits hold more than 38 digits")
    assert(show(from_parts(-1999, 2)) == "-19.99" && show(from_parts(1, 39)) == "error: overflow", "from_parts")
    assert((d("42.00").to_i64() or 0) == 42 && (d("-7").to_int() or 0) == -7, "whole numbers convert")
    assert(bad(d("42.5").to_i64()) && bad(d("9223372036854775808").to_i64()) && (d("9223372036854775807").to_i64() or 0) == 9223372036854775807, "and others are errors")
    assert((d("-170141183460469231731687303715884105.000").to_i128() or 0) == -170141183460469231731687303715884105, "i128")
    assert(d("0.1").to_f64() == 0.1 && d("-2.5").to_f64() == -2.5 && d("1e22").to_f64() == 1.0e22 && zero().to_f64() == 0.0, "to floats")
    assert(show(from_f64(0.1)) == "0.1" && show(from_f64(2.675)) == "2.675" && show(from_f64(-1.0e22)) == "-10000000000000000000000", "the shortest digits that read back")
    assert(show(from_f64(100.0)) == "100" && show(from_f64(0.0)) == "0" && show(from_f64(1.0 / 3.0)) == "0.3333333333333333", "more floats")
    assert(show(from_f64(1.0e-40)) == "0.00000000000000000000000000000000000000" && show(from_f64(1.5e-38)) == "0.00000000000000000000000000000000000002", "past the 38th place a float rounds")
    assert(show(from_f64(1.0e38)) == "error: overflow" && show(from_f64(0.0 / 0.0)) == "error: notfinite" && show(from_f64(1.0e308 * 10.0)) == "error: notfinite", "what does not fit")
}

fn bad[T](r: Result[T, Error]) -> bool {
    return match r {
        Ok(_)  => false
        Err(_) => true
    }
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

// The operand generator of scripts/decimal_vectors.py.
fn draw(r: inout Xor) -> Decimal {
    let kind = r.next() % 6
    let n = size(1 + r.next() % 38)
    let x = r.next()
    let y = r.next()
    var coeff: u128 = 0
    if kind == 0 {
        coeff = (u128(x) | (u128(y) << 64)) % pow10[n]
    } else if kind == 1 {
        coeff = u128(x % 10000000)
    } else if kind == 2 {
        coeff = pow10[n] - 1
    } else if kind == 3 {
        coeff = pow10[n - 1]
    } else if kind == 4 {
        coeff = u128(x % 1000000) * 10 + 5
    } else {
        coeff = u128(x) % pow10[1 + n % 18]
    }
    let s = u32(r.next() % 39)
    var scale = s
    if kind == 1 {
        scale = 2
    } else if s % 2 == 0 {
        scale = s % 7
    }
    let neg = r.next() & 1 == 1
    return make(neg, coeff, scale)
}

fn pair(r: Result[(Decimal, Decimal), Error]) -> string {
    return match r {
        Ok(v)  => f"{v.0} {v.1}"
        Err(e) => word(e)
    }
}

fn case_text(a: Decimal, b: Decimal, mode: Rounding, scale: u32) -> string {
    var sb = strbuf()
    sb.push(f"{show(a.add(b))} {show(a.sub(b))} {show(a.mul(b))} {show(a.mul_round(b, scale, mode))} {show(a.div(b, scale, mode))}")
    sb.push(f" {pair(a.div_rem(b))} {a.compare(b)} {a.round(scale, mode)} {show(a.quantize(scale, mode))} {a.normalize()}")
    sb.push(f" {a.to_scientific()} {a.to_f64():.16e}")
    match a.to_i64() {
        Ok(v)  => sb.push(f" {v}\n")
        Err(e) => sb.push(f" {word(e)}\n")
    }
    // What needs no second opinion.
    assert(d(f"{a}") == a && d(f"{a}").scale() == a.scale() && d(a.to_scientific()) == a, "text reads back")
    assert(a.compare(b) == -b.compare(a) && (a == b) == (a.compare(b) == 0), "the order is one order")
    if a == b { assert(a.hash() == b.hash(), "equal values hash alike") }
    if let Ok(sum) = a.add(b) { assert(show(sum.sub(b)) == f"{sum.sub(b) or zero()}" && (sum.sub(b) or a) == a, "a + b - b is a") }
    return sb.into_string()
}

fn mix(x: u64, s: string) -> u64 {
    var v = x
    for i in 0..s.len() { v = u64.wrapping_mul(v ^ u64(s[i]), 0x100000001b3) }
    return v
}

@test fn agrees_with_python() {
    var r = Xor{ s: 0xD1B54A32D192ED03 }
    var sum: u64 = 0xcbf29ce484222325
    var bad_blocks: size = 0
    for i in 0..case_count {
        let a = draw(&r)
        let b = draw(&r)
        let mode = Rounding.from_ordinal(r.next() % 6) or panic("mode")
        var scale = u32(r.next() % 39)
        if scale % 3 != 0 { scale = scale % 5 }
        sum = mix(sum, case_text(a, b, mode, scale))
        if (i + 1) % 50 == 0 {
            if sum != block_sums[i / 50] {
                print(f"cases {i - 49}..{i}: the results differ from Python's")
                bad_blocks += 1
            }
            sum = 0xcbf29ce484222325
        }
    }
    assert(bad_blocks == 0, f"{bad_blocks} blocks differ")
}

// Hostile text: seeded mutations of numbers. Whatever the bytes, parse
// returns, and what it accepts prints and reads back the same.
@test fn hostile_text() {
    var r = Xor{ s: 99 }
    let alphabet = "0123456789..eE+-_ ,xnaif\x00\xff"
    var accepted: size = 0
    for round in 0..40000 {
        var sb = strbuf()
        let len = size(r.next() % 60)
        for _ in 0..len {
            if r.next() % 6 == 0 {
                sb.push_byte(alphabet[size(r.next() % u64(alphabet.len()))])
            } else {
                sb.push_byte(u8('0') + u8(r.next() % 10))
            }
        }
        let s = sb.into_string()
        match parse(s) {
            Ok(v)  => {
                accepted += 1
                let again = d(f"{v}")
                assert(again == v && again.scale() == v.scale(), f"round {round}: {s} does not read back")
            }
            Err(e) => assert(e.message().len() > 0, "an error has a message")
        }
    }
    assert(accepted > 2000, "some of them are numbers")
    // Long texts cost their length and allocate nothing that grows.
    var zeros = strbuf()
    zeros.push("0.")
    for _ in 0..2000000 { zeros.push_byte('0') }
    assert(show(parse(zeros.into_string())) == "0.00000000000000000000000000000000000000", "two million zeros are zero")
    var nines = strbuf()
    for _ in 0..2000000 { nines.push_byte('9') }
    assert(show(parse(nines.into_string())) == "error: overflow", "two million nines do not fit")
    var far = strbuf()
    far.push("1e")
    for _ in 0..100000 { far.push_byte('9') }
    assert(show(parse(far.into_string())) == "error: overflow", "an exponent of 100 000 digits")
}

@bench fn add_money(n: int) {
    let a = d("19.99")
    var total = zero()
    for _ in 0..n { total = total.add(a) or zero() }
}

@bench fn mul_money(n: int) {
    let a = d("19.99")
    let b = d("1.0825")
    for _ in 0..n { discard a.mul(b) }
}

@bench fn div_money(n: int) {
    let a = d("59.97")
    let b = d("7")
    for _ in 0..n { discard a.div(b, 2, Rounding.HalfEven) }
}

@bench fn mul_round_wide(n: int) {
    let a = d("12345678901234567890.123456789")
    let b = d("98765432109876543210.987654321")
    for _ in 0..n { discard a.mul_round(b, 6, Rounding.HalfEven) }
}
