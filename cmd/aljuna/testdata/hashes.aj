// The hashes a Map uses, for keys of each shape, one per line in
// hexadecimal: the test computes the same values from the seed in
// ALJUNA_HASH_SEED. Then a map's keys in the order the map gives them,
// which differs from seed to seed.

import "hash"

type Port = u16

struct Route {
    host: string
    port: Port
}

enum Key {
    Id(int)
    Name(string)
    Nothing
}

fn main() {
    // One word.
    for n in [0, 1, 2, -1, 42, 1 << 20, 1 << 40, 9223372036854775807] {
        print(f"{hash.of(n):016x}")
    }
    print(f"{hash.of(u8(200)):016x}")
    print(f"{hash.of(true):016x}")
    print(f"{hash.of(Port(443)):016x}")
    // One string, of every length around a word.
    let text = "the quick brown fox jumps"
    for len in 0..text.len() + 1 {
        print(f"{hash.of(text[0..len]):016x}")
    }
    // Words in sequence: a tuple, a struct, each variant of an enum.
    print(f"{hash.of((7, "seven")):016x}")
    print(f"{hash.of(Route{ host: "example.com", port: 443 }):016x}")
    print(f"{hash.of(Key.Id(9)):016x}")
    print(f"{hash.of(Key.Name("nine")):016x}")
    print(f"{hash.of(Key.Nothing):016x}")
    print(f"{hash.of(u128(1) << 100):016x}")

    var m = Map[string, int]()
    for i in 0..40 { m.insert(f"k{i}", i) }
    var order = strbuf()
    for (k, _) in m {
        order.push(k)
        order.push(" ")
    }
    print(order.into_string())
}
