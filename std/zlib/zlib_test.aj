import "hex"
import "strings"

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("bad hex in a test")
}

fn noise(seed: u64, n: size) -> string {
    var state = seed
    var sb = strbuf()
    for _ in 0..n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push_byte(u8.truncate(state >> 56))
    }
    return sb.into_string()
}

fn refused(data: string) -> string {
    return match decompress(data) {
        Ok(s)  => f"accepted, {s.len()} bytes"
        Err(e) => e.message()
    }
}

@test fn known_streams() -> Result[(), Error] {
    // What zlib itself writes for "hello" at its levels 6, 1 and 9,
    // and for nothing.
    assert(decompress(unhex("789ccb48cdc9c90700062c0215"))? == "hello", "level 6")
    assert(decompress(unhex("7801cb48cdc9c90700062c0215"))? == "hello", "level 1")
    assert(decompress(unhex("78dacb48cdc9c90700062c0215"))? == "hello", "level 9")
    assert(decompress(unhex("789c030000000001"))? == "", "empty")
    // And this package writes the same bytes.
    assert(compress("hello", 6) == unhex("789ccb48cdc9c90700062c0215"), hex.encode(compress("hello", 6)))
    assert(compress("hello", 1) == unhex("7801cb48cdc9c90700062c0215"), hex.encode(compress("hello", 1)))
    assert(compress("hello", 9) == unhex("78dacb48cdc9c90700062c0215"), hex.encode(compress("hello", 9)))
    assert(compress("", 6) == unhex("789c030000000001"), hex.encode(compress("", 6)))
    assert(compress("hello", 0)[..2] == "\x78\x01" && compress("hello", 3)[..2] == "\x78\x5e", "the other header pairs")
    return Ok(())
}

@test fn round_trips() -> Result[(), Error] {
    var every = strbuf()
    for b in 0..256 { every.push_byte(u8(b)) }
    var inputs = List[string]()
    inputs.push("")
    inputs.push("x")
    inputs.push(strings.repeat("zlib ", 40000))
    inputs.push(every.into_string())
    inputs.push(noise(1, 100000))
    inputs.push(strings.repeat(noise(2, 5000), 20))
    for data in inputs {
        for level in [0, 1, 6, 9, -1] {
            assert(decompress(compress(data, level))? == data, f"{data.len()} bytes at level {level}")
        }
    }
    return Ok(())
}

@test fn refuses_damaged_streams() {
    let good = compress(strings.repeat("checked ", 2000), 6)
    let n = good.len()
    assert(refused("") == "zlib: the stream ends early" && refused("\x78") == "zlib: the stream ends early", "too short for a header")
    assert(refused("\x77\x9c" + good[2..]) == "zlib: an unknown compression method", "method 7")
    assert(refused("\x88\x1c" + good[2..]) == "zlib: a window larger than 32 KiB", "a 64 KiB window")
    assert(refused("\x78\x9d" + good[2..]) == "zlib: the header's check bits do not match", "bad check bits")
    assert(refused(unhex("78bb1a0b045dcb003101062c0215")) == "zlib: a preset dictionary is needed", "a preset dictionary")
    assert(refused(good[..n - 1] + "\0") == "zlib: the checksum does not match", "a wrong Adler-32")
    assert(refused(good + "x") == "zlib: data follows the end of the stream", "a byte too many")
    assert(strings.starts_with(refused(good[..2] + "\x07" + good[3..]), "zlib: corrupt deflate stream"), "a bad block type")
    for cut in 0..n {
        if let Ok(_) = decompress(good[..cut]) { assert(false, f"a prefix of {cut} bytes was accepted") }
    }
    var at: size = 2
    while at < n {
        var sb = strbuf()
        sb.push(good[..at])
        sb.push_byte(good[at] ^ 0x04)
        sb.push(good[at + 1..])
        if let Ok(_) = decompress(sb.into_string()) { assert(false, f"a flipped bit in byte {at} went unnoticed") }
        at += 1
    }
    match decompress_max(compress(strings.repeat("\0", 1000000), 9), 1000) {
        Err(Flate(TooLarge(limit))) => assert(limit == 1000, "the limit")
        _ => assert(false, "a megabyte passed a limit of a thousand bytes")
    }
}
