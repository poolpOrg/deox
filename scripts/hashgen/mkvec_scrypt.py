#!/usr/bin/env python3
"""Writes std/crypto/scrypt/vectors_test.dx: known answers for scrypt.

The four test vectors of RFC 7914 section 12 are read from
cryptography_vectors. Every key is hashlib.scrypt's (OpenSSL's libcrypto
through Python) and must agree with `openssl kdf SCRYPT` wherever
openssl(1) takes the inputs, which is everywhere the password and the
salt are not empty. The vector that needs 1 GiB is checked here and left
out of the table.

  mkvec_scrypt.py OUT
"""
import hashlib
import os
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mkvec import stream

import cryptography_vectors

VEC = os.path.dirname(cryptography_vectors.__file__)
confirmed = refused = 0


def scrypt(pw, salt, n, r, p, length):
    global confirmed, refused
    maxmem = 128 * r * (n + p + 2) + (1 << 20)
    key = hashlib.scrypt(pw, salt=salt, n=n, r=r, p=p, dklen=length, maxmem=maxmem)
    if pw and salt:
        cmd = ["openssl", "kdf", "-keylen", str(length), "-kdfopt", "hexpass:" + pw.hex(), "-kdfopt", "hexsalt:" + salt.hex(),
               "-kdfopt", f"n:{n}", "-kdfopt", f"r:{r}", "-kdfopt", f"p:{p}", "-kdfopt", f"maxmem_bytes:{maxmem}", "SCRYPT"]
        res = subprocess.run(cmd, capture_output=True)
        if res.returncode != 0:
            refused += 1
        else:
            got = res.stdout.decode().strip().replace(":", "").lower()
            if got != key.hex():
                sys.exit(f"hashlib and openssl disagree on scrypt N={n} r={r} p={p}")
            confirmed += 1
    return key


def parse(path):
    cases, cur = [], {}
    for line in open(os.path.join(VEC, path)):
        line = line.strip()
        if "=" not in line:
            continue
        k, v = [x.strip() for x in line.split("=", 1)]
        if k == "COUNT" and cur:
            cases.append(cur)
            cur = {}
        cur[k] = v
    if cur:
        cases.append(cur)
    return cases


def main():
    out = sys.argv[1]
    big = stream(20000)
    L = [
        "// Known answers, written by a script and not by hand. `rfc` holds the",
        "// first three test vectors of RFC 7914 section 12, as Python's",
        "// cryptography_vectors package ships them; the fourth fills 1 GiB and is",
        "// checked by the script and by hand, not here. A grid is the SHA-256 of",
        "// the keys, one after the other, for N of 2, 16 and 1024, r of 1, 2 and",
        "// 8 and p of 1, 2 and 4, three times each with lengths of password, of",
        "// salt and of output that move with the case, the password and the salt",
        "// cut from the test input at 1000 and at 2000 and each empty once. `cases`",
        "// spells a few out, at N = 16384 too. Every key is hashlib.scrypt's and",
        "// agrees with `openssl kdf SCRYPT` wherever openssl(1) takes the",
        "// inputs.",
        "",
        "struct Rfc {",
        "    password: string",
        "    salt: string",
        "    n: size",
        "    r: size",
        "    p: size",
        "    key: string",
        "}",
        "",
    ]
    cases = parse("KDF/scrypt.txt")
    assert len(cases) == 4
    L.append("let rfc: [3]Rfc = [")
    for c in cases:
        pw, salt = c["PASSWORD"].encode(), c["SALT"].encode()
        n, r, p, length = int(c["N"]), int(c["r"]), int(c["p"]), int(c["LENGTH"])
        key = scrypt(pw, salt, n, r, p, length)
        assert key.hex() == c["DERIVED_KEY"], "RFC 7914"
        assert length == 64
        if n > 100000:
            continue
        L.append(f'    Rfc{{ password: "{pw.decode()}", salt: "{salt.decode()}", n: {n}, r: {r}, p: {p}, key: "{key.hex()}" }},')
    L.append("]")
    L.append("")
    acc = hashlib.sha256()
    count = 0
    for n in (2, 16, 1024):
        for r in (1, 2, 8):
            for p in (1, 2, 4):
                for _ in range(3):
                    # Lengths that move with the case, each from none.
                    i = count
                    acc.update(scrypt(big[1000:1000 + (i * 7) % 71], big[2000:2000 + (i * 5) % 34], n, r, p, 1 + (i * 13) % 70))
                    count += 1
    L.append(f'let grid = "{acc.hexdigest()}"  // {count} keys')
    L.append("")
    L.append("struct Case {")
    L.append("    password: size")
    L.append("    salt: size")
    L.append("    n: size")
    L.append("    r: size")
    L.append("    p: size")
    L.append("    len: size")
    L.append("    key: string")
    L.append("}")
    L.append("")
    rows = []
    for (plen, slen, n, r, p, length) in ((0, 0, 2, 1, 1, 1), (8, 16, 16, 2, 2, 32), (20, 8, 1024, 8, 1, 64), (5, 5, 32768, 1, 1, 16),
                                          (64, 16, 4, 1, 4, 100), (9, 16, 16384, 1, 1, 32), (9, 16, 16384, 2, 1, 32),
                                          (9, 16, 2, 32, 3, 33), (9, 16, 16384, 8, 1, 32)):
        key = scrypt(big[1000:1000 + plen], big[2000:2000 + slen], n, r, p, length)
        rows.append((plen, slen, n, r, p, length, key.hex()))
    L.append(f"let cases: [{len(rows)}]Case = [")
    for c in rows:
        L.append('    Case{ password: %d, salt: %d, n: %d, r: %d, p: %d, len: %d, key: "%s" },' % c)
    L.append("]")
    L.append("")
    open(out, "w").write("\n".join(L))
    print(f"scrypt: {count} keys in the grid; openssl confirmed {confirmed} keys and refused {refused} requests")


if __name__ == "__main__":
    main()
