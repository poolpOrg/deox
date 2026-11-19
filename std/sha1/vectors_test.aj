// Known answers, written by a script and not by hand: every digest is
// what Python's hashlib computes, and each one listed singly is also
// what `openssl dgst` prints, the script failing unless the two agree.
// `fips` holds the example messages of the standard and the digest of
// a million `a`; `lengths` the first n bytes of the test input for the
// n around every block boundary and both edges of the padding; `every`
// the digest of the digests of its first n bytes for every n up to
// three blocks and one byte; `big` the digest of all of it, a little
// over three megabytes.

let fips: [5]string = [
    "da39a3ee5e6b4b0d3255bfef95601890afd80709",
    "a9993e364706816aba3e25717850c26c9cd0d89d",
    "84983e441c3bd26ebaae4aa1f95129e5e54670f1",
    "a49b2446a02c645bf419f995b67091253a04a259",
    "34aa973cd4c4daa4f61eeb2bdbad27316534016f",
]

let lengths: [25]Known = [
    Known{ n: 0, digest: "da39a3ee5e6b4b0d3255bfef95601890afd80709" },
    Known{ n: 1, digest: "361a52996679445c4571c014b26c883135b052ff" },
    Known{ n: 2, digest: "1f09a9b939bde705b62b67eb9ce79655c45cae2c" },
    Known{ n: 3, digest: "a2017c93a1246ebaacd6ae87da9d8efe6de51374" },
    Known{ n: 54, digest: "6e248bfb7959f186f32bb1a7a16fc8f7f9bc8b58" },
    Known{ n: 55, digest: "800e3309294aa4d6a007ddf88c2f505131886136" },
    Known{ n: 56, digest: "552f2e2df4c55bc2615d8cbf99ead770408c199d" },
    Known{ n: 57, digest: "a61c01f7649b0f04abb42812ce858f7e0270b86f" },
    Known{ n: 63, digest: "b6d73c3b4c34901f50cf07a2b182209f474deece" },
    Known{ n: 64, digest: "7b130a9801bddc5464ecc4f61f0c09a0e552b9be" },
    Known{ n: 65, digest: "cc2836058242c4c87177649781b0f377c6ca125a" },
    Known{ n: 118, digest: "30686201a121492a81cc9a942491f4ee5295a5a3" },
    Known{ n: 119, digest: "1b0f1f0dc2eb9731c72990bba009918506f8ae87" },
    Known{ n: 120, digest: "8d4a1aa66bd0ff2daaa71c2eea2907c9448c42eb" },
    Known{ n: 121, digest: "eb25301f45c9dccc551aceb06a85fe0057d11189" },
    Known{ n: 127, digest: "c5c2a009e38349829107ab8e8fede8c4ba6a116f" },
    Known{ n: 128, digest: "0b2236ce91736a2d6bf4dcc58e59648eb143e285" },
    Known{ n: 129, digest: "11d50d64b99a61a2cc72a8834f9b4d9809a13c66" },
    Known{ n: 182, digest: "a73d35f0e3e945b64ec140ecf9fa6d4364d5804f" },
    Known{ n: 183, digest: "e7513279245d364e561e71f75de5e8a8f0a17dce" },
    Known{ n: 184, digest: "d90e721ee532df4f141d670d8d17d678565dcf47" },
    Known{ n: 185, digest: "e7ec67a3f66e1a919303634a394929ee16a4a821" },
    Known{ n: 191, digest: "f095be2ce883f8d5d426fdab53b364779374c587" },
    Known{ n: 192, digest: "e9051835811e44d55e8ccaaaaf9ecb42f15d10f5" },
    Known{ n: 193, digest: "34940c494210c5c6e71538a2480b10b00d7dfdc2" },
]

let every = "cc53d8f0bc6ffe3f37ec123b078284215ab8ab1f"
let big = "51a9f8fb2aa4bf8f2c6deba715168058aa8c3539"
