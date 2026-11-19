// JSON: a Value tree, a parser that accepts exactly RFC 8259, and an
// encoder that writes object keys in sorted order so output is stable.
//
//   let v = json.parse(text)?
//   if let Some(name) = v.get("name") { print(name.as_string() or "") }
//   let out = v.encode()
import "strings"

/// One JSON value. Build one from its variants; read one by matching,
/// or with get, at and the as_ methods.
pub enum Value {
    /// `null`.
    Null
    /// `true` or `false`.
    Bool(bool)
    /// Every number is an f64, so an integer beyond 2^53 loses its low
    /// digits.
    Number(f64)
    /// A string, unescaped: the text itself, not its JSON spelling.
    String(string)
    /// The elements in order.
    Array(List[Value])
    /// The members by key. Of a key that the text repeats, the last value
    /// stands.
    Object(Map[string, Value])
}

/// Why a text is not JSON.
pub enum Error {
    /// What was wrong and the byte offset in the text where it was noticed.
    Syntax(at: size, msg: string)
}

/// The error as one line: "json: MSG at byte AT".
pub fn (e: Error) message() -> string {
    return match e {
        Syntax(at, msg) => f"json: {msg} at byte {at}"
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
        Array(xs)  => xs.len()
        Object(m)  => m.len()
        _          => 0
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
    return Ok(Value.Number(n))
}

fn parse_array(s: string, pos: inout size) -> Result[Value, Error] {
    pos += 1
    var items = List[Value]()
    skip_space(s, &pos)
    if pos < s.len() && s[pos] == ']' {
        pos += 1
        return Ok(Value.Array(items))
    }
    loop {
        let v = parse_value(s, &pos)?
        items.push(v)
        skip_space(s, &pos)
        if pos >= s.len() { return fail(pos, "unterminated array") }
        let c = s[pos]
        pos += 1
        if c == ']' { return Ok(Value.Array(items)) }
        if c != ',' { return fail(pos - 1, "expected , or ] in array") }
    }
}

fn parse_object(s: string, pos: inout size) -> Result[Value, Error] {
    pos += 1
    var members = Map[string, Value]()
    skip_space(s, &pos)
    if pos < s.len() && s[pos] == '}' {
        pos += 1
        return Ok(Value.Object(members))
    }
    loop {
        skip_space(s, &pos)
        if pos >= s.len() || s[pos] != '"' { return fail(pos, "expected a string key") }
        let key = parse_string(s, &pos)?
        skip_space(s, &pos)
        expect(s, &pos, ":")?
        let v = parse_value(s, &pos)?
        members.insert(key, v)
        skip_space(s, &pos)
        if pos >= s.len() { return fail(pos, "unterminated object") }
        let c = s[pos]
        pos += 1
        if c == '}' { return Ok(Value.Object(members)) }
        if c != ',' { return fail(pos - 1, "expected , or } in object") }
    }
}

fn parse_value(s: string, pos: inout size) -> Result[Value, Error] {
    skip_space(s, &pos)
    if pos >= s.len() { return fail(pos, "unexpected end") }
    let c = s[pos]
    if c == '{' { return parse_object(s, &pos) }
    if c == '[' { return parse_array(s, &pos) }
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

/// Parses a whole JSON text.
pub fn parse(s: string) -> Result[Value, Error] {
    var pos: size = 0
    let v = parse_value(s, &pos)?
    skip_space(s, &pos)
    if pos != s.len() { return fail(pos, "trailing characters") }
    return Ok(v)
}

// ---------------------------------------------------------------------
// Encoding

let hex_digits = "0123456789abcdef"

fn write_string(s: string, sb: inout strbuf) {
    sb.push_byte('"')
    for i in 0..s.len() {
        let b = s[i]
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
    }
    sb.push_byte('"')
}

fn write_number(n: f64, sb: inout strbuf) {
    if n != n || n > 1.0e308 || n < -1.0e308 {
        sb.push("null")
        return
    }
    if n > -9007199254740992.0 && n < 9007199254740992.0 && n == f64(int(n)) {
        sb.push(f"{int(n)}")
        return
    }
    sb.push(f"{n:.17g}")
}

fn write(v: Value, sb: inout strbuf) {
    match v {
        Null      => sb.push("null")
        Bool(b)   => sb.push(if b { "true" } else { "false" })
        Number(n) => write_number(n, &sb)
        String(s) => write_string(s, &sb)
        Array(items) => {
            sb.push("[")
            var first = true
            for x in items {
                if !first { sb.push(",") }
                first = false
                write(x, &sb)
            }
            sb.push("]")
        }
        Object(m) => {
            sb.push("{")
            var keys = m.keys()
            keys.sort(fn(a, b) => a < b)
            var first = true
            for k in keys {
                if !first { sb.push(",") }
                first = false
                write_string(k, &sb)
                sb.push(":")
                match m.get(k) {
                    Some(x) => write(x, &sb)
                    None    => sb.push("null")
                }
            }
            sb.push("}")
        }
    }
}

/// The JSON text for v, compact, with object keys sorted.
pub fn (v: Value) encode() -> string {
    var sb = strbuf()
    write(v, &sb)
    return sb.into_string()
}
