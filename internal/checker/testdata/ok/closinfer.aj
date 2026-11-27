// A closure passed where fn(X) -> Result[T, Fail] is wanted: the error
// type is said by the parameter, T by the closure's first return, and
// a ? before that return propagates into the error the parameter names.
struct Fail { why: string }

fn run[T](f: fn(int) -> Result[T, Fail]) -> Result[T, Fail] {
    return f(1)
}

fn half(n: int) -> Result[int, Fail] {
    if n % 2 != 0 { return Err(Fail{ why: f"{n} is odd" }) }
    return Ok(n / 2)
}

fn first[T](f: fn() -> Option[T]) -> Option[T] {
    return f()
}

fn steps() -> Result[(), Fail] {
    let v = run(fn(x) { return Ok(x + 1) })?
    let w = run(fn(x) => Ok(f"<{x}>"))?
    let h = run(fn(x) {
        let a = half(x + 3)?
        let b = half(a)?
        return Ok(b * 10)
    })?
    print(f"{v} {w} {h}")
    let lost = run(fn(x) {
        let a = half(x)?
        return Ok(a)
    })
    match lost {
        Ok(n)  => print(f"ok {n}")
        Err(e) => print(e.why)
    }
    return Ok(())
}

fn main() {
    match steps() {
        Ok(_)  => print("done")
        Err(e) => print(e.why)
    }
    mut xs = List[int]()
    xs.push(4)
    xs.push(5)
    let got = first(fn() {
        let x = xs.get(1)?
        return Some(x + 1)
    })
    print(f"{got or 0}")
}
