// numbers: std/bigint and std/decimal driven by a file of requests, for
// the tests that check them against Python's integers, Go's math/big,
// Python's decimal module and the General Decimal Arithmetic test
// suite.
//
//   numbers FILE
//
// A line of FILE is `big OP A B C`, the operands in decimal, or
// `dec OP MODE SCALE A B`, where MODE names a rounding and B is 0
// when the operation takes one operand. One line is printed for each:
// the result, two results separated by a space for a division, `none`
// where a bigint has none and `error: ` with a word where a decimal
// has none.
import "bigint"
import "decimal"
import "os"
import "strings"

fn show(x: Option[bigint.Int]) -> string {
    return match x {
        Some(v) => f"{v}"
        None    => "none"
    }
}

fn pair(x: (bigint.Int, bigint.Int)) -> string {
    return f"{x.0} {x.1}"
}

fn big(f: List[string]) -> string {
    if f.len() != 5 { return "error: big takes OP A B C" }
    let a = bigint.parse(f[2]) or return "error: A is not a number"
    let b = bigint.parse(f[3]) or return "error: B is not a number"
    let c = bigint.parse(f[4]) or return "error: C is not a number"
    let op = f[1]
    let small = size(c.abs().rem(bigint.from_int(300)).to_u64() or 0)
    if op == "add" { return f"{a.add(b)}" }
    if op == "sub" { return f"{a.sub(b)}" }
    if op == "mul" { return f"{a.mul(b)}" }
    if op == "cmp" { return f"{a.compare(b)} {a == b} {a < b}" }
    if op == "gcd" { return f"{a.gcd(b)} {a.lcm(b)}" }
    if op == "and" { return f"{a.bit_and(b)}" }
    if op == "or" { return f"{a.bit_or(b)}" }
    if op == "xor" { return f"{a.bit_xor(b)}" }
    if op == "not" { return f"{a.bit_not()} {a.neg()} {a.abs()} {a.bit_len()}" }
    if op == "shl" { return f"{a.shl(small)}" }
    if op == "shr" { return f"{a.shr(small)}" }
    if op == "pow" { return f"{a.pow(u64(small % 9))}" }
    if op == "sqrt" { return show(a.sqrt()) }
    if op == "root" { return show(a.nth_root(u64(small % 7))) }
    if op == "modpow" { return show(a.mod_pow(b, c)) }
    if op == "modinv" { return show(a.mod_inv(c)) }
    if op == "prime" { return f"{a.is_prime()}" }
    if op == "hex" { return f"{a.to_hex()} {a.to_string_base(2)} {a.to_string_base(36)}" }
    if op == "egcd" {
        let (g, s, t) = a.ext_gcd(b)
        if s.mul(a).add(t.mul(b)) != g { return "error: the Bezout identity fails" }
        return f"{g}"
    }
    if b.is_zero() { return "none" }
    if op == "divt" { return pair(a.div_rem(b)) }
    if op == "divf" { return pair(a.div_rem_floor(b)) }
    if op == "dive" { return pair(a.div_rem_euclid(b)) }
    if op == "divc" { return f"{a.div_ceil(b)}" }
    return f"error: unknown operation {op}"
}

fn word(e: decimal.Error) -> string {
    return match e {
        Syntax(_)      => "error: syntax"
        Overflow       => "error: overflow"
        DivisionByZero => "error: div0"
        Inexact        => "error: inexact"
        NotFinite      => "error: notfinite"
    }
}

fn shown(r: Result[decimal.Decimal, decimal.Error]) -> string {
    return match r {
        Ok(v)  => f"{v}"
        Err(e) => word(e)
    }
}

fn mode_of(name: string) -> Option[decimal.Rounding] {
    let names: [6]string = ["half_even", "half_up", "down", "up", "ceiling", "floor"]
    for i in 0..names.len() {
        if names[i] == name { return decimal.Rounding.from_ordinal(i) }
    }
    return None
}

fn dec(f: List[string]) -> string {
    if f.len() != 6 { return "error: dec takes OP MODE SCALE A B" }
    let op = f[1]
    let mode = mode_of(f[2]) or return "error: unknown rounding"
    let wanted = strings.parse_int(f[3]) or return "error: SCALE is not a number"
    if wanted < 0 || wanted > 1000 { return "error: SCALE is out of range" }
    let scale = u32(wanted)
    if op == "fromf" {
        let x = strings.parse_float(f[4]) or return "error: A is not a float"
        return shown(decimal.from_f64(x))
    }
    let a = match decimal.parse(f[4]) {
        Ok(v)  => v
        Err(e) => return word(e)
    }
    if op == "parse" { return f"{a}" }
    if op == "round" { return f"{a.round(scale, mode)}" }
    if op == "quant" { return shown(a.quantize(scale, mode)) }
    if op == "norm" { return f"{a.normalize()}" }
    if op == "sci" { return a.to_scientific() }
    if op == "f64" { return f"{a.to_f64():.16e}" }
    if op == "int" {
        return match a.to_i64() {
            Ok(v)  => f"{v}"
            Err(e) => word(e)
        }
    }
    let b = match decimal.parse(f[5]) {
        Ok(v)  => v
        Err(e) => return word(e)
    }
    if op == "add" { return shown(a.add(b)) }
    if op == "sub" { return shown(a.sub(b)) }
    if op == "mul" { return shown(a.mul(b)) }
    if op == "addr" {
        return match a.add(b) {
            Ok(v)  => f"{v.round(scale, mode)}"
            Err(e) => word(e)
        }
    }
    if op == "subr" {
        return match a.sub(b) {
            Ok(v)  => f"{v.round(scale, mode)}"
            Err(e) => word(e)
        }
    }
    if op == "mulr" { return shown(a.mul_round(b, scale, mode)) }
    if op == "cmp" { return f"{a.compare(b)}" }
    if op == "div" { return shown(a.div(b, scale, mode)) }
    if op == "divrem" {
        return match a.div_rem(b) {
            Ok(v)  => f"{v.0} {v.1}"
            Err(e) => word(e)
        }
    }
    return f"error: unknown operation {op}"
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() != 2 {
        eprint("usage: numbers FILE")
        os.exit(2)
    }
    let text = os.read_file(args[1])?
    var out = strbuf()
    for line in strings.lines(text) {
        if line.len() == 0 { continue }
        let f = strings.split(line, " ")
        if f[0] == "big" {
            out.push(big(f))
        } else if f[0] == "dec" {
            out.push(dec(f))
        } else {
            out.push(f"error: unknown kind {f[0]}")
        }
        out.push_byte('\n')
    }
    os.stdout().write(out.into_string())?
    return Ok(())
}
