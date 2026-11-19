// What the archive and compression packages share: telling a format
// from the first bytes of a file, and the rules under which a name
// from an archive may become a path on disk. tar and zip extract
// through the same three functions here, so the two refuse the same
// things.
//
//   let format = archive.detect(first_bytes)          // Gzip, Zstd, Tar, ...
//   let rel = archive.check_name(member_name)?        // "a/b", or why not
//   let target = archive.prepare(dest, rel)?          // parents made, no link followed
//
// detect wants the first 512 bytes to recognise a tar file and six
// for everything else; with fewer it answers from what it has.
//
// Extraction rules. A name is refused when it is empty, absolute,
// holds a NUL byte, has a `..` element, or is spelled the Windows way
// (a backslash or a drive letter), since such a name means one thing
// here and another there. On the way from the destination to the
// member every existing element is examined with lstat: a symbolic
// link is never followed, whoever made it, so an archive cannot plant
// a link and then write through it, and a file where a directory is
// needed is an error. The checks and the writes are separate system
// calls: a destination that another process rearranges during the
// extraction is not defended against.
//
// Nothing here allocates more than a few times the length of the name
// it is given.
import "io"
import "os"
import "strings"

/// The formats detect tells apart.
pub enum Format {
    /// Not one of the others, or too few bytes to say.
    Unknown
    /// A tar archive: a header block whose checksum holds.
    Tar
    /// A zip archive.
    Zip
    /// gzip (RFC 1952).
    Gzip
    /// zlib (RFC 1950).
    Zlib
    /// Zstandard (RFC 8878), or a skippable frame, which LZ4 shares.
    Zstd
    /// An LZ4 frame, current or legacy.
    Lz4
    /// The .xz container.
    Xz
    /// The older .lzma file, which has no magic number: the first
    /// thirteen bytes look like its header.
    Lzma
    /// bzip2.
    Bzip2
}

/// The format's usual name in lower case: "tar", "gzip", "zstd";
/// "unknown" for Unknown.
pub fn (f: Format) name() -> string {
    return match f {
        Unknown => "unknown"
        Tar     => "tar"
        Zip     => "zip"
        Gzip    => "gzip"
        Zlib    => "zlib"
        Zstd    => "zstd"
        Lz4     => "lz4"
        Xz      => "xz"
        Lzma    => "lzma"
        Bzip2   => "bzip2"
    }
}

fn starts(head: string, magic: string) -> bool {
    return strings.starts_with(head, magic)
}

// tar_block is whether the first 512 bytes are a tar header: the
// checksum field holds the sum of the block, counted with that field
// as spaces.
fn tar_block(head: string) -> bool {
    if head.len() < 512 { return false }
    var sum: u32 = 0
    for i in 0..size(512) {
        sum += if i >= 148 && i < 156 { 32 } else { u32(head[i]) }
    }
    var want: u32 = 0
    var digits = 0
    for i in 148..size(156) {
        let c = head[i]
        if c >= '0' && c <= '7' {
            want = want * 8 + u32(c - '0')
            digits += 1
        } else if c != ' ' && c != 0 {
            return false
        }
    }
    return digits > 0 && want == sum
}

/// The format of a file, from its first bytes. A tar file is told by
/// its checksum, which takes the first 512 bytes; everything else by
/// its first six. .lzma is a guess from the shape of its header and
/// is tried last.
pub fn detect(head: string) -> Format {
    let n = head.len()
    if starts(head, "\x1f\x8b") { return Format.Gzip }
    if starts(head, "\x28\xb5\x2f\xfd") { return Format.Zstd }
    if n >= 4 && head[0] & 0xF0 == 0x50 && head[1] == 0x2a && head[2] == 0x4d && head[3] == 0x18 { return Format.Zstd }
    if starts(head, "\x04\x22\x4d\x18") || starts(head, "\x02\x21\x4c\x18") { return Format.Lz4 }
    if starts(head, "\xfd7zXZ\x00") { return Format.Xz }
    if n >= 4 && starts(head, "BZh") && head[3] >= '1' && head[3] <= '9' { return Format.Bzip2 }
    if starts(head, "PK\x03\x04") || starts(head, "PK\x05\x06") || starts(head, "PK\x07\x08") { return Format.Zip }
    if tar_block(head) { return Format.Tar }
    if n >= 2 && head[0] & 0x0F == 8 && head[0] >> 4 <= 7 && (size(head[0]) * 256 + size(head[1])) % 31 == 0 { return Format.Zlib }
    if n >= 13 && head[0] < 225 && head[4] <= 0x40 {
        // The size is unknown (all ones) or below 256 GiB, and the
        // dictionary is not absurd: what xz itself accepts as .lzma.
        var unknown = true
        for i in 5..size(13) {
            if head[i] != 0xFF { unknown = false }
        }
        if unknown || (head[11] == 0 && head[12] == 0 && head[10] < 0x40) { return Format.Lzma }
    }
    return Format.Unknown
}

fn drive_letter(name: string) -> bool {
    if name.len() < 2 || name[1] != ':' { return false }
    let c = name[0]
    return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

/// Whether a member name may be extracted, and under which relative
/// path: the name with empty and `.` elements and trailing slashes
/// removed. The error says why not: an empty name, an absolute one, a
/// NUL byte, a `..` element, a backslash, or a drive letter. A name
/// that is only `.` or `./` is the destination itself and comes back
/// as "".
pub fn check_name(name: string) -> Result[string, string] {
    if name.len() == 0 { return Err("an empty name") }
    if name[0] == '/' { return Err("an absolute name") }
    if drive_letter(name) { return Err("a name with a drive letter") }
    for i in 0..name.len() {
        if name[i] == 0 { return Err("a NUL byte in the name") }
        if name[i] == '\\' { return Err("a backslash in the name") }
    }
    var out = strbuf()
    var at: size = 0
    while at <= name.len() {
        var end = at
        while end < name.len() && name[end] != '/' { end += 1 }
        let part = name[at..end]
        if part == ".." { return Err("a .. element in the name") }
        if part.len() > 0 && part != "." {
            if out.len() > 0 { out.push_byte('/') }
            out.push(part)
        }
        at = end + 1
    }
    return Ok(out.into_string())
}

/// The path of rel under dest, with every directory on the way there
/// made if it is missing (mode 0755 less the process umask). rel is a
/// path check_name returned. Fails, with the reason, when an element
/// on the way is a symbolic link or anything else that is not a
/// directory, or when a directory cannot be made. The last element
/// itself is not examined: settle does that.
pub fn prepare(dest: string, rel: string) -> Result[string, string] {
    var at = dest.copy()
    if rel.len() == 0 { return Ok(at) }
    var from: size = 0
    loop {
        var end = from
        while end < rel.len() && rel[end] != '/' { end += 1 }
        at = if at.len() == 0 { rel[from..end].copy() } else if strings.ends_with(at, "/") { at + rel[from..end] } else { at + "/" + rel[from..end] }
        if end >= rel.len() { return Ok(at) }
        match os.lstat(at) {
            Ok(info) => {
                if info.is_link { return Err(f"the path leads through the symbolic link {rel[..end]}") }
                if !info.is_dir { return Err(f"{rel[..end]} is not a directory") }
            }
            Err(_)   => {
                if let Err(e) = os.mkdir(at) { return Err(f"cannot make the directory {rel[..end]}: {e.message()}") }
            }
        }
        from = end + 1
    }
}

/// Makes the place at target ready for a member: for a directory
/// (want_dir), an existing directory is kept and anything else is an
/// error; for anything else, a symbolic link or a file already there
/// is removed, so the member takes its place and is never written
/// through a link, and a directory there is an error. Nothing there is
/// fine. The error says which.
pub fn settle(target: string, want_dir: bool) -> Result[(), string] {
    let info = match os.lstat(target) {
        Ok(i)  => i
        Err(_) => return Ok(())
    }
    if want_dir {
        if info.is_dir { return Ok(()) }
        if info.is_link { return Err("a symbolic link is in the place of the directory") }
        return Err("a file is in the place of the directory")
    }
    if info.is_dir { return Err("a directory is in its place") }
    return match os.remove(target) {
        Ok(_)  => Ok(())
        Err(e) => Err(f"cannot replace what is there: {e.message()}")
    }
}

/// settle for a file that will be renamed into place (begin_file with
/// atomic set): nothing is removed, since the rename replaces a file
/// or a symbolic link there in one step; a directory there is an
/// error.
pub fn settle_replace(target: string) -> Result[(), string] {
    return match os.lstat(target) {
        Ok(info) => if info.is_dir { Err("a directory is in its place") } else { Ok(()) }
        Err(_)   => Ok(())
    }
}

/// Starts a member's file and returns it with the path it is being
/// written at: target itself, created or truncated, or, when atomic
/// is set, a new temporary file beside target that finish_file renames
/// over it. Mode, owner and time are set on the path returned, before
/// finish_file.
pub fn begin_file(target: string, atomic: bool) -> Result[(os.File, string), io.Error] {
    if !atomic { return Ok((os.create(target)?, target.copy())) }
    var dir = "."
    var base = target.copy()
    match strings.last_index(target, "/") {
        Some(i) => {
            dir = if i == 0 { "/" } else { target[..i].copy() }
            base = target[i + 1..].copy()
        }
        None    => { }
    }
    return os.create_temp(dir, "." + base + ".*.tmp")
}

/// Ends a member's file. Written in place, it is closed. Written
/// beside its target (atomic), it is synced, closed and renamed over
/// the target, which until then is what it was and from then on is
/// the whole member; when that fails the temporary file is removed.
/// The directory is not synced here: sync_dir it once the extraction
/// is done.
pub fn finish_file(f: own os.File, written: string, target: string, atomic: bool) -> Result[(), io.Error] {
    if !atomic {
        f.close()
        return Ok(())
    }
    let synced = f.sync()
    f.close()
    let done = match synced {
        Ok(_)  => os.rename(written, target)
        Err(e) => Err(e.copy())
    }
    if let Err(_) = done { discard os.remove(written) }
    return done
}

/// Gives what is at path to a user and a group, as an archive records
/// them, without following a symbolic link. A process that is not
/// allowed to give files away leaves the owner as it is and that is
/// not an error: the answer of every archiver run by an ordinary
/// user. Any other failure is returned as text.
pub fn give(path: string, uid: int, gid: int) -> Result[(), string] {
    return match os.lchown(path, uid, gid) {
        Ok(_)           => Ok(())
        Err(Permission) => Ok(())
        Err(e)          => Err(f"cannot set the owner: {e.message()}")
    }
}
