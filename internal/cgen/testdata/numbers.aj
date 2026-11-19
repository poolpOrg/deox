// numbers: std/bigint driven by a file of requests, for the test that
// checks it against Python's integers and Go's math/big.
//
//   numbers FILE
//
// Each line of FILE is `big OP A B C`, the operands in decimal. One
// line is printed for each: the result in decimal, two results
// separated by a space for a division, `none` where there is none.
import "bigint"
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
        } else {
            out.push(f"error: unknown kind {f[0]}")
        }
        out.push_byte('\n')
    }
    os.stdout().write(out.into_string())?
    return Ok(())
}
