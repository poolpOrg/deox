// Runs the conformance files of the Unicode Character Database over
// the unicode package, and prints checksums of what it answers for
// every code point and for a file of random strings, which the Go test
// beside the generator compares with Python's unicodedata
// (internal/unicodegen/ucd_test.go). The files are in the directory
// the environment variable ALJUNA_UCD_DIR names; the Go test puts
// them there.
import "os"
import "strings"
import "unicode"

fn data(name: string) -> string {
    let dir = os.env("ALJUNA_UCD_DIR") or panic("ALJUNA_UCD_DIR is not set: run this through go test ./internal/unicodegen")
    return os.read_file(f"{dir}/{name}") or panic(f"cannot read {name}")
}

// The string of the code points written in hex in s.
fn text_of(s: string) -> string {
    var sb = strbuf()
    var it = strings.fields(s)
    while let Some(w) = it.next() {
        let c = strings.parse_int_base(w, 16) or panic(f"bad code point {w}")
        sb.push_rune(rune(u32(c)))
    }
    return sb.into_string()
}

fn hex_of(s: string) -> string {
    var sb = strbuf()
    var i: size = 0
    while i < s.len() {
        let (r, n) = unicode.decode_rune(s, i)
        sb.push(f"{u32(r):04X} ")
        i += n
    }
    return sb.into_string()
}

fn form_name(f: unicode.Form) -> string {
    return match f {
        Nfc  => "NFC"
        Nfd  => "NFD"
        Nfkc => "NFKC"
        Nfkd => "NFKD"
    }
}

fn form(i: size) -> unicode.Form {
    return unicode.Form.from_ordinal(i) or panic("no such form")
}

// Checks normalize, is_normalized and a Normalizer fed one byte at a
// time against the wanted form of x. Returns the number of failures.
fn expect(line: size, x: string, f: unicode.Form, want: string) -> size {
    var bad: size = 0
    let got = unicode.normalize(x, f)
    if got != want {
        print(f"line {line}: {form_name(f)}({hex_of(x)}) is {hex_of(got)}, want {hex_of(want)}")
        bad += 1
    }
    if unicode.is_normalized(x, f) != (x == want) {
        print(f"line {line}: is_normalized({hex_of(x)}, {form_name(f)}) is wrong")
        bad += 1
    }
    var z = unicode.normalizer(f)
    var sb = strbuf()
    for i in 0..x.len() { sb.push(z.write(x[i..i + 1])) }
    sb.push(z.finish())
    if sb.into_string() != want {
        print(f"line {line}: a Normalizer fed {hex_of(x)} byte by byte disagrees for {form_name(f)}")
        bad += 1
    }
    return bad
}

@test fn normalization_test() {
    let file = data("NormalizationTest.txt")
    var lines: size = 0
    var bad: size = 0
    var part1 = false
    // The code points Part 1 lists; every other one is its own normal
    // form in all four.
    var listed = Set[u32]()
    var number: size = 0
    for raw in strings.lines(file) {
        number += 1
        if strings.starts_with(raw, "@Part") {
            part1 = strings.starts_with(raw, "@Part1")
            continue
        }
        let halves = strings.split(raw, "#")
        let line = halves[0]
        if strings.trim_space(line).len() == 0 { continue }
        let cols = strings.split(line, ";")
        assert(cols.len() >= 5, f"line {number}: fewer than five columns")
        var c = List[string]()
        for k in 0..5 { c.push(text_of(cols[size(k)])) }
        if part1 {
            let (r, _) = unicode.decode_rune(c[0], 0)
            discard listed.insert(u32(r))
        }
        // NFC: c2 == toNFC(c1) == toNFC(c2) == toNFC(c3); c4 == toNFC(c4) == toNFC(c5)
        for k in 0..3 { bad += expect(number, c[size(k)], unicode.Form.Nfc, c[1]) }
        for k in 3..5 { bad += expect(number, c[size(k)], unicode.Form.Nfc, c[3]) }
        // NFD: c3 == toNFD(c1) == toNFD(c2) == toNFD(c3); c5 == toNFD(c4) == toNFD(c5)
        for k in 0..3 { bad += expect(number, c[size(k)], unicode.Form.Nfd, c[2]) }
        for k in 3..5 { bad += expect(number, c[size(k)], unicode.Form.Nfd, c[4]) }
        // NFKC: c4 == toNFKC of all five. NFKD: c5 == toNFKD of all five.
        for k in 0..5 {
            bad += expect(number, c[size(k)], unicode.Form.Nfkc, c[3])
            bad += expect(number, c[size(k)], unicode.Form.Nfkd, c[4])
        }
        lines += 1
        if bad > 20 { panic("too many failures") }
    }
    var others: size = 0
    for x in 0..0x110000 {
        let cp = u32(x)
        if cp >= 0xD800 && cp <= 0xDFFF { continue }
        if listed.contains(cp) { continue }
        var sb = strbuf()
        sb.push_rune(rune(cp))
        let s = sb.into_string()
        for k in 0..4 {
            let f = form(size(k))
            if unicode.normalize(s, f) != s || !unicode.is_normalized(s, f) {
                print(f"U+{cp:04X} is not in Part 1 and {form_name(f)} changes it")
                bad += 1
            }
        }
        others += 1
        if bad > 20 { panic("too many failures") }
    }
    print(f"normalization lines {lines} others {others} failures {bad}")
    assert(bad == 0, "NormalizationTest.txt")
}

@test fn grapheme_break_test() {
    let file = data("GraphemeBreakTest.txt")
    var lines: size = 0
    var bad: size = 0
    var number: size = 0
    for raw in strings.lines(file) {
        number += 1
        let halves = strings.split(raw, "#")
        let line = halves[0]
        if strings.trim_space(line).len() == 0 { continue }
        var sb = strbuf()
        var want = List[string]()
        var cluster = strbuf()
        var it = strings.fields(line)
        while let Some(w) = it.next() {
            if w == "÷" {
                if cluster.len() > 0 {
                    want.push(cluster.into_string())
                    cluster = strbuf()
                }
            } else if w != "×" {
                let c = strings.parse_int_base(w, 16) or panic(f"line {number}: bad code point {w}")
                sb.push_rune(rune(u32(c)))
                cluster.push_rune(rune(u32(c)))
            }
        }
        let s = sb.into_string()
        let got = unicode.graphemes(s)
        var same = got.len() == want.len() && unicode.grapheme_count(s) == want.len()
        if same {
            for k in 0..got.len() {
                if got[k] != want[k] { same = false }
            }
        }
        if !same {
            print(f"line {number}: {hex_of(s)} breaks into {got.len()} clusters, want {want.len()}")
            bad += 1
        }
        lines += 1
    }
    print(f"graphemes lines {lines} failures {bad}")
    assert(bad == 0, "GraphemeBreakTest.txt")
}

fn sum(h: u64, s: string) -> u64 {
    var x = h
    for i in 0..s.len() { x = u64.wrapping_mul(x ^ u64(s[i]), 0x100000001b3) }
    // A separator, so that "a" "bc" and "ab" "c" differ.
    return u64.wrapping_mul(x ^ 0xFF, 0x100000001b3)
}

let basis: u64 = 0xcbf29ce484222325

@test fn every_code_point() {
    var block: u32 = 0
    while block < 0x110000 {
        var sums = list_filled[u64](7, basis)
        for c in block..block + 256 {
            if c >= 0xD800 && c <= 0xDFFF { continue }
            var sb = strbuf()
            sb.push_rune(rune(c))
            let s = sb.into_string()
            for k in 0..4 { sums[size(k)] = sum(sums[size(k)], unicode.normalize(s, form(size(k)))) }
            sums[4] = sum(sums[4], unicode.fold_string(s))
            if unicode.is_assigned(rune(c)) { sums[5] = sum(sums[5], f"{unicode.rune_width(rune(c))}") }
            sums[6] = sum(sums[6], f"{unicode.category(rune(c)).name()} {unicode.script(rune(c))}")
        }
        print(f"cp {block:06x} {sums[0]:016x} {sums[1]:016x} {sums[2]:016x} {sums[3]:016x} {sums[4]:016x} {sums[5]:016x} {sums[6]:016x}")
        block += 256
    }
}

@test fn random_strings() {
    let file = data("random.txt")
    var number: size = 0
    for line in strings.lines(file) {
        if line.len() == 0 { continue }
        let s = text_of(line)
        var sums = list_filled[u64](5, basis)
        for k in 0..4 {
            let f = form(size(k))
            let n = unicode.normalize(s, f)
            assert(unicode.is_normalized(n, f), f"random line {number}: the {form_name(f)} form is not normalised")
            assert(unicode.is_normalized(s, f) == (n == s), f"random line {number}: is_normalized disagrees with normalize for {form_name(f)}")
            sums[size(k)] = sum(sums[size(k)], n)
        }
        sums[4] = sum(sums[4], unicode.fold_string(s))
        print(f"rand {number} {sums[0]:016x} {sums[1]:016x} {sums[2]:016x} {sums[3]:016x} {sums[4]:016x}")
        number += 1
    }
}
