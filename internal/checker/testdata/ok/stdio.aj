// Standard input by line, standard error, and a write through the
// standard output File that must not overtake an earlier print.
import "os"
import "io"

fn main() -> Result[(), Error] {
    mut r = io.buffered(os.stdin())
    mut n = 0
    while let Some(line) = r.read_line()? {
        n += 1
        print(f"{n}: {line}")
    }
    eprint("done")
    let out = os.stdout()
    out.write("bye\n")?
    return Ok(())
}
