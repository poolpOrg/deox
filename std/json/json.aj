// JSON: a Value tree, a parser that accepts exactly RFC 8259, and an
// encoder that writes object keys in sorted order so output is stable.
//
//   let v = json.parse(text)?
//   if let Some(name) = v.get("name") { print(name.as_string() or "") }
//   let out = v.encode()
//
// The parser is meant for text from anywhere. Whatever the input, it
// returns a Value or an Error and never panics, and it keeps no more
// than a small multiple of the text's length. It does not recurse:
// nesting costs heap, not stack, and is refused past a limit,
// max_depth unless parse_depth is given another, because a Value is
// dropped, copied and encoded by recursion and so must stay shallow
// enough for a task's stack. What it accepts is the grammar of RFC
// 8259 and nothing more: one value, with nothing after it but white
// space; no comments, trailing commas, single quotes, leading zeros,
// NaN or Infinity, and no byte order mark. Where the RFC leaves a
// choice:
//
// - A number is an f64. One too large for an f64, such as 1e400, is
//   an error and not an infinity; one too small is 0; an integer
//   beyond 2^53 is rounded to the nearest f64.
// - A string must be UTF-8: a byte sequence that is not, in the text,
//   is an error, and so is a `\u` escape for half a surrogate pair. A
//   parsed String is therefore always valid UTF-8; it may hold U+0000.
// - Of a key that an object repeats, the last value stands.
//
// Time is linear in the text, with one exception that is not the
// parser's to fix: the members of an object go into a Map, which
// hashes a string the same way in every program, so keys chosen to
// collide make an object of n members cost n*n steps; 20 000 such
// keys, 300 KB of text, take seconds. The size of the text is the
// caller's to bound before parsing, and for text from a stranger that
// bound is what keeps this in hand.
//
// encode writes valid JSON for any Value: NaN and the infinities
// become null, and bytes of a String that are not UTF-8 become U+FFFD.
import "strings"

/// One JSON value. Build one from its variants; read one by matching,
/// or with get, at and the as_ methods.
pub enum Value {
    /// `null`.
    Null
    /// `true` or `false`.
    Bool(bool)
    /// Every number is an f64, so an integer beyond 2^53 loses its low
    /// digits. Parsed, it is finite.
    Number(f64)
    /// A string, unescaped: the text itself, not its JSON spelling. Parsed,
    /// it is valid UTF-8.
    String(string)
    /// The elements in order.
    Array(List[Value])
    /// The members by key. Of a key that the text repeats, the last value
    /// stands.
    Object(Map[string, Value])
}

/// Why a text is not JSON, or not JSON this parser will take.
pub enum Error {
    /// What was wrong and the byte offset in the text where it was noticed.
    Syntax(at: size, msg: string)
    /// The array or object opening at byte at would be nested deeper than
    /// limit, counting the outermost as 1.
    TooDeep(at: size, limit: size)
}

/// The error as one line: "json: MSG at byte AT".
pub fn (e: Error) message() -> string {
    return match e {
        Syntax(at, msg)    => f"json: {msg} at byte {at}"
        TooDeep(at, limit) => f"json: nested deeper than {limit} at byte {at}"
    }
}

/// The member of an object, or None for anything else.
pub fn (v: Value) get(key: string) -> borrow Option[Value] {
    return match v {
        Object(m) => m.get(key)
        _         => None
    }
}

/// The element of an array, or None for anything else.
pub fn (v: Value) at(i: size) -> borrow Option[Value] {
    return match v {
        Array(xs) => xs.get(i)
        _         => None
    }
}

/// The number of elements or members; 0 for anything else.
pub fn (v: Value) len() -> size {
    return match v {
        Array(xs) => xs.len()
        Object(m) => m.len()
        _         => 0
    }
}

/// A copy of the text of a String; None for any other kind of value,
/// numbers included.
pub fn (v: Value) as_string() -> Option[string] {
    return match v {
        String(s) => Some(s.copy())
        _         => None
    }
}

/// The value of a Number; None for any other kind, including a String
/// that holds digits.
pub fn (v: Value) as_number() -> Option[f64] {
    return match v {
        Number(n) => Some(n)
        _         => None
    }
}

/// The value of a Bool; None for any other kind.
pub fn (v: Value) as_bool() -> Option[bool] {
    return match v {
        Bool(b) => Some(b)
        _       => None
    }
}

/// Whether the value is Null. A member that is absent is not a value
/// at all: get returns None for it.
pub fn (v: Value) is_null() -> bool {
    return match v {
        Null => true
        _    => false
    }
}

// ---------------------------------------------------------------------
// Parsing

fn is_space(b: u8) -> bool {
    return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

fn skip_space(s: string, pos: inout size) {
    while pos < s.len() && is_space(s[pos]) { pos += 1 }
}

fn fail[T](at: size, msg: string) -> Result[T, Error] {
    return Err(Error.Syntax(at: at, msg: msg.copy()))
}

fn expect(s: string, pos: inout size, word: string) -> Result[(), Error] {
    if pos + word.len() <= s.len() && s[pos..pos + word.len()] == word {
        pos += word.len()
        return Ok(())
    }
    return fail(pos, f"expected {word}")
}

fn hex_digit(b: u8) -> int {
    if b >= '0' && b <= '9' { return int(b) - int('0') }
    if b >= 'a' && b <= 'f' { return int(b) - int('a') + 10 }
    if b >= 'A' && b <= 'F' { return int(b) - int('A') + 10 }
    return -1
}

fn push_utf8(sb: inout strbuf, code: int) {
    if code < 0x80 {
        sb.push_byte(u8(code))
    } else if code < 0x800 {
        sb.push_byte(u8(0xC0 | (code >> 6)))
        sb.push_byte(u8(0x80 | (code & 0x3F)))
    } else if code < 0x10000 {
        sb.push_byte(u8(0xE0 | (code >> 12)))
        sb.push_byte(u8(0x80 | ((code >> 6) & 0x3F)))
        sb.push_byte(u8(0x80 | (code & 0x3F)))
    } else {
        sb.push_byte(u8(0xF0 | (code >> 18)))
        sb.push_byte(u8(0x80 | ((code >> 12) & 0x3F)))
        sb.push_byte(u8(0x80 | ((code >> 6) & 0x3F)))
        sb.push_byte(u8(0x80 | (code & 0x3F)))
    }
}

fn parse_hex4(s: string, pos: inout size) -> Result[int, Error] {
    if pos + 4 > s.len() { return fail(pos, "truncated \\u escape") }
    var code = 0
    for k in 0..size(4) {
        let d = hex_digit(s[pos + k])
        if d < 0 { return fail(pos + k, "bad hex digit in \\u escape") }
        code = code * 16 + d
    }
    pos += 4
    return Ok(code)
}

fn parse_string(s: string, pos: inout size) -> Result[string, Error] {
    pos += 1
    var sb = strbuf()
    loop {
        if pos >= s.len() { return fail(pos, "unterminated string") }
        let c = s[pos]
        if c == '"' {
            pos += 1
            return Ok(sb.into_string())
        }
        if c < 32 { return fail(pos, "control character in string") }
        if c >= 0x80 {
            // Only whole UTF-8 sequences: no stray or overlong bytes, no
            // surrogates, nothing past U+10FFFF.
            let (_, n) = strings.decode_rune(s, pos)
            if n == 1 { return fail(pos, "invalid UTF-8 in string") }
            sb.push(s[pos..pos + n])
            pos += n
            continue
        }
        if c != '\\' {
            sb.push_byte(c)
            pos += 1
            continue
        }
        pos += 1
        if pos >= s.len() { return fail(pos, "unterminated escape") }
        let e = s[pos]
        pos += 1
        if e == '"' { sb.push_byte('"') }
        else if e == '\\' { sb.push_byte('\\') }
        else if e == '/' { sb.push_byte('/') }
        else if e == 'b' { sb.push_byte(8) }
        else if e == 'f' { sb.push_byte(12) }
        else if e == 'n' { sb.push_byte('\n') }
        else if e == 'r' { sb.push_byte('\r') }
        else if e == 't' { sb.push_byte('\t') }
        else if e == 'u' {
            var code = parse_hex4(s, &pos)?
            if code >= 0xD800 && code <= 0xDBFF {
                // A high surrogate must be followed by \u and a low one.
                if pos + 6 <= s.len() && s[pos] == '\\' && s[pos + 1] == 'u' {
                    pos += 2
                    let low = parse_hex4(s, &pos)?
                    if low < 0xDC00 || low > 0xDFFF { return fail(pos, "bad low surrogate") }
                    code = 0x10000 + ((code - 0xD800) << 10) + (low - 0xDC00)
                } else {
                    return fail(pos, "lone high surrogate")
                }
            } else if code >= 0xDC00 && code <= 0xDFFF {
                return fail(pos, "lone low surrogate")
            }
            push_utf8(&sb, code)
        }
        else { return fail(pos - 1, "bad escape") }
    }
}

fn is_digit(b: u8) -> bool {
    return b >= '0' && b <= '9'
}

fn parse_number(s: string, pos: inout size) -> Result[Value, Error] {
    let start = pos
    if pos < s.len() && s[pos] == '-' { pos += 1 }
    if pos >= s.len() || !is_digit(s[pos]) { return fail(pos, "expected a digit") }
    if s[pos] == '0' {
        pos += 1
    } else {
        while pos < s.len() && is_digit(s[pos]) { pos += 1 }
    }
    if pos < s.len() && s[pos] == '.' {
        pos += 1
        if pos >= s.len() || !is_digit(s[pos]) { return fail(pos, "expected a digit after the point") }
        while pos < s.len() && is_digit(s[pos]) { pos += 1 }
    }
    if pos < s.len() && (s[pos] == 'e' || s[pos] == 'E') {
        pos += 1
        if pos < s.len() && (s[pos] == '+' || s[pos] == '-') { pos += 1 }
        if pos >= s.len() || !is_digit(s[pos]) { return fail(pos, "expected a digit in the exponent") }
        while pos < s.len() && is_digit(s[pos]) { pos += 1 }
    }
    let n = strings.parse_float(s[start..pos]) or return fail(start, "bad number")
    // The digits spell a number no f64 holds: an infinity is not JSON,
    // and would be written back as null.
    if n > 1.7976931348623157e308 || n < -1.7976931348623157e308 { return fail(start, "number out of range") }
    return Ok(Value.Number(n))
}

// The arrays and objects that have been opened and not yet closed,
// innermost last, with what each holds so far; for an object, also the
// key whose value is being read. The parser keeps them here instead of
// recursing, so the nesting of the text is never the depth of its own
// stack.
struct Open {
    // One entry per open container, true for an object.
    objects: List[bool]
    items: List[List[Value]]
    members: List[Map[string, Value]]
    keys: List[string]
}

// The key of an object's member and the colon after it.
fn parse_key(s: string, pos: inout size) -> Result[string, Error] {
    skip_space(s, &pos)
    if pos >= s.len() || s[pos] != '"' { return fail(pos, "expected a string key") }
    let key = parse_string(s, &pos)?
    skip_space(s, &pos)
    expect(s, &pos, ":")?
    return Ok(key)
}

// A value that is not an array or an object, starting at pos.
fn parse_scalar(s: string, pos: inout size) -> Result[Value, Error] {
    let c = s[pos]
    if c == '"' {
        let str = parse_string(s, &pos)?
        return Ok(Value.String(str))
    }
    if c == 't' {
        expect(s, &pos, "true")?
        return Ok(Value.Bool(true))
    }
    if c == 'f' {
        expect(s, &pos, "false")?
        return Ok(Value.Bool(false))
    }
    if c == 'n' {
        expect(s, &pos, "null")?
        return Ok(Value.Null)
    }
    if c == '-' || is_digit(c) { return parse_number(s, &pos) }
    return fail(pos, "unexpected character")
}

/// The deepest nesting of arrays and objects that parse accepts, the
/// outermost counting as 1. Far more than data has, and shallow enough
/// that a parsed Value can be dropped, copied and encoded, which all
/// recurse, in well under half of a task's stack.
pub let max_depth: size = 128

/// Parses a whole JSON text: one value, with only white space around
/// it. Never panics, whatever the text; nesting deeper than max_depth
/// is the error TooDeep.
pub fn parse(s: string) -> Result[Value, Error] {
    return parse_depth(s, max_depth)
}

/// parse with a nesting limit of the caller's choosing: 1 allows an
/// array of scalars, 0 scalars only. The parser itself has no need of
/// a limit, but the Value has: every level is a frame on the stack of
/// whoever drops, copies or encodes it, and a task's stack holds a few
/// hundred of encode's, so raise the limit only for a Value handled on
/// a stack known to be large enough.
pub fn parse_depth(s: string, limit: size) -> Result[Value, Error] {
    var pos: size = 0
    var open = Open{ objects: List[bool](), items: List[List[Value]](), members: List[Map[string, Value]](), keys: List[string]() }
    loop {
        // A value starts here: the whole text's, an element's or a
        // member's.
        skip_space(s, &pos)
        if pos >= s.len() { return fail(pos, "unexpected end") }
        let c = s[pos]
        var done = Value.Null
        if c == '[' || c == '{' {
            if open.objects.len() >= limit { return Err(Error.TooDeep(at: pos, limit: limit)) }
            pos += 1
            skip_space(s, &pos)
            if c == '[' {
                if !(pos < s.len() && s[pos] == ']') {
                    open.objects.push(false)
                    open.items.push(List[Value]())
                    continue
                }
                pos += 1
                done = Value.Array(List[Value]())
            } else {
                if !(pos < s.len() && s[pos] == '}') {
                    open.keys.push(parse_key(s, &pos)?)
                    open.objects.push(true)
                    open.members.push(Map[string, Value]())
                    continue
                }
                pos += 1
                done = Value.Object(Map[string, Value]())
            }
        } else {
            done = parse_scalar(s, &pos)?
        }
        // A finished value goes into the innermost open container, and
        // what follows it there is read: a comma, and another value is
        // due; or the end of the container, which is then the next
        // finished value, and may close the one around it in turn.
        var finished = Some(done)
        while let Some(v) = own finished {
            if open.objects.len() == 0 {
                skip_space(s, &pos)
                if pos != s.len() { return fail(pos, "trailing characters") }
                return Ok(v)
            }
            skip_space(s, &pos)
            if open.objects.get(open.objects.len() - 1) or false {
                open.members[open.members.len() - 1].insert(open.keys.pop() or "", v)
                if pos >= s.len() { return fail(pos, "unterminated object") }
                let d = s[pos]
                pos += 1
                if d == ',' {
                    open.keys.push(parse_key(s, &pos)?)
                    finished = None
                } else if d == '}' {
                    discard open.objects.pop()
                    finished = Some(Value.Object(open.members.pop() or Map[string, Value]()))
                } else {
                    return fail(pos - 1, "expected , or } in object")
                }
            } else {
                open.items[open.items.len() - 1].push(v)
                if pos >= s.len() { return fail(pos, "unterminated array") }
                let d = s[pos]
                pos += 1
                if d == ',' {
                    finished = None
                } else if d == ']' {
                    discard open.objects.pop()
                    finished = Some(Value.Array(open.items.pop() or List[Value]()))
                } else {
                    return fail(pos - 1, "expected , or ] in array")
                }
            }
        }
    }
}

// ---------------------------------------------------------------------
// Encoding

let hex_digits = "0123456789abcdef"

// A string in its JSON spelling. Whole UTF-8 sequences go out as they
// are, and a byte that is part of none as U+FFFD, so the output is
// JSON whatever the string held.
fn write_string(s: string, sb: inout strbuf) {
    sb.push_byte('"')
    var i: size = 0
    while i < s.len() {
        let b = s[i]
        if b >= 0x80 {
            let (_, n) = strings.decode_rune(s, i)
            if n == 1 { sb.push("\u{FFFD}") } else { sb.push(s[i..i + n]) }
            i += n
            continue
        }
        if b == '"' { sb.push("\\\"") }
        else if b == '\\' { sb.push("\\\\") }
        else if b == '\n' { sb.push("\\n") }
        else if b == '\r' { sb.push("\\r") }
        else if b == '\t' { sb.push("\\t") }
        else if b < 32 {
            sb.push("\\u00")
            sb.push_byte(hex_digits[size(b >> 4)])
            sb.push_byte(hex_digits[size(b & 15)])
        }
        else { sb.push_byte(b) }
        i += 1
    }
    sb.push_byte('"')
}

fn write_number(n: f64, sb: inout strbuf) {
    if n != n || n > 1.7976931348623157e308 || n < -1.7976931348623157e308 {
        sb.push("null")
        return
    }
    if n > -9007199254740992.0 && n < 9007199254740992.0 && n == f64(int(n)) {
        sb.push(f"{int(n)}")
        return
    }
    sb.push(f"{n:.17g}")
}

// The encoder recurses once per level of nesting, through write and
// one of write_items and write_members, so everything else a level
// needs (the sorted keys, the text of a number) is kept out of those
// three frames: they are what bounds the depth a stack can encode.

fn sorted_keys(m: Map[string, Value]) -> List[string] {
    var keys = m.keys()
    keys.sort(fn(a, b) => a < b)
    return keys
}

fn write_items(items: List[Value], sb: inout strbuf) {
    sb.push("[")
    for i in 0..items.len() {
        if i > 0 { sb.push(",") }
        match items.get(i) {
            Some(x) => write(x, &sb)
            None    => { }
        }
    }
    sb.push("]")
}

fn write_members(m: Map[string, Value], sb: inout strbuf) {
    sb.push("{")
    let keys = sorted_keys(m)
    for i in 0..keys.len() {
        if i > 0 { sb.push(",") }
        let k = keys.get(i) or ""
        write_string(k, &sb)
        sb.push(":")
        match m.get(k) {
            Some(x) => write(x, &sb)
            None    => sb.push("null")
        }
    }
    sb.push("}")
}

fn write(v: Value, sb: inout strbuf) {
    match v {
        Null         => sb.push("null")
        Bool(b)      => sb.push(if b { "true" } else { "false" })
        Number(n)    => write_number(n, &sb)
        String(s)    => write_string(s, &sb)
        Array(items) => write_items(items, &sb)
        Object(m)    => write_members(m, &sb)
    }
}

/// The JSON text for v, compact, with object keys sorted. Always JSON:
/// a NaN or an infinity is written as null, and bytes of a string that
/// are not UTF-8 as U+FFFD. It recurses once per level of nesting,
/// which a Value from parse keeps within max_depth.
pub fn (v: Value) encode() -> string {
    var sb = strbuf()
    write(v, &sb)
    return sb.into_string()
}
