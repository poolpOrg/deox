// Grapheme clusters (UAX #29, extended grapheme clusters): what a
// reader calls a character, which may be several code points: a letter
// and its accents, a Hangul syllable written as jamo, an emoji made of
// several joined by U+200D, a flag made of two regional indicators.
// And the width of text in a terminal, which is counted over them.
//
//   unicode.graphemes("e\u{301}🇫🇷")     // ["e\u{301}", "🇫🇷"]
//   unicode.grapheme_count(s)
//   unicode.width("日本語")             // 6

// The values of Grapheme_Cluster_Break, as internal/unicodegen
// numbers them in break_props; LV and LVT are computed.
let gb_cr: u64 = 1
let gb_lf: u64 = 2
let gb_control: u64 = 3
let gb_extend: u64 = 4
let gb_zwj: u64 = 5
let gb_regional: u64 = 6
let gb_prepend: u64 = 7
let gb_spacing: u64 = 8
let gb_l: u64 = 9
let gb_v: u64 = 10
let gb_t: u64 = 11
let gb_lv: u64 = 12
let gb_lvt: u64 = 13

let pictographic: u64 = 0x10

// The break_props entry of c, with LV or LVT filled in for a Hangul
// syllable.
fn break_prop(c: u32) -> u64 {
    if c < 0x7F {
        if c >= 0x20 { return 0 }
        if c == 13 { return gb_cr | 0x20 }
        if c == 10 { return gb_lf | 0x20 }
        return gb_control | 0x20
    }
    let p = prop_of(break_props[..], c)
    if c >= hangul_s && c < hangul_s + hangul_count {
        if (c - hangul_s) % 28 == 0 { return p | gb_lv }
        return p | gb_lvt
    }
    return p
}

/// The byte offset at which the grapheme cluster that starts at byte
/// offset i of s ends: `s[i..next_grapheme(s, i)]` is the cluster. This
/// walks a string cluster by cluster without allocating. i must be
/// less than `s.len()` and at the start of a cluster. A byte that is
/// not UTF-8 is a cluster of its own.
pub fn next_grapheme(s: string, i: size) -> size {
    let (r0, n0) = decode_rune(s, i)
    mut j = i + n0
    let p0 = break_prop(u32(r0))
    mut prev = p0 & 0xF
    // Regional indicators pair up from the start of their run.
    mut regional: size = 0
    if prev == gb_regional { regional = 1 }
    // 1 after a pictographic and any Extend, 2 after a ZWJ behind that.
    mut emoji: int = 0
    if p0 & pictographic != 0 { emoji = 1 }
    let n = s.len()
    while j < n {
        let (r, len) = decode_rune(s, j)
        let p = break_prop(u32(r))
        let cur = p & 0xF
        mut joins = false
        if prev == gb_cr {
            joins = cur == gb_lf
        } else if prev == gb_lf || prev == gb_control || cur == gb_cr || cur == gb_lf || cur == gb_control {
            joins = false
        } else if cur == gb_extend || cur == gb_zwj || cur == gb_spacing || prev == gb_prepend {
            joins = true
        } else if prev == gb_l {
            joins = cur == gb_l || cur == gb_v || cur == gb_lv || cur == gb_lvt
        } else if prev == gb_lv || prev == gb_v {
            joins = cur == gb_v || cur == gb_t
        } else if prev == gb_lvt || prev == gb_t {
            joins = cur == gb_t
        } else if emoji == 2 && p & pictographic != 0 {
            joins = true
        } else if prev == gb_regional && cur == gb_regional {
            joins = regional % 2 == 1
        }
        if !joins { break }
        if p & pictographic != 0 {
            emoji = 1
        } else if cur == gb_zwj && emoji == 1 {
            emoji = 2
        } else if cur != gb_extend || emoji != 1 {
            emoji = 0
        }
        if cur == gb_regional { regional += 1 } else { regional = 0 }
        prev = cur
        j += len
    }
    return j
}

/// The grapheme clusters of s, in order; joined they are s. Each is a
/// substring that shares the bytes of s.
pub fn graphemes(s: string) -> List[string] {
    mut out = List[string]()
    mut i: size = 0
    while i < s.len() {
        let j = next_grapheme(s, i)
        out.push(s[i..j].copy())
        i = j
    }
    return out
}

/// How many grapheme clusters s holds: its length as a reader counts
/// it.
pub fn grapheme_count(s: string) -> size {
    mut count: size = 0
    mut i: size = 0
    let n = s.len()
    while i < n {
        // Two ASCII bytes in a row, CR aside, are two clusters.
        if s[i] < 0x80 && s[i] != 13 && (i + 1 == n || s[i + 1] < 0x80) {
            i += 1
        } else {
            i = next_grapheme(s, i)
        }
        count += 1
    }
    return count
}

@inline fn width_of(p: u64) -> size {
    let w = (p >> 5) & 3
    if w == 0 { return 1 }
    if w == 1 { return 0 }
    return 2
}

/// The columns r takes in a terminal: 0 for a combining mark, a
/// control or format character, and the vowels and finals of
/// conjoining Hangul; 2 for an East Asian wide or fullwidth character,
/// which is most of CJK and most emoji; 1 for the rest. Characters of
/// ambiguous width (Greek and Cyrillic in an East Asian font, box
/// drawing) count 1, as outside a legacy CJK locale.
pub fn rune_width(r: rune) -> size {
    return width_of(break_prop(u32(r)))
}

/// The columns s takes in a terminal: the sum over its grapheme
/// clusters, a cluster taking the sum of its runes' widths, except
/// that an emoji sequence is one picture: a pictographic with a
/// variation selector 16, a modifier or parts joined by U+200D takes 2
/// columns, and so does a flag of two regional indicators. A tab, a
/// line break and the other controls count 0: where they move the
/// cursor is for the caller to say. Terminals differ on the newest
/// emoji; this is what a current one does.
pub fn width(s: string) -> size {
    mut total: size = 0
    mut i: size = 0
    let n = s.len()
    while i < n {
        if s[i] < 0x80 && (i + 1 == n || s[i + 1] < 0x80) {
            if s[i] >= 0x20 && s[i] != 0x7F { total += 1 }
            i += 1
            continue
        }
        let end = next_grapheme(s, i)
        let (r0, n0) = decode_rune(s, i)
        let p0 = break_prop(u32(r0))
        mut w = width_of(p0)
        mut j = i + n0
        if p0 & pictographic != 0 {
            // One picture: wide when any part says so.
            while j < end {
                let (r, len) = decode_rune(s, j)
                if u32(r) == 0xFE0F || width_of(break_prop(u32(r))) == 2 { w = 2 }
                j += len
            }
        } else if p0 & 0xF == gb_regional {
            if j < end { w = 2 }
        } else {
            while j < end {
                let (r, len) = decode_rune(s, j)
                w += width_of(break_prop(u32(r)))
                j += len
            }
        }
        total += w
        i = end
    }
    return total
}
