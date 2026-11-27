// big: arbitrary-precision unsigned integers, and a few things to do
// with them.
//
//   big fact N       N factorial
//   big fib N        the Nth Fibonacci number
//   big pow2 N       two to the Nth
//   big e N          e to N decimal places
//   big pi N         pi to N decimal places
//   big selftest     known values and identities
//
// A Big is a list of 32-bit limbs, least significant first, with no
// zero limb at the top, so zero is the empty list and two equal numbers
// have equal lists. Sums and differences carry with the wrapping
// operations; products go through u64, which holds a limb times a limb
// plus two carries exactly. e and pi are fixed-point series: the
// number scaled by a power of ten, a few guard digits past the ones
// printed.
import "os"
import "strings"

struct Big : Formattable {
    limbs: List[u32]
}

fn big(n: u64) -> Big {
    mut limbs = List[u32]()
    mut rest = n
    while rest > 0 {
        limbs.push(u32.truncate(rest))
        rest >>= 32
    }
    return Big{ limbs: limbs }
}

// normal drops the zero limbs at the top.
fn normal(limbs: own List[u32]) -> Big {
    mut out = limbs
    while out.len() > 0 && out[out.len() - 1] == 0 { discard out.pop() }
    return Big{ limbs: out }
}

fn (a: Big) limb(i: size) -> u32 {
    return a.limbs.get(i) or 0
}

fn (a: Big) is_zero() -> bool {
    return a.limbs.len() == 0
}

// equals is what == calls.
fn (a: Big) equals(b: Big) -> bool {
    return a.cmp(b) == 0
}

// cmp is -1, 0 or 1 as a is below, equal to or above b.
fn (a: Big) cmp(b: Big) -> int {
    if a.limbs.len() != b.limbs.len() {
        return if a.limbs.len() < b.limbs.len() { -1 } else { 1 }
    }
    mut i = a.limbs.len()
    while i > 0 {
        i -= 1
        if a.limbs[i] != b.limbs[i] {
            return if a.limbs[i] < b.limbs[i] { -1 } else { 1 }
        }
    }
    return 0
}

fn (a: Big) add(b: Big) -> Big {
    let n = if a.limbs.len() > b.limbs.len() { a.limbs.len() } else { b.limbs.len() }
    mut out = List[u32]()
    mut carry: u32 = 0
    for i in 0..n {
        let x = a.limb(i)
        let partial = u32.wrapping_add(x, b.limb(i))
        let sum = u32.wrapping_add(partial, carry)
        // At most one of the two additions wraps.
        carry = if partial < x || sum < partial { 1 } else { 0 }
        out.push(sum)
    }
    if carry > 0 { out.push(carry) }
    return Big{ limbs: out }
}

// sub is a - b, or None when b is the larger: there are no negatives.
fn (a: Big) sub(b: Big) -> Option[Big] {
    if a.cmp(b) < 0 { return None }
    mut out = List[u32]()
    mut owed: u32 = 0
    for i in 0..a.limbs.len() {
        let x = a.limb(i)
        let y = b.limb(i)
        let (partial, under) = match u32.checked_sub(x, y) {
            Some(d) => (d, false)
            None    => (u32.wrapping_sub(x, y), true)
        }
        out.push(u32.wrapping_sub(partial, owed))
        owed = if under || partial < owed { 1 } else { 0 }
    }
    return Some(normal(out))
}

// mul is the schoolbook product: every limb of a times every limb of b.
fn (a: Big) mul(b: Big) -> Big {
    mut out = List[u32]()
    for _ in 0..a.limbs.len() + b.limbs.len() { out.push(0) }
    for i in 0..a.limbs.len() {
        mut carry: u64 = 0
        let x = u64(a.limbs[i])
        for j in 0..b.limbs.len() {
            let t = x * u64(b.limbs[j]) + u64(out[i + j]) + carry
            out[i + j] = u32.truncate(t)
            carry = t >> 32
        }
        out[i + b.limbs.len()] = u32.truncate(carry)
    }
    return normal(out)
}

fn (a: Big) mul_small(m: u32) -> Big {
    mut out = List[u32]()
    mut carry: u64 = 0
    for limb in a.limbs {
        let t = u64(limb) * u64(m) + carry
        out.push(u32.truncate(t))
        carry = t >> 32
    }
    if carry > 0 { out.push(u32.truncate(carry)) }
    return normal(out)
}

// divmod_small is the quotient and remainder by d, which is not zero.
fn (a: Big) divmod_small(d: u32) -> (Big, u32) {
    mut out = List[u32]()
    for _ in 0..a.limbs.len() { out.push(0) }
    mut rem: u64 = 0
    mut i = a.limbs.len()
    while i > 0 {
        i -= 1
        let cur = rem << 32 | u64(a.limbs[i])
        out[i] = u32.truncate(cur / u64(d))
        rem = cur % u64(d)
    }
    return (normal(out), u32.truncate(rem))
}

fn (a: Big) div_small(d: u32) -> Big {
    let (q, _) = a.divmod_small(d)
    return q
}

// pow is a to the nth by squaring.
fn (a: Big) pow(n: size) -> Big {
    mut result = big(1)
    mut square = a.copy()
    mut left = n
    while left > 0 {
        if left & 1 == 1 { result = result.mul(square) }
        left >>= 1
        if left > 0 { square = square.mul(square) }
    }
    return result
}

// format is the decimal digits, nine at a time from the bottom.
fn (a: Big) format() -> string {
    if a.is_zero() { return "0" }
    mut chunks = List[u32]()
    mut rest = a.copy()
    while !rest.is_zero() {
        let (q, r) = rest.divmod_small(1000000000)
        chunks.push(r)
        rest = q
    }
    mut out = strbuf()
    mut first = true
    while let Some(c) = chunks.pop() {
        out.push(if first { f"{c}" } else { f"{c:09}" })
        first = false
    }
    return out.into_string()
}

fn parse(s: string) -> Option[Big] {
    if s.len() == 0 { return None }
    mut out = big(0)
    for i in 0..s.len() {
        let c = s[i]
        if c < '0' || c > '9' { return None }
        out = out.mul_small(10).add(big(u64(c - '0')))
    }
    return Some(out)
}

fn factorial(n: size) -> Big {
    mut out = big(1)
    for k in 2..=n { out = out.mul_small(u32(k)) }
    return out
}

fn fibonacci(n: size) -> Big {
    mut a = big(0)
    mut b = big(1)
    for _ in 0..n {
        let next = a.add(b)
        a = b
        b = next
    }
    return a
}

let guard: size = 10

// fixed shows a number scaled by ten to the places + guard as a
// decimal fraction with `places` digits, the guard digits cut off.
fn fixed(scaled: Big, places: size) -> string {
    let whole = scaled.div_small(1000000000).div_small(10).format()
    if places == 0 { return whole }
    let split = whole.len() - places
    return f"{whole[..split]}.{whole[split..]}"
}

// e is the sum of 1/k!: each term is the one before divided by k.
fn e_digits(places: size) -> string {
    let one = big(10).pow(places + guard)
    mut sum = one.copy()
    mut term = one
    mut k: u32 = 1
    while !term.is_zero() {
        term = term.div_small(k)
        sum = sum.add(term)
        k += 1
    }
    return fixed(sum, places)
}

// atan_inv is the arctangent of 1/x, scaled: 1/x - 1/3x^3 + 1/5x^5 ...
// The terms that add and the terms that subtract are summed apart, as
// a Big cannot go below zero on the way.
fn atan_inv(x: u32, one: Big) -> Big {
    mut plus = big(0)
    mut minus = big(0)
    mut power = one.div_small(x)
    mut k: u32 = 0
    while !power.is_zero() {
        let term = power.div_small(2 * k + 1)
        if k % 2 == 0 { plus = plus.add(term) } else { minus = minus.add(term) }
        power = power.div_small(x * x)
        k += 1
    }
    return plus.sub(minus) or panic("atan_inv: negative")
}

// Machin: pi = 16 atan(1/5) - 4 atan(1/239).
fn pi_digits(places: size) -> string {
    let one = big(10).pow(places + guard)
    let a = atan_inv(5, one).mul_small(16)
    let b = atan_inv(239, one).mul_small(4)
    return fixed(a.sub(b) or panic("pi: negative"), places)
}

fn check(name: string, ok: bool) {
    print(f"{name}: {if ok { "ok" } else { "FAILED" }}")
}

fn selftest() {
    print(f"100! = {factorial(100)}")
    print(f"fib(300) = {fibonacci(300)}")
    print(f"2^512 = {big(2).pow(512)}")
    print(f"e = {e_digits(60)}")
    print(f"pi = {pi_digits(60)}")
    let a = parse("123456789012345678901234567890123456789") or panic("parse a")
    let b = parse("987654321098765432109876543210") or panic("parse b")
    let c = big(4294967295)
    print(f"a = {a}")
    print(f"a + b = {a.add(b)}")
    print(f"a * b = {a.mul(b)}")
    let (q, r) = a.divmod_small(1000003)
    print(f"a / 1000003 = {q} remainder {r}")
    check("(a + b) - b == a", (a.add(b).sub(b) or big(0)) == a)
    check("b - a is refused", match b.sub(a) {
        Some(_) => false
        None    => true
    })
    check("a - a == 0", (a.sub(a) or big(1)).is_zero())
    check("a * b == b * a", a.mul(b) == b.mul(a))
    check("(a + b) * c == a * c + b * c", a.add(b).mul(c) == a.mul(c).add(b.mul(c)))
    let (back, left) = a.mul(c).divmod_small(4294967295)
    check("(a * c) / c == a", back == a && left == 0)
    check("q * 1000003 + r == a", q.mul_small(1000003).add(big(u64(r))) == a)
    check("parse(format(a * b)) == a * b", (parse(a.mul(b).format()) or big(0)) == a.mul(b))
    check("carry runs to the top", big(18446744073709551615).add(big(1)).format() == "18446744073709551616")
    check("borrow runs to the top", (big(2).pow(96).sub(big(1)) or big(0)).format() == "79228162514264337593543950335")
    check("30! == 2^26 * 3^14 * 5^7 * 7^4 * 11^2 * 13^2 * 17 * 19 * 23 * 29", factorial(30) == (big(2).pow(26).mul(big(3).pow(14)).mul(big(5).pow(7)).mul(big(7).pow(4)).mul(big(121 * 169 * 17 * 19 * 23 * 29))))
    check("fib(90) + fib(91) == fib(92)", fibonacci(90).add(fibonacci(91)) == big(7540113804746346429))
    check("not a number", match parse("12x") {
        Some(_) => false
        None    => true
    })
}

fn main() {
    let args = os.args()
    let cmd = args.get(1) or ""
    if args.len() == 2 && cmd == "selftest" {
        selftest()
        return
    }
    let n = strings.parse_int(args.get(2) or "") or -1
    if args.len() != 3 || n < 0 || n > 100000 {
        eprint("usage: big fact N | fib N | pow2 N | e N | pi N | selftest")
        os.exit(2)
    }
    match cmd {
        "fact" => print(f"{factorial(size(n))}")
        "fib"  => print(f"{fibonacci(size(n))}")
        "pow2" => print(f"{big(2).pow(size(n))}")
        "e"    => print(e_digits(size(n)))
        "pi"   => print(pi_digits(size(n)))
        _      => {
            eprint(f"big: unknown command {cmd}")
            os.exit(2)
        }
    }
}
