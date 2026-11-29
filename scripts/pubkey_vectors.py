"""The public-key half of scripts/crypto_vectors.py: the known-answer
tables of std/{curve25519,x25519,ed25519,rsa,ecdsa,ecdh}/vectors_test.dx.

    python3 -I scripts/crypto_vectors.py pubkey WYCHEPROOF COMMIT MISC

    WYCHEPROOF  testvectors_v1/ of github.com/C2SP/wycheproof
                (x25519_test.json, ed25519_test.json, and for the packages over
                libcrypto rsa_signature_2048_sha256_test.json,
                rsa_pss_2048_sha256_mgf1_32_test.json,
                rsa_oaep_2048_sha256_mgf1sha256_test.json,
                ecdsa_secp256r1_sha256_test.json and its _p1363 twin, and
                ecdh_secp256r1_ecpoint_test.json)
    COMMIT      the commit of Wycheproof they are from, which the tables name
    MISC        a directory holding, from github.com/openssl/openssl,
                test/recipes/30-test_evp_data/evppkey_ecx.txt as
                openssl_evppkey_ecx.txt (the vectors of RFC 7748 §6.1 and of
                RFC 8032 §7.1 to §7.3); from github.com/google/boringssl,
                crypto/curve25519/x25519_test.cc as boring_x25519_test.cc (the
                1,000 iterations of RFC 7748 §5.2); and from
                github.com/novifinancial/ed25519-speccheck, cases.json as
                speccheck_cases.json

RFC 7748 §5.2 and the test vectors of the Ed25519 paper (sign.input)
are read from the cryptography_vectors module. The tables of
std/crypto/curve25519 are not published answers: they are computed here with
Python's integers, on fixed edge cases and on random inputs from a
seeded generator, and the package's limb arithmetic must agree.
"""
import json
import os
import random
import re
import sys
import types


# The curve of RFC 7748 and RFC 8032, in Python's integers: the model the
# package's limb arithmetic is held to. std/crypto/curve25519/tables.dx
# computes its constants with that arithmetic, at build time, so this
# model is what keeps them honest (docs/consteval.md, step 4).
P = 2**255 - 19
L = 2**252 + 27742317777372353535851937790883648493
D = (-121665 * pow(121666, P - 2, P)) % P
SQRT_M1 = pow(2, (P - 1) // 4, P)


def recover_x(y, sign):
    u = (y * y - 1) % P
    v = (D * y * y + 1) % P
    x = (u * pow(v, 3, P) * pow(u * pow(v, 7, P), (P - 5) // 8, P)) % P
    if (v * x * x - u) % P != 0:
        x = x * SQRT_M1 % P
    assert (v * x * x - u) % P == 0
    if x & 1 != sign:
        x = P - x
    return x


B = (recover_x(4 * pow(5, P - 2, P) % P, 0), 4 * pow(5, P - 2, P) % P)


def add(p, q):
    """Affine addition on the twisted Edwards curve; it is complete."""
    x1, y1 = p
    x2, y2 = q
    t = D * x1 * x2 * y1 * y2 % P
    x3 = (x1 * y2 + x2 * y1) * pow(1 + t, P - 2, P) % P
    y3 = (y1 * y2 + x1 * x2) * pow(1 - t, P - 2, P) % P
    return (x3, y3)


def mul(k, p):
    q = (0, 1)
    while k:
        if k & 1:
            q = add(q, p)
        p = add(p, p)
        k >>= 1
    return q


def load_curve():
    return types.SimpleNamespace(P=P, L=L, D=D, B=B, add=add, mul=mul, recover_x=recover_x)


def le(x, n=32):
    return x.to_bytes(n, "little").hex()


def curve_tables(cv, lib):
    P, L = cv.P, cv.L
    rng = random.Random(25519)
    # --- the field ----------------------------------------------------
    sat = sum(((1 << 51) - 1) << (51 * i) for i in range(5))  # every limb full: 2^255 - 1
    edges = [0, 1, 2, 19, P - 1, P, P + 1, P - 19, 2**255 - 1, 2**255 - 19 + 18, sat, 2**254, 2**51 - 1, 2**51,
             2**102 - 1, 2**204, (2**51 - 1) << 204, (1 << 255) - (1 << 204), 2**255 - 20, 121665, P // 2, P // 2 + 1]
    edges += [(1 << (51 * i)) for i in range(1, 5)] + [((1 << 51) - 19) << (51 * i) for i in range(5)]
    pairs = [(a, b) for a in edges for b in (0, 1, P - 1, sat, edges[(edges.index(a) * 7 + 3) % len(edges)])]
    pairs += [(rng.getrandbits(256), rng.getrandbits(256)) for _ in range(72)]
    field = []
    for ea, eb in pairs:
        # The top bit of an encoding is not part of the number.
        a, b = ea & (2**255 - 1), eb & (2**255 - 1)
        inv = pow(a, P - 2, P)
        chain = (pow(2 * a + 2 * b, 2, P) - (a - b) * (2 * a + b)) % P
        field.append(" ".join([le(ea), le(eb), le((a + b) % P), le((a - b) % P), le(a * b % P), le(a * a % P),
                               le(inv), le(chain), le(a * 121665 % P), le(pow(a, (P - 5) // 8, P))]))
    # --- scalars ------------------------------------------------------
    wide = [0, 1, L - 1, L, L + 1, 2 * L, 2 * L - 1, 2**252, 2**252 - 1, 2**253, 2**255 - 1, 2**256 - 1, 2**256,
            2**260 - 1, 2**260, 2**260 + 1, 2**512 - 1, 2**511, (2**512 // L) * L, (2**512 // L) * L - 1,
            L * L, L * L - 1, L * (2**259), sum(((1 << 52) - 1) << (52 * i) for i in range(9))]
    wide += [rng.getrandbits(512) for _ in range(80)] + [rng.getrandbits(256) for _ in range(16)]
    reduce_lines = [f"{le(w, 64)} {le(w % L)}" for w in wide]
    sc_edges = [0, 1, 2, L - 1, L - 2, 2**252, 2**252 - 1, (L - 1) // 2, (L + 1) // 2]
    triples = [(a, b, sc_edges[(3 * i + j) % len(sc_edges)]) for i, a in enumerate(sc_edges) for j, b in enumerate(sc_edges)]
    triples += [(rng.randrange(L), rng.randrange(L), rng.randrange(L)) for _ in range(80)]
    muladd = [f"{le(a)} {le(b)} {le(c)} {le((a * b + c) % L)}" for a, b, c in triples]
    canon = [(x, x < L) for x in [0, 1, L - 1, L, L + 1, 2**252, 2**253, 2**255, 2**256 - 1, L + 2**252, 2 * L, 2 * L - 1]]
    canon += [(x, x < L) for x in [rng.getrandbits(256) for _ in range(20)] + [rng.getrandbits(252) for _ in range(20)]]
    canonical = [f"{le(x)} {'yes' if ok else 'no'}" for x, ok in canon]
    # --- points -------------------------------------------------------

    def enc(p):
        x, y = p
        return le(y | ((x & 1) << 255))

    scalars = [0, 1, 2, 3, 7, 8, 9, 15, 16, 17, 255, 256, 2**128, 2**252, L - 1, L - 2, L - 8, (L - 1) // 2,
               int("8" * 63, 16) % L, int("7" * 63, 16) % L, int("f" * 62, 16) % L, int("9" * 63, 16) % L]
    scalars += [rng.randrange(L) for _ in range(40)]
    base = [f"{le(s)} {enc(cv.mul(s, cv.B))}" for s in scalars]
    # Points of order 8, 4, 2 and 1, to mix into the second operand.
    y8 = None
    for y in range(2, 2000):
        try:
            x = cv.recover_x(y, 0)
        except AssertionError:
            continue
        t = cv.mul(L, (x, y))
        if cv.mul(4, t) != (0, 1):
            y8 = t
            break
    assert y8 is not None and cv.mul(8, y8) == (0, 1)
    double = []
    for i in range(40):
        a, b = rng.randrange(L), rng.randrange(L)
        if i < 6:
            a, b = [(0, 0), (0, 1), (1, 0), (L - 1, L - 1), (1, L - 1), (2**252, 2**252 - 1)][i]
        p = cv.mul(rng.randrange(1, L), cv.B)
        if i % 5 == 4:
            p = cv.add(p, cv.mul(i % 8, y8))  # of mixed order
        if i % 10 == 7:
            p = cv.mul(1 + i % 7, y8)  # of small order
        double.append(f"{le(a)} {enc(p)} {le(b)} {enc(cv.add(cv.mul(a, p), cv.mul(b, cv.B)))}")
    # Encodings: the points of small order with their order, and what
    # is not the one encoding of a point.
    small = [f"{enc(cv.mul(i, y8))} {8 // __import__('math').gcd(i, 8)}" for i in range(8)]
    bad = [le(P), le(P + 1), le((P + 1) | (1 << 255)), le(P | (1 << 255)), le(2**255 - 1), le(2**256 - 1),
           le(1 | (1 << 255)), le((P - 1) | (1 << 255))]
    y = 2
    while True:  # a y with no x
        u, v = (y * y - 1) % P, (cv.D * y * y + 1) % P
        if pow(u * pow(v, P - 2, P) % P, (P - 1) // 2, P) != 1:
            bad += [le(y), le(y | (1 << 255))]
            break
        y += 1
    lib.write("curve25519", [
        "Answers computed by scripts/crypto_vectors.py pubkey with Python's",
        "integers, on fixed edge cases and on the output of a seeded generator:",
        "do not edit. Every field is hex, little-endian.",
    ], [
        lib.table("field_vectors", [
            "a, b as 32 bytes each (the top bit is ignored and a value of p or more",
            "is taken modulo p), then a + b, a - b, a * b, a^2, 1/a,",
            "(2a + 2b)^2 - (a - b)(2a + b), 121665 a and a^((p - 5)/8), each as its",
            "one encoding. The first cases pair the edges: 0, 1, p - 1, p, p + 1,",
            "2^255 - 1 (every limb full), single limbs, limb boundaries.",
        ], field),
        lib.table("reduce_vectors", ["64 bytes, and their value modulo L as 32."], reduce_lines),
        lib.table("muladd_vectors", ["a, b, c below L, and a * b + c modulo L."], muladd),
        lib.table("canonical_vectors", ["32 bytes, and whether they are a number below L."], canonical),
        lib.table("base_vectors", ["s, and the encoding of s times the base point."], base),
        lib.table("double_vectors", [
            "a, the encoding of a point P, b, and the encoding of a * P + b * B. Some",
            "P are of mixed or small order.",
        ], double),
        lib.table("small_order_vectors", ["The encodings of the eight points of small order, and the order."], small),
        lib.table("bad_encodings", [
            "Not the one encoding of a point: y of p or more, x = 0 with the sign",
            "bit set, and a y that no x goes with.",
        ], bad),
    ])


def openssl_eddsa(path):
    """The "Test Vector N" blocks of evppkey_ecx.txt for Ed25519: RFC 8032
    §7.1 (Ed25519), §7.2 (Ed25519ctx) and §7.3 (Ed25519ph)."""
    text = open(path, encoding="utf-8").read()
    out = []
    for block in re.split(r"\n# Test Vector ", text)[1:]:
        number = int(block.split("\n", 1)[0])
        priv = re.search(r"PrivateKeyRaw = \S+:ED25519:([0-9a-f]+)", block)
        pub = re.search(r"PublicKeyRaw = \S+:ED25519:([0-9a-f]+)", block)
        if not priv:
            continue
        inp = re.search(r"\nInput = ([0-9a-f]*)", block).group(1)
        inst = re.search(r"Ctrl = instance:(\w+)", block).group(1)
        ctx = re.search(r"Ctrl = hexcontext-string:([0-9a-f]*)", block).group(1)
        sig = re.search(r"\nOutput = ([0-9a-f]+)", block).group(1)
        out.append((number, inst, priv.group(1), pub.group(1), inp, ctx, sig))
    return out


def main(args, lib):
    if len(args) != 3:
        sys.exit(__doc__)
    wy, commit, misc = args
    if not re.fullmatch(r"[0-9a-f]{12,40}", commit):
        sys.exit("COMMIT is the hex digits of the Wycheproof commit, twelve at least")
    at_commit = f"(github.com/C2SP/wycheproof at {commit[:12]})."
    h = lib.h
    cv = load_curve()
    curve_tables(cv, lib)
    libcrypto_tables(wy, at_commit, lib)

    # --- x25519 -------------------------------------------------------
    rfc = []
    for r in lib.records(os.path.join(lib.VECTORS, "asymmetric/X25519/rfc7748.txt")):
        rfc.append(" ".join([h(r["INPUT_SCALAR"]), h(r["INPUT_U"]), h(r["OUTPUT_U"])]))
    ecx = open(os.path.join(misc, "openssl_evppkey_ecx.txt"), encoding="utf-8").read()

    def raw(name):
        return h(re.search(r"Raw=" + name + r"-Raw:X25519:([0-9a-f]+)", ecx).group(1))

    shared = h(re.search(r"Derive=Alice-25519\nPeerKey=Bob-25519-PUBLIC\nSharedSecret=([0-9A-Fa-f]+)", ecx).group(1))
    dh = [" ".join([raw("Alice-25519"), raw("Alice-25519-PUBLIC"), raw("Bob-25519"), raw("Bob-25519-PUBLIC"), shared])]
    boring = open(os.path.join(misc, "boring_x25519_test.cc"), encoding="utf-8").read()
    iterated = boring[boring.index("TEST(X25519Test, Iterated)"):boring.index("DISABLED_IteratedLarge")]
    assert "i < 1000;" in iterated
    thousand = "".join(re.findall(r"0x([0-9a-f]{2})", iterated[iterated.index("kExpected"):]))
    assert len(thousand) == 64
    j = json.load(open(os.path.join(wy, "x25519_test.json"), encoding="utf-8"))
    lines, counts = [], {}
    for group in j["testGroups"]:
        assert group["curve"] == "curve25519"
        for t in group["tests"]:
            counts[t["result"]] = counts.get(t["result"], 0) + 1
            lines.append(" ".join([str(t["tcId"]), t["result"], ",".join(t["flags"]) or "-", h(t["private"]),
                                   h(t["public"]), h(t["shared"])]))
    assert len(lines) == j["numberOfTests"]
    summary = ", ".join(f"{n} {r}" for r, n in sorted(counts.items(), reverse=True))
    lib.write("x25519", lib.GENERATED, [
        lib.table("rfc_vectors", [
            "Scalar, u, result: RFC 7748 §5.2, from asymmetric/X25519/rfc7748.txt of",
            "the cryptography_vectors module. The third is the first of the",
            "iterations of that section.",
        ], rfc),
        lib.table("rfc_iterated", [
            "The scalar after 1,000 iterations of RFC 7748 §5.2, from",
            "crypto/curve25519/x25519_test.cc of BoringSSL.",
        ], [thousand]),
        lib.table("rfc_dh", [
            "Alice's secret and public key, Bob's, and what they share: RFC 7748",
            "§6.1, from test/recipes/30-test_evp_data/evppkey_ecx.txt of OpenSSL.",
        ], dh),
        lib.table("wycheproof", [
            "Case, result, flags, secret, peer's public key, shared secret: the",
            f"whole of x25519_test.json of Project Wycheproof, {len(lines)} cases: {summary}",
            at_commit,
        ], lines),
    ])

    # --- ed25519 ------------------------------------------------------
    rfc = []
    for number, inst, priv, pub, inp, ctx, sig in openssl_eddsa(os.path.join(misc, "openssl_evppkey_ecx.txt")):
        rfc.append(" ".join([str(number), inst, h(priv), h(pub), h(inp), h(ctx), h(sig)]))
    paper = []
    for n, line in enumerate(open(os.path.join(lib.VECTORS, "asymmetric/Ed25519/sign.input"), encoding="utf-8")):
        if n >= 128:
            break
        sk, pk, msg, signed = line.strip().split(":")[:4]
        assert sk[64:] == pk and signed[128:] == msg
        paper.append(" ".join([h(sk[:64]), h(pk), h(msg), h(signed[:128])]))
    j = json.load(open(os.path.join(wy, "ed25519_test.json"), encoding="utf-8"))
    lines, counts = [], {}
    for group in j["testGroups"]:
        assert group["publicKey"]["curve"] == "edwards25519"
        for t in group["tests"]:
            counts[t["result"]] = counts.get(t["result"], 0) + 1
            lines.append(" ".join([str(t["tcId"]), t["result"], ",".join(t["flags"]) or "-",
                                   h(group["publicKey"]["pk"]), h(t["msg"]), h(t["sig"])]))
    assert len(lines) == j["numberOfTests"]
    summary = ", ".join(f"{n} {r}" for r, n in sorted(counts.items(), reverse=True))
    spec = [" ".join([h(c["message"]), h(c["pub_key"]), h(c["signature"])])
            for c in json.load(open(os.path.join(misc, "speccheck_cases.json"), encoding="utf-8"))]
    assert len(spec) == 12
    lib.write("ed25519", lib.GENERATED, [
        lib.table("rfc_vectors", [
            "Number, variant, seed, public key, message, context, signature: RFC 8032",
            "§7.1 (Ed25519), §7.2 (Ed25519ctx) and §7.3 (Ed25519ph), from the",
            "\"Test Vector\" cases of test/recipes/30-test_evp_data/evppkey_ecx.txt",
            "of OpenSSL.",
        ], rfc),
        lib.table("paper_vectors", [
            "Seed, public key, message, signature: the first 128 lines of sign.input,",
            "the test vectors of the Ed25519 paper, from asymmetric/Ed25519/ of the",
            "cryptography_vectors module. Lines 1 to 3 are TEST 1 to 3 of RFC 8032.",
        ], paper),
        lib.table("wycheproof", [
            "Case, result, flags, public key, message, signature: the whole of",
            f"ed25519_test.json of Project Wycheproof, {len(lines)} cases: {summary}",
            at_commit,
        ], lines),
        lib.table("speccheck", [
            "Message, public key, signature: the twelve cases of",
            "github.com/novifinancial/ed25519-speccheck (Chalkias, Garillot and",
            "Nikolaenko, \"Taming the many EdDSAs\"), on which verifiers disagree.",
        ], spec),
    ])


def grouped(path, key_of, fields):
    """The cases of a Wycheproof file whose groups each carry a key:
    the keys, in order, and one line per case that names its key by
    index."""
    j = json.load(open(path, encoding="utf-8"))
    keys, lines, counts = [], [], {}
    for group in j["testGroups"]:
        key = key_of(group)
        if key not in keys:
            keys.append(key)
        for t in group["tests"]:
            counts[t["result"]] = counts.get(t["result"], 0) + 1
            flags = ",".join(t["flags"]) or "-"
            lines.append(" ".join([str(t["tcId"]), t["result"], flags, str(keys.index(key))] + [fields(t, f) for f in fields.names]))
    assert len(lines) == j["numberOfTests"]
    summary = ", ".join(f"{n} {r}" for r, n in sorted(counts.items(), reverse=True))
    return keys, lines, f"{len(lines)} cases: {summary}"


def libcrypto_tables(wy, at_commit, lib):
    """The tables of std/{rsa,ecdsa,ecdh}/vectors_test.dx: one file of
    Wycheproof per operation, for the commonest parameters. The
    compiler's tests run every file."""
    h = lib.h

    def fields(*names):
        def get(t, name):
            return h(t[name])
        get.names = names
        return get

    def wy_table(name, file, what, keys_doc, key_of, names):
        keys, lines, summary = grouped(os.path.join(wy, file), key_of, fields(*names))
        return [
            lib.table(name + "_keys", keys_doc, [h(k) for k in keys]),
            lib.table(name, [
                f"Case, result, flags, the index of the key, {what}: the whole of",
                f"{file} of Project Wycheproof, {summary}",
                at_commit,
            ], lines),
        ]

    spki_doc = ["The public keys of the table below, as SubjectPublicKeyInfo."]
    lib.write("rsa", lib.GENERATED, [
        *wy_table("pkcs1", "rsa_signature_2048_sha256_test.json", "message, signature", spki_doc,
                  lambda g: g["publicKeyDer"], ["msg", "sig"]),
        *wy_table("pss", "rsa_pss_2048_sha256_mgf1_32_test.json", "message, signature", spki_doc,
                  lambda g: g["publicKeyDer"], ["msg", "sig"]),
        *wy_table("oaep", "rsa_oaep_2048_sha256_mgf1sha256_test.json", "message, ciphertext, label",
                  ["The private key of the table below, as PKCS #8."],
                  lambda g: g["privateKeyPkcs8"], ["msg", "ct", "label"]),
    ])
    lib.write("ecdsa", lib.GENERATED, [
        *wy_table("der", "ecdsa_secp256r1_sha256_test.json", "message, signature in DER", spki_doc,
                  lambda g: g["publicKeyDer"], ["msg", "sig"]),
        *wy_table("p1363", "ecdsa_secp256r1_sha256_p1363_test.json", "message, signature at fixed width", spki_doc,
                  lambda g: g["publicKeyDer"], ["msg", "sig"]),
    ])
    j = json.load(open(os.path.join(wy, "ecdh_secp256r1_ecpoint_test.json"), encoding="utf-8"))
    lines, counts = [], {}
    for group in j["testGroups"]:
        assert group["curve"] == "secp256r1" and group["encoding"] == "ecpoint"
        for t in group["tests"]:
            counts[t["result"]] = counts.get(t["result"], 0) + 1
            lines.append(" ".join([str(t["tcId"]), t["result"], ",".join(t["flags"]) or "-", h(t["private"]),
                                   h(t["public"]), h(t["shared"])]))
    assert len(lines) == j["numberOfTests"]
    summary = ", ".join(f"{n} {r}" for r, n in sorted(counts.items(), reverse=True))
    lib.write("ecdh", lib.GENERATED, [
        lib.table("ecpoint", [
            "Case, result, flags, the private scalar (as an INTEGER's contents: it may",
            "be short or carry a leading zero), the peer's point, the shared secret:",
            f"the whole of ecdh_secp256r1_ecpoint_test.json of Project Wycheproof, {len(lines)}",
            f"cases: {summary}",
            at_commit,
        ], lines),
    ])
