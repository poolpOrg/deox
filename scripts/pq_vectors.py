"""The post-quantum half of scripts/crypto_vectors.py: the known-answer
tables of std/crypto/mlkem/vectors_test.dx.

    python3 -I scripts/crypto_vectors.py pq ACVP ACVPCOMMIT WYCHEPROOF WYCOMMIT CCTV CCTVCOMMIT

    ACVP        gen-val/json-files/ of github.com/usnistgov/ACVP-Server
                (ML-KEM-keyGen-FIPS203/internalProjection.json and
                ML-KEM-encapDecap-FIPS203/internalProjection.json)
    WYCHEPROOF  testvectors_v1/ of github.com/C2SP/wycheproof
                (mlkem_{512,768,1024}_keygen_seed_test.json, _encaps_test.json,
                _test.json and _semi_expanded_decaps_test.json)
    CCTV        ML-KEM/ of github.com/C2SP/CCTV (modulus/ML-KEM-*.txt.gz and
                strcmp/ML-KEM-*.txt)

and each COMMIT is the commit those are from, which the tables name.

Every case of those files is a line of a table, but the files are some
ten megabytes and most of it is keys and ciphertexts that the package
computes itself: an output is kept as its SHA3-256, and an input that
is the output of another case (the encapsulation key of a seed, a
ciphertext that is the encapsulation of a message) is kept as what it
is computed from. The tables say which, field by field.

CCTV's unluckysample/ vectors and its accumulated pq-crystals hashes are
not used: they were made for the draft of FIPS 203, whose key generation
hashes d alone, and the final standard appends the rank to it (FIPS 203
Algorithm 13, step 1). Wycheproof's seeds whose matrix needs many
rejections, and Go's accumulated vectors (mlkem_test.dx), stand in for
them. strcmp/ and modulus/ start from an expanded decapsulation key
and from encapsulation keys, where key generation is not reached, and
hold for the final standard too.
"""
import gzip
import hashlib
import json
import os
import sys

SETS = {"ML-KEM-512": "512", "ML-KEM-768": "768", "ML-KEM-1024": "1024"}
Q = 3329


def H(hexstr):
    return hashlib.sha3_256(bytes.fromhex(hexstr)).hexdigest()


def decode12(b):
    c = []
    for i in range(0, len(b), 3):
        x, y, z = b[i], b[i + 1], b[i + 2]
        c += [x | ((y & 15) << 8), (y >> 4) | (z << 4)]
    return c


def tests(path):
    d = json.load(open(path, encoding="utf-8"))
    for g in d["testGroups"]:
        for t in g["tests"]:
            yield g, t


def main(args, lib):
    if len(args) != 6:
        sys.exit(__doc__)
    acvp, acommit, wy, wcommit, cctv, ccommit = args
    h = lib.h

    # --- ACVP ---------------------------------------------------------
    keygen = []
    for g, t in tests(os.path.join(acvp, "ML-KEM-keyGen-FIPS203", "internalProjection.json")):
        keygen.append(f"{SETS[g['parameterSet']]} {t['tcId']} {h(t['d'])} {h(t['z'])} {H(t['ek'])} {H(t['dk'])}")
    encaps, decaps, ekcheck, dkcheck = [], [], [], []
    for g, t in tests(os.path.join(acvp, "ML-KEM-encapDecap-FIPS203", "internalProjection.json")):
        s, f = SETS[g["parameterSet"]], g["function"]
        if f == "encapsulation":
            encaps.append(f"{s} {t['tcId']} {h(t['ek'])} {h(t['m'])} {H(t['c'])} {h(t['k'])}")
        elif f == "decapsulation":
            # The expanded key holds the encapsulation key.
            assert t["ek"].lower() in t["dk"].lower()
            decaps.append(f"{s} {t['tcId']} {h(t['dk'])} {h(t['c'])} {h(t['k'])}")
        elif f == "encapsulationKeyCheck":
            ekcheck.append(f"{s} {t['tcId']} {int(t['testPassed'])} {h(t['ek'])}")
        elif f == "decapsulationKeyCheck":
            dkcheck.append(f"{s} {t['tcId']} {int(t['testPassed'])} {h(t['dk'])}")
        else:
            sys.exit(f"ACVP: a function this script does not know: {f}")

    # --- Wycheproof -----------------------------------------------------
    wkeygen, wencaps, wdecaps, wexpanded = [], [], [], []
    counts = {}
    for s in ("512", "768", "1024"):
        k = {"512": 2, "768": 3, "1024": 4}[s]
        # A seed of the keygen file is named by its case there, #N; one
        # that only the decapsulation file has is written out.
        seeds, ref = {}, {}
        for g, t in tests(os.path.join(wy, f"mlkem_{s}_keygen_seed_test.json")):
            assert t["result"] == "valid"
            seeds[t["ek"].lower()] = t["seed"].lower()
            ref[t["seed"].lower()] = f"#{t['tcId']}"
            wkeygen.append(f"{s} {t['tcId']} {h(t['seed'])} {H(t['ek'])} {H(t['dk'])}")
        counts[f"keygen {s}"] = len(seeds)
        for g, t in tests(os.path.join(wy, f"mlkem_{s}_test.json")):
            if "ek" in t and len(t["seed"]) == 128:
                seeds.setdefault(t["ek"].lower(), t["seed"].lower())
        sref = lambda seed: ref.get(seed, seed)
        # The encapsulation key of a case: of a seed above; of a seed,
        # with the coefficients a bitmap marks raised by q, so that they
        # are not reduced; its length alone, where that is what is wrong
        # with it; or in full.
        n = 0
        enc_of, by_ek = {}, {}
        for g, t in tests(os.path.join(wy, f"mlkem_{s}_encaps_test.json")):
            ek = t["ek"].lower()
            want = 384 * k + 32
            if ek in seeds:
                form = "seed:" + sref(seeds[ek])
            elif len(ek) // 2 != want:
                assert t["result"] == "invalid"
                form = f"len:{len(ek) // 2}"
            else:
                b = bytes.fromhex(ek)
                c = decode12(b[:-32])
                red = [x % Q for x in c]
                enc = bytearray()
                for i in range(0, len(red), 2):
                    enc += bytes([red[i] & 255, (red[i] >> 8) | ((red[i + 1] << 4) & 255), red[i + 1] >> 4])
                base = (bytes(enc) + b[-32:]).hex()
                if base in seeds and base != ek:
                    bits = bytearray(len(c) // 8)
                    for i, x in enumerate(c):
                        if x >= Q:
                            bits[i // 8] |= 1 << (i % 8)
                    form = f"bump:{sref(seeds[base])}:{bits.hex()}"
                else:
                    form = ek
            if t["result"] == "valid":
                enc_of[(ek, t["c"].lower())] = t["m"].lower()
                by_ek.setdefault(ek, []).append((bytes.fromhex(t["c"]), t["m"].lower()))
            wencaps.append(f"{s} {t['tcId']} {t['result']} {form} {h(t['m'])} {H(t['c']) if t['c'] else '-'} {h(t['K'])}")
            n += 1
        counts[f"encaps {s}"] = n
        # The ciphertext of a decapsulation: the encapsulation of a
        # message under the seed's key, where a case above is that; its
        # length alone where the case is about the length, of the
        # ciphertext or of the seed; or in full.
        n = 0
        for g, t in tests(os.path.join(wy, f"mlkem_{s}_test.json")):
            seed, c, ek = t["seed"].lower(), t["c"].lower(), t.get("ek", "").lower()
            want = 32 * ((11 if k == 4 else 10) * k + (5 if k == 4 else 4))
            near = None
            if len(seed) == 128 and len(c) // 2 == want:
                cb = bytes.fromhex(c)
                for x, m in by_ek.get(ek, []):
                    d = [i for i in range(want) if x[i] != cb[i]]
                    if len(d) == 1:
                        near = f"mod:{m}:{d[0]}:{x[d[0]] ^ cb[d[0]]:02x}"
            if (ek, c) in enc_of and len(seed) == 128:
                form = "enc:" + enc_of[(ek, c)]
            elif near:
                form = near
            elif len(c) // 2 != want or len(seed) != 128:
                assert t["result"] == "invalid"
                form = f"len:{len(c) // 2}"
            else:
                form = c
            sd = sref(seed) if len(seed) == 128 else h(seed)
            wdecaps.append(f"{s} {t['tcId']} {t['result']} {sd} {form} {h(t['K'])}")
            n += 1
        counts[f"decaps {s}"] = n
        n = 0
        for g, t in tests(os.path.join(wy, f"mlkem_{s}_semi_expanded_decaps_test.json")):
            wexpanded.append(f"{s} {t['tcId']} {t['result']} {h(t['dk'])} {h(t['c'])} {h(t.get('K', ''))}")
            n += 1
        counts[f"expanded {s}"] = n

    # --- CCTV -----------------------------------------------------------
    def kv(path):
        out = {}
        for line in open(path, encoding="utf-8"):
            if "=" in line:
                a, b = line.split("=", 1)
                out[a.strip()] = b.strip()
        return out

    strcmp, modulus = [], []
    for s in ("512", "768", "1024"):
        r = kv(os.path.join(cctv, "strcmp", f"ML-KEM-{s}.txt"))
        strcmp.append(f"{s} {h(r['dk'])} {h(r['c'])} {h(r['K'])}")
        keys = gzip.open(os.path.join(cctv, "modulus", f"ML-KEM-{s}.txt.gz"), "rt").read().split()
        cs = [decode12(bytes.fromhex(x)[:-32]) for x in keys]
        rho = {x[-64:] for x in keys}
        assert len(rho) == 1
        # Each key is one key but for one coefficient, of q or more.
        base = [max(set(col), key=col.count) for col in zip(*cs)]
        diffs = []
        for c in cs:
            d = [(i, x) for i, (x, y) in enumerate(zip(c, base)) if x != y]
            assert len(d) == 1 and d[0][1] >= Q
            diffs.append(f"{d[0][0]}={d[0][1]}")
        enc = bytearray()
        for i in range(0, len(base), 2):
            enc += bytes([base[i] & 255, (base[i] >> 8) | ((base[i + 1] << 4) & 255), base[i + 1] >> 4])
        modulus.append(f"{s} {(bytes(enc)).hex()}{rho.pop()} {','.join(diffs)}")

    lib.write("crypto/mlkem", lib.GENERATED + [
        "",
        "An output kept as its SHA3-256 is marked H(...). The set is 512, 768",
        "or 1024.",
    ], [
        lib.table("acvp_keygen", [
            "Set, case, d, z, H(ek), H(dk): ML-KEM.KeyGen_internal, every case of",
            f"ML-KEM-keyGen-FIPS203 (github.com/usnistgov/ACVP-Server at {acommit[:12]}).",
        ], keygen),
        lib.table("acvp_encaps", [
            "Set, case, ek, m, H(c), K: ML-KEM.Encaps_internal, every case of the",
            "encapsulation groups of ML-KEM-encapDecap-FIPS203.",
        ], encaps),
        lib.table("acvp_decaps", [
            "Set, case, dk in its expanded form, c, K: ML-KEM.Decaps_internal, every",
            "case of the decapsulation groups.",
        ], decaps),
        lib.table("acvp_ek_check", [
            "Set, case, 1 when the key passes the check of FIPS 203 §7.2 and 0",
            "when it fails, ek: every case of the encapsulationKeyCheck groups.",
        ], ekcheck),
        lib.table("acvp_dk_check", [
            "Set, case, 1 when the key passes the check of §7.3, dk: every case",
            "of the decapsulationKeyCheck groups.",
        ], dkcheck),
        lib.table("wycheproof_keygen", [
            "Set, case, seed d || z, H(ek), H(dk): every case of",
            f"mlkem_*_keygen_seed_test.json (github.com/C2SP/wycheproof at {wcommit[:12]}).",
        ], wkeygen),
        lib.table("wycheproof_encaps", [
            "Set, case, result, ek, m, H(c), K: every case of mlkem_*_encaps_test.json.",
            "ek is seed:S, the encapsulation key of the seed S, which is #N for",
            "the seed of case N of wycheproof_keygen and otherwise in hex, taken",
            "from mlkem_*_test.json; bump:S:B, that key",
            "with q added to each coefficient whose bit is set in B, little-endian,",
            "so that they are not reduced; len:N, a key of N bytes, which fails for",
            "its length alone and whose bytes are not kept; or the key in full.",
        ], wencaps),
        lib.table("wycheproof_decaps", [
            "Set, case, result, seed, c, K: every case of mlkem_*_test.json, the",
            "ciphertext decapsulated by the key of the seed, which is #N as in",
            "wycheproof_encaps. c is enc:M, the encapsulation of the message M",
            "under that key; mod:M:I:X, that ciphertext with byte I xored by X;",
            "len:N, a ciphertext",
            "of N bytes, which fails for its length or for that of the seed and",
            "whose bytes are not kept; or the ciphertext in full.",
        ], wdecaps),
        lib.table("wycheproof_expanded", [
            "Set, case, result, dk in its expanded form, c, K: every case of",
            "mlkem_*_semi_expanded_decaps_test.json.",
        ], wexpanded),
        lib.table("cctv_strcmp", [
            "Set, dk, c, K: a ciphertext that a comparison stopping at a zero byte",
            f"would accept, from strcmp/ of github.com/C2SP/CCTV/ML-KEM at {ccommit[:12]}.",
        ], strcmp),
        lib.table("cctv_modulus", [
            "Set, ek, and the encapsulation keys of modulus/ that each fail the",
            "check of §7.2: ek with the coefficient I set to V, as I=V, for every V",
            "from q to 4095 at some place and every place at some V.",
        ], modulus),
    ])
    for k, v in counts.items():
        print(f"{k}: {v}")
