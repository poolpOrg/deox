"""The HPKE half of scripts/crypto_vectors.py: the known-answer tables of
std/crypto/hpke/vectors_test.dx.

    python3 -I scripts/crypto_vectors.py hpke VECTORS COMMIT PQVECTORS PQCOMMIT WYCHEPROOF WYCOMMIT

    VECTORS     test-vectors.json of github.com/cfrg/draft-irtf-cfrg-hpke,
                RFC 9180's test vectors
    COMMIT      the commit it is from, which the tables name
    PQVECTORS   test-vectors.json of github.com/hpkewg/hpke-pq, the vectors
                of draft-ietf-hpke-pq (the commit of its tag
                draft-ietf-hpke-pq-05 for the package as it is)
    PQCOMMIT    the commit it is from
    WYCHEPROOF  testvectors_v1/ of github.com/C2SP/wycheproof (its twelve
                hpke_*_test.json files)
    WYCOMMIT    the commit of Wycheproof they are from

Every vector of the KEMs the package has, DHKEM(P-256) and
DHKEM(X25519), is a line, with each value the RFC's appendix gives:
the key pairs derived from their ikm, enc, the shared secret and the
key schedule's outputs. The vectors of DHKEM(P-521) and DHKEM(X448) are
counted in the table's comment. Each vector seals 257 messages in
order, all of one plaintext with the aad "Count-i"; the script checks
that they are so, and the table keeps the first ciphertext in full and
the SHA3-256 of all 257 joined, which the test seals and opens in turn.
Every export is kept.

Of the draft's file, every vector of a KEM, a KDF and an AEAD the
package has is a line, whose public key and enc, 1216 and 1120 bytes
for MLKEM768-X25519, are kept as their SHA3-256: the test derives the
one and encapsulates the other. Its messages carry no sequence number;
the script finds each from its nonce. The others are counted.

Of Wycheproof, every case of the twelve hpke_ files is a line: of the
decrypt files, the recipient's seed, the H(pkRm) the test derives
again, info, aad, enc, the sealed message and the plaintext; of the
encap files, the recipient's public key in full (the cases are bad
keys), the encapsulation's randomness, and what sealing gives; of the
sequence files, a context and then each message in the order it is
opened, with its result. An acceptable case must carry a flag in
ACCEPTABLE, which the test decides for, and the files and suites must
be the package's: the script stops at anything else.
"""
import hashlib
import json
import os
import sys


def H(b):
    return hashlib.sha3_256(b).hexdigest()

KEMS = {0x0010: "P256", 0x0020: "X25519"}
KDFS = {0x0001: "Sha256", 0x0002: "Sha384", 0x0003: "Sha512", 0x0010: "Shake128", 0x0011: "Shake256"}
PQ_KEMS = {0x0010: "P256", 0x0020: "X25519", 0x0040: "MlKem512", 0x0041: "MlKem768", 0x0042: "MlKem1024",
           0x647a: "MlKem768X25519"}
AEADS = {0x0001: "Aes128Gcm", 0x0002: "Aes256Gcm", 0x0003: "ChaCha20Poly1305", 0xFFFF: "ExportOnly"}
NAMES = {0x0012: "DHKEM(P-521)", 0x0021: "DHKEM(X448)"}


# The flags of Wycheproof's acceptable cases, which the package opens
# (hpke_test.dx says why); a new one stops the script.
ACCEPTABLE = {"LongInfo", "NonCanonicalEncLargeOrder", "Twist", "NonCanonicalPkRmLargeOrder"}
WY_KEMS = ("x25519", "mlkem512", "mlkem768", "mlkem1024")


def wycheproof(wy, wycommit, lib):
    h = lib.h
    """The three tables of Wycheproof's HPKE files, and their counts."""
    decrypt, encap, seq, opens, counts = [], [], [], [], {}

    def suite(g):
        return [PQ_KEMS[g["kemId"]], KDFS[g["kdfId"]], AEADS[g["aeadId"]]]

    def check(t):
        counts[t["result"]] = counts.get(t["result"], 0) + 1
        if t["result"] == "acceptable":
            assert set(t["flags"]) <= ACCEPTABLE, (t["tcId"], t["flags"])
        return ",".join(t["flags"]) or "-"

    for kem in WY_KEMS:
        for kind in ("decrypt", "encap", "sequence"):
            name = f"hpke_{kem}_{kind}_test.json"
            j = json.load(open(os.path.join(wy, name), encoding="utf-8"))
            n = 0
            for g in j["testGroups"]:
                for t in g["tests"]:
                    n += 1
                    flags = check(t)
                    head = [kem, str(t["tcId"]), t["result"]] + suite(g)
                    if kind == "decrypt":
                        decrypt.append(" ".join(head + [h(t["skRm"]), H(bytes.fromhex(t["pkRm"]))] +
                                                [h(t[k]) for k in ("info", "aad", "enc", "ct", "pt")] + [flags]))
                    elif kind == "encap":
                        encap.append(" ".join(head + [h(t[k]) for k in ("pkRm", "ikmE", "info", "aad", "pt", "enc", "ct")] + [flags]))
                    else:
                        assert t["result"] == "valid", t["tcId"]
                        at = len(seq)
                        seq.append(" ".join(head + [h(t["skRm"]), H(bytes.fromhex(t["pkRm"]))] +
                                            [h(t[k]) for k in ("info", "enc")] + [flags]))
                        for d in t["decryptions"]:
                            assert d["result"] in ("valid", "invalid"), d
                            opens.append(f"{at} {d['sequenceNumber']} {d['result']} {h(d['aad'])} {h(d['ct'])} {h(d['pt'])}")
            assert n == j["numberOfTests"], (name, n)
    files = 3 * len(WY_KEMS)
    summary = ", ".join(f"{v} {k}" for k, v in sorted(counts.items(), reverse=True))
    at = f"(github.com/C2SP/wycheproof at {wycommit[:12]})"
    return [
        lib.table("wycheproof_decrypt", [
            "File, case, result, KEM, KDF, AEAD, skRm, H(pkRm), info, aad, enc, the",
            "sealed message, the plaintext, flags: every case of the hpke_*_decrypt",
            f"files of Project Wycheproof {at}, opened in the base mode.",
        ], decrypt),
        lib.table("wycheproof_encap", [
            "File, case, result, KEM, KDF, AEAD, pkRm, ikmE, info, aad, plaintext,",
            "enc, the sealed message, flags: every case of the hpke_*_encap files,",
            "sealed in the base mode from the encapsulation's randomness ikmE.",
        ], encap),
        lib.table("wycheproof_sequence", [
            "File, case, result, KEM, KDF, AEAD, skRm, H(pkRm), info, enc, flags:",
            "every case of the hpke_*_sequence files, a recipient's context.",
        ], seq),
        lib.table("wycheproof_sequence_open", [
            "Context (its line above, from 0), the context's sequence number when",
            "it opens the message, result, aad, the sealed message, the plaintext:",
            "each message, in the order the context opens it.",
        ], opens),
    ], f"{files} files, {sum(counts.values())} cases: {summary}"


def main(args, lib):
    if len(args) != 6:
        sys.exit(__doc__)
    path, commit, pqpath, pqcommit, wy, wycommit = args
    h = lib.h
    vectors = json.load(open(path, encoding="utf-8"))
    lines, seals, exports, left = [], [], [], {}
    for i, v in enumerate(vectors):
        if v["kem_id"] not in KEMS:
            name = NAMES[v["kem_id"]]
            left[name] = left.get(name, 0) + 1
            continue
        n = len(lines)
        fields = [str(v["mode"]), KEMS[v["kem_id"]], KDFS[v["kdf_id"]], AEADS[v["aead_id"]]]
        fields += [h(v.get(k, "")) for k in (
            "info", "ikmR", "ikmE", "ikmS", "skRm", "pkRm", "skEm", "pkEm", "skSm", "pkSm",
            "psk", "psk_id", "enc", "shared_secret", "key", "base_nonce", "exporter_secret")]
        lines.append(" ".join(fields))
        enc = v["encryptions"]
        if v["aead_id"] == 0xFFFF:
            assert not enc
        else:
            assert len(enc) == 257, (i, len(enc))
            for j, e in enumerate(enc):
                assert e["pt"] == enc[0]["pt"], (i, j)
                assert bytes.fromhex(e["aad"]) == f"Count-{j}".encode(), (i, j)
            joined = b"".join(bytes.fromhex(e["ct"]) for e in enc)
            seals.append(f"{n} {h(enc[0]['pt'])} {h(enc[0]['nonce'])} {h(enc[0]['ct'])} {hashlib.sha3_256(joined).hexdigest()}")
        for x in v["exports"]:
            exports.append(f"{n} {h(x['exporter_context'])} {x['L']} {h(x['exported_value'])}")
    notrun = ", ".join(f"{v} of {k}" for k, v in sorted(left.items()))
    wy_tables, wy_summary = wycheproof(wy, wycommit, lib)

    # --- draft-ietf-hpke-pq ---------------------------------------------
    pq, pq_seal, pq_export, pq_left = [], [], [], 0
    for v in json.load(open(pqpath, encoding="utf-8")):
        if v["kem_id"] not in PQ_KEMS or v["kdf_id"] not in KDFS or v["aead_id"] not in AEADS:
            pq_left += 1
            continue
        assert v["mode"] in (0, 1), v["mode"]
        n = len(pq)
        fields = [str(v["mode"]), PQ_KEMS[v["kem_id"]], KDFS[v["kdf_id"]], AEADS[v["aead_id"]]]
        fields += [h(v.get(k, "")) for k in ("info", "ikmR", "ikmE", "skRm", "psk", "psk_id")]
        fields += [H(bytes.fromhex(v["pkRm"])), H(bytes.fromhex(v["enc"]))]
        fields += [h(v[k]) for k in ("shared_secret", "key", "base_nonce", "exporter_secret")]
        pq.append(" ".join(fields))
        base = int(v["base_nonce"], 16)
        for e in v["encryptions"]:
            seq = int(e["nonce"], 16) ^ base
            assert seq < 1 << 64, seq
            pq_seal.append(f"{n} {seq} {h(e['aad'])} {h(e['pt'])} {h(e['ct'])}")
        for x in v["exports"]:
            pq_export.append(f"{n} {h(x['exporter_context'])} {x['L']} {h(x['exported_value'])}")
    lib.write("crypto/hpke", [
        "Known answers, written by scripts/crypto_vectors.py from published",
        "files of test vectors: do not edit. Every field is hex, and - is the",
        "empty string.",
    ], [
        lib.table("rfc9180", [
            "Mode (0 base, 1 psk, 2 auth, 3 auth_psk), KEM, KDF, AEAD, info,",
            "ikmR, ikmE, ikmS, skRm, pkRm, skEm, pkEm, skSm, pkSm, psk, psk_id,",
            "enc, shared_secret, key, base_nonce, exporter_secret: every vector",
            "of RFC 9180's test-vectors.json",
            f"(github.com/cfrg/draft-irtf-cfrg-hpke at {commit[:12]}) of",
            f"DHKEM(P-256) and DHKEM(X25519). Not run, for a KEM not implemented:",
            f"{notrun} vectors.",
        ], lines),
        lib.table("rfc9180_seal", [
            "Vector (its line above, from 0), plaintext, the first nonce, the",
            "first ciphertext, and the SHA3-256 of the 257 ciphertexts of the",
            "vector joined: sealed in order, the i-th with the aad \"Count-i\".",
        ], seals),
        lib.table("rfc9180_export", [
            "Vector, exporter_context, L, the exported value: every export.",
        ], exports),
        lib.table("hpke_pq", [
            "Mode, KEM, KDF, AEAD, info, ikmR, ikmE, skRm, psk, psk_id, H(pkRm),",
            "H(enc), shared_secret, key, base_nonce, exporter_secret: every vector",
            "of draft-ietf-hpke-pq's test-vectors.json",
            f"(github.com/hpkewg/hpke-pq at {pqcommit[:12]}) of a KEM, a KDF and an",
            f"AEAD the package has; {pq_left} others are not run. A draft's: they",
            "may change before it is an RFC.",
        ], pq),
        lib.table("hpke_pq_seal", [
            "Vector (its line above, from 0), sequence number, aad, plaintext,",
            "ciphertext: every message, its sequence number found from its nonce.",
        ], pq_seal),
        lib.table("hpke_pq_export", [
            "Vector, exporter_context, L, the exported value: every export.",
        ], pq_export),
    ] + wy_tables)
    print(f"vectors {len(lines)}, seals {len(seals)}, exports {len(exports)}; not run: {notrun}")
    print(f"draft vectors {len(pq)}, seals {len(pq_seal)}, exports {len(pq_export)}; not run: {pq_left}")
    print(f"wycheproof: {wy_summary}")
