"""A plain Python model of Keccak-f[1600], SHA-3, SHAKE, cSHAKE and KMAC
(FIPS 202, SP 800-185), with its constants computed from their definitions.

It exists to derive the constants of std/crypto/sha3 and the cSHAKE answers that
hashlib cannot give. check() proves it against hashlib and openssl first.
"""
import hashlib
import subprocess

M = (1 << 64) - 1


def rc_bit(t):
    # FIPS 202 algorithm 5: an LFSR over x^8 + x^6 + x^5 + x^4 + 1.
    if t % 255 == 0:
        return 1
    r = 1
    for _ in range(t % 255):
        r <<= 1
        if r & 0x100:
            r ^= 0x171
    return r & 1


def round_constants():
    out = []
    for i in range(24):
        rc = 0
        for j in range(7):
            if rc_bit(j + 7 * i):
                rc |= 1 << ((1 << j) - 1)
        out.append(rc)
    return out


def rho_offsets():
    # FIPS 202 algorithm 2: lane (x, y) at index x + 5y.
    off = [0] * 25
    x, y = 1, 0
    for t in range(24):
        off[x + 5 * y] = ((t + 1) * (t + 2) // 2) % 64
        x, y = y, (2 * x + 3 * y) % 5
    return off


RC = round_constants()
RHO = rho_offsets()


def rotl(v, n):
    n %= 64
    return ((v << n) | (v >> (64 - n))) & M if n else v


def keccak_f(a):
    for rnd in range(24):
        c = [a[x] ^ a[x + 5] ^ a[x + 10] ^ a[x + 15] ^ a[x + 20] for x in range(5)]
        d = [c[(x - 1) % 5] ^ rotl(c[(x + 1) % 5], 1) for x in range(5)]
        a = [a[i] ^ d[i % 5] for i in range(25)]
        b = [0] * 25
        for x in range(5):
            for y in range(5):
                b[y + 5 * ((2 * x + 3 * y) % 5)] = rotl(a[x + 5 * y], RHO[x + 5 * y])
        a = [b[i] ^ ((~b[(i % 5 + 1) % 5 + 5 * (i // 5)]) & M & b[(i % 5 + 2) % 5 + 5 * (i // 5)]) for i in range(25)]
        a[0] ^= RC[rnd]
    return a


def sponge(rate, suffix, msg, outlen):
    a = [0] * 25
    data = bytearray(msg)
    data.append(suffix)
    while len(data) % rate:
        data.append(0)
    data[-1] |= 0x80
    for off in range(0, len(data), rate):
        for i in range(rate // 8):
            a[i] ^= int.from_bytes(data[off + 8 * i:off + 8 * i + 8], "little")
        a = keccak_f(a)
    out = b""
    while len(out) < outlen:
        out += b"".join(x.to_bytes(8, "little") for x in a)[:rate]
        if len(out) < outlen:
            a = keccak_f(a)
    return out[:outlen]


def sha3(bits, msg):
    return sponge(200 - bits // 4, 0x06, msg, bits // 8)


def shake(bits, msg, outlen):
    return sponge(200 - bits // 4, 0x1F, msg, outlen)


def left_encode(x):
    n = max(1, (x.bit_length() + 7) // 8)
    return bytes([n]) + x.to_bytes(n, "big")


def right_encode(x):
    n = max(1, (x.bit_length() + 7) // 8)
    return x.to_bytes(n, "big") + bytes([n])


def encode_string(s):
    return left_encode(8 * len(s)) + s


def bytepad(x, w):
    z = left_encode(w) + x
    return z + b"\0" * (-len(z) % w)


def cshake(bits, msg, outlen, name, custom):
    if not name and not custom:
        return shake(bits, msg, outlen)
    rate = 200 - bits // 4
    return sponge(rate, 0x04, bytepad(encode_string(name) + encode_string(custom), rate) + msg, outlen)


def kmac(bits, key, msg, outlen, custom, xof=False):
    rate = 200 - bits // 4
    x = bytepad(encode_string(key), rate) + msg + right_encode(0 if xof else 8 * outlen)
    return cshake(bits, x, outlen, b"KMAC", custom)


def openssl_kmac(bits, key, msg, outlen, custom):
    args = ["openssl", "mac", "-macopt", "hexkey:" + key.hex(), "-macopt", f"size:{outlen}"]
    if custom:
        args += ["-macopt", "hexcustom:" + custom.hex()]
    r = subprocess.run(args + [f"KMAC{bits}"], input=msg, capture_output=True, check=True)
    return bytes.fromhex(r.stdout.decode().strip())


def check():
    msgs = [b"", b"abc", bytes(range(200)) * 3, b"q" * 135, b"q" * 136, b"q" * 137, b"r" * 167, b"r" * 168]
    for m in msgs:
        for bits in (224, 256, 384, 512):
            assert sha3(bits, m) == hashlib.new(f"sha3_{bits}", m).digest(), (bits, len(m))
        for n in (1, 32, 167, 168, 169, 500):
            assert shake(128, m, n) == hashlib.shake_128(m).digest(n)
            assert shake(256, m, n) == hashlib.shake_256(m).digest(n)
    key = bytes(range(0x40, 0x60))
    for m in msgs:
        for custom in (b"", b"My Tagged Application", b"c" * 300):
            for n in (16, 32, 64, 200):
                assert kmac(128, key, m, n, custom) == openssl_kmac(128, key, m, n, custom), (len(m), custom, n)
                assert kmac(256, key, m, n, custom) == openssl_kmac(256, key, m, n, custom), (len(m), custom, n)


if __name__ == "__main__":
    check()
    print("the model agrees with hashlib and openssl")
    print(cshake(128, bytes([0, 1, 2, 3]), 32, b"", b"Email Signature").hex())
