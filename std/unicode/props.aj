// Case folding, general categories and scripts.
//
//   unicode.fold_string("Straße")           // "strasse"
//   unicode.caseless_equal("STRASSE", "straße")
//   unicode.category('€')                   // Category.Sc
//   unicode.script('я')                     // "Cyrillic"
//
// Collation, the order in which a language sorts its words, is not
// here: it needs the tailorings of CLDR, which this library does not
// carry. Strings compare by their bytes, which for UTF-8 is the order
// of their code points.

/// The simple case folding of r (statuses C and S of CaseFolding.txt):
/// one code point that every case variant of r shares, so two runes
/// are the same letter when their folds are equal. It is the lower
/// case for nearly all letters; Cherokee folds to its capitals.
pub fn fold(r: rune) -> rune {
    let c = u32(r)
    if c < 0x80 {
        if c >= 65 && c <= 90 { return rune(c + 32) }
        return r
    }
    if c < 0xB5 { return r }
    let m = find_run(fold_runs[..], c)
    if m == none { return r }
    return rune(m)
}

// The full_folds entry of c, or 0.
fn full_fold(c: u32) -> u64 {
    if c < 0xDF || c > 0xFFFF { return 0 }
    let x = u64(c)
    var lo: size = 0
    var hi: size = full_folds.len()
    while lo < hi {
        let mid = lo + (hi - lo) / 2
        let e = full_folds[mid]
        let k = e >> 48
        if x < k {
            hi = mid
        } else if x > k {
            lo = mid + 1
        } else {
            return e
        }
    }
    return 0
}

/// s case-folded in full (statuses C and F): the text to compare or to
/// index when case must not matter. Unlike to_lower it is not for
/// display, and unlike fold it may lengthen: a sharp s folds to "ss"
/// and the ligature U+FB01 to "fi". Nothing depends on a locale: a
/// capital I folds to i and a dotless i stays what it is. Bytes that
/// are not UTF-8 pass through.
pub fn fold_string(s: string) -> string {
    var sb = strbuf()
    var i: size = 0
    while i < s.len() {
        let b = s[i]
        if b < 0x80 {
            if b >= 65 && b <= 90 { sb.push_byte(b + 32) } else { sb.push_byte(b) }
            i += 1
            continue
        }
        let (r, n) = decode_rune(s, i)
        i += n
        if n == 1 {
            sb.push_byte(b)
            continue
        }
        let e = full_fold(u32(r))
        if e == 0 {
            sb.push_rune(fold(r))
            continue
        }
        sb.push_rune(rune(u32((e >> 32) & 0xFFFF)))
        sb.push_rune(rune(u32((e >> 16) & 0xFFFF)))
        if e & 0xFFFF != 0 { sb.push_rune(rune(u32(e & 0xFFFF))) }
    }
    return sb.into_string()
}

/// Whether a and b are the same text when case is ignored, by full
/// case folding: "Straße" equals "STRASSE", which equal_fold denies.
/// Nothing is normalised: a letter with its accent as one code point
/// differs from the same with a combining accent.
pub fn caseless_equal(a: string, b: string) -> bool {
    if a == b { return true }
    return fold_string(a) == fold_string(b)
}

/// Whether a and b are the same text when case and the choice between
/// composed and decomposed forms are both ignored: the canonical
/// caseless match of the standard (definition D145),
/// NFD(fold(NFD(a))) == NFD(fold(NFD(b))).
pub fn canonical_caseless_equal(a: string, b: string) -> bool {
    if a == b { return true }
    let x = normalize(fold_string(normalize(a, Form.Nfd)), Form.Nfd)
    let y = normalize(fold_string(normalize(b, Form.Nfd)), Form.Nfd)
    return x == y
}

/// A general category, under the two-letter name the standard gives
/// it.
pub enum Category {
    /// Unassigned: no character, or not yet.
    Cn
    /// Letter, upper case.
    Lu
    /// Letter, lower case.
    Ll
    /// Letter, title case.
    Lt
    /// Letter, modifier.
    Lm
    /// Letter, other: the letters of scripts without case.
    Lo
    /// Mark, nonspacing.
    Mn
    /// Mark, spacing combining.
    Mc
    /// Mark, enclosing.
    Me
    /// Number, decimal digit.
    Nd
    /// Number, letter.
    Nl
    /// Number, other.
    No
    /// Punctuation, connector.
    Pc
    /// Punctuation, dash.
    Pd
    /// Punctuation, open.
    Ps
    /// Punctuation, close.
    Pe
    /// Punctuation, initial quote.
    Pi
    /// Punctuation, final quote.
    Pf
    /// Punctuation, other.
    Po
    /// Symbol, math.
    Sm
    /// Symbol, currency.
    Sc
    /// Symbol, modifier.
    Sk
    /// Symbol, other.
    So
    /// Separator, space.
    Zs
    /// Separator, line.
    Zl
    /// Separator, paragraph.
    Zp
    /// Other, control.
    Cc
    /// Other, format.
    Cf
    /// Other, surrogate.
    Cs
    /// Other, private use.
    Co
}

/// The two-letter name of the category.
pub fn (c: Category) name() -> string {
    let names = "CnLuLlLtLmLoMnMcMeNdNlNoPcPdPsPePiPfPoSmScSkSoZsZlZpCcCfCsCo"
    let i = size(c) * 2
    return names[i..i + 2].copy()
}

/// The general category of r.
pub fn category(r: rune) -> Category {
    return Category.from_ordinal(start_of(category_starts[..], u32(r))) or Category.Cn
}

/// Whether r is a combining mark (categories Mn, Mc and Me).
pub fn is_mark(r: rune) -> bool {
    return match category(r) {
        Mn | Mc | Me => true
        _            => false
    }
}

/// Whether r is assigned to a character, a private-use code point
/// included, in this version of Unicode.
pub fn is_assigned(r: rune) -> bool {
    return match category(r) {
        Cn => false
        _  => true
    }
}

/// The script of r, under the name Scripts.txt gives it: "Latin",
/// "Greek", "Han", "Common" for what several scripts share (digits,
/// punctuation), "Inherited" for marks that take the script of their
/// base, and "Unknown" for a code point without one.
pub fn script(r: rune) -> string {
    return script_names[size(start_of(script_starts[..], u32(r)))].copy()
}

/// Whether r belongs to the named script, as script names it.
pub fn in_script(r: rune, name: string) -> bool {
    return script(r) == name
}
