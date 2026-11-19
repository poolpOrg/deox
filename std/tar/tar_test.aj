import "gzip"
import "hex"
import "io"
import "os"
import "strings"

// Archives made by GNU tar 1.35 (--format=gnu, pax, ustar, v7, with and
// without --sparse) and by Python's tarfile, gzipped and in hex.
let by_gnu_gnu: string = "1f8b08000000000002ffed9a4d72c220188659f7143940314042e8b207f012d190c6694c9c04a77aa49ea3172bd1e9a2dad1d211b4e67d36f8c3469f8f978f212626de611625e5307225d9ee3dcbc47edc43782a45aa144bed6bc699c838892409c0ba3779174524af17737d629e9d5696e4ee30f13c2f3fdebdfbcf5276c2bf3cf0cfa51d2206fffe7fbe299f1e08182b26aef2ae20d75dff3c395cff9c63fd07a1d275dd3e46f63f400a8c74fd0f1530311b73c5fdffb0ff4b041724e221c269f4fd5fbd685e03f4ff4ab9f867ccfa17fe4b13fee3ba6d5e68b1e8f4dcb4dd9636f952c71efc3b9dff526ee302e7bfabf9bf6c4d38fb17c344f8bf2dff7faf0977ff49a632f8bf7dffbfab0977ff76b684ff104ce249fc3cb51aa7fedac07dff9f7ef93e1ced76afbed5823dff67ccfa9f86f4dfb5edc936f3dcf758ff5e7a07f0fffd3be77f62cfffe8ffc793ff2a39ceff14f97f3ff98f3d01f98ffc47feff9cff899247f93ff847fedf73fee7b45cd49abe556daf779fd046eba2a7cbb6d3d4547943735aad9ba2d3059d6d8deee9e6c220fdc3e5bfd3f33f36ff19c7fd7f080aad57b8f91ff3faefd733cfbdb8fbfd1f6752a0ff0be75f2f5766ebd5bfdbf31f827389fc070000000000000000000000000000000000000000e01c9faacbc08b00500000"
let by_gnu_pax: string = "1f8b08000000000002ffed9c5d72da301845fdcc2a58404df4e9d77ec87b1fbb05078bc2949f8c1153b2a4aea31bab9c26536a531a3158d870cf0b3386193211f75c4b484c1ebe14fbcfb6286db57d704927308f96f2f5d1d37c64ccc884a4e2d21826ebebc4a436c9789f4460b77545e5ff94e43e116c5cb8c5ca3e92c915cb9930d9442a29881bc947fed969fb59cea4c972394ac0e0710fddbfc76bc495aa1fc9a8b7dc6bfe27ff3e7d8dfc0b4ec958c5cc7fb15c4ced89d7f997cd66b738fe07fe9f16b39f3fe2fb9f146f8c3f6921e1ff18901e3f176efee87e0f7e6dfcd59bf1df8767425c48a5bdf247ff6a0b6e4496a12d0699ff8e42dfca3f3be17fd5ccbff22f1fb398f9bf53ffefdc2c4334ef39ff07fd3f2faaf20af33f12d4cc3f971cfd1f69fe77a2ef797ebcef85d084babf8dfc7714fa90fe27d1cc3f29f47f14e676b9dc7c1afbff01128bfeaf3f0c13b7775de43fa4ff39970afd8ffe0711fabf9bd007cdff9bebbf822b7fff4f316e4eb0fefbc7ffcbc5fadb55e67fadf55fae31ffeb81ff8faff7be2bfe780150aeb5922880a1e4bfa3d037f26f8c09f13fabd77f78f7d504ffffe5ffcdfa6b5a2e2a3b759bea255d172b7b1dff4baf18f81ffe0711fcdf0efd85f78484effff0f967d8ff71bdf1bf6c2704fbdf8fbe16f07f7ffd9f519663bfc7ede6ffb29d10ec7f9f7f65e0ff7e8dfff99d10ee7f61f0fd7f9ffd9f4ba3e1fffbcafff99d10ee7f618486fffb3ffe1feb8470ff1b5defff87ff7bea7f623acbf00530f2ffb14e08f7bfd1a4e0ff618e7fbb13fee77f410dff0baa8f04c1ff1120e2ef07802efd4138766d745edf50a67285be1944fedbd782fd2f045758ffbfa9f13fe97f3fd96bf85f10f67fc6f1bf88eaff0b7682bf49d01a9d00ffc3ff03f77f7dd8b7e57fdcff4781ebabfbbf48678ba54dbfcf375bfb7a255d5b5b6ed3d5a6b2a99b17ebb448e7bb7559d9327d7a71769bee2fcc79bf7aa014cff9d06725f1f21f70fedffb5f12ceffc5a0b4f619b749f77cff77b05eb7dd3d75f11e679cfff0f7f6e8ff1860ffefbde7df87bee3df800bdfffebe198ffc51bff830eb0ab67f7726dff73ae70fea35ffe3ffe2cd6de6e22ff1d84be95ff90f3df9c7c5d60fe070000000000000000000000000000000000007c905f98b4911a00780000"
let by_gnu_ustar: string = "1f8b08000000000002ffedd64b0ac2301405d08c5d451720e6fbcc7aaab6b4183fd41474f7bed69188420789d0de3379d0065a72b92151365508974dbc47918a625ba786a93d8d931f98d71c682bb423e3bc574ef17b6d3459512891417f8b65c7bf5286765ffd58c7cbea5accce98febae03d5809589e286ffd4ea6fdc650714ff4bdffdcf9f7fe33230a42ff33e55f9daef1f1bff3ff237f3eff09e77f9efc437b3e66e8bff713f2b7ca71ff4dfaab09f2974dd91dd2e73fadffd610e7af6386cbe9c2f30700000000000000000000000080f97802605231c600280000"
let by_gnu_v7: string = "1f8b08000000000002ffedd6cb0a82401886e15977155e403407e7703d4682911db009f2ee9bb15544908bb145efb3f94105c16fbe1fa3ecdabe3f6fe23d8a5254e2adca530737cd74c13c67a66ba1ad3336046555beef7d6d442550dc94feba8acdb0e263fca128afb7ad2cfb8e5cf1e0dce7fea7cebff6df79a745e58867a1fcdbe3258ebfdbff6ff9a7fd6fd9ffcbe4dfef4f8705fa1fc28cfc8357a9ffa6fcaf09f9cbae1976e5f39fd57f9d1e4cf9eb28390100000000000000000000f0a50714d4a03d00280000"
let sparse_gnu: string = "1f8b08000000000002ffedd0410a83301085e11c25272893309a83f404b64608d852a2bd7f6315a120eeec42fe6f91bc0c13426678357988975b7a9ac34851ab4ebb0b957ccf52fb79173f2dc669e53504d192c53baf62ecd5fcc17b189b6cad69fa748f3b7da5adeb8e9ace62c96ecdba5d77bff539ef3db05ed8fa561e0d000000000038b3476adb3e320700000000000000389b0f44e5a8d500280000"
let sparse_pax: string = "1f8b08000000000002ffedd4c14ac3301cc7f19ef3147d822e49d3243decaa9e44101f206e1944ba4dda09c3a7379d13e7044f73c8fc7e7a28fd2781927f7ea92677617b13c33cf6c364780efd10abc7b42a4e4966d698dd3b3b7e4b9dc79469b4714e9ab1aeb4b6ae28b7c519bc0c9bd0e75f29fe27adcbebdb876adff965785af753258eaa6995ab52d4f2b0ba0acb38fd3c31a25687a37d0cdd905ee3b4ce9d75da8f8bc326e525cab58d6c65ed7c655cddfafc18a1db72f66dd4b6ce1bef45815f534d72d3ee773dbb4a5dac94374a9ef82238c8bf72cd3ef756eff3afd578177ccd7fa31b5b94f29cf90f5d9ac51fe6e5698bc5e5f5bf165218d95aa1a4f18db3ef1f1fa19564efc28da77fc336000000000070d196693eef22fb0000000000000000000000000000000000000000c05ff206923b009a00500000"
let sparse_pax_0_1: string = "1f8b08000000000002ffedd4df4ac3301887e11cf72a7a01a34bd234490f7aaa1e89205e40b64528b673ac1b0cafde6c16dc143c710c99efd383d07e21fdf3f59762fa107677312ce27a980eabb01e62316b97e29c64628d398cc9d7516a6785329536ce49b3bfaeb47646e43b7101db6113d6e951c4ffa45d7e7bff548c9d1fdab7d894a9174efb4cdbe3d272dbcfbad7f9cbd09459294f2aa18fcde7af93197f5cedc3aa9113236b3b51d2f8cad98f93f12e13b95f2d6cdab4867275256b593a5f1857d63e1d26d3753eff56b5b5f3c6fb4ce0978a69ead5e3a155376d170be58d5267de088ef2af5c35e6deea31fffab0179ce6bfd29515b9bc64fe43d7cee30ff3d2b4e7e7ebebfffeed37c4000000000080abd6b78b4517f90e0000000000000000000000000000000000000000007fc53bd636b4b500500000"
let sparse_pax_0_0: string = "1f8b08000000000002ffedd4df4ac33014c7f15ef729f6045d9aa4497ad16bbd126f7c806c4ba1b83fb274307d7ab35164d429083a64fb7e7a11e8e19424875f8be9a3dfdf07bf08db388d2f7e1b4331ebd6d96f1289d1fab826e3556829b35257525b2bf4e17d29a5a9b2c93ebb805decfd366d25bb4dd24eee1e9e8a61f2b17b0b8d4ab3b0d2e5d29c96d6bbd56cb9993fc746e5529d56366d1b43df885cba71c36b1f62a3456d72599f6929857695353f6ffcd86275b651e44a4c7cdfad4253daba12b550d615daaadaa5471fbe39ff5435b575dab9fcb6e6ff4791ff2affa5ad86dc1b39e45f1eff05a3fc0b95f22f2e997fbfece6e1bb8bea7ddb5ee1fcd3e9fb0c00000000005cb355b7582c03f7000000000000000000000000000000000000000000f05fbc036e53601d00500000"
let by_python_gnu: string = "1f8b08000000000002ffedd1410a82401480e1779459b689dee838c70934252409c96cdd993a4927e9022d4a24306a15a834f07f9bf776338f3f2f4eab7d5b553221ed78effbd9f99cdfbb551f5931b1cca06d8ee9c198518e54b5af39cbd7c79077fd9b3c953febefac13e382eb6f87e30251977531f51b3ff7579ff8448c0fa97fa0b272bb6ccb7cfafecec9b9db2fd7753f6fbbc55bf3581e83bbda443512a3f49f5c9a6d04000000000000000000000084ed09d8d779f200280000"
let by_python_pax: string = "1f8b08000000000002ffedd44f0bc220180670cf7e0a3f8153e7b62e52d0a5a043d0a9a394d088add85cecc375eb8b654575882088fed1f3f3a0bc080abe8f3ce2516f6cdb81b3735791971027f766116b7d591feb52289912d69237686a6fab703cf94f52b3d9aa285ce9cd22a72a6193fe60389af2d67a5ff1a676155f9a0d95b1666beb17666ddb68b7fdcca032614d690b6776db70312a3bacc9e726be740e558a153e0f1b6476aef18412b8ebf09edd273c9afff49af19bfc0ba1421f264a6799d0c7fca79908f917efcc7fb77ed5f7f7d5564b6400000000000000000000000000000000e097ed0121785ef000280000"

fn unpack(fixture: string) -> string {
    return gzip.decompress(hex.decode(fixture) or panic("bad hex in a test")) or panic("bad gzip in a test")
}

// Src reads a string in pieces of at most `step` bytes.
struct Src {
    data: string
    pos: size
    step: size
}

fn (s: inout Src) read(max: size) -> Result[string, io.Error] {
    var n = s.data.len() - s.pos
    if n > max { n = max }
    if n > s.step { n = s.step }
    let out = s.data[s.pos..s.pos + n].copy()
    s.pos += n
    return Ok(out)
}

fn over(data: string) -> Reader[Src] {
    return reader(Src{ data: data.copy(), pos: 0, step: 1 << 30 })
}

// Mem gathers what is written to it.
struct Mem {
    sb: strbuf
}

fn (m: inout Mem) write(data: string) -> Result[(), io.Error] {
    m.sb.push(data)
    return Ok(())
}

fn kind_letter(k: Kind) -> string {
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

// sum is a short fingerprint of a member's bytes: their count and the
// sum of each byte times its position, so a hole in the wrong place
// shows.
fn sum(data: string) -> string {
    var acc: u64 = 0
    for i in 0..data.len() { acc = u64.wrapping_add(acc, u64(data[i]) * u64(i + 1)) }
    return f"{data.len()}:{acc}"
}

// listing_of reads a whole archive: one line per member, or the error.
fn listing_of(r: inout Reader[Src]) -> string {
    var out = strbuf()
    loop {
        let h = match r.next() {
            Ok(Some(h)) => h
            Ok(None)    => break
            Err(e)      => {
                out.push(e.message())
                out.push("\n")
                break
            }
        }
        out.push(f"{kind_letter(h.kind)}{h.mode:04o} {h.uid}/{h.gid} {h.uname}/{h.gname} {h.size} {h.mtime}.{h.mtime_nanos:09} {h.name}")
        if h.link.len() > 0 { out.push(f" -> {h.link}") }
        if h.kind == Kind.Char || h.kind == Kind.Block { out.push(f" dev {h.dev_major},{h.dev_minor}") }
        for (k, v) in h.pax { out.push(f" [{k}={v}]") }
        var body = strbuf()
        var bad = ""
        loop {
            match r.read_some(4096) {
                Ok(chunk) => {
                    if chunk.len() == 0 { break }
                    // A fuzzed header may claim any size: keep a few
                    // megabytes and drop the rest.
                    if body.len() < 4 << 20 { body.push(chunk) }
                }
                Err(e)    => {
                    bad = e.message()
                    break
                }
            }
        }
        if body.len() > 0 { out.push(f" sum {sum(body.into_string())}") }
        out.push("\n")
        if bad.len() > 0 {
            out.push(bad)
            out.push("\n")
            break
        }
    }
    return out.into_string()
}

fn listing(data: string) -> string {
    var r = over(data)
    return listing_of(&r)
}

fn has_line(list: string, line: string) -> bool {
    return strings.contains("\n" + list, "\n" + line + "\n")
}

@test fn reads_gnu_tar() {
    let gnu = listing(unpack(by_gnu_gnu))
    let long = "t/" + strings.repeat("long-directory-name/", 6) + "a-file-whose-name-needs-more-than-a-hundred-bytes-" + strings.repeat("x", 80)
    assert(has_line(gnu, "d0755 1000/50 alice/staff 0 1700000000.000000000 t/"), gnu)
    assert(has_line(gnu, "-0640 1000/50 alice/staff 5 1700000000.000000000 t/café sum 5:929"), "a UTF-8 name")
    assert(has_line(gnu, "-0640 1000/50 alice/staff 11 1700000000.000000000 t/hard sum 11:5156"), "a file")
    assert(has_line(gnu, "h0640 1000/50 alice/staff 0 1700000000.000000000 t/hello.txt -> t/hard"), "a hard link")
    assert(has_line(gnu, "l0777 1000/50 alice/staff 0 1700000000.000000000 t/link -> hello.txt"), "a symbolic link")
    assert(has_line(gnu, f"-0640 1000/50 alice/staff 5 1700000000.000000000 {long} sum 5:1103"), "a GNU long name")
    assert(strings.count(gnu, "\n") == 14, "fourteen members")

    let pax = listing(unpack(by_gnu_pax))
    assert(strings.contains(pax, "-0640 1000/50 alice/staff 11 1700000000.123456789 t/hard [atime="), "a PAX time below the second")
    assert(strings.contains(pax, f" 1700000000.123456789 {long} [atime="), "a PAX long name")
    assert(strings.contains(pax, "h0640 1000/50 alice/staff 0 1700000000.123456789 t/hello.txt -> t/hard [atime="), "a PAX hard link")
    assert(strings.count(pax, "\n") == 14, "fourteen members")

    let ustar = listing(unpack(by_gnu_ustar))
    assert(ustar == "-0640 1000/50 alice/staff 11 1700000000.000000000 t/hello.txt sum 11:5156\nd0755 1000/50 alice/staff 0 1700000000.000000000 t/sub/\n-0640 1000/50 alice/staff 0 1700000000.000000000 t/sub/empty\nl0777 1000/50 alice/staff 0 1700000000.000000000 t/link -> hello.txt\nh0640 1000/50 alice/staff 0 1700000000.000000000 t/hard -> t/hello.txt\n", ustar)
    // v7 has no owner names and no directory type.
    assert(listing(unpack(by_gnu_v7)) == strings.replace(ustar, "alice/staff", "/"), "v7")
}

@test fn reads_sparse_members_as_their_content() {
    var want = strbuf()
    want.push("start")
    want.push(strings.repeat("\0", (1 << 20) - 5))
    want.push("middle")
    want.push(strings.repeat("\0", (2 << 20) - 6))
    let digest = sum(want.into_string())
    assert(digest == "3145728:653266687", digest)
    for (name, fixture) in [
        ("gnu", sparse_gnu.copy()),
        ("pax 1.0", sparse_pax.copy()),
        ("pax 0.1", sparse_pax_0_1.copy()),
        ("pax 0.0", sparse_pax_0_0.copy()),
    ] {
        let got = listing(unpack(fixture))
        assert(strings.starts_with(got, "-0644 1000/50 alice/staff 3145728 1700000000.000000000 sparse.bin") && strings.ends_with(got, f" sum {digest}\n") && strings.count(got, "\n") == 1, f"{name}: {got}")
    }
    // The archive holds two blocks of data, not three megabytes.
    assert(unpack(sparse_gnu).len() == 10240, "the archive is small")
}

@test fn reads_python_tarfile() {
    assert(listing(unpack(by_python_gnu)) == "c0666 0/0 / 0 0.000000000 dev/null dev 1,3\nb0666 0/0 / 0 0.000000000 dev/sda dev 8,0\np0666 0/0 / 0 0.000000000 pipe\n-0644 3000000000/4000000000 / 3 -5.000000000 big-uid sum 3:590\n", "devices, a pipe, base-256 numbers")
    let name = "pax/" + strings.repeat("ü", 60)
    assert(listing(unpack(by_python_pax)) == f"-0644 3000000000/0 üser/ 2 1700000000.500000000 {name} [comment=hi] [SCHILY.xattr.user.k=v] sum 2:325\n", "PAX records")
}

// sample is an archive with one member of each kind a Writer writes,
// and the fields that need a PAX header.
fn sample() -> Result[string, Error] {
    var w = writer(Mem{ sb: strbuf() })
    var d = dir("top")
    d.mtime = 1700000000
    w.write_header(d)?
    var f = file("top/hello.txt", 0)
    f.uid = 1000
    f.gid = 50
    f.uname = "alice"
    f.gname = "staff"
    f.mtime = 1700000000
    f.mtime_nanos = 500000000
    w.add(f, "hello, tar\n")?
    w.add(file("top/" + strings.repeat("deep/", 60) + "leaf", 0), "x")?
    w.add(file("top/" + strings.repeat("n", 120), 0), strings.repeat("y", 600))?
    w.add(file("top/naïve", 0), "")?
    w.write_header(symlink("top/link", "hello.txt"))?
    w.write_header(symlink("top/far", strings.repeat("../", 40) + "x"))?
    w.write_header(hardlink("top/hard", "top/hello.txt"))?
    var c = file("top/null", 0)
    c.kind = Kind.Char
    c.dev_major = 1
    c.dev_minor = 3
    w.write_header(c)?
    var p = file("top/pipe", 0)
    p.kind = Kind.Fifo
    w.write_header(p)?
    var big = file("top/ids", 0)
    big.uid = 3000000000
    big.gid = 2097152
    big.mtime = -2
    big.mtime_nanos = 250000000
    big.pax.push(("comment", "kept"))
    big.pax.push(("SCHILY.xattr.user.k", "v=1\n"))
    w.add(big, "abc")?
    w.close()?
    return Ok(w.sink().sb.copy().into_string())
}

fn sample_listing() -> string {
    let deep = strings.repeat("deep/", 60)
    let n = strings.repeat("n", 120)
    let far = strings.repeat("../", 40)
    return f"d0755 0/0 / 0 1700000000.000000000 top/\n-0644 1000/50 alice/staff 11 1700000000.500000000 top/hello.txt sum 11:5156\n-0644 0/0 / 1 0.000000000 top/{deep}leaf sum 1:120\n-0644 0/0 / 600 0.000000000 top/{n} sum 600:21816300\n-0644 0/0 / 0 0.000000000 top/naïve\nl0777 0/0 / 0 0.000000000 top/link -> hello.txt\nl0777 0/0 / 0 0.000000000 top/far -> {far}x\nh0644 0/0 / 0 0.000000000 top/hard -> top/hello.txt\nc0644 0/0 / 0 0.000000000 top/null dev 1,3\np0644 0/0 / 0 0.000000000 top/pipe\n-0644 3000000000/2097152 / 3 -2.250000000 top/ids [SCHILY.xattr.user.k=v=1\n] [comment=kept] sum 3:590\n"
}

@test fn writes_what_it_reads() -> Result[(), Error] {
    let archive = sample()?
    assert(listing(archive) == sample_listing(), listing(archive))
    assert(archive.len() % 512 == 0 && archive[archive.len() - 1024..] == strings.repeat("\0", 1024), "whole blocks and two of zeros")
    assert(sample()? == archive, "the same members give the same bytes")
    // A name that splits at a slash needs no PAX header; one that does
    // not, or is not ASCII, gets one.
    assert(strings.count(archive, "PaxHeaders.0/") == 6, f"{strings.count(archive, "PaxHeaders.0/")} PAX headers")
    // Read in single bytes, the archive is the same.
    var slow = reader(Src{ data: archive.copy(), pos: 0, step: 1 })
    assert(listing_of(&slow) == sample_listing(), "a source that trickles")
    return Ok(())
}

fn same(got: string, want: string) {
    assert(got == want, got)
}

fn refusal(r: Result[(), Error]) -> string {
    return match r {
        Ok(_)  => "accepted"
        Err(e) => e.message()
    }
}

@test fn a_writer_refuses_misuse() -> Result[(), Error] {
    var w = writer(Mem{ sb: strbuf() })
    assert(refusal(w.write_header(file("", 0))) == "tar: a member without a name", "no name")
    assert(refusal(w.write_header(file("a\0b", 0))) == "tar: a NUL byte in a name of a\0b", "NUL")
    var neg = file("n", 0)
    neg.uid = -1
    assert(refusal(w.write_header(neg)) == "tar: a number out of range in the header of n", "a negative id")
    var odd = file("o", 0)
    odd.kind = Kind.Other
    odd.typeflag = 'x'
    assert(refusal(w.write_header(odd)) == "tar: o: a member type a Writer does not write", "a PAX header by hand")
    w.write_header(file("f", 10))?
    assert(refusal(w.write_some("12345678901")) == "tar: 1 bytes more than the header announced", "too many bytes")
    w.write_some("12345")?
    assert(refusal(w.write_header(file("g", 0))) == "tar: the previous member is 5 bytes short", "a short member")
    discard w.write("123456")
    assert(w.failure() == "tar: 1 bytes more than the header announced", "through io.Writer")
    assert(refusal(w.close()) == "tar: the last member is 5 bytes short", "closing a short member")
    assert(refusal(w.write_header(file("h", 0))) == "tar: the archive is closed", "after close")
    return Ok(())
}

@test fn a_reader_refuses_bad_archives() -> Result[(), Error] {
    let good = sample()?
    assert(listing("") == "" && listing(strings.repeat("\0", 1024)) == "", "empty archives")
    assert(listing(good[..700]) == "d0755 0/0 / 0 1700000000.000000000 top/\ntar: the archive ends early, at byte 700\n", listing(good[..700]))
    // A member cut inside its bytes.
    let cut = listing(good[..2048 + 5])
    assert(strings.ends_with(cut, "top/hello.txt sum 5:1617\ntar: the archive ends early, at byte 2053\n"), cut)
    var flipped = strbuf()
    flipped.push(good[..5])
    flipped.push_byte(good[5] ^ 1)
    flipped.push(good[6..])
    assert(listing(flipped.into_string()) == "tar: bad header at byte 0: the checksum does not match\n", "a flipped bit")
    assert(listing(strings.repeat("this is not an archive\n", 40)) == "tar: bad header at byte 0: the checksum is not an octal number\n", "text")
    assert(listing(good[..512] + strings.repeat("\0", 512) + good[512..]) == "d0755 0/0 / 0 1700000000.000000000 top/\ntar: bad header at byte 512: a block of zeros in the middle of the archive\n", "zeros in the middle")
    // A PAX header that claims two megabytes is refused before any of
    // it is read.
    var w = writer(Mem{ sb: strbuf() })
    var x = file("PaxHeaders/x", 2 << 20)
    x.kind = Kind.Other
    x.typeflag = 'V'
    w.write_header(x)?
    let raw = w.sink().sb.copy().into_string()
    var fixed = strbuf()
    fixed.push(raw[..148])
    // 'x' for 'V' moves the checksum by 34.
    let old = strings.parse_int_base(raw[148..154], 8) or 0
    fixed.push(f"{old + 34:06o}\0 x")
    fixed.push(raw[157..512])
    let claimed = listing(fixed.into_string())
    assert(claimed == "tar: the extended header at byte 0 is 2097152 bytes, over the limit of 1048576\n", claimed)
    return Ok(())
}

// tree describes a directory: every path below it with its kind, mode,
// time in seconds and content, and where each link points.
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

fn scratch(name: string) -> Result[string, io.Error] {
    let dir = f"{os.temp_dir()}/aljuna-tar-test-{os.pid()}-{name}"
    os.remove_all(dir)?
    os.mkdir_all(dir)?
    return Ok(dir)
}

fn failures(rep: Report) -> string {
    var out = strbuf()
    for f in rep.failed { out.push(f"{f.name}: {f.why}\n") }
    return out.into_string()
}

@test fn creates_and_extracts_a_tree() -> Result[(), Error] {
    let base = scratch("tree")?
    let src = base + "/src"
    os.mkdir_all(src + "/sub/deep")?
    os.write_file(src + "/hello.txt", "hello, tar\n")?
    os.write_file(src + "/sub/run.sh", "#!/bin/sh\n")?
    os.write_file(src + "/sub/deep/big", strings.repeat("0123456789", 20000))?
    os.write_file(src + "/empty", "")?
    os.symlink("hello.txt", src + "/greeting")?
    os.symlink("../../outside", src + "/sub/up")?
    os.chmod(src + "/sub/run.sh", 0o750)?
    os.chmod(src + "/hello.txt", 0o664)?
    os.chmod(src + "/empty", 0o600)?
    os.chmod(src + "/sub/deep/big", 0o644)?
    os.chmod(src + "/sub/deep", 0o700)?
    os.chmod(src + "/sub", 0o755)?
    var tick = 1700000000
    for p in os.walk(src)? {
        tick += 3600
        discard os.set_modified(p, tick * 1000000000 + 5)
    }

    var w = writer(os.create(base + "/a.tar")?)
    var keep = create_options()
    keep.mtime = None
    assert(create(&w, src, keep)? == 8, "eight members")
    w.close()?
    var r = reader(os.open(base + "/a.tar")?)
    var all = options()
    all.umask = 0
    let rep = extract(&r, base + "/out", all)?
    assert(rep.entries == 8 && rep.failed.len() == 0 && rep.bytes == 200021, f"{rep.entries} members, {rep.bytes} bytes, {failures(rep)}")
    assert(tree(base + "/out")? == tree(src)?, tree(base + "/out")?)
    assert(os.stat(base + "/out/hello.txt")?.modified == os.stat(src + "/hello.txt")?.modified, "times to the nanosecond")

    // With the default umask, and fixed times: a reproducible archive.
    var w1 = writer(Mem{ sb: strbuf() })
    discard create(&w1, src, create_options())?
    w1.close()?
    let fixed = w1.sink().sb.copy().into_string()
    discard os.set_modified(src + "/empty", 5)
    var w2 = writer(Mem{ sb: strbuf() })
    discard create(&w2, src, create_options())?
    w2.close()?
    assert(w2.sink().sb.copy().into_string() == fixed, "fixed times give the same bytes")
    var names = strbuf()
    var lr = over(fixed)
    while let Some(h) = lr.next()? { names.push(f"{h.name} {h.mtime}\n") }
    assert(names.into_string() == "empty 0\ngreeting 0\nhello.txt 0\nsub/ 0\nsub/deep/ 0\nsub/deep/big 0\nsub/run.sh 0\nsub/up 0\n", "members in name order")
    var r2 = over(fixed)
    let rep2 = extract(&r2, base + "/masked", options())?
    assert(rep2.failed.len() == 0, failures(rep2))
    assert(os.stat(base + "/masked/hello.txt")?.mode & 0o7777 == 0o644 && os.stat(base + "/masked/sub/run.sh")?.mode & 0o7777 == 0o750 && os.stat(base + "/masked/sub/deep")?.mode & 0o7777 == 0o700, "modes less the umask")
    os.remove_all(base)?
    return Ok(())
}

// hostile is an archive of the given members: (kind, name, link).
fn hostile(members: [](Kind, string, string)) -> Result[string, Error] {
    var w = writer(Mem{ sb: strbuf() })
    for (kind, name, link) in members {
        var h = file(name, 0)
        h.kind = kind
        h.link = link.copy()
        // Not what mkdir gives, so a test can see the header's mode
        // land; and one its owner can still remove the tree under.
        if kind == Kind.Dir { h.mode = 0o700 }
        w.add(h, if kind == Kind.File { "gotcha\n" } else { "" })?
    }
    w.close()?
    return Ok(w.sink().sb.copy().into_string())
}

// attempt extracts a hostile archive into a fresh jail and says what
// happened, and what exists beside the jail afterwards.
fn attempt(base: string, members: [](Kind, string, string)) -> Result[string, Error] {
    os.remove_all(base + "/jail")?
    var r = over(hostile(members)?)
    let rep = extract(&r, base + "/jail", options())?
    var names = os.list_dir(base)?
    names.sort(fn(a, b) { return a < b })
    return Ok(f"{rep.entries} written; {failures(rep)}beside: {strings.join(names, " ")}")
}

@test fn extraction_stays_inside() -> Result[(), Error] {
    let base = scratch("jail")?
    os.mkdir_all(base + "/beside")?
    os.write_file(base + "/beside/victim", "intact\n")?
    let F = Kind.File
    let L = Kind.Symlink
    let D = Kind.Dir
    let H = Kind.Hardlink
    same(attempt(base, [(F, "../escaped", "")])?, "0 written; ../escaped: a .. element in the name\nbeside: beside jail")
    same(attempt(base, [(F, "ok/../../escaped", ""), (F, "fine", "")])?, "1 written; ok/../../escaped: a .. element in the name\nbeside: beside jail")
    same(attempt(base, [(F, base + "/absolute", "")])?, f"0 written; {base}/absolute: an absolute name\nbeside: beside jail")
    same(attempt(base, [(F, "..\\escaped", ""), (F, "C:\\escaped", ""), (F, "c:escaped", "")])?, "0 written; ..\\escaped: a backslash in the name\nC:\\escaped: a name with a drive letter\nc:escaped: a name with a drive letter\nbeside: beside jail")
    // A link, then a member through it.
    same(attempt(base, [(L, "door", "../beside"), (F, "door/through", "")])?, "1 written; door/through: the path leads through the symbolic link door\nbeside: beside jail")
    same(attempt(base, [(L, "door", base + "/beside"), (F, "door/through", "")])?, "1 written; door/through: the path leads through the symbolic link door\nbeside: beside jail")
    same(attempt(base, [
        (D, "ok", ""),
        (L, "ok/door", "../../beside"),
        (F, "ok/door/sub/through", ""),
    ])?, "2 written; ok/door/sub/through: the path leads through the symbolic link ok/door\nbeside: beside jail")
    assert(!os.exists(base + "/beside/through") && !os.exists(base + "/beside/sub"), "nothing went through")
    // A link, then a directory of the same name: its mode would land
    // on the link's target.
    same(attempt(base, [(L, "door", "../beside"), (D, "door/", "")])?, "1 written; door/: a symbolic link is in the place of the directory\nbeside: beside jail")
    assert(os.stat(base + "/beside")?.mode & 0o777 != 0, "the target kept its mode")
    // A link, then a file of the same name: the file replaces the
    // link and is not written where it points.
    same(attempt(base, [(L, "door", "../beside/victim"), (F, "door", "")])?, "2 written; beside: beside jail")
    assert(os.read_file(base + "/beside/victim")? == "intact\n" && os.is_file(base + "/jail/door") && !os.is_link(base + "/jail/door"), "the victim is intact")
    // Hard links: to outside, through a link, to nothing.
    same(attempt(base, [
        (H, "h1", "../beside/victim"),
        (H, "h2", base + "/beside/victim"),
        (L, "door", "../beside"),
        (H, "h3", "door/victim"),
        (H, "h4", "nothing"),
        (F, "real", ""),
        (H, "h5", "real"),
    ])?, "3 written; h1: the link target has a .. element in the name\nh2: the link target has an absolute name\nh3: the link target: the path leads through the symbolic link door\nh4: the link target is not in the archive before the link\nbeside: beside jail")
    assert(os.read_file(base + "/jail/h5")? == "gotcha\n", "a hard link inside")
    // Names with a NUL cannot be written by a Writer; duplicates, a
    // directory after its children, a file over a directory.
    same(attempt(base, [
        (F, "twice", ""),
        (F, "twice", ""),
        (F, "d/child", ""),
        (D, "d", ""),
        (F, "d", ""),
        (D, "twice", ""),
    ])?, "4 written; d: a directory is in its place\ntwice/: a file is in the place of the directory\nbeside: beside jail")
    assert(os.stat(base + "/jail/d")?.mode & 0o777 == 0o700, "the directory's mode came last")
    // Devices and pipes are reported, not made.
    same(attempt(base, [
        (Kind.Char, "null", ""),
        (Kind.Fifo, "pipe", ""),
        (D, "./", ""),
        (L, "empty", ""),
    ])?, "1 written; null: a device is not created\npipe: a named pipe is not created\nempty: a symbolic link to nothing\nbeside: beside jail")
    // A link already in the destination is not followed either.
    os.remove_all(base + "/jail")?
    os.mkdir_all(base + "/jail")?
    os.symlink("../beside", base + "/jail/old")?
    var r = over(hostile([(F, "old/through", "")])?)
    assert(failures(extract(&r, base + "/jail", options())?) == "old/through: the path leads through the symbolic link old\n", "a link that was there before")
    assert(os.list_dir(base + "/beside")?.len() == 1, "beside holds only the victim")
    os.remove_all(base)?
    return Ok(())
}

@test fn extraction_is_capped() -> Result[(), Error] {
    let base = scratch("caps")?
    var w = writer(Mem{ sb: strbuf() })
    for i in 0..5 { w.add(file(f"f{i}", 0), strings.repeat("z", 1000))? }
    w.close()?
    let archive = w.sink().sb.copy().into_string()
    var few = options()
    few.max_entries = 3
    var r = over(archive)
    assert(refusal_of(extract(&r, base + "/a", few)) == "tar: the archive has more than 3 members", "the cap on members")
    var small = options()
    small.max_bytes = 2500
    var r2 = over(archive)
    assert(refusal_of(extract(&r2, base + "/b", small)) == "tar: f2 would take the extraction past 2500 bytes", "the cap on bytes")
    assert(os.list_dir(base + "/b")?.len() == 2, "what fitted was written")
    // A sparse member is counted by its logical size.
    var r3 = over(unpack(sparse_gnu))
    assert(refusal_of(extract(&r3, base + "/c", small)) == "tar: sparse.bin would take the extraction past 2500 bytes", "a sparse bomb")
    os.remove_all(base)?
    return Ok(())
}

fn refusal_of(r: Result[Report, Error]) -> string {
    return match r {
        Ok(rep) => f"accepted, {rep.entries} members"
        Err(e)  => e.message()
    }
}

// survive reads a possibly broken archive to its end or its first
// error, taking at most a little of each member; it only has to return.
fn survive(data: string) -> size {
    var r = over(data)
    var n: size = 0
    loop {
        match r.next() {
            Ok(Some(_)) => n += 1
            _           => break
        }
        var got: size = 0
        loop {
            match r.read_some(4096) {
                Ok(chunk) => {
                    if chunk.len() == 0 || got > 16384 { break }
                    got += chunk.len()
                }
                Err(_)    => break
            }
        }
    }
    return n
}

// trimmed drops the zero blocks tar pads an archive with.
fn trimmed(data: string) -> string {
    var end = data.len()
    while end >= 1536 && all_zero(data[end - 512..end]) && all_zero(data[end - 1536..end - 512]) { end -= 512 }
    return data[..end].copy()
}

fn fuzz_inputs() -> Result[List[string], Error] {
    var out = List[string]()
    out.push(sample()?)
    out.push(trimmed(unpack(by_python_gnu)))
    out.push(trimmed(unpack(by_python_pax)))
    out.push(trimmed(unpack(sparse_gnu)))
    out.push(trimmed(unpack(sparse_pax)))
    out.push(trimmed(unpack(sparse_pax_0_1)))
    out.push(trimmed(unpack(by_gnu_gnu)))
    return Ok(out)
}

@test fn every_smashed_byte_and_every_truncation_is_survived() -> Result[(), Error] {
    var runs: size = 0
    for good in fuzz_inputs()? {
        assert(survive(good) > 0, "the input itself reads")
        for i in 0..good.len() {
            // Zero blocks hold nothing to break.
            if good[i] == 0 && i % 512 > 8 && (i + 1 >= good.len() || good[i + 1] == 0) && good[i - 1] == 0 { continue }
            for flip in [0xFF, 0x80, 0x01] {
                var bad = strbuf()
                bad.push(good[..i])
                bad.push_byte(good[i] ^ u8(flip))
                bad.push(good[i + 1..])
                discard survive(bad.into_string())
                runs += 1
            }
        }
        var cut: size = 0
        while cut < good.len() {
            discard survive(good[..cut])
            runs += 1
            // Every offset of the first blocks, then a stride that
            // still lands on each field over the run.
            cut += if cut < 2048 { 1 } else { 61 }
        }
    }
    assert(runs > 20000, f"{runs} runs")
    return Ok(())
}

// A linear congruential generator: the same mutations on every run.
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
            let b = a + g.next(if n - a < 600 { n - a } else { 600 })
            sb.push(good[..b])
            sb.push(good[a..])
        }
        _ => {
            var bytes = List[u8]()
            for i in 0..n { bytes.push(good[i]) }
            for _ in 0..1 + g.next(4) {
                // Headers are where the fields are: aim at them more.
                var at = g.next(n)
                if g.next(2) == 0 { at = at / 512 * 512 + g.next(512) }
                if at >= n { at = n - 1 }
                bytes[at] = match g.next(4) {
                    0 => u8.truncate(g.next(256))
                    1 => '7'
                    2 => 0x80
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
    for _ in 0..3000 {
        discard survive(mutate(&g, inputs[g.next(inputs.len())]))
    }
    return Ok(())
}

@test fn mutated_archives_extract_inside() -> Result[(), Error] {
    let base = scratch("fuzz")?
    var g = Rng{ state: 7 }
    let good = sample()?
    var small = options()
    small.max_bytes = 1 << 20
    small.max_entries = 100
    for _ in 0..150 {
        var r = over(mutate(&g, good))
        discard extract(&r, base + "/jail", small)
    }
    assert(os.list_dir(base)?.len() == 1, "only the jail exists")
    // Modes of 000 would stop the removal.
    for p in os.walk(base)? {
        if os.is_dir(p) && !os.is_link(p) { discard os.chmod(p, 0o755) }
    }
    os.remove_all(base)?
    return Ok(())
}

@test fn hard_links_and_owners_are_recorded_and_restored() -> Result[(), Error] {
    let base = scratch("links")?
    let src = base + "/src"
    os.mkdir_all(src + "/sub")?
    os.write_file(src + "/b_first", strings.repeat("same file ", 1000))?
    os.hard_link(src + "/b_first", src + "/sub/second")?
    os.hard_link(src + "/b_first", src + "/a_before")?
    os.write_file(src + "/alone", "one name")?
    let me = os.stat(src + "/alone")?

    // The first name in archive order holds the content; the others
    // are links to it and carry none.
    var w = writer(Mem{ sb: strbuf() })
    var o = create_options()
    o.owners = true
    assert(create(&w, src, o)? == 5, "five members")
    w.close()?
    let packed = w.sink().sb.copy().into_string()
    var seen = strbuf()
    var r = over(packed)
    while let Some(h) = r.next()? {
        seen.push(f"{kind_letter(h.kind)} {h.name} {h.size} [{h.link}] {h.uid == me.uid && h.gid == me.gid}\n")
    }
    same(seen.into_string(), "- a_before 10000 [] true\n- alone 8 [] true\nh b_first 0 [a_before] true\nd sub/ 0 [] true\nh sub/second 0 [a_before] true\n")
    assert(packed.len() < 10000 + 512 * 12, "the content is stored once")

    // Extracted, the three names are one file again.
    var r2 = over(packed)
    let rep = extract(&r2, base + "/out", options())?
    assert(rep.failed.len() == 0 && rep.entries == 5, failures(rep))
    let a = os.stat(base + "/out/a_before")?
    assert(a.nlink == 3 && os.stat(base + "/out/b_first")?.inode == a.inode && os.stat(base + "/out/sub/second")?.inode == a.inode, "one file under three names")
    assert(os.read_file(base + "/out/sub/second")? == strings.repeat("same file ", 1000) && os.stat(base + "/out/alone")?.nlink == 1, "with its content")

    // Without hard_links every name is a member with the content, and
    // without owners the ids are the ones given.
    var plain = create_options()
    plain.hard_links = false
    plain.uid = 7
    plain.gid = 8
    var w2 = writer(Mem{ sb: strbuf() })
    discard create(&w2, src, plain)?
    w2.close()?
    var seen2 = strbuf()
    var r3 = over(w2.sink().sb.copy().into_string())
    while let Some(h) = r3.next()? { seen2.push(f"{kind_letter(h.kind)} {h.name} {h.size} {h.uid}:{h.gid}\n") }
    same(seen2.into_string(), "- a_before 10000 7:8\n- alone 8 7:8\n- b_first 10000 7:8\nd sub/ 0 7:8\n- sub/second 10000 7:8\n")

    // A second tree added to the same archive links to the first.
    var w3 = writer(Mem{ sb: strbuf() })
    discard w3.add_tree(src + "/alone", "x/alone", create_options())?
    discard w3.add_tree(src + "/b_first", "x/one", create_options())?
    discard w3.add_tree(src + "/sub", "y", create_options())?
    w3.close()?
    var seen3 = strbuf()
    var r4 = over(w3.sink().sb.copy().into_string())
    while let Some(h) = r4.next()? { seen3.push(f"{kind_letter(h.kind)} {h.name} [{h.link}]\n") }
    same(seen3.into_string(), "- x/alone []\n- x/one []\nd y/ []\nh y/second [x/one]\n")
    os.remove_all(base)?
    return Ok(())
}

// An archive of one file and one directory owned by uid:gid, and a
// symbolic link.
fn owned_archive(uid: int, gid: int) -> Result[string, Error] {
    var w = writer(Mem{ sb: strbuf() })
    var d = dir("d/")
    d.uid = uid
    d.gid = gid
    w.write_header(d)?
    var f = file("d/f", 5)
    f.uid = uid
    f.gid = gid
    f.mode = 0o4755
    w.add(f, "hello")?
    var l = symlink("d/l", "f")
    l.uid = uid
    l.gid = gid
    w.write_header(l)?
    w.close()?
    return Ok(w.sink().sb.copy().into_string())
}

@test fn owners_are_restored_when_asked_and_permitted() -> Result[(), Error] {
    let base = scratch("owner")?
    let me = os.stat(base)?
    let packed = owned_archive(4242, 4343)?
    // Not asked: the files belong to whoever extracts.
    var r = over(packed)
    let rep = extract(&r, base + "/plain", options())?
    assert(rep.failed.len() == 0 && os.stat(base + "/plain/d/f")?.uid == me.uid, failures(rep))
    // Asked: given away by a privileged process, left alone and not
    // reported as a failure by any other.
    var o = options()
    o.preserve_owner = true
    o.keep_special = true
    var r2 = over(packed)
    let rep2 = extract(&r2, base + "/kept", o)?
    assert(rep2.failed.len() == 0 && rep2.entries == 3, failures(rep2))
    let f = os.stat(base + "/kept/d/f")?
    let d = os.stat(base + "/kept/d")?
    let l = os.lstat(base + "/kept/d/l")?
    if me.uid == 0 {
        assert(f.uid == 4242 && f.gid == 4343 && d.uid == 4242 && d.gid == 4343 && l.uid == 4242 && l.gid == 4343, f"{f.uid}:{f.gid} {d.uid}:{d.gid} {l.uid}:{l.gid}")
        assert(f.mode == 0o4755, f"the setuid bit survives the change of owner: {f.mode:o}")
    } else {
        assert(f.uid == me.uid && d.uid == me.uid && l.uid == me.uid, "an ordinary user keeps the files")
    }
    assert(os.read_file(base + "/kept/d/f")? == "hello", "the content")
    os.remove_all(base)?
    return Ok(())
}

@test fn an_atomic_extraction_replaces_files_whole() -> Result[(), Error] {
    let base = scratch("atomic")?
    let out = base + "/out"
    os.mkdir_all(out + "/d")?
    os.write_file(out + "/d/f", "the old content, which a reader holds open")?
    os.symlink("f", out + "/d/l")?
    let before = os.stat(out + "/d/f")?
    let reader_of_old = os.open(out + "/d/f")?
    var o = options()
    o.atomic = true
    var r = over(owned_archive(0, 0)?)
    let rep = extract(&r, out, o)?
    assert(rep.failed.len() == 0 && rep.entries == 3 && rep.bytes == 5, failures(rep))
    let after = os.stat(out + "/d/f")?
    assert(os.read_file(out + "/d/f")? == "hello" && after.inode != before.inode && after.mode == 0o755, "a new file took the name")
    assert(reader_of_old.read_all()? == "the old content, which a reader holds open", "the old file was never written into")
    for name in os.list_dir(out + "/d")? { assert(name == "f" || name == "l", f"left behind: {name}") }
    // A member that cannot be finished leaves nothing beside its place:
    // here a file where a directory already is.
    os.remove(out + "/d/l")?
    os.mkdir(out + "/d/l")?
    var w = writer(Mem{ sb: strbuf() })
    w.add(file("d/l", 3), "abc")?
    w.close()?
    var r3 = over(w.sink().sb.copy().into_string())
    let rep3 = extract(&r3, out, o)?
    assert(rep3.failed.len() == 1 && os.is_dir(out + "/d/l"), failures(rep3))
    for name in os.list_dir(out + "/d")? { assert(name == "f" || name == "l", f"left behind: {name}") }
    // The same archive, in place and atomically, gives the same tree.
    var r4 = over(sample()?)
    var r5 = over(sample()?)
    let in_place = extract(&r4, base + "/a", options())?
    let swapped = extract(&r5, base + "/b", o)?
    assert(in_place.entries == swapped.entries && in_place.bytes == swapped.bytes && failures(in_place) == failures(swapped), failures(swapped))
    assert(untimed(tree(base + "/a")?) == untimed(tree(base + "/b")?), tree(base + "/b")?)
    os.remove_all(base)?
    return Ok(())
}

// A tree's listing without the times of its directories: one the
// archive has no member for is made now, and two extractions may fall
// on either side of a second.
fn untimed(listing: string) -> string {
    var out = strbuf()
    for line in strings.split(listing, "\n") {
        let parts = strings.split(line, " ")
        if line.len() > 0 && line[0] == 'd' && parts.len() >= 3 {
            out.push(parts[0])
            for i in 2..parts.len() { out.push(" " + parts[i]) }
        } else {
            out.push(line)
        }
        out.push("\n")
    }
    return out.into_string()
}
