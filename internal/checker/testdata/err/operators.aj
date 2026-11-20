// What an operator on a user type refuses: there is no conversion of an
// operand, one method per operator, and the operands are borrowed like
// those of any call.
struct Vec {
    x: f64
    y: f64
}

fn (a: Vec) add(b: Vec) -> Vec {
    return Vec{ x: a.x + b.x, y: a.y + b.y }
}

fn (a: Vec) mul(k: f64) -> Vec {
    return Vec{ x: a.x * k, y: a.y * k }
}

fn (a: inout Vec) sub(b: Vec) -> Vec {
    a.x -= b.x
    return Vec{ x: a.x, y: a.y }
}

struct Bag {
    items: List[int]
}

fn (b: inout Bag) add(x: int) {
    b.items.push(x)
}

struct Plain {
    n: int
}

fn grow(v: inout Vec) -> Vec {
    v.x += 1.0
    return Vec{ x: v.x, y: v.y }
}

fn main() {
    var a = Vec{ x: 1.0, y: 2.0 }
    let b = Vec{ x: 3.0, y: 4.0 }
    discard a + 1.0                                 // ERROR "untyped float constant cannot be used as Vec"
    discard a * b                                   // ERROR "Vec has a method mul, declared at 13:1, that an operator cannot call: the method behind an operator is fn (a: Vec) mul(b: Vec) -> Vec"
    discard a - b                                   // ERROR "Vec has a method sub, declared at 17:1, that an operator cannot call"
    discard a / b                                   // ERROR "cannot apply / to values of type Vec; a method fn (a: Vec) div(b: Vec) -> Vec defines / on it"
    discard -a                                      // ERROR "cannot negate Vec; a method fn (a: Vec) neg() -> Vec defines - on it"
    var bag = Bag{ items: List[int]() }
    let other = Bag{ items: List[int]() }
    discard bag + other                             // ERROR "Bag has a method add, declared at 26:1, that an operator cannot call"
    let p = Plain{ n: 1 }
    discard p + p                                   // ERROR "cannot add values of type Plain; a method fn (a: Plain) add(b: Plain) -> Plain defines + on it"
    b += a                                          // ERROR "cannot assign to b: it was declared with let; declare it with var"
    var vs = List[Vec]()
    vs.push(a)
    vs[0] += b                                      // ERROR "+= on a Vec is the assignment x = x + y, which reads its target twice; write it out here"
    a %= b                                          // ERROR "%= needs a numeric target, not Vec; a method fn (a: Vec) rem(b: Vec) -> Vec defines % on it"
    discard a + grow(&a)                            // ERROR "a is changed here while another operand of the same call borrows from it"
    let s = "x"
    discard s - s                                   // ERROR "cannot apply - to values of type string"
}

// Arithmetic that can fail is no operator: the refusal says what the
// operator's method returns and that the method is still there.
struct Money {
    cents: i64
}

fn (a: Money) add(b: Money) -> Result[Money, string] {
    return Ok(Money{ cents: a.cents + b.cents })
}

fn (a: Money) sub(b: Money) -> Option[Money] {
    return Some(Money{ cents: a.cents - b.cents })
}

fn (a: Money) neg() -> Result[Money, string] {
    return Ok(Money{ cents: -a.cents })
}

fn fallible(a: Money, b: Money) {
    discard a + b                                   // ERROR "Money.add returns Result[Money, string], and the method behind an operator returns the type itself, -> Money: an operator has nowhere to put a failure. The method stays available; call it and handle the result: a.add(b)?, or a.add(b) or ..."
    discard a - b                                   // ERROR "Money.sub returns Option[Money], and the method behind an operator returns the type itself, -> Money"
    discard -a                                      // ERROR "Money.neg returns Result[Money, string]"
    discard a.add(b) or a.copy()
}
