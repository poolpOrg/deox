// Slugs: text made safe for a URL path.
//
//   slug.make("Hello, World!")   // "hello-world"

/// The longest slug make returns, in bytes.
pub let max_len: size = 64

/// A lower-case slug of s: runs of anything but ASCII letters and digits
/// become one hyphen, and none is left at either end.
pub fn make(s: string) -> string {
    mut out = strbuf()
    mut gap = false
    for i in 0..s.len() {
        if out.len() >= max_len { break }
        let c = lower(s[i])
        if is_word(c) {
            if gap && out.len() > 0 { out.push_byte('-') }
            out.push_byte(c)
            gap = false
        } else {
            gap = true
        }
    }
    return out.into_string()
}

fn lower(c: u8) -> u8 {
    if c >= 'A' && c <= 'Z' { return c + 32 }
    return c
}

fn is_word(c: u8) -> bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }
