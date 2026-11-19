import "io"
import "os"

fn pick(n: int) -> Result[int, io.Error] {
    match n {
        0 => return Ok(1)
        _ => os.exit(7)
    }
}

fn main() -> Result[(), io.Error] {
    let f = fn(x: int) -> Result[int, io.Error] {
        if x == 0 { return Ok(3) }
        print("closure leaves")
        os.exit(5)
    }
    print(f"{f(0)?} {pick(0)?}")
    if os.args().len() > 5 { discard f(1) }
    os.exit(7)
}
