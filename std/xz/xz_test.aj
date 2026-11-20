import "hex"
import "io"
import "strings"

// Files made by xz 5.4 over the text the functions below generate: at
// level 6 (CRC64); at 9e with SHA-256; at 0 with CRC32; without a
// check; in four blocks (--block-size=400); an empty input; noise and
// x86 opcodes through the x86 and delta filters, and through the
// ARM64 filter; and the text as an .lzma file (--format=lzma).
let by_xz_6: string = "fd377a585a000004e6d6b4460200210116000000742fe5a3e005dc027c5d003a1bc005921c69466e8690c1d29ede9b62ec6e866ea1255471ebd73fa8c33f4c8024d9c52badabe3fb947ac97568a1f1b0f790e9d4cc4039ed5ff32b67bc6567c423f4603a03899211e7b38633b9f90c39d9933400d1b460eee130b10afedfc962393c275d5fe7d5becb28fd84d7d7c43295dfadcc19a9354e4cabdf89754bc5714001a31d5321528161105e358335ccf3f1f15b92581e7543226ff8124ce708c80301f6e65cb2d8d98cb83e25f8f615eba7ea9bf7233d0ef09a5b0c65242068871f3f1a0598017629eb0a30b806462ee72b9fd40baac6fdc55ecc2ce56620fbc0b3b1c0414d5a3ebb0ebbe72415327e4117a197a9091d75c2b1d79d49a5f1fefdc24141d0c9443cc7169c1f09b9bba2b10a359950f2966ca334b22e5ca8afbb764738e2a62e46b07ed9ae958df5b98c6700b60f20aaf7bc152ce3d2703921e8e183f3120484fa5d9485b399b62768703a33b7ead33dc08348713112c826a944dc1ddc5c506905f06112a4c07653a5a0a150b4829b92e12918d1b813f56bbd4238e2cee519547ab9d43178dc8fe5de88105b17d5ae843fd5971a9adae1ed35dd6a35c145e74966b4315667403f6899812ec7e2d73a3b3383ac2ffa509514925398f65ac79822d1a836551eca12cd2d1e0d73162069bc9b952a0cb8a7a4b13c61637d382609bee5e34d4e0e9ba08b7ff8af74b3777f21eb1531ed5d3203d01205e5d76c5a5af1c5f8d090fac9b05beffc48e17b56833480598f558eda3b759527d01d57ec05d73b59ed1570d1ec7cd4797eff96f58583d7735d0a5ec935c471bda9440c44f6f9f1f33cef1252e94868cbaab821dfbcdb5dfdcc7ff003fee0b4c171c05e94ae7cb9b866b911643de7ef7251d87d421d0ae48c8876a4af003aa44865302c27f000019805dd0b00002641eb22b1c467fb020000000004595a"
let by_xz_sha256: string = "fd377a585a00000ae1fb0ca1020021011c00000010cf58cce005dc027c5d003a1bc005921c69466e8690c1d29ede9b62ec6e866ea1255471ebd73fa8c33f4c8024d9c52badabe3fb947ac97568a1f1b0f790e9d4cc4039ed5ff32b67bc6567c423f4603a03899211e7b38633b9f90c39d9933400d1b460eee130b10afedfc962393c275d5fe7d5becb28fd84d7d7c43295dfadcc19a9354e4cabdf89754bc5714001a31d5321528161105e358335ccf3f1f15b92581e7543226ff8124ce708c80301f6e65cb2d8d98cb83e25f8f615eba7ea9bf7233d0ef09a5b0c65242068871f3f1a0598017629eb0a30b806462ee72b9fd40baac6fdc55ecc2ce56620fbc0b3b1c0414d5a3ebb0ebbe72415327e4117a197a9091d75c2b1d79d49a5f1fefdc24141d0c9443cc7169c1f09b9bba2b10a359950f2966ca334b22e5ca8afbb764738e2a62e46b07ed9ae958df5b98c6700b60f20aaf7bc152ce3d2703921e8e183f3120484fa5d9485b399b62768703a33b7ead33dc08348713112c826a944dc1ddc5c506905f06112a4c07653a5a0a150b4829b92e12918d1b813f56bbd4238e2cee519547ab9d43178dc8fe5de88105b17d5ae843fd5971a9adae1ed35dd6a35c145e74966b4315667403f6899812ec7e2d73a3b3383ac2ffa509514925398f65ac79822d1a836551eca12cd2d1e0d73162069bc9b952a0cb8a7a4b13c61637d382609bee5e34d4e0e9ba08b7ff8af74b3777f21eb1531ed5d3203d01205e5d76c5a5af1c5f8d090fac9b05beffc48e17b56833480598f558eda3b759527d01d57ec05d73b59ed1570d1ec7cd4797eff96f58583d7735d0a5ec935c471bda9440c44f6f9f1f33cef1252e94868cbaab821dfbcdb5dfdcc7ff003fee0b4c171c05e94ae7cb9b866b911643de7ef7251d87d421d0ae48c8876a4af00ef304e21dc12414048ec4e46e9083317f4b3dc493a1be1ff8320023889cba61b0001b005dd0b00007dc614c9b6e9df1c02000000000a595a"
let by_xz_crc32: string = "fd377a585a0000016922de36020021010c0000008f98419ce005dc02a35d003a1bc005921c69466e8690c1d29ede9b62ec6dc42ca95137e6f60e8fef7f631fc4149d50f59b787cd4c8ea03de68a2b0332a94e5641e7dd01d45c426a26dd3ccbe7d57ec4fd555822080937fa022477efece695f1aee9e44fae7f2a7e13e8a20deb812e32617a1edf89849150a93798439fa0c51ac5fb7c145543e379dff8a38b05c5f10812ea1b21b4ae49f3913dda43cf540e007ab2b28e136a51d57fb046a8f7f0ba0392355cc1f31a44a01ae90c6ef8663fa87abd91106287fb05ced8e935a086c5a5d1074f18a7a97f9d95150b15174015f71271929e44d608adcef662e0560b6750919cd34eefe849163e6581ebd530a9811b270bbe8425992b3c0cf9109a2651b68e7959dbdae1a3da3cd93c032e4706ea936966445d883de111695c82bf23fff2dfca685a3d1258d37b8c9aad03fd81512ba343d2e2a8a7bfd35d8dbfa9750ba23d29f19fef0fc3356d3a143a037dddbd17afe02fbee7692352d7c61f059e8b0dac5195400d294fca1591178c2ca742bf0c132585d8035e45548b10507e83e5c0232da437f25baaf15d3f223c42a713708f3307b9d7a4da5b6b3315afb6148e72a81cf6869f28886f6b4b644dcd2fd6ce86680a8558beb0c033bcf531699dcd4c6434c4500837bf437435cb2e06d0f147aa6177a9af2f243a965dcf90ff8c84fb60b8d9902f266879798db29b21a7cab5aac3f5834d531491452f03fe244ee58fe74cd189f0fdf5500302a1bb88087f1faa5b1437eff5788099fbccd45279b43ea9fc203846354f33133d9df5666d12ce7d1b56868bb46a7f3259eda39a318bdd4ea994fb1dcd4aec2de694e033bef01a8922f6e1d0667c793c64ca000ccc1fe191a25440eb3ba7168a65a2ac9e56331b00405f051db90fa24d5a9465f91614c09e8c5e4f8c84f8c029a02efa64a673e253cd61644e0c18b5d975e12fc529700004992382e0001bb05dd0b0000be36d3a33e300d8b020000000001595a"
let by_xz_none: string = "fd377a585a000000ff12d9410200210110000000a8708e86e005dc02965d003a1bc005921c69466e8690c1d29ede9b62ec6dc42ca95137e6f60e8fef7f631fc4149d50f59b787cd4c8ea03de68a2b0332a94e5641e7dd01d45c426a26dd3ccbe7d57ec4fd555822080937fa022477efece695f1aee9e44fae7f2a7e13e8a20deb812e32617a1edf89849150a93798439fa0c51ac5fb7c145543e379dff8a38b05c5f10812ea1b21b4ae49f3913dda43cf540e007ab2b28e136abfdd5610834b10fc74da75665bfbcb293a5d0ba0245ed9988c990500c9027c20f5166dbdeecccffc05f08c63aff4b2d13c720452828b5383379af783ba7842d0572ec88f4bc9ecbeda34602835fde5a3caaccf46136f01eedef4bc0025cbb0c8ed9e93e06627f4a5d6c48c8fece2b1bab6ad7a76af51e9016c239f1e4d22c6a69e6febe89fca4fbc0a0aeeb518fa9a652636795e12862ba9dbe48f217280ba62395b1cbb8620306e1ff9dbab899c5d7c422cd4505cbd269c7dbd8d5efda49bcb64a475c6521008bd82aad087c05b63596ca597a40ccb99e1ff4cfd78c965f3155859b31d3fd217720b24d9d358bfc9da28ea8560c15c57d499cf12c643ce34ff1a7b44f43991e43dbc2518c725ac82ee10a258367133b8af7afa070809bafa8720e318c1bd006e8b4ee4ea175dd060fc766ec7bfb42a18a0599f8b6df016f3edbf2426ce3e347222378a337df2afe8e3085e3a986c1dcdbe2eec26e3edeba7084ea447c054f78cfe744eb504800f1050771ed877d287a7814f0033adbec02ce4f1e54c644ce724a2f38d7ade66930be771022392b4724010e17ed3916c5b90cfeb95991e9ad67290d1c42183545139d022c3c53436f16f5862e1497769ead7fae75b0a7a048a562b7c668ad2cbd198b2fa4ce3359dee71490bfa4b1ea31e8022ff3a51e7f31d2d197126fac6d1b724ef8404dd1c41c939fbb4299000000000001aa05dd0b000080e7596ba8000afc020000000000595a"
let by_xz_blocks: string = "fd377a585a000004e6d6b446020021011200000023b8872ce0018f00e45d003a1bc005921c69466e8690c1d29ede9b62ec6dc42ca95137e6f60e8fef7f631fc4149d50f59b787cd4c8ea03de68a2b0332a94e5641e7dd01d45c426a26dd3ccbe7d57ec4fd555822080937fa022477efece695f1aee9e44fae7f2a7e13e8a20deb812e32617a1edf89849150a93798439fa0c51ac5fb7c145543e379dff8a38b05c5f10812ea1b21b4ae49f3913dda43cf540e007ab2b28e136abfdd5610834b10fc74da75665bfbcb293a5d0ba0245ed9988c990500c9027c20f5166dbdeecccffc05f08c63aff4b2d13c720452828b5383379af783ba7842d0572ec88f41b9c96ac0000d885075ba74fc265020021011200000023b8872ce0018f00ea5d00101e49e789141b2984cd2af81b4d3243321e7a96ed98b7f2e920d2d5bd7794db2eee938a81571b9adabb273aec77bc9f05ff986ca498557e40e22da7f138d1d4bc589988f4332128df393d81e8a836b5bbec74277f8f9504052990289aea93d62f55ee85ee6146f32c18234528efd2837fe03ec456f03954715695e1124cc8fc1c1277cadbc055797e2219f8a0d56ad1fa96587f08efb539de8bc2dbd77917003533b84d1a0bde593bf37c6d1d771a9233d12fdcc8aabbab41fa67ac0d9f0ae80e219c2b68a4a9ceb288ebb4d4afe3aece0f2fd09b7efe0b98d5998304c4635f71fb19750521dd5bcd700000009431d11043b4bc3c020021011200000023b8872ce0018f00eb5d00101cc9e6f98fde10fedcd584ad04b3187eca86b992911ec92ae363463a993e057d1d2387005040bdf46f8fa5220d6922915d8cad327f542e610e4d46614db9028b3c607920ce3a0f63d0119be6605c7c8327bc40401524a29ac87c9ba695005fc1b48eb67bde1abe1b5aae70c27a96c18b11bebfe4a0f15451b5451e24836e29b17d997246f214d415a7215e7086c0651a8cd8074533d61c2de0890ec28a5a2ddc3431bc1c9ca4a58f92a67f5bdf95a435a110f26d51483fdf55995fd8581e78ae4c3d2771cb2ec2ab3b31ec8e5c4a8f2af061baaabf38b4fa4f10b7a7cdb25117f021299347d7c5fbac0000002b56bbfcb5d8af1c020021011200000023b8872ce0012c00bb5d00309b88ab668fd05d1d81210db15dcf71d1bc3c97d57c3df213c868f5caf7ed0464876e5556ca405bfde6604503a7faa2e81f2b4cd0c167f8ebbb6e2f97b82092390f33a71609f2ddff47652ea65827e195fb02b170cae23de998c07857de91490b92ff392af11df8f48fdec9519b09939acc3f28022c720d1b15812af82fb31dc4085461c2ae5d9312dd89b6c0b6abd515e16777612a43a9827d74422fd30354b7f7ab632b4ad9e8407fd14c8225a072ffbb201d199672131dec0e0000c3a227810bed9cef0004800290038602900387029003d701ad0200003b28046309f462e6050000000004595a"
let by_xz_empty: string = "fd377a585a000004e6d6b446000000001cdf44211fb6f37d010000000004595a"
let by_xz_x86_delta: string = "fd377a585a000004e6d6b446030204000301022101100000d962c760e0030b02f65d00623a9209926df22ca3a28f04ffa8fa9b8ccea36585c39a3f150df6936b317a454735d53e9110aa7d9c121c7e1253f6657c1cdd776a098a39af420034a81d8295ddd3deffa63997af96b6b6cafb5b130cd31153fad1e80f8fd764be1987d46dc2ba6b21d720ba31432f9f2e2a920d1984da4672f5f218b5a729294205e8ff5d3e628bc71424e84d9c5590e150821d6d9c3d356239808971c73c74b8574ad708e10c5edb811a5a7699433b08997c1ed1e03e13cd586799a53c7f4ebbf790d89ea29e32de7c857980386acea1a176a28f60fcb1c701c0742a94667e27af6292d76aaca1189f5b3f346b452d85c4eb47610491168a36a9f29000bd4f1cf1b9fdb7cdd7e6825b384c9e57d5c03f9548364cdf14b04eb0c3fe73d2a4e9887a180bca47ca08dcfe615db25b3a070232f8e43155f48fb5b2dc8b84e5a99db457c0515a749102480e309e67d9630c62dd050fca53c837b477d277c0dfecae0235328f936fe3e90b52740a6934c43970359cc4d2647480a41d2c772040006e8cc18d081cab0f5226d282ce2e0760e53a45b473d5a5c0bc36dfd3ec5d9bf6df020e032767cb896a1eaf5e94636920954f3152f0d908ee3d3e23723b28c40ca86120e04703aac20f5cc33a20785767e6f9289db83aaf69969ea9d4382b7a54d10b84b29eb79689c9c5b4b0e759d44447209c243995635d26f7f04cf1c69f605217174a55873a087b3e85f9a488837ebf57fefd43ffc0ce6453a2bee2f3cef71d9504f9c92b62517334d510ca8725403afd1b0e1e4f8af8483d32e945622b17749c82c6d15e4e6cb4bbd1fb8ee94a36177e78bc2819caa44017cbd1bc31fe49fbb354cebc6c419b6d3ca84ecbc2d6b9449600676b0c0f8efff9153aa7d8ecc4991bd7623b405998a0753697423cc00d23866592a0c4b034e86d007a340970b4e467197888fd4555e26306b3e7e6ee013c92cf53be83473969d3d11171c1d7dca4ae898d2ccf3aa8ec447e6dd3acc1fdd492630d4dae6a4ab78db1fb71e266008b823a816448501b2450370438d3e750b8d1f231a59af92f28ad1d63db000000093ea40b40006702000196068c06000012a12824b1c467fb020000000004595a"
let by_xz_arm64: string = "fd377a585a000004e6d6b44602010a0021011000fb406573e0030b02635d00623a9205d1b71c803717e6ef1d3dff44af3ab15fc3e32c2194ef7ac0f1c76e1fd010090fcaeab3f80fed30434d9fe9c5b5ad504dda35970fad6ce89ba533d04aae0f8e50fce47fd188c8f98a8a37c40252c6b2783ea7a81a9c4577e649cfeb02c63ec96e18bda4140826a33d99e5acf39bb92fd5eec1b263d0fc6c0bd64ead03a69da9a8bc59f10c6f5bfc1d539e3e56a50b1a01ba93a9c0a0dc08a279abeffbc11d10c4f78c57d91efb718ea5915dfb51aff2a669feb80be498a9f6b0c67ec53f31cce6f64e48fa66901e645d9c2628edf6ee8d92a5eb3742c52ca9cb8b4d041d8962174577a3990b9551cdfbccb8067bc4722c06dabecdd7f043a12a62cdad5cca45675cb532f1d9d11c5fcb68338694897c01f5e23b9ef52bac6ac5d5062db2a580b05fd921350d9c41b17d3349b1b0d2e5f2741f29da1d8151dc2eda91ea19829c3ad2ab4a738b924221a6cd9f05c6a2b81b04b5631c5f0b2f199e064022186aca6dd15d802180f17ea13744f4a1d7a967d1773bba31a317de5f581d645300976f03a73f502003397d7d1f1584bd1b1f4dee5dde7749d4ea37c051e6ebe87cc9c4bd9246d7e8a05cbe4aa5e53a2acb33a06963d18436f9654d2e31c6838c513156ffa88468715e3311c3dfb21030f250793a70ecb12926340c999135bca124d33bb2ce0f4f16a75b0e5b8661c40a54dca1025f933e9972784dac1d88388284ac6f4b5c5a58dd877e6abedef31d9d9ad748a14c48ef8df62a7448ef91925d41b68c2e9795b3fde7936e64f3f7504f6f932e4f81dbe9cb51e093f4de431d556f916dead0dc78af0099f1c93d3f045821cb4a21927068556bd57eb8555cbc91596ce00000093ea40b400067020001ff048c060000e0ac1371b1c467fb020000000004595a"
let by_xz_lzma: string = "5d00008000ffffffffffffffff003a1bc005921c69466e8690c1d29ede9b62ec6e866ea1255471ebd73fa8c33f4c8024d9c52badabe3fb947ac97568a1f1b0f790e9d4cc4039ed5ff32b67bc6567c423f4603a03899211e7b38633b9f90c39d9933400d1b460eee130b10afedfc962393c275d5fe7d5becb28fd84d7d7c43295dfadcc19a9354e4cabdf89754bc5714001a31d5321528161105e358335ccf3f1f15b92581e7543226ff8124ce708c80301f6e65cb2d8d98cb83e25f8f615eba7ea9bf7233d0ef09a5b0c65242068871f3f1a0598017629eb0a30b806462ee72b9fd40baac6fdc55ecc2ce56620fbc0b3b1c0414d5a3ebb0ebbe72415327e4117a197a9091d75c2b1d79d49a5f1fefdc24141d0c9443cc7169c1f09b9bba2b10a359950f2966ca334b22e5ca8afbb764738e2a62e46b07ed9ae958df5b98c6700b60f20aaf7bc152ce3d2703921e8e183f3120484fa5d9485b399b62768703a33b7ead33dc08348713112c826a944dc1ddc5c506905f06112a4c07653a5a0a150b4829b92e12918d1b813f56bbd4238e2cee519547ab9d43178dc8fe5de88105b17d5ae843fd5971a9adae1ed35dd6a35c145e74966b4315667403f6899812ec7e2d73a3b3383ac2ffa509514925398f65ac79822d1a836551eca12cd2d1e0d73162069bc9b952a0cb8a7a4b13c61637d382609bee5e34d4e0e9ba08b7ff8af74b3777f21eb1531ed5d3203d01205e5d76c5a5af1c5f8d090fac9b05beffc48e17b56833480598f558eda3b759527d01d57ec05d73b59ed1570d1ec7cd4797eff96f58583d7735d0a5ec935c471bda9440c44f6f9f1f33cef1252e94868cbaab821dfbcdb5dfdcc7ff003fee0b4c171c05e94ae7cb9b866b911643de7ef7251d87d421d0ae48c8a278805a3fdff23cd"

fn unhex(s: string) -> string {
    return hex.decode(s) or panic("bad hex in a test")
}

// prose is about n bytes of words picked by a linear congruential
// generator; the fixtures hold the same text.
fn prose(seed: u64, n: size) -> string {
    let words = strings.split("the of and a to in is it that was he for on are with as his they be at one have this from or had by word but what some we can out other were all there when up use your how said an each she which do their time if will way about many then them", " ")
    var state = seed
    var sb = strbuf()
    while sb.len() < n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push(words[size(state >> 33) % words.len()])
        sb.push(if state >> 60 == 0 { ".\n" } else { " " })
    }
    return sb.into_string()
}

fn noise(seed: u64, n: size) -> string {
    var state = seed
    var sb = strbuf()
    for _ in 0..n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push_byte(u8.truncate(state >> 56))
    }
    return sb.into_string()
}

// mixed is what the filter fixtures hold: noise, x86 calls and jumps,
// and a little text.
fn mixed() -> string {
    return noise(2, 400) + strings.repeat("\xe8\x10\x00\x00\x00\xe9\xf0\xff\xff\xff", 8) + prose(1, 1500)[..300]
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

@test fn reads_files_from_xz() -> Result[(), Error] {
    let text = prose(1, 1500)
    assert(decompress(unhex(by_xz_6))? == text, "the default: CRC64")
    assert(decompress(unhex(by_xz_sha256))? == text, "SHA-256")
    assert(decompress(unhex(by_xz_crc32))? == text, "CRC32")
    assert(decompress(unhex(by_xz_none))? == text, "no check")
    assert(decompress(unhex(by_xz_blocks))? == text, "four blocks")
    assert(decompress(unhex(by_xz_empty))? == "", "an empty file")
    assert(decompress(unhex(by_xz_x86_delta))? == mixed(), "the x86 and delta filters")
    assert(decompress(unhex(by_xz_arm64))? == mixed(), "the ARM64 filter")
    // Streams one after another, with padding between and after.
    let joined = unhex(by_xz_6) + "\0\0\0\0\0\0\0\0" + unhex(by_xz_empty) + unhex(by_xz_crc32) + "\0\0\0\0"
    assert(decompress(joined)? == text + text, "streams joined")
    return Ok(())
}

@test fn reads_lzma_files() -> Result[(), Error] {
    let text = prose(1, 1500)
    let file = unhex(by_xz_lzma)
    assert(decompress_lzma(file)? == text, "an .lzma file with an end marker")
    // The same data with its size in the header.
    var sized = strbuf()
    sized.push(file[..5])
    for k in 0..size(8) { sized.push_byte(u8.truncate(text.len() >> (8 * k))) }
    sized.push(file[13..])
    assert(decompress_lzma(sized.into_string())? == text, "with the size known")
    same(outcome(decompress_lzma(file + "x")), f"xz: bytes after the end of the data (at byte {file.len()})")
    same(outcome(decompress_lzma(file[..file.len() - 3])), f"xz: the file ends early, at byte {file.len() - 3}, in stream 1 after 0 whole block(s)")
    same(outcome(decompress_lzma("\xe1" + file[1..])), "xz: not an lzma file (at byte 0)")
    same(outcome(decompress_lzma_with(file, 1 << 20, 1 << 20)), "xz: the file needs a dictionary of 8388608 bytes, over the limit of 1048576")
    same(outcome(decompress_lzma_with(file, 1499, default_dict_max)), "xz: the output passes the limit of 1499 bytes")
    return Ok(())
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

fn read_all(r: inout Reader[Src]) -> Result[string, Error] {
    var sb = strbuf()
    loop {
        let piece = r.read_some(700)?
        if piece.len() == 0 { break }
        sb.push(piece)
    }
    return Ok(sb.into_string())
}

@test fn a_reader_decodes_what_trickles_in() -> Result[(), Error] {
    let text = prose(1, 1500)
    let packed = unhex(by_xz_blocks) + unhex(by_xz_x86_delta) + "\0\0\0\0" + unhex(by_xz_sha256)
    for step in [1, 7, 4096, 1 << 30] {
        var r = reader(Src{ data: packed.copy(), pos: 0, step: size(step) })
        assert(read_all(&r)? == text + mixed() + text, f"in steps of {step}")
        assert(r.read_some(10)? == "", "the end stays the end")
        var l = lzma_reader(Src{ data: unhex(by_xz_lzma), pos: 0, step: size(step) })
        assert(read_all(&l)? == text, f"an .lzma file in steps of {step}")
    }
    var r = reader(Src{ data: unhex(by_xz_6), pos: 0, step: 3 })
    assert(io.read_all(&r)? == text, "through io.read_all")
    assert(r.read_some(0)? == "", "a read of nothing")
    // What is decoded comes out before more input is asked for: the
    // first blocks of a file cut in its last one are still given.
    let blocks = unhex(by_xz_blocks)
    var cut = reader(Src{ data: blocks[..blocks.len() * 2 / 3].copy(), pos: 0, step: 1 << 30 })
    var got = strbuf()
    var failed = false
    loop {
        match cut.read_some(1 << 20) {
            Ok(piece) => {
                if piece.len() == 0 { break }
                got.push(piece)
            }
            Err(_)    => {
                failed = true
                break
            }
        }
    }
    assert(got.len() >= 400 && failed && strings.starts_with(text, got.into_string()), "the blocks before the cut")
    return Ok(())
}

// patched is data with the byte at `at` changed.
fn patched(data: string, at: size, flip: u8) -> string {
    var sb = strbuf()
    sb.push(data[..at])
    sb.push_byte(data[at] ^ flip)
    sb.push(data[at + 1..])
    return sb.into_string()
}

@test fn bad_files_are_errors() -> Result[(), Error] {
    let good = unhex(by_xz_6)
    let n = good.len()
    same(outcome(decompress("")), "xz: the file ends early, at byte 0, in stream 1 after 0 whole block(s)")
    same(outcome(decompress("this is not an xz file")), "xz: not an xz file (at byte 0)")
    same(outcome(decompress(good[..n - 1])), f"xz: the file ends early, at byte {n - 1}, in stream 1 after 1 whole block(s)")
    same(outcome(decompress(good[..200])), "xz: the file ends early, at byte 200, in stream 1 after 0 whole block(s)")
    match decompress(good + good[..200]) {
        Err(Truncated(at, stream, blocks)) => assert(at == n + 200 && stream == 2 && blocks == 0, f"a second stream cut short: byte {at}, stream {stream}, {blocks} blocks")
        _                                  => assert(false, "a second stream cut short")
    }
    same(outcome(decompress(good + "trailing garbage!")), f"xz: not an xz file (at byte {n})")
    same(outcome(decompress(good + "\0\0")), f"xz: bytes after the last stream (at byte {n})")
    // One changed byte in each part of the file.
    same(outcome(decompress(patched(good, 7, 0x0F))), "xz: the CRC32 of the header does not match")
    same(outcome(decompress(patched(good, 13, 1))), "xz: the CRC32 of a block header does not match")
    same(outcome(decompress(patched(good, n - 13, 1))), "xz: the CRC32 of the index does not match")
    same(outcome(decompress(patched(good, n - 5, 1))), "xz: the CRC32 of the footer does not match")
    let in_data = outcome(decompress(patched(good, 300, 1)))
    assert(strings.starts_with(in_data, "xz: ") && !strings.starts_with(in_data, "xz: accepted"), in_data)
    // The check of the block is what catches a wrong byte that still
    // decodes.
    let sum_at = n - 12 - 8 - 4 - 8
    same(outcome(decompress(patched(good, sum_at, 1))), "xz: the CRC64 of a block does not match")
    let sha = unhex(by_xz_sha256)
    same(outcome(decompress(patched(sha, sha.len() - 12 - 12 - 5, 1))), "xz: the SHA-256 of a block does not match")
    // The caps.
    same(outcome(decompress_max(good, 1499)), "xz: the output passes the limit of 1499 bytes")
    same(outcome(decompress_with(good, 1 << 20, 1 << 20)), "xz: the file needs a dictionary of 8388608 bytes, over the limit of 1048576")
    var bad = reader(Src{ data: patched(good, sum_at, 1), pos: 0, step: 1 << 30 })
    assert(match io.read_all(&bad) {
        Err(Data(why)) => why == "xz: the CRC64 of a block does not match"
        _              => false
    }, "a bad check through io.Reader")
    same(bad.failure(), "xz: the CRC64 of a block does not match")
    return Ok(())
}

// survive decodes a possibly broken file; it only has to return.
fn survive(data: string) -> bool {
    return match decompress_with(data, 1 << 20, 1 << 24) {
        Ok(_)  => true
        Err(_) => false
    }
}

fn survive_lzma(data: string) -> bool {
    return match decompress_lzma_with(data, 1 << 20, 1 << 24) {
        Ok(_)  => true
        Err(_) => false
    }
}

fn fuzz_inputs() -> List[string] {
    var out = List[string]()
    out.push(unhex(by_xz_6))
    out.push(unhex(by_xz_none))
    out.push(unhex(by_xz_blocks))
    out.push(unhex(by_xz_x86_delta))
    out.push(unhex(by_xz_arm64))
    out.push(unhex(by_xz_empty))
    return out
}

@test fn every_smashed_byte_and_every_truncation_is_survived() {
    var runs: size = 0
    for good in fuzz_inputs() {
        assert(survive(good), "the input itself decodes")
        for i in 0..good.len() {
            for flip in [0xFF, 0x80, 0x01, 0x10] {
                discard survive(patched(good, i, u8(flip)))
                runs += 1
            }
        }
        for cut in 0..good.len() {
            assert(!survive(good[..cut]), f"a file cut at byte {cut} is not accepted")
            runs += 1
        }
    }
    let alone = unhex(by_xz_lzma)
    assert(survive_lzma(alone), "the .lzma file itself decodes")
    for i in 0..alone.len() {
        for flip in [0xFF, 0x80, 0x01, 0x10] {
            discard survive_lzma(patched(alone, i, u8(flip)))
            runs += 1
        }
        assert(!survive_lzma(alone[..i]), f"an .lzma file cut at byte {i} is not accepted")
    }
    assert(runs > 15000, f"{runs} runs")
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
            let b = a + g.next(if n - a < 200 { n - a } else { 200 })
            sb.push(good[..b])
            sb.push(good[a..])
        }
        _ => {
            var bytes = List[u8]()
            for i in 0..n { bytes.push(good[i]) }
            for _ in 0..1 + g.next(4) {
                var at = g.next(n)
                if g.next(2) == 0 { at = g.next(if n < 40 { n } else { 40 }) }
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
    var g = Rng{ state: 2026 }
    let inputs = fuzz_inputs()
    // An .lzma file has no check between a mutant and the coder: half
    // of the mutants go there, and the unchecked .xz file is among the
    // rest.
    let alone = unhex(by_xz_lzma)
    for _ in 0..3000 {
        discard survive(mutate(&g, inputs[g.next(inputs.len())]))
        discard survive_lzma(mutate(&g, alone))
    }
}

@bench fn decompress_text_64k(n: int) {
    let packed = unhex(by_xz_6)
    for _ in 0..n * 40 { discard decompress(packed) }
}
