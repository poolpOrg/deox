// Known answers, written by a script and not by hand. `rfc5869` is the
// seven test cases of RFC 5869 as Python's cryptography_vectors package
// ships them. A grid is the SHA-256 of the outputs, one after the other,
// for every combination of four lengths of keying material, four of
// salt, three of info and seven of output, from one byte to the limit
// of 255 digests, all cut from the test input. Every output was computed
// three ways that agree: a few lines of Python over the hmac module,
// the `cryptography` package's HKDF and HKDFExpand, and, where
// openssl(1) accepts the lengths, `openssl kdf HKDF`.

struct Rfc {
    hash: string
    ikm: string
    salt: string
    info: string
    n: size
    prk: string
    okm: string
}

let rfc5869: [7]Rfc = [
    Rfc{
        hash: "sha256",
        ikm: "0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b",
        salt: "000102030405060708090a0b0c",
        info: "f0f1f2f3f4f5f6f7f8f9",
        n: 42,
        prk: "077709362c2e32df0ddc3f0dc47bba6390b6c73bb50f9c3122ec844ad7c2b3e5",
        okm: "3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865",
    },
    Rfc{
        hash: "sha256",
        ikm: "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f404142434445464748494a4b4c4d4e4f",
        salt: "606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e9fa0a1a2a3a4a5a6a7a8a9aaabacadaeaf",
        info: "b0b1b2b3b4b5b6b7b8b9babbbcbdbebfc0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedfe0e1e2e3e4e5e6e7e8e9eaebecedeeeff0f1f2f3f4f5f6f7f8f9fafbfcfdfeff",
        n: 82,
        prk: "06a6b88c5853361a06104c9ceb35b45cef760014904671014a193f40c15fc244",
        okm: "b11e398dc80327a1c8e7f78c596a49344f012eda2d4efad8a050cc4c19afa97c59045a99cac7827271cb41c65e590e09da3275600c2f09b8367793a9aca3db71cc30c58179ec3e87c14c01d5c1f3434f1d87",
    },
    Rfc{
        hash: "sha256",
        ikm: "0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b",
        salt: "",
        info: "",
        n: 42,
        prk: "19ef24a32c717b167f33a91d6f648bdf96596776afdb6377ac434c1c293ccb04",
        okm: "8da4e775a563c18f715f802a063c5a31b8a11f5c5ee1879ec3454e5f3c738d2d9d201395faa4b61a96c8",
    },
    Rfc{
        hash: "sha1",
        ikm: "0b0b0b0b0b0b0b0b0b0b0b",
        salt: "000102030405060708090a0b0c",
        info: "f0f1f2f3f4f5f6f7f8f9",
        n: 42,
        prk: "9b6c18c432a7bf8f0e71c8eb88f4b30baa2ba243",
        okm: "085a01ea1b10f36933068b56efa5ad81a4f14b822f5b091568a9cdd4f155fda2c22e422478d305f3f896",
    },
    Rfc{
        hash: "sha1",
        ikm: "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f404142434445464748494a4b4c4d4e4f",
        salt: "606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e9fa0a1a2a3a4a5a6a7a8a9aaabacadaeaf",
        info: "b0b1b2b3b4b5b6b7b8b9babbbcbdbebfc0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedfe0e1e2e3e4e5e6e7e8e9eaebecedeeeff0f1f2f3f4f5f6f7f8f9fafbfcfdfeff",
        n: 82,
        prk: "8adae09a2a307059478d309b26c4115a224cfaf6",
        okm: "0bd770a74d1160f7c9f12cd5912a06ebff6adcae899d92191fe4305673ba2ffe8fa3f1a4e5ad79f3f334b3b202b2173c486ea37ce3d397ed034c7f9dfeb15c5e927336d0441f4c4300e2cff0d0900b52d3b4",
    },
    Rfc{
        hash: "sha1",
        ikm: "0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b",
        salt: "",
        info: "",
        n: 42,
        prk: "da8c8a73c7fa77288ec6f5e7c297786aa0d32d01",
        okm: "0ac1af7002b3d761d1e55298da9d0506b9ae52057220a306e07b6b87e8df21d0ea00033de03984d34918",
    },
    Rfc{
        hash: "sha1",
        ikm: "0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c",
        salt: "",
        info: "",
        n: 42,
        prk: "2adccada18779e7c2077ad2eb19d3f3e731385dd",
        okm: "2c91117204d745f3500d636a62f64f0ab3bae548aa53d423b0d1f27ebba6f5e5673a081d70cce7acfc48",
    },
]

struct Grid {
    name: string
    digest: string
}

let grids: [9]Grid = [
    Grid{ name: "md5", digest: "6e851635be3d765948705ab69346c9072b4efc866c2b5b19f1968bfc83cfe327" },
    Grid{ name: "sha1", digest: "d298b95a8532fdea46e9fce7aedef6f21bff197b6408030a0f307a480d1dbce5" },
    Grid{ name: "sha224", digest: "3c6b648061ea62e716238c799f45fde26987d286110656f09d41dd2f035f5335" },
    Grid{ name: "sha256", digest: "09ea609f16a7a902baacd4995d9e434bcf4edbfe23a23024d87a2f3d65a15dc8" },
    Grid{ name: "sha384", digest: "36950340b374071d05f3f973bafbe13566edd403b4a8069a7628c56a25aa9853" },
    Grid{ name: "sha512", digest: "12d792996f1c73cf6b7a0d72e95014a6278938f04ddd352ec1911b0a555710ac" },
    Grid{ name: "sha512_256", digest: "cfda8ca32c48da597df978766e3f801b8fe925ad6e0796e67368eac358fabb9e" },
    Grid{ name: "sha3_256", digest: "19e49eafb797fa6017c7885dd69f0624e1a922d8fb80e701084cf9929727175b" },
    Grid{ name: "sha3_512", digest: "57c671631be257d91c76caec8d16f11830e23ef097f7f2e10fc02b397bd94065" },
]
