// tar archives, read and written as streams: a Reader over any
// io.Reader yields each member's Header and then its bytes, a Writer
// over any io.Writer takes them, and extract and create move a whole
// tree between an archive and a directory.
//
//   var r = tar.reader(file)
//   while let Some(h) = r.next()? { let data = io.read_all(&r)? }
//   let report = tar.extract(&r, "dest", tar.options())?
//   tar.create(&w, "dir", tar.create_options())?
//
// Reading understands the old v7 format, POSIX ustar, PAX extended
// headers (long names, large sizes, times below the second, names in
// UTF-8, and the GNU.sparse keys), and GNU tar's own long-name and
// long-link members, base-256 numbers and sparse files, old style and
// PAX 0.0, 0.1 and 1.0. A sparse member reads as its logical content,
// holes as zeros. Writing produces ustar, with a PAX header in front of
// any member that ustar cannot describe.
//
// Compression is not this package's business: wrap the source in
// gzip.reader, zstd.reader and the like, which archive.detect chooses
// between.
//
// An archive is hostile input. No field of it sizes an allocation: a
// header is 512 bytes, a PAX or long-name member is refused beyond
// 1 MiB (meta_max), and a member's bytes are handed on in pieces of at
// most what read asks for, so a Reader holds about 1 MiB at the worst
// whatever the archive says. Every malformed archive is an Error value
// that names the byte offset of the header at fault.
//
// extract writes below its destination and nowhere else, under the
// rules of the archive package: no absolute name, no `..`, no member
// written through a symbolic link, whether the archive planted the
// link or it was there before. A member that breaks a rule, or that
// the system refuses, is listed in the Report and the rest goes on; a
// broken archive, a failing source, and the caps on entries and on
// bytes written (decompression bombs) end the extraction with an
// Error.
import "archive"
import "io"
import "os"
import "strings"

/// The largest PAX header, GNU long name or sparse map a Reader
/// accepts, in bytes: 1 MiB.
pub let meta_max: size = 1048576

let block: size = 512

/// Why an archive could not be read or written.
pub enum Error {
    /// The source or the sink failed.
    Io(io.Error)
    /// The header that starts at byte `at` of the archive is malformed.
    Header(at: size, why: string)
    /// The archive ends at byte `at`, inside a header or a member.
    Truncated(at: size)
    /// A cap was passed: meta_max, or one of extract's.
    Limit(why: string)
    /// A header that cannot be written, or a Writer used out of order.
    Entry(why: string)
}

/// The error as one line starting with "tar: ".
pub fn (e: Error) message() -> string {
    return match e {
        Io(inner)       => f"tar: {inner.message()}"
        Header(at, why) => f"tar: bad header at byte {at}: {why}"
        Truncated(at)   => f"tar: the archive ends early, at byte {at}"
        Limit(why)      => f"tar: {why}"
        Entry(why)      => f"tar: {why}"
    }
}

/// What a member is.
pub enum Kind {
    /// A regular file.
    File
    /// A directory.
    Dir
    /// A symbolic link; Header.link is what it holds.
    Symlink
    /// A hard link to the earlier member named by Header.link.
    Hardlink
    /// A character device.
    Char
    /// A block device.
    Block
    /// A named pipe.
    Fifo
    /// Anything else; Header.typeflag says what the archive calls it.
    Other
}

/// One member as its header describes it.
pub struct Header {
    /// The member's name, as the archive spells it; a directory's
    /// usually ends in a slash.
    pub name: string
    /// The target of a symbolic link, or the name of the member a
    /// hard link refers to; empty for the rest.
    pub link: string
    /// What the member is.
    pub kind: Kind
    /// The type byte of the header: '0' a file, '5' a directory and so
    /// on. A Writer reads it only for Kind.Other.
    pub typeflag: u8
    /// Permission bits, with setuid, setgid and sticky.
    pub mode: int
    /// The owner's numeric id.
    pub uid: int
    /// The group's numeric id.
    pub gid: int
    /// The owner's name; empty for none.
    pub uname: string
    /// The group's name; empty for none.
    pub gname: string
    /// The length of the member's bytes; for a sparse member, of its
    /// logical content.
    pub size: size
    /// Last modification, in seconds since the Unix epoch.
    pub mtime: int
    /// The nanoseconds beyond mtime, 0 to 999999999.
    pub mtime_nanos: int
    /// The major number of a device.
    pub dev_major: int
    /// The minor number of a device.
    pub dev_minor: int
    /// The PAX records the fields above do not hold, in the archive's
    /// order: atime, ctime, SCHILY.xattr.* and whatever else was
    /// written. A Writer writes them out, sorted by key.
    pub pax: List[(string, string)]
}

/// A header for a regular file of the given size, mode 0644, owned by
/// 0:0 and last modified at the epoch.
pub fn file(name: string, size: size) -> Header {
    return Header{ name: name.copy(), link: "", kind: Kind.File, typeflag: '0', mode: 0o644, uid: 0, gid: 0, uname: "", gname: "", size: size, mtime: 0, mtime_nanos: 0, dev_major: 0, dev_minor: 0, pax: List[(string, string)]() }
}

/// A header for a directory, mode 0755.
pub fn dir(name: string) -> Header {
    var h = file(name, 0)
    h.kind = Kind.Dir
    h.typeflag = '5'
    h.mode = 0o755
    return h
}

/// A header for a symbolic link holding target, mode 0777.
pub fn symlink(name: string, target: string) -> Header {
    var h = file(name, 0)
    h.kind = Kind.Symlink
    h.typeflag = '2'
    h.mode = 0o777
    h.link = target.copy()
    return h
}

/// A header for a hard link to the member called target.
pub fn hardlink(name: string, target: string) -> Header {
    var h = file(name, 0)
    h.kind = Kind.Hardlink
    h.typeflag = '1'
    h.link = target.copy()
    return h
}

fn kind_of(flag: u8) -> Kind {
    return match flag {
        0 | '0' | '7' | 'S' => Kind.File
        '1'                 => Kind.Hardlink
        '2'                 => Kind.Symlink
        '3'                 => Kind.Char
        '4'                 => Kind.Block
        '5'                 => Kind.Dir
        '6'                 => Kind.Fifo
        _                   => Kind.Other
    }
}

fn flag_of(h: Header) -> u8 {
    return match h.kind {
        File     => '0'
        Hardlink => '1'
        Symlink  => '2'
        Char     => '3'
        Block    => '4'
        Dir      => '5'
        Fifo     => '6'
        Other    => h.typeflag
    }
}

// text is a header field up to its first NUL.
fn text(h: string, at: size, width: size) -> string {
    var end = at
    while end < at + width && h[end] != 0 { end += 1 }
    return h[at..end].copy()
}

// number reads a numeric field: octal digits between spaces and NULs,
// or GNU's base-256 when the first byte has its high bit set.
fn number(h: string, at: size, width: size, start: size) -> Result[int, Error] {
    if h[at] & 0x80 != 0 {
        // Two's complement, big-endian; 0xFF in front means negative.
        let negative = h[at] & 0x40 != 0
        var acc: u64 = 0
        for i in 0..width {
            var b = h[at + i]
            if negative { b = ~b }
            if i == 0 { b &= 0x7F }
            if acc >> 55 != 0 { return Err(Error.Header(at: start, why: f"the number at offset {at} does not fit in 64 bits")) }
            acc = acc << 8 | u64(b)
        }
        if negative { return Ok(-int(acc) - 1) }
        return Ok(int(acc))
    }
    var from = at
    var to = at + width
    while from < to && h[from] == ' ' { from += 1 }
    while to > from && (h[to - 1] == ' ' || h[to - 1] == 0) { to -= 1 }
    var v = 0
    for i in from..to {
        let c = h[i]
        if c < '0' || c > '7' { return Err(Error.Header(at: start, why: f"the field at offset {at} is not an octal number")) }
        // Twelve digits at most: 36 bits.
        v = v * 8 + int(c - '0')
    }
    return Ok(v)
}

// decimal reads an unsigned decimal number of at most 18 digits.
fn decimal(text: string) -> Option[size] {
    // A sign and zeros in front are what other tools accept too.
    var from: size = 0
    if text.len() > 0 && text[0] == '+' { from = 1 }
    while from + 1 < text.len() && text[from] == '0' { from += 1 }
    let s = text[from..]
    if s.len() == 0 || s.len() > 18 { return None }
    var v: size = 0
    for i in 0..s.len() {
        if s[i] < '0' || s[i] > '9' { return None }
        v = v * 10 + size(s[i] - '0')
    }
    return Some(v)
}

// pax_time reads "seconds.fraction", either part possibly absent and
// the whole possibly negative, as seconds and nanoseconds past them.
fn pax_time(s: string) -> Option[(int, int)] {
    var at: size = 0
    let negative = s.len() > 0 && s[0] == '-'
    if negative { at = 1 }
    var dot = at
    while dot < s.len() && s[dot] != '.' { dot += 1 }
    let secs = if dot == at { 0 } else { int(decimal(s[at..dot]) or return None) }
    var nanos = 0
    var digits = 0
    for i in dot + 1..s.len() {
        if s[i] < '0' || s[i] > '9' { return None }
        if digits < 9 {
            nanos = nanos * 10 + int(s[i] - '0')
            digits += 1
        }
    }
    if dot == at && digits == 0 { return None }
    while digits < 9 {
        nanos *= 10
        digits += 1
    }
    if !negative { return Some((secs, nanos)) }
    if nanos == 0 { return Some((-secs, 0)) }
    return Some((-secs - 1, 1000000000 - nanos))
}

// parse_pax appends the records of a PAX header: "LEN KEY=VALUE\n",
// LEN counting the whole record.
fn parse_pax(out: inout List[(string, string)], data: string, start: size) -> Result[(), Error] {
    var at: size = 0
    while at < data.len() {
        var sp = at
        while sp < data.len() && data[sp] != ' ' { sp += 1 }
        let len = decimal(data[at..sp]) or return Err(Error.Header(at: start, why: "a PAX record without a length"))
        if len < sp - at + 3 || len > data.len() - at || data[at + len - 1] != '\n' { return Err(Error.Header(at: start, why: "a PAX record with a wrong length")) }
        let rec = data[sp + 1..at + len - 1]
        let eq = strings.index(rec, "=") or return Err(Error.Header(at: start, why: "a PAX record without ="))
        if eq == 0 { return Err(Error.Header(at: start, why: "a PAX record without a key")) }
        // A NUL would cut a name short for whoever reads it next.
        let key = rec[..eq]
        let names = key == "path" || key == "linkpath" || key == "uname" || key == "gname"
        if has_nul(if names { rec[eq + 1..] } else { key }) { return Err(Error.Header(at: start, why: "a NUL byte in a PAX record")) }
        out.push((key.copy(), rec[eq + 1..].copy()))
        at += len
    }
    return Ok(())
}

fn all_zero(b: string) -> bool {
    for i in 0..b.len() {
        if b[i] != 0 { return false }
    }
    return true
}

// How much a Reader hands on at a time when it skips, and the longest
// run of zeros it makes for a hole in one read.
let piece: size = 65536

/// An archive read through an io.Reader, one member after another.
/// next() moves to the next member and returns its header; until the
/// following next(), the Reader is an io.Reader of that member's
/// bytes, ending where the member ends.
pub struct Reader[R: io.Reader] {
    src: R
    /// Bytes taken from the source so far.
    at: size
    /// Bytes of the member stored in the archive and not read yet.
    left: size
    /// Padding after them, up to the next block.
    pad: size
    /// For a sparse member, where its stored pieces lie in the logical
    /// content: (offset, length), in order.
    pieces: List[(size, size)]
    sparse: bool
    /// The read position in the logical content, its length, and the
    /// piece the position is in or before.
    logical: size
    real: size
    cur: size
    done: bool
    why: string
}

/// Reads a tar archive from r.
pub fn reader[R: io.Reader](r: own R) -> Reader[R] {
    return Reader[R]{ src: r, at: 0, left: 0, pad: 0, pieces: List[(size, size)](), sparse: false, logical: 0, real: 0, cur: 0, done: false, why: "" }
}

// take reads exactly n bytes, or fewer when the source ends first.
fn (r: inout Reader[R]) take(n: size) -> Result[string, Error] {
    if n == 0 { return Ok("") }
    let first = r.src.read(n)?
    r.at += first.len()
    if first.len() == n || first.len() == 0 { return Ok(first) }
    var sb = strbuf()
    sb.push(first)
    while sb.len() < n {
        let more = r.src.read(n - sb.len())?
        if more.len() == 0 { break }
        r.at += more.len()
        sb.push(more)
    }
    return Ok(sb.into_string())
}

// skip reads past n bytes.
fn (r: inout Reader[R]) skip(n: size) -> Result[(), Error] {
    var rest = n
    while rest > 0 {
        let got = r.take(if rest < piece { rest } else { piece })?
        if got.len() == 0 { return Err(Error.Truncated(at: r.at)) }
        rest -= got.len()
    }
    return Ok(())
}

// meta reads the body of a member that describes the next one, and
// its padding.
fn (r: inout Reader[R]) meta(n: size, start: size) -> Result[string, Error] {
    if n > meta_max { return Err(Error.Limit(why: f"the extended header at byte {start} is {n} bytes, over the limit of {meta_max}")) }
    let padded = (n + block - 1) / block * block
    let data = r.take(padded)?
    if data.len() < padded { return Err(Error.Truncated(at: r.at)) }
    return Ok(data[..n].copy())
}

// check_sum verifies the header's checksum, which old tars computed
// over signed bytes.
fn check_sum(b: string, start: size) -> Result[(), Error] {
    var unsigned = 0
    var signed = 0
    for i in 0..block {
        let c = if i >= 148 && i < 156 { ' ' } else { b[i] }
        unsigned += int(c)
        signed += if c >= 128 { int(c) - 256 } else { int(c) }
    }
    if b[148] & 0x80 != 0 { return Err(Error.Header(at: start, why: "the checksum is not an octal number")) }
    let want = match number(b, 148, 8, start) {
        Ok(v)  => v
        Err(_) => return Err(Error.Header(at: start, why: "the checksum is not an octal number"))
    }
    if want != unsigned && want != signed { return Err(Error.Header(at: start, why: "the checksum does not match")) }
    return Ok(())
}

// add_piece appends one piece of a sparse map after checking it lies
// behind the last one.
fn add_piece(pieces: inout List[(size, size)], off: size, len: size, start: size) -> Result[(), Error] {
    let end = size.checked_add(off, len) or return Err(Error.Header(at: start, why: "a sparse piece past the end of all files"))
    if let Some(last) = pieces.last() {
        if last.0 + last.1 > off { return Err(Error.Header(at: start, why: "sparse pieces out of order")) }
    }
    discard end
    pieces.push((off, len))
    return Ok(())
}

// old_sparse reads GNU's sparse map from the header block and the
// extension blocks behind it.
fn (r: inout Reader[R]) old_sparse(b: string, start: size) -> Result[(), Error] {
    var blk = b.copy()
    var at: size = 386
    var count: size = 4
    var more_at: size = 482
    loop {
        for i in 0..count {
            let p = at + 24 * i
            if blk[p] == 0 { break }
            let off = number(blk, p, 12, start)?
            let len = number(blk, p + 12, 12, start)?
            if off < 0 || len < 0 { return Err(Error.Header(at: start, why: "a negative number in the sparse map")) }
            add_piece(&r.pieces, size(off), size(len), start)?
        }
        if blk[more_at] == 0 { break }
        blk = r.take(block)?
        if blk.len() < block { return Err(Error.Truncated(at: r.at)) }
        at = 0
        count = 21
        more_at = 504
    }
    return Ok(())
}

// map_1_0 reads the sparse map PAX format 1.0 puts in front of the
// member's bytes: decimal numbers, one to a line, in whole blocks.
fn (r: inout Reader[R]) map_1_0(start: size) -> Result[(), Error] {
    var want: size = 1
    var have: size = 0
    var counted = false
    var num = strbuf()
    var off: size = 0
    var used: size = 0
    while have < want {
        if r.left < block { return Err(Error.Header(at: start, why: "the sparse map runs past the member")) }
        if used >= meta_max { return Err(Error.Limit(why: f"the sparse map at byte {start} passes the limit of {meta_max} bytes")) }
        let blk = r.take(block)?
        if blk.len() < block { return Err(Error.Truncated(at: r.at)) }
        r.left -= block
        used += block
        for i in 0..block {
            if have >= want { break }
            if blk[i] != '\n' {
                if num.len() > 18 { return Err(Error.Header(at: start, why: "a number in the sparse map is too long")) }
                num.push_byte(blk[i])
                continue
            }
            let v = decimal(num.into_string()) or return Err(Error.Header(at: start, why: "the sparse map is not decimal numbers"))
            num = strbuf()
            if !counted {
                counted = true
                // Each piece takes at least four bytes of the map.
                if v > meta_max / 4 { return Err(Error.Limit(why: f"the sparse map at byte {start} has {v} pieces")) }
                want = 2 * v
                continue
            }
            if have % 2 == 0 { off = v } else { add_piece(&r.pieces, off, v, start)? }
            have += 1
        }
    }
    return Ok(())
}

// finish_sparse checks a sparse map against the member: the pieces lie
// within the logical size and add up to what is stored.
fn (r: inout Reader[R]) finish_sparse(real: size, start: size) -> Result[(), Error] {
    var total: size = 0
    for p in r.pieces {
        if p.0 + p.1 > real { return Err(Error.Header(at: start, why: "a sparse piece past the end of the file")) }
        total += p.1
    }
    if total != r.left { return Err(Error.Header(at: start, why: "the sparse map does not add up to the stored size")) }
    r.sparse = true
    r.real = real
    r.logical = 0
    r.cur = 0
    return Ok(())
}

/// Moves to the next member, past whatever is unread of the current
/// one, and returns its header; None at the end of the archive.
pub fn (r: inout Reader[R]) next() -> Result[Option[Header], Error] {
    if r.done { return Ok(None) }
    r.skip(r.left)?
    r.left = 0
    r.skip(r.pad)?
    r.pad = 0
    r.sparse = false
    r.pieces.clear()
    var pax = List[(string, string)]()
    var long_name = ""
    var long_link = ""
    var has_name = false
    var has_link = false
    var pending = false
    loop {
        let start = r.at
        let b = r.take(block)?
        if b.len() == 0 {
            // Old archives end without the two blocks of zeros.
            if pending { return Err(Error.Truncated(at: r.at)) }
            r.done = true
            return Ok(None)
        }
        if b.len() < block { return Err(Error.Truncated(at: r.at)) }
        if all_zero(b) {
            let second = r.take(block)?
            if second.len() != 0 && !(second.len() == block && all_zero(second)) { return Err(Error.Header(at: start, why: "a block of zeros in the middle of the archive")) }
            r.done = true
            return Ok(None)
        }
        check_sum(b, start)?
        let flag = b[156]
        let stored = number(b, 124, 12, start)?
        if stored < 0 { return Err(Error.Header(at: start, why: "a negative size")) }
        if flag == 'x' || flag == 'g' {
            let data = r.meta(size(stored), start)?
            // A global header describes every member after it; its
            // records are checked and not applied.
            if flag == 'g' {
                var ignored = List[(string, string)]()
                parse_pax(&ignored, data, start)?
            } else {
                // Only the header nearest the member describes it.
                pax.clear()
                parse_pax(&pax, data, start)?
                pending = true
            }
            continue
        }
        if flag == 'L' || flag == 'K' {
            let data = r.meta(size(stored), start)?
            let name = text(data, 0, data.len())
            if flag == 'L' {
                long_name = name
                has_name = true
            } else {
                long_link = name
                has_link = true
            }
            pending = true
            continue
        }
        let gnu = b[257..265] == "ustar  \0"
        let ustar = b[257..262] == "ustar" && !gnu
        var h = file(text(b, 0, 100), size(stored))
        h.typeflag = flag
        h.kind = kind_of(flag)
        h.link = text(b, 157, 100)
        h.mode = number(b, 100, 8, start)? & 0o7777
        h.uid = number(b, 108, 8, start)?
        h.gid = number(b, 116, 8, start)?
        h.mtime = number(b, 136, 12, start)?
        if ustar || gnu {
            h.uname = text(b, 265, 32)
            h.gname = text(b, 297, 32)
            if h.kind == Kind.Char || h.kind == Kind.Block {
                h.dev_major = number(b, 329, 8, start)?
                h.dev_minor = number(b, 337, 8, start)?
            }
        }
        if ustar {
            // star keeps times in the last 24 bytes of the prefix.
            let prefix = text(b, 345, if b[508..512] == "tar\0" { 131 } else { 155 })
            if prefix.len() > 0 { h.name = prefix + "/" + h.name }
        } else if gnu && b[345] != 0 {
            // GNU tar keeps times where ustar keeps the prefix. Some
            // writers put the GNU magic on a header with a prefix:
            // what is there and is no number is one.
            if let Err(_) = number(b, 345, 12, start) {
                let prefix = text(b, 345, 155)
                if ascii(prefix) { h.name = prefix + "/" + h.name }
            }
        }
        if has_name { h.name = long_name.copy() }
        if has_link { h.link = long_link.copy() }
        r.left = size(stored)
        var real: Option[size] = None
        var sparse_name = false
        var map_1_0 = false
        var major = ""
        var minor = ""
        var off: size = 0
        if flag == 'S' {
            if !gnu { return Err(Error.Header(at: start, why: "a sparse member outside a GNU archive")) }
            let v = number(b, 483, 12, start)?
            if v < 0 { return Err(Error.Header(at: start, why: "a negative size")) }
            real = Some(size(v))
            r.old_sparse(b, start)?
        }
        for (k, v) in pax {
            if k == "path" {
                if !sparse_name { h.name = v.copy() }
            } else if k == "linkpath" {
                h.link = v.copy()
            } else if k == "size" {
                r.left = decimal(v) or return Err(Error.Header(at: start, why: "the PAX size is not a number"))
                h.size = r.left
            } else if k == "uid" {
                h.uid = int(decimal(v) or return Err(Error.Header(at: start, why: "the PAX uid is not a number")))
            } else if k == "gid" {
                h.gid = int(decimal(v) or return Err(Error.Header(at: start, why: "the PAX gid is not a number")))
            } else if k == "uname" {
                h.uname = v.copy()
            } else if k == "gname" {
                h.gname = v.copy()
            } else if k == "mtime" {
                let (secs, nanos) = pax_time(v) or return Err(Error.Header(at: start, why: "the PAX mtime is not a time"))
                h.mtime = secs
                h.mtime_nanos = nanos
            } else if k == "GNU.sparse.name" {
                h.name = v.copy()
                sparse_name = true
            } else if k == "GNU.sparse.major" {
                major = v.copy()
            } else if k == "GNU.sparse.minor" {
                minor = v.copy()
            } else if k == "GNU.sparse.size" || k == "GNU.sparse.realsize" {
                real = Some(decimal(v) or return Err(Error.Header(at: start, why: "the sparse size is not a number")))
            } else if k == "GNU.sparse.offset" {
                off = decimal(v) or return Err(Error.Header(at: start, why: "a sparse offset is not a number"))
            } else if k == "GNU.sparse.numbytes" {
                let len = decimal(v) or return Err(Error.Header(at: start, why: "a sparse length is not a number"))
                add_piece(&r.pieces, off, len, start)?
            } else if k == "GNU.sparse.map" {
                let nums = strings.split(v, ",")
                if nums.len() % 2 != 0 { return Err(Error.Header(at: start, why: "a sparse map with an odd count")) }
                var i: size = 0
                while i + 1 < nums.len() {
                    let o = decimal(nums[i]) or return Err(Error.Header(at: start, why: "the sparse map is not decimal numbers"))
                    let l = decimal(nums[i + 1]) or return Err(Error.Header(at: start, why: "the sparse map is not decimal numbers"))
                    add_piece(&r.pieces, o, l, start)?
                    i += 2
                }
            } else if k == "GNU.sparse.numblocks" {
                // Implied by the records that follow.
            } else {
                h.pax.push((k.copy(), v.copy()))
            }
        }
        if major == "1" && minor == "0" { map_1_0 = true }
        // The members without bytes of their own: a size there is
        // either zero or, in old archives, a leftover.
        if h.kind != Kind.File && h.kind != Kind.Other {
            r.left = 0
            h.size = 0
        }
        r.pad = (block - r.left % block) % block
        if map_1_0 { r.map_1_0(start)? }
        if let Some(n) = real {
            if h.kind != Kind.File { return Err(Error.Header(at: start, why: "a sparse member that is not a file")) }
            r.finish_sparse(n, start)?
            h.size = n
        } else if r.pieces.len() > 0 {
            return Err(Error.Header(at: start, why: "a sparse map without the size of the file"))
        }
        if flag == 0 && h.name.len() > 0 && strings.ends_with(h.name, "/") {
            // v7 has no directory type: a name with a slash is one.
            h.kind = Kind.Dir
        }
        return Ok(Some(h))
    }
}

/// Up to max bytes of the current member, and an empty string at its
/// end. A max of 0 reads nothing and returns "" at once (io.Reader).
pub fn (r: inout Reader[R]) read_some(max: size) -> Result[string, Error] {
    if max == 0 { return Ok("") }
    if !r.sparse {
        if r.left == 0 { return Ok("") }
        let got = r.take(if max < r.left { max } else { r.left })?
        if got.len() == 0 { return Err(Error.Truncated(at: r.at)) }
        r.left -= got.len()
        return Ok(got)
    }
    if r.logical >= r.real { return Ok("") }
    while r.cur < r.pieces.len() && r.pieces[r.cur].0 + r.pieces[r.cur].1 <= r.logical { r.cur += 1 }
    var until = r.real
    if r.cur < r.pieces.len() {
        let (off, len) = r.pieces[r.cur]
        if r.logical >= off {
            let rest = off + len - r.logical
            let got = r.take(if max < rest { max } else { rest })?
            if got.len() == 0 { return Err(Error.Truncated(at: r.at)) }
            r.left -= got.len()
            r.logical += got.len()
            return Ok(got)
        }
        until = off
    }
    var n = until - r.logical
    if n > max { n = max }
    if n > piece { n = piece }
    r.logical += n
    return Ok(strings.repeat("\0", n))
}

/// read_some as the io.Reader interface spells it. Data that is not
/// what the format allows comes back as io.Error.Data with the reason,
/// which failure() has as well.
pub fn (r: inout Reader[R]) read(max: size) -> Result[string, io.Error] {
    return match r.read_some(max) {
        Ok(s)  => Ok(s)
        Err(e) => {
            r.why = e.message()
            match e {
                Io(inner) => Err(inner.copy())
                _         => Err(io.Error.Data(why: e.message()))
            }
        }
    }
}

/// Why the last read failed; empty when none has.
pub fn (r: Reader[R]) failure() -> string {
    return r.why.copy()
}

/// An archive written through an io.Writer: write_header for each
/// member, then exactly Header.size bytes through write, and close()
/// at the end. It is an io.Writer of the current member's bytes.
/// Dropping it closes it too, though a failure then is lost.
pub struct Writer[W: io.Writer] {
    dst: W
    /// Bytes the current member still expects, and its padding.
    left: size
    pad: size
    closed: bool
    why: string
    /// For each file with several names that add_tree has written,
    /// by device and inode, the member name it was written under.
    linked: Map[string, string]
}

/// Writes a tar archive to w.
pub fn writer[W: io.Writer](w: own W) -> Writer[W] {
    return Writer[W]{ dst: w, left: 0, pad: 0, closed: false, why: "", linked: Map[string, string]() }
}

fn put_str(b: inout [512]u8, at: size, s: string, width: size) {
    let n = if s.len() < width { s.len() } else { width }
    for i in 0..n { b[at + i] = s[i] }
}

// put_octal writes v as width-1 octal digits and a NUL.
fn put_octal(b: inout [512]u8, at: size, width: size, v: int) {
    var rest = v
    var i = width - 1
    while i > 0 {
        i -= 1
        b[at + i] = '0' + u8(rest % 8)
        rest /= 8
    }
}

fn ascii(s: string) -> bool {
    for i in 0..s.len() {
        if s[i] >= 128 { return false }
    }
    return true
}

fn has_nul(s: string) -> bool {
    for i in 0..s.len() {
        if s[i] == 0 { return true }
    }
    return false
}

// split_name fits a name into ustar's 155-byte prefix and 100-byte
// name, cutting at a slash; None when it does not fit.
fn split_name(name: string) -> Option[(string, string)] {
    if name.len() <= 100 { return Some(("", name.copy())) }
    if name.len() > 256 { return None }
    for i in 0..name.len() {
        if name[i] == '/' && i > 0 && i <= 155 && name.len() - i - 1 <= 100 && i + 1 < name.len() {
            return Some((name[..i].copy(), name[i + 1..].copy()))
        }
    }
    return None
}

// raw_block is one header block.
fn raw_block(h: Header, flag: u8, prefix: string, name: string, link: string, stored: size, mtime: int) -> string {
    var b = [512]u8{}
    put_str(&b, 0, name, 100)
    put_octal(&b, 100, 8, h.mode & 0o7777)
    put_octal(&b, 108, 8, if h.uid > 0o7777777 { 0 } else { h.uid })
    put_octal(&b, 116, 8, if h.gid > 0o7777777 { 0 } else { h.gid })
    put_octal(&b, 124, 12, if stored > 0o77777777777 { 0 } else { int(stored) })
    put_octal(&b, 136, 12, mtime)
    put_str(&b, 148, "        ", 8)
    b[156] = flag
    put_str(&b, 157, link, 100)
    put_str(&b, 257, "ustar\x0000", 8)
    put_str(&b, 265, h.uname, 32)
    put_str(&b, 297, h.gname, 32)
    if flag == '3' || flag == '4' {
        put_octal(&b, 329, 8, h.dev_major & 0o7777777)
        put_octal(&b, 337, 8, h.dev_minor & 0o7777777)
    }
    put_str(&b, 345, prefix, 155)
    var sum = 0
    for i in 0..block { sum += int(b[i]) }
    put_octal(&b, 148, 7, sum)
    b[155] = ' '
    var sb = strbuf()
    for i in 0..block { sb.push_byte(b[i]) }
    return sb.into_string()
}

// pax_record is "LEN KEY=VALUE\n", LEN counting itself.
fn pax_record(key: string, value: string) -> string {
    let body = key.len() + value.len() + 3
    var len = body + 1
    while f"{len}".len() + body != len { len = f"{len}".len() + body }
    return f"{len} {key}={value}\n"
}

fn pad_to_block(n: size) -> size {
    return (block - n % block) % block
}

/// Starts a member. Whatever ustar cannot hold goes into a PAX header
/// written in front: a name that does not split into 155 and 100
/// bytes, a link target over 100, a size of 8 GiB or more, an id over
/// 2097151, a time before the epoch or with nanoseconds, any of these
/// that is not ASCII, and the records in h.pax. Fails when the
/// previous member is still short of its bytes, when a name is empty
/// or holds a NUL, or a number is negative.
pub fn (w: inout Writer[W]) write_header(h: Header) -> Result[(), Error] {
    if w.closed { return Err(Error.Entry(why: "the archive is closed")) }
    if w.left > 0 { return Err(Error.Entry(why: f"the previous member is {w.left} bytes short")) }
    if h.name.len() == 0 { return Err(Error.Entry(why: "a member without a name")) }
    if has_nul(h.name) || has_nul(h.link) || has_nul(h.uname) || has_nul(h.gname) { return Err(Error.Entry(why: f"a NUL byte in a name of {h.name}")) }
    if h.uid < 0 || h.gid < 0 || h.mode < 0 || h.mtime_nanos < 0 || h.mtime_nanos > 999999999 || h.dev_major < 0 || h.dev_minor < 0 { return Err(Error.Entry(why: f"a number out of range in the header of {h.name}")) }
    let flag = flag_of(h)
    if flag == 'x' || flag == 'g' || flag == 'L' || flag == 'K' || flag == 'S' || flag == 0 { return Err(Error.Entry(why: f"{h.name}: a member type a Writer does not write")) }
    var name = h.name.copy()
    if h.kind == Kind.Dir && !strings.ends_with(name, "/") { name = name + "/" }
    let stored = if h.kind == Kind.File || h.kind == Kind.Other { h.size } else { 0 }
    var records = List[(string, string)]()
    for (k, v) in h.pax {
        if k.len() == 0 || has_nul(k) || strings.contains(k, "=") { return Err(Error.Entry(why: f"{h.name}: a PAX key that cannot be written")) }
        if k == "path" || k == "linkpath" || k == "size" || k == "uid" || k == "gid" || k == "uname" || k == "gname" || k == "mtime" || strings.starts_with(k, "GNU.sparse.") { continue }
        records.push((k.copy(), v.copy()))
    }
    var prefix = ""
    var short = name[..if name.len() < 100 { name.len() } else { 100 }].copy()
    match split_name(name) {
        Some((p, n)) => {
            if ascii(name) {
                prefix = p
                short = n
            } else {
                records.push(("path", name.copy()))
            }
        }
        None         => records.push(("path", name.copy()))
    }
    if h.link.len() > 100 || !ascii(h.link) { records.push(("linkpath", h.link.copy())) }
    if stored > 0o77777777777 { records.push(("size", f"{stored}")) }
    if h.uid > 0o7777777 { records.push(("uid", f"{h.uid}")) }
    if h.gid > 0o7777777 { records.push(("gid", f"{h.gid}")) }
    if h.uname.len() > 32 || !ascii(h.uname) { records.push(("uname", h.uname.copy())) }
    if h.gname.len() > 32 || !ascii(h.gname) { records.push(("gname", h.gname.copy())) }
    var mtime = h.mtime
    if h.mtime < 0 || h.mtime > 0o77777777777 || h.mtime_nanos != 0 {
        var value = strbuf()
        // Seconds and nanoseconds past them, so -1.5 is -2 and a half.
        if h.mtime < 0 && h.mtime_nanos != 0 {
            value.push(f"-{-(h.mtime + 1)}.{1000000000 - h.mtime_nanos:09}")
        } else if h.mtime_nanos != 0 {
            value.push(f"{h.mtime}.{h.mtime_nanos:09}")
        } else {
            value.push(f"{h.mtime}")
        }
        var s = value.into_string()
        if h.mtime_nanos != 0 { s = strings.trim_right(s, "0") }
        records.push(("mtime", s))
        if h.mtime < 0 || h.mtime > 0o77777777777 { mtime = 0 }
    }
    var out = strbuf()
    if records.len() > 0 {
        records.sort(fn(a, b) { return a.0 < b.0 })
        var body = strbuf()
        for (k, v) in records { body.push(pax_record(k, v)) }
        if body.len() > meta_max { return Err(Error.Entry(why: f"{h.name}: the PAX header passes {meta_max} bytes")) }
        var base = strings.trim_right(name, "/")
        if let Some(i) = strings.last_index(base, "/") { base = base[i + 1..].copy() }
        if base.len() > 80 { base = base[..80].copy() }
        var x = file("PaxHeaders.0/" + (if ascii(base) { base } else { "member" }), body.len())
        x.kind = Kind.Other
        x.typeflag = 'x'
        out.push(raw_block(x, 'x', "", x.name, "", body.len(), 0))
        let n = body.len()
        out.push(body.into_string())
        out.push(strings.repeat("\0", pad_to_block(n)))
    }
    let link = h.link[..if h.link.len() < 100 { h.link.len() } else { 100 }]
    out.push(raw_block(h, flag, prefix, short, link, stored, mtime))
    w.dst.write(out.into_string())?
    w.left = stored
    w.pad = pad_to_block(stored)
    return Ok(())
}

/// Writes bytes of the current member; the padding follows its last
/// byte. More than the header announced is an error.
pub fn (w: inout Writer[W]) write_some(data: string) -> Result[(), Error] {
    if data.len() == 0 { return Ok(()) }
    if w.closed { return Err(Error.Entry(why: "the archive is closed")) }
    if data.len() > w.left { return Err(Error.Entry(why: f"{data.len() - w.left} bytes more than the header announced")) }
    w.dst.write(data)?
    w.left -= data.len()
    if w.left == 0 && w.pad > 0 {
        w.dst.write(strings.repeat("\0", w.pad))?
        w.pad = 0
    }
    return Ok(())
}

/// write_some as the io.Writer interface spells it; a misuse comes
/// back as io.Error.Data with the reason, which failure() has as well.
pub fn (w: inout Writer[W]) write(data: string) -> Result[(), io.Error] {
    return match w.write_some(data) {
        Ok(_)  => Ok(())
        Err(e) => {
            w.why = e.message()
            match e {
                Io(inner) => Err(inner.copy())
                _         => Err(io.Error.Data(why: e.message()))
            }
        }
    }
}

/// Why the last write failed; empty when none has.
pub fn (w: Writer[W]) failure() -> string {
    return w.why.copy()
}

/// The writer the archive goes to: how a program that built an
/// archive in memory reads it back.
pub fn (w: Writer[W]) sink() -> borrow W {
    return w.dst
}

/// Writes one whole member: the header, with its size set to the
/// length of data, and data.
pub fn (w: inout Writer[W]) add(h: Header, data: string) -> Result[(), Error] {
    var with_size = h.copy()
    with_size.size = data.len()
    w.write_header(with_size)?
    return w.write_some(data)
}

/// Ends the archive with its two blocks of zeros. Fails when the last
/// member is short of its bytes. Writes after it are refused.
pub fn (w: inout Writer[W]) close() -> Result[(), Error] {
    if w.closed { return Ok(()) }
    w.closed = true
    if w.left > 0 { return Err(Error.Entry(why: f"the last member is {w.left} bytes short")) }
    w.dst.write(strings.repeat("\0", 2 * block))?
    return Ok(())
}

/// Ends the archive, as close does, and gives back what it was written
/// to: a compressor in front of a file, which the caller then closes
/// itself and so learns whether its last bytes were written.
pub fn (w: own Writer[W]) into_inner() -> Result[W, Error] {
    var last = w
    last.close()?
    let Writer{ dst, left: _, pad: _, closed: _, why: _, linked: _ } = last
    return Ok(dst)
}

/// Runs when a Writer goes out of scope: closes it if close() was not
/// called, discarding any error.
pub fn (w: own Writer[W]) drop() {
    if w.closed { return }
    var last = w
    discard last.close()
}

/// What create records besides the tree itself.
pub struct CreateOptions {
    /// When set, every member's modification time, in Unix seconds;
    /// otherwise each file's own, to the nanosecond.
    pub mtime: Option[int]
    /// The owner's id of every member, unless owners is set.
    pub uid: int
    /// The group's id of every member, unless owners is set.
    pub gid: int
    /// The owner's name of every member; empty for none.
    pub uname: string
    /// The group's name of every member; empty for none.
    pub gname: string
    /// When set, each member records the numeric owner and group of
    /// its file, as stat reports them, instead of uid and gid.
    pub owners: bool
    /// When set, a file that has several names in the tree is written
    /// once, under the first of them, and each other name is a hard
    /// link member that refers to it, as tar does: extracting gives
    /// one file with those names again. Otherwise each name is a
    /// member with a copy of the content.
    pub hard_links: bool
}

/// Options that make the same tree give the same archive, byte for
/// byte, on any machine and for any user: a time of 0, ids of 0, no
/// names, and hard links recorded. Members are always written in the
/// order of their names.
pub fn create_options() -> CreateOptions {
    return CreateOptions{ mtime: Some(0), uid: 0, gid: 0, uname: "", gname: "", owners: false, hard_links: true }
}

fn (w: inout Writer[W]) add_path(p: string, name: string, o: CreateOptions) -> Result[size, Error] {
    let info = os.lstat(p)?
    var h = file(name, 0)
    h.mode = info.mode & 0o7777
    // A system without numeric owners (Windows) reports -1, which no
    // header can hold: the ids given stand in.
    h.uid = if o.owners && info.uid >= 0 { info.uid } else { o.uid }
    h.gid = if o.owners && info.gid >= 0 { info.gid } else { o.gid }
    h.uname = o.uname.copy()
    h.gname = o.gname.copy()
    match o.mtime {
        Some(t) => h.mtime = t
        None    => {
            h.mtime = info.modified / 1000000000
            h.mtime_nanos = info.modified % 1000000000
            if h.mtime_nanos < 0 {
                h.mtime -= 1
                h.mtime_nanos += 1000000000
            }
        }
    }
    if info.is_link {
        h.kind = Kind.Symlink
        h.link = os.read_link(p)?
        // The mode of a link means nothing and differs between systems.
        h.mode = 0o777
        w.write_header(h)?
        return Ok(1)
    }
    if info.is_dir {
        h.kind = Kind.Dir
        w.write_header(h)?
        var names = os.list_dir(p)?
        names.sort(fn(a, b) { return a < b })
        var count: size = 1
        for n in names {
            count += w.add_path(p + "/" + n, strings.trim_right(name, "/") + "/" + n, o)?
        }
        return Ok(count)
    }
    if !info.is_file { return Err(Error.Entry(why: f"{p} is not a file, a directory or a symbolic link")) }
    if o.hard_links && info.nlink > 1 {
        // Another name of a file already in the archive is a link to
        // the member that holds it.
        let key = f"{info.device}:{info.inode}"
        let first = (w.linked.get(key) or "").copy()
        if first.len() > 0 {
            h.kind = Kind.Hardlink
            h.link = first
            w.write_header(h)?
            return Ok(1)
        }
        w.linked.insert(key, name.copy())
    }
    h.size = info.size
    w.write_header(h)?
    var f = os.open(p)?
    defer f.close()
    var rest = info.size
    while rest > 0 {
        let chunk = f.read(if rest < piece { rest } else { piece })?
        if chunk.len() == 0 { return Err(Error.Entry(why: f"{p} shrank while it was read")) }
        w.write_some(chunk)?
        rest -= chunk.len()
    }
    return Ok(1)
}

/// Adds what is at path under the member name `name`: a file, a
/// symbolic link (stored as a link, never followed), or a directory
/// with everything below it, each directory's names in byte order. A
/// file that an earlier add_tree or create of this Writer wrote under
/// another name is a hard link to that member (CreateOptions).
/// Returns how many members were written. Anything else, a device or
/// a socket, is an error. A file that shrinks while it is read is an
/// error too, and leaves the archive unfinished.
pub fn (w: inout Writer[W]) add_tree(path: string, name: string, o: CreateOptions) -> Result[size, Error] {
    return w.add_path(strings.trim_right(path, "/"), name, o)
}

/// Archives everything below the directory dir, named relative to it,
/// and returns how many members were written. dir itself is not a
/// member. The archive is not closed.
pub fn create[W: io.Writer](w: inout Writer[W], dir: string, o: CreateOptions) -> Result[size, Error] {
    let root = strings.trim_right(dir, "/")
    var names = os.list_dir(root)?
    names.sort(fn(a, b) { return a < b })
    var count: size = 0
    for n in names { count += w.add_path(root + "/" + n, n, o)? }
    return Ok(count)
}

/// What extract is allowed to do.
pub struct Options {
    /// The most bytes of file content written in all before the
    /// extraction ends with Limit.
    pub max_bytes: size
    /// The most members read before it ends with Limit.
    pub max_entries: size
    /// Permission bits taken away from every mode, as a umask.
    pub umask: int
    /// Whether setuid, setgid and sticky bits are applied; they are
    /// dropped otherwise.
    pub keep_special: bool
    /// Whether modification times are restored.
    pub set_times: bool
    /// Whether each member is given to the numeric owner and group
    /// its header records. Only a privileged process may give files
    /// away: for any other the owner stays the one who extracts, and
    /// that is not a failure.
    pub preserve_owner: bool
    /// Whether each file is written beside its place, synced and
    /// renamed into it, so that a file being replaced is at every
    /// moment the old one or the new one whole (os.write_file_atomic),
    /// and the directories written to are synced at the end. It costs
    /// a sync for every file. Otherwise a file is written in place.
    pub atomic: bool
}

/// The defaults: at most 1 GiB and 1000000 members, a umask of 022,
/// no setuid, setgid or sticky bits, times restored, owners left
/// alone, files written in place.
pub fn options() -> Options {
    return Options{ max_bytes: 1073741824, max_entries: 1000000, umask: 0o022, keep_special: false, set_times: true, preserve_owner: false, atomic: false }
}

/// A member extract did not write, and why.
pub struct Failure {
    /// The member's name as the archive spells it.
    pub name: string
    /// Why it was not written.
    pub why: string
}

/// What an extraction did.
pub struct Report {
    /// Members written.
    pub entries: size
    /// Bytes of file content written.
    pub bytes: size
    /// Members refused or failed, in the archive's order.
    pub failed: List[Failure]
}

fn perm(mode: int, o: Options) -> int {
    return mode & (if o.keep_special { 0o7777 } else { 0o777 }) & ~o.umask
}

fn nanos_of(h: Header) -> int {
    // Times a 64-bit count of nanoseconds cannot hold become the epoch.
    if h.mtime > 9000000000 || h.mtime < -9000000000 { return 0 }
    return h.mtime * 1000000000 + h.mtime_nanos
}

// place writes one member; the string is why it was not written, or
// empty.
fn place[R: io.Reader](r: inout Reader[R], dest: string, h: Header, o: Options, rep: inout Report, dirs: inout List[(string, int, int)], touched: inout Set[string]) -> Result[string, Error] {
    let rel = match archive.check_name(h.name) {
        Ok(p)    => p
        Err(why) => return Ok(why)
    }
    if h.kind == Kind.Char || h.kind == Kind.Block { return Ok("a device is not created") }
    if h.kind == Kind.Fifo { return Ok("a named pipe is not created") }
    if h.kind == Kind.Other { return Ok(f"a member of unknown type {h.typeflag}") }
    if h.kind == Kind.Dir && rel.len() == 0 { return Ok("") }
    if rel.len() == 0 { return Ok("a name that is the destination itself") }
    let target = match archive.prepare(dest, rel) {
        Ok(p)    => p
        Err(why) => return Ok(why)
    }
    // A file written atomically replaces what is there by its rename;
    // anything else has its place cleared first.
    let swap = o.atomic && (h.kind == Kind.File || h.kind == Kind.Other)
    if let Err(why) = (if swap { archive.settle_replace(target) } else { archive.settle(target, h.kind == Kind.Dir) }) { return Ok(why) }
    let when = nanos_of(h)
    match h.kind {
        Dir      => {
            if !os.exists(target) {
                if let Err(e) = os.mkdir(target) { return Ok(f"cannot make the directory: {e.message()}") }
            }
            if o.preserve_owner {
                if let Err(why) = archive.give(target, h.uid, h.gid) { return Ok(why) }
            }
            dirs.push((target, perm(h.mode, o), when))
        }
        Symlink  => {
            if h.link.len() == 0 { return Ok("a symbolic link to nothing") }
            if let Err(e) = os.symlink(h.link, target) { return Ok(f"cannot make the link: {e.message()}") }
            if o.preserve_owner {
                if let Err(why) = archive.give(target, h.uid, h.gid) { return Ok(why) }
            }
            // Not every system can set the time of a link itself.
            if o.set_times { discard os.set_modified(target, when) }
        }
        Hardlink => {
            let from_rel = match archive.check_name(h.link) {
                Ok(p)    => p
                Err(why) => return Ok(f"the link target has {why}")
            }
            let from = match archive.prepare(dest, from_rel) {
                Ok(p)    => p
                Err(why) => return Ok(f"the link target: {why}")
            }
            match os.lstat(from) {
                Ok(info) => {
                    if !info.is_file { return Ok("the link target is not a regular file") }
                }
                Err(_)   => return Ok("the link target is not in the archive before the link")
            }
            if let Err(e) = os.hard_link(from, target) { return Ok(f"cannot make the link: {e.message()}") }
        }
        _        => {
            if h.size > o.max_bytes - rep.bytes { return Err(Error.Limit(why: f"{h.name} would take the extraction past {o.max_bytes} bytes")) }
            let (f, at) = match archive.begin_file(target, o.atomic) {
                Ok(pair) => pair
                Err(e)   => return Ok(f"cannot create the file: {e.message()}")
            }
            loop {
                let chunk = match r.read_some(piece) {
                    Ok(c)  => c
                    Err(e) => {
                        f.close()
                        if o.atomic { discard os.remove(at) }
                        return Err(e)
                    }
                }
                if chunk.len() == 0 { break }
                rep.bytes += chunk.len()
                if let Err(e) = f.write(chunk) {
                    f.close()
                    if o.atomic { discard os.remove(at) }
                    return Ok(f"cannot write the file: {e.message()}")
                }
            }
            // Owner, mode and time on the file as written, then the
            // rename when there is one: the member never appears
            // under its name half described. The owner first, since
            // giving a file away clears its setuid bits.
            var why = ""
            if o.preserve_owner {
                if let Err(w) = archive.give(at, h.uid, h.gid) { why = w }
            }
            if why.len() == 0 {
                if let Err(e) = os.chmod(at, perm(h.mode, o)) { why = f"cannot set the mode: {e.message()}" }
            }
            if why.len() == 0 && o.set_times {
                if let Err(e) = os.set_modified(at, when) { why = f"cannot set the time: {e.message()}" }
            }
            if why.len() > 0 {
                f.close()
                if o.atomic { discard os.remove(at) }
                return Ok(why)
            }
            if let Err(e) = archive.finish_file(f, at, target, o.atomic) { return Ok(f"cannot put the file in place: {e.message()}") }
            if o.atomic { discard touched.insert(parent_of(target)) }
        }
    }
    return Ok("")
}

// The directory part of a path.
fn parent_of(path: string) -> string {
    return match strings.last_index(path, "/") {
        Some(i) => if i == 0 { "/" } else { path[..i].copy() }
        None    => "."
    }
}

/// Extracts the rest of the archive below dest, which is made if it
/// is missing. Regular files, directories, symbolic links and hard
/// links are written; a symbolic link is stored as written and never
/// followed. A later member replaces an earlier one of the same name,
/// except that a file does not replace a directory nor a directory a
/// file. Modes are applied less o.umask, directories' modes and times
/// last so that a read-only directory can be filled. Owners are
/// restored and files are replaced atomically only when the options
/// ask (preserve_owner, atomic).
///
/// A member that is refused (the rules are the archive package's), is
/// of a kind that is not created (devices, pipes), or fails in the
/// file system, is listed in the Report with the reason, and the
/// extraction goes on. It ends with an Error when the archive is
/// malformed or its source fails, when it holds more than
/// o.max_entries members, or when its files pass o.max_bytes; what
/// was written before stays.
pub fn extract[R: io.Reader](r: inout Reader[R], dest: string, o: Options) -> Result[Report, Error] {
    os.mkdir_all(dest)?
    var rep = Report{ entries: 0, bytes: 0, failed: List[Failure]() }
    var dirs = List[(string, int, int)]()
    var touched = Set[string]()
    var seen: size = 0
    while let Some(h) = r.next()? {
        seen += 1
        if seen > o.max_entries { return Err(Error.Limit(why: f"the archive has more than {o.max_entries} members")) }
        let why = place(&r, dest, h, o, &rep, &dirs, &touched)?
        if why.len() == 0 {
            rep.entries += 1
        } else {
            rep.failed.push(Failure{ name: h.name.copy(), why: why })
        }
    }
    while let Some((d, mode, when)) = dirs.pop() {
        if let Err(e) = os.chmod(d, mode) {
            rep.failed.push(Failure{ name: d.copy(), why: f"cannot set the mode: {e.message()}" })
            continue
        }
        if o.set_times { discard os.set_modified(d, when) }
    }
    // The renames of an atomic extraction are durable once their
    // directories are.
    for d in touched.items() { discard os.sync_dir(d) }
    return Ok(rep)
}
