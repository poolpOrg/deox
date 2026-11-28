// Known answers, written by a script and not by hand. `rfc` holds the
// first three test vectors of RFC 7914 section 12, as Python's
// cryptography_vectors package ships them; the fourth fills 1 GiB and is
// checked by the script and by hand, not here. A grid is the SHA-256 of
// the keys, one after the other, for N of 2, 16 and 1024, r of 1, 2 and
// 8 and p of 1, 2 and 4, three times each with lengths of password, of
// salt and of output that move with the case, the password and the salt
// cut from the test input at 1000 and at 2000 and each empty once. `cases`
// spells a few out, at N = 16384 too. Every key is hashlib.scrypt's and
// agrees with `openssl kdf SCRYPT` wherever openssl(1) takes the
// inputs.

struct Rfc {
    password: string
    salt: string
    n: size
    r: size
    p: size
    key: string
}

let rfc: [3]Rfc = [
    Rfc{ password: "", salt: "", n: 16, r: 1, p: 1, key: "77d6576238657b203b19ca42c18a0497f16b4844e3074ae8dfdffa3fede21442fcd0069ded0948f8326a753a0fc81f17e8d3e0fb2e0d3628cf35e20c38d18906" },
    Rfc{ password: "password", salt: "NaCl", n: 1024, r: 8, p: 16, key: "fdbabe1c9d3472007856e7190d01e9fe7c6ad7cbc8237830e77376634b3731622eaf30d92e22a3886ff109279d9830dac727afb94a83ee6d8360cbdfa2cc0640" },
    Rfc{ password: "pleaseletmein", salt: "SodiumChloride", n: 16384, r: 8, p: 1, key: "7023bdcb3afd7348461c06cd81fd38ebfda8fbba904f8e3ea9b543f6545da1f2d5432955613f0fcf62d49705242a9af9e61e85dc0d651e40dfcf017b45575887" },
]

let grid = "774ddefff203a3dbcf6b6e528c869a64f9b068ec99271790ebdcfc34c1dfa7b4"  // 81 keys

struct Case {
    password: size
    salt: size
    n: size
    r: size
    p: size
    len: size
    key: string
}

let cases: [9]Case = [
    Case{ password: 0, salt: 0, n: 2, r: 1, p: 1, len: 1, key: "fa" },
    Case{ password: 8, salt: 16, n: 16, r: 2, p: 2, len: 32, key: "315ba15d2cc5ce938ab83d9c0a000f4ace7916c6f1fbb7ed7f03df989cd236e0" },
    Case{ password: 20, salt: 8, n: 1024, r: 8, p: 1, len: 64, key: "e4007a7f65ebd9f3194b1c56ec00f40928338ea969a1f766201e1449929219ec0b328ecf4474ef6abfe1278645af718e4c9902ce2d000bbfe75e859df517a0da" },
    Case{ password: 5, salt: 5, n: 32768, r: 1, p: 1, len: 16, key: "1bc62056bb520985327a0f25e3287d65" },
    Case{ password: 64, salt: 16, n: 4, r: 1, p: 4, len: 100, key: "c674358e78dbf0e6b3be702a117ff4ef29d14c52a97734a8927053be875cd2e956e2b8b8cd195b3b419c47559c8fb50c8f433f315b109c7275ea0e5314420a66b4cadb68245057d2b9fbbea5cf2064300443071cb480ca8227553c624265335be1c23036" },
    Case{ password: 9, salt: 16, n: 16384, r: 1, p: 1, len: 32, key: "abb78e4b104b8b6c91ddac4fdd37aae6cb3c1a1f4c7f9dc6d5405e2215ffbc22" },
    Case{ password: 9, salt: 16, n: 16384, r: 2, p: 1, len: 32, key: "e5f06d31d44b1fd89253d1c65e31744f8db993ede2705e8e87ad16fee5c3f45b" },
    Case{ password: 9, salt: 16, n: 2, r: 32, p: 3, len: 33, key: "3588d6fd6dfdb7ef98ce020771ed6f8e0c90ff0aab36bda6b9f722a354f61c065f" },
    Case{ password: 9, salt: 16, n: 16384, r: 8, p: 1, len: 32, key: "5df32a9ff6f2b74c3d83de57b74a8301de0702951e04ac8d4949a2fad3cb173e" },
]
