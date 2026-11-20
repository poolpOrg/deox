package cgen

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/aljunalang/internal/target"
)

// pyPubkey answers lines of its own, one each, with Python's
// cryptography module: the reference the public-key packages are
// compared with. Fields are hex, - for none.
const pyPubkey = `import sys, datetime
from cryptography import x509
from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec, ed25519, padding, rsa, utils, x25519
from cryptography.x509.oid import NameOID

S = serialization
HASH = {"sha1": hashes.SHA1, "sha256": hashes.SHA256, "sha384": hashes.SHA384, "sha512": hashes.SHA512}
CURVE = {"P-256": ec.SECP256R1, "P-384": ec.SECP384R1, "P-521": ec.SECP521R1}


def field(s):
    return b"" if s == "-" else bytes.fromhex(s)


def private(der):
    return S.load_der_private_key(der, None)


def pkcs8(key):
    return key.private_bytes(S.Encoding.DER, S.PrivateFormat.PKCS8, S.NoEncryption())


def spki(key):
    return key.public_bytes(S.Encoding.DER, S.PublicFormat.SubjectPublicKeyInfo)


def pss(h):
    return padding.PSS(padding.MGF1(HASH[h]()), HASH[h]().digest_size)


def oaep(h, label):
    return padding.OAEP(padding.MGF1(HASH[h]()), HASH[h](), label or None)


def describe(c):
    def names(kind):
        try:
            san = c.extensions.get_extension_for_class(x509.SubjectAlternativeName).value
        except x509.ExtensionNotFound:
            return ""
        return ",".join(str(v) for v in san.get_values_for_type(kind))
    return "|".join([
        "%x" % c.serial_number, c.subject.rfc4514_string(), c.issuer.rfc4514_string(),
        str(int(c.not_valid_before_utc.timestamp())), str(int(c.not_valid_after_utc.timestamp())),
        c.fingerprint(hashes.SHA256()).hex(), names(x509.DNSName), names(x509.IPAddress), spki(c.public_key()).hex()])


def run(op, a):
    if op == "x25519-public":
        return x25519.X25519PrivateKey.from_private_bytes(a[0]).public_key().public_bytes_raw()
    if op == "x25519-shared":
        return x25519.X25519PrivateKey.from_private_bytes(a[0]).exchange(x25519.X25519PublicKey.from_public_bytes(a[1]))
    if op == "ed25519-public":
        return ed25519.Ed25519PrivateKey.from_private_bytes(a[0]).public_key().public_bytes_raw()
    if op == "ed25519-sign":
        return ed25519.Ed25519PrivateKey.from_private_bytes(a[0]).sign(a[1])
    if op == "ed25519-verify":
        ed25519.Ed25519PublicKey.from_public_bytes(a[0]).verify(a[2], a[1])
        return "true"
    if op == "raw-private":  # the 32 bytes of an Ed25519 or X25519 key in PKCS #8
        return private(a[0]).private_bytes_raw()
    if op == "raw-public":
        return S.load_der_public_key(a[0]).public_bytes_raw()
    if op == "rsa-generate":
        return pkcs8(rsa.generate_private_key(65537, int(a[0])))
    if op == "ec-generate":
        return pkcs8(ec.generate_private_key(CURVE[a[0]]()))
    if op == "public":
        return spki(private(a[0]).public_key())
    if op == "load-private":  # PKCS #8, PKCS #1 or SEC 1, back as PKCS #8
        return pkcs8(private(a[0]))
    if op == "load-public":
        return spki(S.load_der_public_key(a[0]))
    if op == "traditional":  # PKCS #1 or SEC 1
        return private(a[0]).private_bytes(S.Encoding.DER, S.PrivateFormat.TraditionalOpenSSL, S.NoEncryption())
    if op == "encrypt-pem":
        return private(a[0]).private_bytes(S.Encoding.PEM, S.PrivateFormat.PKCS8, S.BestAvailableEncryption(a[1]))
    if op == "decrypt-pem":
        return pkcs8(S.load_pem_private_key(a[0], a[1]))
    if op == "decrypt-der":
        return pkcs8(S.load_der_private_key(a[0], a[1]))
    if op == "load-pem-public":
        return spki(S.load_pem_public_key(a[0]))
    if op == "rsa-sign-pkcs1":
        return private(a[1]).sign(a[2], padding.PKCS1v15(), HASH[a[0]]())
    if op == "rsa-sign-pss":
        return private(a[1]).sign(a[2], pss(a[0]), HASH[a[0]]())
    if op == "rsa-verify-pkcs1":
        S.load_der_public_key(a[1]).verify(a[3], a[2], padding.PKCS1v15(), HASH[a[0]]())
        return "true"
    if op == "rsa-verify-pss":
        S.load_der_public_key(a[1]).verify(a[3], a[2], pss(a[0]), HASH[a[0]]())
        return "true"
    if op == "rsa-encrypt-oaep":
        return S.load_der_public_key(a[1]).encrypt(a[3], oaep(a[0], a[2]))
    if op == "rsa-decrypt-oaep":
        return private(a[1]).decrypt(a[3], oaep(a[0], a[2]))
    if op == "rsa-numbers":
        n = S.load_der_public_key(a[0]).public_numbers()
        return "%x %x" % (n.n, n.e)
    if op == "ecdsa-sign":
        return private(a[1]).sign(a[2], ec.ECDSA(HASH[a[0]]()))
    if op == "ecdsa-sign-raw":
        key = private(a[1])
        r, s = utils.decode_dss_signature(key.sign(a[2], ec.ECDSA(HASH[a[0]]())))
        n = (key.curve.key_size + 7) // 8
        return r.to_bytes(n, "big") + s.to_bytes(n, "big")
    if op == "ecdsa-verify":
        S.load_der_public_key(a[1]).verify(a[3], a[2], ec.ECDSA(HASH[a[0]]()))
        return "true"
    if op == "ecdsa-verify-raw":
        n = len(a[3]) // 2
        sig = utils.encode_dss_signature(int.from_bytes(a[3][:n], "big"), int.from_bytes(a[3][n:], "big"))
        S.load_der_public_key(a[1]).verify(sig, a[2], ec.ECDSA(HASH[a[0]]()))
        return "true"
    if op == "ecdh":
        return private(a[0]).exchange(ec.ECDH(), S.load_der_public_key(a[1]))
    if op == "ec-point":
        return S.load_der_public_key(a[0]).public_bytes(S.Encoding.X962, S.PublicFormat.UncompressedPoint)
    if op == "ec-compressed":
        return S.load_der_public_key(a[0]).public_bytes(S.Encoding.X962, S.PublicFormat.CompressedPoint)
    if op == "ec-from-point":
        return spki(ec.EllipticCurvePublicKey.from_encoded_point(CURVE[a[0]](), a[1]))
    if op == "ec-scalar":
        key = private(a[0])
        return key.private_numbers().private_value.to_bytes((key.curve.key_size + 7) // 8, "big")
    if op == "ec-from-scalar":
        return pkcs8(ec.derive_private_key(int.from_bytes(a[1], "big"), CURVE[a[0]]()))
    if op == "cert":
        return describe(x509.load_der_x509_certificate(a[0]))
    if op == "issued-by":  # the signature of a certificate under its issuer's key
        x509.load_der_x509_certificate(a[0]).verify_directly_issued_by(x509.load_der_x509_certificate(a[1]))
        return "true"
    if op == "request":
        r = x509.load_der_x509_csr(a[0])
        san = r.extensions.get_extension_for_class(x509.SubjectAlternativeName).value
        return "|".join([r.subject.rfc4514_string(), ",".join(san.get_values_for_type(x509.DNSName)),
                         "valid" if r.is_signature_valid else "forged", spki(r.public_key()).hex()])
    if op == "make-chain":  # a root, and a server certificate under it for the name
        now = datetime.datetime.now(datetime.timezone.utc)
        ca_key, key = private(a[0]), private(a[1])
        algorithm = None if isinstance(ca_key, ed25519.Ed25519PrivateKey) else hashes.SHA256()
        ca_name = x509.Name([x509.NameAttribute(NameOID.ORGANIZATION_NAME, "Python"), x509.NameAttribute(NameOID.COMMON_NAME, "Python Root")])
        ca = (x509.CertificateBuilder().subject_name(ca_name).issuer_name(ca_name).public_key(ca_key.public_key())
              .serial_number(x509.random_serial_number()).not_valid_before(now - datetime.timedelta(hours=1))
              .not_valid_after(now + datetime.timedelta(days=30))
              .add_extension(x509.BasicConstraints(ca=True, path_length=None), critical=True).sign(ca_key, algorithm))
        leaf = (x509.CertificateBuilder().subject_name(x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, a[2].decode())]))
                .issuer_name(ca_name).public_key(key.public_key()).serial_number(0x1234567890abcdef)
                .not_valid_before(now - datetime.timedelta(hours=1)).not_valid_after(now + datetime.timedelta(days=7))
                .add_extension(x509.SubjectAlternativeName([x509.DNSName(a[2].decode())]), critical=False)
                .add_extension(x509.BasicConstraints(ca=False, path_length=None), critical=True).sign(ca_key, algorithm))
        return ca.public_bytes(S.Encoding.DER).hex() + " " + leaf.public_bytes(S.Encoding.DER).hex()
    if op == "make-request":
        key = private(a[0])
        algorithm = None if isinstance(key, ed25519.Ed25519PrivateKey) else hashes.SHA256()
        r = (x509.CertificateSigningRequestBuilder().subject_name(x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, a[1].decode())]))
             .add_extension(x509.SubjectAlternativeName([x509.DNSName(a[1].decode())]), critical=False).sign(key, algorithm))
        return r.public_bytes(S.Encoding.DER)
    raise SystemExit("unknown operation " + op)


for line in sys.stdin:
    f = line.split()
    if not f:
        continue
    try:
        out = run(f[0], [x if f[0] in ("rsa-generate", "ec-generate") or (i == 0 and x in HASH) or x in CURVE else field(x) for i, x in enumerate(f[1:])])
    except InvalidSignature:
        out = "false"
    except Exception as e:
        out = "err " + type(e).__name__ + " " + " ".join(str(e).split())
    if isinstance(out, str):
        print(out if out.startswith("err ") else "ok " + out)
    else:
        print("ok " + (out.hex() or "-"))
`

// interop holds the two sides of the public-key interop tests: the
// library, behind testdata/pubkey.aj, and a reference that answers
// lines the same way.
type interop struct {
	t      *testing.T
	bin    string
	python string
	rng    *rand.Rand
}

// ours asks pubkey one thing and returns the answer without its `ok`;
// the test fails when the answer is an error.
func (io *interop) ours(format string, args ...any) string {
	io.t.Helper()
	got := io.oursAny(format, args...)
	if !strings.HasPrefix(got, "ok") {
		io.t.Fatalf("pubkey %s: %s", brief(fmt.Sprintf(format, args...)), got)
	}
	return strings.TrimSpace(strings.TrimPrefix(got, "ok"))
}

// oursAny is ours for an answer that may be a refusal.
func (io *interop) oursAny(format string, args ...any) string {
	io.t.Helper()
	got, err := answers([]string{fmt.Sprintf(format, args...)}, io.bin)
	if err != nil {
		io.t.Fatal(err)
	}
	return strings.TrimSpace(got[0])
}

// py asks the reference one thing, in the same way.
func (io *interop) py(format string, args ...any) string {
	io.t.Helper()
	got, err := answers([]string{fmt.Sprintf(format, args...)}, io.python, "-I", "-c", pyPubkey)
	if err != nil {
		io.t.Fatal(err)
	}
	if !strings.HasPrefix(got[0], "ok") {
		io.t.Fatalf("the reference, asked %s: %s", brief(fmt.Sprintf(format, args...)), got[0])
	}
	return strings.TrimSpace(strings.TrimPrefix(got[0], "ok"))
}

func (io *interop) random(n int) string {
	if n == 0 {
		return "-"
	}
	b := make([]byte, n)
	io.rng.Read(b)
	return hex.EncodeToString(b)
}

func newInterop(t *testing.T) *interop {
	t.Helper()
	bin := buildPubkey(t)
	python, _ := exec.LookPath("python3")
	if python != "" && exec.Command(python, "-I", "-c", "import cryptography").Run() != nil {
		python = ""
	}
	return &interop{t: t, bin: bin, python: python, rng: rand.New(rand.NewSource(2026))}
}

// TestPublicKeyInterop checks the public-key packages against
// OpenSSL through Python's cryptography module, in both directions
// for every algorithm and encoding: each side verifies what the other
// signed, decrypts what the other encrypted, derives the secret the
// other derived, and loads the keys, certificates and requests the
// other wrote.
func TestPublicKeyInterop(t *testing.T) {
	slow(t, "compares public-key operations with OpenSSL and python")
	t.Parallel()
	io := newInterop(t)
	if io.python == "" {
		t.Skip("python3 with the cryptography module is not installed")
	}
	msgs := []string{"-", io.random(64), io.random(1000)}
	// A message that is not msg.
	other := func(msg string) string { return strings.TrimPrefix(msg, "-") + "00" }
	// A serial number without the zeros the two sides print differently.
	same := func(what, a, b string) bool {
		if what == "serial" {
			return strings.TrimLeft(a, "0") == strings.TrimLeft(b, "0")
		}
		return a == b
	}

	t.Run("x25519", func(t *testing.T) {
		io.t = t
		for i := 0; i < 8; i++ {
			a, b := io.random(32), io.random(32)
			pa, pb := io.ours("x25519 public %s", a), io.py("x25519-public %s", b)
			if want := io.py("x25519-public %s", a); pa != want {
				t.Fatalf("the public key of %s: %s, the reference says %s", a, pa, want)
			}
			if got, want := io.ours("x25519 shared %s %s", a, pb), io.py("x25519-shared %s %s", b, pa); got != want {
				t.Fatalf("the secret of %s and %s: %s here, %s there", a, pb, got, want)
			}
			// Keys in PKCS #8 and SubjectPublicKeyInfo, each way.
			if got := io.py("raw-private %s", io.ours("x25519 private-der %s", a)); got != a {
				t.Errorf("the reference reads our PKCS #8 of %s as %s", a, got)
			}
			if got := io.py("raw-public %s", io.ours("x25519 public-der %s", pa)); got != pa {
				t.Errorf("the reference reads our SubjectPublicKeyInfo of %s as %s", pa, got)
			}
		}
	})

	t.Run("ed25519", func(t *testing.T) {
		io.t = t
		for i, msg := range append(msgs, io.random(3000)) {
			seed := io.random(32)
			public := io.ours("ed25519 public %s", seed)
			if want := io.py("ed25519-public %s", seed); public != want {
				t.Fatalf("the public key of %s: %s, the reference says %s", seed, public, want)
			}
			sig := io.ours("ed25519 sign %s %s", seed, msg)
			if want := io.py("ed25519-sign %s %s", seed, msg); sig != want {
				t.Fatalf("message %d: signed %s, the reference signs %s", i, sig, want)
			}
			if io.py("ed25519-verify %s %s %s", public, msg, sig) != "true" || io.ours("ed25519 verify %s %s %s", public, msg, sig) != "true" {
				t.Errorf("message %d: the signature does not verify on both sides", i)
			}
			bad := sig[:10] + map[bool]string{true: "0", false: "1"}[sig[10] != '0'] + sig[11:]
			if io.py("ed25519-verify %s %s %s", public, msg, bad) != "false" || io.ours("ed25519 verify %s %s %s", public, msg, bad) != "false" {
				t.Errorf("message %d: a forged signature verifies somewhere", i)
			}
			if got := io.py("raw-private %s", io.ours("ed25519 private-der %s", seed)); got != seed {
				t.Errorf("the reference reads our PKCS #8 of %s as %s", seed, got)
			}
			if got := io.py("raw-public %s", io.ours("ed25519 public-der %s", public)); got != public {
				t.Errorf("the reference reads our SubjectPublicKeyInfo as %s", got)
			}
		}
	})

	t.Run("rsa", func(t *testing.T) {
		io.t = t
		// One key made on each side, used on both.
		for _, key := range []string{io.ours("rsa generate 2048"), io.py("rsa-generate 2048")} {
			public := io.ours("rsa public %s", key)
			if want := io.py("public %s", key); public != want {
				t.Fatalf("the public key differs: %s here, %s there", brief(public), brief(want))
			}
			// The key in every form either side writes.
			if io.py("load-private %s", key) != io.ours("rsa recode-private %s", key) {
				t.Errorf("the two sides write different PKCS #8 for one key")
			}
			if got := io.ours("rsa recode-private %s", io.py("traditional %s", key)); got != io.ours("rsa recode-private %s", key) {
				t.Errorf("a PKCS #1 key read back as another key")
			}
			numbers := strings.Fields(io.py("rsa-numbers %s", public))
			if n, e := io.ours("rsa modulus %s", public), io.ours("rsa exponent %s", public); n != numbers[0] || strings.TrimLeft(e, "0") != numbers[1] {
				t.Errorf("the modulus and exponent differ from the reference's")
			} else if io.ours("rsa from-components %s %s", n, e) != public {
				t.Errorf("the key of its modulus and exponent is another key")
			}
			pass := hex.EncodeToString([]byte("correct horse"))
			if io.py("decrypt-pem %s %s", io.ours("rsa encrypted-pem %s %s", key, pass), pass) != io.py("load-private %s", key) {
				t.Errorf("the reference does not open our encrypted PEM")
			}
			if io.py("decrypt-der %s %s", io.ours("rsa encrypted-der %s %s", key, pass), pass) != io.py("load-private %s", key) {
				t.Errorf("the reference does not open our encrypted DER")
			}
			if io.ours("rsa from-pem %s %s", io.py("encrypt-pem %s %s", key, pass), pass) != io.ours("rsa recode-private %s", key) {
				t.Errorf("we do not open the reference's encrypted PEM")
			}
			if got := io.oursAny("rsa from-pem %s %s", io.py("encrypt-pem %s %s", key, pass), hex.EncodeToString([]byte("wrong"))); !strings.HasPrefix(got, "err ") {
				t.Errorf("a wrong passphrase opened the key: %s", brief(got))
			}
			if io.py("load-pem-public %s", io.ours("rsa public-pem %s", public)) != public {
				t.Errorf("the reference does not read our public PEM")
			}
			for _, hash := range []string{"sha256", "sha512", "sha1"} {
				for _, msg := range msgs {
					// PKCS #1 v1.5 is deterministic: the same bytes.
					sig := io.ours("rsa sign-pkcs1 %s %s %s", hash, key, msg)
					if want := io.py("rsa-sign-pkcs1 %s %s %s", hash, key, msg); sig != want {
						t.Fatalf("PKCS #1 v1.5 with %s: another signature than the reference's", hash)
					}
					if io.py("rsa-verify-pkcs1 %s %s %s %s", hash, public, msg, sig) != "true" || io.ours("rsa verify-pkcs1 %s %s %s %s", hash, public, msg, sig) != "true" {
						t.Errorf("PKCS #1 v1.5 with %s does not verify on both sides", hash)
					}
					// PSS is randomized: each verifies the other's.
					if io.py("rsa-verify-pss %s %s %s %s", hash, public, msg, io.ours("rsa sign-pss %s - -1 %s %s", hash, key, msg)) != "true" {
						t.Errorf("the reference does not verify our PSS with %s", hash)
					}
					theirs := io.py("rsa-sign-pss %s %s %s", hash, key, msg)
					if io.ours("rsa verify-pss %s - -1 %s %s %s", hash, public, msg, theirs) != "true" {
						t.Errorf("we do not verify the reference's PSS with %s", hash)
					}
					if io.ours("rsa verify-pss %s - -1 %s %s %s", hash, public, other(msg), theirs) != "false" || io.ours("rsa verify-pkcs1 %s %s %s %s", hash, public, msg, theirs) != "false" {
						t.Errorf("a PSS signature with %s verifies where it must not", hash)
					}
				}
				for _, label := range []string{"-", io.random(12)} {
					msg := io.random(40)
					if got := io.py("rsa-decrypt-oaep %s %s %s %s", hash, key, label, io.ours("rsa encrypt-oaep %s - %s %s %s", hash, public, label, msg)); got != msg {
						t.Errorf("the reference decrypts our OAEP with %s to %s", hash, brief(got))
					}
					ct := io.py("rsa-encrypt-oaep %s %s %s %s", hash, public, label, msg)
					if got := io.ours("rsa decrypt-oaep %s - %s %s %s", hash, key, label, ct); got != msg {
						t.Errorf("we decrypt the reference's OAEP with %s to %s", hash, brief(got))
					}
					if got := io.oursAny("rsa decrypt-oaep %s - %s %s %s", hash, key, io.random(3), ct); got != "err decryption failed" {
						t.Errorf("another label decrypted: %s", brief(got))
					}
				}
			}
		}
	})

	t.Run("ecdsa and ecdh", func(t *testing.T) {
		io.t = t
		hashOf := map[string]string{"P-256": "sha256", "P-384": "sha384", "P-521": "sha512"}
		for _, curve := range []string{"P-256", "P-384", "P-521"} {
			hash := hashOf[curve]
			mine, theirs := io.ours("ecdsa generate %s", curve), io.py("ec-generate %s", curve)
			for _, key := range []string{mine, theirs} {
				public := io.ours("ecdsa public %s", key)
				if want := io.py("public %s", key); public != want {
					t.Fatalf("%s: the public key differs: %s here, %s there", curve, public, want)
				}
				// Keys: PKCS #8, SEC 1, the scalar, the point in both forms.
				if got := io.ours("ecdsa public %s", io.py("traditional %s", key)); got != public {
					t.Errorf("%s: a SEC 1 key read back as another key", curve)
				}
				if got := io.py("public %s", io.ours("ecdsa recode-private %s", key)); got != public {
					t.Errorf("%s: the reference reads our PKCS #8 as another key", curve)
				}
				d := io.ours("ecdsa scalar %s", key)
				if want := io.py("ec-scalar %s", key); d != want {
					t.Errorf("%s: the scalar is %s, the reference says %s", curve, d, want)
				}
				if io.ours("ecdsa public %s", io.ours("ecdsa from-scalar %s %s", curve, d)) != public || io.py("public %s", io.py("ec-from-scalar %s %s", curve, d)) != public {
					t.Errorf("%s: the key of the scalar is another key", curve)
				}
				point, short := io.ours("ecdsa point %s", public), io.ours("ecdsa compressed %s", public)
				if point != io.py("ec-point %s", public) || short != io.py("ec-compressed %s", public) {
					t.Errorf("%s: the points differ from the reference's", curve)
				}
				for _, p := range []string{point, short} {
					if io.ours("ecdsa point %s", io.ours("ecdsa from-point %s %s", curve, p)) != point || io.py("ec-point %s", io.py("ec-from-point %s %s", curve, p)) != point {
						t.Errorf("%s: a point does not come back as the same key", curve)
					}
				}
				pass := hex.EncodeToString([]byte("pass phrase"))
				if io.py("public %s", io.py("decrypt-pem %s %s", io.ours("ecdsa encrypted-pem %s %s", key, pass), pass)) != public {
					t.Errorf("%s: the reference does not open our encrypted PEM", curve)
				}
				if io.ours("ecdsa public %s", io.ours("ecdsa from-pem %s %s", io.py("encrypt-pem %s %s", key, pass), pass)) != public {
					t.Errorf("%s: we do not open the reference's encrypted PEM", curve)
				}
				for _, msg := range msgs {
					// Each verifies the other's, in both encodings.
					der, raw := io.ours("ecdsa sign %s %s %s", hash, key, msg), io.ours("ecdsa sign-raw %s %s %s", hash, key, msg)
					if io.py("ecdsa-verify %s %s %s %s", hash, public, msg, der) != "true" || io.py("ecdsa-verify-raw %s %s %s %s", hash, public, msg, raw) != "true" {
						t.Errorf("%s: the reference does not verify our signatures", curve)
					}
					der, raw = io.py("ecdsa-sign %s %s %s", hash, key, msg), io.py("ecdsa-sign-raw %s %s %s", hash, key, msg)
					if io.ours("ecdsa verify %s %s %s %s", hash, public, msg, der) != "true" || io.ours("ecdsa verify-raw %s %s %s %s", hash, public, msg, raw) != "true" {
						t.Errorf("%s: we do not verify the reference's signatures", curve)
					}
					if io.ours("ecdsa verify %s %s %s %s", hash, public, other(msg), der) != "false" || io.ours("ecdsa verify-raw %s %s %s %s", hash, public, msg, der) != "false" {
						t.Errorf("%s: a signature verifies where it must not", curve)
					}
					// The conversions agree with the reference's own.
					if io.ours("ecdsa verify-raw %s %s %s %s", hash, public, msg, io.ours("ecdsa to-raw %s %s", curve, der)) != "true" ||
						io.py("ecdsa-verify %s %s %s %s", hash, public, msg, io.ours("ecdsa to-der %s %s", curve, raw)) != "true" {
						t.Errorf("%s: a converted signature does not verify", curve)
					}
				}
			}
			// The two keys agree on a secret, each computing its side.
			minePub, theirsPub := io.ours("ecdsa public %s", mine), io.py("public %s", theirs)
			got := io.ours("ecdh shared-der %s %s", mine, theirsPub)
			if want := io.py("ecdh %s %s", theirs, minePub); got != want {
				t.Errorf("%s: the shared secret is %s here and %s there", curve, got, want)
			}
			if again := io.ours("ecdh shared %s %s %s", curve, io.ours("ecdsa scalar %s", mine), io.py("ec-compressed %s", theirsPub)); again != got {
				t.Errorf("%s: the secret from the scalar and a compressed point is %s, not %s", curve, again, got)
			}
		}
	})

	t.Run("x509", func(t *testing.T) {
		io.t = t
		name := func(s string) string { return hex.EncodeToString([]byte(s)) }
		edKey := io.ours("ed25519 private-der %s", io.random(32))
		ecKey, rsaKey := io.ours("ecdsa generate P-384"), io.py("rsa-generate 2048")
		for _, caKey := range []string{edKey, ecKey, rsaKey} {
			// Ours, read by the reference: a root, an intermediate, a
			// request from the other side and its certificate.
			root := io.ours("x509 self-signed ca %s 365 %s", name("Aljuna Root"), caKey)
			midKey := io.ours("ecdsa generate P-256")
			mid := io.ours("x509 sign ca %s 90 %s %s %s", name("Aljuna Intermediate"), io.ours("ecdsa public %s", midKey), root, caKey)
			leafKey := io.py("ec-generate P-256")
			req := io.py("make-request %s %s", leafKey, name("leaf.example.test"))
			info := strings.Split(io.ours("x509 read-request %s", req), "|")
			if info[0] != "CN=leaf.example.test" || info[1] != "leaf.example.test" || info[3] != io.py("public %s", leafKey) {
				t.Errorf("the reference's request reads as %v", info[:3])
			}
			leaf := io.ours("x509 sign-request %s server 30 %s %s", req, mid, midKey)
			for _, c := range []string{root, mid, leaf} {
				mine, theirs := strings.Split(io.ours("x509 parse %s", c), "|"), strings.Split(io.py("cert %s", c), "|")
				// serial, subject, issuer, notBefore, notAfter, fingerprint, DNS names
				for i, what := range []string{"serial", "subject", "issuer", "notBefore", "notAfter", "fingerprint", "DNS names"} {
					if !same(what, mine[i], theirs[i]) {
						t.Errorf("the %s of our certificate: %s here, %s to the reference", what, mine[i], theirs[i])
					}
				}
				if mine[15] != theirs[8] {
					t.Errorf("the public key of our certificate differs for the reference")
				}
			}
			if io.py("issued-by %s %s", leaf, mid) != "true" || io.py("issued-by %s %s", mid, root) != "true" || io.py("issued-by %s %s", root, root) != "true" {
				t.Errorf("the reference does not verify the signatures of our chain")
			}
			if got := io.oursAny("x509 verify %s %s %s %s 0 server", leaf, root, mid, name("leaf.example.test")); got != "ok" {
				t.Errorf("our chain does not verify: %s", got)
			}
			// Our request, read by the reference.
			ourReq := strings.Split(io.py("request %s", io.ours("x509 request %s %s", name("req.example.test"), midKey)), "|")
			if ourReq[0] != "CN=req.example.test" || ourReq[1] != "req.example.test" || ourReq[2] != "valid" || ourReq[3] != io.ours("ecdsa public %s", midKey) {
				t.Errorf("our request reads as %v to the reference", ourReq[:3])
			}
			// The reference's, read and verified by us.
			pair := strings.Fields(io.py("make-chain %s %s %s", caKey, leafKey, name("py.example.test")))
			mine, theirs := strings.Split(io.ours("x509 parse %s", pair[1]), "|"), strings.Split(io.py("cert %s", pair[1]), "|")
			for i, what := range []string{"serial", "subject", "issuer", "notBefore", "notAfter", "fingerprint", "DNS names"} {
				if !same(what, mine[i], theirs[i]) {
					t.Errorf("the %s of the reference's certificate: %s here, %s there", what, mine[i], theirs[i])
				}
			}
			if mine[0] != "1234567890abcdef" || mine[1] != "CN=py.example.test" || mine[2] != "CN=Python Root,O=Python" {
				t.Errorf("the reference's certificate reads as %v", mine[:3])
			}
			if got := io.oursAny("x509 verify %s %s - %s 0 server", pair[1], pair[0], name("py.example.test")); got != "ok" {
				t.Errorf("the reference's chain does not verify: %s", got)
			}
			if got := io.oursAny("x509 verify %s %s - %s 0 server", pair[1], pair[0], name("other.example.test")); !strings.HasPrefix(got, "err x509: name mismatch") {
				t.Errorf("the reference's certificate under another name: %s", got)
			}
			if got := io.oursAny("x509 verify %s %s - %s 0 server", pair[1], root, name("py.example.test")); !strings.HasPrefix(got, "err x509: unknown issuer") {
				t.Errorf("the reference's certificate under our root: %s", got)
			}
		}
	})
}

// opensslCommand is the openssl command the tests compare with, or a
// skip when there is none: the one that belongs to the library the
// programs are linked with when the driver looks for that off the
// default path (Homebrew's on macOS, where the openssl on PATH may be
// LibreSSL), the one on PATH otherwise.
func opensslCommand(t *testing.T) string {
	t.Helper()
	for _, flag := range target.HostLibraryFlags([]string{"crypto"}) {
		if dir, ok := strings.CutPrefix(flag, "-L"); ok {
			tool := filepath.Join(filepath.Dir(dir), "bin", "openssl"+target.Host().ExeSuffix())
			if st, err := os.Stat(tool); err == nil && !st.IsDir() {
				return tool
			}
		}
	}
	path, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("no openssl command")
	}
	return path
}

// TestPublicKeyOpenSSL checks the public-key packages against the
// openssl command, in both directions: keys in PEM made by one side
// and read by the other, signatures and ciphertexts and shared secrets
// across, our certificates and requests through `openssl verify`,
// `openssl x509` and `openssl req`, and openssl's through ours.
func TestPublicKeyOpenSSL(t *testing.T) {
	slow(t, "compares public-key operations with OpenSSL")
	t.Parallel()
	opensslPath := opensslCommand(t)
	io := newInterop(t)
	dir := t.TempDir()
	openssl := func(stdin []byte, args ...string) ([]byte, error) {
		cmd := exec.Command(opensslPath, args...)
		cmd.Dir = dir
		cmd.Stdin = bytes.NewReader(stdin)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return out, fmt.Errorf("openssl %s: %w\n%s", strings.Join(args, " "), err, stderr.String())
		}
		return out, nil
	}
	must := func(stdin []byte, args ...string) []byte {
		t.Helper()
		out, err := openssl(stdin, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	unhex := func(s string) []byte {
		t.Helper()
		if s == "-" {
			return nil
		}
		b, err := hex.DecodeString(s)
		if err != nil {
			t.Fatalf("not hex: %s", brief(s))
		}
		return b
	}
	hx := func(b []byte) string { return hexField(hex.EncodeToString(b)) }
	pemOf := func(label string, der []byte) []byte { return pem.EncodeToMemory(&pem.Block{Type: label, Bytes: der}) }
	msg := []byte("a message for both sides\n")
	write("msg", msg)

	// Keys made by openssl, of every kind, read by us; and ours read
	// by openssl.
	kinds := []struct {
		name, pkg string
		args      []string
	}{
		{"ed25519", "ed25519", []string{"-algorithm", "ed25519"}},
		{"x25519", "x25519", []string{"-algorithm", "x25519"}},
		{"rsa", "rsa", []string{"-algorithm", "RSA", "-pkeyopt", "rsa_keygen_bits:2048"}},
		{"p256", "ecdsa", []string{"-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:P-256"}},
		{"p384", "ecdsa", []string{"-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:P-384"}},
		{"p521", "ecdsa", []string{"-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:P-521"}},
	}
	keys := map[string]string{}    // PKCS #8, in hex
	publics := map[string]string{} // SubjectPublicKeyInfo, in hex
	for _, k := range kinds {
		must(nil, append([]string{"genpkey", "-out", k.name + ".pem"}, k.args...)...)
		must(nil, "pkey", "-in", k.name+".pem", "-pubout", "-out", k.name+".pub.pem")
		want := hx(must(nil, "pkey", "-in", k.name+".pem", "-pubout", "-outform", "DER"))
		text, pubText := hx(read(k.name+".pem")), hx(read(k.name+".pub.pem"))
		switch k.pkg {
		case "ed25519", "x25519":
			raw := io.ours("%s from-private-pem %s", k.pkg, text)
			public := io.ours("%s public %s", k.pkg, raw)
			if got := io.ours("%s public-der %s", k.pkg, public); got != want {
				t.Errorf("%s: the public key of openssl's key is %s, openssl says %s", k.name, got, want)
			}
			if got := io.ours("%s from-public-pem %s", k.pkg, pubText); got != public {
				t.Errorf("%s: openssl's public PEM reads as %s, not %s", k.name, got, public)
			}
			// Ours, through openssl and back.
			write(k.name+".ours.pem", unhex(io.ours("%s private-pem %s", k.pkg, raw)))
			if got := hx(must(nil, "pkey", "-in", k.name+".ours.pem", "-pubout", "-outform", "DER")); got != want {
				t.Errorf("%s: openssl reads our private PEM as another key", k.name)
			}
			write(k.name+".ours.pub.pem", unhex(io.ours("%s public-pem %s", k.pkg, public)))
			if got := hx(must(nil, "pkey", "-pubin", "-in", k.name+".ours.pub.pem", "-pubout", "-outform", "DER")); got != want {
				t.Errorf("%s: openssl reads our public PEM as another key", k.name)
			}
			keys[k.name], publics[k.name] = raw, public
		default:
			key := io.ours("%s from-pem %s -", k.pkg, text)
			if got := io.ours("%s public %s", k.pkg, key); got != want {
				t.Errorf("%s: the public key of openssl's key differs from openssl's", k.name)
			}
			if got := io.ours("%s public-from-pem %s", k.pkg, pubText); got != want {
				t.Errorf("%s: openssl's public PEM reads as another key", k.name)
			}
			// The older forms openssl still writes, and its encrypted
			// PKCS #8.
			trad := must(nil, "pkey", "-in", k.name+".pem", "-traditional")
			if !bytes.Contains(trad, []byte(" PRIVATE KEY-----")) || bytes.Contains(trad, []byte("BEGIN PRIVATE KEY")) {
				t.Fatalf("%s: openssl pkey -traditional wrote %s", k.name, brief(string(trad)))
			}
			if got := io.ours("%s public %s", k.pkg, io.ours("%s from-pem %s -", k.pkg, hx(trad))); got != want {
				t.Errorf("%s: the traditional PEM reads as another key", k.name)
			}
			enc := must(nil, "pkcs8", "-topk8", "-in", k.name+".pem", "-v2", "aes-256-cbc", "-passout", "pass:open sesame")
			if got := io.ours("%s public %s", k.pkg, io.ours("%s from-pem %s %s", k.pkg, hx(enc), hx([]byte("open sesame")))); got != want {
				t.Errorf("%s: openssl's encrypted PEM opens as another key", k.name)
			}
			if got := io.oursAny("%s from-pem %s %s", k.pkg, hx(enc), hx([]byte("open says me"))); got != "err the key is encrypted and the passphrase does not open it" {
				t.Errorf("%s: a wrong passphrase: %s", k.name, brief(got))
			}
			// Ours, plain and encrypted, through openssl.
			write(k.name+".ours.pem", unhex(io.ours("%s private-pem %s", k.pkg, key)))
			if got := hx(must(nil, "pkey", "-in", k.name+".ours.pem", "-pubout", "-outform", "DER")); got != want {
				t.Errorf("%s: openssl reads our private PEM as another key", k.name)
			}
			write(k.name+".ours.enc.pem", unhex(io.ours("%s encrypted-pem %s %s", k.pkg, key, hx([]byte("open sesame")))))
			if got := hx(must(nil, "pkey", "-in", k.name+".ours.enc.pem", "-passin", "pass:open sesame", "-pubout", "-outform", "DER")); got != want {
				t.Errorf("%s: openssl opens our encrypted PEM as another key", k.name)
			}
			write(k.name+".ours.pub.pem", unhex(io.ours("%s public-pem %s", k.pkg, want)))
			if got := hx(must(nil, "pkey", "-pubin", "-in", k.name+".ours.pub.pem", "-pubout", "-outform", "DER")); got != want {
				t.Errorf("%s: openssl reads our public PEM as another key", k.name)
			}
			keys[k.name], publics[k.name] = key, want
		}
	}

	t.Run("ed25519", func(t *testing.T) {
		io.t = t
		// Signing a message as it is, not a digest of it, is OpenSSL 3's
		// -rawin; LibreSSL and OpenSSL 1.1.1 cannot be asked.
		if help, _ := exec.Command(opensslPath, "pkeyutl", "-help").CombinedOutput(); !strings.Contains(string(help), "-rawin") {
			t.Skipf("%s has no pkeyutl -rawin, which signing with Ed25519 needs", opensslPath)
		}
		// Deterministic: the same signature from both.
		sig := must(nil, "pkeyutl", "-sign", "-inkey", "ed25519.pem", "-rawin", "-in", "msg")
		if got := io.ours("ed25519 sign %s %s", keys["ed25519"], hx(msg)); got != hx(sig) {
			t.Errorf("signed %s, openssl signs %s", got, hx(sig))
		}
		if io.ours("ed25519 verify %s %s %s", publics["ed25519"], hx(msg), hx(sig)) != "true" {
			t.Errorf("openssl's signature does not verify")
		}
		write("ed.sig", sig)
		must(nil, "pkeyutl", "-verify", "-pubin", "-inkey", "ed25519.ours.pub.pem", "-rawin", "-in", "msg", "-sigfile", "ed.sig")
	})

	t.Run("x25519", func(t *testing.T) {
		io.t = t
		other := io.random(32)
		write("x.other.pub.pem", unhex(io.ours("x25519 public-pem %s", io.ours("x25519 public %s", other))))
		want := must(nil, "pkeyutl", "-derive", "-inkey", "x25519.pem", "-peerkey", "x.other.pub.pem")
		if got := io.ours("x25519 shared %s %s", other, publics["x25519"]); got != hx(want) {
			t.Errorf("the secret is %s here and %s to openssl", got, hx(want))
		}
	})

	t.Run("rsa", func(t *testing.T) {
		io.t = t
		key, public := keys["rsa"], publics["rsa"]
		for _, hash := range []string{"sha256", "sha384", "sha512"} {
			// PKCS #1 v1.5: the same bytes; PSS: each verifies the other's.
			sig := must(nil, "dgst", "-"+hash, "-sign", "rsa.pem", "msg")
			if got := io.ours("rsa sign-pkcs1 %s %s %s", hash, key, hx(msg)); got != hx(sig) {
				t.Errorf("PKCS #1 v1.5 with %s: another signature than openssl's", hash)
			}
			pssOpts := []string{"-sigopt", "rsa_padding_mode:pss", "-sigopt", "rsa_pss_saltlen:digest"}
			theirs := must(nil, append([]string{"dgst", "-" + hash, "-sign", "rsa.pem"}, append(pssOpts, "msg")...)...)
			if io.ours("rsa verify-pss %s - -1 %s %s %s", hash, public, hx(msg), hx(theirs)) != "true" {
				t.Errorf("openssl's PSS with %s does not verify", hash)
			}
			write("rsa.sig", unhex(io.ours("rsa sign-pss %s - -1 %s %s", hash, key, hx(msg))))
			must(nil, append([]string{"dgst", "-" + hash, "-verify", "rsa.ours.pub.pem", "-signature", "rsa.sig"}, append(pssOpts, "msg")...)...)
			// A salt of another length is another signature to us.
			odd := must(nil, "dgst", "-"+hash, "-sign", "rsa.pem", "-sigopt", "rsa_padding_mode:pss", "-sigopt", "rsa_pss_saltlen:7", "msg")
			if io.ours("rsa verify-pss %s - -1 %s %s %s", hash, public, hx(msg), hx(odd)) != "false" || io.ours("rsa verify-pss %s - 7 %s %s %s", hash, public, hx(msg), hx(odd)) != "true" {
				t.Errorf("PSS with %s and a salt of 7 bytes: the salt length is not held to", hash)
			}
			// OAEP, each way.
			oaep := []string{"-pkeyopt", "rsa_padding_mode:oaep", "-pkeyopt", "rsa_oaep_md:" + hash, "-pkeyopt", "rsa_mgf1_md:" + hash}
			ct := must(msg, append([]string{"pkeyutl", "-encrypt", "-pubin", "-inkey", "rsa.pub.pem"}, oaep...)...)
			if got := io.ours("rsa decrypt-oaep %s - %s - %s", hash, key, hx(ct)); got != hx(msg) {
				t.Errorf("openssl's OAEP with %s decrypts to %s", hash, brief(got))
			}
			write("rsa.ct", unhex(io.ours("rsa encrypt-oaep %s - %s - %s", hash, public, hx(msg))))
			if got := must(nil, append([]string{"pkeyutl", "-decrypt", "-inkey", "rsa.ours.pem", "-in", "rsa.ct"}, oaep...)...); !bytes.Equal(got, msg) {
				t.Errorf("openssl decrypts our OAEP with %s to %q", hash, got)
			}
		}
	})

	t.Run("ecdsa and ecdh", func(t *testing.T) {
		io.t = t
		for _, c := range []struct{ name, curve, hash string }{{"p256", "P-256", "sha256"}, {"p384", "P-384", "sha384"}, {"p521", "P-521", "sha512"}} {
			key, public := keys[c.name], publics[c.name]
			sig := must(nil, "dgst", "-"+c.hash, "-sign", c.name+".pem", "msg")
			if io.ours("ecdsa verify %s %s %s %s", c.hash, public, hx(msg), hx(sig)) != "true" {
				t.Errorf("%s: openssl's signature does not verify", c.curve)
			}
			raw := io.ours("ecdsa to-raw %s %s", c.curve, hx(sig))
			if io.ours("ecdsa verify-raw %s %s %s %s", c.hash, public, hx(msg), raw) != "true" || io.ours("ecdsa to-der %s %s", c.curve, raw) != hx(sig) {
				t.Errorf("%s: openssl's signature does not survive the fixed-width form", c.curve)
			}
			write("ec.sig", unhex(io.ours("ecdsa sign %s %s %s", c.hash, key, hx(msg))))
			must(nil, "dgst", "-"+c.hash, "-verify", c.name+".ours.pub.pem", "-signature", "ec.sig", "msg")
			write("ec.sig", unhex(io.ours("ecdsa to-der %s %s", c.curve, io.ours("ecdsa sign-raw %s %s %s", c.hash, key, hx(msg)))))
			must(nil, "dgst", "-"+c.hash, "-verify", c.name+".ours.pub.pem", "-signature", "ec.sig", "msg")
			// A key of ours and openssl's agree on a secret.
			mine := io.ours("ecdh generate %s", c.curve)
			write("dh.pub.pem", pemOf("PUBLIC KEY", unhex(io.ours("ecdsa public %s", mine))))
			want := must(nil, "pkeyutl", "-derive", "-inkey", c.name+".pem", "-peerkey", "dh.pub.pem")
			if got := io.ours("ecdh shared-der %s %s", mine, public); got != hx(want) {
				t.Errorf("%s: the secret is %s here and %s to openssl", c.curve, got, hx(want))
			}
		}
	})

	t.Run("x509", func(t *testing.T) {
		io.t = t
		name := func(s string) string { return hex.EncodeToString([]byte(s)) }
		edKey := io.ours("ed25519 private-der %s", keys["ed25519"])
		for _, ca := range []struct{ kind, key string }{{"ed25519", edKey}, {"p384", keys["p384"]}, {"rsa", keys["rsa"]}} {
			// Ours, through openssl verify, x509 and req.
			root := io.ours("x509 self-signed ca %s 365 %s", name("Aljuna Root "+ca.kind), ca.key)
			mid := io.ours("x509 sign ca %s 90 %s %s %s", name("Aljuna Intermediate"), publics["p256"], root, ca.key)
			leaf := io.ours("x509 sign server %s 30 %s %s %s", name("leaf.example.test"), publics["rsa"], mid, keys["p256"])
			write("root.pem", pemOf("CERTIFICATE", unhex(root)))
			write("mid.pem", pemOf("CERTIFICATE", unhex(mid)))
			write("leaf.pem", pemOf("CERTIFICATE", unhex(leaf)))
			must(nil, "verify", "-x509_strict", "-CAfile", "root.pem", "-untrusted", "mid.pem", "-purpose", "sslserver", "-verify_hostname", "leaf.example.test", "leaf.pem")
			if _, err := openssl(nil, "verify", "-CAfile", "root.pem", "-untrusted", "mid.pem", "-verify_hostname", "other.example.test", "leaf.pem"); err == nil {
				t.Errorf("%s: openssl verifies our certificate for another name", ca.kind)
			}
			if _, err := openssl(nil, "verify", "-CAfile", "root.pem", "leaf.pem"); err == nil {
				t.Errorf("%s: openssl verifies our certificate without its intermediate", ca.kind)
			}
			// OpenSSL 4 writes a name as CN=x where 3 wrote CN = x: the
			// spaces are taken out before looking.
			text := strings.ReplaceAll(string(must(nil, "x509", "-in", "leaf.pem", "-noout", "-text")), " = ", "=")
			for _, want := range []string{"Subject: CN=leaf.example.test", "DNS:leaf.example.test", "CA:FALSE", "TLS Web Server Authentication", "Digital Signature, Key Encipherment", "Version: 3 (0x2)"} {
				if !strings.Contains(text, want) {
					t.Errorf("%s: openssl x509 -text of our certificate lacks %q", ca.kind, want)
				}
			}
			if text := string(must(nil, "x509", "-in", "mid.pem", "-noout", "-text")); !strings.Contains(text, "CA:TRUE") || !strings.Contains(text, "Certificate Sign, CRL Sign") {
				t.Errorf("%s: openssl does not see an authority in our intermediate", ca.kind)
			}
			write("req.pem", pemOf("CERTIFICATE REQUEST", unhex(io.ours("x509 request %s %s", name("req.example.test"), ca.key))))
			if text := strings.ReplaceAll(string(must(nil, "req", "-in", "req.pem", "-noout", "-verify", "-text")), " = ", "="); !strings.Contains(text, "DNS:req.example.test") || !strings.Contains(text, "CN=req.example.test") {
				t.Errorf("%s: openssl req reads our request as %s", ca.kind, brief(text))
			}
			// openssl's, through ours: a self-signed root, a request
			// and the certificate openssl signs for it.
			must(nil, "req", "-x509", "-key", ca.kind+".pem", "-out", "oroot.pem", "-days", "30", "-subj", "/O=OpenSSL/CN=OpenSSL Root",
				"-addext", "basicConstraints=critical,CA:TRUE", "-addext", "keyUsage=critical,keyCertSign,cRLSign")
			must(nil, "req", "-new", "-key", "p256.pem", "-out", "oreq.pem", "-subj", "/CN=openssl.example.test", "-addext", "subjectAltName=DNS:openssl.example.test,IP:192.0.2.9")
			must(nil, "x509", "-req", "-in", "oreq.pem", "-CA", "oroot.pem", "-CAkey", ca.kind+".pem", "-out", "oleaf.pem", "-days", "7", "-copy_extensions", "copy", "-set_serial", "0x0badcafe")
			block := func(file string) string {
				b, _ := pem.Decode(read(file))
				if b == nil {
					t.Fatalf("%s is not PEM", file)
				}
				return hx(b.Bytes)
			}
			oroot, oleaf := block("oroot.pem"), block("oleaf.pem")
			info := strings.Split(io.ours("x509 parse %s", oleaf), "|")
			if info[0] != "0badcafe" || info[1] != "CN=openssl.example.test" || info[2] != "CN=OpenSSL Root,O=OpenSSL" || info[6] != "openssl.example.test" || info[7] != "192.0.2.9" {
				t.Errorf("%s: openssl's certificate reads as %v", ca.kind, info[:8])
			}
			for _, host := range []string{"openssl.example.test", "192.0.2.9"} {
				if got := io.oursAny("x509 verify %s %s - %s 0 any", oleaf, oroot, name(host)); got != "ok" {
					t.Errorf("%s: openssl's chain does not verify for %s: %s", ca.kind, host, got)
				}
			}
			if got := io.oursAny("x509 verify %s %s - %s %d any", oleaf, oroot, name("openssl.example.test"), time.Now().Unix()+8*86400); !strings.HasPrefix(got, "err x509: expired") {
				t.Errorf("%s: openssl's certificate, eight days on: %s", ca.kind, got)
			}
			req := strings.Split(io.ours("x509 read-request %s", block("oreq.pem")), "|")
			if req[0] != "CN=openssl.example.test" || req[1] != "openssl.example.test" || req[3] != publics["p256"] {
				t.Errorf("%s: openssl's request reads as %v", ca.kind, req[:3])
			}
			// And a certificate we sign for openssl's request verifies
			// under openssl's root.
			ours := io.ours("x509 sign-request %s server 5 %s %s", block("oreq.pem"), oroot, ca.key)
			write("cross.pem", pemOf("CERTIFICATE", unhex(ours)))
			must(nil, "verify", "-x509_strict", "-CAfile", "oroot.pem", "-verify_ip", "192.0.2.9", "cross.pem")
		}
	})
}

// TestSystemRootsParse reads every certificate of the system's trust
// store, /etc/ssl/certs, with std/x509 and with the openssl command,
// and compares what the two say of each: subject, issuer, serial
// number, validity and SHA-256 fingerprint.
func TestSystemRootsParse(t *testing.T) {
	slow(t, "parses every root certificate of the system")
	t.Parallel()
	opensslPath := opensslCommand(t)
	entries, err := os.ReadDir("/etc/ssl/certs")
	if err != nil {
		t.Skipf("no system trust store: %v", err)
	}
	io := newInterop(t)
	// Every certificate once: the directory holds each root as a file,
	// as a link by its hash, and again in the bundle.
	certs := map[[32]byte][]byte{}
	files := 0
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join("/etc/ssl/certs", e.Name()))
		if err != nil || len(data) > 4<<20 {
			continue
		}
		files++
		for {
			var b *pem.Block
			b, data = pem.Decode(data)
			if b == nil {
				break
			}
			if b.Type == "CERTIFICATE" {
				certs[sha256.Sum256(b.Bytes)] = b.Bytes
			}
		}
	}
	if len(certs) == 0 {
		t.Skip("no certificates in /etc/ssl/certs")
	}
	var sums [][32]byte
	for s := range certs {
		sums = append(sums, s)
	}
	sort.Slice(sums, func(i, j int) bool { return bytes.Compare(sums[i][:], sums[j][:]) < 0 })
	lines := make([]string, len(sums))
	for i, s := range sums {
		lines[i] = "x509 parse " + hex.EncodeToString(certs[s])
	}
	got, err := answers(lines, io.bin)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range sums {
		if !strings.HasPrefix(got[i], "ok ") {
			t.Errorf("certificate %x: %s", s[:8], brief(got[i]))
			continue
		}
		f := strings.Split(strings.TrimPrefix(got[i], "ok "), "|")
		cmd := exec.Command(opensslPath, "x509", "-inform", "DER", "-noout", "-subject", "-issuer", "-serial", "-dates", "-fingerprint", "-sha256",
			"-nameopt", "RFC2253", "-dateopt", "iso_8601")
		cmd.Stdin = bytes.NewReader(certs[s])
		out, err := cmd.Output()
		if err != nil {
			t.Errorf("certificate %x: openssl x509: %v", s[:8], err)
			continue
		}
		want := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			k, v, _ := strings.Cut(line, "=")
			want[k] = v
		}
		date := func(unix string) string {
			var n int64
			fmt.Sscan(unix, &n)
			return time.Unix(n, 0).UTC().Format("2006-01-02 15:04:05Z")
		}
		checks := []struct{ what, ours, theirs string }{
			{"subject", f[1], want["subject"]},
			{"issuer", f[2], want["issuer"]},
			{"serial", strings.ToUpper(f[0]), want["serial"]},
			{"notBefore", date(f[3]), want["notBefore"]},
			{"notAfter", date(f[4]), want["notAfter"]},
			{"fingerprint", strings.ToUpper(f[5]), strings.ReplaceAll(want["sha256 Fingerprint"], ":", "")},
		}
		for _, c := range checks {
			if c.ours != c.theirs {
				t.Errorf("certificate %x: %s is %q here and %q to openssl", s[:8], c.what, c.ours, c.theirs)
			}
		}
		if f[5] != hex.EncodeToString(s[:]) {
			t.Errorf("certificate %x: the fingerprint is not the SHA-256 of the DER", s[:8])
		}
	}
	t.Logf("%d certificates from %d files of /etc/ssl/certs: subject, issuer, serial, validity and fingerprint as openssl x509 prints them", len(sums), files)
}
