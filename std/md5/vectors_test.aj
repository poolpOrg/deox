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
    "d41d8cd98f00b204e9800998ecf8427e",
    "900150983cd24fb0d6963f7d28e17f72",
    "8215ef0796a20bcaaae116d3876c664a",
    "03dd8807a93175fb062dfb55dc7d359c",
    "7707d6ae4e027c70eea2a935c2296f21",
]

let lengths: [25]Known = [
    Known{ n: 0, digest: "d41d8cd98f00b204e9800998ecf8427e" },
    Known{ n: 1, digest: "13733a6e73c7d0238651f7507c479553" },
    Known{ n: 2, digest: "ae838d044a5e63094c10ba4297703435" },
    Known{ n: 3, digest: "7e7a33876c72f9ff84103cec52892ca5" },
    Known{ n: 54, digest: "2200cd8b32804577195fec64d0f9618f" },
    Known{ n: 55, digest: "dd0d6fc36c5365d71877f0f6c5fd1bf0" },
    Known{ n: 56, digest: "5389716b401ffeb258cbbd29205c36f7" },
    Known{ n: 57, digest: "6099bbdaacca19a1dc4c85a249259a5a" },
    Known{ n: 63, digest: "93b45057988999356b2343e7ee0bf26f" },
    Known{ n: 64, digest: "cd561ec1e8ac2f1038a43a050e4c198b" },
    Known{ n: 65, digest: "75d69de9280ea2ba99a24e180afbafef" },
    Known{ n: 118, digest: "a7e8b66106a9725fc3831848587f4678" },
    Known{ n: 119, digest: "c9763cf772630bf56ed6e19dea29b207" },
    Known{ n: 120, digest: "3de75a28ad47125804bbb99491364007" },
    Known{ n: 121, digest: "8542ce37979026cfef82f6ca7cbbef62" },
    Known{ n: 127, digest: "4753a689396ef1a827b385d4690f2af6" },
    Known{ n: 128, digest: "3b92d7fdf3b8811ab8a99bae4aa1ed94" },
    Known{ n: 129, digest: "57b8d58e9030b70ec78694226f5999a9" },
    Known{ n: 182, digest: "11f781b9c85231abe7c033d59d3c0b28" },
    Known{ n: 183, digest: "7179e033ab5f7b7d7d311ca0a336affa" },
    Known{ n: 184, digest: "72bce0a16ff9ce74e6bef0a770d81e40" },
    Known{ n: 185, digest: "a9047a3291ce415f20b055b66294b68e" },
    Known{ n: 191, digest: "35cc4bdd5e54bbc5ef9ed4cec68d27fd" },
    Known{ n: 192, digest: "c7cd97ebf514086f31fbb41b007716ae" },
    Known{ n: 193, digest: "f0d239e5ddb08fe5988dda0a3efeeb0b" },
]

let every = "a93fe6f264ae1b02628904f733d64ec9"
let big = "e7e680058116f7d04860f2210b8fdba2"
