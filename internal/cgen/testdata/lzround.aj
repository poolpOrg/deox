import "io"
import "lz4"
import "xxhash"
import "zstd"

// The LZ decoders over the bulk primitives, under both backends: data
// with short and long matches, near and far, overlapping and not, is
// compressed and decoded in one call and through a Reader fed a few
// bytes at a time, and each result is the input.

struct Drip {
    data: string
    pos: size
    step: size
}

fn (d: inout Drip) read(max: size) -> Result[string, io.Error] {
    var n = d.data.len() - d.pos
    if n > max { n = max }
    if n > d.step { n = d.step }
    let out = d.data[d.pos..d.pos + n].copy()
    d.pos += n
    return Ok(out)
}

fn sample(seed: u64, len: size) -> string {
    var sb = strbuf()
    var x = seed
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

fn main() {
    var bad = 0
    var sum: u64 = 0
    for round in 0..size(6) {
        let data = sample(u64(round) * 7919 + 13, 1000 + round * 90000)
        sum = sum ^ xxhash.sum64(data, u64(round))
        let l = lz4.compress(data)
        if (lz4.decompress(l) or "") != data { bad += 1 }
        var lr = lz4.reader(Drip{ data: l.copy(), pos: 0, step: 1 + round * 977 })
        if (io.read_all(&lr) or "") != data { bad += 1 }
        if (lz4.decompress_block(lz4.compress_block(data), data.len()) or "") != data { bad += 1 }
        let z = zstd.compress(data, 3)
        if (zstd.decompress(z) or "") != data { bad += 1 }
        var zr = zstd.reader(Drip{ data: z.copy(), pos: 0, step: 1 + round * 613 })
        if (io.read_all(&zr) or "") != data { bad += 1 }
        // Two frames in one input decode to both contents.
        if (zstd.decompress(z + z) or "") != data + data { bad += 1 }
        if (lz4.decompress(l + l) or "") != data + data { bad += 1 }
    }
    print(f"{bad} {sum:016x}")
}
