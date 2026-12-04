"""The HPKE half of scripts/crypto_vectors.py: the known-answer tables of
std/crypto/hpke/vectors_test.dx.

    python3 -I scripts/crypto_vectors.py hpke VECTORS COMMIT

    VECTORS     test-vectors.json of github.com/cfrg/draft-irtf-cfrg-hpke,
                RFC 9180's test vectors
    COMMIT      the commit it is from, which the tables name

Every vector of the KEMs the package has, DHKEM(P-256) and
DHKEM(X25519), is a line, with each value the RFC's appendix gives:
the key pairs derived from their ikm, enc, the shared secret and the
key schedule's outputs. The vectors of DHKEM(P-521) and DHKEM(X448) are
counted in the table's comment. Each vector seals 257 messages in
order, all of one plaintext with the aad "Count-i"; the script checks
that they are so, and the table keeps the first ciphertext in full and
the SHA3-256 of all 257 joined, which the test seals and opens in turn.
Every export is kept.
"""
import hashlib
import json
import sys

KEMS = {0x0010: "P256", 0x0020: "X25519"}
KDFS = {0x0001: "Sha256", 0x0003: "Sha512"}
AEADS = {0x0001: "Aes128Gcm", 0x0002: "Aes256Gcm", 0x0003: "ChaCha20Poly1305", 0xFFFF: "ExportOnly"}
NAMES = {0x0012: "DHKEM(P-521)", 0x0021: "DHKEM(X448)"}


def main(args, lib):
    if len(args) != 2:
        sys.exit(__doc__)
    path, commit = args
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
    ])
    print(f"vectors {len(lines)}, seals {len(seals)}, exports {len(exports)}; not run: {notrun}")
