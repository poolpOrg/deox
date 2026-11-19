// Arithmetic on a type of the program's own: + - * / % call the methods
// add, sub, mul, div and rem, and unary minus calls neg. Both operands
// have the type, are borrowed, and a new value comes back; a += b is
// a = a + b. Nothing traps unless the method does.
struct Vec {
    x: f64
    y: f64
}

fn (a: Vec) add(b: Vec) -> Vec {
    return Vec{ x: a.x + b.x, y: a.y + b.y }
}

fn (a: Vec) sub(b: Vec) -> Vec {
    return Vec{ x: a.x - b.x, y: a.y - b.y }
}

fn (a: Vec) mul(b: Vec) -> Vec {
    return Vec{ x: a.x * b.x, y: a.y * b.y }
}

fn (a: Vec) neg() -> Vec {
    return Vec{ x: -a.x, y: -a.y }
}

fn (a: Vec) scale(k: f64) -> Vec {
    return Vec{ x: a.x * k, y: a.y * k }
}

// A number that owns its digits: the operands are read where they lie
// and the result is a new value, dropped like any other.
struct Big {
    digits: List[u8]  // least significant first, base 10
    tag: string
}

fn (b: own Big) drop() {
    if b.tag.len() > 0 {
        print(f"drop {b.tag}")
    }
}

fn Big.of(n: u64, tag: string) -> Big {
    var digits = List[u8]()
    var rest = n
    while rest > 0 {
        digits.push(u8(rest % 10))
        rest /= 10
    }
    return Big{ digits: digits, tag: tag.copy() }
}

fn (a: Big) add(b: Big) -> Big {
    var out = List[u8]()
    var carry: u8 = 0
    var i: size = 0
    while i < a.digits.len() || i < b.digits.len() || carry > 0 {
        let s = (a.digits.get(i) or 0) + (b.digits.get(i) or 0) + carry
        out.push(s % 10)
        carry = s / 10
        i += 1
    }
    return Big{ digits: out, tag: "" }
}

fn (a: Big) mul(b: Big) -> Big {
    var out = List.filled(a.digits.len() + b.digits.len(), u8(0))
    for i in 0..a.digits.len() {
        var carry: u16 = 0
        for j in 0..b.digits.len() {
            let cur = u16(out[i + j]) + u16(a.digits[i]) * u16(b.digits[j]) + carry
            out[i + j] = u8(cur % 10)
            carry = cur / 10
        }
        out[i + b.digits.len()] = u8(carry)
    }
    while out.len() > 0 && out[out.len() - 1] == 0 {
        discard out.pop()
    }
    return Big{ digits: out, tag: "" }
}

fn (a: Big) format() -> string {
    if a.digits.len() == 0 {
        return "0"
    }
    var s = strbuf()
    var i = a.digits.len()
    while i > 0 {
        i -= 1
        s.push_byte('0' + a.digits[i])
    }
    return s.into_string()
}

// A named type over an array keeps the array's indexing and gets + too.
type Rgb = [3]u8

fn (a: Rgb) add(b: Rgb) -> Rgb {
    var out: Rgb = [0, 0, 0]
    for i in 0..3 {
        out[size(i)] = u8.saturating_add(a[size(i)], b[size(i)])
    }
    return out
}

struct Account {
    balance: Big
    moved: Vec
}

fn factorial(n: u64) -> Big {
    var acc = Big.of(1, "")
    for i in 1..=n {
        acc *= Big.of(i, "")
    }
    return acc
}

fn sum(xs: []Vec) -> Vec {
    var total = Vec{ x: 0.0, y: 0.0 }
    for v in xs {
        total += v
    }
    return total
}

fn main() {
    let a = Vec{ x: 1.0, y: 2.0 }
    let b = Vec{ x: 0.5, y: -1.0 }
    let c = a + b * a - -b
    print(f"{c.x} {c.y} {(a - a).x} {(-a).y} {(a + b).scale(2.0).x}")
    var d = a
    d += b
    d -= a + a
    d *= Vec{ x: 2.0, y: 2.0 }
    print(f"{d.x} {d.y} {sum([a, b, c]).y}")
    let x = Big.of(999, "x")
    let y = Big.of(1, "y")
    let z = x + y
    print(f"{z} {x + x + y} {x * x} {factorial(25)}")
    var acct = Account{ balance: Big.of(100, "balance"), moved: a }
    acct.balance += Big.of(23, "deposit")
    acct.moved += b
    print(f"{acct.balance} {acct.moved.x}")
    let grey: Rgb = [100, 150, 200]
    let lit = grey + grey
    print(f"{lit[0]} {lit[1]} {lit[2]}")
    print("end")
}
