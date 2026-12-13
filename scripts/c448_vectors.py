"""The curve448 half of scripts/crypto_vectors.py: the known-answer tables
of std/crypto/x448/vectors_test.dx and std/crypto/ed448/vectors_test.dx.

    python3 -I scripts/crypto_vectors.py c448 WYCHEPROOF COMMIT RFCS

    WYCHEPROOF  testvectors_v1/ of github.com/C2SP/wycheproof
                (x448_test.json, ed448_test.json)
    COMMIT      the commit of Wycheproof they are from, which the tables name
    RFCS        a directory holding rfc7748.txt and rfc8032.txt, as
                www.rfc-editor.org serves them

Every vector of RFC 7748 for X448 (section 5.2, the first two
iterations of its loop, and section 6.2), of RFC 8032 for Ed448 and
Ed448ph (sections 7.4 and 7.5), and every case of the two Wycheproof
files is a line. The RFCs are text: the script takes the hex that
follows each label, across the page breaks, and checks the lengths.
"""
import json
import os
import re
import sys


def page_break(line):
    s = line.strip()
    return "\f" in line or s.startswith(("RFC ", "Josefsson", "Langley"))


def hexrun(text, at, label):
    """The hex after the first label at or past at, and where it ends:
    the lines after it that are hex alone. Blank lines end the run,
    unless they hold a page break, past which it goes on."""
    i = text.index(label, at) + len(label)
    lines = text[i:].split("\n")[1:]
    out = []
    k = 0
    while k < len(lines):
        s = lines[k].strip()
        if re.fullmatch(r"[0-9a-f]+", s):
            out.append(s)
            k += 1
            continue
        if s == "" or page_break(lines[k]):
            j = k
            seen_break = False
            while j < len(lines) and (lines[j].strip() == "" or page_break(lines[j])):
                seen_break = seen_break or page_break(lines[j])
                j += 1
            if j < len(lines) and re.fullmatch(r"[0-9a-f]+", lines[j].strip()) and (not out or seen_break):
                k = j
                continue
        break
    return "".join(out), i


def x448(rfcs):
    t = open(os.path.join(rfcs, "rfc7748.txt"), encoding="utf-8").read()
    vectors = []
    at = t.index("   X448:\n\n   Input scalar:")
    for _ in range(2):
        k, at = hexrun(t, at, "Input scalar:")
        u, at = hexrun(t, at, "Input u-coordinate:")
        out, at = hexrun(t, at, "Output u-coordinate:")
        assert len(k) == len(u) == len(out) == 112, (len(k), len(u), len(out))
        vectors.append((k, u, out))
    at = t.index("   X448:\n\n   After one iteration:")
    one, at = hexrun(t, at, "After one iteration:")
    thousand, at = hexrun(t, at, "After 1,000 iterations:")
    assert len(one) == len(thousand) == 112
    at = t.index("6.2.  Curve448\n\n   The X448 function")
    dh = []
    for label in ("Alice's private key, a:", "Alice's public key, X448(a, 5):", "Bob's private key, b:",
                  "Bob's public key, X448(b, 5):", "Their shared secret, K:"):
        v, at = hexrun(t, at, label)
        assert len(v) == 112, (label, len(v))
        dh.append(v)
    return vectors, one, thousand, dh


def ed448(rfcs):
    t = open(os.path.join(rfcs, "rfc8032.txt"), encoding="utf-8").read()
    t = t[t.index("7.4.  Test Vectors for Ed448\n\n"):t.index("8.  Security Considerations\n\n")]
    out = []
    for block in t.split("   -----")[1:]:
        name = block.split("\n")[0].strip()
        if "ALGORITHM:" not in block:
            # A rule of dashes, not a vector.
            continue
        alg = re.search(r"ALGORITHM:\s*\n\s*(\S+)", block).group(1)
        sk, _ = hexrun(block, 0, "SECRET KEY:")
        pk, _ = hexrun(block, 0, "PUBLIC KEY:")
        m = re.search(r"MESSAGE \(length (\d+) bytes?\):", block)
        msg, _ = hexrun(block, m.start(), m.group(0))
        assert len(msg) == 2 * int(m.group(1)), (name, len(msg), m.group(1))
        ctx = ""
        if "CONTEXT:" in block:
            ctx, _ = hexrun(block, 0, "CONTEXT:")
        sig, _ = hexrun(block, 0, "SIGNATURE:")
        assert alg in ("Ed448", "Ed448ph"), alg
        assert len(sk) == len(pk) == 114 and len(sig) == 228, (name, len(sk), len(pk), len(sig))
        out.append((name, alg, sk, pk, msg, ctx, sig))
    assert [a for _, a, *rest in out].count("Ed448") == 9 and len(out) == 11, len(out)
    return out


def main(args, lib):
    if len(args) != 3:
        sys.exit(__doc__)
    wy, commit, rfcs = args
    h = lib.h
    at_commit = f"(github.com/C2SP/wycheproof at {commit[:12]})."

    # --- x448 -----------------------------------------------------------
    vectors, one, thousand, dh = x448(rfcs)
    rfc = [" ".join([k, u, o]) for k, u, o in vectors]
    five = "05" + "00" * 55
    rfc.append(" ".join([five, five, one]))
    j = json.load(open(os.path.join(wy, "x448_test.json"), encoding="utf-8"))
    lines, counts = [], {}
    for group in j["testGroups"]:
        assert group["curve"] == "curve448"
        for c in group["tests"]:
            counts[c["result"]] = counts.get(c["result"], 0) + 1
            lines.append(" ".join([str(c["tcId"]), c["result"], ",".join(c["flags"]) or "-", h(c["private"]),
                                   h(c["public"]), h(c["shared"])]))
    assert len(lines) == j["numberOfTests"]
    summary = ", ".join(f"{n} {r}" for r, n in sorted(counts.items(), reverse=True))
    lib.write("crypto/x448", lib.GENERATED, [
        lib.table("rfc_vectors", [
            "Scalar, u, result: RFC 7748 section 5.2, for X448, from rfc7748.txt.",
            "The third is the first of the iterations of that section.",
        ], rfc),
        lib.table("rfc_iterated", [
            "The scalar after 1,000 iterations of RFC 7748 section 5.2, for X448.",
        ], [thousand]),
        lib.table("rfc_dh", [
            "Alice's secret and public key, Bob's, and what they share: RFC 7748",
            "section 6.2.",
        ], [" ".join(dh)]),
        lib.table("wycheproof", [
            "Case, result, flags, secret, peer's public key, shared secret: the",
            f"whole of x448_test.json of Project Wycheproof, {len(lines)} cases: {summary}",
            at_commit,
        ], lines),
    ])

    # --- ed448 ----------------------------------------------------------
    rfc = [" ".join([alg, sk, pk, h(msg), h(ctx), sig]) for _, alg, sk, pk, msg, ctx, sig in ed448(rfcs)]
    j = json.load(open(os.path.join(wy, "ed448_test.json"), encoding="utf-8"))
    lines, counts = [], {}
    for group in j["testGroups"]:
        assert group["publicKey"]["curve"] == "edwards448"
        for c in group["tests"]:
            counts[c["result"]] = counts.get(c["result"], 0) + 1
            lines.append(" ".join([str(c["tcId"]), c["result"], ",".join(c["flags"]) or "-",
                                   h(group["publicKey"]["pk"]), h(c["msg"]), h(c["sig"])]))
    assert len(lines) == j["numberOfTests"]
    summary = ", ".join(f"{n} {r}" for r, n in sorted(counts.items(), reverse=True))
    lib.write("crypto/ed448", lib.GENERATED, [
        lib.table("rfc_vectors", [
            "Variant, seed, public key, message, context, signature: RFC 8032",
            "sections 7.4 (Ed448) and 7.5 (Ed448ph), every vector, from rfc8032.txt.",
        ], rfc),
        lib.table("wycheproof", [
            "Case, result, flags, public key, message, signature: the whole of",
            f"ed448_test.json of Project Wycheproof, {len(lines)} cases: {summary}",
            at_commit,
        ], lines),
    ])
    print(f"ed448: {len(rfc)} RFC vectors, {len(lines)} Wycheproof cases: {summary}")
