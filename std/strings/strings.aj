/// Lazily iterates the whitespace-separated fields of a string. Each field
/// is a substring sharing the original buffer (SPEC §5.2).
@builtin @shareable @copyable
pub struct Fields { }

@builtin pub fn fields(s: string) -> Fields
@builtin pub fn (it: inout Fields) next() -> Option[string]

/// The byte offset of the first occurrence of sub in s.
@builtin pub fn index(s: string, sub: string) -> Option[size]
@builtin pub fn contains(s: string, sub: string) -> bool
/// The position of the last occurrence of sub in s.
@builtin pub fn last_index(s: string, sub: string) -> Option[size]
@builtin pub fn starts_with(s: string, prefix: string) -> bool

@builtin pub fn ends_with(s: string, suffix: string) -> bool
/// The pieces of s between occurrences of sep; an empty sep splits bytes.
@builtin pub fn split(s: string, sep: string) -> List[string]
/// parts joined with sep between them.
@builtin pub fn join(parts: List[string], sep: string) -> string
/// s without leading and trailing ASCII whitespace.
@builtin pub fn trim_space(s: string) -> string
/// s with every occurrence of old replaced by new.
@builtin pub fn replace(s: string, old: string, new: string) -> string
/// ASCII case changes; other bytes pass through.
@builtin pub fn to_upper(s: string) -> string
@builtin pub fn to_lower(s: string) -> string
/// s repeated n times.
@builtin pub fn repeat(s: string, n: size) -> string
/// A decimal integer with an optional sign, or None.
@builtin pub fn parse_int(s: string) -> Option[int]
/// An integer in a base from 2 to 36, with an optional sign and
/// underscores between digits; base 0 reads a 0x, 0o or 0b prefix and
/// is otherwise 10.
@builtin pub fn parse_int_base(s: string, base: int) -> Option[int]
/// A float in the usual syntax, including exponents, inf and nan; the
/// whole string must be the number.
@builtin pub fn parse_float(s: string) -> Option[f64]

/// The bytes of a string as bytes, and back: the same representation,
/// so neither copies the data (SPEC §5.2).
@builtin pub fn to_bytes(s: string) -> bytes
@builtin pub fn from_bytes(b: bytes) -> string

// ---------------------------------------------------------------------
// Runes

/// The rune at byte offset i of s and its length in bytes; an invalid
/// or truncated sequence is U+FFFD taking one byte (SPEC §5.2).
pub fn decode_rune(s: string, i: size) -> (rune, size) {
    let b0 = u32(s[i])
    if b0 < 0x80 { return (rune(b0), 1) }
    var need: size = 0
    var cp: u32 = 0
    var min: u32 = 0
    if b0 >= 0xC2 && b0 <= 0xDF { need = 1; cp = b0 & 0x1F; min = 0x80 }
    else if b0 >= 0xE0 && b0 <= 0xEF { need = 2; cp = b0 & 0x0F; min = 0x800 }
    else if b0 >= 0xF0 && b0 <= 0xF4 { need = 3; cp = b0 & 0x07; min = 0x10000 }
    else { return (rune(0xFFFD), 1) }
    if i + need >= s.len() { return (rune(0xFFFD), 1) }
    for k in 1..=need {
        let b = u32(s[i + k])
        if b < 0x80 || b > 0xBF { return (rune(0xFFFD), 1) }
        cp = (cp << 6) | (b & 0x3F)
    }
    if cp < min || cp > 0x10FFFF || (cp >= 0xD800 && cp <= 0xDFFF) { return (rune(0xFFFD), 1) }
    return (rune(cp), need + 1)
}

/// The runes of a string in order, decoded from UTF-8.
pub struct Runes {
    s: string
    pos: size
}

pub fn runes(s: string) -> Runes {
    return Runes{ s: s.copy(), pos: 0 }
}

pub fn (it: inout Runes) next() -> Option[rune] {
    if it.pos >= it.s.len() { return None }
    let (r, n) = decode_rune(it.s, it.pos)
    it.pos += n
    return Some(r)
}

/// The number of runes in s.
pub fn rune_count(s: string) -> size {
    var n: size = 0
    var i: size = 0
    while i < s.len() {
        let (_, w) = decode_rune(s, i)
        i += w
        n += 1
    }
    return n
}

/// The length of r in UTF-8.
pub fn rune_len(r: rune) -> size {
    let c = u32(r)
    if c < 0x80 { return 1 }
    if c < 0x800 { return 2 }
    if c < 0x10000 { return 3 }
    return 4
}

/// The runes joined into a string.
pub fn from_runes(rs: List[rune]) -> string {
    var sb = strbuf()
    for r in rs { sb.push_rune(r) }
    return sb.into_string()
}

/// ASCII and Latin-1 classes; anything beyond is neither.
pub fn is_space(r: rune) -> bool {
    let c = u32(r)
    return c == 32 || (c >= 9 && c <= 13) || c == 0x85 || c == 0xA0
}

pub fn is_digit(r: rune) -> bool {
    let c = u32(r)
    return c >= 48 && c <= 57
}

pub fn is_upper(r: rune) -> bool {
    let c = u32(r)
    return (c >= 65 && c <= 90) || (c >= 0xC0 && c <= 0xDE && c != 0xD7)
}

pub fn is_lower(r: rune) -> bool {
    let c = u32(r)
    return (c >= 97 && c <= 122) || (c >= 0xDF && c <= 0xFF && c != 0xF7)
}

pub fn is_alpha(r: rune) -> bool {
    return is_upper(r) || is_lower(r)
}

pub fn is_alnum(r: rune) -> bool {
    return is_alpha(r) || is_digit(r)
}

/// ASCII punctuation.
pub fn is_punct(r: rune) -> bool {
    let c = u32(r)
    return (c >= 33 && c <= 47) || (c >= 58 && c <= 64) || (c >= 91 && c <= 96) || (c >= 123 && c <= 126)
}

/// The upper-case form of an ASCII or Latin-1 letter; others pass.
pub fn rune_upper(r: rune) -> rune {
    let c = u32(r)
    if (c >= 97 && c <= 122) || (c >= 0xE0 && c <= 0xFE && c != 0xF7) { return rune(c - 32) }
    return r
}

/// The lower-case form of an ASCII or Latin-1 letter; others pass.
pub fn rune_lower(r: rune) -> rune {
    let c = u32(r)
    if (c >= 65 && c <= 90) || (c >= 0xC0 && c <= 0xDE && c != 0xD7) { return rune(c + 32) }
    return r
}

// ---------------------------------------------------------------------
// More on strings

fn has_byte(set: string, b: u8) -> bool {
    for i in 0..set.len() {
        if set[i] == b { return true }
    }
    return false
}

/// s without leading and trailing bytes from cutset.
pub fn trim(s: string, cutset: string) -> string {
    var lo: size = 0
    var hi = s.len()
    while lo < hi && has_byte(cutset, s[lo]) { lo += 1 }
    while hi > lo && has_byte(cutset, s[hi - 1]) { hi -= 1 }
    return s[lo..hi].copy()
}

pub fn trim_left(s: string, cutset: string) -> string {
    var lo: size = 0
    while lo < s.len() && has_byte(cutset, s[lo]) { lo += 1 }
    return s[lo..].copy()
}

pub fn trim_right(s: string, cutset: string) -> string {
    var hi = s.len()
    while hi > 0 && has_byte(cutset, s[hi - 1]) { hi -= 1 }
    return s[..hi].copy()
}

/// s without prefix at its start, or s.
pub fn trim_prefix(s: string, prefix: string) -> string {
    if starts_with(s, prefix) { return s[prefix.len()..].copy() }
    return s.copy()
}

/// s without suffix at its end, or s.
pub fn trim_suffix(s: string, suffix: string) -> string {
    if ends_with(s, suffix) { return s[..s.len() - suffix.len()].copy() }
    return s.copy()
}

/// The lines of s, split on newlines, each without its newline and a
/// carriage return before it; a final newline ends the last line
/// rather than starting an empty one.
pub fn lines(s: string) -> List[string] {
    var out = List[string]()
    var start: size = 0
    for i in 0..s.len() {
        if s[i] == 10 {
            var end = i
            if end > start && s[end - 1] == 13 { end -= 1 }
            out.push(s[start..end].copy())
            start = i + 1
        }
    }
    if start < s.len() {
        var end = s.len()
        if end > start && s[end - 1] == 13 { end -= 1 }
        out.push(s[start..end].copy())
    }
    return out
}

/// The number of non-overlapping occurrences of sub in s; 0 for an
/// empty sub.
pub fn count(s: string, sub: string) -> size {
    if sub.len() == 0 { return 0 }
    var n: size = 0
    var pos: size = 0
    while pos <= s.len() {
        let rel = index(s[pos..], sub) or break
        n += 1
        pos += rel + sub.len()
    }
    return n
}

/// At most n pieces of s split on sep, the last holding the rest.
pub fn split_n(s: string, sep: string, n: size) -> List[string] {
    var out = List[string]()
    if n == 0 { return out }
    var pos: size = 0
    while out.len() + 1 < n {
        let rel = index(s[pos..], sep) or break
        out.push(s[pos..pos + rel].copy())
        pos += rel + sep.len()
        if sep.len() == 0 { break }
    }
    out.push(s[pos..].copy())
    return out
}

/// s padded on the left with pad to width runes.
pub fn pad_left(s: string, width: size, pad: string) -> string {
    let have = rune_count(s)
    if have >= width || pad.len() == 0 { return s.copy() }
    var sb = strbuf()
    var n = have
    while n < width {
        sb.push(pad)
        n += rune_count(pad)
    }
    sb.push(s)
    return sb.into_string()
}

/// s padded on the right with pad to width runes.
pub fn pad_right(s: string, width: size, pad: string) -> string {
    let have = rune_count(s)
    if have >= width || pad.len() == 0 { return s.copy() }
    var sb = strbuf()
    sb.push(s)
    var n = have
    while n < width {
        sb.push(pad)
        n += rune_count(pad)
    }
    return sb.into_string()
}

/// The runes of s in reverse order.
pub fn reverse(s: string) -> string {
    var rs = List[rune]()
    var it = runes(s)
    while let Some(r) = it.next() { rs.push(r) }
    var sb = strbuf()
    var i = rs.len()
    while i > 0 {
        i -= 1
        sb.push_rune(rs.get(i) or panic("reverse: index"))
    }
    return sb.into_string()
}
