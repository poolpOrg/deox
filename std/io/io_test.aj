import "os"
import "strings"

// A Reader that hands out fixed pieces, so lines can straddle reads.
struct Pieces {
    parts: List[string]
    i: size
}

fn (p: inout Pieces) read(max: size) -> Result[string, Error] {
    if p.i >= p.parts.len() { return Ok("") }
    let s = (p.parts.get(p.i) or "").copy()
    p.i += 1
    return Ok(s)
}

@test fn lines_across_chunks() -> Result[(), Error] {
    var parts = List[string]()
    parts.push("one\ntw")
    parts.push("o\n\nthr")
    parts.push("ee")
    var r = buffered(Pieces{ parts: parts, i: 0 })
    var got = List[string]()
    while let Some(line) = r.read_line()? { got.push(line) }
    assert(got.len() == 4, f"{got.len()} lines")
    assert((got.get(0) or "") == "one" && (got.get(1) or "") == "two", "first two lines")
    assert((got.get(2) or "") == "" && (got.get(3) or "") == "three", "empty line and unterminated last line")
    return Ok(())
}

@test fn buffered_read_and_rest() -> Result[(), Error] {
    var parts = List[string]()
    parts.push("abcdef")
    parts.push("ghi")
    var r = buffered(Pieces{ parts: parts, i: 0 })
    assert(r.read(2)? == "ab", "first two bytes")
    assert(r.read(10)? == "cdef", "the rest of the chunk")
    assert(r.read_all()? == "ghi", "the rest of the input")
    assert(r.read(5)? == "", "empty at the end")
    return Ok(())
}

@test fn files_stream_and_copy() -> Result[(), Error] {
    let tmp = os.env("TMPDIR") or "/tmp"
    let src = tmp + f"/aljuna_io_src_{os.pid()}.txt"
    let dst = tmp + f"/aljuna_io_dst_{os.pid()}.txt"
    os.write_file(src, "alpha\nbeta\ngamma\n")?
    var f = os.open(src)?
    var r = buffered(f)
    var n = 0
    while let Some(line) = r.read_line()? {
        n += 1
        assert(line.len() > 0, "no empty lines")
    }
    assert(n == 3, f"{n} lines")
    var source = os.open(src)?
    var out = os.create(dst)?
    let copied = copy(&out, &source)?
    assert(copied == 17, f"copied {copied} bytes")
    var again = os.append(dst)?
    again.write("delta\n")?
    assert(os.read_file(dst)? == "alpha\nbeta\ngamma\ndelta\n", "copied then appended")
    var whole = os.open(dst)?
    assert(read_all(&whole)? == "alpha\nbeta\ngamma\ndelta\n", "read_all through the interface")
    os.remove(src)?
    os.remove(dst)?
    return Ok(())
}

@test fn buffered_writer_gathers_and_flushes() -> Result[(), Error] {
    let path = (os.env("TMPDIR") or "/tmp") + f"/aljuna_io_bufw_{os.pid()}.txt"
    {
        var w = buffered_writer(os.create(path)?)
        w.write("alpha\n")?
        w.write("beta\n")?
        assert(os.read_file(path)? == "", "held in the buffer")
        w.flush()?
        assert(os.read_file(path)? == "alpha\nbeta\n", "flushed")
        w.write("gamma\n")?
    }
    assert(os.read_file(path)? == "alpha\nbeta\ngamma\n", "dropping flushes")
    {
        var w = buffered_writer(os.create(path)?)
        w.write("1")?
        w.write(strings.repeat("x", 70000))?
        assert(os.read_file(path)?.len() == 70001, "a write past the capacity goes through at once")
    }
    os.remove(path)?
    return Ok(())
}
