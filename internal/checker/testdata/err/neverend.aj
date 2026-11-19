// A call that never returns ends a path like a return does; what is
// written after it is unreachable, and a function that may fall out
// of its body still needs its return.
import "os"

fn leave() -> Result[int, string] {
    os.exit(3)
    return Ok(1) // ERROR "unreachable code; the statement above never falls through"
}

fn maybe(n: int) -> Result[int, string] {
    if n > 0 { os.exit(3) }
} // ERROR "maybe must return a Result[int, string] on every path"

fn main() {
    discard leave()
    discard maybe(1)
}
