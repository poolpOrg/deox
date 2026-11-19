import "binary"
import "bytes"
import "os"
import "slices"
import "strings"

// The byte primitives under both backends. With an argument, one call
// that must panic: its number says which.

fn model(seed: string, from: size, n: size) -> string {
    var sb = strbuf()
    sb.push(seed)
    var at = from
    for _ in 0..n {
        sb.push_byte(sb.get(at) or 0)
        at += 1
    }
    return sb.into_string()
}

fn copies() -> size {
    var bad: size = 0
    var x: u64 = 2463534242
    for len in 1..size(36) {
        var seed = strbuf()
        for _ in 0..len {
            x = x ^ (x << 13)
            x = x ^ (x >> 7)
            x = x ^ (x << 17)
            seed.push_byte(u8.truncate(x))
        }
        let s = seed.into_string()
        for from in 0..len {
            for n in 0..size(68) {
                var sb = strbuf()
                sb.push(s)
                sb.copy_within(from, n)
                if sb.into_string() != model(s, from, n) { bad += 1 }
            }
        }
    }
    for round in 0..size(200) {
        x = x ^ (x << 13)
        x = x ^ (x >> 7)
        x = x ^ (x << 17)
        let len = 1 + size(x % 3000)
        let from = size((x >> 20) % u64(len))
        let n = size((x >> 40) % 50000)
        var seed = strbuf()
        for i in 0..len { seed.push_byte(u8.truncate(u64(i) * 131 + x)) }
        let s = seed.into_string()
        var sb = strbuf()
        sb.push(s)
        sb.copy_within(from, n)
        if sb.into_string() != model(s, from, n) { bad += 1 }
        if round == 0 && bad > 0 { return bad }
    }
    return bad
}

fn must_panic(which: string) {
    var sb = strbuf()
    sb.push("abcdefgh")
    var block: [8]u8 = [8]u8{}
    let s = "abcdefgh"
    match which {
        "1"  => sb.copy_within(8, 1)
        "2"  => sb.copy_within(9, 0)
        "3"  => sb.remove_front(9)
        "4"  => { discard sb.substring(4, 9) }
        "5"  => { discard binary.u32_le(s, 5) }
        "6"  => { discard binary.u64_be(s, 1) }
        "7"  => { discard binary.get_u16_le(block, 7) }
        "8"  => binary.put_u32_le(&block[..], 5, 1)
        "9"  => bytes.from_string(&block[1..], s)
        "10" => slices.copy(&block[0..3], block2())
        "11" => { discard binary.u16_le(s, 0xFFFF_FFFF_FFFF_FFFF) }
        _    => { }
    }
    print("no panic")
}

fn block2() -> [4]u8 {
    return [1, 2, 3, 4]
}

fn main() {
    let args = os.args()
    if args.len() > 1 {
        must_panic(args[1])
        return
    }
    var sb = strbuf()
    sb.push("abcdefgh")
    sb.copy_within(5, 9)
    sb.copy_within(0, 3)
    sb.push_repeat('.', 2)
    let quad: [4]u8 = [119, 120, 121, 122]
    sb.push_bytes(quad[1..])
    binary.push_u16_be(&sb, 0x4142)
    binary.push_u32_le(&sb, 0x44434241)
    binary.push_u64_be(&sb, 0x3031323334353637)
    sb.remove_front(1)
    sb.truncate(sb.len() - 1)
    let mid = sb.substring(2, 6)
    let s = sb.into_string()
    var block: [16]u8 = [16]u8{}
    bytes.from_string(&block[4..], "hello")
    binary.put_u32_be(&block[..], 0, 0x61626364)
    binary.put_u16_le(&block[9..], 0, 0x2121)
    var words: [4]u16 = [4]u16{}
    slices.fill(&words[1..], 513)
    let two: [2]u16 = [7, 8]
    slices.copy(&words[..], two)
    print(f"{s} {mid} {s.len()}")
    print(f"{bytes.to_string(block[0..11])} {binary.get_u64_le(block, 3)} {binary.u16_be(s, 3)} {binary.u64_le(s, 8)}")
    print(f"{words[0]} {words[1]} {words[2]} {words[3]} {bytes.equal(block[4..9], block[4..9])} {bytes.index_of(block, block[6..8]) or 99} {bytes.common_prefix(block[6..7], block[7..8])} {strings.common_prefix(s, s[0..7])}")
    print(f"{copies()}")
}
