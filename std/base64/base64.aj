// Base64 text for bytes, the standard alphabet with padding (RFC 4648).
//
//   base64.encode("hi")        // "aGk="
//   base64.decode("aGk=")      // Some("hi")

let alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

/// The base64 text of the bytes of s, padded with `=` to a multiple of
/// four characters, without line breaks. An empty s gives "".
pub fn encode(s: string) -> string {
    mut sb = strbuf()
    mut i: size = 0
    while i + 3 <= s.len() {
        let n = (u32(s[i]) << 16) | (u32(s[i + 1]) << 8) | u32(s[i + 2])
        sb.push_byte(alphabet[size((n >> 18) & 63)])
        sb.push_byte(alphabet[size((n >> 12) & 63)])
        sb.push_byte(alphabet[size((n >> 6) & 63)])
        sb.push_byte(alphabet[size(n & 63)])
        i += 3
    }
    let rest = s.len() - i
    if rest == 1 {
        let n = u32(s[i]) << 16
        sb.push_byte(alphabet[size((n >> 18) & 63)])
        sb.push_byte(alphabet[size((n >> 12) & 63)])
        sb.push("==")
    } else if rest == 2 {
        let n = (u32(s[i]) << 16) | (u32(s[i + 1]) << 8)
        sb.push_byte(alphabet[size((n >> 18) & 63)])
        sb.push_byte(alphabet[size((n >> 12) & 63)])
        sb.push_byte(alphabet[size((n >> 6) & 63)])
        sb.push("=")
    }
    return sb.into_string()
}

fn value(b: u8) -> int {
    if b >= 65 && b <= 90 { return int(b) - 65 }
    if b >= 97 && b <= 122 { return int(b) - 71 }
    if b >= 48 && b <= 57 { return int(b) + 4 }
    if b == 43 { return 62 }
    if b == 47 { return 63 }
    return -1
}

/// The bytes of a base64 string; None when the text is not valid,
/// including a length that is not a multiple of four.
pub fn decode(s: string) -> Option[string] {
    if s.len() % 4 != 0 { return None }
    mut sb = strbuf()
    mut i: size = 0
    while i < s.len() {
        mut n: u32 = 0
        mut pad = 0
        for k in 0..size(4) {
            let b = s[i + k]
            if b == 61 {
                pad += 1
                n = n << 6
            } else {
                if pad > 0 { return None }
                let v = value(b)
                if v < 0 { return None }
                n = (n << 6) | u32(v)
            }
        }
        if pad > 2 || (pad > 0 && i + 4 < s.len()) { return None }
        sb.push_byte(u8.truncate(n >> 16))
        if pad < 2 { sb.push_byte(u8.truncate(n >> 8)) }
        if pad < 1 { sb.push_byte(u8.truncate(n)) }
        i += 4
    }
    return Some(sb.into_string())
}
