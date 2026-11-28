// Known answers, written by a script and not by hand: every digest is
// what Python's hashlib computes, and each one listed singly is also
// what `openssl dgst` prints, the script failing unless the two agree.
// `fips` holds the example messages of the standard and the digest of
// a million `a`; `lengths` the first n bytes of the test input for the
// n around every block boundary and both edges of the padding; `every`
// the digest of the digests of its first n bytes for every n up to
// three blocks and one byte; `big` the digest of all of it, a little
// over three megabytes.

let fips256: [5]string = [
    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
    "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
    "248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1",
    "cf5b16a778af8380036ce59e7b0492370b249b11e8f07a51afac45037afee9d1",
    "cdc76e5c9914fb9281a1c7e284d73e67f1809a48a497200e046d39ccc7112cd0",
]

let lengths256: [25]Known = [
    Known{ n: 0, digest: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" },
    Known{ n: 1, digest: "27952171c7fcdf0ddc765ab4f4e1c537cb29e5e533d57b3456257ee785c81711" },
    Known{ n: 2, digest: "df6de92b4e4200dc0af8b1c44dee863c20bfb82a207338b5b4758ba1da682b41" },
    Known{ n: 3, digest: "d56198cbf9a6494e8fdf22cd7a6eb38c75a978bf312cc0978f25a1df2f1e2087" },
    Known{ n: 54, digest: "f1c563b7f1acb971133d035113e27bfdd80517130cca15f9c2b82fd452f4aa44" },
    Known{ n: 55, digest: "ed0b31dc1d5180c4eef04e9448cbc08416a1bf27b27b1ca4f5de4f6451462597" },
    Known{ n: 56, digest: "3fbbdc8eec0d077d8eed320d85bc34e9c9f26e5e0f02d9ea2e3ce2b877030e30" },
    Known{ n: 57, digest: "f00976039bcbb8a08f3a253fc2133820917acc263bc156357e5242f29d83571b" },
    Known{ n: 63, digest: "f254f4f98f9ecf7a089b286b772376e4af4e11806401452b7d8245f85b9f9c17" },
    Known{ n: 64, digest: "a2826d4281805b85617daba54a339becf17a2b5762a4c2efc21d9faa5395fe83" },
    Known{ n: 65, digest: "2bd7e0c1a0241513c7f93164502ace538d4f4c58bdccdd180a8b8d162663cd06" },
    Known{ n: 118, digest: "cfcc27ca0d9d45f5b742173069d7d54739cc881dcb3596def2fd5efa7b605d07" },
    Known{ n: 119, digest: "fc4ba0a940792fd9f02254b963790c98e5305535d636026b6fea0fa886c6a776" },
    Known{ n: 120, digest: "04a5b699d484b87a90848e1e3c6648d05cb6ad84bcd170b4facda30d52bddd34" },
    Known{ n: 121, digest: "f76e88d822532a719c436f05573354c6fc41c92c4997ded691a425ceecfd5d0e" },
    Known{ n: 127, digest: "0e13963834089b876c89e6ab30808f20d52031b2254b9b9d0ebdfbe911e65ccd" },
    Known{ n: 128, digest: "ee8cc723c899ee8be3efdfdfe85420d2e18a675d23c7b59b398ee82c822f8ccf" },
    Known{ n: 129, digest: "4d175172e2a4d4c4cf1ce1a4a4f1348e94a592586d5bf822a5b7a760a3de6fde" },
    Known{ n: 182, digest: "6602e052e9a0b46dd6975bdc4ecd88d4803400d891fd3cf837bba72810fd4b3e" },
    Known{ n: 183, digest: "4d821bfc932397feba59c714e7ec4e83b8cb2047bc5a13de5dc970983bbf71f3" },
    Known{ n: 184, digest: "796dc67f5f5f59be711ac2eeba1a64e4e8d27933926ccdb4848688624f4f10e0" },
    Known{ n: 185, digest: "cc8d2309eb838f752bf858d80a1c1ca026976a84d30a3244ba487b236b02a5a6" },
    Known{ n: 191, digest: "257773a9d8571359cf93df206487df148d0e6c2abc46f09a2b900ee420e3344d" },
    Known{ n: 192, digest: "27e48a44ef689bba190f5c21764a4a4a5cc7ae1f94c9c0ad7bbc1136526cfa3f" },
    Known{ n: 193, digest: "41f110491b50a626e029eb10ce518829f230fce5489ede847fbf1be494663306" },
]

let every256 = "44dfb705edc916eb932927223dc471e48250ceed564e3b75f5dcbb7236780fb5"
let big256 = "2123c0533341c2490d7ce5053f8216a1ed58ab06effe82c8f29e9bb07adaac4e"

let fips224: [5]string = [
    "d14a028c2a3a2bc9476102bb288234c415a2b01f828ea62ac5b3e42f",
    "23097d223405d8228642a477bda255b32aadbce4bda0b3f7e36c9da7",
    "75388b16512776cc5dba5da1fd890150b0c6455cb4f58b1952522525",
    "c97ca9a559850ce97a04a96def6d99a9e0e0e2ab14e6b8df265fc0b3",
    "20794655980c91d8bbb4c1ea97618a4bf03f42581948b2ee4ee7ad67",
]

let lengths224: [25]Known = [
    Known{ n: 0, digest: "d14a028c2a3a2bc9476102bb288234c415a2b01f828ea62ac5b3e42f" },
    Known{ n: 1, digest: "3319271e9762b092e7939d2d34f6180863d8775cbf9a80478610865f" },
    Known{ n: 2, digest: "e98e4d978cf7b1163d52beda6066defcc3979a506d3ba54d26692eaa" },
    Known{ n: 3, digest: "2adecfe5b97d781e0a6b1dbefa98b030b8363139ab1fcd302490d6b6" },
    Known{ n: 54, digest: "284628bf45442b773589549af07cba9f1bf513348c646ed605640199" },
    Known{ n: 55, digest: "6c5b8ab22659716bffdd4a6824801139a802e4b2470a0ad6c8048feb" },
    Known{ n: 56, digest: "4974ca98314739355dd788c06b45399e726268ad6b36069757577f54" },
    Known{ n: 57, digest: "3f19fc180a23d857ae688775f79a429d99f160ec133e8f81bc8ebd88" },
    Known{ n: 63, digest: "c0ecfdce5f642e08f0c3aaea1b8a88f16f1e33403103a6a212baa88c" },
    Known{ n: 64, digest: "e5d33f8e80894d624630790135a1a1e07355a4d6967373a518a20961" },
    Known{ n: 65, digest: "bbd16a32bdc3106dfe4b575e43f9d92c7dedeed185b0185c72503d15" },
    Known{ n: 118, digest: "33a72209c994cb3d8e1d30353845288b5b7ef7e4f67a715bcbca6c0e" },
    Known{ n: 119, digest: "a0906f7d0768702da439da8f5f82738098bb999c7ff95bcab4ee2336" },
    Known{ n: 120, digest: "c8741a80028e4a6287337d02651a6f9f7f362be6f72011b863f4f48f" },
    Known{ n: 121, digest: "4905720687acdc25e088a77febf54eaba409b77c084f8a4cea27dd43" },
    Known{ n: 127, digest: "07b10ae4da39892d29a44bb7611d6fc41615ef37367a9cc2b269a299" },
    Known{ n: 128, digest: "fd2dbb18a4548126ea9117c1cac4de0949e174dc7c096f47b9bfa7be" },
    Known{ n: 129, digest: "764358437b54b9503bfaa64e9527d08db37ad40cdfe240001037b986" },
    Known{ n: 182, digest: "bf3a31e98906cdfb99edd56ca064710faa014949e91bd1e88e447528" },
    Known{ n: 183, digest: "c5fdde9f4db16683759a3c43519e21142722d8672d9c54b99f9613a7" },
    Known{ n: 184, digest: "ff8c42b9682218c6446d3c25d5120dd5e7f8720f92dfb903b9299319" },
    Known{ n: 185, digest: "42bc51ee5fdd8e7f52811d9c1ecf55ad04dc4d1a899d7410e549dceb" },
    Known{ n: 191, digest: "6f29666deeafbe7cb2b071e561c1a38f8fe225087500bdfa95278443" },
    Known{ n: 192, digest: "4ce281bcf554a168d87683e226d8a57312f963143b970f48994065b0" },
    Known{ n: 193, digest: "ee2e44576dfea791ea436ef481db3f4876ba094d59236f2a42f18d5e" },
]

let every224 = "e9012e2399ad72b7155d8d485aeaee298e0d5246470fbf13bedb6531"
let big224 = "d1dcd346137d71f299204c268d509d2dfc554e2d07de40640a6f5924"
