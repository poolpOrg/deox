// BLAKE3 in its three modes, streamed and at once, with a long output
// read from the start and from far into the stream.
import "blake3"
import "hex"
import "io"

fn input(n: size) -> string {
    var sb = strbuf()
    for i in 0..n { sb.push_byte(u8.truncate(i % 251)) }
    return sb.into_string()
}

fn feed[W: io.Writer](w: inout W, data: string) -> Result[(), io.Error] {
    var at: size = 0
    var step: size = 1
    while at < data.len() {
        let end = if at + step > data.len() { data.len() } else { at + step }
        w.write(data[at..end])?
        at = end
        step = step * 5 % 613 + 1
    }
    return Ok(())
}

fn main() -> Result[(), io.Error] {
    print(blake3.hex_sum(""))
    print(blake3.hex_sum("abc"))
    let key = "whats the Elvish word for friend"
    match blake3.keyed(key, "abc") {
        Ok(tag) => print(hex.encode(tag))
        Err(e)  => print(e.message())
    }
    match blake3.keyed("too short", "abc") {
        Ok(tag) => print(hex.encode(tag))
        Err(e)  => print(e.message())
    }
    print(hex.encode(blake3.derive_key("example.com 2026 session key", "abc")))

    let data = input(102400)
    var h = blake3.new()
    feed(&h, data[..2049])?
    print(hex.encode(h.sum_len(40)))
    feed(&h, data[2049..])?
    print(f"{h.hex_sum()} {h.sum() == blake3.sum(data)}")

    var abc = blake3.new()
    abc.update("abc")
    var out = abc.xof()
    let head = out.take(7) + out.take(25)
    out.seek(1 << 40)
    print(f"{head == abc.sum()} {out.position()} {hex.encode(out.take(40))}")
    return Ok(())
}
