#!/usr/bin/env python3
"""Writes std/<pkg>/vectors_test.dx: known answers for a hash package.

Every digest comes from Python's hashlib; each explicit one is also asked
of `openssl dgst` and the two must agree, or this script fails.

  mkvec.py PKG OUT
"""
import hashlib
import subprocess
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

# pkg -> [(suffix, hashlib name, openssl name, block size)]
PACKAGES = {
    "sha256": [("256", "sha256", "sha256", 64), ("224", "sha224", "sha224", 64)],
    "sha512": [
        ("512", "sha512", "sha512", 128),
        ("384", "sha384", "sha384", 128),
        ("512_256", "sha512_256", "sha512-256", 128),
        ("512_224", "sha512_224", "sha512-224", 128),
    ],
    "sha1": [("", "sha1", "sha1", 64)],
    "md5": [("", "md5", "md5", 64)],
    "sha3": [
        ("224", "sha3_224", "sha3-224", 144),
        ("256", "sha3_256", "sha3-256", 136),
        ("384", "sha3_384", "sha3-384", 104),
        ("512", "sha3_512", "sha3-512", 72),
    ],
}

BIG = 3 * 1024 * 1024 + 17


def stream(n):
    """The test input: n bytes of a 32-bit linear congruential generator."""
    out = bytearray(n)
    x = 0x20261119
    for i in range(n):
        x = (x * 1664525 + 1013904223) & 0xFFFFFFFF
        out[i] = x >> 24
    return bytes(out)


def openssl(name, data, extra=()):
    r = subprocess.run(["openssl", "dgst", "-" + name, *extra, "-r"], input=data, capture_output=True, check=True)
    return r.stdout.split()[0].decode()


def both(pyname, osslname, data):
    a = hashlib.new(pyname, data).hexdigest()
    b = openssl(osslname, data)
    if a != b:
        sys.exit(f"hashlib and openssl disagree on {pyname} of {len(data)} bytes")
    return a


def lengths(block):
    """The lengths around every block boundary and both padding edges."""
    pad = block // 8  # the bytes of the length field (16 for sha512; sha3 has none)
    ns = {0, 1, 2, 3}
    for k in (1, 2, 3):
        for d in (-1, 0, 1):
            ns.add(k * block + d)
        ns.add(k * block - pad - 2)
        ns.add(k * block - pad - 1)
        ns.add(k * block - pad)
        ns.add(k * block - pad + 1)
    return sorted(n for n in ns if n >= 0)


FIPS = [
    b"",
    b"abc",
    b"abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq",
    b"abcdefghbcdefghicdefghijdefghijkefghijklfghijklmghijklmnhijklmnoijklmnopjklmnopqklmnopqrlmnopqrsmnopqrstnopqrstu",
]


def openssl_shake(bits, data, n):
    return openssl(f"shake{bits}", data, ("-xoflen", str(n)))


def openssl_kmac_xof(bits, key, msg, n, custom):
    args = ["openssl", "mac", "-macopt", "hexkey:" + key.hex(), "-macopt", f"size:{n}", "-macopt", "xof:1"]
    if custom:
        args += ["-macopt", "hexcustom:" + custom.hex()]
    r = subprocess.run(args + [f"KMAC{bits}"], input=msg, capture_output=True, check=True)
    return r.stdout.decode().strip().lower()


def dx_string(b):
    return '"' + "".join(chr(c) if 32 <= c < 127 and chr(c) not in '"\\{}' else "\\x%02x" % c for c in b) + '"'


def xof_vectors(big):
    import keccak_model as km
    km.check()
    lines = [
        "// The extendable outputs. `shake` holds the first 32 bytes of SHAKE over",
        "// the first n bytes of the test input, around each rate; `stream` 500",
        "// bytes of output over its first 100 bytes, and `long` the SHA3-256 of",
        "// 100000 bytes of output over its first 1000: hashlib's, confirmed by",
        "// `openssl dgst -xoflen`. The KMAC tags are what `openssl mac` prints",
        "// and what a Python model of SP 800-185 computes, the two agreeing; the",
        "// cSHAKE outputs come from that model alone, which is first checked",
        "// against hashlib for SHA-3 and SHAKE and against openssl for KMAC, and",
        "// gives the sample of SP 800-185 (cshake128, the first one here).",
        "",
    ]
    for bits, rate in ((128, 168), (256, 136)):
        py = hashlib.shake_128 if bits == 128 else hashlib.shake_256
        ns = lengths(rate)
        lines.append(f"let shake{bits}_lengths: [{len(ns)}]Known = [")
        for n in ns:
            a = py(big[:n]).hexdigest(32)
            assert a == openssl_shake(bits, big[:n], 32)
            lines.append(f'    Known{{ n: {n}, digest: "{a}" }},')
        lines.append("]")
        lines.append("")
        a = py(big[:100]).hexdigest(500)
        assert a == openssl_shake(bits, big[:100], 500)
        lines.append(f'let shake{bits}_stream = "{a}"')
        long = py(big[:1000]).digest(100000)
        assert long.hex() == openssl_shake(bits, big[:1000], 100000)
        lines.append(f'let shake{bits}_long = "{hashlib.sha3_256(long).hexdigest()}"')
        lines.append("")
    # cSHAKE: (bits, input length or None for the NIST sample, name, custom, output length)
    cases = [
        (128, None, b"", b"Email Signature", 32),
        (256, None, b"", b"Email Signature", 64),
        (128, 0, b"", b"x", 32),
        (128, 200, b"", b"Email Signature", 32),
        (128, 167, b"cshake", b"", 41),
        (128, 168, b"cshake", b"test", 168),
        (128, 169, b"", b"c" * 200, 169),
        (256, 0, b"fn", b"", 32),
        (256, 135, b"", b"another customisation string", 64),
        (256, 136, b"cshake", b"test", 137),
        (256, 500, b"n" * 150, b"c" * 150, 300),
    ]
    lines.append("struct Custom {")
    lines.append("    bits: int")
    lines.append("    // The message is the first n bytes of the test input, or the bytes")
    lines.append("    // 00 01 02 03 of the sample in SP 800-185 when sample is set.")
    lines.append("    n: size")
    lines.append("    sample: bool")
    lines.append("    name: string")
    lines.append("    custom: string")
    lines.append("    out: string")
    lines.append("}")
    lines.append("")
    lines.append(f"let cshake_vectors: [{len(cases)}]Custom = [")
    for bits, n, name, custom, outlen in cases:
        msg = bytes([0, 1, 2, 3]) if n is None else big[:n]
        o = km.cshake(bits, msg, outlen, name, custom).hex()
        lines.append(f'    Custom{{ bits: {bits}, n: {n or 0}, sample: {"true" if n is None else "false"}, name: {dx_string(name)}, custom: {dx_string(custom)}, out: "{o}" }},')
    lines.append("]")
    lines.append("")
    assert km.cshake(128, bytes([0, 1, 2, 3]), 32, b"", b"Email Signature").hex() == "c1c36925b6409a04f1b504fcbca9d82b4017277cb5ed2b2065fc1d3814d5aaf5"
    # KMAC: (bits, key length, input length, custom, tag length)
    kcases = [
        (128, 32, 4, b"", 32),
        (128, 32, 4, b"My Tagged Application", 32),
        (128, 16, 0, b"", 16),
        (128, 168, 167, b"x", 64),
        (128, 200, 168, b"c" * 170, 200),
        (128, 5, 1000, b"", 4),
        (256, 32, 4, b"My Tagged Application", 64),
        (256, 32, 0, b"", 32),
        (256, 136, 135, b"x", 64),
        (256, 300, 136, b"c" * 140, 137),
        (256, 64, 1000, b"", 500),
    ]
    lines.append("struct Tag {")
    lines.append("    bits: int")
    lines.append("    // The key is bytes 5000 to 5000 + key of the test input, the message")
    lines.append("    // its first n bytes.")
    lines.append("    key: size")
    lines.append("    n: size")
    lines.append("    custom: string")
    lines.append("    // The tag, and as many bytes of the KMACXOF stream.")
    lines.append("    tag: string")
    lines.append("    xof: string")
    lines.append("}")
    lines.append("")
    lines.append(f"let kmac_vectors: [{len(kcases)}]Tag = [")
    for bits, klen, n, custom, outlen in kcases:
        key = big[5000:5000 + klen]
        msg = big[:n]
        tag = km.kmac(bits, key, msg, outlen, custom).hex()
        assert tag == km.openssl_kmac(bits, key, msg, outlen, custom).hex()
        x = km.kmac(bits, key, msg, outlen, custom, xof=True).hex()
        assert x == openssl_kmac_xof(bits, key, msg, outlen, custom), "kmac xof"
        lines.append(f'    Tag{{ bits: {bits}, key: {klen}, n: {n}, custom: {dx_string(custom)}, tag: "{tag}", xof: "{x}" }},')
    lines.append("]")
    lines.append("")
    return lines


def main():
    pkg, out = sys.argv[1], sys.argv[2]
    big = stream(BIG)
    lines = [
        "// Known answers, written by a script and not by hand: every digest is",
        "// what Python's hashlib computes, and each one listed singly is also",
        "// what `openssl dgst` prints, the script failing unless the two agree.",
        "// `fips` holds the example messages of the standard and the digest of",
        "// a million `a`; `lengths` the first n bytes of the test input for the",
        "// n around every block boundary and both edges of the padding; `every`",
        "// the digest of the digests of its first n bytes for every n up to",
        "// three blocks and one byte; `big` the digest of all of it, a little",
        "// over three megabytes.",
        "",
    ]
    for suffix, pyname, osslname, block in PACKAGES[pkg]:
        lines.append(f"let fips{suffix}: [{len(FIPS) + 1}]string = [")
        for m in FIPS:
            lines.append(f'    "{both(pyname, osslname, m)}",')
        lines.append(f'    "{both(pyname, osslname, b"a" * 1000000)}",')
        lines.append("]")
        lines.append("")
        ns = lengths(block)
        lines.append(f"let lengths{suffix}: [{len(ns)}]Known = [")
        for n in ns:
            lines.append(f'    Known{{ n: {n}, digest: "{both(pyname, osslname, big[:n])}" }},')
        lines.append("]")
        lines.append("")
        chain = hashlib.new(pyname)
        for n in range(3 * block + 2):
            chain.update(hashlib.new(pyname, big[:n]).digest())
        lines.append(f'let every{suffix} = "{chain.hexdigest()}"')
        lines.append(f'let big{suffix} = "{both(pyname, osslname, big)}"')
        lines.append("")
    if pkg == "sha3":
        lines += xof_vectors(big)
    open(out, "w").write("\n".join(lines))


if __name__ == "__main__":
    main()
