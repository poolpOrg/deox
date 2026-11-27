// noise is n bytes from a linear congruential generator, the input the
// answers below were computed over.
fn noise(n: size) -> string {
    mut state: u64 = 2026
    mut sb = strbuf()
    for _ in 0..n {
        state = u64.wrapping_add(u64.wrapping_mul(state, 6364136223846793005), 1442695040888963407)
        sb.push_byte(u8.truncate(state >> 56))
    }
    return sb.into_string()
}

// The sums of the first n bytes of noise, by the reference
// implementation (xxhash.h as zstd 1.5.7 carries it): n, XXH32 with
// seeds 0 and 2026, XXH64 with seeds 0 and 2026.
let answers: [20](size, u32, u32, u64, u64) = [
    (0, 0x02cc5d05, 0x9fdcd660, 0xef46db3751d8e999, 0xf6cf42b7763825c2),
    (1, 0x182ffd46, 0xa6b113ea, 0x0c9c6bc6d369b7d8, 0x68b4101d06aa820b),
    (3, 0xb62c2f44, 0xaec12bae, 0x1a37d7b979278ac5, 0xb7d3d52d32397d34),
    (4, 0x8a471963, 0xe48d5170, 0xdb9baac811166ee4, 0x04d0bb00546d0cf6),
    (5, 0x15473416, 0xe4c9f702, 0x5015c1336b7476c9, 0x3aa05264cc690e7f),
    (7, 0xbaae1857, 0xe5508daa, 0x8c01a26e18f30519, 0x3217ff29f8d3aa84),
    (8, 0x713ccf5c, 0x99993835, 0x781bf0c03d389e3f, 0x5b68eb7a9d9124d2),
    (12, 0x846d9cd6, 0x28c869c1, 0x1c647eb5e5f63b8c, 0x4736528693770080),
    (15, 0x0c4daaed, 0xba895146, 0xf18a9c0ec6725edd, 0xea5aa4db88e50003),
    (16, 0xef8ec030, 0xcdfc69f9, 0x2edfc3cbb12f567f, 0xa3be7acd37813537),
    (17, 0xa9e29401, 0x424f2268, 0xd02771d4992f4185, 0xffc392a4f7361bd7),
    (31, 0x386d6b23, 0x21d09279, 0xde2167ab487021e7, 0x355ec2ec4a6d7065),
    (32, 0x8336b730, 0x9c4cb311, 0x16954e9930b60364, 0x76385d4fdc6c40b7),
    (33, 0xb831004b, 0x98811ef8, 0xee14be0740599c45, 0x2d33da5740bad141),
    (63, 0xd837feaf, 0xddbbfc60, 0xcbdc558be8976e3c, 0x76c4fe9f994e3c79),
    (64, 0xe35bfbee, 0xea473385, 0x6071fe4c67aa5b0c, 0xddd0b61fc967d425),
    (65, 0xbb497cab, 0xc0a6ef92, 0x08a1a9d248cc8cb4, 0xa0898ba22d45b2b4),
    (100, 0xfd8eae1c, 0x2ff61302, 0xb84355d42fc1f9b5, 0x7edd4725c9acd9d5),
    (1000, 0xa9939a5a, 0x874092ba, 0x2ad24f8155094e6f, 0x11fe716af3483f5c),
    (5000, 0x1ec55352, 0x4113b534, 0x22d5b07790bb98e6, 0x12c3411effbcc187),
]

@test fn known_answers() {
    let data = noise(5000)
    for i in 0..answers.len() {
        let (n, a32, b32, a64, b64) = answers[i]
        assert(sum32(data[..n], 0) == a32, f"XXH32 of {n} bytes: {sum32(data[..n], 0):08x}")
        assert(sum32(data[..n], 2026) == b32, f"XXH32 of {n} bytes, seeded")
        assert(sum64(data[..n], 0) == a64, f"XXH64 of {n} bytes: {sum64(data[..n], 0):016x}")
        assert(sum64(data[..n], 2026) == b64, f"XXH64 of {n} bytes, seeded")
    }
    assert(sum32("Nobody inspects the spammish repetition", 0) == 0xe2293b2f, "XXH32 of text")
    assert(sum64("Nobody inspects the spammish repetition", 0) == 0xfbcea83c8a378bf1, "XXH64 of text")
    assert(sum32("abc", 0) == 0x32d153ff && sum64("abc", 0) == 0x44bc2cf5ad770999, "abc")
}

@test fn pieces_give_the_sum_of_the_whole() {
    let data = noise(5000)
    for step in [1, 3, 15, 16, 17, 31, 32, 33, 100, 4999] {
        mut h64 = new64(7)
        mut h32 = new32(7)
        mut at: size = 0
        while at < data.len() {
            let end = if at + size(step) < data.len() { at + size(step) } else { data.len() }
            h64.update(data[at..end])
            h32.update(data[at..end])
            at = end
            // A sum in the middle leaves the Hasher as it was.
            if at == 1000 {
                assert(h64.sum() == sum64(data[..1000], 7) && h32.sum() == sum32(data[..1000], 7), f"the first 1000 bytes in steps of {step}")
            }
        }
        assert(h64.sum() == sum64(data, 7), f"XXH64 in steps of {step}")
        assert(h32.sum() == sum32(data, 7), f"XXH32 in steps of {step}")
    }
    mut empty = new64(0)
    empty.update("")
    assert(empty.sum() == 0xef46db3751d8e999, "nothing fed")
}
