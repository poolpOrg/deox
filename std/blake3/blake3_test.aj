import "hex"
import "hmac"
import "io"
import "random"
import "sha256"
import "strings"

// The official test vectors (test_vectors/test_vectors.json of the
// BLAKE3 repository), which were checked to agree with the Rust
// library through its Python binding and with b3sum before they were
// copied here. Byte i of an input is i mod 251; the key and the context
// are the two strings below. `digests` holds the first 32 bytes of the
// output for every length the vectors cover, `extended` all 131 bytes
// they give for a few of them.
let vector_key = "whats the Elvish word for friend"
let vector_context = "BLAKE3 2019-12-27 16:29:52 test vectors context"

struct Known {
    n: size
    plain: string
    keyed: string
    derived: string
}

fn input(n: size) -> string {
    mut sb = strbuf()
    for i in 0..n { sb.push_byte(u8.truncate(i % 251)) }
    return sb.into_string()
}

// The index in digests of the vector for an input of n bytes.
fn vector(n: size) -> size {
    for i in 0..digests.len() {
        if digests[i].n == n { return i }
    }
    panic(f"no vector for {n} bytes")
}

fn keyed_hasher() -> Hasher {
    return new_keyed(vector_key) or panic("the vector key is 32 bytes")
}

@test fn official_vectors() {
    for i in 0..digests.len() {
        let n = digests[i].n
        let data = input(n)
        assert(hex_sum(data) == digests[i].plain, f"hash of {n} bytes: {hex_sum(data)}")
        let tag = keyed(vector_key, data) or panic("the vector key is 32 bytes")
        assert(hex.encode(tag) == digests[i].keyed, f"keyed hash of {n} bytes: {hex.encode(tag)}")
        let key = derive_key(vector_context, data)
        assert(hex.encode(key) == digests[i].derived, f"derived key of {n} bytes: {hex.encode(key)}")
        assert(sum(data).len() == digest_size && tag.len() == 32 && key.len() == 32, "32 raw bytes")
    }
}

@test fn official_extended_output() {
    for i in 0..extended.len() {
        let n = extended[i].n
        let data = input(n)
        mut h = new()
        h.update(data)
        assert(hex.encode(h.sum_len(131)) == extended[i].plain, f"131 bytes of hash of {n} bytes")
        mut k = keyed_hasher()
        k.update(data)
        assert(hex.encode(k.sum_len(131)) == extended[i].keyed, f"131 bytes of keyed hash of {n} bytes")
        assert(hex.encode(derive_key_len(vector_context, data, 131)) == extended[i].derived, f"131 bytes of derived key of {n} bytes")
        // The 32-byte digest is the start of the long output.
        assert(h.hex_sum() == extended[i].plain[..64], f"sum of {n} bytes is a prefix")
    }
}

// A megabyte and a byte is a tree eleven levels deep with a lone chunk
// on its right edge; the answers are the Rust library's and b3sum's.
@test fn a_deep_tree() {
    let data = input(1048577)
    assert(hex_sum(data) == "2f053cd7472cf0cd2f9adaf45c1180255b91b9a865404a63671a0ee5f792ed33", hex_sum(data))
    mut k = keyed_hasher()
    k.update(data)
    assert(k.hex_sum() == "a0c8e093827da3e07e22fa684eb60fc1600cf44c5036c80fb0b587d0f39ef421", k.hex_sum())
    let key = derive_key(vector_context, data)
    assert(hex.encode(key) == "e00afb385303a8c7372a0f98b54d76771aaf9770ed42115e20f77d9cb7fc778f", hex.encode(key))
}

// Every way of cutting an input of up to three chunks in two, with an
// empty update at the cut.
@test fn every_split_gives_the_same_digest() {
    let lengths: [18]size = [
        0,    1,    2,    63,   64,   65,   127,  128,  129,
        1023, 1024, 1025, 2047, 2048, 2049, 3071, 3072, 3073,
    ]
    let all = input(3073)
    for li in 0..lengths.len() {
        let n = lengths[li]
        let data = all[..n]
        let whole = sum(data)
        for cut in 0..n + 1 {
            mut h = new()
            h.update(data[..cut])
            h.update("")
            h.update(data[cut..])
            assert(h.sum() == whole, f"{n} bytes cut at {cut}")
        }
    }
}

@test fn every_split_in_the_other_modes() {
    let data = input(2049)
    mut k = keyed_hasher()
    k.update(data)
    let tag = k.sum()
    let key = derive_key("a test context", data)
    for cut in 0..data.len() + 1 {
        mut a = keyed_hasher()
        a.update(data[..cut])
        a.update(data[cut..])
        assert(a.sum() == tag, f"keyed, cut at {cut}")
        mut b = new_derive_key("a test context")
        b.update(data[..cut])
        b.update(data[cut..])
        assert(b.sum() == key, f"derive, cut at {cut}")
    }
}

@test fn one_byte_at_a_time() {
    let data = input(3073)
    mut h = new()
    for i in 0..data.len() {
        // The digest of every prefix on the way, at the lengths the
        // vectors know.
        if i == 1023 { assert(h.hex_sum() == digests[vector(1023)].plain, "1023 bytes in") }
        if i == 1024 { assert(h.hex_sum() == digests[vector(1024)].plain, "1024 bytes in") }
        if i == 1025 { assert(h.hex_sum() == digests[vector(1025)].plain, "1025 bytes in") }
        if i == 2048 { assert(h.hex_sum() == digests[vector(2048)].plain, "2048 bytes in") }
        if i == 3072 { assert(h.hex_sum() == digests[vector(3072)].plain, "3072 bytes in") }
        h.update(data[i..i + 1])
    }
    assert(h.hex_sum() == digests[vector(3073)].plain, "3073 bytes, a byte at a time")
}

// Pieces of random sizes, empty ones among them, from a seeded
// generator, over the two largest vectors.
@test fn random_splits() {
    mut rng = random.seed(20261119)
    for round in 0..40 {
        let which = if round % 2 == 0 { vector(31744) } else { vector(102400) }
        let data = input(digests[which].n)
        let limit = if round % 4 < 2 { 200 } else { 5000 }
        mut h = new()
        mut k = keyed_hasher()
        mut d = new_derive_key(vector_context)
        mut at: size = 0
        while at < data.len() {
            mut step = size(rng.below(limit))
            if rng.chance(0.1) { step = 0 }
            let end = if at + step > data.len() { data.len() } else { at + step }
            h.update(data[at..end])
            k.update(data[at..end])
            d.update(data[at..end])
            at = end
        }
        assert(h.hex_sum() == digests[which].plain, f"round {round}: hash")
        assert(k.hex_sum() == digests[which].keyed, f"round {round}: keyed hash")
        assert(d.hex_sum() == digests[which].derived, f"round {round}: derived key")
    }
}

@test fn sum_does_not_end_the_hash() {
    let data = input(8193)
    mut h = new()
    mut at: size = 0
    mut step: size = 1
    while at < data.len() {
        let end = if at + step > data.len() { data.len() } else { at + step }
        h.update(data[at..end])
        at = end
        assert(h.sum() == sum(data[..at]), f"the digest after {at} bytes")
        assert(h.sum() == h.sum(), "asking twice")
        step = step * 3 % 331 + 1
    }
    assert(h.hex_sum() == digests[vector(8193)].plain, "and the whole")
}

@test fn output_of_any_length() {
    mut h = new()
    h.update(input(2049))
    let long = h.sum_len(1000)
    assert(long.len() == 1000, "1000 bytes")
    // The 1000 bytes that b3sum --length 1000 prints, by their SHA-256.
    assert(sha256.hex_sum(long) == "a00f1717a95e7eba0a7a9cdb364df59600c06fa964a8f4aeef5fead296ca4be2", "the long output")
    assert(hex.encode(long[..131]) == extended[5].plain, "which starts as the vector does")
    let sizes: [8]size = [0, 1, 31, 32, 33, 64, 65, 1000]
    for i in 0..sizes.len() {
        let n = sizes[i]
        let out = h.sum_len(n)
        assert(out.len() == n && out == long[..n], f"sum_len({n}) is the first {n} bytes")
    }
    assert(h.sum_len(32) == h.sum(), "sum is sum_len(32)")
}

@test fn xof_reads_in_pieces() {
    mut h = new_keyed(vector_key) or panic("the vector key is 32 bytes")
    h.update(input(1025))
    let whole = h.sum_len(1000)
    assert(hex.encode(whole[..131]) == extended[4].keyed, "the keyed output of 1025 bytes")
    for piece in 1..size(200) {
        mut out = h.xof()
        mut got = strbuf()
        while got.len() < 1000 {
            let want = if 1000 - got.len() < piece { 1000 - got.len() } else { piece }
            let part = out.take(want)
            assert(part.len() == want, "a piece of the size asked for")
            got.push(part)
        }
        assert(got.into_string() == whole, f"pieces of {piece}")
        assert(out.position() == 1000, "the position follows")
    }
    mut out = h.xof()
    assert(out.take(0) == "" && out.position() == 0, "nothing asked, nothing moved")
    assert(out.take(32) == h.sum(), "the first 32 bytes are the digest")
    // A snapshot: what the hasher is fed afterwards does not reach it.
    h.update("more")
    assert(out.take(968) == whole[32..], "the rest, after the hasher moved on")
}

@test fn xof_seeks() {
    mut h = new()
    h.update(input(1024))
    let whole = h.sum_len(1000)
    mut out = h.xof()
    let offsets: [9]size = [0, 1, 63, 64, 65, 100, 127, 128, 900]
    for i in 0..offsets.len() {
        let at = offsets[i]
        out.seek(u64(at))
        assert(out.take(70) == whole[at..at + 70], f"70 bytes from offset {at}")
        assert(out.position() == u64(at + 70), "the position after a read")
    }
    out.seek(999)
    out.seek(5)
    assert(out.take(3) == whole[5..8], "backwards")

    // Far offsets, where the block counter passes 32 bits and where it
    // ends; the answers are the Rust library's.
    mut abc = new()
    abc.update("abc")
    mut far = abc.xof()
    far.seek(100)
    assert(hex.encode(far.take(40)) == "3384f2f11d38879c985d47003804b905f0c38975e28d36804bb60d8c3036536a35fb881af2a7b0a8", "from offset 100")
    far.seek(1 << 40)
    assert(hex.encode(far.take(40)) == "b451bdc051242a4feea131458ace7c872b50d63cbd1058143a536562615ac9defa0248f365106e94", "from offset 2^40")
    far.seek(0xFFFF_FFFF_FFFF_FFF5)
    assert(hex.encode(far.take(10)) == "95b66b52ef72f23a0258", "the last ten bytes")
    assert(far.take(10) == "" && far.position() == 0xFFFF_FFFF_FFFF_FFFF, "and then the end")
    far.seek(0xFFFF_FFFF_FFFF_FFF5)
    assert(far.take(1000).len() == 10, "a read across the end is cut short")
}

@test fn a_key_must_be_32_bytes() {
    let lengths: [5]size = [0, 1, 31, 33, 64]
    for i in 0..lengths.len() {
        let key = strings.repeat("k", lengths[i])
        match new_keyed(key) {
            Ok(_)  => panic(f"a key of {lengths[i]} bytes was accepted")
            Err(e) => assert(e.message() == f"a BLAKE3 key is 32 bytes, not {lengths[i]}", e.message())
        }
        match keyed(key, "data") {
            Ok(_)             => panic(f"keyed took a key of {lengths[i]} bytes")
            Err(KeyLength(n)) => assert(n == lengths[i], "the error carries the length")
        }
    }
    assert(key_size == 32 && block_size == 64 && chunk_size == 1024 && digest_size == 32, "the sizes")
}

@test fn the_modes_differ() {
    let key = strings.repeat("\x00", 32)
    let inputs: [4]string = ["", "abc", vector_key.copy(), input(1500)]
    for i in 0..inputs.len() {
        let plain = sum(inputs[i])
        let tag = keyed(key, inputs[i]) or panic("32 bytes")
        let derived = derive_key("", inputs[i])
        assert(plain != tag && plain != derived && tag != derived, f"input {i}")
        assert(derive_key("context a", inputs[i]) != derive_key("context b", inputs[i]), "the context counts")
        let other = keyed(vector_key, inputs[i]) or panic("32 bytes")
        assert(!hmac.equal(tag, other), "the key counts")
        assert(hmac.equal(tag, keyed(key, inputs[i]) or panic("32 bytes")), "the same key, the same tag")
    }
    assert(hex_sum("abc") == "6437b3ac38465133ffb63b75273a8db548c558465d79db03fd359c6cd5bd9d85", hex_sum("abc"))
    let tag = keyed(vector_key, "abc") or panic("32 bytes")
    assert(hex.encode(tag) == "157f8b4b104070014ab0b3b7aff364f794e010e92b1c976318e892f380b53406", hex.encode(tag))
    let derived = derive_key("example.com 2026 session key", "abc")
    assert(hex.encode(derived) == "4c5ac7cc954534135f1b9de80e710ef9d25ab2419d2a4d058166ea6c889d99ca", hex.encode(derived))
}

struct Chunks { data: string, pos: size }

fn (c: inout Chunks) read(max: size) -> Result[string, io.Error] {
    if c.pos >= c.data.len() { return Ok("") }
    mut n = if max < 7 { max } else { 7 }
    if c.pos + n > c.data.len() { n = c.data.len() - c.pos }
    let out = c.data[c.pos..c.pos + n].copy()
    c.pos += n
    return Ok(out)
}

fn feed[W: io.Writer](w: inout W, data: string) -> Result[(), io.Error] {
    return w.write(data)
}

fn pull[R: io.Reader](r: inout R, n: size) -> Result[string, io.Error] {
    return r.read(n)
}

@test fn a_writer_and_a_reader() -> Result[(), io.Error] {
    let data = input(5121)
    mut src = Chunks{ data: data.copy(), pos: 0 }
    mut h = new()
    let n = io.copy(&h, &src)?
    assert(n == 5121 && h.hex_sum() == digests[vector(5121)].plain, "a Reader copied into the hasher")
    mut w = new()
    feed(&w, data[..100])?
    feed(&w, data[100..])?
    assert(w.sum() == h.sum(), "written through the Writer bound")
    mut out = h.xof()
    let first = pull(&out, 40)?
    let second = pull(&out, 60)?
    assert(first + second == h.sum_len(100), "read through the Reader bound")
    return Ok(())
}

@test fn arrays_in_and_out_and_the_descriptor() {
    let data = input(2 * chunk_size + 70)
    mut raw = List[u8]()
    for i in 0..data.len() { raw.push(data[i]) }
    mut n: size = 0
    while n <= data.len() {
        let whole = sum(data[..n])
        // The same bytes from a slice, alone and after a string.
        mut h = new()
        h.update_bytes(raw[..n])
        assert(h.sum() == whole, f"{n} bytes from a slice")
        let cut = n * 5 / 7
        mut mixed = new()
        mixed.update(data[..cut])
        mixed.update_bytes(raw[cut..n])
        mixed.update_bytes(raw[n..n])
        assert(mixed.sum() == whole, f"{n} bytes, a slice from {cut}")
        // sum_into writes the 32 bytes and nothing after them.
        mut out = [64]u8{}
        for i in 0..size(64) { out[i] = 0xA5 }
        h.sum_into(&out)
        for i in 0..size(64) {
            let want: u8 = if i < 32 { whole[i] } else { 0xA5 }
            assert(out[i] == want, f"byte {i} of sum_into after {n} bytes")
        }
        n += if n < 200 { 1 } else { 61 }
    }
    assert(hash.block_size() == block_size && hash.digest_size() == digest_size, "the descriptor's sizes")
    mut h = hash.copy()
    h.update("abc")
    assert(h.sum() == sum("abc") && hash.sum() == sum(""), "a descriptor is a fresh hasher")
}

@bench fn hash_1k(n: int) {
    let data = strings.repeat("x", 1024)
    for _ in 0..n { discard sum(data) }
}

@bench fn hash_64k(n: int) {
    let data = strings.repeat("x", 65536)
    for _ in 0..n { discard sum(data) }
}

@bench fn keyed_64_bytes(n: int) {
    let data = strings.repeat("x", 64)
    for _ in 0..n { discard keyed(vector_key, data) }
}

let digests: [35]Known = [
    Known{ n: 0, plain: "af1349b9f5f9a1a6a0404dea36dcc9499bcb25c9adc112b7cc9a93cae41f3262", keyed: "92b2b75604ed3c761f9d6f62392c8a9227ad0ea3f09573e783f1498a4ed60d26", derived: "2cc39783c223154fea8dfb7c1b1660f2ac2dcbd1c1de8277b0b0dd39b7e50d7d" },
    Known{ n: 1, plain: "2d3adedff11b61f14c886e35afa036736dcd87a74d27b5c1510225d0f592e213", keyed: "6d7878dfff2f485635d39013278ae14f1454b8c0a3a2d34bc1ab38228a80c95b", derived: "b3e2e340a117a499c6cf2398a19ee0d29cca2bb7404c73063382693bf66cb06c" },
    Known{ n: 2, plain: "7b7015bb92cf0b318037702a6cdd81dee41224f734684c2c122cd6359cb1ee63", keyed: "5392ddae0e0a69d5f40160462cbd9bd889375082ff224ac9c758802b7a6fd20a", derived: "1f166565a7df0098ee65922d7fea425fb18b9943f19d6161e2d17939356168e6" },
    Known{ n: 3, plain: "e1be4d7a8ab5560aa4199eea339849ba8e293d55ca0a81006726d184519e647f", keyed: "39e67b76b5a007d4921969779fe666da67b5213b096084ab674742f0d5ec62b9", derived: "440aba35cb006b61fc17c0529255de438efc06a8c9ebf3f2ddac3b5a86705797" },
    Known{ n: 4, plain: "f30f5ab28fe047904037f77b6da4fea1e27241c5d132638d8bedce9d40494f32", keyed: "7671dde590c95d5ac9616651ff5aa0a27bee5913a348e053b8aa9108917fe070", derived: "f46085c8190d69022369ce1a18880e9b369c135eb93f3c63550d3e7630e91060" },
    Known{ n: 5, plain: "b40b44dfd97e7a84a996a91af8b85188c66c126940ba7aad2e7ae6b385402aa2", keyed: "73ac69eecf286894d8102018a6fc729f4b1f4247d3703f69bdc6a5fe3e0c8461", derived: "1f24eda69dbcb752847ec3ebb5dd42836d86e58500c7c98d906ecd82ed9ae47f" },
    Known{ n: 6, plain: "06c4e8ffb6872fad96f9aaca5eee1553eb62aed0ad7198cef42e87f6a616c844", keyed: "82d3199d0013035682cc7f2a399d4c212544376a839aa863a0f4c91220ca7a6d", derived: "be96b30b37919fe4379dfbe752ae77b4f7e2ab92f7ff27435f76f2f065f6a5f4" },
    Known{ n: 7, plain: "3f8770f387faad08faa9d8414e9f449ac68e6ff0417f673f602a646a891419fe", keyed: "af0a7ec382aedc0cfd626e49e7628bc7a353a4cb108855541a5651bf64fbb28a", derived: "dc3b6485f9d94935329442916b0d059685ba815a1fa2a14107217453a7fc9f0e" },
    Known{ n: 8, plain: "2351207d04fc16ade43ccab08600939c7c1fa70a5c0aaca76063d04c3228eaeb", keyed: "be2f5495c61cba1bb348a34948c004045e3bd4dae8f0fe82bf44d0da245a0600", derived: "2b166978cef14d9d438046c720519d8b1cad707e199746f1562d0c87fbd32940" },
    Known{ n: 63, plain: "e9bc37a594daad83be9470df7f7b3798297c3d834ce80ba85d6e207627b7db7b", keyed: "bb1eb5d4afa793c1ebdd9fb08def6c36d10096986ae0cfe148cd101170ce37ae", derived: "b6451e30b953c206e34644c6803724e9d2725e0893039cfc49584f991f451af3" },
    Known{ n: 64, plain: "4eed7141ea4a5cd4b788606bd23f46e212af9cacebacdc7d1f4c6dc7f2511b98", keyed: "ba8ced36f327700d213f120b1a207a3b8c04330528586f414d09f2f7d9ccb7e6", derived: "a5c4a7053fa86b64746d4bb688d06ad1f02a18fce9afd3e818fefaa7126bf73e" },
    Known{ n: 65, plain: "de1e5fa0be70df6d2be8fffd0e99ceaa8eb6e8c93a63f2d8d1c30ecb6b263dee", keyed: "c0a4edefa2d2accb9277c371ac12fcdbb52988a86edc54f0716e1591b4326e72", derived: "51fd05c3c1cfbc8ed67d139ad76f5cf8236cd2acd26627a30c104dfd9d3ff8a8" },
    Known{ n: 127, plain: "d81293fda863f008c09e92fc382a81f5a0b4a1251cba1634016a0f86a6bd640d", keyed: "c64200ae7dfaf35577ac5a9521c47863fb71514a3bcad18819218b818de85818", derived: "c91c090ceee3a3ac81902da31838012625bbcd73fcb92e7d7e56f78deba4f0c3" },
    Known{ n: 128, plain: "f17e570564b26578c33bb7f44643f539624b05df1a76c81f30acd548c44b45ef", keyed: "b04fe15577457267ff3b6f3c947d93be581e7e3a4b018679125eaf86f6a628ec", derived: "81720f34452f58a0120a58b6b4608384b5c51d11f39ce97161a0c0e442ca0225" },
    Known{ n: 129, plain: "683aaae9f3c5ba37eaaf072aed0f9e30bac0865137bae68b1fde4ca2aebdcb12", keyed: "d4a64dae6cdccbac1e5287f54f17c5f985105457c1a2ec1878ebd4b57e20d38f", derived: "938d2d4435be30eafdbb2b7031f7857c98b04881227391dc40db3c7b21f41fc1" },
    Known{ n: 1023, plain: "10108970eeda3eb932baac1428c7a2163b0e924c9a9e25b35bba72b28f70bd11", keyed: "c951ecdf03288d0fcc96ee3413563d8a6d3589547f2c2fb36d9786470f1b9d6e", derived: "74a16c1c3d44368a86e1ca6df64be6a2f64cce8f09220787450722d85725dea5" },
    Known{ n: 1024, plain: "42214739f095a406f3fc83deb889744ac00df831c10daa55189b5d121c855af7", keyed: "75c46f6f3d9eb4f55ecaaee480db732e6c2105546f1e675003687c31719c7ba4", derived: "7356cd7720d5b66b6d0697eb3177d9f8d73a4a5c5e968896eb6a689684302706" },
    Known{ n: 1025, plain: "d00278ae47eb27b34faecf67b4fe263f82d5412916c1ffd97c8cb7fb814b8444", keyed: "357dc55de0c7e382c900fd6e320acc04146be01db6a8ce7210b7189bd664ea69", derived: "effaa245f065fbf82ac186839a249707c3bddf6d3fdda22d1b95a3c970379bcb" },
    Known{ n: 2048, plain: "e776b6028c7cd22a4d0ba182a8bf62205d2ef576467e838ed6f2529b85fba24a", keyed: "879cf1fa2ea0e79126cb1063617a05b6ad9d0b696d0d757cf053439f60a99dd1", derived: "7b2945cb4fef70885cc5d78a87bf6f6207dd901ff239201351ffac04e1088a23" },
    Known{ n: 2049, plain: "5f4d72f40d7a5f82b15ca2b2e44b1de3c2ef86c426c95c1af0b6879522563030", keyed: "9f29700902f7c86e514ddc4df1e3049f258b2472b6dd5267f61bf13983b78dd5", derived: "2ea477c5515cc3dd606512ee72bb3e0e758cfae7232826f35fb98ca1bcbdf273" },
    Known{ n: 3072, plain: "b98cb0ff3623be03326b373de6b9095218513e64f1ee2edd2525c7ad1e5cffd2", keyed: "044a0e7b172a312dc02a4c9a818c036ffa2776368d7f528268d2e6b5df191770", derived: "050df97f8c2ead654d9bb3ab8c9178edcd902a32f8495949feadcc1e0480c46b" },
    Known{ n: 3073, plain: "7124b49501012f81cc7f11ca069ec9226cecb8a2c850cfe644e327d22d3e1cd3", keyed: "68dede9bef00ba89e43f31a6825f4cf433389fedae75c04ee9f0cf16a427c95a", derived: "72613c9ec9ff7e40f8f5c173784c532ad852e827dba2bf85b2ab4b76f7079081" },
    Known{ n: 4096, plain: "015094013f57a5277b59d8475c0501042c0b642e531b0a1c8f58d2163229e969", keyed: "befc660aea2f1718884cd8deb9902811d332f4fc4a38cf7c7300d597a081bfc0", derived: "1e0d7f3db8c414c97c6307cbda6cd27ac3b030949da8e23be1a1a924ad2f25b9" },
    Known{ n: 4097, plain: "9b4052b38f1c5fc8b1f9ff7ac7b27cd242487b3d890d15c96a1c25b8aa0fb995", keyed: "00df940cd36bb9fa7cbbc3556744e0dbc8191401afe70520ba292ee3ca80abbc", derived: "aca51029626b55fda7117b42a7c211f8c6e9ba4fe5b7a8ca922f34299500ead8" },
    Known{ n: 5120, plain: "9cadc15fed8b5d854562b26a9536d9707cadeda9b143978f319ab34230535833", keyed: "2c493e48e9b9bf31e0553a22b23503c0a3388f035cece68eb438d22fa1943e20", derived: "7a7acac8a02adcf3038d74cdd1d34527de8a0fcc0ee3399d1262397ce5817f60" },
    Known{ n: 5121, plain: "628bd2cb2004694adaab7bbd778a25df25c47b9d4155a55f8fbd79f2fe154cff", keyed: "6ccf1c34753e7a044db80798ecd0782a8f76f33563accaddbfbb2e0ea4b2d024", derived: "b07f01e518e702f7ccb44a267e9e112d403a7b3f4883a47ffbed4b48339b3c34" },
    Known{ n: 6144, plain: "3e2e5b74e048f3add6d21faab3f83aa44d3b2278afb83b80b3c35164ebeca205", keyed: "3d6b6d21281d0ade5b2b016ae4034c5dec10ca7e475f90f76eac7138e9bc8f1d", derived: "2a95beae63ddce523762355cf4b9c1d8f131465780a391286a5d01abb5683a15" },
    Known{ n: 6145, plain: "f1323a8631446cc50536a9f705ee5cb619424d46887f3c376c695b70e0f0507f", keyed: "9ac301e9e39e45e3250a7e3b3df701aa0fb6889fbd80eeecf28dbc6300fbc539", derived: "379bcc61d0051dd489f686c13de00d5b14c505245103dc040d9e4dd1facab8e5" },
    Known{ n: 7168, plain: "61da957ec2499a95d6b8023e2b0e604ec7f6b50e80a9678b89d2628e99ada77a", keyed: "b42835e40e9d4a7f42ad8cc04f85a963a76e18198377ed84adddeaecacc6f3fc", derived: "11c37a112765370c94a51415d0d651190c288566e295d505defdad895dae2237" },
    Known{ n: 7169, plain: "a003fc7a51754a9b3c7fae0367ab3d782dccf28855a03d435f8cfe74605e7817", keyed: "ed9b1a922c046fdb3d423ae34e143b05ca1bf28b710432857bf738bcedbfa511", derived: "554b0a5efea9ef183f2f9b931b7497995d9eb26f5c5c6dad2b97d62fc5ac31d9" },
    Known{ n: 8192, plain: "aae792484c8efe4f19e2ca7d371d8c467ffb10748d8a5a1ae579948f718a2a63", keyed: "dc9637c8845a770b4cbf76b8daec0eebf7dc2eac11498517f08d44c8fc00d58a", derived: "ad01d7ae4ad059b0d33baa3c01319dcf8088094d0359e5fd45d6aeaa8b2d0c3d" },
    Known{ n: 8193, plain: "bab6c09cb8ce8cf459261398d2e7aef35700bf488116ceb94a36d0f5f1b7bc3b", keyed: "954a2a75420c8d6547e3ba5b98d963e6fa6491addc8c023189cc519821b4a1f5", derived: "af1e0346e389b17c23200270a64aa4e1ead98c61695d917de7d5b00491c9b0f1" },
    Known{ n: 16384, plain: "f875d6646de28985646f34ee13be9a576fd515f76b5b0a26bb324735041ddde4", keyed: "9e9fc4eb7cf081ea7c47d1807790ed211bfec56aa25bb7037784c13c4b707b0d", derived: "160e18b5878cd0df1c3af85eb25a0db5344d43a6fbd7a8ef4ed98d0714c3f7e1" },
    Known{ n: 31744, plain: "62b6960e1a44bcc1eb1a611a8d6235b6b4b78f32e7abc4fb4c6cdcce94895c47", keyed: "efa53b389ab67c593dba624d898d0f7353ab99e4ac9d42302ee64cbf9939a419", derived: "39772aef80e0ebe60596361e45b061e8f417429d529171b6764468c22928e28e" },
    Known{ n: 102400, plain: "bc3e3d41a1146b069abffad3c0d44860cf664390afce4d9661f7902e7943e085", keyed: "1c35d1a5811083fd7119f5d5d1ba027b4d01c0c6c49fb6ff2cf75393ea5db4a7", derived: "4652cff7a3f385a6103b5c260fc1593e13c778dbe608efb092fe7ee69df6e9c6" },
]

let extended: [8]Known = [
    Known{
        n: 0,
        plain: "af1349b9f5f9a1a6a0404dea36dcc9499bcb25c9adc112b7cc9a93cae41f3262e00f03e7b69af26b7faaf09fcd333050338ddfe085b8cc869ca98b206c08243a26f5487789e8f660afe6c99ef9e0c52b92e7393024a80459cf91f476f9ffdbda7001c22e159b402631f277ca96f2defdf1078282314e763699a31c5363165421cce14d",
        keyed: "92b2b75604ed3c761f9d6f62392c8a9227ad0ea3f09573e783f1498a4ed60d26b18171a2f22a4b94822c701f107153dba24918c4bae4d2945c20ece13387627d3b73cbf97b797d5e59948c7ef788f54372df45e45e4293c7dc18c1d41144a9758be58960856be1eabbe22c2653190de560ca3b2ac4aa692a9210694254c371e851bc8f",
        derived: "2cc39783c223154fea8dfb7c1b1660f2ac2dcbd1c1de8277b0b0dd39b7e50d7d905630c8be290dfcf3e6842f13bddd573c098c3f17361f1f206b8cad9d088aa4a3f746752c6b0ce6a83b0da81d59649257cdf8eb3e9f7d4998e41021fac119deefb896224ac99f860011f73609e6e0e4540f93b273e56547dfd3aa1a035ba6689d89a0",
    },
    Known{
        n: 1,
        plain: "2d3adedff11b61f14c886e35afa036736dcd87a74d27b5c1510225d0f592e213c3a6cb8bf623e20cdb535f8d1a5ffb86342d9c0b64aca3bce1d31f60adfa137b358ad4d79f97b47c3d5e79f179df87a3b9776ef8325f8329886ba42f07fb138bb502f4081cbcec3195c5871e6c23e2cc97d3c69a613eba131e5f1351f3f1da786545e5",
        keyed: "6d7878dfff2f485635d39013278ae14f1454b8c0a3a2d34bc1ab38228a80c95b6568c0490609413006fbd428eb3fd14e7756d90f73a4725fad147f7bf70fd61c4e0cf7074885e92b0e3f125978b4154986d4fb202a3f331a3fb6cf349a3a70e49990f98fe4289761c8602c4e6ab1138d31d3b62218078b2f3ba9a88e1d08d0dd4cea11",
        derived: "b3e2e340a117a499c6cf2398a19ee0d29cca2bb7404c73063382693bf66cb06c5827b91bf889b6b97c5477f535361caefca0b5d8c4746441c57617111933158950670f9aa8a05d791daae10ac683cbef8faf897c84e6114a59d2173c3f417023a35d6983f2c7dfa57e7fc559ad751dbfb9ffab39c2ef8c4aafebc9ae973a64f0c76551",
    },
    Known{
        n: 1023,
        plain: "10108970eeda3eb932baac1428c7a2163b0e924c9a9e25b35bba72b28f70bd11a182d27a591b05592b15607500e1e8dd56bc6c7fc063715b7a1d737df5bad3339c56778957d870eb9717b57ea3d9fb68d1b55127bba6a906a4a24bbd5acb2d123a37b28f9e9a81bbaae360d58f85e5fc9d75f7c370a0cc09b6522d9c8d822f2f28f485",
        keyed: "c951ecdf03288d0fcc96ee3413563d8a6d3589547f2c2fb36d9786470f1b9d6e890316d2e6d8b8c25b0a5b2180f94fb1a158ef508c3cde45e2966bd796a696d3e13efd86259d756387d9becf5c8bf1ce2192b87025152907b6d8cc33d17826d8b7b9bc97e38c3c85108ef09f013e01c229c20a83d9e8efac5b37470da28575fd755a10",
        derived: "74a16c1c3d44368a86e1ca6df64be6a2f64cce8f09220787450722d85725dea59c413264404661e9e4d955409dfe4ad3aa487871bcd454ed12abfe2c2b1eb7757588cf6cb18d2eccad49e018c0d0fec323bec82bf1644c6325717d13ea712e6840d3e6e730d35553f59eff5377a9c350bcc1556694b924b858f329c44ee64b884ef00d",
    },
    Known{
        n: 1024,
        plain: "42214739f095a406f3fc83deb889744ac00df831c10daa55189b5d121c855af71cf8107265ecdaf8505b95d8fcec83a98a6a96ea5109d2c179c47a387ffbb404756f6eeae7883b446b70ebb144527c2075ab8ab204c0086bb22b7c93d465efc57f8d917f0b385c6df265e77003b85102967486ed57db5c5ca170ba441427ed9afa684e",
        keyed: "75c46f6f3d9eb4f55ecaaee480db732e6c2105546f1e675003687c31719c7ba4a78bc838c72852d4f49c864acb7adafe2478e824afe51c8919d06168414c265f298a8094b1ad813a9b8614acabac321f24ce61c5a5346eb519520d38ecc43e89b5000236df0597243e4d2493fd626730e2ba17ac4d8824d09d1a4a8f57b8227778e2de",
        derived: "7356cd7720d5b66b6d0697eb3177d9f8d73a4a5c5e968896eb6a6896843027066c23b601d3ddfb391e90d5c8eccdef4ae2a264bce9e612ba15e2bc9d654af1481b2e75dbabe615974f1070bba84d56853265a34330b4766f8e75edd1f4a1650476c10802f22b64bd3919d246ba20a17558bc51c199efdec67e80a227251808d8ce5bad",
    },
    Known{
        n: 1025,
        plain: "d00278ae47eb27b34faecf67b4fe263f82d5412916c1ffd97c8cb7fb814b8444f4c4a22b4b399155358a994e52bf255de60035742ec71bd08ac275a1b51cc6bfe332b0ef84b409108cda080e6269ed4b3e2c3f7d722aa4cdc98d16deb554e5627be8f955c98e1d5f9565a9194cad0c4285f93700062d9595adb992ae68ff12800ab67a",
        keyed: "357dc55de0c7e382c900fd6e320acc04146be01db6a8ce7210b7189bd664ea69362396b77fdc0d2634a552970843722066c3c15902ae5097e00ff53f1e116f1cd5352720113a837ab2452cafbde4d54085d9cf5d21ca613071551b25d52e69d6c81123872b6f19cd3bc1333edf0c52b94de23ba772cf82636cff4542540a7738d5b930",
        derived: "effaa245f065fbf82ac186839a249707c3bddf6d3fdda22d1b95a3c970379bcb5d31013a167509e9066273ab6e2123bc835b408b067d88f96addb550d96b6852dad38e320b9d940f86db74d398c770f462118b35d2724efa13da97194491d96dd37c3c09cbef665953f2ee85ec83d88b88d11547a6f911c8217cca46defa2751e7f3ad",
    },
    Known{
        n: 2049,
        plain: "5f4d72f40d7a5f82b15ca2b2e44b1de3c2ef86c426c95c1af0b687952256303096de31d71d74103403822a2e0bc1eb193e7aecc9643a76b7bbc0c9f9c52e8783aae98764ca468962b5c2ec92f0c74eb5448d519713e09413719431c802f948dd5d90425a4ecdadece9eb178d80f26efccae630734dff63340285adec2aed3b51073ad3",
        keyed: "9f29700902f7c86e514ddc4df1e3049f258b2472b6dd5267f61bf13983b78dd5f9a88abfefdfa1e00b418971f2b39c64ca621e8eb37fceac57fd0c8fc8e117d43b81447be22d5d8186f8f5919ba6bcc6846bd7d50726c06d245672c2ad4f61702c646499ee1173daa061ffe15bf45a631e2946d616a4c345822f1151284712f76b2b0e",
        derived: "2ea477c5515cc3dd606512ee72bb3e0e758cfae7232826f35fb98ca1bcbdf27316d8e9e79081a80b046b60f6a263616f33ca464bd78d79fa18200d06c7fc9bffd808cc4755277a7d5e09da0f29ed150f6537ea9bed946227ff184cc66a72a5f8c1e4bd8b04e81cf40fe6dc4427ad5678311a61f4ffc39d195589bdbc670f63ae70f4b6",
    },
    Known{
        n: 31744,
        plain: "62b6960e1a44bcc1eb1a611a8d6235b6b4b78f32e7abc4fb4c6cdcce94895c47860cc51f2b0c28a7b77304bd55fe73af663c02d3f52ea053ba43431ca5bab7bfea2f5e9d7121770d88f70ae9649ea713087d1914f7f312147e247f87eb2d4ffef0ac978bf7b6579d57d533355aa20b8b77b13fd09748728a5cc327a8ec470f4013226f",
        keyed: "efa53b389ab67c593dba624d898d0f7353ab99e4ac9d42302ee64cbf9939a4193a7258db2d9cd32a7a3ecfce46144114b15c2fcb68a618a976bd74515d47be08b628be420b5e830fade7c080e351a076fbc38641ad80c736c8a18fe3c66ce12f95c61c2462a9770d60d0f77115bbcd3782b593016a4e728d4c06cee4505cb0c08a42ec",
        derived: "39772aef80e0ebe60596361e45b061e8f417429d529171b6764468c22928e28e9759adeb797a3fbf771b1bcea30150a020e317982bf0d6e7d14dd9f064bc11025c25f31e81bd78a921db0174f03dd481d30e93fd8e90f8b2fee209f849f2d2a52f31719a490fb0ba7aea1e09814ee912eba111a9fde9d5c274185f7bae8ba85d300a2b",
    },
    Known{
        n: 102400,
        plain: "bc3e3d41a1146b069abffad3c0d44860cf664390afce4d9661f7902e7943e085e01c59dab908c04c3342b816941a26d69c2605ebee5ec5291cc55e15b76146e6745f0601156c3596cb75065a9c57f35585a52e1ac70f69131c23d611ce11ee4ab1ec2c009012d236648e77be9295dd0426f29b764d65de58eb7d01dd42248204f45f8e",
        keyed: "1c35d1a5811083fd7119f5d5d1ba027b4d01c0c6c49fb6ff2cf75393ea5db4a7f9dbdd3e1d81dcbca3ba241bb18760f207710b751846faaeb9dff8262710999a59b2aa1aca298a032d94eacfadf1aa192418eb54808db23b56e34213266aa08499a16b354f018fc4967d05f8b9d2ad87a7278337be9693fc638a3bfdbe314574ee6fc4",
        derived: "4652cff7a3f385a6103b5c260fc1593e13c778dbe608efb092fe7ee69df6e9c6d83a3e041bc3a48df2879f4a0a3ed40e7c961c73eff740f3117a0504c2dff4786d44fb17f1549eb0ba585e40ec29bf7732f0b7e286ff8acddc4cb1e23b87ff5d824a986458dcc6a04ac83969b80637562953df51ed1a7e90a7926924d2763778be8560",
    },
]
