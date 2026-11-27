// Hexadecimal text for bytes.
//
//   hex.encode("hi")       // "6869"
//   hex.decode("6869")     // Some("hi")

let digits = "0123456789abcdef"

/// Two lowercase hex digits per byte.
pub fn encode(s: string) -> string {
    mut sb = strbuf()
    for i in 0..s.len() {
        let b = s[i]
        sb.push_byte(digits[size(b >> 4)])
        sb.push_byte(digits[size(b & 15)])
    }
    return sb.into_string()
}

/// The value of a hex digit in either case, or -1.
pub fn digit(b: u8) -> int {
    if b >= 48 && b <= 57 { return int(b) - 48 }
    if b >= 97 && b <= 102 { return int(b) - 87 }
    if b >= 65 && b <= 70 { return int(b) - 55 }
    return -1
}

/// The bytes of a hex string; None on an odd length or a bad digit.
pub fn decode(s: string) -> Option[string] {
    if s.len() % 2 != 0 { return None }
    mut sb = strbuf()
    mut i: size = 0
    while i < s.len() {
        let hi = digit(s[i])
        let lo = digit(s[i + 1])
        if hi < 0 || lo < 0 { return None }
        sb.push_byte(u8(hi * 16 + lo))
        i += 2
    }
    return Some(sb.into_string())
}
