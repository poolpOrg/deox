#!/usr/bin/env python3
"""Writes std/crypto/hmac/vectors_test.dx.

The RFC cases are read from the files of the cryptography_vectors package
(RFC 4231 and RFC 2202, verbatim), and each tag in them is recomputed with
Python's hmac and with `openssl dgst -mac HMAC`; all three must agree. The
grids are Python's hmac, spot-checked against openssl.

  mkvec_hmac.py OUT
"""
import hashlib
import hmac
import os
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mkvec import stream

import cryptography_vectors

VEC = os.path.dirname(cryptography_vectors.__file__)


def parse(path):
    cases, cur = [], {}
    for line in open(os.path.join(VEC, path)):
        line = line.strip()
        if " = " in line:
            k, v = line.split(" = ", 1)
            cur[k] = v
            if k == "MD":
                cases.append((bytes.fromhex(cur["Key"]), bytes.fromhex(cur["Msg"]), v.lower()))
                cur = {}
    return cases


def openssl_hmac(name, key, msg):
    r = subprocess.run(["openssl", "dgst", "-" + name, "-mac", "HMAC", "-macopt", "hexkey:" + key.hex(), "-r"],
                       input=msg, capture_output=True, check=True)
    return r.stdout.split()[0].decode()


def checked(pyname, osslname, key, msg, want=None):
    a = hmac.new(key, msg, pyname).hexdigest()
    if key:  # openssl refuses an empty hexkey
        b = openssl_hmac(osslname, key, msg)
        assert a == b, (pyname, len(key), len(msg))
    assert want is None or a == want, (pyname, "RFC")
    return a


# name in the test, hashlib name, openssl name (None: hashlib only), block size
HASHES = [
    ("md5", "md5", "md5", 64),
    ("sha1", "sha1", "sha1", 64),
    ("sha224", "sha224", "sha224", 64),
    ("sha256", "sha256", "sha256", 64),
    ("sha384", "sha384", "sha384", 128),
    ("sha512", "sha512", "sha512", 128),
    ("sha512_224", "sha512_224", "sha512-224", 128),
    ("sha512_256", "sha512_256", "sha512-256", 128),
    ("sha3_224", "sha3_224", "sha3-224", 144),
    ("sha3_256", "sha3_256", "sha3-256", 136),
    ("sha3_384", "sha3_384", "sha3-384", 104),
    ("sha3_512", "sha3_512", "sha3-512", 72),
]


def grid_sizes(block):
    return [0, 1, block - 1, block, block + 1, 2 * block + 3]


def main():
    out = sys.argv[1]
    big = stream(20000)
    L = [
        "// Known answers, written by a script and not by hand. The cases of",
        "// RFC 4231 and RFC 2202 are read from the files of Python's",
        "// cryptography_vectors package, and every tag in them is recomputed by",
        "// Python's hmac and by `openssl dgst -mac HMAC`: the three agree. A",
        "// grid is the SHA-256 of the tags, one after the other, for a key of",
        "// each of six lengths around the block of the hash (bytes 9000 and on",
        "// of the test input) and a message of each of the same six lengths",
        "// (its first bytes): Python's hmac, each tag but those under the empty",
        "// key confirmed by openssl. The BLAKE3 grid is Python's hmac over the",
        "// Rust library's binding alone.",
        "",
        "struct Rfc4231 {",
        "    key: string",
        "    msg: string",
        "    sha224: string",
        "    sha256: string",
        "    sha384: string",
        "    sha512: string",
        "}",
        "",
    ]
    files = {h: parse(f"HMAC/rfc-4231-{h}.txt") for h in ("sha224", "sha256", "sha384", "sha512")}
    n = len(files["sha256"])
    assert n == 6 and all(len(v) == n for v in files.values())
    L.append(f"let rfc4231: [{n}]Rfc4231 = [")
    for i in range(n):
        key, msg, _ = files["sha256"][i]
        tags = {}
        for h, cases in files.items():
            assert cases[i][0] == key and cases[i][1] == msg
            tags[h] = checked(h, h, key, msg, cases[i][2])
        L.append("    Rfc4231{")
        L.append(f'        key: "{key.hex()}",')
        L.append(f'        msg: "{msg.hex()}",')
        for h in ("sha224", "sha256", "sha384", "sha512"):
            L.append(f'        {h}: "{tags[h]}",')
        L.append("    },")
    L.append("]")
    L.append("")
    # RFC 4231 case 5, which the files leave out: the tag cut to 128 bits.
    key, msg = b"\x0c" * 20, b"Test With Truncation"
    L.append("// RFC 4231 test case 5: a key of twenty 0x0c bytes, the tag cut to its")
    L.append("// first 16 bytes.")
    L.append(f'let truncated_sha256 = "{checked("sha256", "sha256", key, msg)[:32]}"')
    L.append(f'let truncated_sha512 = "{checked("sha512", "sha512", key, msg)[:32]}"')
    L.append("")
    L.append("struct Rfc2202 {")
    L.append("    key: string")
    L.append("    msg: string")
    L.append("    tag: string")
    L.append("}")
    L.append("")
    for h in ("md5", "sha1"):
        cases = parse(f"HMAC/rfc-2202-{h}.txt")
        L.append(f"let rfc2202_{h}: [{len(cases)}]Rfc2202 = [")
        for key, msg, md in cases:
            tag = checked(h, h, key, msg, md)
            L.append(f'    Rfc2202{{ key: "{key.hex()}", msg: "{msg.hex()}", tag: "{tag}" }},')
        L.append("]")
        L.append("")
    L.append("struct Grid {")
    L.append("    name: string")
    L.append("    digest: string")
    L.append("}")
    L.append("")
    rows = []
    for name, pyname, osslname, block in HASHES:
        acc = hashlib.sha256()
        for klen in grid_sizes(block):
            for mlen in grid_sizes(block):
                acc.update(bytes.fromhex(checked(pyname, osslname, big[9000:9000 + klen], big[:mlen])))
        rows.append((name, acc.hexdigest()))
    try:
        import blake3
        acc = hashlib.sha256()
        for klen in grid_sizes(64):
            for mlen in grid_sizes(64):
                acc.update(hmac.new(big[9000:9000 + klen], big[:mlen], blake3.blake3).digest())
        rows.append(("blake3", acc.hexdigest()))
    except ImportError:
        sys.exit("the blake3 module is needed for the BLAKE3 grid")
    L.append(f"let grids: [{len(rows)}]Grid = [")
    for name, d in rows:
        L.append(f'    Grid{{ name: "{name}", digest: "{d}" }},')
    L.append("]")
    L.append("")
    open(out, "w").write("\n".join(L))


if __name__ == "__main__":
    main()
