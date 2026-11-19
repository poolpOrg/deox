// C backend: the subject of an `if let` is evaluated inside the block
// the statement opens, so a temporary among its arguments has to be
// dropped inside that block too; it was dropped after the closing
// brace, where its name no longer exists.
fn check(s: string) -> Result[string, string] {
    if s.len() > 3 { return Err("long") }
    return Ok(s.copy())
}

fn first(s: string) -> Option[u8] {
    if s.len() == 0 { return None }
    return Some(s[0])
}

fn main() {
    for n in 2..4 {
        var sb = strbuf()
        for _ in 0..n * 2 - 1 { sb.push("a") }
        if let Ok(_) = check(sb.into_string()) { print("short") } else { print("long") }
    }
    if let Some(c) = first(f"{7}") {
        if c == 'x' { print("x") } else if let Ok(_) = check(f"{c}") { print("other") }
    }
    let label = if let Ok(s) = check("ab" + "c") { "short" } else { "long" }
    print(label)
    if let Some(_) = first("" + "") { print("some") } else { print("none") }
}
