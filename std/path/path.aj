// Slash-separated paths, as strings; nothing here touches the file
// system.
import "strings"

pub fn is_abs(p: string) -> bool {
    return strings.starts_with(p, "/")
}

/// Joins two elements with a slash; an absolute b stands alone.
pub fn join(a: string, b: string) -> string {
    if a.len() == 0 { return b.copy() }
    if is_abs(b) { return b.copy() }
    if strings.ends_with(a, "/") { return a + b }
    return a + "/" + b
}

// trimmed_end is the length of p without its trailing slashes, keeping
// a lone root slash.
fn trimmed_end(p: string) -> size {
    var end = p.len()
    while end > 1 && strings.ends_with(p[..end], "/") { end -= 1 }
    return end
}

/// The last element of p; "/" for the root, "" for "".
pub fn base(p: string) -> string {
    let end = trimmed_end(p)
    let trimmed = p[..end]
    return match strings.last_index(trimmed, "/") {
        Some(i) => if end == 1 { trimmed.copy() } else { trimmed[i + 1..].copy() }
        None    => trimmed.copy()
    }
}

/// Everything but the last element; "." when there is none.
pub fn dir(p: string) -> string {
    let end = trimmed_end(p)
    let trimmed = p[..end]
    return match strings.last_index(trimmed, "/") {
        Some(0) => "/"
        Some(i) => trimmed[..i].copy()
        None    => "."
    }
}

/// The extension of the last element, with its dot; "" when none.
pub fn ext(p: string) -> string {
    let b = base(p)
    return match strings.last_index(b, ".") {
        Some(0) => ""
        Some(i) => b[i..].copy()
        None    => ""
    }
}
