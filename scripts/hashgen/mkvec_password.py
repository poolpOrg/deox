#!/usr/bin/env python3
"""Writes std/crypto/password/vectors_test.dx: stored hash strings made by other
libraries, for password.verify to read.

Each string is made by one library and checked by another before it is
written:

  Argon2   made by the reference implementation's own encoder, through
           argon2-cffi's low-level hash_secret; verified by its
           verify_secret and by passlib.hash.argon2
  scrypt   made by passlib.hash.scrypt, the form `$scrypt$ln=,r=,p=$`
           with the salt and the hash in base 64 without padding, which
           is the PHC string format's too; its hash decoded and compared
           with hashlib.scrypt
  bcrypt   made by the Python bcrypt package; verified by crypt(3) and
           by passlib's own bcrypt in Python
  PBKDF2   made by passlib.hash.pbkdf2_sha256 and pbkdf2_sha512; the
           hash decoded and compared with hashlib.pbkdf2_hmac

Parameters are small, so that the test that reads them is fast. Needs
pip install argon2-cffi passlib bcrypt. passlib 1.7.4 cannot load the
bcrypt package from version 5 on (it probes the backend with a password
of more than 72 bytes, which that version refuses), so its bcrypt in
pure Python is asked instead, which PASSLIB_BUILTIN_BCRYPT=enabled
allows; this script sets it.

  mkvec_password.py OUT
"""
import base64
import ctypes
import ctypes.util
import hashlib
import os
import sys
import warnings

os.environ["PASSLIB_BUILTIN_BCRYPT"] = "enabled"
warnings.simplefilter("ignore")

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from mkvec import stream

import bcrypt
from argon2.low_level import Type, hash_secret, verify_secret
from passlib.hash import argon2 as pl_argon2
from passlib.hash import bcrypt as pl_bcrypt
from passlib.hash import pbkdf2_sha256, pbkdf2_sha512
from passlib.hash import scrypt as pl_scrypt

_crypt = ctypes.CDLL(ctypes.util.find_library("crypt"))
_crypt.crypt.restype = ctypes.c_char_p
_crypt.crypt.argtypes = [ctypes.c_char_p, ctypes.c_char_p]

BCRYPT64 = "./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"


def b64(text):
    """The bytes of base 64 without padding."""
    return base64.b64decode(text + "=" * (-len(text) % 4), validate=True)


def ab64(text):
    """The bytes of passlib's adapted base 64: `.` for `+`."""
    assert "+" not in text
    return b64(text.replace(".", "+"))


def bcrypt64(data):
    bits = "".join(f"{b:08b}" for b in data)
    bits += "0" * (-len(bits) % 6)
    return "".join(BCRYPT64[int(bits[i:i + 6], 2)] for i in range(0, len(bits), 6))


def main():
    out = sys.argv[1]
    big = stream(20000)
    try:
        pl_bcrypt.set_backend("builtin")
    except Exception as e:
        sys.exit(f"passlib's own bcrypt cannot be used: {e}")
    passwords = [b"", b"pw", "pässwörd ☃".encode(), big[1000:1072], big[1100:1200], b"correct horse battery staple"]
    rows = []
    at = 2000

    def salt(n):
        nonlocal at
        s = big[at:at + n]
        at += n
        return s

    # Argon2: kind, t, m, p, tag length, salt length.
    for kind, name in ((Type.ID, "argon2id"), (Type.I, "argon2i"), (Type.D, "argon2d")):
        for i, (t, m, p, n, sl) in enumerate(((1, 8, 1, 32, 16), (2, 64, 2, 32, 16), (3, 100, 3, 16, 8), (1, 256, 4, 64, 32),
                                              (2, 37, 1, 4, 11), (1, 64, 1, 33, 16))):
            pw = passwords[i % len(passwords)]
            enc = hash_secret(pw, salt(sl), t, m, p, n, kind).decode()
            assert verify_secret(enc.encode(), pw, kind)
            assert pl_argon2.verify(pw, enc), "passlib and an Argon2 string"
            rows.append((name, pw, enc))
    # scrypt: ln, r, p, salt length, key length.
    for i, (ln, r, p, sl, kl) in enumerate(((1, 1, 1, 16, 32), (4, 8, 1, 16, 32), (6, 2, 3, 8, 32), (10, 8, 1, 22, 32), (4, 1, 1, 0, 32),
                                            (5, 3, 2, 16, 64))):
        pw = passwords[i % len(passwords)]
        enc = pl_scrypt.using(rounds=ln, block_size=r, parallelism=p, salt=salt(sl)).hash(pw)
        if kl != 32:
            # passlib writes 32 bytes; a longer key is spelled the same way.
            head = enc.rsplit("$", 1)[0]
            s = b64(enc.split("$")[3])
            enc = head + "$" + base64.b64encode(hashlib.scrypt(pw, salt=s, n=1 << ln, r=r, p=p, dklen=kl)).decode().rstrip("=")
        else:
            assert pl_scrypt.verify(pw, enc)
        f = enc.split("$")
        assert f[2] == f"ln={ln},r={r},p={p}"
        assert hashlib.scrypt(pw, salt=b64(f[3]), n=1 << ln, r=r, p=p, dklen=kl) == b64(f[4]), "hashlib and a scrypt string"
        assert "." not in f[3] + f[4]
        rows.append(("scrypt", pw, enc))
    # bcrypt: scheme, cost.
    for i, (scheme, cost) in enumerate((("2b", 4), ("2a", 4), ("2y", 5), ("2b", 6), ("2b", 4), ("2a", 5))):
        pw = bytes(b or 0x80 for b in passwords[i % len(passwords)])[:72]
        setting = f"${scheme}${cost:02}$".encode() + bcrypt64(salt(16)).encode()
        enc = bcrypt.hashpw(pw, setting)
        if scheme != "2a":
            assert _crypt.crypt(pw, setting) == enc, "crypt(3) and a bcrypt string"
        assert pl_bcrypt.verify(pw, enc.decode()), "passlib and a bcrypt string"
        rows.append(("bcrypt", pw, enc.decode()))
    # PBKDF2: rounds, salt length.
    for handler, digest in ((pbkdf2_sha256, "sha256"), (pbkdf2_sha512, "sha512")):
        for i, (rounds, sl) in enumerate(((1, 16), (2, 0), (29, 16), (1000, 5), (3, 33), (7, 16))):
            pw = passwords[i % len(passwords)]
            enc = handler.using(rounds=rounds, salt=salt(sl)).hash(pw)
            assert handler.verify(pw, enc)
            f = enc.split("$")
            assert f[2] == str(rounds)
            want = hashlib.pbkdf2_hmac(digest, pw, ab64(f[3]), rounds, hashlib.new(digest).digest_size)
            assert want == ab64(f[4]), "hashlib and a PBKDF2 string"
            rows.append(("pbkdf2-" + digest, pw, enc))
    L = [
        "// Stored hash strings made by other libraries, written by a script and",
        "// not by hand, each made by one library and checked by another before",
        "// it was written: Argon2 strings by the encoder of the reference",
        "// implementation, through argon2-cffi, checked by passlib; scrypt",
        "// strings by passlib, their hashes compared with hashlib.scrypt; bcrypt",
        "// strings by the Python bcrypt package, checked by crypt(3) and by",
        "// passlib's bcrypt in Python; PBKDF2 strings by passlib, their hashes",
        "// compared with hashlib.pbkdf2_hmac. The parameters are small. The",
        "// password is in hex.",
        "",
        "struct Stored {",
        "    scheme: string",
        "    password: string",
        "    encoded: string",
        "}",
        "",
        f"let stored: [{len(rows)}]Stored = [",
    ]
    for scheme, pw, enc in rows:
        assert '"' not in enc and "\\" not in enc and "{" not in enc
        L.append(f'    Stored{{ scheme: "{scheme}", password: "{pw.hex()}", encoded: "{enc}" }},')
    L.append("]")
    L.append("")
    open(out, "w").write("\n".join(L))
    counts = {}
    for r in rows:
        counts[r[0]] = counts.get(r[0], 0) + 1
    print("password: " + ", ".join(f"{v} {k}" for k, v in counts.items()))


if __name__ == "__main__":
    main()
