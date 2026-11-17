@test fn passes() { assert(1 + 1 == 2, "arithmetic") }

@test fn panics() {
    let xs = List[int]()
    let i: size = 3
    print(f"{xs[i]}")
}

@test fn returns_error() -> Result[(), Error] {
    let r: Result[int, string] = Err("the error value")
    return Err(Boxed{ msg: "wrapped: " + (match r { Ok(_) => "none", Err(e) => e.copy() }) })
}

struct Boxed { msg: string }
fn (b: Boxed) message() -> string { return b.msg.copy() }
