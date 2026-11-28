#!/usr/bin/env python3
"""Writes std/crypto/hkdf/vectors_test.dx and std/crypto/pbkdf2/vectors_test.dx.

HKDF: the cases of RFC 5869 are read from cryptography_vectors; every
output here is computed by a few lines of Python over the standard hmac
module and must agree with the `cryptography` package's HKDF (OpenSSL's
libcrypto through its own binding) and, where openssl(1) takes the
inputs, with `openssl kdf HKDF`.

PBKDF2: the cases of RFC 6070 are read from cryptography_vectors, those
of RFC 7914 section 11 are spelled here; every output is
hashlib.pbkdf2_hmac's and must agree with the `cryptography` package's
PBKDF2HMAC and with `openssl kdf PBKDF2`.

  mkvec_kdf.py HKDF_OUT PBKDF2_OUT
"""
import hashlib
import hmac
import os
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mkvec import stream

import cryptography_vectors
from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.kdf.hkdf import HKDF, HKDFExpand
from cryptography.hazmat.primitives.kdf.pbkdf2 import PBKDF2HMAC

VEC = os.path.dirname(cryptography_vectors.__file__)

# test name, hashlib name, cryptography class, openssl digest name, block size
HASHES = [
    ("md5", "md5", hashes.MD5, "MD5", 64),
    ("sha1", "sha1", hashes.SHA1, "SHA1", 64),
    ("sha224", "sha224", hashes.SHA224, "SHA224", 64),
    ("sha256", "sha256", hashes.SHA256, "SHA256", 64),
    ("sha384", "sha384", hashes.SHA384, "SHA384", 128),
    ("sha512", "sha512", hashes.SHA512, "SHA512", 128),
    ("sha512_256", "sha512_256", hashes.SHA512_256, "SHA512-256", 128),
    ("sha3_256", "sha3_256", hashes.SHA3_256, "SHA3-256", 136),
    ("sha3_512", "sha3_512", hashes.SHA3_512, "SHA3-512", 72),
]
BY_NAME = {h[0]: h for h in HASHES}


def openssl_kdf(args, n):
    r = subprocess.run(["openssl", "kdf", "-keylen", str(n), *args], capture_output=True)
    if r.returncode != 0:
        return None
    return r.stdout.decode().strip().replace(":", "").lower()


def hkdf_extract(pyname, salt, ikm):
    return hmac.new(salt, ikm, pyname).digest()


def hkdf_expand(pyname, prk, info, n):
    out, t, i = b"", b"", 0
    while len(out) < n:
        i += 1
        t = hmac.new(prk, t + info + bytes([i]), pyname).digest()
        out += t
    return out[:n]


def hkdf(name, ikm, salt, info, n, ossl=True):
    _, pyname, cls, osslname, _ = BY_NAME[name]
    prk = hkdf_extract(pyname, salt, ikm)
    okm = hkdf_expand(pyname, prk, info, n)
    assert HKDF(cls(), n, salt, info).derive(ikm) == okm, ("cryptography HKDF", name)
    assert HKDFExpand(cls(), n, info).derive(prk) == okm, ("cryptography HKDFExpand", name)
    if ossl and ikm:
        args = ["-kdfopt", "digest:" + osslname, "-kdfopt", "hexkey:" + ikm.hex()]
        if salt:
            args += ["-kdfopt", "hexsalt:" + salt.hex()]
        if info:
            args += ["-kdfopt", "hexinfo:" + info.hex()]
        got = openssl_kdf(args + ["HKDF"], n)
        assert got is None or got == okm.hex(), ("openssl HKDF", name, len(ikm), len(salt), len(info), n)
        if got is None:
            hkdf.refused += 1
        else:
            hkdf.confirmed += 1
    return prk, okm


hkdf.refused = 0
hkdf.confirmed = 0


def parse(path):
    cases, cur = [], {}
    for line in open(os.path.join(VEC, path)):
        line = line.strip()
        if line.startswith("#") or "=" not in line:
            continue
        k, v = [x.strip() for x in line.split("=", 1)]
        if k == "COUNT" and cur:
            cases.append(cur)
            cur = {}
        cur[k] = v
    if cur:
        cases.append(cur)
    return cases


def hkdf_file(out, big):
    L = [
        "// Known answers, written by a script and not by hand. `rfc5869` is the",
        "// seven test cases of RFC 5869 as Python's cryptography_vectors package",
        "// ships them. A grid is the SHA-256 of the outputs, one after the other,",
        "// for every combination of four lengths of keying material, four of",
        "// salt, three of info and seven of output, from one byte to the limit",
        "// of 255 digests, all cut from the test input. Every output was computed",
        "// three ways that agree: a few lines of Python over the hmac module,",
        "// the `cryptography` package's HKDF and HKDFExpand, and, where",
        "// openssl(1) accepts the lengths, `openssl kdf HKDF`.",
        "",
        "struct Rfc {",
        "    hash: string",
        "    ikm: string",
        "    salt: string",
        "    info: string",
        "    n: size",
        "    prk: string",
        "    okm: string",
        "}",
        "",
    ]
    cases = parse("KDF/rfc-5869-HKDF-SHA256.txt") + parse("KDF/rfc-5869-HKDF-SHA1.txt")
    assert len(cases) == 7
    L.append(f"let rfc5869: [{len(cases)}]Rfc = [")
    for c in cases:
        name = {"SHA-256": "sha256", "SHA-1": "sha1"}[c["Hash"]]
        ikm, salt, info = bytes.fromhex(c["IKM"]), bytes.fromhex(c["salt"]), bytes.fromhex(c["info"])
        n = int(c["L"])
        prk, okm = hkdf(name, ikm, salt, info, n)
        assert prk.hex() == c["PRK"] and okm.hex() == c["OKM"], "RFC 5869"
        L.append("    Rfc{")
        L.append(f'        hash: "{name}",')
        L.append(f'        ikm: "{ikm.hex()}",')
        L.append(f'        salt: "{salt.hex()}",')
        L.append(f'        info: "{info.hex()}",')
        L.append(f"        n: {n},")
        L.append(f'        prk: "{prk.hex()}",')
        L.append(f'        okm: "{okm.hex()}",')
        L.append("    },")
    L.append("]")
    L.append("")
    L.append("struct Grid {")
    L.append("    name: string")
    L.append("    digest: string")
    L.append("}")
    L.append("")
    rows = []
    for name, pyname, cls, osslname, block in HASHES:
        hlen = hashlib.new(pyname).digest_size
        acc = hashlib.sha256()
        for klen in (1, 22, 80, 200):
            for slen in (0, 13, 80, 200):
                for ilen in (0, 10, 80):
                    for n in (1, hlen - 1, hlen, hlen + 1, 2 * hlen, 5 * hlen + 7, 255 * hlen):
                        _, okm = hkdf(name, big[1000:1000 + klen], big[2000:2000 + slen], big[3000:3000 + ilen], n,
                                      ossl=(n <= 2 * hlen))
                        acc.update(okm)
        rows.append((name, acc.hexdigest()))
    L.append(f"let grids: [{len(rows)}]Grid = [")
    for name, d in rows:
        L.append(f'    Grid{{ name: "{name}", digest: "{d}" }},')
    L.append("]")
    L.append("")
    open(out, "w").write("\n".join(L))
    print(f"hkdf: openssl confirmed {hkdf.confirmed} outputs and refused {hkdf.refused} requests")


def pbkdf2(name, password, salt, iterations, n):
    _, pyname, cls, osslname, _ = BY_NAME[name]
    key = hashlib.pbkdf2_hmac(pyname, password, salt, iterations, n)
    assert PBKDF2HMAC(cls(), n, salt, iterations).derive(password) == key, ("cryptography PBKDF2", name)
    if password and salt:
        got = openssl_kdf(["-kdfopt", "digest:" + osslname, "-kdfopt", "hexpass:" + password.hex(),
                           "-kdfopt", "hexsalt:" + salt.hex(), "-kdfopt", f"iter:{iterations}", "PBKDF2"], n)
        assert got is None or got == key.hex(), ("openssl PBKDF2", name, len(password), len(salt), iterations, n)
        if got is None:
            pbkdf2.refused += 1
        else:
            pbkdf2.confirmed += 1
    return key


pbkdf2.refused = 0
pbkdf2.confirmed = 0


def pbkdf2_file(out, big):
    L = [
        "// Known answers, written by a script and not by hand. `rfc` holds the",
        "// test cases of RFC 6070 (HMAC-SHA1), as Python's cryptography_vectors",
        "// package ships them and without the one of 16777216 iterations, which",
        "// would take most of a minute, and the two of RFC 7914 section 11",
        "// (HMAC-SHA256). A grid is the SHA-256 of the keys, one after the other,",
        "// for every combination of six password lengths around the block of the",
        "// hash, three salt lengths, the iteration counts 1, 2, 3 and 10, and",
        "// five output lengths up to two digests and five bytes, all cut from",
        "// the test input. Every key is hashlib.pbkdf2_hmac's and agrees with",
        "// the `cryptography` package's PBKDF2HMAC and, where openssl(1) accepts",
        "// the inputs, with `openssl kdf PBKDF2`.",
        "",
        "struct Rfc {",
        "    hash: string",
        "    password: string",
        "    salt: string",
        "    iterations: size",
        "    n: size",
        "    key: string",
        "}",
        "",
    ]
    cases = []
    for c in parse("KDF/rfc-6070-PBKDF2-SHA1.txt"):
        it = int(c["ITERATIONS"])
        pw = c["PASSWORD"].replace("\\0", "\0").encode()
        salt = c["SALT"].replace("\\0", "\0").encode()
        n = int(c["LENGTH"])
        if it > 1000000:
            continue
        key = pbkdf2("sha1", pw, salt, it, n)
        assert key.hex() == c["DERIVED_KEY"], "RFC 6070"
        cases.append(("sha1", pw, salt, it, n, key))
    assert len(cases) == 5
    for pw, salt, it in ((b"passwd", b"salt", 1), (b"Password", b"NaCl", 80000)):
        cases.append(("sha256", pw, salt, it, 64, pbkdf2("sha256", pw, salt, it, 64)))
    L.append(f"let rfc: [{len(cases)}]Rfc = [")
    for name, pw, salt, it, n, key in cases:
        L.append(f'    Rfc{{ hash: "{name}", password: "{pw.hex()}", salt: "{salt.hex()}", iterations: {it}, n: {n}, key: "{key.hex()}" }},')
    L.append("]")
    L.append("")
    L.append("struct Grid {")
    L.append("    name: string")
    L.append("    digest: string")
    L.append("}")
    L.append("")
    rows = []
    for name, pyname, cls, osslname, block in HASHES:
        hlen = hashlib.new(pyname).digest_size
        acc = hashlib.sha256()
        for plen in (0, 1, block - 1, block, block + 1, 2 * block + 3):
            for slen in (0, 8, 100):
                for it in (1, 2, 3, 10):
                    for n in (1, hlen - 1, hlen, hlen + 1, 2 * hlen + 5):
                        acc.update(pbkdf2(name, big[1000:1000 + plen], big[2000:2000 + slen], it, n))
        rows.append((name, acc.hexdigest()))
    L.append(f"let grids: [{len(rows)}]Grid = [")
    for name, d in rows:
        L.append(f'    Grid{{ name: "{name}", digest: "{d}" }},')
    L.append("]")
    L.append("")
    open(out, "w").write("\n".join(L))
    print(f"pbkdf2: openssl confirmed {pbkdf2.confirmed} keys and refused {pbkdf2.refused} requests")


if __name__ == "__main__":
    big = stream(20000)
    hkdf_file(sys.argv[1], big)
    pbkdf2_file(sys.argv[2], big)
