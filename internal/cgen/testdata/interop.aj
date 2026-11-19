// interop: the compression packages behind a command line, for the
// test that checks them against gzip(1) and Python's zlib.
//
//   interop pack FORMAT LEVEL IN OUT   FORMAT is gzip, zlib or deflate
//   interop unpack FORMAT IN OUT
//   interop fuzz SEED COUNT IN         damage the gzip file IN COUNT times
//
// unpack reads gzip through a gzip.Reader in odd-sized pieces as well,
// and fails unless both ways agree.
import "flate"
import "gzip"
import "io"
import "os"
import "strings"
import "zlib"

struct Problem {
    why: string
}

fn (p: Problem) message() -> string {
    return p.why.copy()
}

struct Pieces {
    data: string
    pos: size
    step: size
}

fn (p: inout Pieces) read(max: size) -> Result[string, io.Error] {
    if p.pos >= p.data.len() { return Ok("") }
    var n = if max < p.step { max } else { p.step }
    if p.pos + n > p.data.len() { n = p.data.len() - p.pos }
    let out = p.data[p.pos..p.pos + n].copy()
    p.pos += n
    return Ok(out)
}

fn streamed(file: string, step: size) -> Result[string, gzip.Error] {
    var r = gzip.reader(Pieces{ data: file.copy(), pos: 0, step: step })
    var sb = strbuf()
    loop {
        let piece = r.read_some(50000)?
        if piece.len() == 0 { break }
        sb.push(piece)
    }
    return Ok(sb.into_string())
}

fn pack(format: string, level: int, data: string) -> Result[string, Error] {
    if format == "gzip" { return Ok(gzip.compress(data, level)) }
    if format == "zlib" { return Ok(zlib.compress(data, level)) }
    if format == "deflate" { return Ok(flate.deflate(data, level)) }
    return Err(Problem{ why: f"unknown format {format}" })
}

fn unpack(format: string, file: string) -> Result[string, Error] {
    if format == "gzip" {
        let data = gzip.decompress(file)?
        if streamed(file, 4099)? != data { return Err(Problem{ why: "the Reader and decompress disagree" }) }
        return Ok(data)
    }
    if format == "zlib" { return Ok(zlib.decompress(file)?) }
    if format == "deflate" { return Ok(flate.inflate(file)?) }
    return Err(Problem{ why: f"unknown format {format}" })
}

// fuzz damages a good gzip file count times: a byte changed, removed,
// or added, or the file cut. Nothing may panic, and since the file
// carries a CRC, whatever is still accepted must be the original
// data. The same bytes go through the Reader, through zlib (without
// the gzip header and trailer, so its header and Adler-32 are what is
// damaged) and through raw inflate.
fn fuzz(seed: u64, count: size, file: string) -> Result[(), Error] {
    let original = gzip.decompress(file)?
    var state = seed
    var rejected: size = 0
    var unchanged: size = 0
    var raw_rejected: size = 0
    for _ in 0..count {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        let at = size(state >> 33) % file.len()
        let byte = u8.truncate(state >> 24)
        var sb = strbuf()
        sb.push(file[..at])
        match (state >> 16) % 4 {
            0 => {
                sb.push_byte(file[at] ^ (byte | 1))
                sb.push(file[at + 1..])
            }
            1 => sb.push(file[at + 1..])
            2 => {
                sb.push_byte(byte)
                sb.push(file[at..])
            }
            _ => { }
        }
        let damaged = sb.into_string()
        match gzip.decompress_max(damaged, original.len() * 4 + 1000) {
            Ok(data) => {
                if data != original { return Err(Problem{ why: f"damage at byte {at} was accepted as other data" }) }
                unchanged += 1
            }
            Err(_)   => { rejected += 1 }
        }
        match streamed(damaged, 997) {
            Ok(data) => {
                if data != original { return Err(Problem{ why: f"damage at byte {at} was accepted as other data by the Reader" }) }
            }
            Err(_)   => { }
        }
        if damaged.len() > 18 {
            let body = damaged[10..damaged.len() - 8]
            if let Err(_) = flate.inflate_max(body, original.len() * 4 + 1000) { raw_rejected += 1 }
            discard zlib.decompress_max("\x78\x9c" + body + damaged[damaged.len() - 4..], original.len() * 4 + 1000)
        }
    }
    print(f"{count} damaged files: {rejected} rejected, {unchanged} accepted with the data intact; raw inflate rejected {raw_rejected}")
    return Ok(())
}

fn run(args: List[string]) -> Result[(), Error] {
    let cmd = (args.get(1) or "").copy()
    if cmd == "pack" && args.len() == 6 {
        let level = strings.parse_int(args.get(3) or "") or return Err(Problem{ why: "the level is not a number" })
        let data = os.read_file(args.get(4) or "")?
        os.write_file(args.get(5) or "", pack(args.get(2) or "", level, data)?)?
        return Ok(())
    }
    if cmd == "unpack" && args.len() == 5 {
        let file = os.read_file(args.get(3) or "")?
        os.write_file(args.get(4) or "", unpack(args.get(2) or "", file)?)?
        return Ok(())
    }
    if cmd == "fuzz" && args.len() == 5 {
        let seed = strings.parse_int(args.get(2) or "") or return Err(Problem{ why: "the seed is not a number" })
        let count = strings.parse_int(args.get(3) or "") or return Err(Problem{ why: "the count is not a number" })
        return fuzz(u64(seed), size(count), os.read_file(args.get(4) or "")?)
    }
    return Err(Problem{ why: "usage: interop pack FORMAT LEVEL IN OUT | unpack FORMAT IN OUT | fuzz SEED COUNT IN" })
}

fn main() {
    if let Err(e) = run(os.args()) {
        eprint(f"interop: {e.message()}")
        os.exit(1)
    }
}
