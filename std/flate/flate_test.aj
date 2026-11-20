import "hex"
import "strings"

// The streams below were assembled bit by bit and checked against
// zlib, which inflates the good ones to the same bytes and refuses
// the bad ones.

fn good(name: string, stream: string, want: string) {
    let data = hex.decode(stream) or panic(name)
    let expect = hex.decode(want) or panic(name)
    match inflate(data) {
        Ok(got) => assert(got == expect, f"{name}: wrong output")
        Err(e)  => assert(false, f"{name}: {e.message()}")
    }
    // The same through an Inflater fed a byte at a time, with room
    // for three bytes of output at each call.
    match in_pieces(data, 1, 3) {
        Ok(got) => assert(got == expect, f"{name}, in pieces: wrong output")
        Err(e)  => assert(false, f"{name}, in pieces: {e.message()}")
    }
}

fn bad(name: string, stream: string) {
    let data = hex.decode(stream) or panic(name)
    if let Ok(got) = inflate(data) { assert(false, f"{name}: accepted, {got.len()} bytes") }
}

// in_pieces inflates data fed `step` bytes at a time, taking the
// output about `room` bytes at a time. Data after the stream is an
// error here as it is for inflate.
fn in_pieces(data: string, step: size, room: size) -> Result[string, Error] {
    var z = inflater()
    var out = strbuf()
    var at: size = 0
    loop {
        match z.run(&out, out.len() + room)? {
            Done      => break
            Full      => { }
            NeedInput => {
                if at >= data.len() {
                    z.end_input()
                    continue
                }
                let end = if at + step > data.len() { data.len() } else { at + step }
                z.feed(data[at..end])
                at = end
            }
        }
    }
    if z.consumed() != data.len() { return Err(Error.Corrupt(why: "data follows the end of the stream")) }
    return Ok(out.into_string())
}

@test fn known_streams() {
    good("a stored block", "010500faff68656c6c6f", "68656c6c6f")
    good("an empty stored block", "010000ffff", "")
    good("an empty fixed block", "0300", "")
    good("zlib's fixed block for hello", "cb48cdc9c90700", "68656c6c6f")
    good("a fixed block with a run of 258 at distance 1", "4b1c0500", "61616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161616161")
    good("a match that reaches into the block before", "000300fcff616263032200", "616263616263")
    good("a dynamic block with one distance code", "0de00104000000c3200000000000000000000000006800000000000000000000000000000000000000e04f37", "6162626262")
    good("a dynamic block with no distance code", "05e00104000000802000000000000000000000000068000000000000000000000000000000000000003065", "61626261")
    good("a dynamic block whose lengths use every repeat code", "edfdb74103300c0000bc92d07befbdf7de7befbdf7de7befbdf7de7befbdf7de7befbdf7deeba0e6de7ba19206129ec011", "4869213f4869213f")
    good("zlib's dynamic block for a sentence", "75cdc10980301044d1bb556c0162155e049b883a318b312bd99560f79293087a7e7f98c1a838250ba0096a249e8c77684bfc4891fc476e4585c2bac8fe255e24b286047d0f71c81c6a302132fcb7719a339633b25daf40e154522d465e83fd58eff2567fbbe606", "497420776173207468652062657374206f662074696d65732c206974207761732074686520776f727374206f662074696d65732c206974207761732074686520616765206f6620776973646f6d2c206974207761732074686520616765206f6620666f6f6c6973686e6573732c20697420776173207468652065706f6368206f662062656c6965662c20697420776173207468652065706f6368206f6620696e63726564756c6974792c206974207761732074686520736561736f6e206f66204c696768742c206974207761732074686520736561736f6e206f66204461726b6e6573732e0a")
}

@test fn malformed_streams() {
    bad("nothing at all", "")
    bad("a block of the reserved type", "07")
    bad("a stored length that is not its complement", "010500000068656c6c6f")
    bad("a stored block cut short", "010500faff6865")
    bad("a stored header cut short", "010500")
    bad("a fixed block cut short", "cb48cd")
    bad("no final block", "000000ffff")
    bad("bytes after the end", "030000")
    bad("a match before any data", "030200")
    bad("a match one byte too far back", "4b044200")
    bad("length code 286", "1b0300")
    bad("distance code 30", "4b043e00")
    bad("287 literal and length codes", "f500000000000000000000")
    bad("an over-subscribed code length code", "05e093244992244992000000000000000000")
    bad("an incomplete code length code", "05e001040000000000000000000000000000")
    bad("a repeat with nothing to repeat", "05e003040000000000040000000000000000")
    bad("a repeat past the last length", "05e081000000000010fcff030000000000000000")
    bad("no end-of-block code", "05e0010400000080200000000000000000000000002800000000000000000000000000000000000000000000000000000000")
    bad("an over-subscribed literal code", "05e0010400000080200000000000000000000000002800000000000000000000000000000000000000100000000000000000")
    bad("an incomplete literal code", "05e0010400000080200000000000000000000000001800000000000000000000000000000000000000180000000000000000")
    bad("a match in a block with no distance code", "0de001040000008020000000000000000000000000080000000000000000000000000000000000000078060000000000000000")
}

// noise is n bytes from a linear congruential generator.
fn noise(seed: u64, n: size) -> string {
    var state = seed
    var sb = strbuf()
    for _ in 0..n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push_byte(u8.truncate(state >> 56))
    }
    return sb.into_string()
}

// prose is about n bytes of words drawn from a small vocabulary by
// the same generator: text as a compressor sees it.
fn prose(seed: u64, n: size) -> string {
    let words = strings.split("the of and a to in is it that was he for on are with as his they be at one have this from or had by word but what some we can out other were all there when up use your how said an each she which do their time if will way about many then them write would like so these her long make thing see him two has look more day could go come did number sound no most people my over know water than call first who may down side been now find", " ")
    var state = seed
    var sb = strbuf()
    while sb.len() < n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        let pick = size(state >> 33) % (words.len() + 8)
        if pick >= words.len() {
            sb.push(if pick % 2 == 0 { ".\n" } else { ", " })
        } else {
            sb.push(words[pick])
            sb.push(" ")
        }
    }
    return sb.into_string()
}

fn every_byte() -> string {
    var sb = strbuf()
    for b in 0..256 { sb.push_byte(u8(b)) }
    return sb.into_string()
}

// round_trip compresses data at every level and expects it back, from
// inflate and from an Inflater fed in pieces. It returns the size at
// level 6.
fn round_trip(name: string, data: string) -> size {
    var at_six: size = 0
    for level in 0..10 {
        let packed = deflate(data, level)
        if level == 6 { at_six = packed.len() }
        match inflate(packed) {
            Ok(back) => assert(back == data, f"{name}, level {level}: {data.len()} bytes came back as {back.len()} others")
            Err(e)   => assert(false, f"{name}, level {level}: {e.message()}")
        }
        if level % 3 == 0 {
            match in_pieces(packed, 1000, 4096) {
                Ok(back) => assert(back == data, f"{name}, level {level}, in pieces: wrong output")
                Err(e)   => assert(false, f"{name}, level {level}, in pieces: {e.message()}")
            }
        }
    }
    return at_six
}

@test fn round_trips_of_small_inputs() {
    discard round_trip("empty", "")
    discard round_trip("one byte", "A")
    discard round_trip("two bytes", "AB")
    discard round_trip("three of a kind", "aaa")
    discard round_trip("a short sentence", "hello, hello, hello")
    discard round_trip("every byte value", every_byte())
    discard round_trip("every byte value, twice", every_byte() + every_byte())
}

@test fn round_trips_of_long_runs() {
    assert(round_trip("a hundred thousand a's", strings.repeat("a", 100000)) < 200, "a run compresses to almost nothing")
    assert(round_trip("a megabyte of zeros", strings.repeat("\0", 1048576)) < 1200, "zeros compress a thousandfold")
    discard round_trip("a pair, repeated", strings.repeat("ab", 70000))
    discard round_trip("a run of 258 and one more", strings.repeat("x", 259))
    discard round_trip("runs with breaks", strings.repeat(strings.repeat("z", 300) + "y", 400))
}

@test fn round_trips_of_text() {
    let text = prose(1, 300000)
    let packed = round_trip("text", text)
    assert(packed * 100 < text.len() * 45, f"text of {text.len()} bytes only came down to {packed}")
    assert(deflate(text, 9).len() <= deflate(text, 1).len(), "level 9 is no larger than level 1")
    assert(deflate(text, 1).len() < deflate(text, 0).len(), "level 1 is smaller than stored")
}

@test fn round_trips_of_noise() {
    let data = noise(2026, 200000)
    let packed = round_trip("noise", data)
    // What cannot be compressed is stored, at five bytes a block.
    assert(packed <= data.len() + data.len() / 1000, f"noise of {data.len()} bytes grew to {packed}")
    discard round_trip("a little noise", noise(7, 50))
    discard round_trip("text and noise", prose(3, 5000) + noise(4, 3000) + prose(3, 5000))
}

@test fn round_trips_beyond_the_window() {
    // The second copy is 20000 bytes back, inside the window.
    let near = noise(11, 20000)
    let packed = round_trip("noise repeated in reach", near + near)
    assert(packed < 21000, f"a repeat inside the window was not found: {packed}")
    // And 40000 bytes back, outside it: nothing can be found.
    let far = noise(12, 40000)
    let stored = round_trip("noise repeated out of reach", far + far)
    assert(stored > 79000, f"a repeat outside the window cannot be used: {stored}")
    // Matches at the largest distance there is.
    let edge = noise(13, 32768)
    assert(round_trip("noise repeated at the window's edge", edge + edge) < 34000, "a repeat exactly a window back")
    discard round_trip("text longer than the window", prose(5, 150000) + prose(5, 150000))
}

@test fn level_0_stores() {
    assert(deflate("hello", 0) == "\x01\x05\x00\xfa\xffhello", "one stored block")
    assert(deflate("", 0) == "\x01\x00\x00\xff\xff", "an empty stored block")
    // More than one block's worth.
    let data = noise(5, 150000)
    let packed = deflate(data, 0)
    assert(packed.len() == data.len() + 15, f"three stored blocks, not {packed.len() - data.len()} bytes more")
    assert((inflate(packed) or "") == data, "stored blocks come back")
}

@test fn levels_out_of_range_are_the_default() {
    let text = prose(9, 20000)
    assert(deflate(text, -1) == deflate(text, default_level), "level -1")
    assert(deflate(text, 10) == deflate(text, default_level), "level 10")
}

@test fn the_output_limit_stops_a_bomb() {
    let bomb = deflate(strings.repeat("\0", 10485760), 9)
    assert(bomb.len() < 11000, f"ten megabytes of zeros in {bomb.len()} bytes")
    match inflate_max(bomb, 1048576) {
        Ok(_)                => assert(false, "a limit of 1 MiB let 10 MiB through")
        Err(TooLarge(limit)) => assert(limit == 1048576, "the limit is reported")
        Err(e)               => assert(false, e.message())
    }
    // A limit is not off by one: the exact size passes, one less does not.
    let packed = deflate("0123456789", 6)
    assert((inflate_max(packed, 10) or "") == "0123456789", "a limit equal to the size")
    match inflate_max(packed, 9) {
        Err(TooLarge(_)) => { }
        _                => assert(false, "a limit one below the size")
    }
    match inflate_max(deflate("", 6), 0) {
        Ok(s)  => assert(s == "", "nothing fits in a limit of nothing")
        Err(e) => assert(false, e.message())
    }
}

@test fn inflate_into_finds_the_end() -> Result[(), Error] {
    let packed = deflate("the stream", 6)
    var out = strbuf()
    out.push("before: ")
    let used = inflate_into(&out, packed + "trailer", 100)?
    assert(used == packed.len(), f"the stream is {packed.len()} bytes, not {used}")
    assert(out.into_string() == "before: the stream", "the output is appended")
    // Two streams in one buffer do not share a window: the second
    // cannot reach into the first one's output.
    var both = strbuf()
    discard inflate_into(&both, hex.decode("4b040000") or "", 100)?
    match inflate_into(&both, hex.decode("030200") or "", 100) {
        Err(Corrupt(_)) => { }
        _               => assert(false, "a match reached into another stream's output")
    }
    return Ok(())
}

@test fn an_inflater_takes_any_pieces() {
    let text = prose(21, 120000)
    let packed = deflate(text, 6)
    var step: size = 1
    while step < 5000 {
        match in_pieces(packed, step, step * 7 % 1000 + 1) {
            Ok(back) => assert(back == text, f"pieces of {step}: wrong output")
            Err(e)   => assert(false, f"pieces of {step}: {e.message()}")
        }
        step = step * 3 + 1
    }
    // What is fed past the end is given back.
    var z = inflater()
    z.feed(packed + "next")
    var out = strbuf()
    match z.run(&out, 1000000) {
        Ok(Done) => assert(z.done() && z.unread() == "next" && z.consumed() == packed.len(), "the rest is unread")
        _        => assert(false, "the stream did not end")
    }
}

@test fn a_deflater_takes_any_pieces() -> Result[(), Error] {
    let text = prose(22, 200000)
    for level in [0, 1, 6] {
        var d = deflater(level)
        var out = strbuf()
        var at: size = 0
        var step: size = 1
        while at < text.len() {
            let end = if at + step > text.len() { text.len() } else { at + step }
            d.add(&out, text[at..end], false)
            at = end
            step = step * 2 + 1
        }
        // After a sync everything added so far can be decoded.
        d.sync(&out)
        var z = inflater()
        var seen = strbuf()
        let so_far = out.into_string()
        z.feed(so_far)
        match z.run(&seen, 10000000)? {
            NeedInput => assert(seen.into_string() == text, f"level {level}: a sync shows everything")
            _         => assert(false, f"level {level}: the stream ended at a sync")
        }
        var rest = strbuf()
        d.add(&rest, "", true)
        d.add(&rest, "ignored", true)
        let whole = so_far + rest.into_string()
        assert(inflate(whole)? == text, f"level {level}: pieces come back whole")
        // Pieces cost block boundaries, not the window: the result
        // is close to the one-shot size.
        if level == 6 { assert(whole.len() < deflate(text, 6).len() * 21 / 20, "pieces compress nearly as well") }
    }
    return Ok(())
}

@test fn damaged_streams_never_panic() {
    // Every outcome is fine but a panic, which would end this test's
    // process: flip, drop and add bytes all over valid streams.
    var state: u64 = 99
    var refused: size = 0
    var streams = List[string]()
    streams.push(deflate(prose(31, 3000), 6))
    streams.push(deflate(prose(32, 3000), 1))
    streams.push(deflate(noise(33, 600) + strings.repeat("ab", 400), 9))
    streams.push(deflate(every_byte(), 6))
    streams.push(deflate("hello, hello, hello", 6))
    for stream in streams {
        for _ in 0..600 {
            state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
            let at = size(state >> 33) % stream.len()
            let byte = u8.truncate(state >> 24)
            var sb = strbuf()
            sb.push(stream[..at])
            match (state >> 20) % 3 {
                0 => {
                    sb.push_byte(stream[at] ^ (byte | 1))
                    sb.push(stream[at + 1..])
                }
                1 => sb.push(stream[at + 1..])
                _ => {
                    sb.push_byte(byte)
                    sb.push(stream[at..])
                }
            }
            let damaged = sb.into_string()
            if let Err(_) = inflate_max(damaged, 100000) { refused += 1 }
            if let Err(_) = in_pieces(damaged, 7, 50) { refused += 0 }
        }
        // Every prefix is cut short.
        for cut in 0..stream.len() {
            match inflate(stream[..cut]) {
                Err(Truncated(at)) => assert(at == cut, f"a prefix of {cut} bytes ends at byte {at}")
                Err(e)             => assert(false, f"a prefix of {cut} bytes: {e.message()}")
                Ok(_)              => assert(false, f"a prefix of {cut} bytes was accepted")
            }
        }
    }
    // Raw DEFLATE has no checksum, so some damage decodes to other
    // data; most does not.
    assert(refused > 1500, f"only {refused} of 3000 damaged streams were refused")
}

@bench fn deflate_text_64k(n: int) {
    let text = prose(1, 65536)
    for _ in 0..n { discard deflate(text, 6) }
}

@bench fn inflate_text_64k(n: int) {
    let packed = deflate(prose(1, 65536), 6)
    for _ in 0..n { discard inflate(packed) }
}

fn mixed(seed: u64, len: size) -> string {
    var sb = strbuf()
    var x = seed
    while sb.len() < len {
        x = x ^ (x << 13)
        x = x ^ (x >> 7)
        x = x ^ (x << 17)
        if x % 3 == 0 || sb.len() < 8 {
            sb.push_byte(u8.truncate(x >> 24))
        } else {
            sb.copy_within(size((x >> 16) % u64(sb.len())), 3 + size((x >> 40) % 60))
        }
    }
    sb.truncate(len)
    return sb.into_string()
}

@test fn a_deflater_is_reset_between_streams() {
    // One Deflater, reset, gives for each input the bytes a new one
    // gives: nothing of an earlier stream is matched against, though
    // the tables that held it were never cleared.
    for level in [1, 4, 6, 9] {
        var d = deflater(level)
        assert(d.level() == level, "the level it was made at")
        for round in 0..size(12) {
            let data = mixed(u64(round) * 31 + u64(level), (round * 7919) % 70000)
            d.reset()
            var out = strbuf()
            d.add(&out, data, true)
            let packed = out.into_string()
            assert(packed == deflate(data, level), f"level {level}, round {round}: a reset Deflater writes other bytes than a new one")
            assert((inflate(packed) or "") == data, f"level {level}, round {round}: round trip")
        }
        // Reset in the middle of a stream: what was added is forgotten.
        d.reset()
        var junk = strbuf()
        d.add(&junk, mixed(5, 40000), false)
        d.reset()
        var out = strbuf()
        d.add(&out, "after a reset", true)
        assert(out.into_string() == deflate("after a reset", level), "a reset in the middle of a stream")
    }
    assert(deflater(77).level() == default_level && deflater(0).level() == 0, "levels outside 0..9 are the default")
    // In pieces, across the history a piece leaves: the same as before
    // the tables stopped being cleared, which the round trip shows.
    var d = deflater(6)
    for round in 0..size(3) {
        let data = mixed(u64(round) + 400, 150000)
        d.reset()
        var out = strbuf()
        var at: size = 0
        while at < data.len() {
            let n = if data.len() - at > 9973 { 9973 } else { data.len() - at }
            d.add(&out, data[at..at + n], at + n == data.len())
            at += n
        }
        assert((inflate(out.into_string()) or "") == data, f"round {round}: pieces through a reset Deflater")
    }
}

@test fn matches_at_every_distance_and_length_inflate() {
    // What inflate does with a match is a copy within its output: one
    // that overlaps what it writes repeats it. Inputs made of such
    // copies, at distances from one up and lengths to the longest,
    // come back as they were, in one call and in pieces.
    for dist in [1, 2, 3, 7, 8, 9, 15, 16, 17, 31, 32, 33, 255, 258, 259, 1000, 32768] {
        var sb = strbuf()
        for i in 0..size(dist) { sb.push_byte(u8.truncate(i * 131 + size(dist))) }
        for len in [3, 4, 8, 15, 16, 17, 32, 33, 100, 257, 258, 259, 1000] {
            sb.copy_within(sb.len() - size(dist), size(len))
            sb.push_byte(u8.truncate(len))
        }
        let data = sb.into_string()
        for level in [1, 6] {
            let packed = deflate(data, level)
            assert((inflate(packed) or "") == data, f"distance {dist}, level {level}")
            assert((in_pieces(packed, 7, 300) or "") == data, f"distance {dist}, level {level}, in pieces")
        }
    }
}
