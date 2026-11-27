// In a package with its own Error, Result[T, Error] is the package's
// type: a boxed error does not convert into it, and the message says
// which Error is which and how the boxed one is written.
enum Error {
    Odd(n: int)
}

fn (e: Error) message() -> string {
    return "odd"
}

enum Other {
    Bad
}

fn half(n: int) -> Result[int, Error] {
    if n % 2 == 1 {
        return Err(Error.Odd(n))
    }
    return Ok(n / 2)
}

fn other() -> Result[int, Other] {
    return Err(Other.Bad)
}

fn wrapped(n: int) -> Result[int, Error] {
    let h = half(n).wrap("halving")?                // ERROR "? cannot convert the prelude's boxed Error into this package's Error: a package that declares its own Error means that type by the name, so that is what this function returns; write prelude.Error for the boxed interface"
    return Ok(h)
}

fn mixed() -> Result[int, Error] {
    let h = other()?                                // ERROR "? cannot convert the error type Other into Error; add a variant Other(Other) to Error, or return Result[T, prelude.Error] to box it"
    return Ok(h)
}

fn main() -> Result[(), prelude.Error] {
    print(f"{wrapped(2)?} {mixed()?}")
    return Ok(())
}
