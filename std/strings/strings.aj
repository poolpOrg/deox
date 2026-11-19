// Strings as bytes and as UTF-8 text: searching, splitting and
// joining, trimming, case, parsing numbers, and runes. Offsets and
// lengths count bytes unless a function says runes.
//
// The empty string occurs at every byte offset of a string, its end
// included, and every function here agrees on it: index finds it at 0
// and last_index at the length, count is the length plus one, replace
// inserts at each of those places, and split and split_n cut a string
// into its bytes. Bytes, not runes: runes are decoded on request.
//
//   strings.split(line, ",")
//   strings.trim_space(s)
//   strings.parse_int("42")        // Some(42)

import "unicode"

/// Lazily iterates the whitespace-separated fields of a string. Each field
/// is a substring sharing the original buffer (SPEC §5.2): no field is
/// allocated or copied, and a field that is kept keeps the whole string
/// it came from alive.
@builtin @shareable @copyable
pub struct Fields { }

/// An iterator over the pieces of s between runs of ASCII white space,
/// without empty pieces: none at all for an empty or all-blank s.
@builtin pub fn fields(s: string) -> Fields
/// The next field, sharing the buffer of the string iterated, or None
/// after the last.
@builtin pub fn (it: inout Fields) next() -> Option[string]

/// The byte offset of the first occurrence of sub in s; 0 for an empty
/// sub.
@builtin pub fn index(s: string, sub: string) -> Option[size]
/// Whether sub occurs in s; an empty sub occurs in every string.
@builtin pub fn contains(s: string, sub: string) -> bool
/// The byte offset of the last occurrence of sub in s; the length of s
/// for an empty sub.
@builtin pub fn last_index(s: string, sub: string) -> Option[size]
/// How many bytes a and b have in common from their start, compared
/// eight at a time: the length of a match, for a compressor. Never
/// more than the shorter of the two.
@builtin pub fn common_prefix(a: string, b: string) -> size
/// Whether s begins with the bytes of prefix; true for an empty prefix.
@builtin pub fn starts_with(s: string, prefix: string) -> bool

/// Whether s ends with the bytes of suffix; true for an empty suffix.
@builtin pub fn ends_with(s: string, suffix: string) -> bool
/// The pieces of s between occurrences of sep: one more than there are
/// occurrences, so an empty s gives one empty piece. An empty sep splits
/// s into its bytes, one to a piece, and an empty s into no pieces.
@builtin pub fn split(s: string, sep: string) -> List[string]
/// parts joined with sep between them.
@builtin pub fn join(parts: List[string], sep: string) -> string
/// s without leading and trailing ASCII whitespace.
@builtin pub fn trim_space(s: string) -> string
/// s with every occurrence of old replaced by new. An empty old puts
/// new before every byte of s and at its end.
@builtin pub fn replace(s: string, old: string, new: string) -> string
// The case of an all-ASCII string changed sixteen bytes at a time, or
// None when a byte of s is not ASCII.
@builtin fn ascii_upper(s: string) -> Option[string]
@builtin fn ascii_lower(s: string) -> Option[string]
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

/// The bytes of s as bytes: the same representation, so the result
/// shares the buffer of s and nothing is copied (SPEC §5.2).
@builtin pub fn to_bytes(s: string) -> bytes
/// The bytes of b as a string, sharing its buffer. Nothing checks that
/// they are UTF-8.
@builtin pub fn from_bytes(b: bytes) -> string

// ---------------------------------------------------------------------
// Runes

/// The rune at byte offset i of s and its length in bytes; an invalid
/// or truncated sequence is U+FFFD taking one byte (SPEC §5.2).
pub fn decode_rune(s: string, i: size) -> (rune, size) {
    return unicode.decode_rune(s, i)
}

/// The runes of a string in order, decoded from UTF-8.
pub struct Runes {
    s: string
    pos: size
}

/// An iterator over the runes of s, as decode_rune reads them: each
/// invalid byte comes out as U+FFFD.
pub fn runes(s: string) -> Runes {
    return Runes{ s: s.copy(), pos: 0 }
}

/// The next rune, or None at the end of the string.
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

/// s in upper case. ASCII text takes a fast path; anything else goes
/// through unicode.to_upper, which maps every script and writes a
/// sharp s as "SS".
pub fn to_upper(s: string) -> string {
    return ascii_upper(s) or unicode.to_upper(s)
}

/// s in lower case, by unicode.to_lower when it is not all ASCII.
pub fn to_lower(s: string) -> string {
    return ascii_lower(s) or unicode.to_lower(s)
}

// The classes and case maps answer for ASCII here and ask the unicode
// package about everything else.

/// Whether r is white space (Unicode White_Space).
pub fn is_space(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return c == 32 || (c >= 9 && c <= 13) }
    return unicode.is_space(r)
}

/// Whether r is a decimal digit, in any script.
pub fn is_digit(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return c >= 48 && c <= 57 }
    return unicode.is_digit(r)
}

/// Whether r is an upper-case letter.
pub fn is_upper(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return c >= 65 && c <= 90 }
    return unicode.is_upper(r)
}

/// Whether r is a lower-case letter.
pub fn is_lower(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return c >= 97 && c <= 122 }
    return unicode.is_lower(r)
}

/// Whether r is a letter, with or without case.
pub fn is_alpha(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) }
    return unicode.is_letter(r)
}

/// Whether r is a letter or a decimal digit.
pub fn is_alnum(r: rune) -> bool {
    return is_alpha(r) || is_digit(r)
}

/// Whether r is punctuation or a symbol: in ASCII, every printing
/// character that is not a letter, a digit or the space.
pub fn is_punct(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return (c >= 33 && c <= 47) || (c >= 58 && c <= 64) || (c >= 91 && c <= 96) || (c >= 123 && c <= 126) }
    return unicode.is_punct(r) || unicode.is_symbol(r)
}

/// The upper-case form of r, or r when it has none.
pub fn rune_upper(r: rune) -> rune {
    let c = u32(r)
    if c < 0x80 {
        if c >= 97 && c <= 122 { return rune(c - 32) }
        return r
    }
    return unicode.upper(r)
}

/// The lower-case form of r, or r when it has none.
pub fn rune_lower(r: rune) -> rune {
    let c = u32(r)
    if c < 0x80 {
        if c >= 65 && c <= 90 { return rune(c + 32) }
        return r
    }
    return unicode.lower(r)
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

/// s without leading bytes from cutset. cutset is a set of bytes, not
/// a prefix: for that, trim_prefix.
pub fn trim_left(s: string, cutset: string) -> string {
    var lo: size = 0
    while lo < s.len() && has_byte(cutset, s[lo]) { lo += 1 }
    return s[lo..].copy()
}

/// s without trailing bytes from cutset. cutset is a set of bytes, not
/// a suffix: for that, trim_suffix.
pub fn trim_right(s: string, cutset: string) -> string {
    var hi = s.len()
    while hi > 0 && has_byte(cutset, s[hi - 1]) { hi -= 1 }
    return s[..hi].copy()
}

/// s without prefix at its start, or s; an empty prefix removes
/// nothing.
pub fn trim_prefix(s: string, prefix: string) -> string {
    if starts_with(s, prefix) { return s[prefix.len()..].copy() }
    return s.copy()
}

/// s without suffix at its end, or s; an empty suffix removes nothing.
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

/// The number of non-overlapping occurrences of sub in s; the length
/// of s plus one for an empty sub.
pub fn count(s: string, sub: string) -> size {
    if sub.len() == 0 { return s.len() + 1 }
    var n: size = 0
    var pos: size = 0
    while pos <= s.len() {
        let rel = index(s[pos..], sub) or break
        n += 1
        pos += rel + sub.len()
    }
    return n
}

/// At most n pieces of s split on sep, the last holding the rest; no
/// pieces when n is 0. As split does, an empty sep cuts off one byte
/// at a time, and gives no pieces for an empty s.
pub fn split_n(s: string, sep: string, n: size) -> List[string] {
    var out = List[string]()
    if n == 0 { return out }
    var pos: size = 0
    if sep.len() == 0 {
        if s.len() == 0 { return out }
        while out.len() + 1 < n && pos + 1 < s.len() {
            out.push(s[pos..pos + 1].copy())
            pos += 1
        }
        out.push(s[pos..].copy())
        return out
    }
    while out.len() + 1 < n {
        let rel = index(s[pos..], sep) or break
        out.push(s[pos..pos + rel].copy())
        pos += rel + sep.len()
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
