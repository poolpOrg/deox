// C backend: `x or return f(TEMP)` where TEMP is a temporary string
// passed by borrow emits a drop of a C variable that was never declared.
// (An f-string argument does the same.) The LLVM backend is fine.
import "strings"

fn wrap(s: string) -> Result[int, string] { return Err(s.copy()) }

fn number(w: string) -> Result[int, string] {
    let n = strings.parse_int(w) or return wrap(w + "?")
    return Ok(n)
}

fn main() {
    if let Err(e) = number("x") { print(e) }
}
