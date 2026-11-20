// tar: an archiver over std/tar.
//
//   tar c ARCHIVE PATH...   write the paths, walking directories
//   tar t ARCHIVE           list the archive: mode, size, name
//   tar x ARCHIVE DIR       extract under DIR
//   tar selftest            archive a throwaway tree, list it, extract it,
//                           compare, and feed it bad and hostile archives
//
// The package does the work: tar.Writer and tar.Reader for the format
// (ustar, with PAX headers where ustar falls short, and on reading the
// GNU extensions too), tar.extract for getting members onto disk
// without letting an archive write outside the directory it is
// extracted into. What is left here is the command line and the
// compression around the archive. On writing, the name decides:
// .tar.gz or .tgz is gzipped, .tar.zst is Zstandard, anything else is
// plain. On reading, the first bytes decide, whatever the name:
// gzip, Zstandard, xz and bzip2 are recognised by archive.detect.
import "archive"
import "bzip2"
import "gzip"
import "io"
import "os"
import "path"
import "strings"
import "tar"
import "xz"
import "zstd"

enum TarError {
    Io(io.Error)
    Tar(tar.Error)
    Bad(msg: string)
}

fn (e: TarError) message() -> string {
    return match e {
        Io(err)  => err.message()
        Tar(err) => err.message()
        Bad(msg) => msg.copy()
    }
}

// Head gives back the bytes read to recognise the format, then the
// rest of the file.
struct Head {
    first: string
    f: os.File
}

fn (h: inout Head) read(max: size) -> Result[string, io.Error] {
    if max == 0 { return Ok("") }
    if h.first.len() > 0 {
        let n = if max < h.first.len() { max } else { h.first.len() }
        let out = h.first[..n].copy()
        h.first = h.first[n..].copy()
        return Ok(out)
    }
    return h.f.read(max)
}

// open_archive reads an archive whatever it is compressed with.
fn open_archive(name: string) -> Result[tar.Reader[io.Reader], TarError] {
    let f = os.open(name)?
    var first = strbuf()
    while first.len() < 512 {
        let piece = f.read(512 - first.len())?
        if piece.len() == 0 { break }
        first.push(piece)
    }
    let head = Head{ first: first.into_string(), f: f }
    let src: io.Reader = match archive.detect(head.first) {
        Gzip  => gzip.reader(head)
        Zstd  => zstd.reader(head)
        Xz    => xz.reader(head)
        Bzip2 => bzip2.reader(head)
        _     => head
    }
    return Ok(tar.reader(src))
}

// pack writes the archive of paths to out, ends it, and gives out
// back: a compressor in front of the file is then closed by the
// caller, who sees whether its last bytes were written.
fn pack[W: io.Writer](out: own W, paths: List[string]) -> Result[W, TarError] {
    var w = tar.writer(out)
    // Each file's own time; the owner is whoever extracts.
    var o = tar.create_options()
    o.mtime = None
    for p in paths {
        let member = strings.trim_left(path.clean(p), "/")
        discard w.add_tree(p, member, o)?
    }
    return Ok(w.into_inner()?)
}

fn create(name: string, paths: List[string]) -> Result[(), TarError] {
    let f = os.create(name)?
    if strings.ends_with(name, ".gz") || strings.ends_with(name, ".tgz") {
        var gz = pack(gzip.writer(f, 6), paths)?
        gz.close()?
    } else if strings.ends_with(name, ".zst") {
        var zst = pack(zstd.writer(f, 3), paths)?
        zst.close()?
    } else {
        discard pack(f, paths)?
    }
    return Ok(())
}

fn list(name: string) -> Result[List[string], TarError] {
    return list_with(name, false)
}

// The listing; with pinned set, of the selftest's own tree, a mode is
// shown as the selftest set it when the archive has what the system
// keeps of that (os.mode_kept: all of it on Unix, on Windows only
// whether a file may be written), so the listing reads the same on
// every system.
fn list_with(name: string, pinned: bool) -> Result[List[string], TarError] {
    var r = open_archive(name)?
    var lines = List[string]()
    while let Some(h) = r.next()? {
        var mode = h.mode
        if pinned && h.kind != tar.Kind.Symlink {
            let dir = h.kind == tar.Kind.Dir
            let set = if dir { 0o755 } else if h.name == "src/sub/run.sh" { 0o750 } else if h.name == "src/empty" { 0o600 } else { 0o644 }
            if mode == os.mode_kept(set, dir) { mode = set }
        }
        if h.kind == tar.Kind.Symlink {
            lines.push(f"{mode:04o} {h.size:8} {h.name} -> {h.link}")
        } else {
            lines.push(f"{mode:04o} {h.size:8} {h.name}")
        }
    }
    return Ok(lines)
}

// extract writes the archive under dir, as the files' modes say and
// no further: the umask is not applied on top.
fn extract(name: string, dir: string) -> Result[tar.Report, TarError] {
    var r = open_archive(name)?
    var o = tar.options()
    o.umask = 0
    return Ok(tar.extract(&r, dir, o)?)
}

// same_tree compares two directories: names, kinds, modes, contents,
// modification times to the second, and where links point. A link's
// own mode and time are not compared: systems differ on whether a link
// has them.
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

// verdict says what an extraction did: how many members it wrote and,
// when it refused any, the first and why.
fn verdict(r: Result[tar.Report, TarError]) -> string {
    return match r {
        Ok(rep) => {
            match rep.failed.first() {
                Some(f) => f"extracted {rep.entries} members, refused {rep.failed.len()}: {f.name}: {f.why}"
                None    => f"extracted {rep.entries} members"
            }
        }
        Err(e)  => f"rejected: {e.message()}"
    }
}

// hostile writes an archive of members given as (kind, name, link
// target): 'f' a file, 'd' a directory of mode 000, 'l' a link.
fn hostile(name: string, members: [](u8, string, string)) -> Result[(), TarError] {
    var w = tar.writer(os.create(name)?)
    for (kind, member, target) in members {
        if kind == 'l' {
            w.write_header(tar.symlink(member, target))?
        } else if kind == 'd' {
            var h = tar.dir(member)
            h.mode = 0
            w.write_header(h)?
        } else {
            w.add(tar.file(member, 0), "gotcha\n")?
        }
    }
    w.close()?
    return Ok(())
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
        if !os.is_link(p) { os.chmod(p, if os.is_dir(p) { 0o755 } else { 0o644 })? }
        tick += 3600
        discard os.set_modified(p, tick * 1_000_000_000)
    }
    os.chmod("src/sub/run.sh", 0o750)?
    os.chmod("src/empty", 0o600)?
    discard os.set_modified("src", 1_700_000_000 * 1_000_000_000)

    var roots = List[string]()
    roots.push("src")
    create("a.tar", roots)?
    let plain = os.read_file("a.tar")?
    print(f"archive: {plain.len()} bytes, {plain.len() / 512} blocks")
    for line in list_with("a.tar", true)? { print(line) }
    print(verdict(extract("a.tar", "out")))
    print(f"extracted tree matches: {same_tree("src", "out/src")?}")
    print(f"a time restored: {os.stat("out/src/hello.txt")?.modified == os.stat("src/hello.txt")?.modified}, to 2023: {os.stat("out/src/sub")?.modified / 1_000_000_000 / 86400 == 19676}")
    print(f"a link restored: greeting -> {os.read_link("out/src/greeting")?}, {os.read_file("out/src/greeting")?.len()} bytes through it")

    // Compressed, by the name on writing and by the first bytes on
    // reading: the last archive is gzip under a name that says nothing.
    for name in ["a.tar.gz", "a.tgz", "a.tar.zst"] {
        create(name, roots)?
        let packed = os.read_file(name)?
        let dest = "out-" + name
        let got = verdict(extract(name, dest))
        print(f"{name}: {archive.detect(packed).name()}, smaller: {packed.len() < plain.len()}, {got}, tree matches: {same_tree("src", dest + "/src")?}")
    }
    os.write_file("renamed.bin", os.read_file("a.tar.gz")?)?
    print(f"renamed.bin: {list("renamed.bin")?.len()} members listed")

    // One flipped bit in the second header.
    var bad = strbuf()
    bad.push(plain[..512 + 2])
    bad.push_byte(plain[512 + 2] ^ 0x01)
    bad.push(plain[512 + 3..])
    os.write_file("flipped.tar", bad.into_string())?
    print(f"flipped bit: {verdict(extract("flipped.tar", "out2"))}")
    os.write_file("short.tar", plain[..plain.len() - 2 * 512 - 100])?
    print(f"cut short: {verdict(extract("short.tar", "out3"))}")
    os.write_file("text.tar", strings.repeat("this is not an archive\n", 40))?
    print(f"not an archive: {verdict(extract("text.tar", "out4"))}")
    let zst = os.read_file("a.tar.zst")?
    os.write_file("short.tar.zst", zst[..zst.len() / 2])?
    print(f"a compressed archive cut short: {verdict(extract("short.tar.zst", "out5"))}")

    // Archives whose names try to leave the directory.
    for name in ["../escaped", "/tmp/aljuna-tar-absolute", "ok/../../escaped"] {
        hostile("evil.tar", [('f', name.copy(), "")])?
        print(f"{name}: {verdict(extract("evil.tar", "jail"))}")
    }
    // Archives that plant a link and then write through it: to a
    // directory beside the jail, to an absolute path, and one level down.
    os.mkdir_all("beside")?
    for target in ["../beside", "/tmp", "../../beside"] {
        let planted = if target == "../../beside" { "ok/door" } else { "door" }
        hostile("evil.tar", [
            ('l', planted.copy(), target.copy()),
            ('f', planted + "/aljuna-tar-through", ""),
        ])?
        os.remove_all("jail")?
        print(f"{planted} -> {target}: {verdict(extract("evil.tar", "jail"))}")
    }
    // A link, then a directory of the same name whose mode would land
    // on the link's target, then a file of the same name, which takes
    // the link's place instead of being written where it points.
    os.write_file("beside/victim", "intact\n")?
    hostile("evil.tar", [('l', "door", "../beside"), ('d', "door/", "")])?
    os.remove_all("jail")?
    print(f"door -> ../beside, then door/: {verdict(extract("evil.tar", "jail"))}")
    hostile("evil.tar", [('l', "door", "../beside/victim"), ('f', "door", "")])?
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
        let rep = extract(args.get(2) or "", args.get(3) or "")?
        for f in rep.failed { eprint(f"tar: {f.name}: {f.why}") }
        if rep.failed.len() > 0 { os.exit(1) }
    } else {
        eprint("usage: tar c ARCHIVE PATH... | tar t ARCHIVE | tar x ARCHIVE DIR | tar selftest")
        os.exit(2)
    }
    return Ok(())
}
