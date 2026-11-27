let halt: u8 = 3
let jump: u8 = 7
let greeting = "hi"
mut counter = 0

fn name(op: u8) -> string {
    return match op {
        halt  => "halt"
        jump  => "jump"
        other => f"op {other}"
    }
}

fn main() {
    print(f"{name(3)} {name(7)} {name(9)}")
    let word = "hi"
    if let greeting = word { print("greeted") }
    match (jump, "x") {
        (halt, _) => print("no")
        (jump, s) => print(f"jump {s}")
        _         => print("neither")
    }
    // A mutable package-level value is not a constant: this binds.
    match 5 {
        counter => print(f"bound {counter}")
    }
}
