// archive: the archive and compression packages from the command
// line, for the interoperability tests against the system's tools.
//
//   archive unpack FORMAT IN OUT [MAX [DICT]]   decompress a file in one call,
//                                        zstd with a dictionary
//   archive stream FORMAT IN OUT         decompress through the Reader
//   archive pack FORMAT LEVEL IN OUT     compress in one call
//   archive packs FORMAT LEVEL IN OUT    compress through the Writer
//   archive detect FILE                  name the format of a file
//   archive tar-list FILE                one line for each member
//   archive tar-create OUT DIR           archive what is under DIR
//   archive tar-extract FILE DEST [MAX]  extract, and report
//   archive zip-list FILE
//   archive zip-create OUT DIR [stream]
//   archive zip-extract FILE DEST [MAX]
//
// FORMAT is zstd, lz4, xz, lzma or bzip2; the last three only unpack.
// For lz4 LEVEL is the block size 4..7, plus 10 for independent blocks,
// plus 100 for block checksums. A failure is one line on standard
// error starting with "archive: " and exit status 1.
import "archive"
import "bzip2"
import "hash"
import "io"
import "lz4"
import "os"
import "strings"
import "tar"
import "xz"
import "zip"
import "zstd"

fn fail(msg: string) -> never {
    eprint(f"archive: {msg}")
    return os.exit(1)
}

fn lz4_options(level: int) -> lz4.Options {
    mut o = lz4.options()
    o.block_size = level % 10
    o.independent = (level / 10) % 10 == 1
    o.block_checksum = level / 100 == 1
    return o
}

// drain copies a Reader to a file; false when the Reader fails.
fn drain[R: io.Reader](r: inout R, out: os.File) -> bool {
    loop {
        match r.read(1 << 20) {
            Ok(chunk) => {
                if chunk.len() == 0 { return true }
                out.write(chunk) or fail("cannot write")
            }
            Err(_)    => return false
        }
    }
}

// feed writes data in pieces of uneven length.
fn feed[W: io.Writer](w: inout W, data: string) {
    mut at: size = 0
    mut step: size = 1
    while at < data.len() {
        let end = if at + step < data.len() { at + step } else { data.len() }
        w.write(data[at..end]) or fail("cannot write")
        at = end
        step = step * 3 + 1
        if step > 3000000 { step = 1 }
    }
}

fn unpack(format: string, data: string, cap: size, d: zstd.Dict) -> string {
    if format == "zstd" {
        return match zstd.decompress_with(data, cap, 1 << 31, d) {
            Ok(s)  => s
            Err(e) => fail(e.message())
        }
    }
    if format == "lz4" {
        return match lz4.decompress_max(data, cap) {
            Ok(s)  => s
            Err(e) => fail(e.message())
        }
    }
    if format == "xz" {
        return match xz.decompress_with(data, cap, 1 << 31) {
            Ok(s)  => s
            Err(e) => fail(e.message())
        }
    }
    if format == "lzma" {
        return match xz.decompress_lzma_with(data, cap, 1 << 31) {
            Ok(s)  => s
            Err(e) => fail(e.message())
        }
    }
    if format == "bzip2" {
        return match bzip2.decompress_max(data, cap) {
            Ok(s)  => s
            Err(e) => fail(e.message())
        }
    }
    return fail(f"unknown format {format}")
}

fn stream(format: string, src: own os.File, out: os.File) {
    if format == "zstd" {
        mut r = zstd.reader_with(src, 1 << 31, zstd.no_dict())
        if !drain(&r, out) { fail(r.failure()) }
    } else if format == "lz4" {
        mut r = lz4.reader(src)
        if !drain(&r, out) { fail(r.failure()) }
    } else if format == "xz" {
        mut r = xz.reader_with(src, 1 << 31)
        if !drain(&r, out) { fail(r.failure()) }
    } else if format == "lzma" {
        mut r = xz.lzma_reader_with(src, 1 << 31)
        if !drain(&r, out) { fail(r.failure()) }
    } else if format == "bzip2" {
        mut r = bzip2.reader(src)
        if !drain(&r, out) { fail(r.failure()) }
    } else {
        fail(f"unknown format {format}")
    }
}

fn kind_letter(k: tar.Kind) -> string {
    return match k {
        File     => "-"
        Dir      => "d"
        Symlink  => "l"
        Hardlink => "h"
        Char     => "c"
        Block    => "b"
        Fifo     => "p"
        Other    => "?"
    }
}

// tar_list prints each member: kind, mode, owner, size, time, name,
// link target, and the bytes read with their CRC-32. A member that
// claims terabytes of zeros is read for 64 MiB.
fn tar_list(name: string) {
    mut r = tar.reader(os.open(name) or fail("cannot open"))
    loop {
        let h = match r.next() {
            Ok(Some(h)) => h
            Ok(None)    => return
            Err(_)      => {
                print("error")
                return
            }
        }
        mut crc: u32 = 0
        mut n: size = 0
        mut bad = false
        while n < 64 << 20 {
            match r.read_some(if (64 << 20) - n < 65536 { (64 << 20) - n } else { 65536 }) {
                Ok(chunk) => {
                    if chunk.len() == 0 { break }
                    crc = hash.crc32_update(crc, chunk)
                    n += chunk.len()
                }
                Err(_)    => {
                    bad = true
                    break
                }
            }
        }
        let link = if h.link.len() > 0 { " -> " + h.link } else { "" }
        print(f"{kind_letter(h.kind)} {h.mode:o} {h.uid} {h.gid} {h.size} {h.mtime} {h.name}{link} read={n} crc={crc:08x}")
        if bad {
            print("error")
            return
        }
    }
}

fn zip_list(name: string) {
    let a = match zip.open(name) {
        Ok(a)  => a
        Err(_) => {
            print("error")
            return
        }
    }
    for i in 0..a.entries.len() {
        let e = a.entries[i]
        let line = f"{e.name} {e.method} {e.size} {e.compressed_size}"
        match a.read_entry(i) {
            Ok(content) => print(f"{line} crc={hash.crc32(content):08x}")
            Err(_)      => print(line + " unreadable")
        }
    }
}

// zip_tree adds what is under dir to w, named below prefix: files,
// directories and links, each directory's names in order.
fn zip_tree[W: io.Writer](w: inout zip.Writer[W], dir: string, prefix: string, streamed: bool) {
    mut names = os.list_dir(dir) or fail("cannot list")
    names.sort(fn(a, b) { return a < b })
    for n in names {
        let p = dir + "/" + n
        let info = os.lstat(p) or fail("cannot stat")
        mut m = zip.member(prefix + n)
        m.mode = info.mode & 0o7777
        m.modified = info.modified / 1000000000
        if info.is_link {
            w.add_symlink(m, os.read_link(p) or fail("cannot read a link")) or fail("cannot write")
        } else if info.is_dir {
            w.add_dir(m) or fail("cannot write")
            zip_tree(&w, p, prefix + n + "/", streamed)
        } else if streamed {
            w.begin(m) or fail("cannot write")
            feed(&w, os.read_file(p) or fail("cannot read"))
            w.end() or fail("cannot write")
        } else {
            w.add(m, os.read_file(p) or fail("cannot read")) or fail("cannot write")
        }
    }
}

fn main() {
    let args = os.args()
    if args.len() < 3 { fail("usage: see the head of archive.aj") }
    let mode = args[1].copy()
    if mode == "unpack" && args.len() >= 5 {
        let cap: size = if args.len() > 5 { size(strings.parse_int(args[5]) or 0) } else { 8 << 30 }
        mut d = zstd.no_dict()
        if args.len() > 6 {
            d = match zstd.dict(os.read_file(args[6]) or fail("cannot read the dictionary")) {
                Ok(d)  => d
                Err(e) => fail(e.message())
            }
        }
        let out = unpack(args[2], os.read_file(args[3]) or fail("cannot read"), cap, d)
        os.write_file(args[4], out) or fail("cannot write")
    } else if mode == "stream" && args.len() == 5 {
        stream(args[2], os.open(args[3]) or fail("cannot open"), os.create(args[4]) or fail("cannot create"))
    } else if (mode == "pack" || mode == "packs") && args.len() == 6 {
        let format = args[2].copy()
        let level = strings.parse_int(args[3]) or 3
        let data = os.read_file(args[4]) or fail("cannot read")
        let out = os.create(args[5]) or fail("cannot create")
        if mode == "pack" {
            let packed = if format == "zstd" { zstd.compress(data, level) } else if format == "lz4" { lz4.compress_with(data, lz4_options(level)) } else { fail(f"unknown format {format}") }
            out.write(packed) or fail("cannot write")
        } else if format == "zstd" {
            mut w = zstd.writer(out, level)
            feed(&w, data)
            w.close() or fail("cannot write")
        } else if format == "lz4" {
            mut w = lz4.writer_with(out, lz4_options(level))
            feed(&w, data)
            w.close() or fail("cannot write")
        } else {
            fail(f"unknown format {format}")
        }
    } else if mode == "detect" {
        mut f = os.open(args[2]) or fail("cannot open")
        mut head = strbuf()
        while head.len() < 512 {
            let piece = f.read(512 - head.len()) or fail("cannot read")
            if piece.len() == 0 { break }
            head.push(piece)
        }
        print(archive.detect(head.into_string()).name())
    } else if mode == "tar-list" {
        tar_list(args[2])
    } else if mode == "tar-create" && args.len() == 4 {
        mut w = tar.writer(os.create(args[2]) or fail("cannot create"))
        mut o = tar.create_options()
        o.mtime = None
        match tar.create(&w, args[3], o) {
            Ok(n)  => print(f"{n} members")
            Err(e) => fail(e.message())
        }
        if let Err(e) = w.close() { fail(e.message()) }
    } else if mode == "tar-extract" && args.len() >= 4 {
        mut r = tar.reader(os.open(args[2]) or fail("cannot open"))
        mut o = tar.options()
        o.umask = 0
        if args.len() > 4 { o.max_bytes = size(strings.parse_int(args[4]) or 0) }
        match tar.extract(&r, args[3], o) {
            Ok(rep) => {
                print(f"{rep.entries} written, {rep.bytes} bytes")
                for f in rep.failed { print(f"{f.name}: {f.why}") }
            }
            Err(e)  => fail(e.message())
        }
    } else if mode == "zip-list" {
        zip_list(args[2])
    } else if mode == "zip-create" && args.len() >= 4 {
        mut w = zip.writer(os.create(args[2]) or fail("cannot create"))
        zip_tree(&w, args[3], "", args.len() > 4)
        if let Err(e) = w.close() { fail(e.message()) }
    } else if mode == "zip-extract" && args.len() >= 4 {
        let a = match zip.open(args[2]) {
            Ok(a)  => a
            Err(e) => fail(e.message())
        }
        mut o = zip.options()
        o.umask = 0
        if args.len() > 4 { o.max_bytes = size(strings.parse_int(args[4]) or 0) }
        match zip.extract(a, args[3], o) {
            Ok(rep) => {
                print(f"{rep.entries} written, {rep.bytes} bytes")
                for f in rep.failed { print(f"{f.name}: {f.why}") }
            }
            Err(e)  => fail(e.message())
        }
    } else {
        fail("usage: see the head of archive.aj")
    }
}
