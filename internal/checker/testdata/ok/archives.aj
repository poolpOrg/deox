// The archive packages: a tar archive made by GNU tar and a zip made by
// Info-ZIP are listed, each file with its mode, size and SHA-256, then
// written again by tar.Writer and zip.Writer and read back; and the
// names an archive may not extract to are refused. The listings are
// what Python's tarfile, zipfile and hashlib say of the same two
// archives, not this library's word for it.
import "archive"
import "gzip"
import "hex"
import "io"
import "sha256"
import "strings"
import "tar"
import "zip"

// t/ as `tar --format=pax --sort=name` wrote it, gzipped: a directory
// tree with a link and a name of 120 bytes; and the same tree by
// `zip -9 -r -y`.
let by_gnu_tar: string = "1f8b08000000000002ff2bd167a039300002735353300d04e834986d68626a64626e6e600212373430303362503065a003282d2e492c023aa5283fbf049f3a42f2431494e827ea955494d03cfecd4c0c70c7bf117afc1b1a18993328188cc63fcd41466a4e4ebe8e426251724666596a3117c3281851a0443f25b388c6750019e53fa8b8182dffe916ff497a499979342eff4d70c6bf0946fc1b9a9a988e96ff74018c4ccc2cac6cec1c9c5cdc3cbc7cfc028242c222a262e2129252d232b272f20a8a4aca2aaa6aea1a9a5ada3aba7afa068646c626a666e6169656d636b676f60e8e4ece2eae6eee1e9e5ede3ebe7efe018141c121a161e1119151d131b171f1098949c929a969e9199959d939b979f9058545c525a565e5159555d535b575f50d8d4dcd2dad6ded1d9d5ddd3dbd7dfd13264e9a3c65eab4e93366ce9a3d67eebcf90b162e5abc64e9b2e52b56ae5abd66edbaf51b366edabc65ebb6ed3b76eedabd67efbefd070e1e3a7ce4e8b1e3274e9e3a7de6ecb9f3172e5eba7ce5eab5eb376edeba7de7eebdfb0f1e3e7afce4e9b3e72f5ebe7afde6edbbf71f3e7efafce5ebb7ef3f7efefafde7efbfffa3e53f28ff179726d1b00e20bdfc373431361c2dffe91bff0189151ea98929a945c5fa79d40584ca7f234313d4f837363237366350a8a067fc8fd0fc6f6862a050905892618b480879030446fb1e039aff6917b184f2bf81317afe37013246db7ff400890a7989b9a90af965a9450a890a19a5792945a9290a499525a363012324ffa7e6169454d261fccf8494f69f21a8fd379affe911ff399979d97418ff31372725fecd8d0c18148c683f343ddaff1f05a360148c8251300a46c1281805a360148c825130220000a6be46ff00280000"
let by_info_zip: string = "504b03040a0000000000aab16e5700000000000000000000000002001c00742f555409000300f15365f303ff6a75780b000104000000000400000000504b03040a0000000000aab16e5700000000000000000000000006001c00742f6469722f555409000300f15365f303ff6a75780b000104000000000400000000504b03040a0002000000aab16e57738c052900010000000100000b001c00742f6469722f622e62696e555409000300f15365f303ff6a75780b000104000000000400000000000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e9fa0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebfc0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedfe0e1e2e3e4e5e6e7e8e9eaebecedeeeff0f1f2f3f4f5f6f7f8f9fafbfcfdfeff504b03040a0000000000aab16e570000000000000000000000000a001c00742f6469722f7375622f555409000300f15365f303ff6a75780b000104000000000400000000504b03040a0002000000aab16e57895f126a1c0000001c00000082001c00742f6469722f7375622f6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e555409000300f15365f303ff6a75780b00010400000000040000000061206e616d65206f76657220612068756e647265642062797465730a504b03040a0000000000aab16e5700000000000000000000000007001c00742f656d707479555409000300f1536500f1536575780b000104000000000400000000504b03040a0000000000aab16e57baf7ebc1050000000500000006001c00742f6c696e6b555409000300f15365f303ff6a75780b000104000000000400000000612e747874504b03040a0002000000aab16e5734ca15f7100000001000000007001c00742f612e747874555409000300f15365f303ff6a75780b00010400000000040000000068656c6c6f2c2061726368697665730a504b01021e030a0000000000aab16e57000000000000000000000000020018000000000000001000ed4100000000742f555405000300f1536575780b000104000000000400000000504b01021e030a0000000000aab16e57000000000000000000000000060018000000000000001000ed413c000000742f6469722f555405000300f1536575780b000104000000000400000000504b01021e030a0002000000aab16e57738c052900010000000100000b0018000000000000000000a4817c000000742f6469722f622e62696e555405000300f1536575780b000104000000000400000000504b01021e030a0000000000aab16e570000000000000000000000000a0018000000000000001000ed41c1010000742f6469722f7375622f555405000300f1536575780b000104000000000400000000504b01021e030a0002000000aab16e57895f126a1c0000001c000000820018000000000001000000a48105020000742f6469722f7375622f6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e6e555405000300f1536575780b000104000000000400000000504b01021e030a0000000000aab16e57000000000000000000000000070018000000000000000000a481dd020000742f656d707479555405000300f1536575780b000104000000000400000000504b01021e030a0000000000aab16e57baf7ebc10500000005000000060018000000000000000000ffa11e030000742f6c696e6b555405000300f1536575780b000104000000000400000000504b01021e030a0002000000aab16e5734ca15f71000000010000000070018000000000001000000a08163030000742f612e747874555405000300f1536575780b000104000000000400000000504b05060000000008000800e3020000b40300000000"

// Mem is where the archives written below go.
struct Mem {
    sb: strbuf
}

fn (m: inout Mem) write(data: string) -> Result[(), io.Error] {
    m.sb.push(data)
    return Ok(())
}

// Src reads a string as a file would be read.
struct Src {
    data: string
    pos: size
}

fn (s: inout Src) read(max: size) -> Result[string, io.Error] {
    var n = s.data.len() - s.pos
    if n > max { n = max }
    let out = s.data[s.pos..s.pos + n].copy()
    s.pos += n
    return Ok(out)
}

fn digest(data: string) -> string {
    return hex.encode(sha256.sum(data))
}

fn list_tar(data: string) -> Result[(), Error] {
    var r = tar.reader(Src{ data: data.copy(), pos: 0 })
    while let Some(h) = r.next().wrap("reading the archive")? {
        let name = strings.trim_right(h.name, "/")
        match h.kind {
            Dir     => print(f"tar dir {name}")
            Symlink => print(f"tar link {name} -> {h.link}")
            _       => {
                let content = io.read_all(&r).wrap("reading a member")?
                print(f"tar {h.mode:04o} {name} {h.size} {digest(content)}")
            }
        }
    }
    return Ok(())
}

fn list_zip(data: string) -> Result[(), Error] {
    let a = zip.read(data).wrap("reading the archive")?
    for i in 0..a.entries.len() {
        let e = a.entries[i]
        let content = a.read_entry(i).wrap("reading a member")?
        if e.is_symlink {
            print(f"zip link {e.name} -> {content}")
        } else if e.is_dir {
            print(f"zip dir {e.name}")
        } else {
            print(f"zip {e.mode:04o} {e.name} {e.size} {digest(content)}")
        }
    }
    return Ok(())
}

fn main() -> Result[(), Error] {
    let tarball = gzip.decompress(hex.decode(by_gnu_tar) or "").wrap("unpacking the fixture")?
    let zipped = hex.decode(by_info_zip) or ""
    list_tar(tarball)?
    list_zip(zipped)?
    print(f"{archive.detect(tarball).name()} {archive.detect(zipped).name()} {archive.detect(hex.decode(by_gnu_tar) or "").name()}")

    // The same members written here and read back: the listings are
    // the ones above, so they are not printed twice, only compared.
    var tw = tar.writer(Mem{ sb: strbuf() })
    var zw = zip.writer(Mem{ sb: strbuf() })
    var tr = tar.reader(Src{ data: tarball.copy(), pos: 0 })
    var files = 0
    while let Some(h) = tr.next().wrap("reading the archive")? {
        let content = io.read_all(&tr).wrap("reading a member")?
        tw.add(h, content).wrap("writing tar")?
        var m = zip.member(h.name)
        m.mode = h.mode
        m.modified = h.mtime
        match h.kind {
            Dir     => zw.add_dir(m).wrap("writing zip")?
            Symlink => zw.add_symlink(m, h.link).wrap("writing zip")?
            _       => {
                zw.add(m, content).wrap("writing zip")?
                files += 1
            }
        }
    }
    tw.close().wrap("closing tar")?
    zw.close().wrap("closing zip")?
    let again = tw.sink().sb.copy().into_string()
    var names = strbuf()
    var back = tar.reader(Src{ data: again.copy(), pos: 0 })
    while let Some(h) = back.next().wrap("reading what was written")? { names.push(f"{h.name} ") }
    let rezipped = zip.read(zw.sink().sb.copy().into_string()).wrap("reading what was written")?
    print(f"written and read back: {files} files; tar {again.len()} bytes in whole blocks: {again.len() % 512 == 0}; zip members: {rezipped.entries.len()}")
    print(strings.trim_space(names.into_string())[..40])

    // Names an archive must not be allowed to write to.
    for name in ["ok/file", "../escape", "/etc/passwd", "a/../../b", "C:\\x"] {
        match archive.check_name(name) {
            Ok(rel)  => print(f"{name}: extracted as {rel}")
            Err(why) => print(f"{name}: refused, {why}")
        }
    }
    return Ok(())
}
