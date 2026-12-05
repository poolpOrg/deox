"""The SLH-DSA half of scripts/crypto_vectors.py: the known-answer tables
of std/crypto/slhdsa/vectors_test.dx.

    python3 -I scripts/crypto_vectors.py slhdsa ACVP ACVPCOMMIT

    ACVP        gen-val/json-files/ of github.com/usnistgov/ACVP-Server
                (SLH-DSA-keyGen-FIPS205, SLH-DSA-sigGen-FIPS205 and
                SLH-DSA-sigVer-FIPS205, each internalProjection.json)

and ACVPCOMMIT is the commit those are from, which the tables name.

The files are 69 MB, nearly all of it signatures, and a test build
takes most of a second to sign with a fast set and seconds with a small
one, under std's tests twice in CI. So the tables keep a sample, of
which their comments count what is left out:

- keyGen: every case of the fast sets, and the first of each 128s set.
- sigGen: of each fast set, the case with the shortest message of each
  interface and form of signing, deterministic or hedged; HashSLH-DSA
  is not implemented. A signature made is kept as its SHA3-256. The
  small sets are signed by the package's own round trips.
- sigVer: of each fast set and interface, the first valid case and the
  first changed one whose change is the next of the six from one set
  and interface to the next. A signature to verify is made again by the
  test, from its key, its message and its randomness, and kept as the
  bytes that differ from that, with its SHA3-256 to check what the test
  rebuilt. The script makes the same signature with the plain FIPS 205
  below, which it first checks against ACVP's signature of one sigGen
  case of every set.
- Where sigVer changes the message, the signature is that of a message
  the file does not give, and is kept in full for the first such case
  of each interface of the 128f sets, besides the above.
"""
import base64
import hashlib
import hmac
import json
import os
import sys

# n, h, d, h', a, k, m, and the hash of the SHA2 sets' H, T and messages.
PARAMS = {
    "128s": (16, 63, 7, 9, 12, 14, 30),
    "128f": (16, 66, 22, 3, 6, 33, 34),
    "192s": (24, 63, 7, 9, 14, 17, 39),
    "192f": (24, 66, 22, 3, 8, 33, 42),
    "256s": (32, 64, 8, 8, 14, 22, 47),
    "256f": (32, 68, 17, 4, 9, 35, 49),
}
# The names of the package's Set, by ACVP's.
SETS = {}
for size in PARAMS:
    SETS[f"SLH-DSA-SHA2-{size}"] = f"Sha2_{size}"
    SETS[f"SLH-DSA-SHAKE-{size}"] = f"Shake{size}"

WOTS_HASH, WOTS_PK, TREE, FORS_TREE, FORS_ROOTS, WOTS_PRF, FORS_PRF = range(7)


class Adrs:
    def __init__(self):
        self.b = bytearray(32)

    def copy(self):
        a = Adrs()
        a.b[:] = self.b
        return a

    def word(self, at, v):
        self.b[at:at + 4] = v.to_bytes(4, "big")

    def layer(self, v):
        self.word(0, v)

    def tree(self, v):
        self.b[4:16] = v.to_bytes(12, "big")

    def kind(self, v):
        self.word(16, v)
        self.b[20:32] = bytes(12)

    def keypair(self, v):
        self.word(20, v)

    def chain(self, v):
        self.word(24, v)

    height = chain

    def hash_at(self, v):
        self.word(28, v)

    index = hash_at

    def get_keypair(self):
        return int.from_bytes(self.b[20:24], "big")

    def get_index(self):
        return int.from_bytes(self.b[28:32], "big")

    def compressed(self):
        return bytes(self.b[3:4] + self.b[8:16] + self.b[19:20] + self.b[20:32])


class Slh:
    """FIPS 205, plainly, for one set and one key: what the tables'
    changed signatures are changed from."""

    def __init__(self, name, sk_seed, sk_prf, pk_seed):
        size = name.split("-")[-1]
        self.shake = "SHAKE" in name
        self.n, self.h, self.d, self.hp, self.a, self.k, self.m = PARAMS[size]
        self.big = not self.shake and self.n > 16
        self.len = 2 * self.n + 3
        self.sk_seed, self.sk_prf, self.pk_seed = sk_seed, sk_prf, pk_seed
        a = Adrs()
        a.layer(self.d - 1)
        self.pk_root = self.xmss_node(0, self.hp, a)

    def _sha(self, big, adrs, m):
        if big:
            return hashlib.sha512(self.pk_seed + bytes(128 - self.n) + adrs.compressed() + m).digest()[:self.n]
        return hashlib.sha256(self.pk_seed + bytes(64 - self.n) + adrs.compressed() + m).digest()[:self.n]

    def thash(self, adrs, m):
        if self.shake:
            return hashlib.shake_256(self.pk_seed + bytes(adrs.b) + m).digest(self.n)
        return self._sha(self.big and len(m) > self.n, adrs, m)

    def prf(self, adrs):
        if self.shake:
            return hashlib.shake_256(self.pk_seed + bytes(adrs.b) + self.sk_seed).digest(self.n)
        return self._sha(False, adrs, self.sk_seed)

    def prf_msg(self, opt, m):
        if self.shake:
            return hashlib.shake_256(self.sk_prf + opt + m).digest(self.n)
        return hmac.new(self.sk_prf, opt + m, hashlib.sha512 if self.big else hashlib.sha256).digest()[:self.n]

    def h_msg(self, r, m):
        if self.shake:
            return hashlib.shake_256(r + self.pk_seed + self.pk_root + m).digest(self.m)
        hf = hashlib.sha512 if self.big else hashlib.sha256
        seed = r + self.pk_seed + hf(r + self.pk_seed + self.pk_root + m).digest()
        out, c = b"", 0
        while len(out) < self.m:
            out += hf(seed + c.to_bytes(4, "big")).digest()
            c += 1
        return out[:self.m]

    @staticmethod
    def base_2b(x, b, out_len):
        i, bits, total, out = 0, 0, 0, []
        for _ in range(out_len):
            while bits < b:
                total = (total << 8) + x[i]
                i += 1
                bits += 8
            bits -= b
            out.append((total >> bits) & ((1 << b) - 1))
        return out

    def chain(self, x, i, s, adrs):
        for j in range(i, i + s):
            adrs.hash_at(j)
            x = self.thash(adrs, x)
        return x

    def digits(self, m):
        msg = self.base_2b(m, 4, 2 * self.n)
        csum = sum(15 - v for v in msg) << 4
        return msg + self.base_2b(csum.to_bytes(2, "big"), 4, 3)

    def wots_pk(self, adrs):
        sk_adrs = adrs.copy()
        sk_adrs.kind(WOTS_PRF)
        sk_adrs.keypair(adrs.get_keypair())
        tmp = b""
        for i in range(self.len):
            sk_adrs.chain(i)
            adrs.chain(i)
            tmp += self.chain(self.prf(sk_adrs), 0, 15, adrs)
        pk_adrs = adrs.copy()
        pk_adrs.kind(WOTS_PK)
        pk_adrs.keypair(adrs.get_keypair())
        return self.thash(pk_adrs, tmp)

    def wots_sign(self, m, adrs):
        sk_adrs = adrs.copy()
        sk_adrs.kind(WOTS_PRF)
        sk_adrs.keypair(adrs.get_keypair())
        sig = b""
        for i, v in enumerate(self.digits(m)):
            sk_adrs.chain(i)
            adrs.chain(i)
            sig += self.chain(self.prf(sk_adrs), 0, v, adrs)
        return sig

    def wots_pk_from_sig(self, sig, m, adrs):
        n, tmp = self.n, b""
        for i, v in enumerate(self.digits(m)):
            adrs.chain(i)
            tmp += self.chain(sig[i * n:(i + 1) * n], v, 15 - v, adrs)
        pk_adrs = adrs.copy()
        pk_adrs.kind(WOTS_PK)
        pk_adrs.keypair(adrs.get_keypair())
        return self.thash(pk_adrs, tmp)

    def xmss_node(self, i, z, adrs):
        if z == 0:
            adrs.kind(WOTS_HASH)
            adrs.keypair(i)
            return self.wots_pk(adrs)
        left = self.xmss_node(2 * i, z - 1, adrs)
        right = self.xmss_node(2 * i + 1, z - 1, adrs)
        adrs.kind(TREE)
        adrs.height(z)
        adrs.index(i)
        return self.thash(adrs, left + right)

    def xmss_sign(self, m, idx, adrs):
        auth = b"".join(self.xmss_node((idx >> j) ^ 1, j, adrs) for j in range(self.hp))
        adrs.kind(WOTS_HASH)
        adrs.keypair(idx)
        return self.wots_sign(m, adrs) + auth

    def xmss_pk_from_sig(self, idx, sig, m, adrs):
        n = self.n
        adrs.kind(WOTS_HASH)
        adrs.keypair(idx)
        node = self.wots_pk_from_sig(sig[:self.len * n], m, adrs)
        auth = sig[self.len * n:]
        adrs.kind(TREE)
        adrs.index(idx)
        for k in range(self.hp):
            adrs.height(k + 1)
            a = auth[k * n:(k + 1) * n]
            if (idx >> k) & 1 == 0:
                adrs.index(adrs.get_index() // 2)
                node = self.thash(adrs, node + a)
            else:
                adrs.index((adrs.get_index() - 1) // 2)
                node = self.thash(adrs, a + node)
        return node

    def ht_sign(self, m, idx_tree, idx_leaf):
        adrs = Adrs()
        adrs.tree(idx_tree)
        s = self.xmss_sign(m, idx_leaf, adrs)
        sig = s
        root = self.xmss_pk_from_sig(idx_leaf, s, m, adrs)
        for j in range(1, self.d):
            idx_leaf = idx_tree & ((1 << self.hp) - 1)
            idx_tree >>= self.hp
            adrs.layer(j)
            adrs.tree(idx_tree)
            s = self.xmss_sign(root, idx_leaf, adrs)
            sig += s
            if j < self.d - 1:
                root = self.xmss_pk_from_sig(idx_leaf, s, root, adrs)
        return sig

    def fors_sk(self, adrs, idx):
        sk_adrs = adrs.copy()
        sk_adrs.kind(FORS_PRF)
        sk_adrs.keypair(adrs.get_keypair())
        sk_adrs.index(idx)
        return self.prf(sk_adrs)

    def fors_node(self, i, z, adrs):
        if z == 0:
            sk = self.fors_sk(adrs, i)
            adrs.height(0)
            adrs.index(i)
            return self.thash(adrs, sk)
        left = self.fors_node(2 * i, z - 1, adrs)
        right = self.fors_node(2 * i + 1, z - 1, adrs)
        adrs.height(z)
        adrs.index(i)
        return self.thash(adrs, left + right)

    def fors_sign(self, md, adrs):
        a, sig = self.a, b""
        for i, v in enumerate(self.base_2b(md, a, self.k)):
            sig += self.fors_sk(adrs, (i << a) + v)
            for j in range(a):
                sig += self.fors_node((i << (a - j)) + ((v >> j) ^ 1), j, adrs)
        return sig

    def fors_pk_from_sig(self, sig, md, adrs):
        n, a, roots = self.n, self.a, b""
        for i, v in enumerate(self.base_2b(md, a, self.k)):
            part = sig[i * (a + 1) * n:(i + 1) * (a + 1) * n]
            adrs.height(0)
            adrs.index((i << a) + v)
            node = self.thash(adrs, part[:n])
            for j in range(a):
                adrs.height(j + 1)
                auth = part[(j + 1) * n:(j + 2) * n]
                if (v >> j) & 1 == 0:
                    adrs.index(adrs.get_index() // 2)
                    node = self.thash(adrs, node + auth)
                else:
                    adrs.index((adrs.get_index() - 1) // 2)
                    node = self.thash(adrs, auth + node)
            roots += node
        pk_adrs = adrs.copy()
        pk_adrs.kind(FORS_ROOTS)
        pk_adrs.keypair(adrs.get_keypair())
        return self.thash(pk_adrs, roots)

    def sign_internal(self, m, addrnd):
        r = self.prf_msg(addrnd or self.pk_seed, m)
        digest = self.h_msg(r, m)
        ka = (self.k * self.a + 7) // 8
        tb = (self.h - self.h // self.d + 7) // 8
        lb = (self.h // self.d + 7) // 8
        md = digest[:ka]
        idx_tree = int.from_bytes(digest[ka:ka + tb], "big") & ((1 << (self.h - self.h // self.d)) - 1)
        idx_leaf = int.from_bytes(digest[ka + tb:ka + tb + lb], "big") & ((1 << (self.h // self.d)) - 1)
        adrs = Adrs()
        adrs.tree(idx_tree)
        adrs.kind(FORS_TREE)
        adrs.keypair(idx_leaf)
        fors = self.fors_sign(md, adrs)
        pk_fors = self.fors_pk_from_sig(fors, md, adrs)
        return r + fors + self.ht_sign(pk_fors, idx_tree, idx_leaf)


def key(name, sk):
    """The FIPS 205 of a private key of ACVP's."""
    n = PARAMS[name.split("-")[-1]][0]
    b = bytes.fromhex(sk)
    slh = Slh(name, b[:n], b[n:2 * n], b[2 * n:3 * n])
    assert slh.pk_root == b[3 * n:], f"{name}: the key's root"
    return slh


def framed(t, interface):
    """M' of a case: the message as it is for the internal interface, and
    framed with its context for the pure external one."""
    m = bytes.fromhex(t["message"])
    if interface == "internal":
        return m
    ctx = bytes.fromhex(t.get("context", ""))
    return b"\x00" + bytes([len(ctx)]) + ctx + m


def B(b):
    """Bytes in base64; - is the empty string."""
    return base64.b64encode(b).decode() or "-"


def H(b):
    return hashlib.sha3_256(b).hexdigest()


def changes(base, sig):
    """sig as base changed: L:N for the length N where they differ, then
    I=XX for each byte I that differs from base's in hex, or + and the
    bytes past base's end in base64. - where they are the same."""
    out = []
    if len(sig) != len(base):
        out.append(f"L:{len(sig)}")
    for i in range(min(len(sig), len(base))):
        if sig[i] != base[i]:
            out.append(f"{i}={sig[i]:02x}")
    if len(sig) > len(base):
        out.append("+" + B(sig[len(base):]))
    return ",".join(out) or "-"


def tests(path):
    d = json.load(open(path, encoding="utf-8"))
    for g in d["testGroups"]:
        for t in g["tests"]:
            yield g, t


def fast(name):
    return name.endswith("f")


def main(args, lib):
    if len(args) != 2:
        sys.exit(__doc__)
    acvp, commit = args
    h = lib.h
    left = {}

    def leave(why, n=1):
        left[why] = left.get(why, 0) + n

    # --- keyGen -------------------------------------------------------
    keygen, small_keys = [], set()
    for g, t in tests(os.path.join(acvp, "SLH-DSA-keyGen-FIPS205", "internalProjection.json")):
        name = g["parameterSet"]
        sk, pk = t["sk"].lower(), t["pk"].lower()
        n = PARAMS[name.split("-")[-1]][0]
        assert sk == t["skSeed"].lower() + t["skPrf"].lower() + pk and pk[:2 * n] == t["pkSeed"].lower()
        if not fast(name):
            if not name.endswith("128s") or name in small_keys:
                leave("a small set's key generation")
                continue
            small_keys.add(name)
        keygen.append(f"{name} {t['tcId']} {h(sk)}")

    # --- sigGen -------------------------------------------------------
    sign, chosen = [], {}
    groups = list(tests(os.path.join(acvp, "SLH-DSA-sigGen-FIPS205", "internalProjection.json")))
    for g, t in groups:
        c = chosen.get(g["tgId"])
        if c is None or len(t["message"]) < len(c["message"]):
            chosen[g["tgId"]] = t
    for g, t in groups:
        name = g["parameterSet"]
        if g["preHash"] == "preHash":
            leave("HashSLH-DSA")
            continue
        if not fast(name) or chosen[g["tgId"]] is not t:
            leave("a sigGen case not sampled")
            continue
        interface = "ext" if g["signatureInterface"] == "external" else "int"
        rnd = "-" if g["deterministic"] else h(t["additionalRandomness"])
        ctx = B(bytes.fromhex(t.get("context", ""))) if interface == "ext" else "-"
        sig = bytes.fromhex(t["signature"])
        sign.append(f"{name} {t['tcId']} {interface} {h(t['sk'])} {rnd} {ctx} {B(bytes.fromhex(t['message']))} {H(sig)}")

    # The plain FIPS 205 against ACVP, on one case of sigGen of each set
    # signing with randomness, of the shortest message.
    seen = set()
    for g, t in sorted(groups, key=lambda gt: len(gt[1]["message"])):
        name = g["parameterSet"]
        if g["preHash"] == "preHash" or g["deterministic"] or name in seen:
            continue
        seen.add(name)
        slh = key(name, t["sk"])
        got = slh.sign_internal(framed(t, g["signatureInterface"]), bytes.fromhex(t["additionalRandomness"]))
        assert got.hex() == t["signature"].lower(), f"{name} case {t['tcId']}: the plain FIPS 205"
    assert len(seen) == 12

    # --- sigVer -------------------------------------------------------
    verify = []
    cases = list(tests(os.path.join(acvp, "SLH-DSA-sigVer-FIPS205", "internalProjection.json")))
    reasons = sorted({t["reason"] for g, t in cases if not t["testPassed"]})
    assert len(reasons) == 6, reasons
    fasts = sorted({g["parameterSet"] for g, t in cases if fast(g["parameterSet"])})
    pick = {}
    for g, t in cases:
        name = g["parameterSet"]
        if g["preHash"] == "preHash" or not fast(name):
            continue
        k = (name, g["signatureInterface"])
        turn = (2 * fasts.index(name) + (g["signatureInterface"] == "internal")) % 6
        want = "valid" if t["testPassed"] else t["reason"]
        if (t["testPassed"] or t["reason"] == reasons[turn]) and want not in pick.setdefault(k, {}):
            pick[k][want] = t["tcId"]
    for k, ids in pick.items():
        assert len(ids) == 2, f"{k}: {ids}"
    pick = {k: set(v.values()) for k, v in pick.items()}
    whole = set()
    for g, t in cases:
        name = g["parameterSet"]
        if g["preHash"] == "preHash":
            leave("HashSLH-DSA")
            continue
        interface = "ext" if g["signatureInterface"] == "external" else "int"
        k = (name, interface)
        entire = (t.get("reason") == "modified message" and name.endswith("128f") and k not in whole)
        if not entire and (not fast(name) or t["tcId"] not in pick[(name, g["signatureInterface"])]):
            leave("a sigVer case not sampled")
            continue
        sig = bytes.fromhex(t["signature"])
        slh = key(name, t["sk"])
        assert t["pk"].lower() == t["sk"].lower()[4 * slh.n:]
        ctx = B(bytes.fromhex(t.get("context", ""))) if interface == "ext" else "-"
        if t.get("reason") == "modified message":
            # The signature of a message the file does not give.
            if not entire:
                leave("a sigVer case not sampled")
                continue
            whole.add(k)
            change = "all:" + B(sig)
        else:
            base = slh.sign_internal(framed(t, g["signatureInterface"]), bytes.fromhex(t["additionalRandomness"]))
            if t["testPassed"]:
                assert base == sig, f"{name} case {t['tcId']}: a valid signature is not its randomness's"
            change = changes(base, sig)
            assert len(change) < 64 * 1024, f"{name} case {t['tcId']}: {len(change)} bytes of changes"
        verify.append(f"{name} {t['tcId']} {interface} {int(t['testPassed'])} {h(t['sk'])} "
                      f"{h(t['additionalRandomness'])} {ctx} {B(bytes.fromhex(t['message']))} {change} {H(sig)}")
    assert len(whole) == 4, whole

    notrun = ", ".join(f"{v} of {k}" for k, v in sorted(left.items()))
    lib.write("crypto/slhdsa", [
        "Known answers, written by scripts/crypto_vectors.py from published",
        "files of test vectors: do not edit. A message, a context or bytes",
        "past a signature's end are base64, every other field is hex, and -",
        "is the empty string. An output kept as its SHA3-256 is marked H(...).",
        "The set is a Set's name; sk is SK.seed || SK.prf || PK.seed || PK.root.",
    ], [
        lib.table("acvp_keygen", [
            "Set, case, sk: slh_keygen_internal of SK.seed, SK.prf and PK.seed,",
            "the first three quarters of sk, which gives sk, and the public key",
            "PK.seed || PK.root; of SLH-DSA-keyGen-FIPS205",
            f"(github.com/usnistgov/ACVP-Server at {commit[:12]}), every case of",
            "the fast sets and the first of each 128s set. Left out: " + notrun + " cases,",
            "across the three tables. scripts/slhdsa_vectors.py says how they",
            "are sampled.",
        ], keygen),
        lib.table("acvp_sign", [
            "Set, case, interface, sk, addrnd, context, message, H(sig): of",
            "SLH-DSA-sigGen-FIPS205. ext is slh_sign of the message in the",
            "context, int slh_sign_internal of the message as M'; addrnd is -",
            "where signing is deterministic. Of each fast set, the case with",
            "the shortest message of each interface and form of signing.",
        ], sign),
        lib.table("acvp_verify", [
            "Set, case, interface, 1 when the signature verifies and 0 when it",
            "does not, sk, addrnd, context, message, changes, H(sig): of",
            "SLH-DSA-sigVer-FIPS205, as above. The signature is that of the",
            "message under sk with addrnd, which every valid case's is, with",
            "the changes: L:N, its length is N; I=XX, byte I is XX; +B, the",
            "bytes B follow its end. all:B is a signature in full, that of a",
            "message the file does not give where the message is changed, kept",
            "for the first case of each interface of the 128f sets. Of each",
            "fast set and interface, the first valid case and one changed.",
        ], verify),
    ])
    print(f"keygen {len(keygen)}, sign {len(sign)}, verify {len(verify)}; left out: {notrun}")
