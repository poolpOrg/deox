// Integers of any size, exact decimals and Unicode text together: the
// expected output is Python's (cgen_test.go says how).
import "bigint"
import "decimal"
import "unicode"

fn hex_of(s: string) -> string {
    var sb = strbuf()
    var i: size = 0
    while i < s.len() {
        let (r, n) = unicode.decode_rune(s, i)
        if i > 0 { sb.push(" ") }
        sb.push(f"{u32(r):04X}")
        i += n
    }
    return sb.into_string()
}

fn money(d: Result[decimal.Decimal, decimal.Error]) -> string {
    return match d {
        Ok(v)  => f"{v}"
        Err(e) => e.message()
    }
}

fn dec(s: string) -> decimal.Decimal {
    return decimal.parse(s) or panic(f"not a decimal: {s}")
}

fn main() {
    var f = bigint.one()
    for i in 1..=40 { f = f.mul(bigint.from_int(i)) }
    print(f"40! = {f}")
    let p = bigint.one().shl(127).sub(bigint.one())
    print(f"2^127-1 = {p} prime {p.is_prime()} bits {p.bit_len()}")
    let m = bigint.from_int(10).pow(30).add(bigint.from_int(57))
    print(f"3^(40!) mod (10^30+57) = {bigint.from_int(3).mod_pow(f, m) or bigint.zero()}")
    let a = bigint.parse("-123456789012345678901234567890") or bigint.zero()
    let b = bigint.from_int(987654321)
    let (qf, rf) = a.div_rem_floor(b)
    print(f"floor {qf} {rf} trunc {a.div(b)} {a.rem(b)} euclid {a.div_euclid(b)} {a.rem_euclid(b)}")
    print(f"gcd {f.gcd(m.mul(bigint.from_int(1000)))} sqrt {f.sqrt() or bigint.zero()} hex {a.to_hex()} and {a.bit_and(bigint.from_int(0xFFFF))}")
    print(f"order {a < b} {a == a.neg().neg()} {b.compare(a)}")

    let price = dec("19.99")
    let total = price.mul(decimal.from_int(3)) or decimal.zero()
    print(f"{money(dec("0.1").add(dec("0.2")))} {total} {money(total.div(decimal.from_int(7), 2, decimal.Rounding.HalfEven))}")
    let x = dec("2.675")
    print(f"{x.round(2, decimal.Rounding.HalfEven)} {x.round(2, decimal.Rounding.Down)} {money(x.quantize(5, decimal.Rounding.HalfUp))} {x.neg().round(0, decimal.Rounding.Floor)} {x.to_scientific()}")
    print(f"{money(decimal.one().div(decimal.zero(), 2, decimal.Rounding.Down))}; {money(decimal.parse("1e38"))}; {dec("1.50") == dec("1.5")}")

    let s = "Ame\u{301}lie 🇫🇷 한글 ﬁn"
    let nfc = unicode.normalize(s, unicode.Form.Nfc)
    let nfkd = unicode.normalize(s, unicode.Form.Nfkd)
    print(f"{s.len()} {nfc.len()} {nfkd.len()} {unicode.grapheme_count(s)} {unicode.width(s)} {unicode.is_normalized(s, unicode.Form.Nfc)}")
    print(hex_of(nfc))
    print(hex_of(nfkd))
    print(f"{unicode.fold_string("Straße ΣΑΣ")} {unicode.caseless_equal("STRASSE", "straße")} {unicode.category('€').name()} {unicode.script('한')}")
}
