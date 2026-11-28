#!/usr/bin/env python3
"""Writes std/crypto/blake2/vectors_test.dx: known answers for BLAKE2b and BLAKE2s.

Every digest is hashlib's. The digests of the full sizes with no key,
which is all openssl(1) computes, must also be what `openssl dgst
-blake2b512` and `-blake2s256` print, or this script fails.

  mkvec_blake2.py OUT
"""
import hashlib
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mkvec import BIG, openssl, stream

# name, hashlib constructor, openssl name, block, longest digest, longest key, longest salt
VARIANTS = [
    ("b", hashlib.blake2b, "blake2b512", 128, 64, 64, 16),
    ("s", hashlib.blake2s, "blake2s256", 64, 32, 32, 8),
]

MESSAGES = [b"", b"abc", b"The quick brown fox jumps over the lazy dog"]


def around(block):
    """The lengths where a block fills: the last block is held back, so
    the edge is a full block and one byte more."""
    ns = {0, 1, 2}
    for k in (1, 2, 3):
        for d in (-1, 0, 1):
            ns.add(k * block + d)
    return sorted(ns)


def main():
    out = sys.argv[1]
    big = stream(BIG)
    confirmed = 0
    L = [
        "// Known answers, written by a script and not by hand: every digest is",
        "// what Python's hashlib computes, and each one of the full size with no",
        "// key is also what `openssl dgst -blake2b512` or `-blake2s256` prints,",
        "// the script failing unless the two agree. `named` holds the digests of",
        '// "", "abc" (the example of RFC 7693) and the quick brown fox, and of a',
        "// million `a`; `lengths` the first n bytes of the test input for the n",
        "// around every block boundary; `every` the digest of the digests of its",
        "// first n bytes for every n up to three blocks and one byte; `big` the",
        "// digest of all of it, a little over three megabytes. `grid` is the",
        "// BLAKE2b-512 of the digests, one after the other, for every digest",
        "// length, every key length from none to the longest and seven message",
        "// lengths around the block; `salted` the same over digest lengths, key",
        "// lengths, salts and personalisations at none, one byte, a middle and",
        "// the longest. The key is cut from the test input at 5000, the salt at",
        "// 6000 and the personalisation at 7000.",
        "",
        "struct Known {",
        "    n: size",
        "    digest: string",
        "}",
        "",
    ]
    for name, py, ossl, block, dmax, kmax, smax in VARIANTS:
        def both(data):
            nonlocal confirmed
            a = py(data).hexdigest()
            if a != openssl(ossl, data):
                sys.exit(f"hashlib and openssl disagree on {ossl} of {len(data)} bytes")
            confirmed += 1
            return a

        L.append(f"let named_{name}: [{len(MESSAGES) + 1}]string = [")
        for m in MESSAGES:
            L.append(f'    "{both(m)}",')
        L.append(f'    "{both(b"a" * 1000000)}",')
        L.append("]")
        L.append("")
        ns = around(block)
        L.append(f"let lengths_{name}: [{len(ns)}]Known = [")
        for n in ns:
            L.append(f'    Known{{ n: {n}, digest: "{both(big[:n])}" }},')
        L.append("]")
        L.append("")
        chain = py()
        for n in range(3 * block + 2):
            chain.update(py(big[:n]).digest())
        L.append(f'let every_{name} = "{chain.hexdigest()}"')
        L.append(f'let big_{name} = "{both(big)}"')
        acc = hashlib.blake2b()
        count = 0
        for d in range(1, dmax + 1):
            for k in range(0, kmax + 1):
                for n in (0, 1, block - 1, block, block + 1, 2 * block, 2 * block + 1):
                    acc.update(py(big[:n], digest_size=d, key=big[5000:5000 + k]).digest())
                    count += 1
        L.append(f'let grid_{name} = "{acc.hexdigest()}"  // {count} digests')
        acc = hashlib.blake2b()
        count = 0
        for d in (1, dmax // 2 - 1, dmax):
            for k in (0, 1, kmax // 2 + 1, kmax):
                for s in (0, 1, smax // 2 + 1, smax):
                    for p in (0, 1, smax // 2 + 1, smax):
                        for n in (0, 1, block, block + 1, 2 * block + 5):
                            acc.update(py(big[:n], digest_size=d, key=big[5000:5000 + k], salt=big[6000:6000 + s],
                                          person=big[7000:7000 + p]).digest())
                            count += 1
        L.append(f'let salted_{name} = "{acc.hexdigest()}"  // {count} digests')
        L.append("")
    # A few spelled out, so that a failure of a grid can be narrowed.
    L.append("struct Case {")
    L.append("    variant: string")
    L.append("    size: size")
    L.append("    key: size")
    L.append("    salt: size")
    L.append("    person: size")
    L.append("    n: size")
    L.append("    digest: string")
    L.append("}")
    L.append("")
    cases = []
    for name, py, ossl, block, dmax, kmax, smax in VARIANTS:
        for (d, k, s, p, n) in ((1, 0, 0, 0, 0), (dmax, kmax, 0, 0, 0), (20, 1, 0, 0, block), (dmax, kmax, smax, smax, block + 1),
                                (17, 0, 3, 0, 5), (dmax - 1, 0, 0, smax - 1, 2 * block), (32, 7, 1, 1, 1000)):
            d = min(d, dmax)
            h = py(big[:n], digest_size=d, key=big[5000:5000 + k], salt=big[6000:6000 + s], person=big[7000:7000 + p])
            cases.append((name, d, k, s, p, n, h.hexdigest()))
    L.append(f"let cases: [{len(cases)}]Case = [")
    for c in cases:
        L.append('    Case{ variant: "%s", size: %d, key: %d, salt: %d, person: %d, n: %d, digest: "%s" },' % c)
    L.append("]")
    L.append("")
    open(out, "w").write("\n".join(L))
    print(f"blake2: openssl confirmed {confirmed} digests")


if __name__ == "__main__":
    main()
