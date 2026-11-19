import "os"
import "strings"

fn why(name: string) -> string {
    return match check_name(name) {
        Ok(rel) => f"ok {rel}"
        Err(e)  => e
    }
}

fn at(r: Result[string, string]) -> string {
    return match r {
        Ok(p)  => p.copy()
        Err(e) => e.copy()
    }
}

fn done(r: Result[(), string]) -> string {
    return match r {
        Ok(_)  => ""
        Err(e) => e.copy()
    }
}

@test fn detects_formats() {
    assert(detect("\x1f\x8b\x08\x00") == Format.Gzip, "gzip")
    assert(detect("\x28\xb5\x2f\xfd\x04") == Format.Zstd, "zstd")
    assert(detect("\x5e\x2a\x4d\x18\x00") == Format.Zstd, "a skippable frame")
    assert(detect("\x04\x22\x4d\x18\x64") == Format.Lz4, "lz4")
    assert(detect("\x02\x21\x4c\x18\x64") == Format.Lz4, "legacy lz4")
    assert(detect("\xfd7zXZ\x00\x00\x04") == Format.Xz, "xz")
    assert(detect("BZh91AY&SY") == Format.Bzip2, "bzip2")
    assert(detect("BZh0") == Format.Unknown, "bzip2 has no level 0")
    assert(detect("PK\x03\x04\x14") == Format.Zip, "zip")
    assert(detect("PK\x05\x06\x00") == Format.Zip, "an empty zip")
    assert(detect("\x78\x9c\x03\x00") == Format.Zlib, "zlib")
    assert(detect("\x5d\x00\x00\x80\x00\xff\xff\xff\xff\xff\xff\xff\xff\x00") == Format.Lzma, "lzma")
    assert(detect("") == Format.Unknown && detect("hello, world") == Format.Unknown, "nothing")
    assert(Format.Zstd.name() == "zstd" && Format.Unknown.name() == "unknown", "names")
}

@test fn detects_tar_by_checksum() {
    // A v7 header: a name, a size of zero, and the checksum.
    var block = strbuf()
    block.push("hello.txt")
    block.push(strings.repeat("\0", 139))
    block.push("        ")
    block.push(strings.repeat("\0", 356))
    let blank = block.into_string()
    var sum: u32 = 0
    for i in 0..blank.len() { sum += u32(blank[i]) }
    let good = blank[..148] + f"{sum:06o}\0 " + blank[156..]
    assert(good.len() == 512 && detect(good) == Format.Tar, "a header whose checksum holds")
    assert(detect(blank) == Format.Unknown, "one whose checksum does not")
    assert(detect(good[..300]) == Format.Unknown, "too short to say")
}

@test fn checks_names() {
    assert(why("a/b.txt") == "ok a/b.txt", why("a/b.txt"))
    assert(why("./a//b/./c/") == "ok a/b/c", why("./a//b/./c/"))
    assert(why("./") == "ok ", "the destination itself")
    assert(why("") == "an empty name", "empty")
    assert(why("/etc/passwd") == "an absolute name", "absolute")
    assert(why("../x") == "a .. element in the name", "leading ..")
    assert(why("a/../../x") == "a .. element in the name", "inner ..")
    assert(why("a/..") == "a .. element in the name", "trailing ..")
    assert(why("a..b/..c/d..") == "ok a..b/..c/d..", "dots that are not ..")
    assert(why("..\\x") == "a backslash in the name", "Windows ..")
    assert(why("C:x") == "a name with a drive letter", "a drive letter")
    assert(why("a\0b") == "a NUL byte in the name", "NUL")
}

@test fn prepares_and_settles() -> Result[(), Error] {
    let dir = f"{os.temp_dir()}/aljuna-archive-test-{os.pid()}"
    os.remove_all(dir)?
    os.mkdir_all(dir + "/dest")?
    os.mkdir_all(dir + "/outside")?
    let dest = dir + "/dest"
    assert(at(prepare(dest, "a/b/c.txt")) == dest + "/a/b/c.txt", "the path")
    assert(os.is_dir(dest + "/a/b") && !os.exists(dest + "/a/b/c.txt"), "parents made, not the member")
    assert(at(prepare(dest, "")) == dest, "the destination itself")
    os.symlink("../outside", dest + "/door")?
    assert(at(prepare(dest, "door/x")) == "the path leads through the symbolic link door", "a link on the way")
    assert(at(prepare(dest, "door")) == dest + "/door", "the last element is not examined")
    os.write_file(dest + "/file", "x")?
    assert(at(prepare(dest, "file/x")) == "file is not a directory", "a file on the way")
    assert(!os.exists(dir + "/outside/x"), "nothing made outside")

    assert(done(settle(dest + "/door", false)) == "", "a link is replaced")
    assert(!os.exists(dest + "/door") && !os.is_link(dest + "/door") && os.is_dir(dir + "/outside"), "the link is gone, its target is not")
    assert(done(settle(dest + "/file", false)) == "" && !os.exists(dest + "/file"), "a file is replaced")
    assert(done(settle(dest + "/a", false)) == "a directory is in its place", "a directory is not")
    assert(done(settle(dest + "/a", true)) == "", "a directory for a directory")
    os.symlink("../outside", dest + "/door")?
    assert(done(settle(dest + "/door", true)) == "a symbolic link is in the place of the directory", "a link for a directory")
    assert(done(settle(dest + "/nothing", true)) == "" && done(settle(dest + "/nothing", false)) == "", "nothing there")
    os.remove_all(dir)?
    return Ok(())
}
