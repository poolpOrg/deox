// Normalisation (UAX #15): the four forms, a test that costs nothing
// for text already normal, and a Normalizer for text that arrives in
// pieces.
//
//   unicode.normalize("e\u{301}", unicode.Form.Nfc)   // "é", one code point
//   unicode.is_normalized(s, unicode.Form.Nfc)
//
// The work is done one run at a time, a run being a starter and what
// may combine with it, so memory is bounded by the longest run of the
// input and not by its length; a run of marks however long is put in
// order in linear time. Nothing is inserted to cut a long run short:
// the result is exactly the form asked for, not the Stream-Safe Text
// Format. A byte that is not UTF-8 passes through and ends a run.

/// A normalisation form.
pub enum Form {
    /// Canonical decomposition, then canonical composition: the form of
    /// the web and of most stored text.
    Nfc
    /// Canonical decomposition.
    Nfd
    /// Compatibility decomposition, then canonical composition: also
    /// folds ligatures, width variants, superscripts and the like, and
    /// so loses distinctions. For identifiers and search keys.
    Nfkc
    /// Compatibility decomposition.
    Nfkd
}

fn (f: Form) composes() -> bool {
    return match f {
        Nfc | Nfkc => true
        _          => false
    }
}

fn (f: Form) compat() -> bool {
    return match f {
        Nfkc | Nfkd => true
        _           => false
    }
}

// The number of the range of a prop table that holds c, or 0.
fn prop_of(t: []u64, c: u32) -> u64 {
    let x = u64(c)
    var lo: size = 0
    var hi = t.len()
    while lo < hi {
        let mid = lo + (hi - lo) / 2
        let e = t[mid]
        if x < e >> 40 {
            hi = mid
        } else if x > (e >> 16) & 0xFFFFFF {
            lo = mid + 1
        } else {
            return e & 0xFFFF
        }
    }
    return 0
}

// The number a table of starts gives c: that of the last entry at or
// below it.
fn start_of(t: []u32, c: u32) -> u32 {
    var lo: size = 0
    var hi = t.len()
    while hi - lo > 1 {
        let mid = lo + (hi - lo) / 2
        if t[mid] >> 11 <= c { lo = mid } else { hi = mid }
    }
    return t[lo] & 0x7FF
}

// The norm_props entry of c (tables.aj says what its bits are).
@inline fn norm_prop(c: u32) -> u64 {
    if c < 0xA0 { return 0 }
    return prop_of(norm_props[..], c)
}

let hangul_s: u32 = 0xAC00
let hangul_l: u32 = 0x1100
let hangul_v: u32 = 0x1161
let hangul_t: u32 = 0x11A7
let hangul_count: u32 = 11172

// What a followed by b composes to, or 0.
fn compose_pair(a: u32, b: u32) -> u32 {
    if a >= hangul_l && a < hangul_l + 19 {
        if b >= hangul_v && b < hangul_v + 21 { return hangul_s + ((a - hangul_l) * 21 + (b - hangul_v)) * 28 }
        return 0
    }
    if a >= hangul_s && a < hangul_s + hangul_count {
        if (a - hangul_s) % 28 == 0 && b > hangul_t && b < hangul_t + 28 { return a + (b - hangul_t) }
        return 0
    }
    let key = (u64(a) << 21) | u64(b)
    var lo: size = 0
    var hi: size = compose_pairs.len()
    while lo < hi {
        let mid = lo + (hi - lo) / 2
        let e = compose_pairs[mid]
        let k = e >> 21
        if key < k {
            hi = mid
        } else if key > k {
            lo = mid + 1
        } else {
            return u32(e & 0x1FFFFF)
        }
    }
    return 0
}

// The entry of c in a decomposition table, or 0.
fn decomp_entry(t: []u64, c: u32) -> u64 {
    let x = u64(c)
    var lo: size = 0
    var hi = t.len()
    while lo < hi {
        let mid = lo + (hi - lo) / 2
        let e = t[mid]
        let k = e >> 32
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

// One run being normalised. An element of buf is a code point with
// its combining class above bit 21.
struct Run {
    buf: List[u32]
    composes: bool
    compat: bool
    // Whether the classes in buf are in canonical order so far.
    ordered: bool
    last_class: u32
}

fn new_run(form: Form) -> Run {
    return Run{ buf: List[u32](), composes: form.composes(), compat: form.compat(), ordered: true, last_class: 0 }
}

// Puts buf in canonical order: a stable sort by combining class of
// each stretch between starters. Short stretches by insertion, long
// ones by counting, so that a hostile run of marks costs linear time.
fn (r: inout Run) order() {
    let n = r.buf.len()
    var i: size = 0
    while i < n {
        if r.buf[i] >> 21 == 0 {
            i += 1
            continue
        }
        var j = i
        while j < n && r.buf[j] >> 21 != 0 { j += 1 }
        if j - i <= 32 {
            for k in i + 1..j {
                let e = r.buf[k]
                var m = k
                while m > i && r.buf[m - 1] >> 21 > e >> 21 {
                    r.buf[m] = r.buf[m - 1]
                    m -= 1
                }
                r.buf[m] = e
            }
        } else {
            var counts = list_filled[size](257, 0)
            for k in i..j { counts[size(r.buf[k] >> 21) + 1] += 1 }
            let classes: size = 257
            for c in 1..classes { counts[c] += counts[c - 1] }
            var sorted = list_filled[u32](j - i, 0)
            for k in i..j {
                let cc = size(r.buf[k] >> 21)
                sorted[counts[cc]] = r.buf[k]
                counts[cc] += 1
            }
            for k in i..j { r.buf[k] = sorted[k - i] }
        }
        i = j
    }
    r.ordered = true
}

// Composes buf in place (the canonical composition algorithm).
fn (r: inout Run) compose() {
    let n = r.buf.len()
    var w: size = 0
    var have_starter = false
    var starter: size = 0
    // The class of the last element kept after the starter; none is
    // written as 256, and a starter kept after it as 0, which blocks.
    var last: u32 = 256
    for i in 0..n {
        let e = r.buf[i]
        let cc = e >> 21
        if have_starter && (last == 256 || last < cc) {
            let c = compose_pair(r.buf[starter] & 0x1FFFFF, e & 0x1FFFFF)
            if c != 0 {
                r.buf[starter] = c
                continue
            }
        }
        if cc == 0 {
            have_starter = true
            starter = w
            last = 256
        } else {
            last = cc
        }
        r.buf[w] = e
        w += 1
    }
    r.buf.truncate(w)
}

// Writes the run out, normalised, and empties it.
fn (r: inout Run) flush(out: inout strbuf) {
    if r.buf.len() == 0 { return }
    if !r.ordered { r.order() }
    if r.composes && r.buf.len() > 1 { r.compose() }
    for e in r.buf { out.push_rune(rune(e & 0x1FFFFF)) }
    r.buf.clear()
    r.last_class = 0
}

// Adds a code point that has no decomposition.
fn (r: inout Run) add(c: u32, p: u64, out: inout strbuf) {
    let cc = u32(p & 0xFF)
    if cc == 0 {
        // A starter ends the run before it, unless it may compose with
        // what precedes it: NFC_QC is Maybe for exactly those.
        if !r.composes || (p >> 8) & 3 != 2 { r.flush(&out) }
        r.buf.push(c)
        r.last_class = 0
        return
    }
    if cc < r.last_class { r.ordered = false }
    r.last_class = cc
    r.buf.push((cc << 21) | c)
}

// Adds any code point, decomposed.
fn (r: inout Run) add_rune(c: u32, out: inout strbuf) {
    if c < 0xA0 {
        r.flush(&out)
        r.buf.push(c)
        return
    }
    if c >= hangul_s && c < hangul_s + hangul_count {
        let s = c - hangul_s
        r.flush(&out)
        r.buf.push(hangul_l + s / 588)
        r.buf.push(hangul_v + (s % 588) / 28)
        if s % 28 != 0 { r.buf.push(hangul_t + s % 28) }
        return
    }
    let p = norm_prop(c)
    var e: u64 = 0
    if r.compat && p & 0x2000 != 0 { e = decomp_entry(decomp_compat[..], c) }
    if e == 0 && p & 0x1000 != 0 { e = decomp_entry(decomp_canon[..], c) }
    if e == 0 {
        r.add(c, p, &out)
        return
    }
    let at = size((e >> 8) & 0xFFFFFF)
    if e & 0xFF == 1 {
        let d = u32(at)
        r.add(d, norm_prop(d), &out)
        return
    }
    for k in 0..size(e & 0xFF) {
        let d = decomp_pool[at + k]
        r.add(d, norm_prop(d), &out)
    }
}

// Feeds the whole of s through the run.
fn (r: inout Run) feed(s: string, out: inout strbuf) {
    var i: size = 0
    let n = s.len()
    while i < n {
        let b = s[i]
        if b < 0x80 {
            // An ASCII byte followed by another combines with nothing.
            if i + 1 < n && s[i + 1] < 0x80 {
                r.flush(&out)
                out.push_byte(b)
            } else {
                r.flush(&out)
                r.buf.push(u32(b))
            }
            i += 1
            continue
        }
        let (c, len) = decode_rune(s, i)
        if len == 1 {
            r.flush(&out)
            out.push_byte(b)
        } else {
            r.add_rune(u32(c), &out)
        }
        i += len
    }
}

// Whether every byte of s is ASCII.
fn is_ascii(s: string) -> bool {
    for i in 0..s.len() {
        if s[i] >= 0x80 { return false }
    }
    return true
}

/// s in the given normalisation form. Text that is canonically
/// equivalent comes out as the same bytes. Bytes that are not UTF-8
/// pass through as they are.
pub fn normalize(s: string, form: Form) -> string {
    if is_ascii(s) { return s.copy() }
    var r = new_run(form)
    var out = strbuf()
    r.feed(s, &out)
    r.flush(&out)
    return out.into_string()
}

/// Whether s is already in the given form: `normalize(s, form) == s`,
/// answered from the quick-check properties without normalising when
/// they can tell, which for text in the form is nearly always.
pub fn is_normalized(s: string, form: Form) -> bool {
    let shift: u64 = match form {
        Nfc  => 8
        Nfkc => 10
        Nfd  => 12
        Nfkd => 13
    }
    let decomposed = !form.composes()
    var last: u64 = 0
    var i: size = 0
    let n = s.len()
    while i < n {
        if s[i] < 0x80 {
            last = 0
            i += 1
            continue
        }
        let (c, len) = decode_rune(s, i)
        i += len
        if len == 1 {
            last = 0
            continue
        }
        let x = u32(c)
        if decomposed && x >= hangul_s && x < hangul_s + hangul_count { return false }
        let p = norm_prop(x)
        let cc = p & 0xFF
        if cc != 0 && last > cc { return false }
        last = cc
        if decomposed {
            if (p >> shift) & 1 != 0 { return false }
        } else {
            let qc = (p >> shift) & 3
            if qc == 1 { return false }
            if qc == 2 { return normalize(s, form) == s }
        }
    }
    return true
}

/// Whether a and b are canonically equivalent: the same text to a
/// reader, whatever mix of composed and decomposed forms each uses.
pub fn equivalent(a: string, b: string) -> bool {
    if a == b { return true }
    return normalize(a, Form.Nfd) == normalize(b, Form.Nfd)
}

/// Normalises text that arrives in pieces, so that a stream need not
/// be held whole: the concatenation of what write and finish return is
/// the normal form of the concatenation of what was written, wherever
/// the pieces are cut, inside a UTF-8 sequence included.
pub struct Normalizer {
    run: Run
    // The bytes of a UTF-8 sequence cut short by the end of a piece.
    cut: string
}

/// A Normalizer for the given form.
pub fn normalizer(form: Form) -> Normalizer {
    return Normalizer{ run: new_run(form), cut: "" }
}

// How many bytes at the end of s begin a UTF-8 sequence that the next
// piece may complete.
fn cut_length(s: string) -> size {
    let n = s.len()
    var back: size = 1
    while back <= 3 && back <= n {
        let b = s[n - back]
        if b >= 0xC0 {
            var need: size = 2
            if b >= 0xF0 {
                need = 4
            } else if b >= 0xE0 {
                need = 3
            }
            if need > back { return back }
            return 0
        }
        if b < 0x80 { return 0 }
        back += 1
    }
    return 0
}

/// Takes the next piece and returns the output that is now settled.
/// The last run stays inside until more text or finish shows where it
/// ends.
pub fn (z: inout Normalizer) write(piece: string) -> string {
    var out = strbuf()
    let text = if z.cut.len() > 0 { z.cut + piece } else { piece.copy() }
    let keep = cut_length(text)
    let whole = text.len() - keep
    z.cut = text[whole..].copy()
    z.run.feed(text[..whole], &out)
    return out.into_string()
}

/// Ends the text and returns the rest of the output. The Normalizer is
/// then ready for another text.
pub fn (z: inout Normalizer) finish() -> string {
    var out = strbuf()
    z.run.flush(&out)
    // A sequence the text ended inside is not UTF-8: it passes through.
    out.push(z.cut)
    z.cut = ""
    return out.into_string()
}
