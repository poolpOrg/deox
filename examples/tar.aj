// tar: an archiver for the ustar format.
//
//   tar c ARCHIVE PATH...   write the paths, walking directories
//   tar t ARCHIVE           list the archive: mode, size, name
//   tar x ARCHIVE DIR       extract under DIR
//   tar selftest            archive a throwaway tree, list it, extract it,
//                           compare, and feed it three bad archives
//
// An archive is a run of 512-byte blocks: a header per member (name,
// mode, size and mtime in octal, a checksum of the header itself, a
// type flag, and a prefix for names longer than 100 bytes), then the
// contents padded to a block, and two blocks of zeros at the end. The
// checksum is verified on reading, and a name that is absolute or has
// a `..` element is refused before anything is written. Permission
// bits are restored with chmod(2), reached through the C FFI.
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
    /// '0' for a file, '5' for a directory.
    kind: u8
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
    return Ok(Some(Entry{ name: name, mode: octal(h, 100, 8)?, size: size(size_field), mtime: octal(h, 136, 12)?, kind: kind }))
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

fn add(out: os.File, p: string) -> Result[(), TarError] {
    let info = os.stat(p)?
    var name = strings.trim_left(path.clean(p), "/")
    if !info.is_dir && !info.is_file { return Err(TarError.Bad(msg: f"{p}: not a file or a directory")) }
    if info.is_dir { name = name + "/" }
    let mtime = info.modified / 1_000_000_000
    if info.is_dir {
        out.write(header(Entry{ name: name, mode: info.mode & 0o7777, size: 0, mtime: mtime, kind: '5' })?)?
        return Ok(())
    }
    let data = os.read_file(p)?
    out.write(header(Entry{ name: name, mode: info.mode & 0o7777, size: data.len(), mtime: mtime, kind: '0' })?)?
    out.write(data)?
    out.write(strings.repeat("\0", padded(data.len()) - data.len()))?
    return Ok(())
}

fn create(archive: string, paths: List[string]) -> Result[(), TarError] {
    let out = os.create(archive)?
    defer out.close()
    for p in paths {
        add(out, p)?
        if os.is_dir(p) {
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
        lines.push(f"{e.mode:04o} {e.size:8} {e.name}")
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

// extract returns how many members it wrote. Directory modes are set
// last, so that a read-only directory can still be filled.
fn extract(archive: string, dir: string) -> Result[int, TarError] {
    let f = os.open(archive)?
    defer f.close()
    var dirs = List[(string, int)]()
    var count = 0
    while let Some(e) = next_entry(f)? {
        if !safe(e.name) { return Err(TarError.Bad(msg: f"refusing unsafe name {e.name}")) }
        let data = contents(f, e)?
        let dest = path.join(dir, e.name)
        match e.kind {
            '5' => {
                os.mkdir_all(dest)?
                dirs.push((dest, e.mode))
            }
            '0' => {
                os.mkdir_all(path.dir(dest))?
                os.write_file(dest, data)?
                set_mode(dest, e.mode)?
            }
            _   => return Err(TarError.Bad(msg: f"{e.name}: unsupported member type"))
        }
        count += 1
    }
    while let Some((d, mode)) = dirs.pop() { set_mode(d, mode)? }
    return Ok(count)
}

// same_tree compares two directories: names, kinds, modes, contents.
fn same_tree(a: string, b: string) -> Result[bool, TarError] {
    let left = os.walk(a)?
    let right = os.walk(b)?
    if left.len() != right.len() { return Ok(false) }
    for i in 0..left.len() {
        let l = left.get(i) or break
        let r = right.get(i) or break
        if l[a.len()..] != r[b.len()..] { return Ok(false) }
        let li = os.stat(l)?
        let ri = os.stat(r)?
        if li.is_dir != ri.is_dir || li.mode & 0o7777 != ri.mode & 0o7777 { return Ok(false) }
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
    // The modes a fresh file gets depend on the umask; pin them.
    for p in os.walk("src")? { set_mode(p, if os.is_dir(p) { 0o755 } else { 0o644 })? }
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
        evil.push(header(Entry{ name: name.copy(), mode: 0o644, size: body.len(), mtime: 0, kind: '0' })?)
        evil.push(body)
        evil.push(strings.repeat("\0", padded(body.len()) - body.len() + 2 * block))
        os.write_file("evil.tar", evil.into_string())?
        print(f"{name}: {verdict(extract("evil.tar", "jail"))}")
    }
    print(f"anything escaped: {os.exists("escaped") || os.exists("/tmp/aljuna-tar-absolute")}")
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
