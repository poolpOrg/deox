import "hex"
import "io"
import "strings"

// Frames made by the zstd command (1.5.7) over the text and noise the
// functions below generate: at level 19 and at level 1 without a
// checksum, an empty input, a run, noise, a frame that declares a
// 128 MiB window (--long=27), a dictionary trained on four hundred
// pieces of the same kind of text (--train --maxdict=1500), and
// frames compressed with it and with a dictionary of raw content.
let by_zstd_19: string = "28b52ffd04689d2100c61b4310c03b60772656b826412935802020e4b03d003c003e000f422b6ed7101e5fbcb220288170305610f80f3163670c5e1ef62b7b495d365e8ac3cbb3f78a053664b9500fa5fef95e76b2f3d5bf47fd4b5787f6f803087d15adfa9df6fafbf898da5caeb00ecc6b4658166d6f6a220601cf986587100f7769a273f19a75ac32d2ccce518f9045efd4e7730421d58f203c0e827dcfb70963be0986921220145f26055d9d712b9b850b77b66fe3353369578af9b311ff82e0bb49793362c4203079ec148847da6ffa0121bb39b2648702d79bfaacf03ea66082872034042151b6000115842630458ab22030497ddfe54f214048fd5f101c6d339765ac182113df140c42f9b2629b1f59ae5407210381c0a8519e359314a5ce30062108c2301c09ca3d21185a1d93a43935aae88fd967555df8adc4f1f2ede555372d8623646935a50e38fc5629731f88721af580ef436cd4cfacd97720ef3814d05d0808f72399b48e2125b14b19ae647c961d1856aba4d35f8a0b8b4f592a7700357c829636a0889fba67c4de40acadf99efee6edd907c9b2a288bcf6de9ecbd05d035487590df2a9675baa76fa1e7c840be54dca9a6f26b2b4aa3a1352e537c1a6df9160415b3712d016fa34e520b05775f79fff4c295fdf641cad93043a4235989a3ab9665cd72083bf6f372316fce6fe05d33a29b34e591bbefec019f3798d7d3e04b7baacb27fe9edbc29bc1b38449c58d02d1eadc98972b04820a6a15484b4d5fe41b149612956616453047afa1253eb50d5c656627cb492acf970cdaa5d8de660e20e13819b2ba7eafd1f3cf1f88288066fe591e037e29549576c0acc144d2c729990e18910f23c3fe9394fab45826d578a51649e0149329a1ee041255997927a0b7980232c30c52a00aeb805b79f41c0f2640c06f418e0eff3f09768322794522d9fb6bbcec246b4be7110bb621f28d07974340c5e979be5e317cf59e95101a2f0bce7d7366a842db9dbf00d0b8e47ac422748fcd10fcb4e5261f8544f201085e3925984f394db0130638cd81ae0f613a709816db6782359469b2b1a3341e964b87559045b99fd2d9c15df9eff6c04f2cbc2119dc98bab9f20fc83b794af788c1ff71dc8ef750a8181fb6d19a98e088324e63026d75a2d4ece0bb33045ee54101a923234d9eb6c861c22cf953b034037c325e319b1fb93cd8d6d33427978012700aae4646bea028497f54f610494b6b81b582453a5de5c29807595c3bf8a21a2027b846445e4374725216b71571b214070ec99362041590c2609b27ee4e3c7b684b21412625cb8f7bacd74220137ce5149086e4b1d8aa6d77e398c508ab003847522cd3c57f8d834848301b1ca9e97fd8eb72cc4a63d1a8961630d9c9da5da190c107df049581717842d6aa6cd9e688a4cc07a9fab6da246a168922d011e74a6b173b7c22e4a33a318f5038158adacf65806da4550dfeb797ae8ff57a7b34092cb0cee27e9dd218ddd5ed5203ff2604be9d991615554ee43c1"
let by_zstd_1: string = "28b52ffd0048e528005a6b440e15a0352d06803cd9ed5f88a4052b645355d16fbfdc57d900df00e0008b4794ad27d366cea52ef9d6eda52e76683bcd62cde222b7238d1db8134d7444d916a85b51ed76b335574479979a94bac06db8e0c50ead68b7ef19d693e9361072b7db9281501b06a24b9d0a5d6f1dfa482dde3a741a02c1d48ed46db717dcb4d6bce447e0a12d5037d1449bdaccd96e626a688265de33ac769b9b0a043b332975ee7b86f7e45081a027d3a9d4b1dd5e8a3815da605d60209c61c3a84b1128efad4381907bc98b1d7aebd08651db91e602079c4d6b1baeed763b704f0eb5c1db8bdd9e0a6de66c81ba8bdd6e7053431bbc7deb7633e782e7069a1fa985699d0abd679860990dde476a31e06c2537ad0dadb966616a68cd2d302995643bd2ac791a36150866ce9aefc98fd4e2dc9395222eb9b588d62c02c1e00502c1322f6e25079cf5643a15fa482df6a4a949dd76e0aef9e247e0a149dd87dd96dc0edc92db998fc04381900a9de454e82dadcd9c878fd4e27a4fd6a42e10b258ed36d3b061d44413bdb8c15bd1e061b75ba02e104a11479a4d0d039166f1915aac68b7a5888fd42210b66e37783aa26c53e864e8521b466d18f51165971a70367817792a75ac58f064b703cea9d076e6c36e2f99c5c96e0361eb52c40544136d18950c1a466d25370c44973af752c436d86d2ab42974eea9502090baf564bac8dd345ca0699d86b76eb736258a5cf3ad432fae5914da30109d4a1d16a83b0da74028b59d09041b36ad0d8368a25321c099601934a93b1737180804cb6c2a0d17bbdd30ea3db90d8150eac5016794772a75bcf59e5c4fa66b52771a5edc10bad4a6862ef59e615317bbbde0a6d0801308432014881b4c928e283b953a069c8b7c7133a73eec763d9936752962c340b49d19e54d4a951ce56d5aef194ec326915287dd4e340b5cb378cf7029e2ad431b0a8423f0d0456eea223fecd64a1e2bdaeda29d79f1240a845475a3bcbcc84b115881b03514bac04b92cd9c429bd61508a6d0b99ba6429754eaf816d1b99740b0a280b399b30dc56e1503e120758160e67ce0d6a9d08a8a761b08c96e4fc380b329b461d45bdba1dd0edbada9a151de7666bb0fbb52db99499d0da58e0b1ce52d4e345120187aeb361092dc066f4db75b7352b719bcb70e6dbdb81d69ce3df7adf70cdb702a34ac769bb78802c10e70de9ad4bd1808868168439b399bda0e2f457c44d99a17d32c2675174479efc9358b1dfa083c84efc94020a53e528b54ea38992eb94972916b1603ce0180a4a8711c859851061965446486a4893a204242885112de104626a5cd8a6a908c9ff0915ea65fb1d51196604829f45fe7407f367a1b455c2246e1f4b101a40ed7b4d046864706d73fac89878ff4e4e91600ed0394067d43460c6e6bcc3eb4fb18f45c3aae1482ea3dbfa2385cb0dc4cc371016d2a513036df124a391c8b7ac5b8b1232f3afadf751672aabbbf7c2893750aac2075996b87c04ac86a4efb065c0ce3cc0b62dfa900b207489f2bd36ad6e091133ad3dba91f5c11df61fb2d5e090018d9c040c0762838011ab105c90f2a725e418a2184eac2106217bcba5a60ee9aa10e00032fa21d47c8619d00c09095ff1793022cf944d6cdfcc1ca58d98ec78cb3838be07e6d3fa283beb9ee91d797445c732648df4b92866a66db5f828218f0e7ae2181272ed4012c7a6e5411455d311c7353b9f640f050a43e3dac543eab8f46d8ffc621443f201b58ed7ed05173045d83e66620003b6485ce71a07825840833b7f49c1aaac807f449811bc0736015f54f327ba60c71a0a2a778ad841c0624c8a93dc1a901"
let by_zstd_empty: string = "28b52ffd240001000099e9d851"
let by_zstd_runs: string = "28b52ffd04584d0000106161010083d3032cd63c80d4"
let by_zstd_noise: string = "28b52ffd0458610900c4eab05d357007c632f3dbb48489924d552b08fe0c353a0d4a1f00acda2c463afbea67c5e8d2877c5e3bc397a659949ef8021e954e0a12274eb622b08d73211b49f82d05c6af4a39819631d9d73905d3926c4bb71a2b0123b62ed4f5db83b912d694f2f68d7bf7d4405904785961a89b14434a69b3c8cd9f3ddb8d6670b8477261fe24e7a95bf5c1bf6ef18dd669f4d48304c3e4c9a948a5c2882ff2cbcc657388c638d20f7459e231fae67832b5768ea0f5e68f476374ddce8e03cc811211610c48f4ef1d3b12f86dd389473ec7dcc6deadf0d5a88d99316ab9a8c2955864f05402028b21bc4673ce6733e2a264f44d8fadb0847ff8cf373a53793f85c6be45e4e0cd80fa090a1b440476809a61e3024e5389c13656f141b18e5b55451c1ea067753ef331b13024b6859e68b56c8c4e"
let by_zstd_long: string = "28b52ffd0488850900d6902a14b0256d405a6f1f9b20de4324b13b098c633aa22023002400240056ea0258adc99cba98b538342a759acd7da8b49cf384b7a15a13736371c7c79c30790583adc9eb7b75c40405025506829a914a8fa0522d6edcc461b1b9893d9d5f0abcacaf750684c4e597e0ada986dada98a9d47aa42dc0c984546a5a6b718140f9e1335c001b86bbd810d662384fe6f07c065e21be66bce261480b045a53e529e7a7552068316c0e30761ae70c07362020428318db03541031d300260ecba8e9113847b74b9ee067bb9c0e3efae1df6a457c9d43e2ba71e076f015280fe618ada822d004976eda8463450a8133c0f01cf81a10c877214c03bf6b7f8d0b28ff52c6000ff6663c28e143298987a17103ca4b6b411337944eb7be10253a70114483a0390de61d404974cd0b9d40b83d152b7810e42a63"
let trained_dict: string = "37a430ec54ca770c1e10d85248070cc3300c832b85b43249bf533a989c32c9263314334ce7476d330030509000a141d168f70000046092e20ee5e679122200000000000000000000000000000000000000000064d248ea34aa10010000000000000000000000010000000400000008000000616e7920736169642077696c6c20746f2077686963682061626f75742073616964206265206279207468656e207765726520796f757220736f6d6520776861742074686579206f722074686174207468656d20617320746865792073686520656163682020696e206561636820736f6d6520757020746861742074696d65206f7574207765726520776861742061207768696368206969722074696d65206f6e207468697320776f7264207768656e20696620776f72642077696c6c2065616368206f74686572206520666f72206f74686572206869732077617320616e207768696368206f66207468652061626f75742068617665206f6e2068656972207768656e20697320746865792074696d65207468656e20736f6d652073616964207768696368206861766520746e207468656e206561636820796f7572207768696368207768656e206d616e7920776861742073686520796f757220646f2065206861642074686520666f72207468657265207468697320776869636820627574206973207468617420796f7572206861652074686973207468656e2069732061626f75742074686174207768656e206275742074686973207768656e2061626f7574757420776179207468656d207468656d206861642077686174206f746865722e0a616e2066726f6d20776861742077657265206f7220686f772065616368206974207468656e20776869636820666f722061626f7574206172652077617320686973206920616e642061626f75742062757420736f6d652075736520612077696c6c207468657920746865726520616c6c207468652072652074696d6520776f72642066726f6d20796f75722061626f75742077686963682073616964207468697320686176652065207468617420776173207468656e207468656972206275742077686174206f662074696d65207761792077696c6c206f6e736f6d652074686579206f746865722068616420736f6d6520736f6d6520746861742074686174206861766520746865206220616e642074686569722061626f7574206f74686572206f6e652074686973206d616e79207765726520776f726420686f77792077686963682062792077617320776f726420746865726520746861742066726f6d2074686579207468657920776173206174207361696420776861742073686520776974682074686569722073686520616e20616c6c20776173206f74686572206f757420616e2061626f7574206865207768656e20617320626520736f6d652074696d65207468657265206861642077617920757420776f726420616e20617265207468656e2077696c6c20776861742061626f75742077696c6c207468617420616e6420686520736169642068616420776572652073686520746865697220686164206f7468657220736865207468656e207573652073652077657265207468656e20616e642063616e207468656e206f746865722077617320776861742077686174207468656e20627574207468657265206f74686572206174207468656e20686176652068697320696e207468697320746865697220697365206f6e65207468657920736f6d6520776869636820616e64207768656e20746865726520776179206d616e79207468656e206869732074686572652068697320746861742061626f75742065616368207468656d20746869732073616964207765726520686f77207468656e20746865207468657265206561636820746869732062652065616368206f75742074686579207468652074686572652061732074696d652077686963682077686963682074686569722e0a7468657265207768656e206f74686572207761732074686569722074686569722077686174206861766520776974682061626f75"
let by_zstd_dict: string = "28b52ffd6754ca770ce8026d0a00a3440aa85831dd4d97bfb4952ffd2044b5fbb2762fe8b9696b73b2fcf2f869dd56fcdbdd246fe6f6a6dcb60480a1b870cd31104056aa0e641d97c21a0198ed6bfdb8a3f923049eed0b4eabe8d4d2a23388b0bbd4192880d486b6e946118279ab0444bd026ff1a7b0ed2b21eee97b1be03f899216e8a704d61c65b2654252c39f6187162ffee97100bb6a84694021bd15813d2ccff62a82ad88ac35da17aebf10363fc169351de511a596712914f7e82a428a771c6ccfb78eb1af6114d78098e5b5dcec453b75f13cd07322054ab05269188247a5078c3472f26cb188185ae15811a256bbaad8078e5a72efc4b90d1c07594ed83f991e3f7f633e7f14c33eb272d3d284bf5dec817cb082c9c8e39eaae48064eca2369fb1f8efe8aabf1ff766cf9998be94458bb002bfce2b7770fdc4fe0f0cbf27167028a9a1f511c7bc225a38dfe6ea2a4cdbd836daf7a512192d8ee3f2"
let by_zstd_raw_dict: string = "28b52ffd64e8025d0c0066102914b0a70d409a2479af10219db6d99d04d2994e1404220023002300c458b64080677332ed59f54ef7de7a56b6c36d6f3d5e4847de1b4a3341dc7cb82b09474bf0268d53452a10e81996b924be9cab8e9bf0723a4ac4b998cec1f69073d0a347ae05b1a69b742a5b4c135e7a65eb724edb7b1d194d1663daf64c96336691b2bd3d204801d6d3a33c69e3a0dc5b15ea01823d656b3d1f6f0a59cf7865eabd1349e35db2ec016aa8819d966caaf60d10146414bb3b101063a96d316407c18db1240c82f739ec7bb959efa5139b0cc34c2e143302200c06a0c2fd280cae2da0608d5ab0b6d96a4a75a3611b27c11dd8d1350f99612abaabb8e1a1b2cb26e1df4a897941ca8e7c10b91569d39a7cfbcd2bd1df0459b83d183b8abd755a57b2dcae44ef4ce4bcd8754c1534f09c0c411851a6b218a6067fa9a30fc2db480e88c07ff6ea0cf15d79608c26240db1f4377ffebe2dfeb2f1f839c6cf67166b469f09afcffc9d39af445284d8dd8582855797dca807473befc235c578810164f3360b5f4c46250aaa66f4f218902d8ee3f2"

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("bad hex in a test")
}

// prose is about n bytes of words picked by a linear congruential
// generator; the fixtures hold the same text.
fn prose(seed: u64, n: size) -> string {
    let words = strings.split("the of and a to in is it that was he for on are with as his they be at one have this from or had by word but what some we can out other were all there when up use your how said an each she which do their time if will way about many then them", " ")
    mut state = seed
    mut sb = strbuf()
    while sb.len() < n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push(words[size(state >> 33) % words.len()])
        sb.push(if state >> 60 == 0 { ".\n" } else { " " })
    }
    return sb.into_string()
}

fn noise(seed: u64, n: size) -> string {
    mut state = seed
    mut sb = strbuf()
    for _ in 0..n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push_byte(u8.truncate(state >> 56))
    }
    return sb.into_string()
}

fn outcome(r: Result[string, Error]) -> string {
    return match r {
        Ok(s)  => f"accepted, {s.len()} bytes"
        Err(e) => e.message()
    }
}

fn same(got: string, want: string) {
    assert(got == want, got)
}

@test fn reads_frames_from_zstd() -> Result[(), Error] {
    assert(decompress(unhex(by_zstd_19))? == prose(1, 3000), "level 19: Huffman literals, tables of its own")
    assert(decompress(unhex(by_zstd_1))? == prose(1, 3000), "level 1, without a checksum")
    assert(decompress(unhex(by_zstd_empty))? == "", "an empty frame")
    assert(decompress(unhex(by_zstd_runs))? == strings.repeat("a", 5000), "a run")
    assert(decompress(unhex(by_zstd_noise))? == noise(2, 300), "a raw block")
    assert(decompress(unhex(by_zstd_long))? == prose(3, 600), "a window of 128 MiB declared")
    // Frames one after another, with frames to skip between them.
    let skip = "\x5a\x2a\x4d\x18\x05\x00\x00\x00hello"
    let joined = unhex(by_zstd_1) + skip + unhex(by_zstd_runs) + unhex(by_zstd_empty) + skip
    assert(decompress(joined)? == prose(1, 3000) + strings.repeat("a", 5000), "frames joined")
    return Ok(())
}

@test fn reads_frames_that_need_a_dictionary() -> Result[(), Error] {
    let d = dict(unhex(trained_dict))?
    assert(d.id != 0, "a trained dictionary has an id")
    assert(decompress_with(unhex(by_zstd_dict), 1 << 20, default_window_max, d)? == prose(7, 1000), "a trained dictionary")
    same(outcome(decompress(unhex(by_zstd_dict))), f"zstd: the frame needs the dictionary {d.id}")
    let raw = dict(prose(9, 700))?
    assert(raw.id == 0, "raw content has no id")
    assert(decompress_with(unhex(by_zstd_raw_dict), 1 << 20, default_window_max, raw)? == prose(7, 1000), "a dictionary of raw content")
    assert(fails(decompress(unhex(by_zstd_raw_dict))), "without it, matches reach before the start")
    same(outcome(decompress_with(unhex(by_zstd_dict), 1 << 20, default_window_max, raw)), f"zstd: the frame needs the dictionary {d.id}")
    // The same through a Reader.
    mut r = reader_with(Src{ data: unhex(by_zstd_dict), pos: 0, step: 7 }, default_window_max, d)
    assert(read_all(&r)? == prose(7, 1000), "a Reader with a dictionary")
    // A dictionary that is cut short is refused.
    let cut = unhex(trained_dict)
    assert(dict_fails(dict(cut[..40])), "a dictionary cut in its tables")
    return Ok(())
}

fn fails(r: Result[string, Error]) -> bool {
    return match r {
        Ok(_)  => false
        Err(_) => true
    }
}

fn dict_fails(r: Result[Dict, Error]) -> bool {
    return match r {
        Ok(_)  => false
        Err(_) => true
    }
}

fn inputs() -> List[string] {
    mut every = strbuf()
    for i in 0..768 { every.push_byte(u8.truncate(i)) }
    mut out = List[string]()
    out.push("")
    out.push("A")
    out.push("abc")
    out.push(prose(5, 200))
    out.push(prose(6, 70000))
    out.push(strings.repeat("a", 300000))
    out.push(strings.repeat("ab", 70000) + strings.repeat("xyz", 30000))
    out.push(every.into_string())
    out.push(noise(3, 150000))
    // Text with repeats inside the window and far outside a block.
    out.push(strings.repeat(prose(8, 90000) + noise(4, 3000), 3))
    // One byte over a block, and one under.
    out.push(prose(10, 131073)[..131073].copy())
    out.push(prose(11, 131073)[..131071].copy())
    return out
}

@test fn round_trips_at_every_level() -> Result[(), Error] {
    for data in inputs() {
        for level in 1..10 {
            let packed = compress(data, level)
            let back = decompress(packed)?
            assert(back == data, f"{data.len()} bytes at level {level}")
            if data.len() > 1000 && data[0] != 0 && data.len() != 150000 { assert(packed.len() < data.len(), f"{data.len()} bytes at level {level} shrink, not {packed.len()}") }
        }
    }
    // Noise does not grow by more than the frame and block headers.
    assert(compress(noise(3, 150000), 3).len() < 150000 + 30, "noise is stored")
    assert(compress(prose(6, 70000), 3).len() < 70000 * 2 / 5, "text shrinks to under two fifths")
    assert(compress(prose(6, 70000), 9).len() <= compress(prose(6, 70000), 1).len(), "level 9 is no larger than level 1")
    assert(compress("x", 0) == compress("x", default_level) && compress("x", 99) == compress("x", default_level), "levels out of range")
    return Ok(())
}

// Src reads a string in pieces of at most `step` bytes.
struct Src {
    data: string
    pos: size
    step: size
}

fn (s: inout Src) read(max: size) -> Result[string, io.Error] {
    mut n = s.data.len() - s.pos
    if n > max { n = max }
    if n > s.step { n = s.step }
    let out = s.data[s.pos..s.pos + n].copy()
    s.pos += n
    return Ok(out)
}

// Mem gathers what is written to it.
struct Mem {
    sb: strbuf
}

fn (m: inout Mem) write(data: string) -> Result[(), io.Error] {
    m.sb.push(data)
    return Ok(())
}

fn read_all(r: inout Reader[Src]) -> Result[string, Error] {
    mut sb = strbuf()
    loop {
        let piece = r.read_some(5000)?
        if piece.len() == 0 { break }
        sb.push(piece)
    }
    return Ok(sb.into_string())
}

@test fn a_reader_decodes_what_trickles_in() -> Result[(), Error] {
    let text = strings.repeat(prose(8, 90000) + noise(4, 3000), 3)
    let packed = compress(text, 3) + unhex(by_zstd_19) + compress("", 1)
    for step in [1, 13, 4096, 1 << 30] {
        mut r = reader(Src{ data: packed.copy(), pos: 0, step: size(step) })
        assert(read_all(&r)? == text + prose(1, 3000), f"in steps of {step}")
        assert(r.read_some(10)? == "", "the end stays the end")
    }
    // As an io.Reader.
    mut r = reader(Src{ data: unhex(by_zstd_runs), pos: 0, step: 3 })
    assert(io.read_all(&r)? == strings.repeat("a", 5000), "through io.read_all")
    assert(r.read_some(0)? == "", "a read of nothing")
    // What is decoded comes out before more input is asked for: a
    // frame cut after its first block still gives that block.
    let two = compress(prose(12, 200000), 1)
    mut cut = reader(Src{ data: two[..two.len() - 20].copy(), pos: 0, step: 1 << 30 })
    mut got: size = 0
    mut failed = false
    loop {
        match cut.read_some(1 << 20) {
            Ok(piece) => {
                if piece.len() == 0 { break }
                got += piece.len()
            }
            Err(e)    => {
                // The reader says where its input ended, as decompress does.
                same(e.message(), f"zstd: the data ends early, at byte {two.len() - 20}, inside frame 1")
                failed = true
                break
            }
        }
    }
    assert(got >= 131072 && failed, f"{got} bytes before the cut was noticed")
    return Ok(())
}

@test fn a_writer_makes_one_frame() -> Result[(), Error] {
    let text = prose(13, 3000000)
    mut w = writer(Mem{ sb: strbuf() }, 1)
    mut at: size = 0
    mut step: size = 1
    while at < text.len() {
        let end = if at + step < text.len() { at + step } else { text.len() }
        w.write(text[at..end])?
        at = end
        step = step * 3 + 1
        if step > 700000 { step = 1 }
    }
    w.flush()?
    w.close()?
    w.write("ignored")?
    let packed = w.sink().sb.copy().into_string()
    assert(decompress(packed)? == text, "what a Writer wrote")
    assert(packed.len() < text.len() / 2, "and it shrank")
    // A flush makes what was written readable at once.
    mut f = writer(Mem{ sb: strbuf() }, 3)
    f.write("first")?
    f.flush()?
    mut r = reader(Src{ data: f.sink().sb.copy().into_string(), pos: 0, step: 1 << 30 })
    assert(r.read_some(100)? == "first", "after a flush")
    // An empty Writer is an empty frame.
    mut e = writer(Mem{ sb: strbuf() }, 3)
    e.close()?
    assert(decompress(e.sink().sb.copy().into_string())? == "", "nothing written")
    return Ok(())
}

// patched is data with the byte at `at` changed.
fn patched(data: string, at: size, flip: u8) -> string {
    mut sb = strbuf()
    sb.push(data[..at])
    sb.push_byte(data[at] ^ flip)
    sb.push(data[at + 1..])
    return sb.into_string()
}

@test fn bad_frames_are_errors() -> Result[(), Error] {
    let good = unhex(by_zstd_19)
    same(outcome(decompress("")), "zstd: the data ends early, at byte 0, inside frame 1")
    same(outcome(decompress("this is not a frame")), "zstd: not a zstd frame (at byte 0)")
    same(outcome(decompress(good[..good.len() - 1])), f"zstd: the data ends early, at byte {good.len() - 1}, inside frame 1")
    same(outcome(decompress(good[..200])), "zstd: the data ends early, at byte 200, inside frame 1")
    same(outcome(decompress(good + "x")), f"zstd: the data ends early, at byte {good.len() + 1}, inside frame 2")
    same(outcome(decompress(good + good[..200])), f"zstd: the data ends early, at byte {good.len() + 200}, inside frame 2")
    same(outcome(decompress(good + "trailing garbage")), f"zstd: not a zstd frame (at byte {good.len()})")
    same(outcome(decompress(patched(good, good.len() - 1, 1))), "zstd: the checksum does not match")
    same(outcome(decompress(patched(good, 4, 8))), "zstd: a reserved bit in the frame header (at byte 4)")
    // The caps: output, and the window a frame declares.
    same(outcome(decompress_max(good, 2999)), "zstd: the output passes the limit of 2999 bytes")
    same(outcome(decompress_max(unhex(by_zstd_runs), 4999)), "zstd: the output passes the limit of 4999 bytes")
    assert(decompress_max(unhex(by_zstd_runs), 5000)? == strings.repeat("a", 5000), "exactly the limit")
    same(outcome(decompress_with(unhex(by_zstd_long), 1 << 20, 1 << 20, no_dict())), "zstd: the frame needs a window of 134217728 bytes, over the limit of 1048576")
    mut r = reader_with(Src{ data: unhex(by_zstd_long), pos: 0, step: 5 }, 1 << 20, no_dict())
    same(outcome(read_all(&r)), "zstd: the frame needs a window of 134217728 bytes, over the limit of 1048576")
    // Through io.Reader the error carries the reason, and failure() has it too.
    mut bad = reader(Src{ data: patched(good, good.len() - 1, 1), pos: 0, step: 1 << 30 })
    assert(match io.read_all(&bad) {
        Err(Data(why)) => why == "zstd: the checksum does not match"
        _              => false
    }, "a bad checksum through io.Reader")
    same(bad.failure(), "zstd: the checksum does not match")
    return Ok(())
}

// survive decodes a possibly broken frame both ways; it only has to
// return, and when both succeed they must agree.
fn survive(data: string, d: Dict) -> bool {
    let whole = decompress_with(data, 1 << 20, 1 << 23, d)
    mut r = reader_with(Src{ data: data.copy(), pos: 0, step: 1 << 30 }, 1 << 23, d)
    mut sb = strbuf()
    mut ok = true
    loop {
        match r.read_some(1 << 16) {
            Ok(piece) => {
                if piece.len() == 0 || sb.len() > 2 << 20 { break }
                sb.push(piece)
            }
            Err(_)    => {
                ok = false
                break
            }
        }
    }
    match whole {
        Ok(s)  => {
            assert(ok && s == sb.into_string(), "the two decoders disagree on a frame both accept")
            return true
        }
        Err(_) => {
            // A Reader may have stopped at the output cap instead.
            return false
        }
    }
}

fn fuzz_inputs() -> List[string] {
    mut out = List[string]()
    out.push(unhex(by_zstd_19))
    out.push(unhex(by_zstd_1))
    out.push(unhex(by_zstd_noise))
    out.push(unhex(by_zstd_runs))
    out.push(unhex(by_zstd_empty))
    out.push(compress(prose(20, 2500) + strings.repeat("z", 300) + noise(5, 100), 5))
    out.push(compress(strings.repeat("ab", 500) + prose(21, 1200), 1))
    return out
}

@test fn every_smashed_byte_and_every_truncation_is_survived() {
    mut runs: size = 0
    mut accepted: size = 0
    for good in fuzz_inputs() {
        assert(survive(good, no_dict()), f"the input itself decodes: {outcome(decompress_with(good, 1 << 20, 1 << 23, no_dict()))}, {good.len()} bytes")
        for i in 0..good.len() {
            for flip in [0xFF, 0x80, 0x01, 0x10] {
                if survive(patched(good, i, u8(flip)), no_dict()) { accepted += 1 }
                runs += 1
            }
        }
        for cut in 0..good.len() {
            assert(!survive(good[..cut], no_dict()), f"a frame cut at byte {cut} is not accepted")
            runs += 1
        }
    }
    assert(runs > 15000, f"{runs} runs")
    // The frame without a checksum takes a changed literal as it is;
    // the others catch every change to their content.
    assert(accepted < runs / 5, f"{accepted} of {runs} damaged frames were accepted")
}

@test fn a_smashed_dictionary_frame_is_survived() -> Result[(), Error] {
    let d = dict(unhex(trained_dict))?
    let good = unhex(by_zstd_dict)
    assert(survive(good, d), "the frame decodes with its dictionary")
    for i in 0..good.len() {
        for flip in [0xFF, 0x01] { discard survive(patched(good, i, u8(flip)), d) }
    }
    // And a smashed dictionary is refused or read, never worse.
    let raw = unhex(trained_dict)
    mut read: size = 0
    for i in 0..raw.len() {
        if let Ok(bent) = dict(patched(raw, i, 0xFF)) {
            read += 1
            discard survive(good, bent)
        }
    }
    assert(read > 0, "a change to the content leaves a dictionary")
    return Ok(())
}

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
    mut sb = strbuf()
    match g.next(8) {
        0 => {
            let a = g.next(n)
            let b = a + g.next(n - a)
            sb.push(good[..a])
            sb.push(good[b..])
        }
        1 => {
            let a = g.next(n)
            let b = a + g.next(if n - a < 200 { n - a } else { 200 })
            sb.push(good[..b])
            sb.push(good[a..])
        }
        _ => {
            mut bytes = List[u8]()
            for i in 0..n { bytes.push(good[i]) }
            for _ in 0..1 + g.next(4) {
                // The headers and tables are at the front: aim there
                // more.
                mut at = g.next(n)
                if g.next(2) == 0 { at = g.next(if n < 60 { n } else { 60 }) }
                bytes[at] = match g.next(4) {
                    0 => u8.truncate(g.next(256))
                    1 => 0xFF
                    2 => 0
                    _ => bytes[at] ^ u8(1 << g.next(8))
                }
            }
            for i in 0..n { sb.push_byte(bytes[i]) }
        }
    }
    return sb.into_string()
}

@test fn random_mutations_are_survived() {
    mut g = Rng{ state: 2026 }
    let inputs = fuzz_inputs()
    for _ in 0..6000 {
        discard survive(mutate(&g, inputs[g.next(inputs.len())]), no_dict())
    }
}

@bench fn decompress_text_1m(n: int) {
    let packed = compress(prose(30, 1 << 20), 3)
    for _ in 0..n { discard decompress(packed) }
}

@bench fn compress_text_1m_level_1(n: int) {
    let text = prose(30, 1 << 20)
    for _ in 0..n { discard compress(text, 1) }
}

@bench fn compress_text_1m_level_3(n: int) {
    let text = prose(30, 1 << 20)
    for _ in 0..n { discard compress(text, 3) }
}
