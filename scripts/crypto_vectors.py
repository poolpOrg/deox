#!/usr/bin/env python3
"""Writes the known-answer tables of the cipher packages' tests.

The tables are std/{chacha20,poly1305,chacha20poly1305,aes,aesgcm}/
vectors_test.dx. Nothing in them is typed by hand: every line is
converted from a published file of test vectors, and the header of each
table names the file it came from. Run it again to take a newer
Wycheproof, and from the root of the repository:

    python3 -I scripts/crypto_vectors.py WYCHEPROOF COMMIT OPENSSL XCRYPTO

    WYCHEPROOF  testvectors_v1/ of github.com/C2SP/wycheproof
                (chacha20_poly1305_test.json, xchacha20_poly1305_test.json,
                aes_gcm_test.json, aes_cbc_pkcs5_test.json)
    COMMIT      the commit of Wycheproof they are from, which the tables name
    OPENSSL     test/recipes/30-test_evp_data/ of github.com/openssl/openssl
                (evpciph_aes_common.txt)
    XCRYPTO     a directory holding, from golang.org/x/crypto,
                chacha20/chacha_test.go as x_chacha20_test.go,
                chacha20/vectors_test.go as x_chacha20_vectors_test.go and
                internal/poly1305/vectors_test.go as x_poly1305_vectors_test.go;
                from github.com/google/boringssl,
                crypto/poly1305/poly1305_tests.txt as boring_poly1305_tests.txt;
                and from github.com/RustCrypto/stream-ciphers,
                chacha20/tests/kats.rs as rust_chacha_kats.rs

The tables of the public-key packages, std/{curve25519,x25519,ed25519}/
vectors_test.dx, are written by the same script under another first
argument; scripts/pubkey_vectors.py holds that half and says what it
reads:

    python3 -I scripts/crypto_vectors.py pubkey WYCHEPROOF COMMIT MISC

and those of std/crypto/mlkem, from NIST's ACVP, Wycheproof and CCTV, by
scripts/pq_vectors.py:

    python3 -I scripts/crypto_vectors.py pq ACVP COMMIT WYCHEPROOF COMMIT CCTV COMMIT

and those of std/crypto/mldsa, from ACVP and Wycheproof, by
scripts/mldsa_vectors.py:

    python3 -I scripts/crypto_vectors.py mldsa ACVP COMMIT WYCHEPROOF COMMIT

and those of std/crypto/hpke, from RFC 9180's test vectors,
draft-ietf-hpke-pq's and Wycheproof, by scripts/hpke_vectors.py:

    python3 -I scripts/crypto_vectors.py hpke VECTORS COMMIT PQVECTORS PQCOMMIT WYCHEPROOF WYCOMMIT

and those of std/crypto/slhdsa, from ACVP, by scripts/slhdsa_vectors.py:

    python3 -I scripts/crypto_vectors.py slhdsa ACVP COMMIT

and those of std/crypto/x448 and std/crypto/ed448, from RFC 7748, RFC 8032
and Wycheproof, by scripts/c448_vectors.py:

    python3 -I scripts/crypto_vectors.py c448 WYCHEPROOF COMMIT RFCS

The NIST CAVP response files and the RFC 7539 appendix vectors are read
from the cryptography_vectors module (pip install cryptography-vectors), which
packages them unchanged.
"""
import json
import os
import re
import sys

try:
    import cryptography_vectors

    VECTORS = os.path.dirname(cryptography_vectors.__file__)
except ImportError:
    # Only the tables that read it need it; the pq half does not.
    VECTORS = None


def h(s):
    """A hex field of a table line; - stands for the empty string."""
    s = s.strip().lower()
    if not re.fullmatch(r"(?:[0-9a-f]{2})*", s):
        sys.exit(f"not hex: {s!r}")
    return s or "-"


def records(path, sep="="):
    """The records of a NAME = VALUE file: runs of such lines. Each is a
    dict that also holds, under '#', the [section] lines and the comment
    and Title lines in force where it starts."""
    out, cur, context = [], {}, {"section": {}, "title": "", "comment": ""}

    def flush():
        nonlocal cur
        if cur:
            out.append(cur)
        cur = {}

    for raw in open(path, encoding="utf-8"):
        line = raw.strip()
        if not line:
            flush()
            continue
        if line.startswith("#"):
            flush()
            context["comment"] = line
            continue
        m = re.fullmatch(r"\[(\w+)(?: = (\w+))?\]", line)
        if m:
            flush()
            if m.group(2) is None:
                context["section"] = {"mode": m.group(1)}
            else:
                context["section"] = dict(context["section"], **{m.group(1): m.group(2)})
            continue
        if line == "FAIL":
            cur["FAIL"] = ""
            continue
        name, _, value = line.partition(sep)
        name, value = name.strip(), value.strip()
        if name == "Title":
            flush()
            context["title"] = value
            context["comment"] = ""
            continue
        if not cur:
            cur["#"] = dict(context, section=dict(context["section"]))
        if name in cur:
            sys.exit(f"{path}: {name} twice in one record")
        cur[name] = value
    flush()
    return out


def go_string(expr):
    """The value of a Go expression that concatenates string literals."""
    parts = re.findall(r'"([^"]*)"', expr)
    return "".join(parts)


def go_structs(path, fields):
    """The struct literals of a Go table whose fields are strings, in
    order, as dicts; `fields` are the names to read."""
    src = open(path, encoding="utf-8").read()
    out = []
    for body in re.findall(r"\n\t\{\n(.*?)\n\t\},", src, re.S):
        body = re.sub(r"//[^\n]*", "", body)
        item = {}
        for m in re.finditer(r"(\w+):\s*((?:\"[^\"]*\"(?:\s*\+\s*)?)+)", body):
            item[m.group(1)] = go_string(m.group(2))
        extra = set(item) - set(fields)
        item["extra"] = sorted(extra)
        out.append(item)
    return out


def go_bytes(src, name):
    """The bytes of `name := []byte{0x.., ...}` in Go source, in hex."""
    m = re.search(name + r" := \[\]byte\{(.*?)\}", src, re.S)
    return "".join(re.findall(r"0x([0-9a-fA-F]{2})", m.group(1))).lower()


def table(name, doc, lines):
    out = [f"// {line}".rstrip() for line in doc] if doc else []
    out.append(f"let {name}: [{len(lines)}]string = [")
    out += [f'    "{line}",' for line in lines]
    out.append("]")
    return "\n".join(out) + "\n"


def write(package, header, tables):
    path = os.path.join("std", package, "vectors_test.dx")
    text = "\n".join(f"// {line}".rstrip() for line in header) + "\n\n" + "\n".join(tables)
    open(path, "w", encoding="utf-8").write(text)
    print(f"{path}: {len(text)} bytes")


GENERATED = [
    "Known answers, written by scripts/crypto_vectors.py from published",
    "files of test vectors: do not edit. Every field is hex, and - is the",
    "empty string.",
]


def wycheproof(path, aead):
    """The cases of a Wycheproof file, one per line, and its counts."""
    j = json.load(open(path, encoding="utf-8"))
    lines, counts = [], {}
    for group in j["testGroups"]:
        for t in group["tests"]:
            counts[t["result"]] = counts.get(t["result"], 0) + 1
            flags = ",".join(t["flags"]) or "-"
            fields = [str(t["tcId"]), t["result"], flags, h(t["key"]), h(t["iv"])]
            if aead:
                fields += [h(t["aad"]), h(t["msg"]), h(t["ct"]), h(t["tag"])]
            else:
                fields += [h(t["msg"]), h(t["ct"])]
            lines.append(" ".join(fields))
    assert len(lines) == j["numberOfTests"]
    summary = ", ".join(f"{n} {r}" for r, n in sorted(counts.items(), reverse=True))
    return lines, f"{len(lines)} cases: {summary}"


def main():
    if len(sys.argv) != 5:
        sys.exit(__doc__)
    wy, commit, ossl, xc = sys.argv[1:]
    if not re.fullmatch(r"[0-9a-f]{40}", commit):
        sys.exit("COMMIT is the 40 hex digits of the Wycheproof commit")
    at_commit = f"(github.com/C2SP/wycheproof at {commit[:12]})."
    evp = records(os.path.join(ossl, "evpciph_aes_common.txt"))

    # --- chacha20 ---------------------------------------------------
    stream = []
    for r in records(os.path.join(VECTORS, "ciphers/ChaCha20/rfc7539.txt")):
        stream.append(" ".join(["rfc7539", h(r["KEY"]), h(r["NONCE"]), r["INITIAL_BLOCK_COUNTER"],
                                h(r["PLAINTEXT"]), h(r["CIPHERTEXT"])]))
    kats = open(os.path.join(xc, "rust_chacha_kats.rs"), encoding="utf-8").read()
    kats = kats[kats.index("rfc8439#section-2.4.2"):]

    def rust_hex(name):
        m = re.search(r"const " + name + r': \[u8; \d+\] = hex!\(\s*"([^"]*)"', kats)
        return h("".join(m.group(1).split()))

    stream.insert(0, " ".join(["rfc8439", rust_hex("KEY"), rust_hex("IV"), "1", rust_hex("PLAINTEXT"),
                               rust_hex("CIPHERTEXT")]))
    xstream = []
    for v in go_structs(os.path.join(xc, "x_chacha20_vectors_test.go"), ["nonce", "key", "input", "output"]):
        if v["extra"]:
            sys.exit(f"x/crypto chacha20 vector with fields {v['extra']}")
        if len(v["input"]) > 2 * 600:
            continue
        line = " ".join([h(v["key"]), h(v["nonce"]), "0", h(v["input"]), h(v["output"])])
        if len(v["nonce"]) == 48:
            xstream.append(line)
        else:
            stream.append("xcrypto " + line)
    src = open(os.path.join(xc, "x_chacha20_test.go"), encoding="utf-8").read()
    src = src[src.index("func TestHChaCha20"):]
    hchacha = " ".join([go_bytes(src, "key"), go_bytes(src, "nonce"), go_bytes(src, "expected")])
    write("chacha20", GENERATED, [
        table("stream_vectors", [
            "ChaCha20: source, key, nonce, the number of the first block in",
            "decimal, input, output. The rfc8439 line is RFC 8439 §2.4.2, from",
            "chacha20/tests/kats.rs of RustCrypto's stream-ciphers; the rfc7539",
            "lines are RFC 7539 appendix A.2 (RFC 8439 has the same), from",
            "ciphers/ChaCha20/rfc7539.txt of the cryptography_vectors module; the",
            "xcrypto lines are from chacha20/vectors_test.go of",
            "golang.org/x/crypto, those of at most 600 bytes.",
        ], stream),
        table("xchacha_vectors", [
            "XChaCha20, in the same fields without the source: the vectors of",
            "libsodium and of draft-irtf-cfrg-xchacha-01 appendix A.2, from",
            "chacha20/vectors_test.go of golang.org/x/crypto.",
        ], xstream),
        table("hchacha_vectors", [
            "HChaCha20: key, nonce, subkey. draft-irtf-cfrg-xchacha §2.2.1,",
            "from TestHChaCha20 of golang.org/x/crypto.",
        ], [hchacha]),
    ])

    # --- poly1305 ---------------------------------------------------
    def text(v):
        return v[1:-1].encode().hex() if v.startswith('"') else v

    rfc, long = [], []
    for r in records(os.path.join(xc, "boring_poly1305_tests.txt")):
        line = " ".join([h(r["Key"]), h(text(r["Input"])), h(r["MAC"])])
        if "Length" in r["#"]["comment"]:
            long.append(line)
        else:
            rfc.append(line)
    rfc += long[:3]
    edge = []
    for v in go_structs(os.path.join(xc, "x_poly1305_vectors_test.go"), ["key", "tag", "in"]):
        if v["extra"]:
            continue  # the ones that preset the state, which no API here can
        edge.append(" ".join([h(v["key"]), h(v["in"]), h(v["tag"])]))
        if len(edge) == 28:
            break
    write("poly1305", GENERATED, [
        table("rfc_vectors", [
            "Key, message, tag: RFC 8439 §2.5.2 and appendix A.3, the regression",
            "tests for two carry bugs of OpenSSL, and three messages of 2048 bytes",
            "and up, from crypto/poly1305/poly1305_tests.txt of BoringSSL.",
        ], rfc),
        table("edge_vectors", [
            "Key, message, tag: the first 28 vectors of",
            "internal/poly1305/vectors_test.go of golang.org/x/crypto. They start",
            "with its edge cases, where the accumulator sits at and around the",
            "modulus 2^130 - 5 and its multiples; then come its smoke tests and",
            "some of its random messages.",
        ], edge),
    ])

    # --- chacha20poly1305 -------------------------------------------
    plain, plain_summary = wycheproof(os.path.join(wy, "chacha20_poly1305_test.json"), True)
    x, x_summary = wycheproof(os.path.join(wy, "xchacha20_poly1305_test.json"), True)
    boring = []
    for r in records(os.path.join(VECTORS, "ciphers/ChaCha20Poly1305/boringssl.txt")):
        boring.append(" ".join(h(text(r[k])) for k in ("KEY", "NONCE", "AD", "IN", "CT", "TAG")))
    wy_fields = "Number, result, flags, key, nonce, aad, plaintext, ciphertext, tag."
    write("chacha20poly1305", GENERATED, [
        table("wycheproof", [
            "Project Wycheproof, testvectors_v1/chacha20_poly1305_test.json, every",
            f"case. {plain_summary}",
            at_commit,
            wy_fields,
        ], plain),
        table("wycheproof_x", [
            "Project Wycheproof, testvectors_v1/xchacha20_poly1305_test.json, every",
            f"case. {x_summary}",
            at_commit,
            wy_fields,
        ], x),
        table("boringssl", [
            "Key, nonce, aad, plaintext, ciphertext, tag: BoringSSL's vectors,",
            "which start with RFC 7539 §2.8.2 and the padding of each part, from",
            "ciphers/ChaCha20Poly1305/boringssl.txt of the cryptography_vectors",
            "module.",
        ], boring),
    ])

    # --- aes --------------------------------------------------------
    def evp_rows(mode, titles, keys):
        rows = []
        for r in evp:
            c = r.get("Cipher", "").upper()
            if not re.fullmatch(r"AES-(128|192|256)-" + mode, c):
                continue
            if r["#"]["title"] not in titles:
                continue
            rows.append(" ".join(h(r[k]) for k in keys))
        return rows

    fips = evp_rows("ECB", ["AES (from FIPS-197 test vectors)"], ("Key", "Plaintext", "Ciphertext"))
    sp_ecb = evp_rows("ECB", ["AES tests from NIST document SP800-38A"], ("Key", "Plaintext", "Ciphertext"))
    sp_cbc = evp_rows("CBC", ["AES tests from NIST document SP800-38A"], ("Key", "IV", "Plaintext", "Ciphertext"))
    ctr = evp_rows("CTR", ["AES tests from NIST document SP800-38A", "AES Counter test vectors from RFC3686"],
                   ("Key", "IV", "Plaintext", "Ciphertext"))
    kat = []
    for kind, every in (("GFSbox", 1), ("KeySbox", 1), ("VarKey", 8), ("VarTxt", 8)):
        for bits in (128, 192, 256):
            rs = [r for r in records(os.path.join(VECTORS, f"ciphers/AES/ECB/ECB{kind}{bits}.rsp"))
                  if r["#"]["section"].get("mode") == "ENCRYPT"]
            for r in rs[::every]:
                kat.append(" ".join([h(r["KEY"]), h(r["PLAINTEXT"]), h(r["CIPHERTEXT"])]))
    mmt = []
    for bits in (128, 192, 256):
        for r in records(os.path.join(VECTORS, f"ciphers/AES/CBC/CBCMMT{bits}.rsp")):
            mmt.append(" ".join([h(r["KEY"]), h(r["IV"]), h(r["PLAINTEXT"]), h(r["CIPHERTEXT"])]))
    cbc, cbc_summary = wycheproof(os.path.join(wy, "aes_cbc_pkcs5_test.json"), False)
    write("aes", GENERATED, [
        table("fips197", [
            "Key, plaintext block, ciphertext block: FIPS 197 appendix C, from",
            "test/recipes/30-test_evp_data/evpciph_aes_common.txt of OpenSSL.",
        ], fips),
        table("sp800_38a_blocks", [
            "The same for the blocks of NIST SP 800-38A appendix F.1 (ECB), from",
            "the same file.",
        ], sp_ecb),
        table("cavp_blocks", [
            "The same from the known-answer tests of NIST's AES validation suite",
            "(AESAVS): all of GFSbox and KeySbox and every eighth of VarKey and",
            "VarTxt, for the three key sizes, from ciphers/AES/ECB/*.rsp of the",
            "cryptography_vectors module.",
        ], kat),
        table("ctr_vectors", [
            "CTR: key, counter block, plaintext, ciphertext. NIST SP 800-38A",
            "appendix F.5 and RFC 3686, from OpenSSL's evpciph_aes_common.txt.",
        ], ctr),
        table("sp800_38a_cbc", [
            "CBC without padding: key, IV, plaintext, ciphertext, a block or more.",
            "NIST SP 800-38A appendix F.2, from OpenSSL's evpciph_aes_common.txt.",
        ], sp_cbc),
        table("cavp_cbc", [
            "The same from the multi-block message tests of AESAVS, one to ten",
            "blocks, encryption and decryption, from ciphers/AES/CBC/CBCMMT*.rsp of",
            "the cryptography_vectors module.",
        ], mmt),
        table("wycheproof_cbc", [
            "CBC with PKCS#7 padding: Project Wycheproof,",
            f"testvectors_v1/aes_cbc_pkcs5_test.json, every case. {cbc_summary}",
            at_commit,
            "Number, result, flags, key, IV, plaintext, ciphertext.",
        ], cbc),
    ])

    # --- aesgcm -----------------------------------------------------
    gcm, gcm_summary = wycheproof(os.path.join(wy, "aes_gcm_test.json"), True)
    spec = []
    for r in evp:
        # OpenSSL follows three of them with a copy whose tag is wrong,
        # which carries a Result line.
        if "gcm-spec.pdf" in r["#"]["comment"] and r.get("Cipher", "").endswith("-gcm") and "Result" not in r:
            spec.append(" ".join(h(r[k]) for k in ("Key", "IV", "AAD", "Plaintext", "Ciphertext", "Tag")))
    assert len(spec) == 18
    cavp = []
    for bits in (128, 192, 256):
        for name in ("gcmEncryptExtIV", "gcmDecrypt"):
            seen = {}
            for r in records(os.path.join(VECTORS, f"ciphers/AES/GCM/{name}{bits}.rsp")):
                s = r["#"]["section"]
                if s["IVlen"] != "96" or s["Taglen"] != "128":
                    continue
                group = (s["PTlen"], s["AADlen"])
                seen[group] = seen.get(group, 0) + 1
                if seen[group] > 2:
                    continue
                pt = "FAIL" if "FAIL" in r else h(r["PT"])
                cavp.append(" ".join([h(r["Key"]), h(r["IV"]), h(r["AAD"]), pt, h(r["CT"]), h(r["Tag"])]))
    write("aesgcm", GENERATED, [
        table("wycheproof", [
            "Project Wycheproof, testvectors_v1/aes_gcm_test.json, every case.",
            f"{gcm_summary}",
            at_commit,
            "Number, result, flags, key, nonce, aad, plaintext, ciphertext, tag.",
        ], gcm),
        table("gcm_spec", [
            "Key, nonce, aad, plaintext, ciphertext, tag: the test cases of",
            "McGrew and Viega's GCM specification, 1 to 18 in its order, from",
            "test/recipes/30-test_evp_data/evpciph_aes_common.txt of OpenSSL.",
        ], spec),
        table("cavp", [
            "The same from NIST's GCM validation suite (GCMVS), where the",
            "plaintext FAIL marks a message that must not open: the first two",
            "of each group with a 96-bit IV and a 128-bit tag, for the three key",
            "sizes, from ciphers/AES/GCM/gcmEncryptExtIV*.rsp and gcmDecrypt*.rsp",
            "of the cryptography_vectors module.",
        ], cavp),
    ])


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] in ("pubkey", "pq", "mldsa", "hpke", "slhdsa", "c448"):
        import importlib.util

        half = {"pubkey": "pubkey_vectors", "pq": "pq_vectors", "mldsa": "mldsa_vectors", "hpke": "hpke_vectors", "slhdsa": "slhdsa_vectors", "c448": "c448_vectors"}[sys.argv[1]]
        spec = importlib.util.spec_from_file_location(
            half, os.path.join(os.path.dirname(os.path.abspath(__file__)), half + ".py"))
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        mod.main(sys.argv[2:], sys.modules[__name__])
    else:
        main()
