// A rune literal of one byte is a u8 where one is wanted, so text can
// be scanned by byte without writing character codes.
fn count(s: string, c: u8) -> size {
    var n: size = 0
    for i in 0..s.len() {
        if s[i] == c { n += 1 }
    }
    return n
}

fn kind(c: u8) -> string {
    return match c {
        'a'..='z'  => "lower"
        '0'        => "zero"
        ' ' | '\t' => "space"
        '\\'       => "backslash"
        _          => "other"
    }
}

fn is_vowel(r: rune) -> bool {
    return r == 'a' || r == 'e' || r == 'i' || r == 'o' || r == 'u'
}

fn main() {
    let s = "a b\t0Z\\"
    var out = strbuf()
    for i in 0..s.len() {
        out.push(kind(s[i]))
        out.push(" ")
    }
    print(out.into_string())
    let b: u8 = 'x'
    let r = 'x'  // a rune when nothing asks for a byte
    var bs = List[u8]()
    bs.push('!')
    print(f"{count("a*b*c", '*')} {b} {int(r)} {'a' < 'b'} {s[0] == 'a'} {'a' != s[2]} {u8('A') + 1} {bs.len()}")
    print(f"{is_vowel('e')} {is_vowel('é')} {int('\u{e9}')} {u32('a')} {i64('z')}")
}
