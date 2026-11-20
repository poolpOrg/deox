import "hex"
import "io"
import "strings"

// Files made by bzip2 1.0.8 over what the functions below generate:
// text at levels 9 and 1, an empty input, runs of every short length
// and two long ones, noise, and 250 KB of repeated text in blocks of
// 100 KB.
let by_bzip2_9: string = "425a6839314159265359488575dd0002a8d180001040013f67dfa04002c14e6474a0354fd09e822287a80353c991423400094f4a286134c02085149a232653d4f5030e80aaf7eb1bbe7ab6cf1f328fa59cc6305eebf86f10833f78f0ecc38629bb0af5cc0665b4147f4b60266dacedef4c15f6fc3e79435805bb79747c5e3974fdb2541e4ef5da83c51107842230eafc2a7842adb076bba091b3136ed294f4a2f399594c308c2a1cddd64a8f23d70e50dad5098e417958d83d1224f6cd4eeb1095971070349d736846d9a4a21e59d5ba62dd73935a1ab8c98c8f1db09195144522ae2319f0407e9f4faa3bcd765ae7dafb93ba7543b86a7c49a248a5fc65f7d6cc8395a2228754c7c0ca71039fca2a2beef31b954b44a282a08b19b0e058dd7c34f5fb808607ab22e366132ca30dd1044a0ca113c7510964866944e91612d93150e951115407d1e9aae17c4521faf25253ba0751e1ac36729fa830ca311e262985648d6a38c4ec9e4375e8f45c4f4372c4d0417ae40cf00473f822228887babc045516f790db275a1dc76db4c722b3768db65867b07ec8e53f14f0b82789f8d1524f80c1f837c69bd27faab4fd091d5454641b4142c966d181035a546624fb53a3a9312c5d4391652d9a8a36b32c93089b30cc7510e464ef050ae0c2df51455105c8c9aaf10154a534ba711da9f9a5aed1b9b703ff177245385090488575dd"
let by_bzip2_1: string = "425a6831314159265359488575dd0002a8d180001040013f67dfa04002c14e6474a0354fd09e822287a80353c991423400094f4a286134c02085149a232653d4f5030e80aaf7eb1bbe7ab6cf1f328fa59cc6305eebf86f10833f78f0ecc38629bb0af5cc0665b4147f4b60266dacedef4c15f6fc3e79435805bb79747c5e3974fdb2541e4ef5da83c51107842230eafc2a7842adb076bba091b3136ed294f4a2f399594c308c2a1cddd64a8f23d70e50dad5098e417958d83d1224f6cd4eeb1095971070349d736846d9a4a21e59d5ba62dd73935a1ab8c98c8f1db09195144522ae2319f0407e9f4faa3bcd765ae7dafb93ba7543b86a7c49a248a5fc65f7d6cc8395a2228754c7c0ca71039fca2a2beef31b954b44a282a08b19b0e058dd7c34f5fb808607ab22e366132ca30dd1044a0ca113c7510964866944e91612d93150e951115407d1e9aae17c4521faf25253ba0751e1ac36729fa830ca311e262985648d6a38c4ec9e4375e8f45c4f4372c4d0417ae40cf00473f822228887babc045516f790db275a1dc76db4c722b3768db65867b07ec8e53f14f0b82789f8d1524f80c1f837c69bd27faab4fd091d5454641b4142c966d181035a546624fb53a3a9312c5d4391652d9a8a36b32c93089b30cc7510e464ef050ae0c2df51455105c8c9aaf10154a534ba711da9f9a5aed1b9b703ff177245385090488575dd"
let by_bzip2_empty: string = "425a683917724538509000000000"
let by_bzip2_runs: string = "425a6839314159265359fce5b560000008d4a0ff8000201ffc001000800008200040daa4007a9b41a214006234d34699ce829c9e95b5e31cdaf0b098931c30ff1499572d42f522012c64403c812fc5dc914e14243f396d5800"
let by_bzip2_noise: string = "425a6839314159265359b176ce84000097fffffeffb51fbcaffbffefff5f6b3ff75f6feefbd7ffd376efe7bfff9fbf7dd0ffdd30013b368c800000d000000f500f48000681a68320d0d0680001a0000680001a06434d0320d3d21a641b51a7a69944000d000d0068680068d034000f50000007a08068c8da20c81a0d0d00d00f51a00f50f5001a03234c218720320188d1b519068000c41a646868d03d4d0064d0d01a034346868069a068c80680d0001a1a00d1a001934618f128bfc435c0c2809f802475b7f65dd283fe84a7dab7d40f2a643167359a08a007e5dc94f58df2bdad883c1315634d3a50c983e97c908b5628687554a14a0b6f48401950278b4327a8f049dc553d656d173f92927b614d8fd59e3c10b6e2868b5c5e31ecf6821dcf461aa46004a34eb2c399291dfcdd201a5048080177714f05ba7a68cc46e3c46a2984ce06aa7b44ee2b37f7a80671708a1d20d2767c7d23a5de520022e1e54ca88919548bb437cd1a640a41f7b7367ebf1aed6817bf4e2eb6f3b9411984896064f10271438468193040eb949c6a9029d3fa03730fbffdda01faaee58444522ed8d1a24b20203bd10a6cd35cf3cb8b98cc5d441443ee7f85dc6addd7721a5487f07d2c52f2041b7cfc8df8ca0140155b6194659191e109290ae010ac0a90617f6b46c0277019029929f4e8bab556e38411fd475cd2bd687773070c9e0cac4af849ef5a900249a158e33c0e29515584605b48f2cc507495fcc6f824dc06367062239a23d24c70168bb9229c284858bb674200"
let by_bzip2_blocks: string = "425a6831314159265359ef104f7c0064c1d180001040013f679fa05005fe000000000000a34640d1a646851a32068d323428d190346991a1468c81a34c8d0294884d4342609a045f550bc08bb08b045ee22f5116845fc117d08bfc117022d845f022d08b422d88bc08b8116aa16845c542f022e045b117422f022d88ba116845aa85a116c45d88b908b422d0a47422e845c08b91172116845c8a47022fb117bd42e445d08ba08bec45b08b908b045b08b422e445ec22ec45a11608bf845c08b622fc1179117b88bc08b022ec22e845c045d88b045822e845a116c45a117422f222f508bdc45d88ba117022f7117550b811608b622e445a116c45e822c11608bfd5491a12abd4523b045b117dd50b0117812ab0117c045822e408b422d045f01162952608bf045822c08b0523045822c1179117b88b422d88b622c116845c08b8117f08b045c88b045822d08bc08b622fd11608b622d08bb116c45c88b908b622e84aad05526845808bc08bec45822caa16045c08bf445e422f911608b2a160955baa17f608bb045c08b422e445822d08b045f222d0aa4e045822c11601160a46c45a11608bd0523e011681170116045fe045c08b411608b045baa17e0a47222f608bc88bc045822c11742556045c5491822c1170116045c0a460955f822e6a48f908b0523b1164117e022caa17d045822f81179117c845ec22f222c116045a11608b045a08bc88b6291e4523f422c08b811608b0523045d8955d542d0a46022c08b052375246c2557408b04aac0a47a08b011608b9148d08b620af411655155d88b9117d845822c08ba116aa16845b117008bfe6282b24ca6b3bdcf5854014361a300002080027ecf3f40a00bbc0000000000028d190346991a1468c81a34c8d0a34640d1a646851a32068d32340a522114f4c9335326aaa17d88bb08bb845822f422f022d08bf422fb117d045c08b6117c88b422d08b750bb08b8116845aa85c08b3b08b8116845d08bb08b622e845a116845a116c45dc45cd50b422d0a47422e845c08b91172116845c8a47022f622f422e445d08ba08bd88b61173542c116c22d08b9117c08bb88b422c117e88b8116c45fe1179117a1176116045dc22e845c045dc45822c117422d08b622d08ba1179117808bd08bb88ba117022f422e845c08b045b117222d08b622fe542c11608be8291a12abc0a477045b117baa16022ec2556022f908b045cd550b422d045f21162952608bfc22c1160458291ad08b422c1179117a116845b116c45822d08b8117022fd11608b911608b045aa85d845b117e08b045b116845dc45b117222e422d88ba12ab41549a116022ec22f622c1160458117022fc117908bfa22c11608b04aad8a476045b116845c542c116845822f911685527022c11608b008b0523750b422c1177148f408b408b808b022fe822e2a16822c11608b6117b148e445e022f8117608b045822e84aac08b8a923045822e022c08b8148c12abd88b9148f908b0523b88b0117b0459542fa08b045f222f222fd08be045e445822c08b422c11608b41179116c523c8a47e0458117150b0458291822ee2557df6a85b148c04581165491c0a47012abb022c12ab2a923c08b0116542e6a48d08b620af022c0955fc117222f611608b022e845a116845b117008bfe6282b24ca6b3ab2605640035f4a300002080027ecf3f40a00a7c000000000051a32068d323428d190346991a1468c81a34c8d0a34640d1a646814a4426a99921ea64d422fec8bc117622c22f445f045f3b22fc117f48bf822e48b622e48b445a22dc8bc117045a91688b8917822e08b645d117822d917445a22d11688b645d917311688b4523a22e88b822e48b911688b9291c117b22f522e48ba22e845ec8b622e622c22d88b445c917c917645a22c22fc22e08b645fe22f245e88bc11608bb117445c08bb22c22c22e88b445b22d117445e48be045e88bb22e88b822e7d116117045845b22e48b445b22fd48b08b08bf9148d12abe0a476116c8bd916648b022f04aac08be845845cc11688b422fa11655526117f88b08b045852308b08b08bc917a22d116c8b645845a22e08b822fc22c22e48b08b08b522f045b22fb22c22d91688bb22d917245c88b645d12ab42a934458117822f645845911608b822fb22fdfa11611611611612ab6523c045b22d117122c22d116117d1168aa4e08b08b08b0116148dc8b445845d948f4116822e045822fd845c48b422c22c22dc45eca47245f022f922f022c22c22e8955822e152308b08b811608b829184aaf645cca47d08b0a476458117b08b222fe08b08be88bc917e08be48bc91611608b445845845a117922d948f2523ec45822e245845852308bb2557522d148c08b0459291b948d8955d04584aac8a47e88b022c9173291a22d9057e88b22557645c917b11611608ba22d48b445b22e022ff8bb9229c28486a0eb38a0"

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("bad hex in a test")
}

// prose is about n bytes of words picked by a linear congruential
// generator; the fixtures hold the same text.
fn prose(seed: u64, n: size) -> string {
    let words = strings.split("the of and a to in is it that was he for on are with as his they be at one have this from or had by word but what some we can out other were all there when up use your how said an each she which do their time if will way about many then them", " ")
    var state = seed
    var sb = strbuf()
    while sb.len() < n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push(words[size(state >> 33) % words.len()])
        sb.push(if state >> 60 == 0 { ".\n" } else { " " })
    }
    return sb.into_string()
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

// runs is what by_bzip2_runs holds: runs of one to eleven letters,
// five thousand of one byte, three hundred of zero.
fn runs() -> string {
    var sb = strbuf()
    for i in 1..12 {
        for _ in 0..i { sb.push_byte(u8(65 + i % 26)) }
    }
    sb.push(strings.repeat("z", 5000))
    sb.push(strings.repeat("\0", 300))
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

@test fn reads_files_from_bzip2() -> Result[(), Error] {
    let text = prose(1, 1500)
    assert(decompress(unhex(by_bzip2_9))? == text, "level 9")
    assert(decompress(unhex(by_bzip2_1))? == text, "level 1")
    assert(decompress(unhex(by_bzip2_empty))? == "", "an empty file")
    assert(decompress(unhex(by_bzip2_runs))? == runs(), "runs of every length")
    assert(decompress(unhex(by_bzip2_noise))? == noise(2, 400), "noise")
    assert(decompress(unhex(by_bzip2_blocks))? == strings.repeat(prose(3, 500), 500), "three blocks")
    // Streams one after another.
    let joined = unhex(by_bzip2_9) + unhex(by_bzip2_empty) + unhex(by_bzip2_runs) + unhex(by_bzip2_1)
    assert(decompress(joined)? == text + runs() + text, "streams joined")
    return Ok(())
}

// Src reads a string in pieces of at most `step` bytes.
struct Src {
    data: string
    pos: size
    step: size
}

fn (s: inout Src) read(max: size) -> Result[string, io.Error] {
    var n = s.data.len() - s.pos
    if n > max { n = max }
    if n > s.step { n = s.step }
    let out = s.data[s.pos..s.pos + n].copy()
    s.pos += n
    return Ok(out)
}

fn read_all(r: inout Reader[Src], piece: size) -> Result[string, Error] {
    var sb = strbuf()
    loop {
        let got = r.read_some(piece)?
        if got.len() == 0 { break }
        assert(got.len() <= piece, f"a read of {piece} bytes gave {got.len()}")
        sb.push(got)
    }
    return Ok(sb.into_string())
}

@test fn a_reader_decodes_what_trickles_in() -> Result[(), Error] {
    let text = prose(1, 1500)
    let packed = unhex(by_bzip2_blocks) + unhex(by_bzip2_runs) + unhex(by_bzip2_9)
    let want = strings.repeat(prose(3, 500), 500) + runs() + text
    for step in [1, 7, 4096, 1 << 30] {
        var r = reader(Src{ data: packed.copy(), pos: 0, step: size(step) })
        assert(read_all(&r, 3000)? == want, f"in steps of {step}")
        assert(r.read_some(10)? == "", "the end stays the end")
    }
    // Reads of a few bytes, which the runs do not overrun.
    var small = reader(Src{ data: unhex(by_bzip2_runs), pos: 0, step: 1 << 30 })
    assert(read_all(&small, 3)? == runs(), "three bytes at a time")
    var r = reader(Src{ data: unhex(by_bzip2_9), pos: 0, step: 3 })
    assert(io.read_all(&r)? == text, "through io.read_all")
    assert(r.read_some(0)? == "", "a read of nothing")
    return Ok(())
}

// patched is data with the byte at `at` changed.
fn patched(data: string, at: size, flip: u8) -> string {
    var sb = strbuf()
    sb.push(data[..at])
    sb.push_byte(data[at] ^ flip)
    sb.push(data[at + 1..])
    return sb.into_string()
}

@test fn bad_files_are_errors() -> Result[(), Error] {
    let good = unhex(by_bzip2_9)
    let n = good.len()
    same(outcome(decompress("")), "bzip2: the file ends early, at byte 0, in stream 1 after 0 whole block(s)")
    same(outcome(decompress("this is not a bzip2 file")), "bzip2: not a bzip2 file (at byte 0)")
    same(outcome(decompress("BZh0")), "bzip2: not a bzip2 file (at byte 0)")
    same(outcome(decompress(good[..n - 1])), f"bzip2: the file ends early, at byte {n - 1}, in stream 1 after 1 whole block(s)")
    same(outcome(decompress(good[..200])), "bzip2: the file ends early, at byte 200, in stream 1 after 0 whole block(s)")
    same(outcome(decompress(good[..3])), "bzip2: the file ends early, at byte 3, in stream 1 after 0 whole block(s)")
    match decompress(good + good[..200]) {
        Err(Truncated(at, stream, blocks)) => assert(at == n + 200 && stream == 2 && blocks == 0, f"a second stream cut short: byte {at}, stream {stream}, {blocks} blocks")
        _                                  => assert(false, "a second stream cut short")
    }
    same(outcome(decompress(patched(good, 5, 1))), "bzip2: neither a block nor the end of the stream (at byte 4)")
    // The block's CRC, then the stream's.
    same(outcome(decompress(patched(good, 10, 1))), "bzip2: the CRC of the block does not match")
    same(outcome(decompress(patched(good, n - 1, 0x10))), "bzip2: the CRC of the stream does not match")
    // The bit that says the block is randomised.
    same(outcome(decompress(patched(good, 14, 0x80))), "bzip2: a randomised block, which bzip2 has not written since 0.9.5")
    // A start pointer past the block.
    same(outcome(decompress(patched(good, 15, 0x40))), "bzip2: a block whose start pointer lies outside it (at byte 4)")
    // What follows a stream must be a stream, unless the caller says
    // otherwise.
    same(outcome(decompress(good + "trailing garbage")), f"bzip2: not a bzip2 file (at byte {n})")
    same(outcome(decompress(good + "BZ")), f"bzip2: the file ends early, at byte {n + 2}, in stream 2 after 0 whole block(s)")
    var lenient = reader(Src{ data: good + "trailing garbage", pos: 0, step: 1 << 30 })
    lenient.ignore_trailing()
    assert(read_all(&lenient, 1 << 20)? == prose(1, 1500), "trailing bytes ignored on request")
    var nothing = reader(Src{ data: "trailing garbage", pos: 0, step: 1 << 30 })
    nothing.ignore_trailing()
    same(outcome(read_all(&nothing, 1 << 20)), "bzip2: not a bzip2 file (at byte 0)")
    // The cap: five thousand of one byte from a handful.
    same(outcome(decompress_max(unhex(by_bzip2_runs), 5000)), "bzip2: the output passes the limit of 5000 bytes")
    let text = prose(1, 1500)
    assert(decompress_max(good, text.len())? == text, "exactly the limit")
    same(outcome(decompress_max(good, text.len() - 1)), f"bzip2: the output passes the limit of {text.len() - 1} bytes")
    var bad = reader(Src{ data: patched(good, 10, 1), pos: 0, step: 1 << 30 })
    assert(match io.read_all(&bad) {
        Err(Data(why)) => why == "bzip2: the CRC of the block does not match"
        _              => false
    }, "a bad CRC through io.Reader")
    same(bad.failure(), "bzip2: the CRC of the block does not match")
    return Ok(())
}

// survive decodes a possibly broken file; it only has to return.
fn survive(data: string) -> bool {
    return match decompress_max(data, 1 << 20) {
        Ok(_)  => true
        Err(_) => false
    }
}

fn fuzz_inputs() -> List[string] {
    var out = List[string]()
    out.push(unhex(by_bzip2_9))
    out.push(unhex(by_bzip2_1))
    out.push(unhex(by_bzip2_runs))
    out.push(unhex(by_bzip2_noise))
    out.push(unhex(by_bzip2_empty))
    return out
}

@test fn every_smashed_byte_and_every_truncation_is_survived() {
    var runs: size = 0
    var accepted: size = 0
    for good in fuzz_inputs() {
        assert(survive(good), "the input itself decodes")
        for i in 0..good.len() {
            for flip in [0xFF, 0x80, 0x01, 0x10] {
                if survive(patched(good, i, u8(flip))) { accepted += 1 }
                runs += 1
            }
        }
        for cut in 0..good.len() {
            assert(!survive(good[..cut]), f"a file cut at byte {cut} is not accepted")
            runs += 1
        }
    }
    assert(runs > 8000, f"{runs} runs")
    // The last bits of a file pad it to a whole byte: nothing else
    // can change unseen.
    assert(accepted < 40, f"{accepted} damaged files were accepted")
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
    var sb = strbuf()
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
            var bytes = List[u8]()
            for i in 0..n { bytes.push(good[i]) }
            for _ in 0..1 + g.next(4) {
                // The tables are at the front: aim there more.
                var at = g.next(n)
                if g.next(2) == 0 { at = g.next(if n < 80 { n } else { 80 }) }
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
    var g = Rng{ state: 2026 }
    let inputs = fuzz_inputs()
    for _ in 0..5000 {
        discard survive(mutate(&g, inputs[g.next(inputs.len())]))
    }
}

@bench fn decompress_text_250k(n: int) {
    let packed = unhex(by_bzip2_blocks)
    for _ in 0..n { discard decompress(packed) }
}
