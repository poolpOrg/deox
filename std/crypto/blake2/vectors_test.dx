// Known answers, written by a script and not by hand: every digest is
// what Python's hashlib computes, and each one of the full size with no
// key is also what `openssl dgst -blake2b512` or `-blake2s256` prints,
// the script failing unless the two agree. `named` holds the digests of
// "", "abc" (the example of RFC 7693) and the quick brown fox, and of a
// million `a`; `lengths` the first n bytes of the test input for the n
// around every block boundary; `every` the digest of the digests of its
// first n bytes for every n up to three blocks and one byte; `big` the
// digest of all of it, a little over three megabytes. `grid` is the
// BLAKE2b-512 of the digests, one after the other, for every digest
// length, every key length from none to the longest and seven message
// lengths around the block; `salted` the same over digest lengths, key
// lengths, salts and personalisations at none, one byte, a middle and
// the longest. The key is cut from the test input at 5000, the salt at
// 6000 and the personalisation at 7000.

struct Known {
    n: size
    digest: string
}

let named_b: [4]string = [
    "786a02f742015903c6c6fd852552d272912f4740e15847618a86e217f71f5419d25e1031afee585313896444934eb04b903a685b1448b755d56f701afe9be2ce",
    "ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d17d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923",
    "a8add4bdddfd93e4877d2746e62817b116364a1fa7bc148d95090bc7333b3673f82401cf7aa2e4cb1ecd90296e3f14cb5413f8ed77be73045b13914cdcd6a918",
    "98fb3efb7206fd19ebf69b6f312cf7b64e3b94dbe1a17107913975a793f177e1d077609d7fba363cbba00d05f7aa4e4fa8715d6428104c0a75643b0ff3fd3eaf",
]

let lengths_b: [12]Known = [
    Known{ n: 0, digest: "786a02f742015903c6c6fd852552d272912f4740e15847618a86e217f71f5419d25e1031afee585313896444934eb04b903a685b1448b755d56f701afe9be2ce" },
    Known{ n: 1, digest: "903b5957ced61922ba3f3ddd93dff028803303d21c04934b80d82022d65e8b6753ff838860c4d65ca3bab2ac3c3cfb92e3367adc7fc58d05a6e8f49df5dcb913" },
    Known{ n: 2, digest: "55a23afe0b4d94d3e1aa37360991d31b551b20212aeadeae4c1ad719dcec034244beabcd7950bbfe75fef7ea35d9813c4f76bfe807f9e5c866567ed69d326b1e" },
    Known{ n: 127, digest: "418301457c284d2a9df669755009ca6e4a804dc83ca97dd2460511b32b444b54c9ee362f97730ea151c8e2338790f48d9b633b95955353931e1c637fc6ec8146" },
    Known{ n: 128, digest: "074c7566bab433ec69557d833e572376481b50b77d9e1f9bee5f4ce6b4550e731decbafecfb75bc88f8e4f8ca0caa85f73dad7169d10932c9afe845cca5c3005" },
    Known{ n: 129, digest: "668c94e6ea3aae79e2bd7d49f9ab4788e3ab7a373000b58ff90c32afd0a7ba3c2bc4983f4186703a5c8eb28286d21913af7d337caa64bd17e254e1d1da4ffaa0" },
    Known{ n: 255, digest: "61f1fd76df7332a6b226cef979081babfdad5b305c0402ab9953d537f3f3bb91f33f99f360775502bef4f3bfd386183a0f17906a593b6d4ec170029b60232c80" },
    Known{ n: 256, digest: "b0662493ff7cb719a60955cb9d215b63531666f6218acd367b2b4d8add829b1cde2749496ea3baccb89760fa54df234320818890568e597c18adb0badd61b2c9" },
    Known{ n: 257, digest: "917b35b80e4cba5a538e33e7a06b0cbbeda0f1a1e81969201981a16cc375eaa53d15c9d020966d5ae366deb23f05d49bbe988926265f79c027e3cf1c7876db6a" },
    Known{ n: 383, digest: "df5f24b1a51ec453f387bb5d605473b4d56fe6572d9790adb353642314f65d500537f1800e8dec53b0acbf11ed253df013f6b80ee33f4003310a235536de390f" },
    Known{ n: 384, digest: "98f51dba15d10cee3cf3ca6f30c8fede5f31b73e046dab68843b5f4995a5d053fcf777f10debbce5912186dd7edfa7d85c98d511427addaff07be1c27e908306" },
    Known{ n: 385, digest: "11857206a92e6d0a423460c94bfe8ec0155d0c737fbb77091738dd9e61bef8739389968a43d0efa1304735aac350aa686f60cfaf51cdbd19eb9bdb037e3e3fd5" },
]

let every_b = "04d12259d446e65aa52bffceb4a22e48f62d8356a9dc6b1bb51b5b9e3ee841cb7e67160f4af939b3e7541cf3cfae066050f20cea3d5adf30bb3ec279d12da4f0"
let big_b = "3e5ddce5ded86949ce7861b02aae6eb778ed70a291d6603eff9eac1ac26a0492c548d3ba97e1d91139c54a53347fdc5b3933092ab23a02d06124aa337686eb89"
let grid_b = "00f7e98a275450af6286a68944c79aa52e0842b51b22b045d0b1fcc916add9a1061fa00f92e7a790b9b8c8def3152c5d1b74a4856588c56c30f0df52e0094b96"    // 29120 digests
let salted_b = "9137729371551ca6940737a9a9e89ec4b75e2f7f5fb91bd8c3de2280d0095083249b1bc9129b1540eb7cc61759f69deb2408a1c5ffc2bd994f01317a0ac44a95"  // 960 digests

let named_s: [4]string = [
    "69217a3079908094e11121d042354a7c1f55b6482ca1a51e1b250dfd1ed0eef9",
    "508c5e8c327c14e2e1a72ba34eeb452f37458b209ed63a294d999b4c86675982",
    "606beeec743ccbeff6cbcdf5d5302aa855c256c29b88c8ed331ea1a6bf3c8812",
    "bec0c0e6cde5b67acb73b81f79a67a4079ae1c60dac9d2661af18e9f8b50dfa5",
]

let lengths_s: [12]Known = [
    Known{ n: 0, digest: "69217a3079908094e11121d042354a7c1f55b6482ca1a51e1b250dfd1ed0eef9" },
    Known{ n: 1, digest: "b0d287461e30a450dabfc1ed9eb404d3566be6bcdf207b6fd35428e4dab39ab3" },
    Known{ n: 2, digest: "3c2d0513a92b438194f2e62b17f228ef3a64f42cf9c25777c06459b95cb063d3" },
    Known{ n: 63, digest: "2644895ac7006433cc1b24d71659b72d1ceca850fd5e0b2c1d9046dba2d6ad58" },
    Known{ n: 64, digest: "e54ad56cdcf11dddd8dcb6d2ab80c8cf39a931aba93a617af1d91bc12588ffb6" },
    Known{ n: 65, digest: "e48ab906a2a6aa6635a132ee24df8daa02a00cb958fa829f405f102519de3f15" },
    Known{ n: 127, digest: "e4906cf13aaa1da2b638f7683b3bc7b267a7ba0e1b9862b43979c42203872031" },
    Known{ n: 128, digest: "8fefa3f58352fe721c27e11d710ab1cce9f9b72fdf3fbe4c9eb5a57cd91e5aa4" },
    Known{ n: 129, digest: "2972122706f138f713fba3baf39f9e31daf973a4bf6427d1464aa728b0d77791" },
    Known{ n: 191, digest: "377dbb21f29ad7f2e7235e2c9aed5f22f656d0ba661a1f3ba5cbc15ac710e98f" },
    Known{ n: 192, digest: "65aa9a33a8b129ded506cc570e6ad2d27d5a93b93047d57265ed8558513d0e43" },
    Known{ n: 193, digest: "b0dfab88bea3c0f52eecd5c85279d5dbd5de83b954efccfb2e144f1885345ec5" },
]

let every_s = "14e0f7c620f2059e186f61b6647bb9de9a9c733a1834462c06046ce3d0ea0235"
let big_s = "c1b40b59386532783fc0b75cb6366fa833141ddfa162d13f21d7e38b0b6a99e3"
let grid_s = "d310cc69268776d0f42bed8acad9db4abc5d51b860f6c2dbc1f2bd00738507d791038b184b2ec9f3a4fc2c62b79d41b2968ed95fcee7844a6dc01ac656ab7799"    // 7392 digests
let salted_s = "ec6a270423cb347f44f73b6731e739580b3cb8d8ea7d81e1c900566e03051e131c35abb9fad4f874d85a451cb7872c539100b878fb51cf8b2de9e63656a1e42c"  // 960 digests

struct Case {
    variant: string
    size: size
    key: size
    salt: size
    person: size
    n: size
    digest: string
}

let cases: [14]Case = [
    Case{ variant: "b", size: 1, key: 0, salt: 0, person: 0, n: 0, digest: "2e" },
    Case{ variant: "b", size: 64, key: 64, salt: 0, person: 0, n: 0, digest: "2b9207683d47ced1907812b9cefc42820eb5f5a3df65751be3a997deb4e0437b70ae0c7226ed767884913fadc04792b66b411131ede82c8b1e81b0087fe70bd9" },
    Case{ variant: "b", size: 20, key: 1, salt: 0, person: 0, n: 128, digest: "f126b3be93d61c186a921ffc68b966b1bb345d55" },
    Case{ variant: "b", size: 64, key: 64, salt: 16, person: 16, n: 129, digest: "91de50d68fcf29bf5d91f131330caac10cf66271347ab9655779228aca0ea1f54a78f3ac2b6d00306a4c4cb3e5e0705f4402f2a2dd375420ff67559ae1e4ff6d" },
    Case{ variant: "b", size: 17, key: 0, salt: 3, person: 0, n: 5, digest: "2d0a2aa43f0bc16d4ca9c5594a4492923a" },
    Case{ variant: "b", size: 63, key: 0, salt: 0, person: 15, n: 256, digest: "f2fe3d03e05eeb68769c515c9f551fd2c652bdd1e1058eee20f00690cf63bfe843fb8c5c4d997f965f035cf41aa06afb8b04db67d2fd186d0ccef19135de7e" },
    Case{ variant: "b", size: 32, key: 7, salt: 1, person: 1, n: 1000, digest: "47e0c56c71357cfb90153427f57a6274a7aa4021cd8cc2de4cfabef8c029a970" },
    Case{ variant: "s", size: 1, key: 0, salt: 0, person: 0, n: 0, digest: "a1" },
    Case{ variant: "s", size: 32, key: 32, salt: 0, person: 0, n: 0, digest: "29fbf607a77e56314dbb806bc84e6270bbf2e521eafb75283e31fab227acff3f" },
    Case{ variant: "s", size: 20, key: 1, salt: 0, person: 0, n: 64, digest: "72fcab56db75652ec2853f7b2ad1315a5eaaff46" },
    Case{ variant: "s", size: 32, key: 32, salt: 8, person: 8, n: 65, digest: "1fe9188548dfba0ddc56730737cfbabdbaa7d79de75aace07f68d1806d67cd78" },
    Case{ variant: "s", size: 17, key: 0, salt: 3, person: 0, n: 5, digest: "4200427785c17f5a3a66c6feaa3b27cb12" },
    Case{ variant: "s", size: 31, key: 0, salt: 0, person: 7, n: 128, digest: "eff9db2bc33e8fb5f1bb54c9b20e711c358d6fdc9d665f1eb546e17482620c" },
    Case{ variant: "s", size: 32, key: 7, salt: 1, person: 1, n: 1000, digest: "1caff6a1cb78c2d4b4ac1ae2e2bdef3f2d6f5b5d3b1f4823881a8a4c002df917" },
]
