// gz: gzip files, written and read by the standard library.
//
//   gz c IN OUT   compress IN into the gzip file OUT
//   gz d IN OUT   decompress the gzip file IN into OUT
//   gz selftest   compress several inputs at every kind of level,
//                 stream a file both ways, and reject damaged files
//
// Both directions stream: the input is read a piece at a time through
// a gzip.Writer or a gzip.Reader, so a file larger than memory is
// fine. OUT can be read back by gzip(1), and IN can come from it. A
// file that turns out to be damaged leaves no OUT behind.
import "flate"
import "gzip"
import "hash"
import "hex"
import "io"
import "os"
import "path"
import "strings"
import "zlib"

fn pack(src: string, dst: string) -> Result[(), gzip.Error] {
    var input = os.open(src)?
    var h = gzip.header()
    h.name = path.base(src)
    var w = gzip.writer_with(os.create(dst)?, flate.default_level, h)?
    discard io.copy(&w, &input)?
    w.close()?
    return Ok(())
}

fn unpack(src: string, dst: string) -> Result[(), gzip.Error] {
    var r = gzip.reader(os.open(src)?)
    var output = os.create(dst)?
    loop {
        let piece = r.read_some(65536)?
        if piece.len() == 0 { break }
        output.write(piece)?
    }
    return Ok(())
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

// prose is about n bytes of words picked by the same generator.
fn prose(seed: u64, n: size) -> string {
    let words = strings.split("it was the best of times worst age wisdom foolishness epoch belief incredulity season light darkness spring hope winter despair we had everything before us nothing", " ")
    var state = seed
    var sb = strbuf()
    while sb.len() < n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push(words[size(state >> 33) % words.len()])
        sb.push(if state >> 60 == 0 { ".\n" } else { " " })
    }
    return sb.into_string()
}

// row compresses data at four levels and checks that each comes back.
fn row(name: string, data: string) -> Result[(), Error] {
    var sizes = strbuf()
    var exact = true
    for level in [0, 1, 6, 9] {
        let packed = flate.deflate(data, level)
        sizes.push(f"{packed.len():8}")
        exact = exact && flate.inflate(packed)? == data
    }
    let file = gzip.compress(data, 6)
    exact = exact && gzip.decompress(file)? == data && zlib.decompress(zlib.compress(data, 6))? == data
    print(f"{name:-15}{data.len():8}{sizes.into_string()}{file.len():8}  {hash.crc32(data):08x}  {exact}")
    return Ok(())
}

fn verdict(file: string) -> string {
    return match gzip.decompress(file) {
        Ok(data) => f"accepted, {data.len()} bytes"
        Err(e)   => f"rejected: {e.message()}"
    }
}

fn selftest() -> Result[(), Error] {
    print(f"crc32 and adler32 of 123456789: {hash.crc32("123456789"):08x} {hash.adler32("123456789"):08x}")
    print(f"gzip of hello: {hex.encode(gzip.compress("hello", 9))}")
    print(f"zlib of hello: {hex.encode(zlib.compress("hello", 6))}")
    print("")
    print("input              bytes  stored level 1 level 6 level 9    gzip  crc-32    exact")
    let text = prose(1, 100000)
    var every = strbuf()
    for b in 0..256 { every.push_byte(u8(b)) }
    row("empty", "")?
    row("one byte", "A")?
    row("same byte", strings.repeat("a", 100000))?
    row("text", text)?
    row("every byte", every.into_string())?
    row("noise", noise(2026, 50000))?
    row("text and noise", text[..20000] + noise(7, 3000) + text[..20000])?
    row("past the window", noise(3, 40000) + text + noise(3, 40000))?
    print("")

    // A file written in pieces through a Writer and read back in
    // pieces through a Reader, by way of the file system.
    let dir = path.join(os.temp_dir(), f"aljuna-gz-{os.pid()}")
    os.remove_all(dir)?
    os.mkdir_all(dir)?
    let plain = path.join(dir, "plain.txt")
    let packed = path.join(dir, "plain.txt.gz")
    let back = path.join(dir, "back.txt")
    let long = prose(5, 1000000)
    os.write_file(plain, long)?
    pack(plain, packed)?
    unpack(packed, back)?
    let file = os.read_file(packed)?
    let h = gzip.read_header(file)?
    print(f"streamed: {long.len()} bytes -> {file.len()}, name {h.name}, back the same: {os.read_file(back)? == long}")
    print(f"one shot at the same level: {gzip.compress(long, 6).len()} bytes")
    let two = file + gzip.compress("and a second member\n", 9)
    print(f"two members: {(gzip.decompress(two)?).len()} bytes")
    os.write_file(packed, file[..file.len() / 2])?
    match unpack(packed, back) {
        Ok(_)  => print("half a file: accepted")
        Err(e) => print(f"half a file: rejected: {e.message()}")
    }
    os.remove_all(dir)?
    print("")

    let small = gzip.compress(text, 6)
    let n = small.len()
    print(f"a flipped bit in the data: {verdict(small[..n / 2] + "\x55" + small[n / 2 + 1..])}")
    print(f"a wrong checksum: {verdict(small[..n - 8] + "\0\0\0\0" + small[n - 4..])}")
    print(f"a wrong length: {verdict(small[..n - 4] + "\0\0\0\0")}")
    print(f"cut short: {verdict(small[..n - 20])}")
    print(f"cut in the trailer: {verdict(small[..n - 3])}")
    print(f"header only: {verdict(small[..10])}")
    print(f"wrong magic: {verdict("PK" + small[2..])}")
    print(f"another method: {verdict(small[..2] + "\x09" + small[3..])}")
    print(f"a reserved block type: {verdict(small[..10] + "\x07" + small[11..])}")
    print(f"junk after the end: {verdict(small + "junk")}")
    print(f"nothing: {verdict("")}")
    let bomb = gzip.compress(strings.repeat("\0", 5000000), 9)
    match gzip.decompress_max(bomb, 1000000) {
        Ok(data) => print(f"a bomb of {bomb.len()} bytes: accepted, {data.len()} bytes")
        Err(e)   => print(f"a bomb of {bomb.len()} bytes: rejected: {e.message()}")
    }
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    let cmd = (args.get(1) or "").copy()
    if cmd == "selftest" && args.len() == 2 {
        selftest()?
    } else if (cmd == "c" || cmd == "d") && args.len() == 4 {
        let src = (args.get(2) or "").copy()
        let dst = (args.get(3) or "").copy()
        if let Err(e) = if cmd == "c" { pack(src, dst) } else { unpack(src, dst) } {
            // A partial output is worse than none.
            discard os.remove(dst)
            eprint(f"gz: {src}: {e.message()}")
            os.exit(1)
        }
    } else {
        eprint("usage: gz c IN OUT | gz d IN OUT | gz selftest")
        os.exit(2)
    }
    return Ok(())
}
