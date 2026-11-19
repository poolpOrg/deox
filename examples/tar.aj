// tar: an archiver for the ustar format.
//
//   tar c ARCHIVE PATH...   write the paths, walking directories
//   tar t ARCHIVE           list the archive: mode, size, name
//   tar x ARCHIVE DIR       extract under DIR
//   tar selftest            archive a throwaway tree, list it, extract it,
//                           compare, and feed it bad and hostile archives
//
// An archive is a run of 512-byte blocks: a header per member (name,
// mode, size and mtime in octal, a checksum of the header itself, a
// type flag, the target of a symbolic link, and a prefix for names
// longer than 100 bytes), then the contents padded to a block, and two
// blocks of zeros at the end. Files, directories and symbolic links are
// archived; a link is stored as a link and never followed. The
// checksum is verified on reading, and a name that is absolute or has
// a `..` element is refused before anything is written. So is a member
// whose path leads through a symbolic link, which is how an archive
// would otherwise write outside the directory: a link first, then a
// file "under" it. Permission bits are restored with chmod(2), reached
// through the C FFI, and modification times with os.set_modified.
import "ffi"
import "io"
import "os"
import "path"
import "strings"

extern "c" fn chmod(path: *ffi.c_char, mode: ffi.c_uint) -> ffi.c_int

let block: size = 512

enum TarError {
    Io(io.Error)
    Bad(msg: string)
}

fn (e: TarError) message() -> string {
    return match e {
        Io(err)  => err.message()
        Bad(msg) => msg.copy()
    }
}

struct Entry {
    name: string
    mode: int
    size: size
    /// Seconds since the epoch.
    mtime: int
    /// '0' for a file, '5' for a directory, '2' for a symbolic link.
    kind: u8
    /// What a symbolic link holds; empty for the rest.
    target: string
}

fn put_str(h: inout [512]u8, at: size, s: string) {
    for i in 0..s.len() { h[at + i] = s[i] }
}

// put_octal writes v as width-1 zero-padded octal digits; the byte
// after them stays NUL.
fn put_octal(h: inout [512]u8, at: size, width: size, v: int) {
    var rest = v
    var i = width - 1
    while i > 0 {
        i -= 1
        h[at + i] = '0' + u8(rest % 8)
        rest /= 8
    }
}

// split_name fits a name into the 155-byte prefix and 100-byte name
// fields, cutting at a slash.
fn split_name(name: string) -> Result[(string, string), TarError] {
    if name.len() <= 100 { return Ok(("", name.copy())) }
    for i in 0..name.len() {
        if name[i] == '/' && i <= 155 && name.len() - i - 1 <= 100 && i + 1 < name.len() {
            return Ok((name[..i].copy(), name[i + 1..].copy()))
        }
    }
    return Err(TarError.Bad(msg: f"name too long for ustar: {name}"))
}

fn header(e: Entry) -> Result[string, TarError] {
    let (prefix, name) = split_name(e.name)?
    if e.target.len() > 100 { return Err(TarError.Bad(msg: f"link target too long for ustar: {e.name} -> {e.target}")) }
    var h = [512]u8{}
    put_str(&h, 0, name)
    put_octal(&h, 100, 8, e.mode)
    put_octal(&h, 108, 8, 0)
    put_octal(&h, 116, 8, 0)
    put_octal(&h, 124, 12, int(e.size))
    put_octal(&h, 136, 12, e.mtime)
    // The checksum counts its own field as spaces.
    put_str(&h, 148, "        ")
    h[156] = e.kind
    put_str(&h, 157, e.target)
    put_str(&h, 257, "ustar")
    put_str(&h, 263, "00")
    put_str(&h, 345, prefix)
    var sum = 0
    for i in 0..block { sum += int(h[i]) }
    put_octal(&h, 148, 7, sum)
    h[154] = 0
    var sb = strbuf()
    for i in 0..block { sb.push_byte(h[i]) }
    return Ok(sb.into_string())
}

// field is the text of a header field, up to its first NUL.
fn field(h: string, at: size, width: size) -> string {
    var end = at
    while end < at + width && h[end] != 0 { end += 1 }
    return h[at..end].copy()
}

fn octal(h: string, at: size, width: size) -> Result[int, TarError] {
    let text = strings.trim(field(h, at, width), " ")
    if text.len() == 0 { return Ok(0) }
    let v = strings.parse_int_base(text, 8) or return Err(TarError.Bad(msg: f"bad octal field at offset {at}"))
    return Ok(v)
}

// parse_header decodes one block; None is the block of zeros that
// ends an archive.
fn parse_header(h: string) -> Result[Option[Entry], TarError] {
    var sum = 0
    var zeros = true
    for i in 0..block {
        if h[i] != 0 { zeros = false }
        sum += if i >= 148 && i < 156 { 32 } else { int(h[i]) }
    }
    if zeros { return Ok(None) }
    if octal(h, 148, 8)? != sum { return Err(TarError.Bad(msg: "header checksum does not match")) }
    if field(h, 257, 5) != "ustar" { return Err(TarError.Bad(msg: "not a ustar archive")) }
    var name = field(h, 0, 100)
    let prefix = field(h, 345, 155)
    if prefix.len() > 0 { name = prefix + "/" + name }
    let size_field = octal(h, 124, 12)?
    if size_field < 0 { return Err(TarError.Bad(msg: "negative size")) }
    let kind = if h[156] == 0 { '0' } else { h[156] }
    // Eleven octal digits is all a well-formed field holds; a wider
    // value would not survive the conversion to nanoseconds.
    let mtime = octal(h, 136, 12)?
    if mtime < 0 || mtime >= 8_589_934_592 { return Err(TarError.Bad(msg: "modification time out of range")) }
    return Ok(Some(Entry{ name: name, mode: octal(h, 100, 8)?, size: size(size_field), mtime: mtime, kind: kind, target: field(h, 157, 100) }))
}

// read_full reads exactly n bytes, or fewer at the end of the file.
fn read_full(f: os.File, n: size) -> Result[string, TarError] {
    var sb = strbuf()
    while sb.len() < n {
        let chunk = f.read(n - sb.len())?
        if chunk.len() == 0 { break }
        sb.push(chunk)
    }
    return Ok(sb.into_string())
}

fn padded(n: size) -> size {
    return (n + block - 1) / block * block
}

// next_entry reads the next header; None at the end of the archive.
fn next_entry(f: os.File) -> Result[Option[Entry], TarError] {
    let h = read_full(f, block)?
    if h.len() == 0 { return Ok(None) }
    if h.len() < block { return Err(TarError.Bad(msg: "truncated header")) }
    return parse_header(h)
}

// contents reads a member's bytes and skips its padding.
fn contents(f: os.File, e: Entry) -> Result[string, TarError] {
    let data = read_full(f, padded(e.size))?
    if data.len() < padded(e.size) { return Err(TarError.Bad(msg: f"truncated contents of {e.name}")) }
    return Ok(data[..e.size].copy())
}

// add writes one member. The path is described with lstat: a symbolic
// link is archived as the link it is, whatever it points to.
fn add(out: os.File, p: string) -> Result[(), TarError] {
    let info = os.lstat(p)?
    var name = strings.trim_left(path.clean(p), "/")
    if !info.is_dir && !info.is_file && !info.is_link { return Err(TarError.Bad(msg: f"{p}: not a file, a directory or a symbolic link")) }
    if info.is_dir { name = name + "/" }
    let mtime = info.modified / 1_000_000_000
    if info.is_link {
        // The mode of a link means nothing and differs between systems.
        out.write(header(Entry{ name: name, mode: 0o777, size: 0, mtime: mtime, kind: '2', target: os.read_link(p)? })?)?
        return Ok(())
    }
    if info.is_dir {
        out.write(header(Entry{ name: name, mode: info.mode & 0o7777, size: 0, mtime: mtime, kind: '5', target: "" })?)?
        return Ok(())
    }
    let data = os.read_file(p)?
    out.write(header(Entry{ name: name, mode: info.mode & 0o7777, size: data.len(), mtime: mtime, kind: '0', target: "" })?)?
    out.write(data)?
    out.write(strings.repeat("\0", padded(data.len()) - data.len()))?
    return Ok(())
}

fn create(archive: string, paths: List[string]) -> Result[(), TarError] {
    let out = os.create(archive)?
    defer out.close()
    for p in paths {
        add(out, p)?
        // A link to a directory is one member, not a tree.
        if os.is_dir(p) && !os.is_link(p) {
            for q in os.walk(p)? { add(out, q)? }
        }
    }
    out.write(strings.repeat("\0", 2 * block))?
    return Ok(())
}

fn list(archive: string) -> Result[List[string], TarError] {
    let f = os.open(archive)?
    defer f.close()
    var lines = List[string]()
    while let Some(e) = next_entry(f)? {
        discard contents(f, e)?
        if e.kind == '2' {
            lines.push(f"{e.mode:04o} {e.size:8} {e.name} -> {e.target}")
        } else {
            lines.push(f"{e.mode:04o} {e.size:8} {e.name}")
        }
    }
    return Ok(lines)
}

// safe is whether a member name stays under the directory it is
// extracted into.
fn safe(name: string) -> bool {
    if name.len() == 0 || path.is_abs(name) { return false }
    for part in strings.split(name, "/") {
        if part == ".." { return false }
    }
    return true
}

fn set_mode(p: string, mode: int) -> Result[(), TarError] {
    let c = ffi.to_cstring(p)
    var rc = ffi.c_int(0)
    unsafe { rc = chmod(c.ptr(), ffi.c_uint(mode & 0o7777)) }
    if rc != ffi.c_int(0) { return Err(TarError.Bad(msg: f"cannot set the mode of {p}")) }
    return Ok(())
}

// through_link is the first symbolic link on the way from dir to the
// member name, the member's own place excluded: the link an earlier
// member planted for this one to be written through. What a link
// points to is not examined: a path through any link is refused,
// since deciding where a chain of links ends is the mistake to avoid.
fn through_link(dir: string, name: string) -> Option[string] {
    let parts = strings.split(strings.trim_right(name, "/"), "/")
    var at = dir.copy()
    var seen = ""
    for i in 0..parts.len() {
        if i + 1 == parts.len() { break }
        let part = parts.get(i) or break
        if part.len() == 0 || part == "." { continue }
        at = path.join(at, part)
        seen = if seen.len() == 0 { part.copy() } else { seen + "/" + part }
        if os.is_link(at) { return Some(seen) }
    }
    return None
}

// extract returns how many members it wrote. Directory modes and times
// are set last, so that a read-only directory can still be filled and
// filling it does not move its time.
fn extract(archive: string, dir: string) -> Result[int, TarError] {
    let f = os.open(archive)?
    defer f.close()
    var dirs = List[(string, int, int)]()
    var count = 0
    while let Some(e) = next_entry(f)? {
        if !safe(e.name) { return Err(TarError.Bad(msg: f"refusing unsafe name {e.name}")) }
        if let Some(l) = through_link(dir, e.name) {
            return Err(TarError.Bad(msg: f"refusing to write {e.name} through the symbolic link {l}"))
        }
        let data = contents(f, e)?
        let dest = path.join(dir, strings.trim_right(e.name, "/"))
        let when = e.mtime * 1_000_000_000
        match e.kind {
            '5' => {
                // An existing link here would have its target chmod'ed.
                if os.is_link(dest) { return Err(TarError.Bad(msg: f"refusing to use the symbolic link {e.name} as a directory")) }
                os.mkdir_all(dest)?
                dirs.push((dest, e.mode, when))
            }
            '0' => {
                os.mkdir_all(path.dir(dest))?
                // A link in the member's own place is replaced, not
                // written through.
                if os.is_link(dest) { os.remove(dest)? }
                os.write_file(dest, data)?
                set_mode(dest, e.mode)?
                os.set_modified(dest, when)?
            }
            '2' => {
                os.mkdir_all(path.dir(dest))?
                if os.is_link(dest) { os.remove(dest)? }
                os.symlink(e.target, dest)?
                // Not every system can set the time of a link itself.
                discard os.set_modified(dest, when)
            }
            _   => return Err(TarError.Bad(msg: f"{e.name}: unsupported member type"))
        }
        count += 1
    }
    while let Some((d, mode, when)) = dirs.pop() {
        set_mode(d, mode)?
        os.set_modified(d, when)?
    }
    return Ok(count)
}

// same_tree compares two directories: names, kinds, modes, contents,
// modification times to the second (what the format keeps), and where
// links point. A link's own mode and time are not compared: systems
// differ on whether a link has them.
fn same_tree(a: string, b: string) -> Result[bool, TarError] {
    let left = os.walk(a)?
    let right = os.walk(b)?
    if left.len() != right.len() { return Ok(false) }
    for i in 0..left.len() {
        let l = left.get(i) or break
        let r = right.get(i) or break
        if l[a.len()..] != r[b.len()..] { return Ok(false) }
        let li = os.lstat(l)?
        let ri = os.lstat(r)?
        if li.is_dir != ri.is_dir || li.is_file != ri.is_file || li.is_link != ri.is_link { return Ok(false) }
        if li.is_link {
            if os.read_link(l)? != os.read_link(r)? { return Ok(false) }
            continue
        }
        if li.mode & 0o7777 != ri.mode & 0o7777 { return Ok(false) }
        if li.modified / 1_000_000_000 != ri.modified / 1_000_000_000 { return Ok(false) }
        if li.is_file && os.read_file(l)? != os.read_file(r)? { return Ok(false) }
    }
    return Ok(true)
}

fn verdict(r: Result[int, TarError]) -> string {
    return match r {
        Ok(n)  => f"extracted {n} members"
        Err(e) => f"rejected: {e.message()}"
    }
}

// member is one member as it sits in an archive: header, contents,
// padding.
fn member(e: Entry, body: string) -> Result[string, TarError] {
    var sb = strbuf()
    sb.push(header(e)?)
    sb.push(body)
    sb.push(strings.repeat("\0", padded(body.len()) - body.len()))
    return Ok(sb.into_string())
}

fn selftest() -> Result[(), TarError] {
    let dir = path.join(os.temp_dir(), f"aljuna-tar-{os.pid()}")
    os.remove_all(dir)?
    let long = "src/" + strings.repeat("long-directory-name/", 6) + "a-file-whose-full-name-needs-the-prefix-field"
    os.mkdir_all(path.join(dir, path.dir(long)))?
    os.mkdir_all(path.join(dir, "src/sub/deep"))?
    os.chdir(dir)?
    var every = strbuf()
    for i in 0..768 { every.push_byte(u8.truncate(i)) }
    os.write_file("src/hello.txt", "hello, tar\n")?
    os.write_file("src/empty", "")?
    os.write_file("src/bytes.bin", every.into_string())?
    os.write_file("src/sub/deep/block", strings.repeat("x", 512))?
    os.write_file("src/sub/run.sh", "#!/bin/sh\necho ran\n")?
    os.write_file(long, "deep\n")?
    // Links: to a file, to a directory, upwards, and to nothing.
    os.symlink("hello.txt", "src/greeting")?
    os.symlink("sub/deep", "src/shortcut")?
    os.symlink("../empty", "src/sub/up")?
    os.symlink("nowhere", "src/dangling")?
    // The modes a fresh file gets depend on the umask; pin them. Times
    // are pinned too, each to a second of its own in 2023, so that the
    // comparison below can tell a restored time from a fresh one.
    var tick = 1_700_000_000
    for p in os.walk("src")? {
        if !os.is_link(p) { set_mode(p, if os.is_dir(p) { 0o755 } else { 0o644 })? }
        tick += 3600
        discard os.set_modified(p, tick * 1_000_000_000)
    }
    set_mode("src/sub/run.sh", 0o750)?
    set_mode("src/empty", 0o600)?

    var roots = List[string]()
    roots.push("src")
    create("a.tar", roots)?
    let archive = os.read_file("a.tar")?
    print(f"archive: {archive.len()} bytes, {archive.len() / block} blocks")
    for line in list("a.tar")? { print(line) }
    print(verdict(extract("a.tar", "out")))
    print(f"extracted tree matches: {same_tree("src", "out/src")?}")
    print(f"a time restored: {os.stat("out/src/hello.txt")?.modified == os.stat("src/hello.txt")?.modified}, to 2023: {os.stat("out/src/sub")?.modified / 1_000_000_000 / 86400 == 19676}")
    print(f"a link restored: greeting -> {os.read_link("out/src/greeting")?}, {os.read_file("out/src/greeting")?.len()} bytes through it")

    // One flipped bit in the second header.
    var bad = strbuf()
    bad.push(archive[..block + 2])
    bad.push_byte(archive[block + 2] ^ 0x01)
    bad.push(archive[block + 3..])
    os.write_file("flipped.tar", bad.into_string())?
    print(f"flipped bit: {verdict(extract("flipped.tar", "out2"))}")
    os.write_file("short.tar", archive[..archive.len() - 2 * block - 100])?
    print(f"cut short: {verdict(extract("short.tar", "out3"))}")
    os.write_file("text.tar", strings.repeat("this is not an archive\n", 40))?
    print(f"not an archive: {verdict(extract("text.tar", "out4"))}")

    // Archives whose names try to leave the directory.
    for name in ["../escaped", "/tmp/aljuna-tar-absolute", "ok/../../escaped"] {
        let body = "gotcha\n"
        var evil = strbuf()
        evil.push(header(Entry{ name: name.copy(), mode: 0o644, size: body.len(), mtime: 0, kind: '0', target: "" })?)
        evil.push(body)
        evil.push(strings.repeat("\0", padded(body.len()) - body.len() + 2 * block))
        os.write_file("evil.tar", evil.into_string())?
        print(f"{name}: {verdict(extract("evil.tar", "jail"))}")
    }
    // Archives that plant a link and then write through it: to a
    // directory beside the jail, to an absolute path, and one level down.
    os.mkdir_all("beside")?
    for target in ["../beside", "/tmp", "../../beside"] {
        let body = "gotcha\n"
        let planted = if target == "../../beside" { "ok/door" } else { "door" }
        var evil = strbuf()
        evil.push(member(Entry{ name: planted.copy(), mode: 0o777, size: 0, mtime: 0, kind: '2', target: target.copy() }, "")?)
        evil.push(member(Entry{ name: planted + "/aljuna-tar-through", mode: 0o644, size: body.len(), mtime: 0, kind: '0', target: "" }, body)?)
        evil.push(strings.repeat("\0", 2 * block))
        os.write_file("evil.tar", evil.into_string())?
        os.remove_all("jail")?
        print(f"{planted} -> {target}: {verdict(extract("evil.tar", "jail"))}")
    }
    // A link, then a directory of the same name whose mode would land
    // on the link's target, then a file of the same name, which takes
    // the link's place instead of being written where it points.
    os.write_file("beside/victim", "intact\n")?
    var twice = strbuf()
    twice.push(member(Entry{ name: "door", mode: 0o777, size: 0, mtime: 0, kind: '2', target: "../beside" }, "")?)
    twice.push(member(Entry{ name: "door/", mode: 0o000, size: 0, mtime: 0, kind: '5', target: "" }, "")?)
    twice.push(strings.repeat("\0", 2 * block))
    os.write_file("evil.tar", twice.into_string())?
    os.remove_all("jail")?
    print(f"door -> ../beside, then door/: {verdict(extract("evil.tar", "jail"))}")
    var swap = strbuf()
    swap.push(member(Entry{ name: "door", mode: 0o777, size: 0, mtime: 0, kind: '2', target: "../beside/victim" }, "")?)
    swap.push(member(Entry{ name: "door", mode: 0o644, size: 9, mtime: 0, kind: '0', target: "" }, "replaced\n")?)
    swap.push(strings.repeat("\0", 2 * block))
    os.write_file("evil.tar", swap.into_string())?
    os.remove_all("jail")?
    print(f"door -> ../beside/victim, then door: {verdict(extract("evil.tar", "jail"))}; door is a file: {os.is_file("jail/door") && !os.is_link("jail/door")}; victim {strings.trim_space(os.read_file("beside/victim")?)}")
    let beside_mode = os.stat("beside")?.mode & 0o777
    print(f"anything escaped: {os.exists("escaped") || os.exists("/tmp/aljuna-tar-absolute") || os.exists("beside/aljuna-tar-through") || os.exists("/tmp/aljuna-tar-through") || beside_mode == 0}")
    os.chdir("/")?
    os.remove_all(dir)?
    return Ok(())
}

fn main() -> Result[(), Error] {
    let args = os.args()
    let cmd = (args.get(1) or "").copy()
    if cmd == "selftest" && args.len() == 2 {
        selftest()?
    } else if cmd == "c" && args.len() >= 4 {
        var paths = List[string]()
        for i in 3..args.len() { paths.push((args.get(i) or "").copy()) }
        create(args.get(2) or "", paths)?
    } else if cmd == "t" && args.len() == 3 {
        for line in list(args.get(2) or "")? { print(line) }
    } else if cmd == "x" && args.len() == 4 {
        discard extract(args.get(2) or "", args.get(3) or "")?
    } else {
        eprint("usage: tar c ARCHIVE PATH... | tar t ARCHIVE | tar x ARCHIVE DIR | tar selftest")
        os.exit(2)
    }
    return Ok(())
}
