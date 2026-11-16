// A concurrent word counter over files. SYNTAX.md §13.
import "os"
import "io"
import "strings"

enum CountError {
    Io(io.Error)
    Empty(path: string)
}

fn count_words(path: string) -> Result[size, CountError] {
    let f = os.open(path)?
    defer f.close()
    let text = f.read_all()?
    if text.len() == 0 { return Err(CountError.Empty(path)) }
    var n: size = 0
    for _ in strings.fields(text) { n += 1 }
    return Ok(n)
}

fn main() -> Result[(), Error] {
    let paths = os.args()[1..]
    let results = chan (string, Result[size, CountError])(paths.len())

    for p in paths {
        spawn fn() {
            results <- (p, count_words(p))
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
