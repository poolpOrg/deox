// Micro-benchmarks of the library's hot paths, run with
// `aljuna test -bench bench/micro` or `python3 bench/suite.py --only micro`.
// Each @bench function runs its body n times; the runner reports ns/op.
import "aes"
import "aesgcm"
import "argon2"
import "bcrypt"
import "blake2"
import "blake3"
import "bzip2"
import "chacha20poly1305"
import "ed25519"
import "hex"
import "hmac"
import "io"
import "json"
import "lz4"
import "md5"
import "password"
import "pbkdf2"
import "regex"
import "scrypt"
import "sha1"
import "sha256"
import "sha3"
import "sha512"
import "strings"
import "x25519"
import "tar"
import "xxhash"
import "xz"
import "zip"
import "zstd"

fn words(n: int) -> List[string] {
    var out = List[string]()
    for i in 0..n { out.push(f"word{i % 97}") }
    return out
}

@bench fn sha256_1k(n: int) {
    let data = strings.repeat("x", 1024)
    for _ in 0..n { discard sha256.sum(data) }
}

@bench fn md5_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard md5.sum(data) }
}

@bench fn sha1_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sha1.sum(data) }
}

@bench fn sha256_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sha256.sum(data) }
}

@bench fn sha512_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sha512.sum(data) }
}

@bench fn sha3_256_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sha3.sum(data) }
}

@bench fn hmac_sha256_64_bytes(n: int) {
    let msg = strings.repeat("x", 64)
    for _ in 0..n { discard hmac.sum(sha256.hash, "a key of some length", msg) }
}

@bench fn pbkdf2_sha256_1000_iterations(n: int) {
    for _ in 0..n { discard pbkdf2.derive(sha256.hash, "password", "salt", 1000, 32) }
}

@bench fn blake3_1k(n: int) {
    let data = strings.repeat("x", 1024)
    for _ in 0..n { discard blake3.sum(data) }
}

@bench fn blake3_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard blake3.sum(data) }
}

@bench fn blake2b_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard blake2.sum_b(data) }
}

@bench fn blake2s_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard blake2.sum_s(data) }
}

// The password hashes at small costs: a real one is 64 times this
// Argon2, 32 times this scrypt and 16 times this bcrypt.
@bench fn argon2id_1_mib_3_passes(n: int) {
    for _ in 0..n { discard argon2.id("password", "0123456789abcdef", 3, 1024, 1, 32) }
}

@bench fn argon2id_1_mib_3_passes_4_lanes(n: int) {
    for _ in 0..n { discard argon2.id("password", "0123456789abcdef", 3, 1024, 4, 32) }
}

@bench fn scrypt_n_1024_r_8(n: int) {
    for _ in 0..n { discard scrypt.derive("password", "0123456789abcdef", 1024, 8, 1, 32) }
}

@bench fn bcrypt_cost_8(n: int) {
    for _ in 0..n { discard bcrypt.hash_with_salt("password", 8, "0123456789abcdef") }
}

@bench fn password_verify_refused(n: int) {
    for _ in 0..n { discard password.verify("pw", "$argon2id$v=19$m=4194304,t=3,p=4$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaA") }
}

@bench fn hex_encode_1k(n: int) {
    let data = strings.repeat("\x7f", 1024)
    for _ in 0..n { discard hex.encode(data) }
}

@bench fn split_join_100(n: int) {
    let line = strings.join(words(100), ",")
    for _ in 0..n { discard strings.join(strings.split(line, ","), ";") }
}

@bench fn to_upper_1k(n: int) {
    let text = strings.repeat("mixed Case text ", 64)
    for _ in 0..n { discard strings.to_upper(text) }
}

@bench fn map_insert_get_1k(n: int) {
    let ws = words(1000)
    for _ in 0..n {
        var m = Map[string, int]()
        for i in 0..ws.len() { m.insert((ws.get(i) or "").copy(), int(i)) }
        var hits = 0
        for i in 0..ws.len() { if m.contains(ws.get(i) or "") { hits += 1 } }
        if size(hits) != ws.len() { panic("map") }
    }
}

@bench fn list_sort_1k(n: int) {
    for _ in 0..n {
        var xs = List[int]()
        var v = 12345
        for _ in 0..1000 {
            v = (v * 1103515245 + 12345) % 2147483648
            xs.push(v)
        }
        xs.sort(fn(a, b) => a < b)
    }
}

@bench fn regex_find_all_1k(n: int) {
    let re = regex.compile("[a-z]+[0-9]+") or panic("regex")
    let text = strings.join(words(200), " ")
    for _ in 0..n { if re.find_all(text).len() != 200 { panic("regex") } }
}

// Where matches are few: 64 KiB of prose and one match at its end,
// so the time is in getting to where a match can start.
@bench fn regex_find_all_sparse_64k(n: int) {
    let re = regex.compile("\\d+-\\d+") or panic("regex")
    let text = f"{bench_text(1 << 16)} tel 555-0199"
    for _ in 0..n { if re.find_all(text).len() != 1 { panic("regex") } }
}

@bench fn json_parse_1k(n: int) {
    var sb = strbuf()
    sb.push("[")
    for i in 0..60 {
        if i > 0 { sb.push(",") }
        sb.push(f"{{\"id\": {i}, \"name\": \"item{i}\", \"ok\": true}}")
    }
    sb.push("]")
    let text = sb.into_string()
    for _ in 0..n { discard json.parse(text) or panic("json") }
}

// The ciphers over 64 KiB under kept keys: MiB/s is 62.5e6 / (ns/op).
let cipher_key = "0123456789abcdef0123456789abcdef"

@bench fn chacha20poly1305_seal_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard chacha20poly1305.seal(cipher_key, "0123456789ab", data, "") }
}

@bench fn aes256gcm_seal_64k(n: int) {
    let c = aesgcm.new(cipher_key) or panic("aesgcm")
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard c.seal("0123456789ab", data, "") }
}

@bench fn aes256_ctr_64k(n: int) {
    let c = aes.new(cipher_key) or panic("aes")
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard c.ctr("0123456789abcdef", data) }
}

// Curve25519 under fixed keys: operations per second is 1e9 / (ns/op).
let curve_secret = "0123456789abcdef0123456789abcdef"

@bench fn x25519_shared(n: int) {
    let peer = x25519.public_key("fedcba9876543210fedcba9876543210") or panic("x25519")
    for _ in 0..n { discard x25519.shared(curve_secret, peer) }
}

@bench fn ed25519_sign_64_bytes(n: int) {
    let s = ed25519.signer(curve_secret) or panic("ed25519")
    let msg = strings.repeat("x", 64)
    for _ in 0..n { discard s.sign(msg) }
}

@bench fn ed25519_verify_64_bytes(n: int) {
    let s = ed25519.signer(curve_secret) or panic("ed25519")
    let msg = strings.repeat("x", 64)
    let sig = s.sign(msg)
    let public = s.public_key()
    for _ in 0..n { discard ed25519.verify(public, msg, sig) }
}

// The compression formats over a megabyte of generated text; MiB/s is
// 1e9 / (ns/op) for these. The frames the decoders read are made once,
// outside the loop: by zstd and lz4 here, and for xz and bzip2, which
// only decompress, small files made by the tools themselves and read
// over and over.
fn bench_text(n: size) -> string {
    let words = strings.split("the of and a to in is it that was he for on are with as his they be at one have this from or had by word but what some we can out other were all there when up use your how said an each she which do their time if will way about many then them", " ")
    var state: u64 = 30
    var sb = strbuf()
    while sb.len() < n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push(words[size(state >> 33) % words.len()])
        sb.push(if state >> 60 == 0 { ".\n" } else { " " })
    }
    return sb.into_string()
}

@bench fn zstd_decompress_1m(n: int) {
    let packed = zstd.compress(bench_text(1 << 20), 3)
    for _ in 0..n { discard zstd.decompress(packed) }
}

@bench fn zstd_compress_1m_level_1(n: int) {
    let text = bench_text(1 << 20)
    for _ in 0..n { discard zstd.compress(text, 1) }
}

@bench fn zstd_compress_1m_level_3(n: int) {
    let text = bench_text(1 << 20)
    for _ in 0..n { discard zstd.compress(text, 3) }
}

@bench fn lz4_decompress_1m(n: int) {
    let packed = lz4.compress(bench_text(1 << 20))
    for _ in 0..n { discard lz4.decompress(packed) }
}

@bench fn lz4_compress_1m(n: int) {
    let text = bench_text(1 << 20)
    for _ in 0..n { discard lz4.compress(text) }
}

// 1500 bytes of text by `xz -6`, and by `bzip2 -9`: each decoded seven
// hundred times is about a megabyte.
let bench_xz: string = "fd377a585a000004e6d6b4460200210116000000742fe5a3e005dc027c5d003a1bc005921c69466e8690c1d29ede9b62ec6e866ea1255471ebd73fa8c33f4c8024d9c52badabe3fb947ac97568a1f1b0f790e9d4cc4039ed5ff32b67bc6567c423f4603a03899211e7b38633b9f90c39d9933400d1b460eee130b10afedfc962393c275d5fe7d5becb28fd84d7d7c43295dfadcc19a9354e4cabdf89754bc5714001a31d5321528161105e358335ccf3f1f15b92581e7543226ff8124ce708c80301f6e65cb2d8d98cb83e25f8f615eba7ea9bf7233d0ef09a5b0c65242068871f3f1a0598017629eb0a30b806462ee72b9fd40baac6fdc55ecc2ce56620fbc0b3b1c0414d5a3ebb0ebbe72415327e4117a197a9091d75c2b1d79d49a5f1fefdc24141d0c9443cc7169c1f09b9bba2b10a359950f2966ca334b22e5ca8afbb764738e2a62e46b07ed9ae958df5b98c6700b60f20aaf7bc152ce3d2703921e8e183f3120484fa5d9485b399b62768703a33b7ead33dc08348713112c826a944dc1ddc5c506905f06112a4c07653a5a0a150b4829b92e12918d1b813f56bbd4238e2cee519547ab9d43178dc8fe5de88105b17d5ae843fd5971a9adae1ed35dd6a35c145e74966b4315667403f6899812ec7e2d73a3b3383ac2ffa509514925398f65ac79822d1a836551eca12cd2d1e0d73162069bc9b952a0cb8a7a4b13c61637d382609bee5e34d4e0e9ba08b7ff8af74b3777f21eb1531ed5d3203d01205e5d76c5a5af1c5f8d090fac9b05beffc48e17b56833480598f558eda3b759527d01d57ec05d73b59ed1570d1ec7cd4797eff96f58583d7735d0a5ec935c471bda9440c44f6f9f1f33cef1252e94868cbaab821dfbcdb5dfdcc7ff003fee0b4c171c05e94ae7cb9b866b911643de7ef7251d87d421d0ae48c8876a4af003aa44865302c27f000019805dd0b00002641eb22b1c467fb020000000004595a"
let bench_bzip2: string = "425a6839314159265359488575dd0002a8d180001040013f67dfa04002c14e6474a0354fd09e822287a80353c991423400094f4a286134c02085149a232653d4f5030e80aaf7eb1bbe7ab6cf1f328fa59cc6305eebf86f10833f78f0ecc38629bb0af5cc0665b4147f4b60266dacedef4c15f6fc3e79435805bb79747c5e3974fdb2541e4ef5da83c51107842230eafc2a7842adb076bba091b3136ed294f4a2f399594c308c2a1cddd64a8f23d70e50dad5098e417958d83d1224f6cd4eeb1095971070349d736846d9a4a21e59d5ba62dd73935a1ab8c98c8f1db09195144522ae2319f0407e9f4faa3bcd765ae7dafb93ba7543b86a7c49a248a5fc65f7d6cc8395a2228754c7c0ca71039fca2a2beef31b954b44a282a08b19b0e058dd7c34f5fb808607ab22e366132ca30dd1044a0ca113c7510964866944e91612d93150e951115407d1e9aae17c4521faf25253ba0751e1ac36729fa830ca311e262985648d6a38c4ec9e4375e8f45c4f4372c4d0417ae40cf00473f822228887babc045516f790db275a1dc76db4c722b3768db65867b07ec8e53f14f0b82789f8d1524f80c1f837c69bd27faab4fd091d5454641b4142c966d181035a546624fb53a3a9312c5d4391652d9a8a36b32c93089b30cc7510e464ef050ae0c2df51455105c8c9aaf10154a534ba711da9f9a5aed1b9b703ff177245385090488575dd"

@bench fn xz_decompress_1m(n: int) {
    let packed = hex.decode(bench_xz) or panic("hex")
    for _ in 0..n * 700 { discard xz.decompress(packed) }
}

@bench fn bzip2_decompress_1m(n: int) {
    let packed = hex.decode(bench_bzip2) or panic("hex")
    for _ in 0..n * 700 { discard bzip2.decompress(packed) }
}

@bench fn xxh64_1m(n: int) {
    let data = strings.repeat("x", 1 << 20)
    for _ in 0..n { discard xxhash.sum64(data, 0) }
}

// Mem gathers an archive in memory.
struct Mem {
    sb: strbuf
}

fn (m: inout Mem) write(data: string) -> Result[(), io.Error] {
    m.sb.push(data)
    return Ok(())
}

// A thousand members of a kilobyte each, written and read back.
@bench fn tar_write_read_1m(n: int) {
    let body = strings.repeat("x", 1024)
    for _ in 0..n {
        var w = tar.writer(Mem{ sb: strbuf() })
        for i in 0..1000 { w.add(tar.file(f"dir/file-{i}", 0), body) or panic("tar") }
        w.close() or panic("tar")
        var r = tar.reader(Mem2{ data: w.sink().sb.copy().into_string(), pos: 0 })
        var count = 0
        while let Some(_) = r.next() or panic("tar") { count += 1 }
        if count != 1000 { panic("tar: members lost") }
    }
}

struct Mem2 {
    data: string
    pos: size
}

fn (m: inout Mem2) read(max: size) -> Result[string, io.Error] {
    var k = m.data.len() - m.pos
    if k > max { k = max }
    let out = m.data[m.pos..m.pos + k].copy()
    m.pos += k
    return Ok(out)
}

@bench fn zip_write_read_1m(n: int) {
    let body = strings.repeat("x", 1024)
    for _ in 0..n {
        var w = zip.writer(Mem{ sb: strbuf() })
        for i in 0..1000 { w.add(zip.member(f"dir/file-{i}"), body) or panic("zip") }
        w.close() or panic("zip")
        let a = zip.read(w.sink().sb.copy().into_string()) or panic("zip")
        for i in 0..a.entries.len() { discard a.read_entry(i) or panic("zip") }
    }
}
