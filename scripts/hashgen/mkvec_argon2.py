#!/usr/bin/env python3
"""Writes std/crypto/argon2/vectors_test.dx: known answers for Argon2.

Every tag is computed by the reference implementation in C, through the
argon2-cffi package (pip install argon2-cffi): by its full context, which
takes a secret and associated data, and, where there is neither, also
by hash_secret_raw, the two agreeing. The three test vectors of RFC 9106
section 5 are read from the kats/ files of the reference implementation
(github.com/P-H-C/phc-winner-argon2), which print the same runs, and
must be what the binding computes.

  mkvec_argon2.py KATS OUT

    KATS  a directory holding kats/argon2d, kats/argon2i and kats/argon2id
          of the reference implementation, under those names
"""
import hashlib
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mkvec import stream

from argon2.low_level import Type, ffi, hash_secret_raw, lib

KINDS = [("d", Type.D), ("i", Type.I), ("id", Type.ID)]


def argon2(kind, t, m, p, n, pw, salt, secret=b"", ad=b""):
    out = ffi.new("uint8_t[]", n)
    keep = [ffi.new("uint8_t[]", x) if x else ffi.NULL for x in (pw, salt, secret, ad)]
    ctx = ffi.new("argon2_context *", dict(
        out=out, outlen=n, pwd=keep[0], pwdlen=len(pw), salt=keep[1], saltlen=len(salt),
        secret=keep[2], secretlen=len(secret), ad=keep[3], adlen=len(ad),
        t_cost=t, m_cost=m, lanes=p, threads=p, version=0x13,
        allocate_cbk=ffi.NULL, free_cbk=ffi.NULL, flags=0))
    rc = lib.argon2_ctx(ctx, kind.value)
    if rc != 0:
        sys.exit(f"the reference refused t={t} m={m} p={p} n={n}: {rc}")
    tag = bytes(ffi.buffer(out, n))
    if not secret and not ad:
        assert tag == hash_secret_raw(pw, salt, t, m, p, n, kind), "the two entry points of the reference"
    return tag


def kat(path):
    """The parameters and the tag of a kats/ file of the reference."""
    text = open(path, encoding="ascii").read()
    m = re.search(r"Memory: (\d+) KiB, Iterations: (\d+), Parallelism: (\d+) lanes, Tag length: (\d+) bytes", text)
    mem, t, p, n = (int(x) for x in m.groups())
    assert "version number 19" in text

    def field(name):
        return bytes.fromhex(re.search(name + r"\[\d+\]: ([0-9a-f ]*)", text).group(1))

    tag = bytes.fromhex(re.search(r"^Tag: ([0-9a-f ]+)$", text, re.M).group(1))
    assert len(tag) == n
    return t, mem, p, n, field("Password"), field("Salt"), field("Secret"), field("Associated data"), tag


# The memories of the grid, in KiB, with the lane counts each allows.
SMALL = [(8, (1,)), (9, (1,)), (16, (1, 2)), (37, (1, 2, 3, 4)), (64, (1, 2, 3, 4, 8))]
TAGS = (4, 16, 32, 64, 65, 128, 1000)


def main():
    kats, out = sys.argv[1], sys.argv[2]
    big = stream(20000)
    L = [
        "// Known answers, written by a script and not by hand: every tag is what",
        "// the reference implementation in C computes, through Python's",
        "// argon2-cffi. `rfc` holds the three test vectors of RFC 9106 section 5,",
        "// read from the kats/ files of the reference implementation and",
        "// computed again by it. A grid is the SHA-256 of the tags, one after the",
        "// other, of one kind of Argon2 for 1, 2 and 3 passes over 8, 9, 16, 37",
        "// and 64 KiB in every number of lanes of 1, 2, 3, 4 and 8 that the",
        "// memory allows, with tags of 4, 16, 32, 64, 65, 128 and 1000 bytes,",
        "// each without and then with a secret and associated data. `cases`",
        "// spells a few out, at 1024 KiB too. The password is cut from the test",
        "// input at 1000, the salt at 2000, the secret at 3000 and the associated",
        "// data at 4000.",
        "",
        "struct Rfc {",
        "    kind: string",
        "    time: size",
        "    memory: size",
        "    lanes: size",
        "    password: string",
        "    salt: string",
        "    secret: string",
        "    data: string",
        "    tag: string",
        "}",
        "",
    ]
    L.append("let rfc: [3]Rfc = [")
    for name, kind in KINDS:
        t, mem, p, n, pw, salt, secret, ad, tag = kat(os.path.join(kats, "argon2" + name))
        assert argon2(kind, t, mem, p, n, pw, salt, secret, ad) == tag, "RFC 9106 " + name
        assert (t, mem, p, n) == (3, 32, 4, 32)
        L.append("    Rfc{")
        L.append(f'        kind: "{name}",')
        L.append(f"        time: {t},")
        L.append(f"        memory: {mem},")
        L.append(f"        lanes: {p},")
        L.append(f'        password: "{pw.hex()}",')
        L.append(f'        salt: "{salt.hex()}",')
        L.append(f'        secret: "{secret.hex()}",')
        L.append(f'        data: "{ad.hex()}",')
        L.append(f'        tag: "{tag.hex()}",')
        L.append("    },")
    L.append("]")
    L.append("")
    L.append("struct Grid {")
    L.append("    kind: string")
    L.append("    digest: string")
    L.append("}")
    L.append("")
    rows = []
    count = 0
    for name, kind in KINDS:
        acc = hashlib.sha256()
        i = 0
        for t in (1, 2, 3):
            for mem, lanes in SMALL:
                for p in lanes:
                    for n in TAGS:
                        for extra in (0, 1):
                            # Lengths that move with the case, the password from none.
                            pw = big[1000:1000 + (i * 7) % 67]
                            salt = big[2000:2000 + 8 + i % 25]
                            secret = big[3000:3000 + extra * (1 + i % 40)]
                            ad = big[4000:4000 + extra * (1 + i % 53)]
                            acc.update(argon2(kind, t, mem, p, n, pw, salt, secret, ad))
                            i += 1
        count += i
        rows.append((name, acc.hexdigest()))
    L.append(f"let grids: [{len(rows)}]Grid = [")
    for name, d in rows:
        L.append(f'    Grid{{ kind: "{name}", digest: "{d}" }},')
    L.append("]")
    L.append("")
    L.append("struct Case {")
    L.append("    kind: string")
    L.append("    time: size")
    L.append("    memory: size")
    L.append("    lanes: size")
    L.append("    n: size")
    L.append("    password: size")
    L.append("    salt: size")
    L.append("    secret: size")
    L.append("    data: size")
    L.append("    tag: string")
    L.append("}")
    L.append("")
    cases = []
    for name, kind in KINDS:
        for (t, mem, p, n, pl, sl, kl, al) in (
                (1, 8, 1, 4, 0, 8, 0, 0), (2, 37, 3, 65, 9, 16, 0, 0), (3, 64, 8, 32, 32, 16, 32, 12),
                (1, 1024, 1, 32, 8, 16, 0, 0), (2, 1024, 4, 64, 40, 16, 5, 0), (3, 1024, 3, 33, 1, 8, 0, 7)):
            tag = argon2(kind, t, mem, p, n, big[1000:1000 + pl], big[2000:2000 + sl], big[3000:3000 + kl], big[4000:4000 + al])
            cases.append((name, t, mem, p, n, pl, sl, kl, al, tag.hex()))
    L.append(f"let cases: [{len(cases)}]Case = [")
    for c in cases:
        L.append('    Case{ kind: "%s", time: %d, memory: %d, lanes: %d, n: %d, password: %d, salt: %d, secret: %d, data: %d, tag: "%s" },' % c)
    L.append("]")
    L.append("")
    open(out, "w").write("\n".join(L))
    print(f"argon2: {count} tags in the grids, {len(cases)} cases, 3 RFC vectors")


if __name__ == "__main__":
    main()
