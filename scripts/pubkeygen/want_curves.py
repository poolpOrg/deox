"""What internal/checker/testdata/ok/curves.aj must print, computed with
Python's cryptography module (OpenSSL) and, for Ed25519ctx and
Ed25519ph, with RFC 8032's definitions over Python's integers."""
import hashlib
from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives import serialization as S
from cryptography.hazmat.primitives.asymmetric import ed25519, x25519

P = 2**255 - 19
L = 2**252 + 27742317777372353535851937790883648493
D = (-121665 * pow(121666, P - 2, P)) % P


def recover_x(y, sign):
    x2 = (y * y - 1) * pow(D * y * y + 1, P - 2, P) % P
    x = pow(x2, (P + 3) // 8, P)
    if (x * x - x2) % P:
        x = x * pow(2, (P - 1) // 4, P) % P
    assert (x * x - x2) % P == 0
    return P - x if x & 1 != sign else x


B = (recover_x(4 * pow(5, P - 2, P) % P, 0), 4 * pow(5, P - 2, P) % P)


def add(p, q):
    t = D * p[0] * q[0] * p[1] * q[1] % P
    return ((p[0] * q[1] + q[0] * p[1]) * pow(1 + t, P - 2, P) % P, (p[1] * q[1] + p[0] * q[0]) * pow(1 - t, P - 2, P) % P)


def mul(k, p):
    q = (0, 1)
    while k:
        if k & 1:
            q = add(q, p)
        p = add(p, p)
        k >>= 1
    return q


def enc(p):
    return (p[1] | ((p[0] & 1) << 255)).to_bytes(32, "little")


def sign_variant(seed, msg, flag, ctx):
    """RFC 8032 §5.1.6 with dom2(flag, ctx)."""
    h = hashlib.sha512(seed).digest()
    a = int.from_bytes(h[:32], "little") & ((1 << 254) - 8) | (1 << 254)
    dom = b"SigEd25519 no Ed25519 collisions" + bytes([flag, len(ctx)]) + ctx
    A = enc(mul(a, B))
    r = int.from_bytes(hashlib.sha512(dom + h[32:] + msg).digest(), "little") % L
    R = enc(mul(r, B))
    k = int.from_bytes(hashlib.sha512(dom + R + A + msg).digest(), "little") % L
    return R + ((r + k * a) % L).to_bytes(32, "little")


def yes(b):
    return "yes" if b else "no"


def verify(public, msg, sig):
    try:
        ed25519.Ed25519PublicKey.from_public_bytes(public).verify(sig, msg)
        return True
    except InvalidSignature:
        return False


alice = bytes.fromhex("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
bob = bytes.fromhex("f0f1f2f3f4f5f6f7f8f9fafbfcfdfeff0f1e2d3c4b5a69788796a5b4c3d2e1f0")
ka, kb = x25519.X25519PrivateKey.from_private_bytes(alice), x25519.X25519PrivateKey.from_private_bytes(bob)
pa, pb = ka.public_key().public_bytes_raw(), kb.public_key().public_bytes_raw()
print(pa.hex())
print(pb.hex())
shared = ka.exchange(kb.public_key())
print(shared.hex())
print(yes(shared == kb.exchange(ka.public_key())))
try:
    ka.exchange(x25519.X25519PublicKey.from_public_bytes(bytes([1] + [0] * 31)))
    print("the reference took a point of low order")
except ValueError:
    print("x25519: the peer's public key is a point of low order")
print("x25519: a key is 32 bytes, not 4")
print(ka.public_key().public_bytes(S.Encoding.PEM, S.PublicFormat.SubjectPublicKeyInfo).decode())

seed = bytes.fromhex("202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f")
msg = b"The quick brown fox jumps over the lazy dog"
key = ed25519.Ed25519PrivateKey.from_private_bytes(seed)
public = key.public_key().public_bytes_raw()
print(public.hex())
sig = key.sign(msg)
print(sig.hex())
print("yes")
print(yes(verify(public, msg, sig)))
print(yes(verify(public, msg + b".", sig)))
print(yes(verify(pa, msg, sig)))
order = bytes.fromhex("edd3f55c1a631258d69cf7a2def9de1400000000000000000000000000000010")
assert int.from_bytes(order, "little") == L
malleated = sig[:32] + (int.from_bytes(sig[32:], "little") + L).to_bytes(32, "little")
print(yes(verify(public, msg, malleated)))
print(key.sign(b"").hex())
print("ed25519: the public half of the private key is not the public key of its seed")
bound = sign_variant(seed, msg, 0, b"example v1")
print(bound.hex())
print("yes")
print("no")
print(sign_variant(seed, hashlib.sha512(msg).digest(), 1, b"").hex())
text = key.private_bytes(S.Encoding.PEM, S.PrivateFormat.PKCS8, S.NoEncryption()).decode()
print(text)
print("yes")
print("PUBLIC KEY: " + key.public_key().public_bytes(S.Encoding.DER, S.PublicFormat.SubjectPublicKeyInfo).hex())
