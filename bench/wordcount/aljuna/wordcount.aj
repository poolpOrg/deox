// A concurrent word counter over files. SYNTAX.md §13.
import "os"
import "io"
import "strings"

enum CountError {
    Io(io.Error)
    Empty(path: string)
}

fn (e: CountError) format() -> string {
    return match e {
        Io(inner)   => inner.message()
        Empty(path) => f"{path}: empty"
    }
}

fn count_words(path: string) -> Result[size, CountError] {
    let f = os.open(path)?
    defer f.close()
    let text = f.read_all()?
    if text.len() == 0 { return Err(CountError.Empty(path.copy())) }
    var n: size = 0
    for _ in strings.fields(text) { n += 1 }
    return Ok(n)
}

fn main() -> Result[(), Error] {
    let args = os.args()
    let paths = args[1..]
    let results = chan (string, Result[size, CountError])(paths.len())

    for p in paths {
        let path = p.copy()
        let out = results.copy()
        spawn fn() {
            let n = count_words(path)
            out <- (path, n)
        }
    }

    var total: size = 0
    for _ in 0..paths.len() {
        let (path, r) = <-results or break
        match r {
            Ok(n)  => { total += n; print(f"{path}: {n}") }
            Err(e) => print(f"{path}: {e}")
        }
    }
    print(f"total: {total}")
    return Ok(())
}
