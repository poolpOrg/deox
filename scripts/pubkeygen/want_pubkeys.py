"""What internal/checker/testdata/ok/pubkeys.dx must print, computed with
Python's cryptography module (OpenSSL) from the keys the program
holds: run it from the root of the repository. The certificates are
built here with the same contents, and must come out as the same
bytes."""
import datetime
import re
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization as S
from cryptography.hazmat.primitives.asymmetric import ec, ed25519, padding, utils
from cryptography.x509.oid import ExtendedKeyUsageOID, NameOID

src = open("internal/checker/testdata/ok/pubkeys.dx", encoding="utf-8").read()
pem = re.search(r'let rsa_key = "([^"]*)"', src).group(1).replace("\\n", "\n")
scalars = re.findall(r'private_from_scalar\(\w+\.Curve\.P\d+, raw\("([0-9a-f]+)"\)\)', src)
A, B, C384 = scalars[0], scalars[1], scalars[2]
assert scalars[3] == A
SEED = re.search(r'ed25519_key\(raw\("([0-9a-f]+)"\)\)', src).group(1)

R = "00" * 31 + "01"
S_ = "ff" * 32


def yes(b):
    return "yes" if b else "no"


def key(scalar, curve):
    return ec.derive_private_key(int(scalar, 16), curve)


def point(k, compressed=False):
    return k.public_key().public_bytes(S.Encoding.X962, S.PublicFormat.CompressedPoint if compressed else S.PublicFormat.UncompressedPoint)


ka, kb, kc = key(A, ec.SECP256R1()), key(B, ec.SECP256R1()), key(C384, ec.SECP384R1())
print(point(ka).hex())
print(point(kb, True).hex())
print(ka.exchange(ec.ECDH(), kb.public_key()).hex())
print(yes(kb.exchange(ec.ECDH(), ka.public_key()) == ka.exchange(ec.ECDH(), kb.public_key())))
print(kc.exchange(ec.ECDH(), kc.public_key()).hex())
print("not a point of P-256")
spki = ka.public_key().public_bytes(S.Encoding.DER, S.PublicFormat.SubjectPublicKeyInfo)
print(spki.hex())
print("yes yes 64")
print("no no")
print(utils.encode_dss_signature(int(R, 16), int(S_, 16)).hex())
print("no")
rk = S.load_pem_private_key(pem.encode(), None)
n = rk.public_key().public_numbers()
print(f"{n.n.bit_length()} bits, e = {n.e:06x}")
print(rk.sign(b"sample", padding.PKCS1v15(), hashes.SHA256()).hex())
print("yes yes no")
print("a session key")
print("decryption failed")
print("rsa keys below 2048 bits are refused; 1024 asked")
print("no hash named sha257 in the system's libcrypto")
print("the key is an elliptic-curve key, not an RSA key")

rootk = ed25519.Ed25519PrivateKey.from_private_bytes(bytes.fromhex(SEED))
utc = datetime.timezone.utc
name = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, "Example Root")])
ski = x509.SubjectKeyIdentifier.from_public_key(rootk.public_key())
root = (x509.CertificateBuilder().subject_name(name).issuer_name(name).public_key(rootk.public_key()).serial_number(1)
        .not_valid_before(datetime.datetime(2026, 1, 1, tzinfo=utc)).not_valid_after(datetime.datetime(2036, 1, 1, tzinfo=utc))
        .add_extension(x509.BasicConstraints(ca=True, path_length=None), critical=True)
        .add_extension(x509.KeyUsage(False, False, False, False, False, True, True, False, False), critical=True)
        .add_extension(ski, critical=False)
        .add_extension(x509.AuthorityKeyIdentifier(ski.digest, None, None), critical=False).sign(rootk, None))
leaf = (x509.CertificateBuilder().subject_name(x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, "www.example.test")]))
        .issuer_name(name).public_key(ka.public_key()).serial_number(2)
        .not_valid_before(datetime.datetime(2026, 1, 1, tzinfo=utc)).not_valid_after(datetime.datetime(2027, 1, 1, tzinfo=utc))
        .add_extension(x509.BasicConstraints(ca=False, path_length=None), critical=True)
        .add_extension(x509.KeyUsage(True, False, True, False, False, False, False, False, False), critical=True)
        .add_extension(x509.ExtendedKeyUsage([ExtendedKeyUsageOID.SERVER_AUTH]), critical=False)
        .add_extension(x509.SubjectAlternativeName([x509.DNSName("www.example.test")]), critical=False)
        .add_extension(x509.SubjectKeyIdentifier.from_public_key(ka.public_key()), critical=False)
        .add_extension(x509.AuthorityKeyIdentifier(ski.digest, None, None), critical=False).sign(rootk, None))
print(root.fingerprint(hashes.SHA256()).hex())
print(leaf.fingerprint(hashes.SHA256()).hex())
print("02 CN=www.example.test <- CN=Example Root, 2026-01-01T00:00:00Z to 2027-01-01T00:00:00Z, ED25519")
print("verified")
print("x509: name mismatch: hostname mismatch")
print("x509: expired: certificate has expired")
print("x509: not yet valid: certificate is not yet valid")
print("x509: unknown issuer: unable to get local issuer certificate")
