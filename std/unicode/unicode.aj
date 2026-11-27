// Unicode character classes and case mappings, for every code point.
// The data is in tables.aj, generated from Go's unicode package and
// the Unicode Character Database (see its header for the Unicode
// version and how to regenerate it); the answers for classes and case
// are the ones Go's unicode package gives.
//
// The rune functions are the simple, one-to-one mappings. The string
// functions add the full mappings that change length and turn up in
// real text: sharp s, the Latin ligatures U+FB00 to U+FB06, the
// Armenian ligature U+0587, U+0149 and U+01F0. The ninety-odd other
// full mappings of SpecialCasing.txt, most of them polytonic Greek,
// keep their simple form. Nothing depends on a locale or on context:
// a capital I with a dot lowers to a plain i and a dotless i raises to
// a plain I, as in Go, and a final sigma lowers to the same sigma as
// any other.
//
//   unicode.to_upper("straße")     // "STRASSE"
//   unicode.is_letter(r)
//   unicode.equal_fold("Äb", "äB") // true

// What find_run returns for a code point outside every run.
let none: u32 = 0xFFFFFFFF

// Whether c is in a class table (tables.aj describes the entries).
fn in_class(t: []u64, c: u32) -> bool {
    let x = u64(c)
    mut lo: size = 0
    mut hi = t.len()
    while lo < hi {
        let mid = lo + (hi - lo) / 2
        let e = t[mid]
        let first = e >> 40
        if x < first {
            hi = mid
        } else if x > (e >> 16) & 0xFFFFFF {
            lo = mid + 1
        } else {
            let stride = e & 0xFFFF
            return stride == 1 || (x - first) % stride == 0
        }
    }
    return false
}

// What a table of case runs maps c to, or none.
fn find_run(t: []u64, c: u32) -> u32 {
    let x = u64(c)
    mut lo: size = 0
    mut hi = t.len()
    while lo < hi {
        let mid = lo + (hi - lo) / 2
        let e = t[mid]
        let first = e >> 40
        if x < first {
            hi = mid
        } else if x > first + ((e >> 24) & 0xFFFF) {
            lo = mid + 1
        } else {
            if e & 0x100000 != 0 && (x - first) & 1 != 0 { return none }
            let delta = u32(e & 0xFFFFF)
            if e & 0x200000 != 0 { return c - delta }
            return c + delta
        }
    }
    return none
}

// ---------------------------------------------------------------------
// Case mappings of a rune

/// The upper-case form of r, or r when it has none.
pub fn upper(r: rune) -> rune {
    let c = u32(r)
    if c < 0x80 {
        if c >= 97 && c <= 122 { return rune(c - 32) }
        return r
    }
    // Nothing between ASCII and the micro sign has a case.
    if c < 0xB5 { return r }
    let m = find_run(to_upper_runs[..], c)
    if m == none { return r }
    return rune(m)
}

/// The lower-case form of r, or r when it has none.
pub fn lower(r: rune) -> rune {
    let c = u32(r)
    if c < 0x80 {
        if c >= 65 && c <= 90 { return rune(c + 32) }
        return r
    }
    if c < 0xB5 { return r }
    let m = find_run(to_lower_runs[..], c)
    if m == none { return r }
    return rune(m)
}

/// The title-case form of r, or r when it has none. It is the upper
/// case except for the few letters that are two letters in one, whose
/// title case has only the first in capitals: U+01C6 (dz with caron)
/// gives U+01C5 where upper gives U+01C4.
pub fn title(r: rune) -> rune {
    let c = u32(r)
    if c < 0x80 { return upper(r) }
    let m = find_run(to_title_runs[..], c)
    if m != none { return rune(m) }
    return upper(r)
}

/// The next rune in r's case-folding orbit: the smallest rune larger
/// than r that equals it when case is ignored, or the smallest such
/// rune of all when r is the largest. A rune without case is its own
/// orbit. 'A' gives 'a' and 'a' gives 'A'; 'K' gives 'k', 'k' gives
/// the Kelvin sign U+212A, and that gives 'K'.
pub fn simple_fold(r: rune) -> rune {
    let x = u64(u32(r))
    mut lo: size = 0
    mut hi: size = fold_orbits.len()
    while lo < hi {
        let mid = lo + (hi - lo) / 2
        let e = fold_orbits[mid]
        let from = e >> 24
        if x < from {
            hi = mid
        } else if x > from {
            lo = mid + 1
        } else {
            return rune(u32(e & 0xFFFFFF))
        }
    }
    let l = lower(r)
    if l != r { return l }
    return upper(r)
}

// ---------------------------------------------------------------------
// Classes

/// Whether r is a letter (category L).
pub fn is_letter(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) }
    return in_class(letter_ranges[..], c)
}

/// Whether r is an upper-case letter (category Lu).
pub fn is_upper(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return c >= 65 && c <= 90 }
    return in_class(upper_ranges[..], c)
}

/// Whether r is a lower-case letter (category Ll).
pub fn is_lower(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return c >= 97 && c <= 122 }
    return in_class(lower_ranges[..], c)
}

/// Whether r is a decimal digit (category Nd) in any script.
pub fn is_digit(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return c >= 48 && c <= 57 }
    return in_class(digit_ranges[..], c)
}

/// Whether r is a number (category N): the digits, and also letter
/// numbers such as Roman numerals, fractions and superscripts.
pub fn is_number(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return c >= 48 && c <= 57 }
    return in_class(number_ranges[..], c)
}

/// Whether r is white space (property White_Space).
pub fn is_space(r: rune) -> bool {
    let c = u32(r)
    if c < 0x80 { return c == 32 || (c >= 9 && c <= 13) }
    return in_class(space_ranges[..], c)
}

/// Whether r is punctuation (category P). The symbols are not: '+',
/// '$', '<' and '^' are in is_symbol.
pub fn is_punct(r: rune) -> bool {
    return in_class(punct_ranges[..], u32(r))
}

/// Whether r is a symbol (category S): mathematical, currency,
/// modifier and other symbols.
pub fn is_symbol(r: rune) -> bool {
    return in_class(symbol_ranges[..], u32(r))
}

/// Whether r is a control character (category Cc).
pub fn is_control(r: rune) -> bool {
    return in_class(control_ranges[..], u32(r))
}

// ---------------------------------------------------------------------
// Strings

/// The rune at byte offset i of s and its length in bytes; an invalid
/// or truncated sequence is U+FFFD taking one byte (SPEC §5.2).
pub fn decode_rune(s: string, i: size) -> (rune, size) {
    let b0 = u32(s[i])
    if b0 < 0x80 { return (rune(b0), 1) }
    mut need: size = 0
    mut cp: u32 = 0
    mut min: u32 = 0
    if b0 >= 0xC2 && b0 <= 0xDF {
        need = 1
        cp = b0 & 0x1F
        min = 0x80
    } else if b0 >= 0xE0 && b0 <= 0xEF {
        need = 2
        cp = b0 & 0x0F
        min = 0x800
    } else if b0 >= 0xF0 && b0 <= 0xF4 {
        need = 3
        cp = b0 & 0x07
        min = 0x10000
    } else {
        return (rune(0xFFFD), 1)
    }
    if i + need >= s.len() { return (rune(0xFFFD), 1) }
    for k in 1..=need {
        let b = u32(s[i + k])
        if b < 0x80 || b > 0xBF { return (rune(0xFFFD), 1) }
        cp = (cp << 6) | (b & 0x3F)
    }
    if cp < min || cp > 0x10FFFF || (cp >= 0xD800 && cp <= 0xDFFF) { return (rune(0xFFFD), 1) }
    return (rune(cp), need + 1)
}

// The upper-case form of a code point when it is more than one rune,
// else the empty string.
fn full_upper(c: u32) -> string {
    return match c {
        0xDF   => "SS"
        0x149  => "\u{2BC}N"
        0x1F0  => "J\u{30C}"
        0x587  => "\u{535}\u{552}"
        0xFB00 => "FF"
        0xFB01 => "FI"
        0xFB02 => "FL"
        0xFB03 => "FFI"
        0xFB04 => "FFL"
        0xFB05 => "ST"
        0xFB06 => "ST"
        _      => ""
    }
}

// The same for title case: only the first letter is a capital.
fn full_title(c: u32) -> string {
    return match c {
        0xDF   => "Ss"
        0x149  => "\u{2BC}N"
        0x1F0  => "J\u{30C}"
        0x587  => "\u{535}\u{582}"
        0xFB00 => "Ff"
        0xFB01 => "Fi"
        0xFB02 => "Fl"
        0xFB03 => "Ffi"
        0xFB04 => "Ffl"
        0xFB05 => "St"
        0xFB06 => "St"
        _      => ""
    }
}

let to_upper_case: int = 0
let to_lower_case: int = 1
let to_title_case: int = 2

// s with every rune mapped. A byte that is not part of a valid UTF-8
// sequence is copied as it is: a string is bytes (SPEC §5.1), and
// changing case must not destroy the ones that are not text.
fn convert(s: string, mode: int) -> string {
    mut sb = strbuf()
    mut i: size = 0
    while i < s.len() {
        let b = s[i]
        if b < 0x80 {
            if mode == to_lower_case {
                if b >= 65 && b <= 90 { sb.push_byte(b + 32) } else { sb.push_byte(b) }
            } else {
                if b >= 97 && b <= 122 { sb.push_byte(b - 32) } else { sb.push_byte(b) }
            }
            i += 1
            continue
        }
        let (r, n) = decode_rune(s, i)
        i += n
        if n == 1 {
            sb.push_byte(b)
            continue
        }
        if mode == to_lower_case {
            sb.push_rune(lower(r))
            continue
        }
        let full = if mode == to_upper_case { full_upper(u32(r)) } else { full_title(u32(r)) }
        if full.len() > 0 {
            sb.push(full)
        } else if mode == to_upper_case {
            sb.push_rune(upper(r))
        } else {
            sb.push_rune(title(r))
        }
    }
    return sb.into_string()
}

/// s in upper case: every rune mapped by upper, and the few that have
/// no single upper-case rune written out, so a sharp s becomes "SS"
/// and the ligature U+FB01 becomes "FI". Bytes that are not UTF-8 pass
/// through.
pub fn to_upper(s: string) -> string {
    return convert(s, to_upper_case)
}

/// s in lower case: every rune mapped by lower. No mapping depends on
/// context, so a sigma at the end of a word becomes U+03C3 like any
/// other and not the final form U+03C2. Bytes that are not UTF-8 pass
/// through.
pub fn to_lower(s: string) -> string {
    return convert(s, to_lower_case)
}

/// s with every rune in title case, which is upper case except for
/// the double letters (see title); a sharp s becomes "Ss". This maps
/// every rune, as to_upper does; it does not find the words of s and
/// capitalise their first letters.
pub fn to_title(s: string) -> string {
    return convert(s, to_title_case)
}

// Whether two different runes are equal under simple case folding.
fn fold_equal(a: rune, b: rune) -> bool {
    mut lo = u32(a)
    mut hi = u32(b)
    if hi < lo {
        lo = u32(b)
        hi = u32(a)
    }
    if hi < 0x80 { return lo >= 65 && lo <= 90 && hi == lo + 32 }
    // Walk the orbit of the smaller one upwards; it wraps to its
    // smallest member after the largest.
    mut r = u32(simple_fold(rune(lo)))
    while r != lo && r < hi { r = u32(simple_fold(rune(r))) }
    return r == hi
}

/// Whether a and b are the same text when case is ignored, by simple
/// case folding rune by rune: "Straße" equals "STRAßE" and not
/// "STRASSE", and nothing is normalised. Bytes that are not UTF-8 are
/// equal only to the same bytes.
pub fn equal_fold(a: string, b: string) -> bool {
    mut i: size = 0
    mut j: size = 0
    while i < a.len() && j < b.len() {
        let x = a[i]
        let y = b[j]
        if x < 0x80 && y < 0x80 {
            if x != y {
                let l = x | 0x20
                if l != y | 0x20 || l < 97 || l > 122 { return false }
            }
            i += 1
            j += 1
            continue
        }
        let (ra, na) = decode_rune(a, i)
        let (rb, nb) = decode_rune(b, j)
        let bad_a = x >= 0x80 && na == 1
        let bad_b = y >= 0x80 && nb == 1
        if bad_a || bad_b {
            if !bad_a || !bad_b || x != y { return false }
        } else if ra != rb && !fold_equal(ra, rb) {
            return false
        }
        i += na
        j += nb
    }
    return i == a.len() && j == b.len()
}
