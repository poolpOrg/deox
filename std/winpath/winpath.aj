// Windows paths, as strings; nothing here touches the file system, so
// it works the same on every system and a program on Linux can take a
// Windows path apart.
//
// A Windows path may begin with a volume: a drive (`C:`), a share
// (`\\host\share`), or a device (`\\.\NUL`, `\\?\C:`). Its elements are
// separated by backslashes or by slashes, and what these functions
// return has backslashes. Letters are compared without regard to case
// where Windows does (ASCII letters here).
//
// The rules are those of Go's path/filepath on Windows, which is where
// they differ from `path`: join cleans its result and an element that
// begins with a separator does not start over; dir cleans too; split
// keeps the separator on the directory; base of "" is ".".
//
//   winpath.clean(r"C:\a\.\b\..\c")          // C:\a\c
//   winpath.join(r"C:\Windows", "System32")  // C:\Windows\System32
//   winpath.volume("//host/share/x")         // \\host\share
//   winpath.is_abs(r"C:x")                   // false: relative to the drive's directory
import "strings"

/// Whether c separates the elements of a path: a backslash or a slash.
pub fn is_sep(c: u8) -> bool {
    return c == '\\' || c == '/'
}

fn is_letter(c: u8) -> bool {
    return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

fn lower(c: u8) -> u8 {
    if c >= 'A' && c <= 'Z' { return c + 32 }
    return c
}

// eq_fold is whether a and b are the same but for the case of their
// ASCII letters.
fn eq_fold(a: string, b: string) -> bool {
    if a.len() != b.len() { return false }
    for i in 0..a.len() {
        if lower(a[i]) != lower(b[i]) { return false }
    }
    return true
}

// has_prefix_fold is whether p begins with prefix, a whole element of
// it: case is ignored, either separator stands for the other, and what
// follows the prefix in p, if anything, is a separator.
fn has_prefix_fold(p: string, prefix: string) -> bool {
    if p.len() < prefix.len() { return false }
    for i in 0..prefix.len() {
        if is_sep(prefix[i]) {
            if !is_sep(p[i]) { return false }
        } else if lower(prefix[i]) != lower(p[i]) {
            return false
        }
    }
    return p.len() == prefix.len() || is_sep(p[prefix.len()])
}

// unc_len is the length of a share's volume: p up to the second
// separator at or after start, or all of p when it has not two
// elements there.
fn unc_len(p: string, start: size) -> size {
    var count = 0
    for i in start..p.len() {
        if is_sep(p[i]) {
            count += 1
            if count == 2 { return i }
        }
    }
    return p.len()
}

// volume_len is the length of the volume p begins with; 0 for none.
fn volume_len(p: string) -> size {
    if p.len() >= 2 && p[1] == ':' && is_letter(p[0]) { return 2 }
    if p.len() == 0 || !is_sep(p[0]) { return 0 }
    if has_prefix_fold(p, r"\\.\UNC") { return unc_len(p, 8) }
    if has_prefix_fold(p, r"\\.") || has_prefix_fold(p, r"\\?") || has_prefix_fold(p, r"\??") {
        // A device path: the element after the prefix belongs to the
        // volume, so that the `\` of `\\?\C:\` is a root and stays.
        if p.len() == 3 { return 3 }
        for i in 4..p.len() {
            if is_sep(p[i]) { return i }
        }
        return p.len()
    }
    if p.len() >= 2 && is_sep(p[1]) { return unc_len(p, 2) }
    return 0
}

/// The volume p begins with, with backslashes: `C:` of `C:\x`,
/// `\\host\share` of `//host/share/x`, `\\?\C:` of `\\?\C:\x`; "" when
/// p has none.
pub fn volume(p: string) -> string {
    return from_slash(p[..volume_len(p)])
}

/// p with every slash made a backslash.
pub fn from_slash(p: string) -> string {
    var b = strbuf()
    for i in 0..p.len() {
        if p[i] == '/' {
            b.push_byte('\\')
        } else {
            b.push_byte(p[i])
        }
    }
    return b.into_string()
}

/// p with every backslash made a slash.
pub fn to_slash(p: string) -> string {
    var b = strbuf()
    for i in 0..p.len() {
        if p[i] == '\\' {
            b.push_byte('/')
        } else {
            b.push_byte(p[i])
        }
    }
    return b.into_string()
}

/// Whether p names the same file whatever the current directory and
/// the current drive are: a drive followed by a separator, or a share
/// or device. `C:x` is relative to the directory of drive C, and `\x`
/// to the current drive: neither is absolute.
pub fn is_abs(p: string) -> bool {
    let vl = volume_len(p)
    if vl == 0 { return false }
    if is_sep(p[0]) && is_sep(p[1]) { return true }
    return p.len() > vl && is_sep(p[vl])
}

/// The shortest equivalent path, with backslashes: repeated
/// separators, `.` elements and `..` elements folded away, the volume
/// kept as it is. A `..` that would climb above a root is dropped; one
/// that leads out of a relative path stays. "." for an empty result,
/// after the volume if there is one: `C:` cleans to `C:.`.
///
/// A relative result whose first element holds a colon, and that the
/// cleaning brought to the front (`a\..\c:`), is given a leading `.\`,
/// so that cleaning never turns part of a path into a drive; likewise
/// `\??`, which Windows reads as a device, gets `\.` before it.
pub fn clean(p: string) -> string {
    let vl = volume_len(p)
    let rest = p[vl..]
    if rest.len() == 0 {
        if vl > 1 && is_sep(p[0]) && is_sep(p[1]) { return from_slash(p) }
        return p + "."
    }
    let rooted = is_sep(rest[0])
    let n = rest.len()
    var parts = List[string]()
    var i: size = 0
    while i < n {
        if is_sep(rest[i]) {
            i += 1
            continue
        }
        var j = i
        while j < n && !is_sep(rest[j]) { j += 1 }
        let part = rest[i..j]
        i = j
        if part == "." { continue }
        if part == ".." {
            if parts.len() > 0 && (parts.get(parts.len() - 1) or "") != ".." {
                discard parts.pop()
                continue
            }
            if rooted { continue }
        }
        parts.push(part.copy())
    }
    var out = strings.join(parts, "\\")
    if rooted { out = "\\" + out }
    if out.len() == 0 { out = "." }
    if vl == 0 && !strings.starts_with(rest, out) {
        if first_has_colon(out) {
            out = ".\\" + out
        } else if out.len() >= 3 && out[0] == '\\' && out[1] == '?' && out[2] == '?' {
            out = "\\." + out
        }
    }
    return from_slash(p[..vl]) + out
}

// first_has_colon is whether the first element of p holds a colon.
fn first_has_colon(p: string) -> bool {
    for i in 0..p.len() {
        if is_sep(p[i]) { return false }
        if p[i] == ':' { return true }
    }
    return false
}

// add_elem appends an element to a path being joined in b, whose last
// byte so far is last.
fn add_elem(b: inout strbuf, last: inout u8, e: string) {
    var s: size = 0
    if b.len() > 0 {
        if is_sep(last) {
            // No second separator: two would begin a share's name.
            while s < e.len() && is_sep(e[s]) { s += 1 }
            // `\` and `??` would make `\??`, a device.
            if b.len() == 1 && has_prefix_fold(e[s..], "??") { b.push(".\\") }
        } else if last != ':' {
            // After a bare drive nothing is added: `C:` and `f` are
            // `C:f`, in the drive's directory, and `C:` and `\f` are
            // `C:\f`.
            b.push_byte('\\')
            last = '\\'
        }
    }
    if e.len() > s {
        b.push(e[s..])
        last = e[e.len() - 1]
    }
}

/// Joins two elements with a backslash and cleans the result; an empty
/// element is ignored, and "" is returned when both are.
pub fn join(a: string, b: string) -> string {
    var sb = strbuf()
    var last: u8 = 0
    add_elem(&sb, &last, a)
    add_elem(&sb, &last, b)
    if sb.len() == 0 { return "" }
    return clean(sb.into_string())
}

/// Joins any number of elements, as join does two.
pub fn join_all(elems: []string) -> string {
    var sb = strbuf()
    var last: u8 = 0
    for e in elems { add_elem(&sb, &last, e) }
    if sb.len() == 0 { return "" }
    return clean(sb.into_string())
}

/// The last element of p, trailing separators and the volume set
/// aside; `\` when nothing is left of p but those, "." for "".
pub fn base(p: string) -> string {
    if p.len() == 0 { return "." }
    var end = p.len()
    while end > 0 && is_sep(p[end - 1]) { end -= 1 }
    let vl = volume_len(p[..end])
    var i = end
    while i > vl && !is_sep(p[i - 1]) { i -= 1 }
    if i == end { return "\\" }
    return p[i..end].copy()
}

/// Everything but the last element, cleaned, with the volume in front
/// as it was written; "." when there is nothing else.
pub fn dir(p: string) -> string {
    let vl = volume_len(p)
    var i = p.len()
    while i > vl && !is_sep(p[i - 1]) { i -= 1 }
    let d = clean(p[vl..i])
    if d == "." && vl > 2 { return p[..vl].copy() }
    return p[..vl] + d
}

/// p cut after its last separator: the directory, with that separator,
/// and the file. A path with no separator after its volume is all
/// file, but for the volume.
pub fn split(p: string) -> (string, string) {
    let vl = volume_len(p)
    var i = p.len()
    while i > vl && !is_sep(p[i - 1]) { i -= 1 }
    return (p[..i].copy(), p[i..].copy())
}

/// The extension of the last element: from its last dot on; "" when
/// it has none.
pub fn ext(p: string) -> string {
    var i = p.len()
    while i > 0 && !is_sep(p[i - 1]) {
        if p[i - 1] == '.' { return p[i - 1..].copy() }
        i -= 1
    }
    return ""
}

// elem_end is the index of the first backslash of p at or after from,
// or the length of p.
fn elem_end(p: string, from: size) -> size {
    var i = from
    while i < p.len() && p[i] != '\\' { i += 1 }
    return i
}

/// target relative to base_dir, both cleaned: joined to base_dir it
/// names what target names. None when that cannot be known without the
/// current directory or drive: one is rooted and the other is not, the
/// volumes differ, or base_dir begins with a `..` that target does not
/// share. Names are compared without regard to case.
pub fn rel(base_dir: string, target: string) -> Option[string] {
    let bvol = volume(base_dir)
    let tvol = volume(target)
    let bclean = clean(base_dir)
    let tclean = clean(target)
    if eq_fold(tclean, bclean) { return Some(".") }
    var b = bclean[bvol.len()..].copy()
    let t = tclean[tvol.len()..]
    if b == "." {
        b = ""
    } else if b.len() == 0 && bvol.len() > 2 {
        // A share with nothing after it is the root of the share.
        b = "\\"
    }
    let b_rooted = b.len() > 0 && b[0] == '\\'
    let t_rooted = t.len() > 0 && t[0] == '\\'
    if b_rooted != t_rooted || !eq_fold(bvol, tvol) { return None }
    // The first elements that differ: b[b0..bi] and t[t0..ti].
    let bl = b.len()
    let tl = t.len()
    var b0: size = 0
    var bi: size = 0
    var t0: size = 0
    var ti: size = 0
    while bi < bl && ti < tl {
        bi = elem_end(b, bi)
        ti = elem_end(t, ti)
        if !eq_fold(t[t0..ti], b[b0..bi]) { break }
        if bi < bl { bi += 1 }
        if ti < tl { ti += 1 }
        b0 = bi
        t0 = ti
    }
    // The next element of the base is a parent whose name nothing here
    // says, whether the target ran out before it or differs from it.
    if b[b0..elem_end(b, b0)] == ".." { return None }
    if b0 == bl { return Some(t[t0..].copy()) }
    // What is left of the base is climbed out of, an element at a time.
    var out = strbuf()
    out.push("..")
    for k in b0..bl {
        if b[k] == '\\' { out.push("\\..") }
    }
    if t0 != tl {
        out.push_byte('\\')
        out.push(t[t0..])
    }
    return Some(out.into_string())
}
