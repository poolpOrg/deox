#!/usr/bin/env python3
"""Prints what internal/checker/testdata/ok/passwords.dx must print, from
hashlib, argon2-cffi (the reference implementation of Argon2), the bcrypt
package and passlib; the BLAKE2 digests of the full size must also be
openssl's, and the scrypt keys `openssl kdf SCRYPT`'s. The stored strings
that the program verifies are made here, under fixed salts, and are in
its source as this prints them. The lines about malformed strings and
about password.hash_with are the program's own and are spelled here.

  mkwant_passwords.py > want.txt
"""
import hashlib
import os
import subprocess
import sys
import warnings

os.environ["PASSLIB_BUILTIN_BCRYPT"] = "enabled"
warnings.simplefilter("ignore")

import bcrypt
from argon2.low_level import Type, ffi, hash_secret, lib
from passlib.hash import bcrypt as pl_bcrypt
from passlib.hash import pbkdf2_sha256, pbkdf2_sha512
from passlib.hash import scrypt as pl_scrypt

BCRYPT64 = "./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"


def ossl_dgst(name, data):
    r = subprocess.run(["openssl", "dgst", "-" + name, "-r"], input=data, capture_output=True, check=True)
    return r.stdout.split()[0].decode()


def ossl_scrypt(pw, salt, n, r, p, size):
    res = subprocess.run(["openssl", "kdf", "-keylen", str(size), "-kdfopt", "hexpass:" + pw.hex(), "-kdfopt", "hexsalt:" + salt.hex(),
                          "-kdfopt", f"n:{n}", "-kdfopt", f"r:{r}", "-kdfopt", f"p:{p}", "SCRYPT"], capture_output=True, check=True)
    return res.stdout.decode().strip().replace(":", "").lower()


def argon2(kind, t, m, p, n, pw, salt, secret=b"", ad=b""):
    out = ffi.new("uint8_t[]", n)
    keep = [ffi.new("uint8_t[]", x) if x else ffi.NULL for x in (pw, salt, secret, ad)]
    ctx = ffi.new("argon2_context *", dict(
        out=out, outlen=n, pwd=keep[0], pwdlen=len(pw), salt=keep[1], saltlen=len(salt),
        secret=keep[2], secretlen=len(secret), ad=keep[3], adlen=len(ad),
        t_cost=t, m_cost=m, lanes=p, threads=p, version=0x13,
        allocate_cbk=ffi.NULL, free_cbk=ffi.NULL, flags=0))
    assert lib.argon2_ctx(ctx, kind.value) == 0
    return bytes(ffi.buffer(out, n)).hex()


def bcrypt64(data):
    bits = "".join(f"{b:08b}" for b in data)
    bits += "0" * (-len(bits) % 6)
    return "".join(BCRYPT64[int(bits[i:i + 6], 2)] for i in range(0, len(bits), 6))


msg = b"The quick brown fox jumps over the lazy dog"
a = hashlib.blake2b(msg).hexdigest()
assert a == ossl_dgst("blake2b512", msg)
print("blake2b", a)
print("blake2b-256", hashlib.blake2b(msg, digest_size=32).hexdigest())
a = hashlib.blake2s(msg).hexdigest()
assert a == ossl_dgst("blake2s256", msg)
print("blake2s", a)
print("blake2b-keyed", hashlib.blake2b(msg, digest_size=24, key=b"a key", salt=b"a salt", person=b"passwords.aj").hexdigest())
print("blake2s-keyed", hashlib.blake2s(msg, digest_size=16, key=b"a key", salt=b"a salt", person=b"aj").hexdigest())
print("blake2: a digest of 65 bytes, where 1 to 64 can be asked for")

# The parameters of the test vectors of RFC 9106, section 5.
rfc = (3, 32, 4, 32, b"\x01" * 32, b"\x02" * 16, b"\x03" * 8, b"\x04" * 12)
print("argon2id", argon2(Type.ID, *rfc))
print("argon2i", argon2(Type.I, *rfc))
print("argon2d", argon2(Type.D, *rfc))
print("argon2id", argon2(Type.ID, 2, 100, 3, 40, b"password", b"0123456789abcdef"), "true")
print("argon2: 7 KiB of memory for 1 lanes, where 8 KiB per lane to 4294967295 KiB can be asked for")

k = hashlib.scrypt(b"password", salt=b"NaCl", n=1024, r=8, p=1, dklen=32).hex()
assert k == ossl_scrypt(b"password", b"NaCl", 1024, 8, 1, 32)
print("scrypt", k)
k = hashlib.scrypt(b"pleaseletmein", salt=b"SodiumChloride", n=16, r=2, p=3, dklen=20).hex()
assert k == ossl_scrypt(b"pleaseletmein", b"SodiumChloride", 16, 2, 3, 20)
print("scrypt", k)
print("scrypt: N = 1000 is not a power of two above 1 and below 2^(16 r), with r = 8")

salt = b"0123456789abcdef"
# passlib 1.7.4 cannot load the bcrypt package from version 5 on; its own
# bcrypt in Python is a third implementation.
pl_bcrypt.set_backend("builtin")
h = bcrypt.hashpw(b"password", b"$2b$04$" + bcrypt64(salt).encode()).decode()
assert pl_bcrypt.verify(b"password", h)
print("bcrypt", h, "true false")
print("bcrypt: a password of 73 bytes, of which bcrypt would use the first 72")

# The stored strings: made here, read there.
pw = b"correct horse battery staple"
stored = [
    hash_secret(pw, salt, 2, 64, 2, 32, Type.ID).decode(),
    hash_secret(pw, salt[:8], 1, 37, 1, 16, Type.I).decode(),
    hash_secret(pw, salt, 3, 32, 4, 24, Type.D).decode(),
    pl_scrypt.using(rounds=4, block_size=8, parallelism=1, salt=salt).hash(pw),
    bcrypt.hashpw(pw, b"$2a$05$" + bcrypt64(salt).encode()).decode(),
    bcrypt.hashpw(pw, b"$2y$04$" + bcrypt64(salt[::-1]).encode()).decode(),
    pbkdf2_sha256.using(rounds=29, salt=salt).hash(pw),
    pbkdf2_sha512.using(rounds=7, salt=salt[:5]).hash(pw),
]
for s in stored:
    print("verify", s, "true false true")
print("password: the stored hash asks for 4194304 KiB of memory, and the limit is 1048576")
print("password: the stored hash asks for 31 as a bcrypt cost, and the limit is 16")
print("password: not a stored hash: the parameters are not m=N,t=N,p=N in decimal")
print("password: Argon2 version v=16, where only v=19 is read")
print("password: the scheme $1$ is not one this package reads")
print("password: not a stored hash: an Argon2 string has five fields after the first $, not 6")
print("$argon2id$v=19$m=64,t=1,p=2$ 94 true false false true")
print("wiped 0 0 0")
