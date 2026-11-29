"""The ML-DSA half of scripts/crypto_vectors.py: the known-answer tables
of std/crypto/mldsa/vectors_test.dx.

    python3 -I scripts/crypto_vectors.py mldsa ACVP ACVPCOMMIT WYCHEPROOF WYCOMMIT

    ACVP        gen-val/json-files/ of github.com/usnistgov/ACVP-Server
                (ML-DSA-keyGen-FIPS204, ML-DSA-sigGen-FIPS204 and
                ML-DSA-sigVer-FIPS204, each internalProjection.json)
    WYCHEPROOF  testvectors_v1/ of github.com/C2SP/wycheproof
                (mldsa_{44,65,87}_sign_seed_test.json and _sign_noseed_test.json;
                TestWycheproofMLDSA in internal/cgen reads _verify_test.json
                from the directory, as CI fetches it, since most of its
                signatures are made by hand and would not be smaller here)

and each COMMIT is the commit those are from, which the tables name.

Every case but HashML-DSA's is a line of a table: ML-DSA.Sign and
Verify with a context, Sign_internal and Verify_internal of M', and
the same from μ, which the package has as private functions for its
tests. HashML-DSA is not implemented, and its cases are counted in the
tables' comments. The files are 25 MB,
and most of what they hold the package computes itself, so an output is
kept as its SHA3-256 and an input that is the output of another case as
what it is computed from:

- An expanded private key of ACVP is kept as ρ, K, s1 and s2, the bytes
  it starts with but for tr, without t0, which the test computes and
  checks against the key's hash; a public key, as the private key it
  comes with.
- A signature of ACVP's sigVer that is valid is the deterministic
  signature of its message under its key, which the test computes.
- In Wycheproof, an expanded private key is its seed's where it is,
  and that with some bytes changed where only a few differ.
"""
import base64
import hashlib
import json
import os
import sys

SETS = {"ML-DSA-44": "44", "ML-DSA-65": "65", "ML-DSA-87": "87"}
# (k, l, bits of an s coefficient) of each set.
DIMS = {"44": (4, 4, 3), "65": (6, 5, 4), "87": (8, 7, 3)}


def B(hexstr):
    """A field of bytes too long for hex to be cheap, in base64; - is
    the empty string."""
    return base64.b64encode(bytes.fromhex(hexstr)).decode() or "-"


def H(hexstr):
    return hashlib.sha3_256(bytes.fromhex(hexstr)).hexdigest()


def tests(path):
    d = json.load(open(path, encoding="utf-8"))
    for g in d["testGroups"]:
        for t in g["tests"]:
            yield g, t


def short_key(s, sk):
    """ρ || K || s1 || s2 of an expanded private key: what is left when
    tr and t0, which the test computes, are taken out."""
    k, l, eb = DIMS[s]
    b = bytes.fromhex(sk)
    return (b[:64] + b[128:128 + 32 * (k + l) * eb]).hex()


def diff(base, other):
    """other as base with bytes changed, I=XX for each in hex, or None where
    the lengths differ or more than one byte in sixteen do."""
    if len(base) != len(other):
        return None
    a, b = bytes.fromhex(base), bytes.fromhex(other)
    d = [f"{i}={b[i]:02x}" for i in range(len(a)) if a[i] != b[i]]
    if not d or len(d) > len(a) // 16:
        return None
    return ",".join(d)


def wmsg(t):
    """The message of a Wycheproof signing case, or mu:μ in hex for one
    given by μ alone."""
    if "msg" in t:
        return B(t["msg"])
    return "mu:" + t["mu"].lower()


def main(args, lib):
    if len(args) != 4:
        sys.exit(__doc__)
    acvp, acommit, wy, wcommit = args
    h = lib.h
    skipped = {}

    def skip(name, n=1):
        skipped[name] = skipped.get(name, 0) + n

    # --- ACVP ---------------------------------------------------------
    keygen = []
    for g, t in tests(os.path.join(acvp, "ML-DSA-keyGen-FIPS204", "internalProjection.json")):
        keygen.append(f"{SETS[g['parameterSet']]} {t['tcId']} {h(t['seed'])} {H(t['pk'])} {H(t['sk'])}")

    def kind(g):
        """ext for ML-DSA.Sign and Verify of a message and a context, int
        for the internal forms of M', mu for those of μ, None for what is
        not run."""
        if g.get("preHash") == "preHash":
            skip("HashML-DSA")
            return None
        if g.get("externalMu"):
            return "mu"
        return "ext" if g["signatureInterface"] == "external" else "int"

    sign = []
    for g, t in tests(os.path.join(acvp, "ML-DSA-sigGen-FIPS204", "internalProjection.json")):
        k = kind(g)
        if k is None:
            continue
        s = SETS[g["parameterSet"]]
        rnd = "-" if g["deterministic"] else h(t["rnd"])
        ctx = B(t.get("context", "")) if k == "ext" else "-"
        sign.append(f"{s} {t['tcId']} {k} {B(short_key(s, t['sk']))} {H(t['sk'])} {rnd} {ctx} {B(t.get('message') or t.get('mu', ''))} {H(t['signature'])}")

    verify = []
    for g, t in tests(os.path.join(acvp, "ML-DSA-sigVer-FIPS204", "internalProjection.json")):
        k = kind(g)
        if k is None:
            continue
        s = SETS[g["parameterSet"]]
        ctx = B(t.get("context", "")) if k == "ext" else "-"
        sig = "det" if t["testPassed"] else B(t["signature"])
        verify.append(f"{s} {t['tcId']} {k} {int(t['testPassed'])} {B(short_key(s, t['sk']))} {H(t['sk'])} {H(t['pk'])} {ctx} {B(t.get('message') or t.get('mu', ''))} {sig}")

    # --- Wycheproof -----------------------------------------------------
    wsign, wnoseed = [], []
    counts = {}
    for s in ("44", "65", "87"):
        # The seed of each public key.
        seed_of = {}
        n = 0
        for g, t in tests(os.path.join(wy, f"mldsa_{s}_sign_seed_test.json")):
            pk = (g.get("publicKey") or "").lower()
            if pk:
                seed_of[pk] = g["privateSeed"].lower()
            ctx = B(t["ctx"]) if "ctx" in t else "-"
            wsign.append(f"{s} {t['tcId']} {t['result']} {h(g['privateSeed'])} {H(pk) if pk else '-'} {ctx} {h(t.get('rnd', ''))} {wmsg(t)} {H(t['sig']) if t['sig'] else '-'}")
            n += 1
        counts[f"sign seed {s}"] = n

        # The expanded keys of the noseed file: the seed's, or a valid
        # one of the file with bytes changed.
        expanded = {}
        for g, t in tests(os.path.join(wy, f"mldsa_{s}_sign_noseed_test.json")):
            pk = (g.get("publicKey") or "").lower()
            if t["result"] == "valid" and pk in seed_of:
                expanded[seed_of[pk]] = g["privateKey"].lower()
        n = 0
        for g, t in tests(os.path.join(wy, f"mldsa_{s}_sign_noseed_test.json")):
            sk = g["privateKey"].lower()
            pk = (g.get("publicKey") or "").lower()
            form = None
            if pk in seed_of and expanded.get(seed_of[pk]) == sk:
                form = "seed:" + seed_of[pk]
            elif len(sk) // 2 != 128 + 32 * ((DIMS[s][0] + DIMS[s][1]) * DIMS[s][2] + 13 * DIMS[s][0]):
                assert t["result"] == "invalid"
                form = f"len:{len(sk) // 2}"
            else:
                for seed, x in expanded.items():
                    d = diff(x, sk)
                    if d:
                        form = f"seed:{seed}:{d}"
                        break
            if form is None:
                form = B(sk)
            ctx = B(t["ctx"]) if "ctx" in t else "-"
            wnoseed.append(f"{s} {t['tcId']} {t['result']} {form} {ctx} {h(t.get('rnd', ''))} {wmsg(t)} {H(t['sig']) if t['sig'] else '-'}")
            n += 1
        counts[f"sign noseed {s}"] = n


    notrun = ", ".join(f"{v} of {k}" for k, v in sorted(skipped.items()))
    lib.write("crypto/mldsa", [
        "Known answers, written by scripts/crypto_vectors.py from published",
        "files of test vectors: do not edit. A message, a context, a key or a",
        "signature in full is base64, every other field is hex, and - is the",
        "empty string.",
        "",
        "An output kept as its SHA3-256 is marked H(...). The set is 44, 65",
        "or 87. A private key marked sk' is ρ || K || s1 || s2, its expanded",
        "form without tr and t0, which the test computes and then checks",
        "against H(sk).",
    ], [
        lib.table("acvp_keygen", [
            "Set, case, ξ, H(pk), H(sk): ML-DSA.KeyGen_internal, every case of",
            f"ML-DSA-keyGen-FIPS204 (github.com/usnistgov/ACVP-Server at {acommit[:12]}).",
        ], keygen),
        lib.table("acvp_sign", [
            "Set, case, interface, sk', H(sk), rnd, context, message, H(sig):",
            "every case of ML-DSA-sigGen-FIPS204 but HashML-DSA's. ext is",
            "ML-DSA.Sign of the message in the context, int Sign_internal of",
            "the message as M', with no context, and mu Sign_internal from",
            "its step 6, the message field being μ; rnd is - where signing is",
            f"deterministic. Not run, for an interface not implemented: {notrun}",
            "cases, across this table and the next.",
        ], sign),
        lib.table("acvp_verify", [
            "Set, case, interface, 1 when the signature verifies and 0 when it",
            "does not, sk', H(sk), H(pk), context, message, signature: every case",
            "of ML-DSA-sigVer-FIPS204 but HashML-DSA's, as above. pk is the public key",
            "of sk; det is the deterministic signature of the message under sk,",
            "which every valid case's is.",
        ], verify),
        lib.table("wycheproof_sign", [
            "Set, case, result, ξ, H(pk), context, rnd, message, H(sig): every case",
            f"of mldsa_*_sign_seed_test.json (github.com/C2SP/wycheproof at {wcommit[:12]}),",
            "signed deterministically where rnd is -. The message is mu:μ, in hex,",
            "for a case given by μ alone, signed from Sign_internal's step 6.",
        ], wsign),
        lib.table("wycheproof_noseed", [
            "Set, case, result, sk, context, rnd, message, H(sig): every case of",
            "mldsa_*_sign_noseed_test.json, as above. sk is seed:ξ, the expanded key of",
            "the seed ξ; seed:ξ:I=XX,..., that key with byte I set to XX;",
            "len:N, a key of N bytes, which fails for its length alone and",
            "whose bytes are not kept; or the key in full.",
        ], wnoseed),
    ])
    for k, v in counts.items():
        print(f"{k}: {v}")
    print(f"not run: {notrun}")
