// The tooling corner: digests, authentication tags and a logger over a
// Writer of our own.
import "hmac"
import "io"
import "log"
import "sha1"
import "sha256"
import "strings"

struct Sink { lines: List[string] }

fn (s: inout Sink) write(data: string) -> Result[(), io.Error] {
    s.lines.push(data.copy())
    return Ok(())
}

fn main() -> Result[(), io.Error] {
    print(sha256.hex_sum("abc"))
    print(sha1.hex_sum("abc"))
    var h = sha256.new()
    for part in ["a", "bc", strings.repeat("d", 100)] { h.update(part) }
    print(f"{h.hex_sum() == sha256.hex_sum("abc" + strings.repeat("d", 100))} {h.sum().len()}")
    let tag = hmac.sha256_hex("Jefe", "what do ya want for nothing?")
    print(f"{tag[..16]} {hmac.equal(hmac.sha1("k", "m"), hmac.sha1("k", "m"))} {hmac.equal(hmac.sha1("k", "m"), hmac.sha1("k", "n"))}")
    var l = log.new(Sink{ lines: List[string]() }, "job")
    l.stamped = false
    l.level = log.Level.Warn
    l.info("quiet")
    l.warn("careful")
    l.error(f"failed after {3} tries")
    for line in l.dst.lines { print(strings.trim_suffix(line, "\n")) }
    var w = sha1.new()
    var src = Pieces{ data: strings.repeat("z", 1000), pos: 0 }
    let n = io.copy(&w, &src)?
    print(f"{n} {w.hex_sum() == sha1.hex_sum(strings.repeat("z", 1000))}")
    return Ok(())
}

struct Pieces { data: string, pos: size }

fn (p: inout Pieces) read(max: size) -> Result[string, io.Error] {
    if p.pos >= p.data.len() { return Ok("") }
    var n = if max < 33 { max } else { 33 }
    if p.pos + n > p.data.len() { n = p.data.len() - p.pos }
    let out = p.data[p.pos..p.pos + n].copy()
    p.pos += n
    return Ok(out)
}
