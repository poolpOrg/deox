// Slash-separated paths, as strings; nothing here touches the file
// system.
//
//   path.join(dir, "notes.txt")
//   path.base("/var/log/app.log")      // "app.log"
//   path.clean("a/./b/../c")           // "a/c"
import "strings"

/// Whether p starts with a slash.
pub fn is_abs(p: string) -> bool {
    return strings.starts_with(p, "/")
}

/// Joins elements with slashes, left to right: an empty one adds
/// nothing, and an absolute one stands alone, what came before it
/// dropped. A list is spread: join(root, ..parts).
pub fn join(first: string, rest: ..string) -> string {
    var out = first.copy()
    for b in rest {
        if out.len() == 0 || is_abs(b) {
            out = b.copy()
        } else if strings.ends_with(out, "/") {
            out = out + b
        } else {
            out = out + "/" + b
        }
    }
    return out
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

/// The shortest equivalent path: repeated slashes, . elements and ..
/// elements folded away; "." for an empty result.
pub fn clean(p: string) -> string {
    if p.len() == 0 { return "." }
    let rooted = is_abs(p)
    var parts = List[string]()
    for part in strings.split(p, "/") {
        if part.len() == 0 || part == "." { continue }
        if part == ".." {
            if parts.len() > 0 && (parts.get(parts.len() - 1) or "") != ".." {
                discard parts.pop()
                continue
            }
            if rooted { continue }
        }
        parts.push(part.copy())
    }
    var out = strings.join(parts, "/")
    if rooted { out = "/" + out }
    if out.len() == 0 { return "." }
    return out
}

/// The directory and the last element, as dir and base give them.
pub fn split(p: string) -> (string, string) {
    return (dir(p), base(p))
}

/// target relative to base, both cleaned; None when target cannot be
/// reached from base without knowing the current directory.
pub fn rel(base_dir: string, target: string) -> Option[string] {
    let b = clean(base_dir)
    let t = clean(target)
    if is_abs(b) != is_abs(t) { return None }
    if b == t { return Some(".") }
    let bp = if b == "." { List[string]() } else { strings.split(strings.trim_prefix(b, "/"), "/") }
    let tp = if t == "." { List[string]() } else { strings.split(strings.trim_prefix(t, "/"), "/") }
    var common: size = 0
    while common < bp.len() && common < tp.len() && (bp.get(common) or "") == (tp.get(common) or "") { common += 1 }
    var parts = List[string]()
    for _ in common..bp.len() {
        if (bp.get(common) or "") == ".." { return None }
        parts.push("..")
    }
    for i in common..tp.len() { parts.push((tp.get(i) or "").copy()) }
    if parts.len() == 0 { return Some(".") }
    return Some(strings.join(parts, "/"))
}
