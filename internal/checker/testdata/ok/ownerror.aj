// A package may declare an Error of its own. Error then means that
// type in it, and the prelude's boxed interface is written
// prelude.Error, as anything of the prelude may be.
enum Error {
    Odd(n: int)
    Negative
}

fn (e: Error) message() -> string {
    return match e {
        Odd(n)   => f"{n} is odd"
        Negative => "negative"
    }
}

fn half(n: int) -> Result[int, Error] {
    if n < 0 {
        return Err(Error.Negative)
    }
    if n % 2 == 1 {
        return Err(Error.Odd(n))
    }
    return Ok(n / 2)
}

// Its own type: ? passes the error on as it is.
fn quarter(n: int) -> Result[int, Error] {
    return half(half(n)?)
}

// The boxed interface: wrap() adds context, and ? boxes.
fn report(n: int) -> Result[int, prelude.Error] {
    let q = quarter(n).wrap(f"a quarter of {n}")?
    let h = half(q)?
    return Ok(h)
}

fn show(r: Result[int, prelude.Error]) -> string {
    return match r {
        Ok(n)  => f"ok {n}"
        Err(e) => e.message()
    }
}

fn main() -> Result[(), prelude.Error] {
    print(show(report(16)))
    print(show(report(6)))
    print(show(report(4)))
    prelude.print(show(report(-8)))
    let n = report(40)?
    print(f"{n}")
    return Ok(())
}
