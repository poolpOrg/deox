import "hex"
import "io"
import "strings"
import "xxhash"

// Frames made by the lz4 command (1.10.0) over the text the functions
// below generate: at level 1; at level 9 with block checksums and the
// content size; 150 KB in blocks of 64 KiB that depend on each other;
// a legacy frame (-l); an empty input; and the 256 byte values, which
// do not shrink and are stored.
let by_lz4_1: string = "04224d186440a7ff030000f116746f20696e20757365207468617420746869732077657265206973207468656e206861766520003277617912000124004061626f752f0060656e2074696d3e00f00c6520612062652061726520757020696620736f6d6520616c6c20775a0010774d00716f6e20746f2e0a110036686f775d000081000061003163616e33002562753200682e0a69662061710000a300032c00007700b26d616e7920796f75722e0a2500003d00f105746f20616e64207368652e0a6173206f7468657219004273616964e20001bd00526861642068800072617320776f72649500d27768696368206f6e206f722061170100da0012697300003600013f0000570052652e0a6279e5004266726f6d0a001161a300008300062800b32077696c6c20612e0a6f6e7e0000bf000011012074687301012a0000c90001a900527468656972370120696e5a01000701516e6420616e3b01002a01022300106f260004510102cb0001580001540000550102270001c901206561d600006f0002ec0001bc0102360101af01616f6620666f72040000250010655100018300016e00206174120113619b0103380212613f0201b800015f0002050133697468b40100aa00216174e50011795a00015100000b023068656da201012b01207570100010798e02033601226972db01306f66209602207570fb00016200005502010400456e20776580025279207761732100014a0101130001c702007e00019600008b00020b0202140101150000f10000be00212e0aa00103dc01227265c1020117015163616e2e0a4101015500004700013a0101c20000560201140300c50202580000b000037a01322069746b0100b1002362797d01028500007a00010a00005d0031642061680330616e205b0312619d00036d021362e702048e00022a001072700009b603009c0150617920646f070000690300c60240736865207302021b0100ae03000e00014b0001c100007c00022a00206974f00201db00001500116104042072659100004d0005e2021261710300e903004b0012695703702e0a6869732e0ad60001ff0101c10002440000f803027b00015800116e430100510301500122746fed0000f800206f72dc0001b503002e011272860100d10001cc00001c02057f04004c0003eb0200c600207665300001be04010500010602008e00011600012f0100ae00207570270000180001a10000ac0101150400c80100b501009700001500237570960011723e01012d0001d800013501306f6620580412669800302e0a7729031261ee02004a000060002269666a0401570401360003ae001072e70111640501010101003a0200bd022162793c00018200206f776d03028603002d0000f50300ca0101a502013f011173f604003703326d20618301003c01a0206974206f662075702000000000d888cea4"
let by_lz4_9: string = "04224d187440bda3030000f116746f20696e20757365207468617420746869732077657265206973207468656e206861766520003277617912000124005361626f7574100020696d3e00f00c6520612062652061726520757020696620736f6d6520616c6c20775a0010772b00716f6e20746f2e0a110036686f775d000461003163616e33002562753200682e0a6966206171002569732c00007700b26d616e7920796f75722e0a2500003d00f105746f20616e64207368652e0a6173206f7468657219004273616964e20003df0032642068800072617320776f72649500507768696368b000436f722061f300001601027300003600030c01726572652e0a6279e5004266726f6d0a001161a30028616e2800c52077696c6c20612e0a6f6e651700011101257468910000c90002c2004268656972050120696e5a01216966500021616e3b0103fe00206972a2000651011365cc0114657300236179270001d70043656163680d0101ec0001bc0102360101af01616f6620666f720400024000226865830022616e2102556f6e206174960001370102070001b800015f0002050133697468590001d4011174e50011795a00050b023068656da20101a50031757020210024696e3601226972db01306f66207f012075706b00016200002202010400456e20776580025279207761732100045d011279c702007e00019600008b0002fe00026000011500009300023f0201a00103dc0122726512010105005163616e2e0a4101016800266361f602136dad012469737a01006c012469737a01322069746b0101d70213797f0002060023666f0a00005d0034642061500100360112619d00036d021362e702048e00022a001d72b603216174780020646f0700222e0ac602006301236f6efd0101b800000e0024736fc100006100022a002069744e0201230001910013730a01576f75742e0ae20212617103009401004b0012695703712e0a6869732e0ae30100ff01012c002361738e01176f5800126e15021372500122746f2c00216f758000227573b503002e011272a80023646fa200001c02057f0403ab0104c6002176650c0301f70205e103016401001600016f0000f90000b500027c0102620122697315042262753d010028000371020296001172370006d702016f00206f66db00226f669800422e0a7765860300d900004a000060002369668e00016b0300360006990300c90003c4031379ff0401f200003c00018200236f772403032d000011002373684504013f01127385010159001361da04004a00906974206f66207570201ad725b000000000d888cea4"
let by_lz4_linked: string = "04224d1844405e62020000f20b686164206d616e7920796f757220616e64207768656e206172651700516173206f660f00a07468657920616e2069730b002369720900033a00846f757420696620743d00f1096f6e6520776869636820746869732077686174206861766529008077617320736169644f007066726f6d2061621700017100437468656d530091746865722069742e0a3e00517368652e0a2e0004580053656d20646f270033686f77970001660013610d0001cd0000e4004277696c6c860065696620616c6c2000004b0065627920627574f100022c0031652e0aac0001fa00727265206561636805003277657262002061741c007320696e207769741d001262fc0071686520776f72647c0007de0001f60001de00024a00236173c0000306001266d70023696675002162799401032d001579c200236265410102070021696e75003063616ec900212e0a040100780100790010615700011b001279a8000ff401fffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff250206173206f0a0100000ff401ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffe850796f757220540000000ff401ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff22507769746820000000007e67f1da"
let by_lz4_legacy: string = "02214c18ff030000f116746f20696e20757365207468617420746869732077657265206973207468656e206861766520003277617912000124004061626f752f0060656e2074696d3e00f00c6520612062652061726520757020696620736f6d6520616c6c20775a0010774d00716f6e20746f2e0a110036686f775d000081000061003163616e33002562753200682e0a69662061710000a300032c00007700b26d616e7920796f75722e0a2500003d00f105746f20616e64207368652e0a6173206f7468657219004273616964e20001bd00526861642068800072617320776f72649500d27768696368206f6e206f722061170100da0012697300003600013f0000570052652e0a6279e5004266726f6d0a001161a300008300062800b32077696c6c20612e0a6f6e7e0000bf000011012074687301012a0000c90001a900527468656972370120696e5a01000701516e6420616e3b01002a01022300106f260004510102cb0001580001540000550102270001c901206561d600006f0002ec0001bc0102360101af01616f6620666f72040000250010655100018300016e00206174120113619b0103380212613f0201b800015f0002050133697468b40100aa00216174e50011795a00015100000b023068656da201012b01207570100010798e02033601226972db01306f66209602207570fb00016200005502010400456e20776580025279207761732100014a0101130001c702007e00019600008b00020b0202140101150000f10000be00212e0aa00103dc01227265c1020117015163616e2e0a4101015500004700013a0101c20000560201140300c50202580000b000037a01322069746b0100b1002362797d01028500007a00010a00005d0031642061680330616e205b0312619d00036d021362e702048e00022a001072700009b603009c0150617920646f070000690300c60240736865207302021b0100ae03000e00014b0001c100007c00022a00206974f00201db00001500116104042072659100004d0005e2021261710300e903004b0012695703702e0a6869732e0ad60001ff0101c10002440000f803027b00015800116e430100510301500122746fed0000f800206f72dc0001b503002e011272860100d10001cc00001c02057f04004c0003eb0200c600207665300001be04010500010602008e00011600012f0100ae00207570270000180001a10000ac0101150400c80100b501009700001500237570960011723e01012d0001d800013501306f6620580412669800302e0a7729031261ee02004a000060002269666a0401570401360003ae001072e70111640501010101003a0200bd022162793c00018200206f776d03028603002d0000f50300ca0101a502013f011173f604003703326d20618301003c01a0206974206f6620757020"
let by_lz4_empty: string = "04224d186440a700000000055dcc02"
let by_lz4_stored: string = "04224d1860408200010080000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e9fa0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebfc0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedfe0e1e2e3e4e5e6e7e8e9eaebecedeeeff0f1f2f3f4f5f6f7f8f9fafbfcfdfeff00000000"

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("bad hex in a test")
}

// prose is about n bytes of words picked by a linear congruential
// generator; the fixtures hold the same text.
fn prose(seed: u64, n: size) -> string {
    let words = strings.split("the of and a to in is it that was he for on are with as his they be at one have this from or had by word but what some we can out other were all there when up use your how said an each she which do their time if will way about many then them", " ")
    mut state = seed
    mut sb = strbuf()
    while sb.len() < n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push(words[size(state >> 33) % words.len()])
        sb.push(if state >> 60 == 0 { ".\n" } else { " " })
    }
    return sb.into_string()
}

fn noise(seed: u64, n: size) -> string {
    mut state = seed
    mut sb = strbuf()
    for _ in 0..n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push_byte(u8.truncate(state >> 56))
    }
    return sb.into_string()
}

fn outcome(r: Result[string, Error]) -> string {
    return match r {
        Ok(s)  => f"accepted, {s.len()} bytes"
        Err(e) => e.message()
    }
}

fn same(got: string, want: string) {
    assert(got == want, got)
}

fn every_byte() -> string {
    mut sb = strbuf()
    for i in 0..256 { sb.push_byte(u8.truncate(i)) }
    return sb.into_string()
}

@test fn reads_frames_from_lz4() -> Result[(), Error] {
    assert(decompress(unhex(by_lz4_1))? == prose(1, 1500), "level 1")
    assert(decompress(unhex(by_lz4_9))? == prose(1, 1500), "level 9 with block checksums and a content size")
    assert(decompress(unhex(by_lz4_linked))? == strings.repeat(prose(3, 500), 300), "blocks of 64 KiB that depend on each other")
    assert(decompress(unhex(by_lz4_legacy))? == prose(1, 1500), "a legacy frame")
    assert(decompress(unhex(by_lz4_empty))? == "", "an empty frame")
    assert(decompress(unhex(by_lz4_stored))? == every_byte(), "a block stored as it is")
    let skip = "\x5a\x2a\x4d\x18\x05\x00\x00\x00hello"
    let joined = unhex(by_lz4_1) + skip + unhex(by_lz4_empty) + unhex(by_lz4_legacy) + unhex(by_lz4_stored) + skip
    assert(decompress(joined)? == prose(1, 1500) + prose(1, 1500) + every_byte(), "frames joined")
    return Ok(())
}

@test fn blocks_round_trip() -> Result[(), Error] {
    // The block of the format's own description: literals, then a
    // match that overlaps what it writes.
    assert(decompress_block("\x11a\x01\x00\x50bcdef", 100)? == "aaaaaabcdef", "a hand-made block")
    for data in inputs() {
        let packed = compress_block(data)
        assert(decompress_block(packed, data.len())? == data, f"a block of {data.len()} bytes")
    }
    assert(compress_block("") == "\x00", "an empty block is one token")
    assert(compress_block(strings.repeat("a", 1000)).len() < 20, "a run shrinks")
    same(outcome(decompress_block(compress_block(prose(1, 5000)), 4999)), "lz4: the output passes the limit of 4999 bytes")
    same(outcome(decompress_block("", 10)), "lz4: the block does not end with literals (at byte 0)")
    same(outcome(decompress_block("\x10a\x00\x00", 10)), "lz4: a match offset of zero (at byte 0)")
    same(outcome(decompress_block("\x10a\x02\x00", 10)), "lz4: a match reaches before the start of the data (at byte 0)")
    same(outcome(decompress_block("\x10a\x01", 10)), "lz4: the block ends inside a sequence (at byte 0)")
    same(outcome(decompress_block("\xf0\xff\xff", 1000)), "lz4: the block ends inside a sequence (at byte 0)")
    // A run of length bytes that claims gigabytes is stopped at the cap.
    same(outcome(decompress_block("\x1fa\x01\x00" + strings.repeat("\xff", 5000) + "\x00", 100000)), "lz4: the output passes the limit of 100000 bytes")
    return Ok(())
}

fn inputs() -> List[string] {
    mut out = List[string]()
    out.push("")
    out.push("A")
    out.push("abcdefghijkl")
    out.push("abcdefghijklm")
    out.push(prose(5, 200))
    out.push(prose(6, 70000))
    out.push(strings.repeat("a", 300000))
    out.push(strings.repeat("ab", 70000) + strings.repeat("xyz", 30000))
    out.push(strings.repeat(every_byte(), 3))
    out.push(noise(3, 150000))
    // Text with repeats nearer and farther than the 64 KiB a match
    // reaches.
    out.push(strings.repeat(prose(8, 40000) + noise(4, 3000), 5))
    out.push(prose(10, 65537)[..65537].copy())
    out.push(prose(11, 65537)[..65535].copy())
    return out
}

@test fn frames_round_trip_with_every_option() -> Result[(), Error] {
    for data in inputs() {
        for block_size in 4..8 {
            for flags in 0..8 {
                let o = Options{ block_size: block_size, independent: flags & 1 != 0, block_checksum: flags & 2 != 0, content_checksum: flags & 4 != 0 }
                // Every option on the small inputs; on the large ones
                // the smallest and the largest block.
                if data.len() > 100000 && block_size != 4 && block_size != 7 { continue }
                let packed = compress_with(data, o)
                assert(decompress(packed)? == data, f"{data.len()} bytes, blocks of size {block_size}, flags {flags}")
            }
        }
        assert(decompress(compress(data))? == data, f"{data.len()} bytes by default")
    }
    assert(compress(noise(3, 150000)).len() < 150000 + 30, "noise is stored")
    assert(compress(prose(6, 70000)).len() < 70000 * 2 / 3, "text shrinks to under two thirds")
    let odd = Options{ block_size: 99, independent: false, block_checksum: false, content_checksum: true }
    assert(compress_with("x", odd) == compress("x"), "a block size out of range is the default")
    return Ok(())
}

// Src reads a string in pieces of at most `step` bytes.
struct Src {
    data: string
    pos: size
    step: size
}

fn (s: inout Src) read(max: size) -> Result[string, io.Error] {
    mut n = s.data.len() - s.pos
    if n > max { n = max }
    if n > s.step { n = s.step }
    let out = s.data[s.pos..s.pos + n].copy()
    s.pos += n
    return Ok(out)
}

// Mem gathers what is written to it.
struct Mem {
    sb: strbuf
}

fn (m: inout Mem) write(data: string) -> Result[(), io.Error] {
    m.sb.push(data)
    return Ok(())
}

fn read_all(r: inout Reader[Src]) -> Result[string, Error] {
    mut sb = strbuf()
    loop {
        let piece = r.read_some(5000)?
        if piece.len() == 0 { break }
        sb.push(piece)
    }
    return Ok(sb.into_string())
}

@test fn a_reader_decodes_what_trickles_in() -> Result[(), Error] {
    let text = strings.repeat(prose(8, 40000) + noise(4, 3000), 5)
    mut small = options()
    small.block_size = 4
    let packed = compress_with(text, small) + unhex(by_lz4_linked) + compress("")
    for step in [1, 13, 4096, 1 << 30] {
        mut r = reader(Src{ data: packed.copy(), pos: 0, step: size(step) })
        assert(read_all(&r)? == text + strings.repeat(prose(3, 500), 300), f"in steps of {step}")
        assert(r.read_some(10)? == "", "the end stays the end")
    }
    mut r = reader(Src{ data: unhex(by_lz4_1), pos: 0, step: 3 })
    assert(io.read_all(&r)? == prose(1, 1500), "through io.read_all")
    assert(r.read_some(0)? == "", "a read of nothing")
    // A frame cut after its first block still gives that block.
    let first = compress_with(text, small)
    mut cut = reader(Src{ data: first[..first.len() * 2 / 3].copy(), pos: 0, step: 1 << 30 })
    mut got: size = 0
    mut failed = false
    loop {
        match cut.read_some(1 << 20) {
            Ok(piece) => {
                if piece.len() == 0 { break }
                got += piece.len()
            }
            Err(_)    => {
                failed = true
                break
            }
        }
    }
    assert(got >= 65536 && failed, f"{got} bytes before the cut was noticed")
    return Ok(())
}

@test fn a_writer_makes_one_frame() -> Result[(), Error] {
    let text = prose(13, 3000000)
    mut o = options()
    o.block_size = 5
    mut w = writer_with(Mem{ sb: strbuf() }, o)
    mut at: size = 0
    mut step: size = 1
    while at < text.len() {
        let end = if at + step < text.len() { at + step } else { text.len() }
        w.write(text[at..end])?
        at = end
        step = step * 3 + 1
        if step > 700000 { step = 1 }
    }
    w.flush()?
    w.close()?
    w.write("ignored")?
    let packed = w.sink().sb.copy().into_string()
    assert(decompress(packed)? == text, "what a Writer wrote")
    assert(packed.len() < text.len() * 2 / 3, "and it shrank")
    mut f = writer(Mem{ sb: strbuf() })
    f.write("first")?
    f.flush()?
    mut r = reader(Src{ data: f.sink().sb.copy().into_string(), pos: 0, step: 1 << 30 })
    assert(r.read_some(100)? == "first", "after a flush")
    mut e = writer(Mem{ sb: strbuf() })
    e.close()?
    assert(decompress(e.sink().sb.copy().into_string())? == "", "nothing written")
    return Ok(())
}

// patched is data with the byte at `at` changed.
fn patched(data: string, at: size, flip: u8) -> string {
    mut sb = strbuf()
    sb.push(data[..at])
    sb.push_byte(data[at] ^ flip)
    sb.push(data[at + 1..])
    return sb.into_string()
}

@test fn bad_frames_are_errors() -> Result[(), Error] {
    let good = unhex(by_lz4_9)
    same(outcome(decompress("")), "lz4: the data ends early, at byte 0, inside frame 1")
    same(outcome(decompress("this is not a frame")), "lz4: not an lz4 frame (at byte 0)")
    same(outcome(decompress(good[..good.len() - 1])), f"lz4: the data ends early, at byte {good.len() - 1}, inside frame 1")
    same(outcome(decompress(good[..200])), "lz4: the data ends early, at byte 200, inside frame 1")
    same(outcome(decompress(good + good[..200])), f"lz4: the data ends early, at byte {good.len() + 200}, inside frame 2")
    for cut in [size(1), 3, 5, 9, 40, 199] {
        match decompress(good[..cut]) {
            Err(Truncated(at, frame)) => assert(at == cut && frame == 1, f"cut at {cut}: byte {at} of frame {frame}")
            _                         => assert(false, f"a prefix of {cut} bytes is not cut short")
        }
    }
    same(outcome(decompress(good + "trailing garbage")), f"lz4: not an lz4 frame (at byte {good.len()})")
    same(outcome(decompress(patched(good, good.len() - 1, 1))), "lz4: the checksum of the content does not match")
    same(outcome(decompress(patched(good, 100, 1))), "lz4: the checksum of the block does not match")
    same(outcome(decompress(patched(good, 5, 0x10))), "lz4: the checksum of the header does not match")
    same(outcome(decompress(patched(good, 4, 0x80))), "lz4: an unknown version of the frame format (at byte 4)")
    // The size the header announces is checked.
    let sized = compress("hello")
    let wrong = sized[..6] + "\x06" + sized[7..14]
    mut fixed = strbuf()
    fixed.push(wrong)
    fixed.push_byte(u8.truncate(xxhash.sum32(wrong[4..], 0) >> 8))
    fixed.push(sized[15..])
    same(outcome(decompress(fixed.into_string())), "lz4: the frame holds 5 bytes and announces 6 (at byte 24)")
    same(outcome(decompress_max(good, 1499)), "lz4: the output passes the limit of 1499 bytes")
    mut bad = reader(Src{ data: patched(good, good.len() - 1, 1), pos: 0, step: 1 << 30 })
    assert(match io.read_all(&bad) {
        Err(Data(why)) => why == "lz4: the checksum of the content does not match"
        _              => false
    }, "a bad checksum through io.Reader")
    same(bad.failure(), "lz4: the checksum of the content does not match")
    return Ok(())
}

// survive decodes a possibly broken frame; it only has to return.
fn survive(data: string) -> bool {
    return match decompress_max(data, 1 << 20) {
        Ok(_)  => true
        Err(_) => false
    }
}

fn fuzz_inputs() -> List[string] {
    mut out = List[string]()
    out.push(unhex(by_lz4_1))
    out.push(unhex(by_lz4_9))
    out.push(unhex(by_lz4_linked))
    out.push(unhex(by_lz4_legacy))
    out.push(unhex(by_lz4_stored))
    mut o = options()
    o.block_size = 4
    o.block_checksum = true
    out.push(compress_with(prose(20, 1500) + strings.repeat("z", 300) + noise(5, 100), o))
    return out
}

@test fn every_smashed_byte_and_every_truncation_is_survived() {
    mut runs: size = 0
    for good in fuzz_inputs() {
        assert(survive(good), "the input itself decodes")
        for i in 0..good.len() {
            for flip in [0xFF, 0x80, 0x01, 0x10] {
                discard survive(patched(good, i, u8(flip)))
                // The same change inside a bare block, where no
                // checksum stops it early.
                if i < 300 { discard decompress_block(patched(good, i, u8(flip))[11..], 1 << 16) }
                runs += 1
            }
        }
        for cut in 0..good.len() {
            discard survive(good[..cut])
            runs += 1
        }
    }
    assert(runs > 15000, f"{runs} runs")
}

struct Rng {
    state: u64
}

fn (g: inout Rng) next(n: size) -> size {
    g.state = u64.wrapping_add(u64.wrapping_mul(g.state, 6364136223846793005), 1442695040888963407)
    return size(g.state >> 33) % n
}

// mutate changes a few bytes of good, or cuts or repeats a piece.
fn mutate(g: inout Rng, good: string) -> string {
    let n = good.len()
    mut sb = strbuf()
    match g.next(8) {
        0 => {
            let a = g.next(n)
            let b = a + g.next(n - a)
            sb.push(good[..a])
            sb.push(good[b..])
        }
        1 => {
            let a = g.next(n)
            let b = a + g.next(if n - a < 200 { n - a } else { 200 })
            sb.push(good[..b])
            sb.push(good[a..])
        }
        _ => {
            mut bytes = List[u8]()
            for i in 0..n { bytes.push(good[i]) }
            for _ in 0..1 + g.next(4) {
                mut at = g.next(n)
                if g.next(2) == 0 { at = g.next(if n < 30 { n } else { 30 }) }
                bytes[at] = match g.next(4) {
                    0 => u8.truncate(g.next(256))
                    1 => 0xFF
                    2 => 0
                    _ => bytes[at] ^ u8(1 << g.next(8))
                }
            }
            for i in 0..n { sb.push_byte(bytes[i]) }
        }
    }
    return sb.into_string()
}

@test fn random_mutations_are_survived() {
    mut g = Rng{ state: 2026 }
    let inputs = fuzz_inputs()
    // Bare blocks have no checksum in front of the decoder: most of
    // the mutants go there.
    let block = compress_block(prose(22, 2000) + strings.repeat("ab", 200))
    for _ in 0..4000 {
        discard survive(mutate(&g, inputs[g.next(inputs.len())]))
        discard decompress_block(mutate(&g, block), 1 << 16)
    }
}

@bench fn decompress_text_1m(n: int) {
    let packed = compress(prose(30, 1 << 20))
    for _ in 0..n { discard decompress(packed) }
}

@bench fn compress_text_1m(n: int) {
    let text = prose(30, 1 << 20)
    for _ in 0..n { discard compress(text) }
}
