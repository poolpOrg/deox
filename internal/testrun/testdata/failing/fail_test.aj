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

enum ParseError {
    Empty
    Bad(line: int, what: string)
    Inner(CodeError)
}

enum CodeError { NotFound, Denied }

fn (e: CodeError) message() -> string {
    return match e {
        NotFound => "not found"
        Denied   => "denied"
    }
}

struct At { line: int }

fn (a: At) format() -> string { return f"line {a.line}" }

@test fn returns_variant() -> Result[(), ParseError] {
    return Err(ParseError.Empty)
}

@test fn returns_payload() -> Result[(), ParseError] {
    return Err(ParseError.Bad(line: 7, what: "a stray comma"))
}

@test fn returns_nested() -> Result[(), ParseError] {
    return Err(ParseError.Inner(CodeError.Denied))
}

@test fn returns_message() -> Result[(), CodeError] {
    return Err(CodeError.NotFound)
}

@test fn returns_formattable() -> Result[(), At] {
    return Err(At{ line: 12 })
}

@test fn returns_string() -> Result[(), string] {
    return Err("plain text")
}

@test fn returns_ok() -> Result[(), ParseError] {
    return Ok(())
}
