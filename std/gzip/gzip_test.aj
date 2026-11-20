import "hex"
import "io"
import "os"
import "strings"

// Files made by other tools: Python's gzip module, and a header with
// every optional field assembled by hand and accepted by gzip(1).
let by_python: string = "1f8b08000000000002ffcb48cdc9c9070086a6103605000000"
let by_python_empty: string = "1f8b08000000000002ff03000000000000000000"
let every_field: string = "1f8b081e00f1536502030600414a0200787968656c6c6f2e747874006120636f6d6d656e7400a069cb48cdc9c9d75128cf2fca49e10200537424f40d000000"

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("bad hex in a test")
}

// prose is about n bytes of words picked by a linear congruential
// generator.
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

fn refused(data: string) -> string {
    return match decompress(data) {
        Ok(s)  => f"accepted, {s.len()} bytes"
        Err(e) => e.message()
    }
}

@test fn reads_files_from_other_tools() -> Result[(), Error] {
    assert(decompress(unhex(by_python))? == "hello", "Python's hello")
    assert(decompress(unhex(by_python_empty))? == "", "Python's empty file")
    let file = unhex(every_field)
    assert(decompress(file)? == "hello, world\n", "a header with every field")
    let h = read_header(file)?
    assert(h.name == "hello.txt" && h.comment == "a comment", f"name {h.name}, comment {h.comment}")
    assert(h.extra == "AJ\x02\x00xy" && h.mtime == 1700000000 && h.os == 3, "extra field, time and system")
    let plain = read_header(unhex(by_python))?
    assert(plain.name == "" && plain.comment == "" && plain.extra == "" && plain.mtime == 0 && plain.os == 255, "an empty header")
    return Ok(())
}

@test fn writes_the_format() -> Result[(), Error] {
    // Byte for byte what Python writes for the same input and level.
    assert(compress("hello", 9) == unhex(by_python), hex.encode(compress("hello", 9)))
    assert(compress("", 9) == unhex(by_python_empty), hex.encode(compress("", 9)))
    let packed = compress("hello", 6)
    assert(packed[..10] == "\x1f\x8b\x08\0\0\0\0\0\0\xff", "the header: no flags, no time, level 6, unknown system")
    assert(packed[packed.len() - 8..] == "\x86\xa6\x10\x36\x05\0\0\0", "the trailer: CRC-32 and length, little-endian")
    assert(compress("hello", 1)[8] == 4 && compress("hello", 9)[8] == 2, "the level hint")
    return Ok(())
}

@test fn round_trips() -> Result[(), Error] {
    var every = strbuf()
    for b in 0..256 { every.push_byte(u8(b)) }
    var inputs = List[string]()
    inputs.push("")
    inputs.push("x")
    inputs.push(strings.repeat("run ", 50000))
    inputs.push(prose(1, 200000))
    inputs.push(every.into_string())
    inputs.push(noise(2, 100000))
    for data in inputs {
        for level in [0, 1, 6, 9] {
            let packed = compress(data, level)
            assert(decompress(packed)? == data, f"{data.len()} bytes at level {level}")
        }
    }
    return Ok(())
}

@test fn headers_round_trip() -> Result[(), Error] {
    var h = header()
    h.name = "notes.txt"
    h.comment = "written by a test"
    h.extra = "\x01\x02\x03"
    h.mtime = 1234567890
    h.os = 3
    let packed = compress_with("the body", 6, h)?
    let back = read_header(packed)?
    assert(back.name == "notes.txt" && back.comment == "written by a test" && back.extra == "\x01\x02\x03", "the text fields")
    assert(back.mtime == 1234567890 && back.os == 3, "the time and the system")
    assert(decompress(packed)? == "the body", "the body behind the fields")
    h.name = "bad\0name"
    match compress_with("x", 6, h) {
        Err(Header(_)) => { }
        _              => assert(false, "a name with a NUL was written")
    }
    h.name = ""
    h.extra = strings.repeat("e", 65536)
    match compress_with("x", 6, h) {
        Err(Header(_)) => { }
        _              => assert(false, "an extra field of 65536 bytes was written")
    }
    return Ok(())
}

@test fn several_members_read_as_one() -> Result[(), Error] {
    let a = prose(3, 50000)
    let b = prose(4, 70000)
    let file = compress(a, 6) + compress("", 9) + compress(b, 1) + unhex(every_field)
    assert(decompress(file)? == a + b + "hello, world\n", "four members, one of them empty")
    match decompress(file, a.len() + 100) {
        Err(Flate(TooLarge(_))) => { }
        _                       => assert(false, "the limit counts every member")
    }
    return Ok(())
}

@test fn refuses_damaged_files() {
    let text = prose(5, 20000)
    let good = compress(text, 6)
    let n = good.len()
    assert(refused("") == "gzip: the file ends early, at byte 0, inside member 1", refused(""))
    assert(refused("PK" + good[2..]) == "gzip: not a gzip file", "wrong magic")
    assert(refused("\x1f" + "\x8c" + good[2..]) == "gzip: not a gzip file", "wrong second byte")
    assert(refused(good[..2] + "\x07" + good[3..]) == "gzip: an unknown compression method", "method 7")
    assert(refused(good[..3] + "\x80" + good[4..]) == "gzip: reserved flags are set", "a reserved flag")
    assert(refused(good[..n - 8] + "\0\0\0\0" + good[n - 4..]) == "gzip: the checksum does not match", "a wrong CRC")
    assert(refused(good[..n - 4] + "\x21" + good[n - 3..]) == "gzip: the length does not match", "a wrong length")
    assert(refused(good + "junk") == "gzip: not a gzip file", "junk after the file")
    assert(refused(good + "\0") != "accepted", "a zero byte after the file")
    assert(strings.starts_with(refused(good[..10] + "\x07" + good[11..]), "gzip: corrupt deflate stream"), refused(good[..10] + "\x07" + good[11..]))
    // A flipped bit anywhere in the body is caught, by the decoder or
    // by the checksum.
    var at: size = 10
    while at < n {
        var sb = strbuf()
        sb.push(good[..at])
        sb.push_byte(good[at] ^ 0x10)
        sb.push(good[at + 1..])
        let damaged = sb.into_string()
        if let Ok(_) = decompress(damaged) { assert(false, f"a flipped bit in byte {at} went unnoticed") }
        at += 37
    }
    // Every prefix is cut short.
    for cut in 0..n {
        match decompress(good[..cut]) {
            Err(Truncated(at, member)) => assert(at == cut && member == 1, f"a prefix of {cut} bytes ends at byte {at} of member {member}")
            Err(e)                     => assert(false, f"a prefix of {cut} bytes: {e.message()}")
            Ok(_)                      => assert(false, f"a prefix of {cut} bytes was accepted")
        }
    }
    // The second member cut short says so, with the byte of the whole file.
    let two = good + good
    for cut in [n + 1, n + 12, 2 * n - 1] {
        match decompress(two[..cut]) {
            Err(Truncated(at, member)) => assert(at == cut && member == 2, f"two members cut at {cut}: byte {at} of member {member}")
            _                          => assert(false, f"two members cut at {cut}")
        }
    }
    // The header's own checksum, and a header cut inside each field.
    let fields = unhex(every_field)
    assert(refused(fields[..38] + "\0\0" + fields[40..]) == "gzip: the header's checksum does not match", "a wrong header CRC")
    for cut in 0..40 {
        assert(refused(fields[..cut]) == f"gzip: the file ends early, at byte {cut}, inside member 1", f"a header of {cut} bytes: {refused(fields[..cut])}")
    }
}

// A source that hands out a few bytes at a time, as a socket might.
struct Trickle {
    data: string
    pos: size
    step: size
}

fn (t: inout Trickle) read(max: size) -> Result[string, io.Error] {
    if t.pos >= t.data.len() { return Ok("") }
    var n = if max < t.step { max } else { t.step }
    if t.pos + n > t.data.len() { n = t.data.len() - t.pos }
    let out = t.data[t.pos..t.pos + n].copy()
    t.pos += n
    return Ok(out)
}

fn through_reader(file: string, step: size, ask: size) -> Result[string, Error] {
    var r = reader(Trickle{ data: file.copy(), pos: 0, step: step })
    var sb = strbuf()
    loop {
        let piece = r.read_some(ask)?
        if piece.len() == 0 { break }
        assert(piece.len() <= ask, "no more than was asked for")
        sb.push(piece)
    }
    return Ok(sb.into_string())
}

@test fn reader_streams() -> Result[(), Error] {
    let text = prose(6, 300000)
    let file = compress(text, 6)
    assert(through_reader(file, 1, 1000)? == text, "a byte at a time")
    assert(through_reader(file, 4096, 7)? == text[..text.len()], "seven bytes asked at a time")
    assert(through_reader(file, 1000000, 1000000)? == text, "all at once")
    assert(through_reader(compress("", 6), 3, 10)? == "", "an empty file")
    var z = reader(Trickle{ data: file.copy(), pos: 0, step: 4096 })
    assert(z.read_some(0)? == "" && z.src.pos == 0, "a read of nothing does not touch the source")
    assert(z.read_some(5)? == text[..5] && z.read_some(0)? == "" && z.read_some(5)? == text[5..10], "nor lose a byte")
    let stored = compress(noise(8, 200000), 0)
    assert(through_reader(stored, 999, 5000)? == noise(8, 200000), "stored blocks")
    // Several members, and the header of each as it is reached.
    let many = file + unhex(every_field) + compress("the end", 9)
    assert(through_reader(many, 77, 10000)? == text + "hello, world\n" + "the end", "three members")
    var r = reader(Trickle{ data: unhex(every_field), pos: 0, step: 1000 })
    assert(r.read_some(5)? == "hello" && r.header().name == "hello.txt", "the header is there once a read returns")
    // The Reader is an io.Reader: read_all and line reading work on it.
    var plain = reader(Trickle{ data: file.copy(), pos: 0, step: 5000 })
    assert(io.read_all(&plain)? == text, "io.read_all")
    var lines = io.buffered(reader(Trickle{ data: compress("one\ntwo\nthree", 6), pos: 0, step: 4 }))
    assert((lines.read_line()? or "") == "one" && (lines.read_line()? or "") == "two" && (lines.read_line()? or "") == "three", "lines through a BufReader")
    return Ok(())
}

@test fn reader_refuses_damaged_files() {
    let text = prose(7, 100000)
    let file = compress(text, 6)
    let n = file.len()
    match through_reader(file[..n - 8] + "\0\0\0\0" + file[n - 4..], 1000, 1000) {
        Err(Checksum) => { }
        _             => assert(false, "a wrong CRC")
    }
    match through_reader(file[..n - 1] + "\x7f", 1000, 1000) {
        Err(Length) => { }
        _           => assert(false, "a wrong length")
    }
    match through_reader(file[..n / 2], 1000, 1000) {
        Err(Truncated(at, member)) => assert(at == n / 2 && member == 1, f"a file cut in the middle, at {at} in member {member}")
        _                          => assert(false, "a file cut in the middle")
    }
    match through_reader((file + file)[..n + n / 2], 1000, 1000) {
        Err(Truncated(at, member)) => assert(at == n + n / 2 && member == 2, f"a second member cut in the middle, at {at} in member {member}")
        _                          => assert(false, "a second member cut in the middle")
    }
    match through_reader(file[..n - 3], 1000, 1000) {
        Err(Truncated(at, member)) => assert(at == n - 3 && member == 1, f"a file cut in its trailer, at {at} in member {member}")
        _                          => assert(false, "a file cut in its trailer")
    }
    match through_reader(file + "junk", 1000, 1000) {
        Err(Header(_)) => { }
        _              => assert(false, "junk after the file")
    }
    match through_reader("", 1000, 1000) {
        Err(Truncated(at, member)) => assert(at == 0 && member == 1, "an empty source")
        _                          => assert(false, "an empty source")
    }
    // Through the io.Reader interface the error carries the reason.
    var r = reader(Trickle{ data: file[..n - 8] + "\0\0\0\0" + file[n - 4..], pos: 0, step: 5000 })
    match io.read_all(&r) {
        Err(Data(why)) => assert(why == "gzip: the checksum does not match" && r.failure() == why, r.failure())
        _              => assert(false, "a wrong CRC through io.read_all")
    }
}

@test fn writer_streams() -> Result[(), Error] {
    let path = os.temp_dir() + f"/aljuna_gzip_w_{os.pid()}.gz"
    let text = prose(9, 700000)
    {
        var w = writer(os.create(path)?, 6)
        var at: size = 0
        var step: size = 1
        while at < text.len() {
            let end = if at + step > text.len() { text.len() } else { at + step }
            w.write(text[at..end])?
            at = end
            step = step * 2 % 50000 + 1
        }
        w.close()?
        w.write("ignored")?
        w.close()?
    }
    let file = os.read_file(path)?
    assert(decompress(file)? == text, "written in pieces, read whole")
    // Gathering in pieces costs little against one shot.
    assert(file.len() < compress(text, 6).len() * 21 / 20, f"{file.len()} against {compress(text, 6).len()}")
    {
        // A flush makes what was written readable before the end.
        var w = writer(os.create(path)?, 6)
        w.write("first line\n")?
        w.flush()?
        var r = reader(os.open(path)?)
        assert(r.read_some(100)? == "first line\n", "readable after a flush")
        w.write("second line\n")?
        // Dropped without close(): the drop closes it.
    }
    assert(decompress(os.read_file(path)?)? == "first line\nsecond line\n", "dropping closes the file")
    {
        var h = header()
        h.name = "inner.txt"
        var w = writer_with(os.create(path)?, 9, h)?
        w.close()?
    }
    let empty = os.read_file(path)?
    assert(decompress(empty)? == "" && read_header(empty)?.name == "inner.txt", "an empty file with a name")
    // And back through a Reader over the file, the whole way on disk.
    {
        var w = writer(os.create(path)?, 1)
        w.write(text)?
        w.close()?
    }
    var back = reader(os.open(path)?)
    assert(io.read_all(&back)? == text, "file to file")
    os.remove(path)?
    return Ok(())
}

@test fn io_reader_carries_the_reason() {
    // Half a file, read through io.Reader: the error says what ended,
    // where an errno could only say that something failed.
    let file = compress(prose(3, 50000), 6)
    var r = reader(Trickle{ data: file[..file.len() / 2].copy(), pos: 0, step: 4096 })
    match io.read_all(&r) {
        Err(Data(why)) => {
            assert(strings.starts_with(why, "gzip: ") && strings.contains(why, "ends early"), why)
            assert(why == r.failure(), "failure() has the same words")
        }
        _              => assert(false, "a truncated file through io.Reader is an io.Error.Data")
    }
}
