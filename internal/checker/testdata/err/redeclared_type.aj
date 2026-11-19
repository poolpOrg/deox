// A type whose name is taken is reported and not resolved against the
// declaration that has the name, whatever that one is.

struct Pair[T, U] {
    a: T
    b: U
}

type Pair = int // ERROR "Pair is already declared"

fn taken() {
}

type taken = int // ERROR "taken is already declared"

fn main() {
    let p = Pair[int, int]{ a: 1, b: 2 }
    print(f"{p.a + p.b}")
}
