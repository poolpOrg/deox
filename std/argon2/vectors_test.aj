// Known answers, written by a script and not by hand: every tag is what
// the reference implementation in C computes, through Python's
// argon2-cffi. `rfc` holds the three test vectors of RFC 9106 section 5,
// read from the kats/ files of the reference implementation and
// computed again by it. A grid is the SHA-256 of the tags, one after the
// other, of one kind of Argon2 for 1, 2 and 3 passes over 8, 9, 16, 37
// and 64 KiB in every number of lanes of 1, 2, 3, 4 and 8 that the
// memory allows, with tags of 4, 16, 32, 64, 65, 128 and 1000 bytes,
// each without and then with a secret and associated data. `cases`
// spells a few out, at 1024 KiB too. The password is cut from the test
// input at 1000, the salt at 2000, the secret at 3000 and the associated
// data at 4000.

struct Rfc {
    kind: string
    time: size
    memory: size
    lanes: size
    password: string
    salt: string
    secret: string
    data: string
    tag: string
}

let rfc: [3]Rfc = [
    Rfc{
        kind: "d",
        time: 3,
        memory: 32,
        lanes: 4,
        password: "0101010101010101010101010101010101010101010101010101010101010101",
        salt: "02020202020202020202020202020202",
        secret: "0303030303030303",
        data: "040404040404040404040404",
        tag: "512b391b6f1162975371d30919734294f868e3be3984f3c1a13a4db9fabe4acb",
    },
    Rfc{
        kind: "i",
        time: 3,
        memory: 32,
        lanes: 4,
        password: "0101010101010101010101010101010101010101010101010101010101010101",
        salt: "02020202020202020202020202020202",
        secret: "0303030303030303",
        data: "040404040404040404040404",
        tag: "c814d9d1dc7f37aa13f0d77f2494bda1c8de6b016dd388d29952a4c4672b6ce8",
    },
    Rfc{
        kind: "id",
        time: 3,
        memory: 32,
        lanes: 4,
        password: "0101010101010101010101010101010101010101010101010101010101010101",
        salt: "02020202020202020202020202020202",
        secret: "0303030303030303",
        data: "040404040404040404040404",
        tag: "0d640df58d78766c08c037a34a8b53c9d01ef0452d75b65eb52520e96b01e659",
    },
]

struct Grid {
    kind: string
    digest: string
}

let grids: [3]Grid = [
    Grid{ kind: "d", digest: "979ce62fae868c4c1fa6b7ebda4c5160a8341a6efdf4852decd58ada647749ac" },
    Grid{ kind: "i", digest: "d38ec9f55a0475a6bd624e16682eb259b297dafce4374a7bcf39b12c5d32fbff" },
    Grid{ kind: "id", digest: "a5ea63b8f5e9e5f9589ee8758b4ab6423e862e983325a643fc7c0fec4fa07d93" },
]

struct Case {
    kind: string
    time: size
    memory: size
    lanes: size
    n: size
    password: size
    salt: size
    secret: size
    data: size
    tag: string
}

let cases: [18]Case = [
    Case{ kind: "d", time: 1, memory: 8, lanes: 1, n: 4, password: 0, salt: 8, secret: 0, data: 0, tag: "520ecfa0" },
    Case{ kind: "d", time: 2, memory: 37, lanes: 3, n: 65, password: 9, salt: 16, secret: 0, data: 0, tag: "fa40efdd3021a494f97d60db4202b92531c6b5db98718a1dd3ea47ed704bffc7c4eaa43c0c13fd3085e33aa6dac0ff82f48947ffa2d23fee2da4d2c28df8444f1f" },
    Case{ kind: "d", time: 3, memory: 64, lanes: 8, n: 32, password: 32, salt: 16, secret: 32, data: 12, tag: "d190b078c2d08fce6979240d4da5fa28f33c4cd5246dc2d3ff20678dd2fa4615" },
    Case{ kind: "d", time: 1, memory: 1024, lanes: 1, n: 32, password: 8, salt: 16, secret: 0, data: 0, tag: "8676c99e9820ae7d08975ab60ccf2a37252c842bf24a9c954d6192121dc3273f" },
    Case{ kind: "d", time: 2, memory: 1024, lanes: 4, n: 64, password: 40, salt: 16, secret: 5, data: 0, tag: "8210e5c9d14830692f72e0b86c4987dd2a4228d13f202d4030a9470514b013257f4e0e9008fdc36967a8013022299e97025da8d9f92e91f8a51fb11c9f876360" },
    Case{ kind: "d", time: 3, memory: 1024, lanes: 3, n: 33, password: 1, salt: 8, secret: 0, data: 7, tag: "883a7f42184919d5212947ea9c67f2c9427f46f76aff9dc081141028af7a689797" },
    Case{ kind: "i", time: 1, memory: 8, lanes: 1, n: 4, password: 0, salt: 8, secret: 0, data: 0, tag: "52b4e473" },
    Case{ kind: "i", time: 2, memory: 37, lanes: 3, n: 65, password: 9, salt: 16, secret: 0, data: 0, tag: "6bc4dda0f48010e6ca279bbdd6e2714a0571d3f91edce44a8f4f25d3d130e6653afc517ddd58efeb1ab8624dfc88ebf79b246754543745fda0d6770ca6a128379b" },
    Case{ kind: "i", time: 3, memory: 64, lanes: 8, n: 32, password: 32, salt: 16, secret: 32, data: 12, tag: "0c4e74924b5d92bee4df48d0f3970bed88ede2fc693dde0dee8c923a1c2a575a" },
    Case{ kind: "i", time: 1, memory: 1024, lanes: 1, n: 32, password: 8, salt: 16, secret: 0, data: 0, tag: "5525baa6a0892b1d9bbae6bea5b49c45c7c3aba95210f8a0f1a6013acfde907a" },
    Case{ kind: "i", time: 2, memory: 1024, lanes: 4, n: 64, password: 40, salt: 16, secret: 5, data: 0, tag: "450f641fedcd213e8504c68c39f88c1b3d3c99cd5a8a4e78b871d3515829c106b7887a2c92b4fbf620016eb6a10f6d4aa74f8b5e5191726c77145c72ad729343" },
    Case{ kind: "i", time: 3, memory: 1024, lanes: 3, n: 33, password: 1, salt: 8, secret: 0, data: 7, tag: "b102501b323898f26887696dbfc42d7e0ad2ed9e515f8530e5ebbc482cf8f9aac3" },
    Case{ kind: "id", time: 1, memory: 8, lanes: 1, n: 4, password: 0, salt: 8, secret: 0, data: 0, tag: "93f7d675" },
    Case{ kind: "id", time: 2, memory: 37, lanes: 3, n: 65, password: 9, salt: 16, secret: 0, data: 0, tag: "59f35d1ec21c3bcbbb78289ca814147db70860c16a53236815db00eeed4eae142b867fde4027c2ae8ac3e1924f5e14c98dc0e8a4b12dde60c08fedb0bc43f528ff" },
    Case{ kind: "id", time: 3, memory: 64, lanes: 8, n: 32, password: 32, salt: 16, secret: 32, data: 12, tag: "187b9738a69a13e5393d5ea748910415ffc2e935b50729c22552ab0588d085a6" },
    Case{ kind: "id", time: 1, memory: 1024, lanes: 1, n: 32, password: 8, salt: 16, secret: 0, data: 0, tag: "89d36d71ac14c98c67fb29e057c9a072fcc9b72924844dcc963edb624efbbae6" },
    Case{ kind: "id", time: 2, memory: 1024, lanes: 4, n: 64, password: 40, salt: 16, secret: 5, data: 0, tag: "94790f889c7b38ba91a3114e105ada221b91a83a64a53aee5d8e22f0b66d37c7ebf2a2c06b75aec77e1460c965fd7d42c17027de7dbf411d41a9fc95f3266ae8" },
    Case{ kind: "id", time: 3, memory: 1024, lanes: 3, n: 33, password: 1, salt: 8, secret: 0, data: 7, tag: "fe645e117e4ca03bf764c59978ab94a4e3f3a42238bbe2351d3f7ca51186193e90" },
]
