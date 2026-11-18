import "io"
import "strings"

@test fn known_vectors() {
    assert(hex_sum("") == "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", hex_sum(""))
    assert(hex_sum("abc") == "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", hex_sum("abc"))
    assert(hex_sum("abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq") == "248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1", "two blocks")
    assert(hex_sum(strings.repeat("a", 1000000)) == "cdc76e5c9914fb9281a1c7e284d73e67f1809a48a497200e046d39ccc7112cd0", "a million a's")
    assert(sum("abc").len() == 32, "raw digest size")
}

@test fn streams_in_any_pieces() -> Result[(), Error] {
    let text = strings.repeat("The quick brown fox jumps over the lazy dog. ", 50)
    let whole = hex_sum(text)
    var h = new()
    var at: size = 0
    var step: size = 1
    while at < text.len() {
        let end = if at + step > text.len() { text.len() } else { at + step }
        h.update(text[at..end])
        at = end
        step = step * 3 % 97 + 1
    }
    assert(h.hex_sum() == whole, "pieces give the same digest")
    h.update("!")
    assert(h.hex_sum() == hex_sum(text + "!"), "sum does not end the hash")
    var src = Chunks{ data: text.copy(), pos: 0 }
    var w = new()
    let n = io.copy(&w, &src)?
    assert(n == text.len() && w.hex_sum() == whole, "a Reader copied into the hasher")
    return Ok(())
}

struct Chunks { data: string, pos: size }

fn (c: inout Chunks) read(max: size) -> Result[string, io.Error] {
    if c.pos >= c.data.len() { return Ok("") }
    var n = if max < 7 { max } else { 7 }
    if c.pos + n > c.data.len() { n = c.data.len() - c.pos }
    let out = c.data[c.pos..c.pos + n].copy()
    c.pos += n
    return Ok(out)
}

@bench fn hash_1k(n: int) {
    let data = strings.repeat("x", 1024)
    for _ in 0..n { discard sum(data) }
}
