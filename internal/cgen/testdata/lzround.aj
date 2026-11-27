import "aes"
import "blake3"
import "chacha20"
import "flate"
import "io"
import "lz4"
import "os"
import "sha3"
import "tar"
import "xxhash"
import "zip"
import "zstd"

// The LZ decoders over the bulk primitives, under both backends: data
// with short and long matches, near and far, overlapping and not, is
// compressed and decoded in one call and through a Reader fed a few
// bytes at a time, and each result is the input. Then what else was
// moved onto them: DEFLATE with one Deflater reset between streams,
// a zip archive read from its file, a tar archive with a hard link
// extracted atomically, and the keystreams and outputs of the
// ciphers and hashes that store whole words.

struct Drip {
    data: string
    pos: size
    step: size
}

fn (d: inout Drip) read(max: size) -> Result[string, io.Error] {
    mut n = d.data.len() - d.pos
    if n > max { n = max }
    if n > d.step { n = d.step }
    let out = d.data[d.pos..d.pos + n].copy()
    d.pos += n
    return Ok(out)
}

fn sample(seed: u64, len: size) -> string {
    mut sb = strbuf()
    mut x = seed
    while sb.len() < len {
        x = x ^ (x << 13)
        x = x ^ (x >> 7)
        x = x ^ (x << 17)
        let kind = x % 8
        let n = 1 + size((x >> 8) % 300)
        if kind < 3 || sb.len() < 4 {
            // Literals.
            for i in 0..n { sb.push_byte(u8.truncate((x >> 20) + u64(i) * 7)) }
        } else if kind < 5 {
            // A run: a match at distance one to seven.
            sb.copy_within(sb.len() - 1 - size((x >> 20) % 7) % sb.len(), n)
        } else {
            // A match from anywhere before.
            sb.copy_within(size((x >> 20) % u64(sb.len())), n)
        }
    }
    sb.truncate(len)
    return sb.into_string()
}

fn archives(dir: string) -> Result[int, Error] {
    mut wrong = 0
    // One Deflater for many streams.
    mut d = flate.deflater(6)
    for round in 0..size(4) {
        let data = sample(u64(round) + 99, 5000 + round * 30000)
        d.reset()
        mut out = strbuf()
        d.add(&out, data[..data.len() / 2], false)
        d.add(&out, data[data.len() / 2..], true)
        let packed = out.into_string()
        if packed != flate.deflate(data, 6) && (flate.inflate(packed) or "") != data { wrong += 1 }
        if (flate.inflate(packed) or "") != data { wrong += 1 }
    }
    // A zip archive written to a file and read back from the file.
    let path = dir + "/a.zip"
    mut w = zip.writer(os.create(path)?)
    for i in 0..size(40) { w.add(zip.member(f"m{i}"), sample(u64(i), 100 + i * 700))? }
    w.close()?
    let a = zip.open(path)?
    if a.entries.len() != 40 { wrong += 1 }
    for i in 0..a.entries.len() {
        if a.read_entry(i)? != sample(u64(i), 100 + i * 700) { wrong += 1 }
    }
    // A tree with a file under two names, archived and extracted by
    // rename: one file under two names again.
    os.mkdir_all(dir + "/src/sub")?
    os.write_file(dir + "/src/one", sample(5, 70000))?
    os.hard_link(dir + "/src/one", dir + "/src/sub/two")?
    mut tw = tar.writer(os.create(dir + "/a.tar")?)
    if tar.create(&tw, dir + "/src", tar.create_options())? != 3 { wrong += 1 }
    tw.close()?
    mut tr = tar.reader(os.open(dir + "/a.tar")?)
    mut o = tar.options()
    o.atomic = true
    o.preserve_owner = true
    let rep = tar.extract(&tr, dir + "/out", o)?
    if rep.entries != 3 || rep.failed.len() != 0 || rep.bytes != 70000 { wrong += 1 }
    let one = os.stat(dir + "/out/one")?
    if one.nlink != 2 || os.stat(dir + "/out/sub/two")?.inode != one.inode || os.read_file(dir + "/out/sub/two")? != sample(5, 70000) { wrong += 1 }
    return Ok(wrong)
}

fn streams() -> u64 {
    let key = "0123456789abcdef0123456789abcdef"
    let text = sample(77, 1000)
    mut sum: u64 = 0
    // Lengths on both sides of a block, so the whole-block and the
    // byte-wise paths both run.
    for n in [0, 1, 63, 64, 65, 200, 1000] {
        sum = sum ^ xxhash.sum64(chacha20.xor(key, "0123456789ab", 1, text[..size(n)]) or "", 1)
        let c = aes.new(key) or panic("aes")
        sum = sum ^ xxhash.sum64(c.ctr("0123456789abcdef", text[..size(n)]) or "", 2)
        mut x = sha3.new_shake256()
        x.update(text)
        mut xo = x.xof()
        sum = sum ^ xxhash.sum64(xo.take(size(n)) + xo.take(7), 3)
        mut h = blake3.new()
        h.update(text)
        mut ho = h.xof()
        sum = sum ^ xxhash.sum64(ho.take(size(n)) + ho.take(7), 4)
    }
    return sum
}

fn main() {
    mut bad = 0
    mut sum: u64 = 0
    for round in 0..size(6) {
        let data = sample(u64(round) * 7919 + 13, 1000 + round * 90000)
        sum = sum ^ xxhash.sum64(data, u64(round))
        let l = lz4.compress(data)
        if (lz4.decompress(l) or "") != data { bad += 1 }
        mut lr = lz4.reader(Drip{ data: l.copy(), pos: 0, step: 1 + round * 977 })
        if (io.read_all(&lr) or "") != data { bad += 1 }
        if (lz4.decompress_block(lz4.compress_block(data), data.len()) or "") != data { bad += 1 }
        let z = zstd.compress(data, 3)
        if (zstd.decompress(z) or "") != data { bad += 1 }
        mut zr = zstd.reader(Drip{ data: z.copy(), pos: 0, step: 1 + round * 613 })
        if (io.read_all(&zr) or "") != data { bad += 1 }
        // Two frames in one input decode to both contents.
        if (zstd.decompress(z + z) or "") != data + data { bad += 1 }
        if (lz4.decompress(l + l) or "") != data + data { bad += 1 }
    }
    print(f"{bad} {sum:016x}")
    let dir = os.mkdir_temp("", "aljuna-lzround-*") or panic("no temporary directory")
    match archives(dir) {
        Ok(n)  => print(f"{n} {streams():016x}")
        Err(e) => print(f"failed: {e.message()}")
    }
    discard os.remove_all(dir)
}
