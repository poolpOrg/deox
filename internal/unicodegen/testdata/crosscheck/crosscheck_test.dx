// Prints, for every block of 256 code points, a checksum of what the
// unicode package answers for each of them. The Go test beside the
// generator computes the same sums from Go's unicode package and
// compares (internal/unicodegen/main_test.go).
import "unicode"

fn mix(h: u64, v: u32) -> u64 {
    return u64.wrapping_mul(h ^ u64(v), 0x100000001b3)
}

fn bit(b: bool, n: u32) -> u32 {
    if b { return 1 << n }
    return 0
}

fn classes(r: rune) -> u32 {
    return bit(unicode.is_letter(r), 0) | bit(unicode.is_upper(r), 1) | bit(unicode.is_lower(r), 2) | bit(unicode.is_digit(r), 3) | bit(unicode.is_number(r), 4) | bit(unicode.is_space(r), 5) | bit(unicode.is_punct(r), 6) | bit(unicode.is_symbol(r), 7) | bit(unicode.is_control(r), 8)
}

@test fn sums() {
    print(f"version {unicode.version}")
    mut block: u32 = 0
    while block < 0x110000 {
        mut up: u64 = 0xcbf29ce484222325
        mut lo = up
        mut ti = up
        mut fo = up
        mut cl = up
        for c in block..block + 256 {
            // The surrogates are not runes.
            if c >= 0xD800 && c <= 0xDFFF { continue }
            let r = rune(c)
            up = mix(up, u32(unicode.upper(r)))
            lo = mix(lo, u32(unicode.lower(r)))
            ti = mix(ti, u32(unicode.title(r)))
            fo = mix(fo, u32(unicode.simple_fold(r)))
            cl = mix(cl, classes(r))
        }
        print(f"sum {block:06x} {up:016x} {lo:016x} {ti:016x} {fo:016x} {cl:016x}")
        block += 256
    }
}
