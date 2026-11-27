// Known answers, written by a script and not by hand. The cases of
// RFC 4231 and RFC 2202 are read from the files of Python's
// cryptography_vectors package, and every tag in them is recomputed by
// Python's hmac and by `openssl dgst -mac HMAC`: the three agree. A
// grid is the SHA-256 of the tags, one after the other, for a key of
// each of six lengths around the block of the hash (bytes 9000 and on
// of the test input) and a message of each of the same six lengths
// (its first bytes): Python's hmac, each tag but those under the empty
// key confirmed by openssl. The BLAKE3 grid is Python's hmac over the
// Rust library's binding alone.

struct Rfc4231 {
    key: string
    msg: string
    sha224: string
    sha256: string
    sha384: string
    sha512: string
}

let rfc4231: [6]Rfc4231 = [
    Rfc4231{
        key: "0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b",
        msg: "4869205468657265",
        sha224: "896fb1128abbdf196832107cd49df33f47b4b1169912ba4f53684b22",
        sha256: "b0344c61d8db38535ca8afceaf0bf12b881dc200c9833da726e9376c2e32cff7",
        sha384: "afd03944d84895626b0825f4ab46907f15f9dadbe4101ec682aa034c7cebc59cfaea9ea9076ede7f4af152e8b2fa9cb6",
        sha512: "87aa7cdea5ef619d4ff0b4241a1d6cb02379f4e2ce4ec2787ad0b30545e17cdedaa833b7d6b8a702038b274eaea3f4e4be9d914eeb61f1702e696c203a126854",
    },
    Rfc4231{
        key: "4a656665",
        msg: "7768617420646f2079612077616e7420666f72206e6f7468696e673f",
        sha224: "a30e01098bc6dbbf45690f3a7e9e6d0f8bbea2a39e6148008fd05e44",
        sha256: "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843",
        sha384: "af45d2e376484031617f78d2b58a6b1b9c7ef464f5a01b47e42ec3736322445e8e2240ca5e69e2c78b3239ecfab21649",
        sha512: "164b7a7bfcf819e2e395fbe73b56e0a387bd64222e831fd610270cd7ea2505549758bf75c05a994a6d034f65f8f0e6fdcaeab1a34d4a6b4b636e070a38bce737",
    },
    Rfc4231{
        key: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
        msg: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
        sha224: "7fb3cb3588c6c1f6ffa9694d7d6ad2649365b0c1f65d69d1ec8333ea",
        sha256: "773ea91e36800e46854db8ebd09181a72959098b3ef8c122d9635514ced565fe",
        sha384: "88062608d3e6ad8a0aa2ace014c8a86f0aa635d947ac9febe83ef4e55966144b2a5ab39dc13814b94e3ab6e101a34f27",
        sha512: "fa73b0089d56a284efb0f0756c890be9b1b5dbdd8ee81a3655f83e33b2279d39bf3e848279a722c806b485a47e67c807b946a337bee8942674278859e13292fb",
    },
    Rfc4231{
        key: "0102030405060708090a0b0c0d0e0f10111213141516171819",
        msg: "cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd",
        sha224: "6c11506874013cac6a2abc1bb382627cec6a90d86efc012de7afec5a",
        sha256: "82558a389a443c0ea4cc819899f2083a85f0faa3e578f8077a2e3ff46729665b",
        sha384: "3e8a69b7783c25851933ab6290af6ca77a9981480850009cc5577c6e1f573b4e6801dd23c4a7d679ccf8a386c674cffb",
        sha512: "b0ba465637458c6990e5a8c5f61d4af7e576d97ff94b872de76f8050361ee3dba91ca5c11aa25eb4d679275cc5788063a5f19741120c4f2de2adebeb10a298dd",
    },
    Rfc4231{
        key: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
        msg: "54657374205573696e67204c6172676572205468616e20426c6f636b2d53697a65204b6579202d2048617368204b6579204669727374",
        sha224: "95e9a0db962095adaebe9b2d6f0dbce2d499f112f2d2b7273fa6870e",
        sha256: "60e431591ee0b67f0d8a26aacbf5b77f8e0bc6213728c5140546040f0ee37f54",
        sha384: "4ece084485813e9088d2c63a041bc5b44f9ef1012a2b588f3cd11f05033ac4c60c2ef6ab4030fe8296248df163f44952",
        sha512: "80b24263c7c1a3ebb71493c1dd7be8b49b46d1f41b4aeec1121b013783f8f3526b56d037e05f2598bd0fd2215d6a1e5295e64f73f63f0aec8b915a985d786598",
    },
    Rfc4231{
        key: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
        msg: "5468697320697320612074657374207573696e672061206c6172676572207468616e20626c6f636b2d73697a65206b657920616e642061206c6172676572207468616e20626c6f636b2d73697a6520646174612e20546865206b6579206e6565647320746f20626520686173686564206265666f7265206265696e6720757365642062792074686520484d414320616c676f726974686d2e",
        sha224: "3a854166ac5d9f023f54d517d0b39dbd946770db9c2b95c9f6f565d1",
        sha256: "9b09ffa71b942fcb27635fbcd5b0e944bfdc63644f0713938a7f51535c3a35e2",
        sha384: "6617178e941f020d351e2f254e8fd32c602420feb0b8fb9adccebb82461e99c5a678cc31e799176d3860e6110c46523e",
        sha512: "e37b6a775dc87dbaa4dfa9f96e5e3ffddebd71f8867289865df5a32d20cdc944b6022cac3c4982b10d5eeb55c3e4de15134676fb6de0446065c97440fa8c6a58",
    },
]

// RFC 4231 test case 5: a key of twenty 0x0c bytes, the tag cut to its
// first 16 bytes.
let truncated_sha256 = "a3b6167473100ee06e0c796c2955552b"
let truncated_sha512 = "415fad6271580a531d4179bc891d87a6"

struct Rfc2202 {
    key: string
    msg: string
    tag: string
}

let rfc2202_md5: [7]Rfc2202 = [
    Rfc2202{ key: "0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b", msg: "4869205468657265", tag: "9294727a3638bb1c13f48ef8158bfc9d" },
    Rfc2202{ key: "4a656665", msg: "7768617420646f2079612077616e7420666f72206e6f7468696e673f", tag: "750c783e6ab0b503eaa86e310a5db738" },
    Rfc2202{ key: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", msg: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", tag: "56be34521d144c88dbb8c733f0e8b3f6" },
    Rfc2202{ key: "0102030405060708090a0b0c0d0e0f10111213141516171819", msg: "cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd", tag: "697eaf0aca3a3aea3a75164746ffaa79" },
    Rfc2202{ key: "0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c", msg: "546573742057697468205472756e636174696f6e", tag: "56461ef2342edc00f9bab995690efd4c" },
    Rfc2202{ key: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", msg: "54657374205573696e67204c6172676572205468616e20426c6f636b2d53697a65204b6579202d2048617368204b6579204669727374", tag: "6b1ab7fe4bd7bf8f0b62e6ce61b9d0cd" },
    Rfc2202{ key: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", msg: "54657374205573696e67204c6172676572205468616e20426c6f636b2d53697a65204b657920616e64204c6172676572205468616e204f6e6520426c6f636b2d53697a652044617461", tag: "6f630fad67cda0ee1fb1f562db3aa53e" },
]

let rfc2202_sha1: [7]Rfc2202 = [
    Rfc2202{ key: "0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b", msg: "4869205468657265", tag: "b617318655057264e28bc0b6fb378c8ef146be00" },
    Rfc2202{ key: "4a656665", msg: "7768617420646f2079612077616e7420666f72206e6f7468696e673f", tag: "effcdf6ae5eb2fa2d27416d5f184df9c259a7c79" },
    Rfc2202{ key: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", msg: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", tag: "125d7342b9ac11cd91a39af48aa17b4f63f175d3" },
    Rfc2202{ key: "0102030405060708090a0b0c0d0e0f10111213141516171819", msg: "cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd", tag: "4c9007f4026250c6bc8414f9bf50c86c2d7235da" },
    Rfc2202{ key: "0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c", msg: "546573742057697468205472756e636174696f6e", tag: "4c1a03424b55e07fe7f27be1d58bb9324a9a5a04" },
    Rfc2202{ key: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", msg: "54657374205573696e67204c6172676572205468616e20426c6f636b2d53697a65204b6579202d2048617368204b6579204669727374", tag: "aa4ae5e15272d00e95705637ce8a3b55ed402112" },
    Rfc2202{ key: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", msg: "54657374205573696e67204c6172676572205468616e20426c6f636b2d53697a65204b657920616e64204c6172676572205468616e204f6e6520426c6f636b2d53697a652044617461", tag: "e8e99d0f45237d786d6bbaa7965c7808bbff1a91" },
]

struct Grid {
    name: string
    digest: string
}

let grids: [13]Grid = [
    Grid{ name: "md5", digest: "0dc069573b195e826356010289780a6965246212b58c093fba4d9ebfe2256424" },
    Grid{ name: "sha1", digest: "7fc9389d59ff74b82d979bbfa941d3d127f1673f201b1871e2b5611e8bd0d93f" },
    Grid{ name: "sha224", digest: "e74bb9995a25c074c0dd1805c7058794127555f8fa5ef2687069fbe80e41a9c9" },
    Grid{ name: "sha256", digest: "1d2e8e11bed842ec4f4bff0592bbcf1cb0f945b19e9bab5b049a49b760f303b9" },
    Grid{ name: "sha384", digest: "74c309c5499566691922e0d727f4bcc51a33fee6e84adc5eee013758b82ac210" },
    Grid{ name: "sha512", digest: "10d8330c3a5ec253d530799226bd56ad1ff76221243d375c2c50f2180cb66fe9" },
    Grid{ name: "sha512_224", digest: "92813f458469d6ab8028f56eeae9aefe2729da07755e0ed56f3040185d37939f" },
    Grid{ name: "sha512_256", digest: "b92424fd9b8dfe63a1df350d19e8b291574e7876c4f16f4154cf88e81b187374" },
    Grid{ name: "sha3_224", digest: "f1835795fc4fc650097e6b196077df6a2f88da2e1fc110de4224d2b4d92a3605" },
    Grid{ name: "sha3_256", digest: "611440ddd7288b0e538cb50185cd11ac71c970089761b25b0e916b114e96dd43" },
    Grid{ name: "sha3_384", digest: "ac3f4ab9b10e1f26b11be7266ee0f6307daa49ef9f38c1dfe2fd0f5a49314fea" },
    Grid{ name: "sha3_512", digest: "17788c8194b76bf1999a5a2ab8c426035817a44d77280389ecfa451797416a3d" },
    Grid{ name: "blake3", digest: "559ac0f1cb9a31dbdc9f80564690c8e3b820f1acf81d0d54173a280ccfcfe43b" },
]
