// A bare variant needs a wanted type that names its enum.
enum Reply {
    Nil
    Str(string)
}

fn main() {
    let a = Nil                                  // ERROR "undefined: Nil"
    let b = Str("x")                             // ERROR "undefined: Str"
    let c: Option[int] = Str("x")                // ERROR "undefined: Str"
    let d = Reply.Nil
    discard d
}
