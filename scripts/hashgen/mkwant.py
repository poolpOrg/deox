#!/usr/bin/env python3
"""Prints what internal/checker/testdata/ok/digests.aj must print, from
hashlib, hmac, the blake3 module, the cryptography package and openssl."""
import hashlib
import hmac
import subprocess

import blake3
from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.kdf.hkdf import HKDF

msg = b"The quick brown fox jumps over the lazy dog"


def ossl(name):
    r = subprocess.run(["openssl", "dgst", "-" + name, "-r"], input=msg, capture_output=True, check=True)
    return r.stdout.split()[0].decode()


def dg(label, pyname, osslname):
    a = hashlib.new(pyname, msg).hexdigest()
    assert a == ossl(osslname)
    print(label, a)


dg("md5", "md5", "md5")
dg("sha1", "sha1", "sha1")
dg("sha224", "sha224", "sha224")
dg("sha256", "sha256", "sha256")
dg("sha384", "sha384", "sha384")
dg("sha512", "sha512", "sha512")
dg("sha512/256", "sha512_256", "sha512-256")
dg("sha3-256", "sha3_256", "sha3-256")
dg("sha3-512", "sha3_512", "sha3-512")
print("blake3", blake3.blake3(msg).hexdigest())
print("shake128", hashlib.shake_128(msg).hexdigest(20), "true")
print("shake256", hashlib.shake_256(msg).hexdigest(20))
key = b"a key of thirty-two bytes, or so."
r = subprocess.run(["openssl", "mac", "-macopt", "hexkey:" + key.hex(), "-macopt", "custom:digests", "-macopt", "size:16", "KMAC256"],
                   input=msg, capture_output=True, check=True)
print("kmac256", r.stdout.decode().strip().lower())


def hm(pyname, osslname, k=b"key"):
    a = hmac.new(k, msg, pyname).hexdigest()
    r = subprocess.run(["openssl", "dgst", "-" + osslname, "-mac", "HMAC", "-macopt", "hexkey:" + k.hex(), "-r"],
                       input=msg, capture_output=True, check=True)
    assert a == r.stdout.split()[0].decode()
    return a


print("hmac-sha256", hm("sha256", "sha256"))
print("hmac-sha512", hm("sha512", "sha512"))
print("hmac-sha3-256", hm("sha3_256", "sha3-256"))
print("hmac-sha1", hm("sha1", "sha1"), "true false true")
print("hkdf-sha256", HKDF(hashes.SHA256(), 42, b"salt", b"info").derive(b"input keying material").hex())
print("hkdf-sha384", HKDF(hashes.SHA384(), 50, b"", b"").derive(b"input keying material").hex())
print("hkdf: 8161 bytes of output asked for, and the hash allows 8160")
print("pbkdf2-sha256", hashlib.pbkdf2_hmac("sha256", b"password", b"salt", 4096, 40).hex())
print("pbkdf2-sha512", hashlib.pbkdf2_hmac("sha512", b"password", b"salt", 100, 20).hex())
print("pbkdf2: the iteration count is zero")
print("true false false")
print(bytes(a ^ b for a, b in zip(b"\x0f\xf0\xaa", b"\xff\xff\xff")).hex(), "yes")
print("32 16 0 true true 16")
