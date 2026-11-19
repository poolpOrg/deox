// Known answers, written by a script and not by hand. `rfc` holds the
// test cases of RFC 6070 (HMAC-SHA1), as Python's cryptography_vectors
// package ships them and without the one of 16777216 iterations, which
// would take most of a minute, and the two of RFC 7914 section 11
// (HMAC-SHA256). A grid is the SHA-256 of the keys, one after the other,
// for every combination of six password lengths around the block of the
// hash, three salt lengths, the iteration counts 1, 2, 3 and 10, and
// five output lengths up to two digests and five bytes, all cut from
// the test input. Every key is hashlib.pbkdf2_hmac's and agrees with
// the `cryptography` package's PBKDF2HMAC and, where openssl(1) accepts
// the inputs, with `openssl kdf PBKDF2`.

struct Rfc {
    hash: string
    password: string
    salt: string
    iterations: size
    n: size
    key: string
}

let rfc: [7]Rfc = [
    Rfc{ hash: "sha1", password: "70617373776f7264", salt: "73616c74", iterations: 1, n: 20, key: "0c60c80f961f0e71f3a9b524af6012062fe037a6" },
    Rfc{ hash: "sha1", password: "70617373776f7264", salt: "73616c74", iterations: 2, n: 20, key: "ea6c014dc72d6f8ccd1ed92ace1d41f0d8de8957" },
    Rfc{ hash: "sha1", password: "70617373776f7264", salt: "73616c74", iterations: 4096, n: 20, key: "4b007901b765489abead49d926f721d065a429c1" },
    Rfc{ hash: "sha1", password: "70617373776f726450415353574f524470617373776f7264", salt: "73616c7453414c5473616c7453414c5473616c7453414c5473616c7453414c5473616c74", iterations: 4096, n: 25, key: "3d2eec4fe41c849b80c8d83662c0e44a8b291a964cf2f07038" },
    Rfc{ hash: "sha1", password: "7061737300776f7264", salt: "7361006c74", iterations: 4096, n: 16, key: "56fa6aa75548099dcc37d7f03425e0c3" },
    Rfc{ hash: "sha256", password: "706173737764", salt: "73616c74", iterations: 1, n: 64, key: "55ac046e56e3089fec1691c22544b605f94185216dde0465e68b9d57c20dacbc49ca9cccf179b645991664b39d77ef317c71b845b1e30bd509112041d3a19783" },
    Rfc{ hash: "sha256", password: "50617373776f7264", salt: "4e61436c", iterations: 80000, n: 64, key: "4ddcd8f60b98be21830cee5ef22701f9641a4418d04c0414aeff08876b34ab56a1d425a1225833549adb841b51c9b3176a272bdebba1d078478f62b397f33c8d" },
]

struct Grid {
    name: string
    digest: string
}

let grids: [9]Grid = [
    Grid{ name: "md5", digest: "ee8f5ea36c47214aa5f1d472460017bb90b3f0540606336afa500134815e0614" },
    Grid{ name: "sha1", digest: "176f2185b16cb6a7cb41ed7d45581d5049245161d4579e69452f92c5787b2abd" },
    Grid{ name: "sha224", digest: "177e2969e03df21c2fa0781a735d080517b0e6ee8bc926c0e8f5d5dd3fa9ccb5" },
    Grid{ name: "sha256", digest: "8f5cf7e47a84c578cbd3523c27a3c7a3633a0d9d204998ac08c109d79fe16f31" },
    Grid{ name: "sha384", digest: "d3e0a7cacdb882a0e94288849d41cecd833a786c710ed9e2802bb575a1d0e259" },
    Grid{ name: "sha512", digest: "72aa38a1618845bf7a518c5ccea926eba3bea5c1fceb55b806db80a423b2af7d" },
    Grid{ name: "sha512_256", digest: "6c7a0840608c63809fdb28b93a81eedd98016e5139238f203d3880750a9ba384" },
    Grid{ name: "sha3_256", digest: "8c0e62d42079506daf441cee8522d77e38f35614f2da2841012f26425feb6ec0" },
    Grid{ name: "sha3_512", digest: "bfb7078c80b7951c4408d09260afeb9604b55484a2570220de0e299636e1cf66" },
]
