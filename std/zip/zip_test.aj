import "binary"
import "hex"
import "io"
import "os"
import "strings"

// Archives made by Info-ZIP's zip 3.0 (-9 with links, a directory and
// a comment; -0; -fz, which forces ZIP64; from standard input, which
// streams with a data descriptor; -P, which encrypts) and by Python's
// zipfile (a UTF-8 name, a directory, a forced ZIP64 member), in hex.
let by_zip: string = "504b03040a0000000000aab16e5700000000000000000000000002001c00742f555409000300f153654ceafe6a75780b000104000000000400000000504b03040a0000000000aab16e57bbce6012090000000900000006001c00742f6c696e6b555409000300f1536500f1536575780b00010400000000040000000068656c6c6f2e747874504b0304140002000800aab16e57e1c525f910000000dc0000000b001c00742f68656c6c6f2e747874555409000300f1536500f1536575780b000104000000000400000000cb48cdc9c9d751a8ca2ce0ca186e4c00504b03040a0000000000aab16e5700000000000000000000000006001c00742f7375622f555409000300f153654ceafe6a75780b000104000000000400000000504b03040a0000000000aab16e570000000000000000000000000b001c00742f7375622f656d707479555409000300f1536500f1536575780b000104000000000400000000504b01021e030a0000000000aab16e57000000000000000000000000020018000000000000001000ed4100000000742f555405000300f1536575780b000104000000000400000000504b01021e030a0000000000aab16e57bbce60120900000009000000060018000000000000000000ffa13c000000742f6c696e6b555405000300f1536575780b000104000000000400000000504b01021e03140002000800aab16e57e1c525f910000000dc0000000b0018000000000001000000a08185000000742f68656c6c6f2e747874555405000300f1536575780b000104000000000400000000504b01021e030a0000000000aab16e57000000000000000000000000060018000000000000001000e841da000000742f7375622f555405000300f1536575780b000104000000000400000000504b01021e030a0000000000aab16e570000000000000000000000000b0018000000000000000000a4811a010000742f7375622f656d707479555405000300f1536575780b000104000000000400000000504b05060000000005000500820100005f0100000b006d616465206279207a6970"
let by_zip_stored: string = "504b03040a0000000000aab16e57e1c525f9dc000000dc0000000b001c00742f68656c6c6f2e747874555409000300f153654ceafe6a75780b00010400000000040000000068656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a504b01021e030a0000000000aab16e57e1c525f9dc000000dc0000000b0018000000000000000000a08100000000742f68656c6c6f2e747874555405000300f1536575780b000104000000000400000000504b0506000000000100010051000000210100000000"
let by_zip_zip64: string = "504b03042d0002000800aab16e57e1c525f9ffffffffffffffff0b003000742f68656c6c6f2e747874555409000300f153654ceafe6a75780b00010400000000040000000001001000dc000000000000001000000000000000cb48cdc9c9d751a8ca2ce0ca186e4c00504b01021e032d0002000800aab16e57e1c525f910000000ffffffff0b0024000000000001000000a08100000000742f68656c6c6f2e747874555405000300f1536575780b00010400000000040000000001000800dc00000000000000504b06062c000000000000001e032d000000000000000000010000000000000001000000000000005d000000000000006900000000000000504b060700000000c60000000000000001000000504b050600000000010001005d000000ffffffff0000"
let by_zip_streamed: string = "504b03042d0008000800f462735d00000000ffffffffffffffff010014002d01001000000000000000000000000000000000002b2e294a4dcc4d4d51c8cce32a1e65d38c0d00504b070871b3391c13000000000000006801000000000000504b01021e032d0008000800f462735d71b3391c13000000680100000100000000000000010000008011000000002d504b050600000000010001002f0000005e0000000000"
let by_zip_encrypted: string = "504b0304140009000800aab16e57e1c525f91c000000dc0000000b001c00742f68656c6c6f2e747874555409000300f153654ceafe6a75780b000104000000000400000000c259cd1af8cb9360055bc5a5194fc3ef6d57e8e5f375ddd04f780568504b0708e1c525f91c000000dc000000504b01021e03140009000800aab16e57e1c525f91c000000dc0000000b0018000000000001000000a08100000000742f68656c6c6f2e747874555405000300f1536575780b000104000000000400000000504b0506000000000100010051000000710000000000"
let by_python: string = "504b0304140000080000aab16e578984c9c90a0000000a00000010000000636166c3a92f6e61c3af76652e74787475746638206e616d650a504b0304140000000000aab16e57000000000000000000000000040000006469722f504b03042d0000000800000021007d9511d4ffffffffffffffff0300140062696701001000a0860100000000007200000000000000edc13101000000c2a0f54f6d0d0fa0000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000805703504b01021403140000080000aab16e578984c9c90a0000000a000000100000000000000000000000800100000000636166c3a92f6e61c3af76652e747874504b01021403140000000000aab16e57000000000000000000000000040000000000000000001000ed41380000006469722f504b01022d032d0000000800000021007d9511d472000000a086010003000000000000000000000080015a000000626967504b05060000000003000300a1000000010100000900627920707974686f6e"
let with_prefix: string = "23212f62696e2f73680a6578697420300a504b03040a0000000000aab16e57e1c525f9dc000000dc0000000b001c00742f68656c6c6f2e747874555409000300f153654ceafe6a75780b00010400000000040000000068656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a68656c6c6f2c207a69700a504b01021e030a0000000000aab16e57e1c525f9dc000000dc0000000b0018000000000000000000a08100000000742f68656c6c6f2e747874555405000300f1536575780b000104000000000400000000504b0506000000000100010051000000210100000000"

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("bad hex in a test")
}

// Mem gathers what is written to it.
struct Mem {
    sb: strbuf
}

fn (m: inout Mem) write(data: string) -> Result[(), io.Error] {
    m.sb.push(data)
    return Ok(())
}

fn built(w: Writer[Mem]) -> string {
    return w.sink().sb.copy().into_string()
}

fn same(got: string, want: string) {
    assert(got == want, got)
}

// sum is a short fingerprint of a member's bytes.
fn sum(data: string) -> string {
    var acc: u64 = 0
    for i in 0..data.len() { acc = u64.wrapping_add(acc, u64(data[i]) * u64(i + 1)) }
    return f"{data.len()}:{acc}"
}

// listing is one line per member, with its content or why it cannot
// be read; or the reason the archive cannot.
fn listing(data: string) -> string {
    let a = match read(data) {
        Ok(a)  => a
        Err(e) => return e.message() + "\n"
    }
    var out = strbuf()
    for i in 0..a.entries.len() {
        let e = a.entries[i]
        let kind = if e.is_dir { "d" } else if e.is_symlink { "l" } else { "-" }
        out.push(f"{kind}{e.mode:04o} {e.method} {e.compressed_size}/{e.size} {e.modified} {e.name}")
        if e.utf8 { out.push(" utf8") }
        if e.comment.len() > 0 { out.push(f" ({e.comment})") }
        match a.read_entry_max(i, 1 << 20) {
            Ok(content) => {
                if e.is_symlink {
                    out.push(f" -> {content}")
                } else if content.len() > 0 {
                    out.push(f" sum {sum(content)}")
                }
            }
            Err(err)    => out.push(f" !! {err.message()}")
        }
        out.push("\n")
    }
    if a.comment.len() > 0 { out.push(f"comment: {a.comment}") }
    return out.into_string()
}

@test fn reads_info_zip() {
    same(listing(unhex(by_zip)), "d0755 0 0/0 1700000000 t/\nl0777 0 9/9 1700000000 t/link -> hello.txt\n-0640 8 16/220 1700000000 t/hello.txt sum 220:2105250\nd0750 0 0/0 1700000000 t/sub/\n-0644 0 0/0 1700000000 t/sub/empty\ncomment: made by zip")
    same(listing(unhex(by_zip_stored)), "-0640 0 220/220 1700000000 t/hello.txt sum 220:2105250\n")
    same(listing(unhex(by_zip_zip64)), "-0640 8 16/220 1700000000 t/hello.txt sum 220:2105250\n")
    same(listing(unhex(by_zip_streamed)), "-0600 8 19/360 1795091020 - sum 360:5986410\n")
    same(listing(unhex(with_prefix)), "-0640 0 220/220 1700000000 t/hello.txt sum 220:2105250\n")
    same(listing(unhex(by_zip_encrypted)), "-0640 8 28/220 1700000000 t/hello.txt !! zip: t/hello.txt: the member is encrypted\n")
}

@test fn reads_python_zipfile() {
    same(listing(unhex(by_python)), "-0600 0 10/10 1700000000 café/naïve.txt utf8 sum 10:4259\nd0755 0 0/0 1700000000 dir/\n-0600 8 114/100000 315532800 big sum 100000:0\ncomment: by python")
}

fn sample() -> Result[string, Error] {
    var w = writer(Mem{ sb: strbuf() })
    var dated = member("top/hello.txt")
    dated.modified = 1700000000
    dated.mode = 0o640
    dated.comment = "a comment"
    w.add(dated, strings.repeat("hello, zip\n", 20))?
    w.add_dir(member("top/sub"))?
    w.add(member("top/sub/empty"), "")?
    w.add(member("top/noise"), "\x01\x02\x03")?
    w.add_symlink(member("top/link"), "hello.txt")?
    w.add(member("top/naïve"), "utf8\n")?
    var plain = member("top/stored")
    plain.method = stored
    w.add(plain, strings.repeat("s", 100))?
    w.begin(member("top/streamed"))?
    for _ in 0..50 { w.write_some("a piece of a stream\n")? }
    w.end()?
    var raw = member("top/streamed-stored")
    raw.method = stored
    w.begin(raw)?
    w.write_some("kept as it is")?
    w.comment = "the archive's comment"
    w.close()?
    return Ok(built(w))
}

let sample_listing: string = "-0640 8 15/220 1700000000 top/hello.txt (a comment) sum 220:2105250\nd0755 0 0/0 315532800 top/sub/\n-0644 0 0/0 315532800 top/sub/empty\n-0644 0 3/3 315532800 top/noise sum 3:14\nl0777 0 9/9 315532800 top/link -> hello.txt\n-0644 0 5/5 315532800 top/naïve utf8 sum 5:929\n-0644 0 100/100 315532800 top/stored sum 100:580750\n-0644 8 30/1000 315532800 top/streamed sum 1000:42909400\n-0644 0 13/13 315532800 top/streamed-stored sum 13:8124\ncomment: the archive's comment"

@test fn writes_what_it_reads() -> Result[(), Error] {
    let archive = sample()?
    same(listing(archive), sample_listing)
    assert(sample()? == archive, "the same members give the same bytes")
    let a = read(archive)?
    assert((a.find("top/noise") or 99) == 3 && (a.find("nothing") or 99) == 99, "find")
    assert(a.read_entry(7)? == strings.repeat("a piece of a stream\n", 50), "a streamed member")
    return Ok(())
}

@test fn writes_zip64_for_many_members() -> Result[(), Error] {
    var w = writer(Mem{ sb: strbuf() })
    for i in 0..70000 { w.add(member(f"m{i}"), "")? }
    w.close()?
    let archive = built(w)
    let a = read(archive)?
    assert(a.entries.len() == 70000 && a.entries[69999].name == "m69999", f"{a.entries.len()} members")
    assert(strings.contains(archive[archive.len() - 100..], "PK\x06\x07"), "a ZIP64 locator")
    return Ok(())
}

fn refusal(r: Result[(), Error]) -> string {
    return match r {
        Ok(_)  => "accepted"
        Err(e) => e.message()
    }
}

@test fn a_writer_refuses_misuse() -> Result[(), Error] {
    var w = writer(Mem{ sb: strbuf() })
    same(refusal(w.add(member(""), "x")), "zip: a member without a name")
    var odd = member("o")
    odd.method = 12
    same(refusal(w.add(odd, "x")), "zip: o: compression method 12 is not written")
    same(refusal(w.write_some("x")), "zip: no member has been begun")
    same(refusal(w.end()), "zip: no member has been begun")
    w.begin(member("open"))?
    same(refusal(w.add(member("other"), "x")), "zip: the member open has not been ended")
    w.close()?
    same(refusal(w.begin(member("late"))), "zip: the archive is closed")
    same(listing(built(w)), "-0644 8 2/0 315532800 open\n")
    return Ok(())
}

// patched is data with the bytes at `at` replaced.
fn patched(data: string, at: size, with: string) -> string {
    return data[..at] + with + data[at + with.len()..]
}

@test fn a_reader_refuses_bad_archives() -> Result[(), Error] {
    let good = unhex(by_zip_stored)
    same(listing(""), "zip: too short to be a zip file (at byte 0)\n")
    same(listing(strings.repeat("not a zip file, only text. ", 20)), "zip: not a zip file: no end of central directory (at byte 0)\n")
    same(listing(good[..good.len() - 30]), "zip: not a zip file: no end of central directory (at byte 0)\n")
    // One content byte changed: the checksum catches it.
    let data_at = (strings.index(good, "hello, zip") or 0)
    same(listing(patched(good, data_at, "J")), "-0640 0 220/220 1700000000 t/hello.txt !! zip: t/hello.txt: the checksum does not match\n")
    // The local header renamed: the two names must agree.
    same(listing(patched(good, 30, "T")), "zip: the local header of t/hello.txt names another member (at byte 0)\n")
    // The end record edited: a directory that starts past the file, a
    // count the directory cannot hold, another disk.
    let eocd = good.len() - 22
    same(listing(patched(good, eocd + 16, "\xff\xff\xff\x7f")), f"zip: the central directory lies outside the file (at byte {eocd})\n")
    same(listing(patched(good, eocd + 8, "\xff\xff\xff\xff")), f"zip: 65535 members announced in a directory of 81 bytes (at byte {eocd})\n")
    same(listing(patched(good, eocd + 4, "\x01\x00")), "zip: an archive split over several disks\n")
    // A deflated member that holds more, or less, than announced.
    let packed = unhex(by_zip_zip64)
    let cd = strings.index(packed, "PK\x01\x02") or 0
    let more = listing(patched(packed, cd + 24, "\x10\x00\x00\x00"))
    assert(strings.contains(more, "!! zip: t/hello.txt: more data than the 16 bytes the directory announces"), more)
    let less = listing(patched(packed, cd + 24, "\x10\x10\x00\x00"))
    assert(strings.contains(less, "!! zip: t/hello.txt: 220 bytes where the directory announces 4112"), less)
    return Ok(())
}

// twice is an archive whose directory lists one member two times:
// the smallest overlap there is.
fn twice() -> string {
    let good = unhex(by_zip_stored)
    let cd = strings.index(good, "PK\x01\x02") or 0
    let eocd = good.len() - 22
    let entry = good[cd..eocd]
    var end = strbuf()
    end.push("PK\x05\x06\x00\x00\x00\x00\x02\x00\x02\x00")
    binary.push_u32_le(&end, u32(2 * entry.len()))
    binary.push_u32_le(&end, u32(cd))
    end.push("\x00\x00")
    return good[..cd] + entry + entry + end.into_string()
}

@test fn overlapping_members_are_refused() {
    same(listing(twice()), "zip: two members overlap (at byte 0)\n")
}

fn scratch(name: string) -> Result[string, io.Error] {
    let dir = f"{os.temp_dir()}/aljuna-zip-test-{os.pid()}-{name}"
    os.remove_all(dir)?
    os.mkdir_all(dir)?
    return Ok(dir)
}

fn failures(rep: Report) -> string {
    var out = strbuf()
    for f in rep.failed { out.push(f"{f.name}: {f.why}\n") }
    return out.into_string()
}

// tree describes a directory: every path below it with its kind, mode,
// time and content, and where each link points.
fn tree(root: string) -> Result[string, io.Error] {
    var out = strbuf()
    for p in os.walk(root)? {
        let info = os.lstat(p)?
        let rel = p[root.len() + 1..]
        if info.is_link {
            out.push(f"l {rel} -> {os.read_link(p)?}\n")
        } else if info.is_dir {
            out.push(f"d{info.mode & 0o7777:04o} {info.modified / 1000000000} {rel}\n")
        } else {
            out.push(f"-{info.mode & 0o7777:04o} {info.modified / 1000000000} {rel} {sum(os.read_file(p)?)}\n")
        }
    }
    return Ok(out.into_string())
}

@test fn extracts_a_tree() -> Result[(), Error] {
    let base = scratch("tree")?
    os.write_file(base + "/a.zip", unhex(by_zip))?
    let a = open(base + "/a.zip")?
    var all = options()
    all.umask = 0
    let rep = extract(a, base + "/out", all)?
    assert(rep.entries == 5 && rep.bytes == 220 && rep.failed.len() == 0, f"{rep.entries} members, {rep.bytes} bytes, {failures(rep)}")
    same(tree(base + "/out")?, "d0755 1700000000 t\n-0640 1700000000 t/hello.txt 220:2105250\nl t/link -> hello.txt\nd0750 1700000000 t/sub\n-0644 1700000000 t/sub/empty 0:0\n")
    let masked = extract(a, base + "/masked", options())?
    assert(masked.failed.len() == 0 && os.stat(base + "/masked/t/sub")?.mode & 0o777 == 0o750 && os.stat(base + "/masked/t/hello.txt")?.mode & 0o777 == 0o640, "modes less the umask")
    os.remove_all(base)?
    return Ok(())
}

// hostile is an archive of the given members: ('f' file, 'd'
// directory, 'l' link; name; link target).
fn hostile(members: [](u8, string, string)) -> Result[string, Error] {
    var w = writer(Mem{ sb: strbuf() })
    for (kind, name, link) in members {
        if kind == 'd' {
            var m = member(name)
            m.mode = 0o700
            w.add_dir(m)?
        } else if kind == 'l' {
            w.add_symlink(member(name), link)?
        } else {
            w.add(member(name), "gotcha\n")?
        }
    }
    w.close()?
    return Ok(built(w))
}

fn attempt(base: string, members: [](u8, string, string)) -> Result[string, Error] {
    os.remove_all(base + "/jail")?
    let rep = extract(read(hostile(members)?)?, base + "/jail", options())?
    var names = os.list_dir(base)?
    names.sort(fn(a, b) { return a < b })
    return Ok(f"{rep.entries} written; {failures(rep)}beside: {strings.join(names, " ")}")
}

@test fn extraction_stays_inside() -> Result[(), Error] {
    let base = scratch("jail")?
    os.mkdir_all(base + "/beside")?
    os.write_file(base + "/beside/victim", "intact\n")?
    same(attempt(base, [('f', "../escaped", "")])?, "0 written; ../escaped: a .. element in the name\nbeside: beside jail")
    same(attempt(base, [('f', "ok/../../escaped", ""), ('f', "fine", "")])?, "1 written; ok/../../escaped: a .. element in the name\nbeside: beside jail")
    same(attempt(base, [('f', base + "/absolute", "")])?, f"0 written; {base}/absolute: an absolute name\nbeside: beside jail")
    same(attempt(base, [
        ('f', "..\\escaped", ""),
        ('f', "C:\\escaped", ""),
        ('f', "c:escaped", ""),
        ('f', "nul\0name", ""),
    ])?, "0 written; ..\\escaped: a backslash in the name\nC:\\escaped: a name with a drive letter\nc:escaped: a name with a drive letter\nnul\0name: a NUL byte in the name\nbeside: beside jail")
    same(attempt(base, [('l', "door", "../beside"), ('f', "door/through", "")])?, "1 written; door/through: the path leads through the symbolic link door\nbeside: beside jail")
    same(attempt(base, [('l', "door", base + "/beside"), ('f', "door/through", "")])?, "1 written; door/through: the path leads through the symbolic link door\nbeside: beside jail")
    same(attempt(base, [
        ('d', "ok", ""),
        ('l', "ok/door", "../../beside"),
        ('f', "ok/door/sub/through", ""),
    ])?, "2 written; ok/door/sub/through: the path leads through the symbolic link ok/door\nbeside: beside jail")
    same(attempt(base, [('l', "door", "../beside"), ('d', "door/", "")])?, "1 written; door/: a symbolic link is in the place of the directory\nbeside: beside jail")
    same(attempt(base, [('l', "door", "../beside/victim"), ('f', "door", "")])?, "2 written; beside: beside jail")
    assert(os.read_file(base + "/beside/victim")? == "intact\n" && os.is_file(base + "/jail/door") && !os.is_link(base + "/jail/door"), "the victim is intact")
    same(attempt(base, [
        ('f', "twice", ""),
        ('f', "twice", ""),
        ('f', "d/child", ""),
        ('d', "d", ""),
        ('f', "d", ""),
        ('d', "twice", ""),
        ('l', "bad", "a\0b"),
    ])?, "4 written; d: a directory is in its place\ntwice/: a file is in the place of the directory\nbad: a NUL byte in the target of the link\nbeside: beside jail")
    assert(os.list_dir(base + "/beside")?.len() == 1, "beside holds only the victim")
    os.remove_all(base)?
    return Ok(())
}

fn refusal_of(r: Result[Report, Error]) -> string {
    return match r {
        Ok(rep) => f"accepted, {rep.entries} members; {failures(rep)}"
        Err(e)  => e.message()
    }
}

@test fn extraction_is_capped() -> Result[(), Error] {
    let base = scratch("caps")?
    var w = writer(Mem{ sb: strbuf() })
    for i in 0..5 { w.add(member(f"f{i}"), strings.repeat("z", 1000))? }
    w.close()?
    let a = read(built(w))?
    var few = options()
    few.max_entries = 3
    same(refusal_of(extract(a, base + "/a", few)), "zip: the archive has 5 members, over the limit of 3")
    var small = options()
    small.max_bytes = 2500
    same(refusal_of(extract(a, base + "/b", small)), "zip: the archive announces more than 2500 bytes")
    assert(!os.exists(base + "/a") && !os.exists(base + "/b"), "nothing was written")
    var tight = options()
    tight.max_ratio = 50
    same(refusal_of(extract(a, base + "/c", tight)), "accepted, 0 members; f0: it expands more than 50 times\nf1: it expands more than 50 times\nf2: it expands more than 50 times\nf3: it expands more than 50 times\nf4: it expands more than 50 times\n")
    // A hundred thousand zeros in 113 bytes, read with a cap.
    let bomb = read(unhex(by_python))?
    assert(match bomb.read_entry_max(2, 50000) {
        Err(Limit(_)) => true
        _             => false
    }, "the cap on one member")
    os.remove_all(base)?
    return Ok(())
}

// survive reads a possibly broken archive and every member of it; it
// only has to return.
fn survive(data: string) -> size {
    let a = match read(data) {
        Ok(a)  => a
        Err(_) => return 0
    }
    var n: size = 0
    for i in 0..a.entries.len() {
        if let Ok(_) = a.read_entry_max(i, 1 << 20) { n += 1 }
    }
    return n
}

fn fuzz_inputs() -> Result[List[string], Error] {
    var out = List[string]()
    out.push(sample()?)
    out.push(unhex(by_zip))
    out.push(unhex(by_zip_zip64))
    out.push(unhex(by_zip_streamed))
    out.push(unhex(by_python))
    out.push(unhex(with_prefix))
    return Ok(out)
}

@test fn every_smashed_byte_and_every_truncation_is_survived() -> Result[(), Error] {
    var runs: size = 0
    for good in fuzz_inputs()? {
        assert(survive(good) > 0, "the input itself reads")
        for i in 0..good.len() {
            for flip in [0xFF, 0x80, 0x01] {
                var bad = strbuf()
                bad.push(good[..i])
                bad.push_byte(good[i] ^ u8(flip))
                bad.push(good[i + 1..])
                discard survive(bad.into_string())
                runs += 1
            }
        }
        for cut in 0..good.len() {
            discard survive(good[..cut])
            // The end record survives when the front is cut instead.
            discard survive(good[cut..])
            runs += 2
        }
    }
    assert(runs > 10000, f"{runs} runs")
    return Ok(())
}

struct Rng {
    state: u64
}

fn (g: inout Rng) next(n: size) -> size {
    g.state = u64.wrapping_add(u64.wrapping_mul(g.state, 6364136223846793005), 1442695040888963407)
    return size(g.state >> 33) % n
}

// mutate changes a few bytes of good, or cuts or repeats a piece.
fn mutate(g: inout Rng, good: string) -> string {
    let n = good.len()
    var sb = strbuf()
    match g.next(8) {
        0 => {
            let a = g.next(n)
            let b = a + g.next(n - a)
            sb.push(good[..a])
            sb.push(good[b..])
        }
        1 => {
            let a = g.next(n)
            let b = a + g.next(if n - a < 200 { n - a } else { 200 })
            sb.push(good[..b])
            sb.push(good[a..])
        }
        _ => {
            var bytes = List[u8]()
            for i in 0..n { bytes.push(good[i]) }
            for _ in 0..1 + g.next(4) {
                // The directory and the end record are at the back:
                // aim there more.
                var at = g.next(n)
                if g.next(2) == 0 && n > 120 { at = n - 1 - g.next(120) }
                bytes[at] = match g.next(4) {
                    0 => u8.truncate(g.next(256))
                    1 => 0xFF
                    2 => 0
                    _ => bytes[at] ^ u8(1 << g.next(8))
                }
            }
            for i in 0..n { sb.push_byte(bytes[i]) }
        }
    }
    return sb.into_string()
}

@test fn random_mutations_are_survived() -> Result[(), Error] {
    var g = Rng{ state: 2026 }
    let inputs = fuzz_inputs()?
    for _ in 0..4000 {
        discard survive(mutate(&g, inputs[g.next(inputs.len())]))
    }
    return Ok(())
}

@test fn mutated_archives_extract_inside() -> Result[(), Error] {
    let base = scratch("fuzz")?
    var g = Rng{ state: 7 }
    let good = hostile([
        ('d', "d", ""),
        ('f', "d/f", ""),
        ('l', "l", "../x"),
        ('f', "g", ""),
        ('f', "../h", ""),
    ])?
    var small = options()
    small.max_bytes = 1 << 20
    small.max_entries = 100
    for _ in 0..200 {
        if let Ok(a) = read(mutate(&g, good)) { discard extract(a, base + "/jail", small) }
    }
    assert(os.list_dir(base)?.len() == 1, "only the jail exists")
    os.remove_all(base)?
    return Ok(())
}

// What an archive lists and holds, as one string.
fn summary(a: Archive) -> string {
    var sb = strbuf()
    sb.push(f"[{a.comment}]")
    for i in 0..a.entries.len() {
        let e = a.entries[i]
        sb.push(f" {e.name}:{e.size}:{e.method}:{e.mode:o}")
        match a.read_entry(i) {
            Ok(data) => sb.push(f"={hex.encode(data[..if data.len() < 6 { data.len() } else { 6 }])}")
            Err(e)   => sb.push(f"!{e.message()}")
        }
    }
    return sb.into_string()
}

@test fn a_file_is_read_where_it_lies() -> Result[(), Error] {
    // Every archive of the tests above, from a file through open and
    // from memory through read: the same members with the same bytes.
    let dir = os.mkdir_temp("", "aljuna-zip-*")?
    let all = [by_zip.copy(), by_zip_stored.copy(), by_zip_zip64.copy(), by_zip_streamed.copy(), by_zip_encrypted.copy(), by_python.copy(), with_prefix.copy()]
    for i in 0..all.len() {
        let data = unhex(all[i])
        let path = dir + f"/{i}.zip"
        os.write_file(path, data)?
        let from_file = open(path)?
        let from_memory = read(data)?
        assert(summary(from_file) == summary(from_memory), f"archive {i}: {summary(from_file)} and {summary(from_memory)}")
        assert(from_file.entries.len() > 0, "members listed")
    }
    // An archive inside a larger file, through a window on it.
    let inner = unhex(by_zip)
    os.write_file(dir + "/wrapped", "front matter" + inner + "and what follows")?
    let whole = os.open(dir + "/wrapped")?
    let a = read_from(io.section(whole, 12, u64(inner.len())), u64(inner.len()))?
    assert(summary(a) == summary(read(inner)?), "a section of a file")
    // The file is cut short after it was opened: reading a member is
    // an error, as is opening what is left.
    let path = dir + "/cut.zip"
    os.write_file(path, unhex(by_zip_stored))?
    let cut = open(path)?
    os.truncate(path, 60)?
    match cut.read_entry(0) {
        Ok(_)  => panic("read a member from a file that lost it")
        Err(e) => assert(strings.contains(e.message(), "ends inside"), e.message())
    }
    match open(path) {
        Ok(_)  => panic("opened a file cut to 60 bytes")
        Err(_) => { }
    }
    match open(dir + "/missing.zip") {
        Ok(_)  => panic("opened a file that is not there")
        Err(e) => assert(e.message().len() > 0, "an error with a message")
    }
    os.remove_all(dir)?
    return Ok(())
}

@test fn owners_and_atomic_writes_when_asked() -> Result[(), Error] {
    // Info-ZIP records the owner (0:0 for these, made by root);
    // Python's zipfile records none.
    let a = read(unhex(by_zip))?
    for e in a.entries { assert(e.uid == 0 && e.gid == 0, f"{e.name}: {e.uid}:{e.gid}") }
    for e in read(unhex(by_python))?.entries { assert(e.uid == -1 && e.gid == -1, f"{e.name}: {e.uid}:{e.gid}") }

    let dir = os.mkdir_temp("", "aljuna-zip-own-*")?
    let me = os.stat(dir)?
    var o = options()
    o.preserve_owner = true
    let rep = extract(a, dir + "/kept", o)?
    assert(rep.failed.len() == 0 && rep.entries == 5, f"{rep.failed.len()} failed")
    let f = os.stat(dir + "/kept/t/hello.txt")?
    // Given to the recorded owner by root; left to an ordinary user,
    // without a failure.
    assert(f.uid == (if me.uid == 0 { 0 } else { me.uid }), f"owner {f.uid}")
    // An archive without owners extracts the same either way.
    let rep2 = extract(read(unhex(by_python))?, dir + "/py", o)?
    assert(rep2.failed.len() == 0 && os.stat(dir + "/py/big")?.uid == me.uid, "no owner recorded, none set")

    // Atomic: a file that is there is replaced by a new one, whole,
    // and nothing is left beside it.
    let before = os.stat(dir + "/kept/t/hello.txt")?
    let old = os.open(dir + "/kept/t/hello.txt")?
    var swap = options()
    swap.atomic = true
    let rep3 = extract(a, dir + "/kept", swap)?
    assert(rep3.failed.len() == 0 && rep3.entries == 5 && rep3.bytes == rep.bytes, f"{rep3.failed.len()} failed")
    let after = os.stat(dir + "/kept/t/hello.txt")?
    assert(after.inode != before.inode && after.size == 220 && old.read_all()?.len() == 220, "a new file under the old name")
    let names = os.list_dir(dir + "/kept/t")?
    assert(names.len() == 3 && names[0] == "hello.txt" && names[1] == "link" && names[2] == "sub", f"{names.len()} names")
    // In place and atomically: the same tree.
    let plain = extract(a, dir + "/plain", options())?
    assert(plain.entries == rep3.entries && os.read_file(dir + "/plain/t/hello.txt")? == os.read_file(dir + "/kept/t/hello.txt")?, "the same content")
    assert(os.stat(dir + "/plain/t/hello.txt")?.mode == after.mode && os.stat(dir + "/plain/t/hello.txt")?.modified == after.modified, "the same mode and time")
    os.remove_all(dir)?
    return Ok(())
}
