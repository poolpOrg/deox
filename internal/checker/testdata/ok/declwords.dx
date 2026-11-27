// `type` is a keyword only where a declaration begins: a field, a
// method, a parameter and a local may be called `type`. So may they be
// called `struct`, `enum`, `interface` or `import`, by the same rule.
type Kind = u8

enum Shape {
    Round
    Square
}

struct Token {
    type: Kind
    pub interface: string
    text: string
}

struct Wrapper[T] {
    enum: T
}

interface Typed {
    type Item
    fn type() -> Kind
}

fn (t: Token) type() -> Kind {
    return t.type
}

fn (t: inout Token) retype(type: Kind) {
    t.type = type
}

fn describe(type: Kind, struct: Shape, import: bool) -> string {
    let interface = match struct {
        Round  => "round"
        Square => "square"
    }
    if import {
        return f"{type} {interface} imported"
    }
    return f"{type} {interface}"
}

fn kind_of[T: Typed](x: T) -> Kind {
    return x.type()
}

fn main() {
    mut t = Token{ type: 3, interface: "eth0", text: "hello" }
    let type = t.type() + 1
    t.retype(type: type)
    let w = Wrapper[int]{ enum: 7 }
    let Token{ type: k, interface, text } = t
    print(f"{type} {k} {interface} {text} {w.enum}")
    print(describe(type: 9, struct: Shape.Round, import: true))
    print(describe(1, Shape.Square, false))
    let u = Token{ type: 5, interface: "lo", text: "" }
    print(f"{kind_of(u)} {u.type} {u.type()}")
}
