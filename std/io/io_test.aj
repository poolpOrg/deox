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

// A Reader that counts how often it is asked.
struct Counted {
    data: string
    pos: size
    calls: int
}

fn (c: inout Counted) read(max: size) -> Result[string, Error] {
    c.calls += 1
    if max == 0 { return Ok("") }
    let n = if max < c.data.len() - c.pos { max } else { c.data.len() - c.pos }
    let out = c.data[c.pos..c.pos + n].copy()
    c.pos += n
    return Ok(out)
}

@test fn a_read_of_nothing_is_empty_and_is_not_the_end() -> Result[(), Error] {
    let path = (os.env("TMPDIR") or "/tmp") + f"/aljuna_io_zero_{os.pid()}.txt"
    os.write_file(path, "data")?
    var f = os.open(path)?
    assert(f.read(0)? == "", "a file gives nothing for a max of 0")
    assert(f.read(0)? == "" && f.read(3)? == "dat", "and has not moved")
    assert(f.read(0)? == "" && f.read(3)? == "a" && f.read(3)? == "" && f.read(0)? == "", "up to the end and after it")
    os.remove(path)?

    // A buffered reader answers without asking its source.
    var r = buffered(Counted{ data: "abcdef", pos: 0, calls: 0 })
    assert(r.read(0)? == "" && r.source().calls == 0, "nothing read from the source")
    assert(r.read(2)? == "ab" && r.read(0)? == "" && r.read(9)? == "cdef", "the buffer is intact")
    let asked = r.source().calls
    assert(r.read(0)? == "" && r.source().calls == asked, "nor at the end of the buffer")
    assert(r.read(1)? == "" && r.read(0)? == "", "the end, and nothing after it")
    return Ok(())
}

@test fn read_until_stops_at_the_delimiter_or_the_limit() -> Result[(), Error] {
    var parts = List[string]()
    parts.push("one\ntw")
    parts.push("o\n")
    parts.push("a long line without an end")
    parts.push(" in sight\nlast")
    var r = buffered(Pieces{ parts: parts, i: 0 })
    let (a, found_a) = r.read_until('\n', 100)?
    assert(a == "one" && found_a, "a line inside a chunk")
    let (b, found_b) = r.read_until('\n', 100)?
    assert(b == "two" && found_b, "a line across chunks")
    // Ten bytes and no more, though the line goes on; the rest is unread.
    let (c, found_c) = r.read_until('\n', 10)?
    assert(c == "a long lin" && !found_c, f"cut at the limit: {c}")
    let (d, found_d) = r.read_until('\n', 26)?
    assert(d == "e without an end in sight" && found_d, f"the delimiter as the last byte allowed: {d}")
    let (e, found_e) = r.read_until('\n', 100)?
    assert(e == "last" && !found_e, "the end of the input")
    let (f, found_f) = r.read_until('\n', 100)?
    assert(f == "" && !found_f, "and nothing after it")
    var z = buffered(Pieces{ parts: List[string](), i: 0 })
    let (g, found_g) = z.read_until('\n', 0)?
    assert(g == "" && !found_g, "a limit of nothing reads nothing")
    return Ok(())
}

// A Reader that is a Writer as well, as a connection is.
struct Loop {
    data: string
}

fn (l: inout Loop) read(max: size) -> Result[string, Error] {
    var n = l.data.len()
    if n > max { n = max }
    let out = l.data[..n].copy()
    l.data = l.data[n..].copy()
    return Ok(out)
}

fn (l: inout Loop) write(data: string) -> Result[(), Error] {
    l.data = l.data + data
    return Ok(())
}

@test fn buffer_gives_its_source_back() -> Result[(), Error] {
    var r = buffered(Loop{ data: "first\n" })
    assert((r.read_line()? or "?") == "first", "a line through the buffer")
    write_source(&r, "second\n")?
    assert((r.read_line()? or "?") == "second", "what was written to the source is read back")
    write_source(&r, "left")?
    var src = r.into_source()
    assert(src.read(10)? == "left", "the source comes back with what the buffer never read")
    return Ok(())
}

@test fn buffer_says_what_it_holds_unread() -> Result[(), Error] {
    var r = buffered(Loop{ data: "head\nrest of it" })
    assert(r.buffered() == "", "nothing before the first read")
    assert((r.read_line()? or "?") == "head", "a line")
    assert(r.buffered() == "rest of it", f"what was read past the line: {r.buffered()}")
    assert(r.read(4)? == "rest" && r.buffered() == " of it", "less once some is handed out")
    assert(r.read(100)? == " of it" && r.buffered() == "", "nothing once all is")
    return Ok(())
}

@test fn a_shortage_is_temporary_and_nothing_else_is() {
    // EMFILE, ENFILE, ENOMEM and EINTR have these numbers on every
    // system the runtime knows.
    for code in [24, 23, 12, 4] {
        assert(Error.Other(code: code).is_temporary(), f"errno {code} passes")
    }
    // EINVAL, EBADF, EPIPE: trying again changes nothing.
    for code in [22, 9, 32] {
        assert(!Error.Other(code: code).is_temporary(), f"errno {code} does not pass")
    }
    assert(!Error.NotFound.is_temporary(), "not found")
    assert(!Error.Permission.is_temporary(), "permission")
    assert(!Error.Cancelled.is_temporary(), "cancelled")
}

// Any ReaderAt, read at a few offsets.
fn probe[R: ReaderAt](r: R) -> Result[string, Error] {
    return Ok(r.read_at(3, 2)? + "|" + r.read_at(100, 8)? + "|" + r.read_at(5, 10)? + "|" + r.read_at(0, 0)?)
}

// Any Seeker that is a Reader: the last n bytes.
fn tail[R: Reader + Seeker](r: inout R, n: int) -> Result[string, Error] {
    discard r.seek(-n, Whence.End)?
    return r.read(100)
}

@test fn a_string_and_a_file_are_read_at_offsets() -> Result[(), Error] {
    assert(probe(string_reader("0123456789"))? == "234|89||", "a string")
    let path = os.temp_dir() + f"/aljuna_io_at_{os.pid()}"
    os.write_file(path, "0123456789")?
    var f = os.open(path)?
    assert(probe(f)? == "234|89||", "a file")
    assert(tail(&f, 4)? == "6789", "a file seeks")
    var s = string_reader("0123456789")
    assert(tail(&s, 4)? == "6789" && s.read(1)? == "" && s.size() == 10, "a string seeks")
    assert(s.seek(2, Whence.Start)? == 2 && s.read(3)? == "234" && s.seek(1, Whence.Current)? == 6 && s.read(2)? == "67", "from the start and from here")
    assert(s.seek(50, Whence.Start)? == 50 && s.read(1)? == "", "past the end reads as the end")
    match s.seek(-1, Whence.Start) {
        Ok(_)  => panic("a position before the start")
        Err(e) => assert(e.message().len() > 0, "an error with a message")
    }
    os.remove(path)?
    return Ok(())
}

@test fn a_section_is_a_source_of_its_own() -> Result[(), Error] {
    var sec = section(string_reader("0123456789abcdef"), 4, 6)
    assert(sec.size() == 6 && sec.read(4)? == "4567" && sec.read(4)? == "89" && sec.read(4)? == "", "read stops at the end of the window")
    assert(sec.read_at(10, 0)? == "456789" && sec.read_at(2, 5)? == "9" && sec.read_at(2, 6)? == "" && sec.read_at(2, 600)? == "", "read_at stays inside the window")
    assert(sec.seek(-2, Whence.End)? == 4 && sec.read(10)? == "89", "seek counts within the window")
    assert(sec.seek(1, Whence.Start)? == 1 && sec.seek(1, Whence.Current)? == 2 && sec.read(1)? == "6", "from the start and from here")
    assert(probe(section(string_reader("xx0123456789yy"), 2, 10))? == "234|89||", "a section is a ReaderAt")
    // A window that reaches past the source ends where the source does.
    var long = section(string_reader("abc"), 1, 100)
    assert(read_all(&long)? == "bc", "the source ends first")
    var src = sec.into_source()
    assert(src.read(2)? == "01", "the source comes back")
    // A section of a section.
    var inner = section(section(string_reader("0123456789"), 2, 6), 1, 3)
    assert(read_all(&inner)? == "345", "nested windows")
    return Ok(())
}

@test fn limit_tee_multi_and_discard() -> Result[(), Error] {
    var l = limit(string_reader("0123456789"), 4)
    assert(l.read(3)? == "012" && l.remaining() == 1 && l.read(3)? == "3" && l.read(3)? == "" && l.read(0)? == "", "limit ends the stream")
    var rest = l.into_source()
    assert(rest.read(100)? == "456789", "nothing past the limit was taken")
    var short = limit(string_reader("ab"), 10)
    assert(read_all(&short)? == "ab" && short.remaining() == 8, "a source shorter than its limit")

    var t = tee(string_reader("hello world"), discard_writer())
    assert(t.read(5)? == "hello" && t.sink().written == 5, "tee writes what is read")
    assert(read_all(&t)? == " world" && t.sink().written == 11, "to the end")
    let (_, sink) = t.into_parts()
    assert(sink.written == 11, "the parts come back")

    var parts = List[StringReader]()
    parts.push(string_reader("ab"))
    parts.push(string_reader(""))
    parts.push(string_reader("cde"))
    var m = multi_reader(parts)
    assert(m.read(0)? == "" && m.read(1)? == "a" && m.read(10)? == "b" && m.read(10)? == "cde" && m.read(10)? == "" && m.read(10)? == "", "one after another")
    var none = multi_reader(List[StringReader]())
    assert(none.read(5)? == "", "no readers is the end")

    var d = discard_writer()
    var src = string_reader("0123456789")
    assert(copy_n(&d, &src, 4)? == 4 && d.written == 4 && src.read(2)? == "45", "copy_n takes no more than n")
    assert(copy_n(&d, &src, 100)? == 4 && d.written == 8, "and stops when the source ends")
    assert(copy_n(&d, &src, 0)? == 0, "nothing")
    var big = string_reader(strings.repeat("x", 200000))
    assert(copy(&d, &big)? == 200000 && d.written == 200008, "copy to the end")
    return Ok(())
}
