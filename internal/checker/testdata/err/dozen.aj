// What the twelve programs found the checker letting through.
struct Step {
    f: fn(int) -> int
}

struct Res { name: string }

fn (r: own Res) drop() { }

struct Pair {
    a: int
    b: string
}

fn fresh_or_borrowed(s: string, c: bool) -> size {
    let t = if c { s } else { f"{s}!" }             // ERROR "would not outlive this statement"
    return t.len()
}

fn unhashable_key() {
    var m = Map[Step, int]()                        // ERROR "Step cannot be hashed, so it cannot be a key of a Map"
}

fn bare_comparison[T](a: T, b: T) -> bool {
    return a == b                                   // ERROR "bound it: [T: equatable]"
}

fn struct_patterns() {
    let Res{ name } = Res{ name: "r" }              // ERROR "has a destructor and cannot be taken apart"
    let Pair{ a } = Pair{ a: 1, b: "x" }            // ERROR "leaves out field b"
    let Pair{ a: x, b, c } = Pair{ a: 1, b: "x" }   // ERROR "has no field c"
}

fn field_move(p: own Pair) -> string {
    return p.b                                      // ERROR "take p apart with let"
}
