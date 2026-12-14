package cgen

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"

	"github.com/poolpOrg/deox/internal/target"
)

// haveLibcrypto reports whether the C compiler can link libcrypto, by
// linking an empty program against it.
func haveLibcrypto(t *testing.T) bool {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "probe.c")
	if err := os.WriteFile(src, []byte("int main(void) { return 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Where this machine keeps OpenSSL, as the driver finds it
	// (Homebrew's is off the default path on macOS).
	args := append([]string{"-o", filepath.Join(dir, "probe"+target.Host().ExeSuffix()), src}, target.HostLibraryFlags([]string{"crypto"})...)
	return exec.Command(target.HostCCEnv(target.OnPath), append(args, "-lcrypto")...).Run() == nil
}

// buildPubkey compiles testdata/pubkey.dx, which links libcrypto.
func buildPubkey(t *testing.T) string {
	t.Helper()
	needCC(t)
	if !haveLibcrypto(t) {
		t.Skip("rsa, ecdsa, ecdh and x509 bind libcrypto and this machine has none to link")
	}
	src, err := os.ReadFile("testdata/pubkey.dx")
	if err != nil {
		t.Fatal(err)
	}
	return compile(t, "pubkey.dx", src)
}

// hexField is a field of a pubkey line: hex, or - for nothing.
func hexField(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// textField is a text as a field of a pubkey line.
func textField(s string) string {
	return hexField(hex.EncodeToString([]byte(s)))
}

// libcryptoHash is the name libcrypto knows a Wycheproof hash by.
func libcryptoHash(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.Replace(s, "SHA-", "sha", 1)), "/", "-")
}

// wyCurve is the name pubkey takes for a Wycheproof curve.
func wyCurve(s string) string {
	switch s {
	case "secp256r1", "P-256":
		return "P-256"
	case "secp384r1", "P-384":
		return "P-384"
	case "secp521r1", "P-521":
		return "P-521"
	}
	return s
}

// wyScalar is a private key as Wycheproof writes one, the contents of
// an INTEGER in hex, at the width of its curve.
func wyScalar(s, curve string) string {
	width := map[string]int{"P-256": 64, "P-384": 96, "P-521": 132}[curve]
	for len(s) > width && strings.HasPrefix(s, "00") {
		s = s[2:]
	}
	if len(s)%2 == 1 {
		s = "0" + s
	}
	for len(s) < width {
		s = "00" + s
	}
	return s
}

// wyCase is one case of a Wycheproof file: the line for pubkey and what
// its answer must be when the case is valid.
type wyCase struct {
	id, result, line string
	flags            []string
	// want is the answer of a valid case; an invalid one must be
	// answered `ok false` or `err`.
	want string
}

// wyCases reads the cases of a file, or says why the file is not run.
func wyCases(raw []byte) (cases []wyCase, skip string, err error) {
	var w struct {
		NumberOfTests int `json:"numberOfTests"`
		TestGroups    []map[string]json.RawMessage
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, "", err
	}
	str := func(m map[string]json.RawMessage, k string) string {
		var s string
		if raw, ok := m[k]; ok {
			if json.Unmarshal(raw, &s) != nil {
				// A number where a string is usual: sLen, keySize.
				s = strings.Trim(string(raw), `"`)
			}
		}
		return s
	}
	for _, g := range w.TestGroups {
		kind := str(g, "type")
		switch kind {
		case "EddsaToXdh":
			return nil, "the library does not convert an Ed25519 key to an X25519 one", nil
		case "RsassaPkcs1Generate":
			return nil, "these give a private key and the signature it must make; the driver verifies signatures, and signing is compared with the references in TestPublicKeyInterop", nil
		}
		var tests []map[string]json.RawMessage
		if err := json.Unmarshal(g["tests"], &tests); err != nil {
			return nil, "", err
		}
		hash, mgf := libcryptoHash(str(g, "sha")), libcryptoHash(str(g, "mgfSha"))
		if strings.HasPrefix(hash, "shake") {
			return nil, "ECDSA over an extendable-output function is not something libcrypto's EVP layer signs or this library offers", nil
		}
		for _, c := range tests {
			var flags []string
			json.Unmarshal(c["flags"], &flags)
			wc := wyCase{id: str(c, "tcId"), result: str(c, "result"), flags: flags}
			f := func(k string) string { return hexField(str(c, k)) }
			switch kind {
			case "EddsaVerify":
				var pk struct {
					PK string `json:"pk"`
				}
				json.Unmarshal(g["publicKey"], &pk)
				wc.line, wc.want = fmt.Sprintf("ed25519 verify %s %s %s", pk.PK, f("msg"), f("sig")), "ok true"
			case "XdhComp":
				wc.line, wc.want = fmt.Sprintf("x25519 shared %s %s", f("private"), f("public")), "ok "+str(c, "shared")
			case "XdhAsnComp":
				// The keys in DER: both must decode, then the same.
				wc.line = "x25519 shared-der " + f("private") + " " + f("public")
				wc.want = "ok " + str(c, "shared")
			case "XdhPemComp":
				wc.line = "x25519 shared-pem " + textField(str(c, "private")) + " " + textField(str(c, "public"))
				wc.want = "ok " + str(c, "shared")
			case "RsassaPkcs1Verify":
				wc.line, wc.want = fmt.Sprintf("rsa verify-pkcs1 %s %s %s %s", hash, str(g, "publicKeyDer"), f("msg"), f("sig")), "ok true"
			case "RsassaPssVerify", "RsassaPssWithParametersVerify":
				wc.line = fmt.Sprintf("rsa verify-pss %s %s %s %s %s %s", hash, mgf, str(g, "sLen"), str(g, "publicKeyDer"), f("msg"), f("sig"))
				wc.want = "ok true"
			case "RsaesOaepDecrypt":
				wc.line = fmt.Sprintf("rsa decrypt-oaep %s %s %s %s %s", hash, mgf, str(g, "privateKeyPkcs8"), f("label"), f("ct"))
				wc.want = "ok " + hexField(str(c, "msg"))
			case "RsaesPkcs1Decrypt":
				return nil, "PKCS #1 v1.5 encryption is left out of std/crypto/rsa on purpose", nil
			case "EcdsaVerify":
				wc.line, wc.want = fmt.Sprintf("ecdsa verify %s %s %s %s", hash, str(g, "publicKeyDer"), f("msg"), f("sig")), "ok true"
			case "EcdsaP1363Verify":
				wc.line, wc.want = fmt.Sprintf("ecdsa verify-raw %s %s %s %s", hash, str(g, "publicKeyDer"), f("msg"), f("sig")), "ok true"
			case "EcdhTest":
				curve := wyCurve(str(g, "curve"))
				wc.line = fmt.Sprintf("ecdh shared-spki %s %s %s", curve, wyScalar(str(c, "private"), curve), f("public"))
				wc.want = "ok " + str(c, "shared")
			case "EcdhEcpointTest":
				curve := wyCurve(str(g, "curve"))
				wc.line = fmt.Sprintf("ecdh shared %s %s %s", curve, wyScalar(str(c, "private"), curve), f("public"))
				wc.want = "ok " + str(c, "shared")
			case "EcdhPemTest":
				wc.line = "ecdh shared-pem " + textField(str(c, "private")) + " " + textField(str(c, "public"))
				wc.want = "ok " + str(c, "shared")
			case "EcdhWebcryptoTest", "XdhJwkComp":
				return nil, "the keys are JWKs, which the library does not read", nil
			default:
				return nil, "", fmt.Errorf("a group of type %q", kind)
			}
			if wySignature[kind] && !wySignatureHash[hash] {
				// pkey signs and verifies over strong hashes only:
				// every case over SHA-1, SHA-224 or SHA-512/224, valid
				// for the file, must be refused here.
				wc.result, wc.want = "invalid", ""
			}
			cases = append(cases, wc)
		}
	}
	if len(cases) != w.NumberOfTests {
		return nil, "", fmt.Errorf("%d cases read of %d", len(cases), w.NumberOfTests)
	}
	return cases, "", nil
}

// wySignature are the group types that verify a signature, and
// wySignatureHash the hashes pkey makes and checks signatures with.
var (
	wySignature     = map[string]bool{"RsassaPkcs1Verify": true, "RsassaPssVerify": true, "RsassaPssWithParametersVerify": true, "EcdsaVerify": true, "EcdsaP1363Verify": true}
	wySignatureHash = map[string]bool{"sha256": true, "sha384": true, "sha512": true, "sha512-256": true, "sha3-224": true, "sha3-256": true, "sha3-384": true, "sha3-512": true}
)

// wyException is a class of cases whose outcome is not the one the file
// states, and why that is right, or at least known.
type wyException struct {
	// file is a prefix of the file's name, flag a flag of the case.
	file, flag string
	// accepted is what happens to the cases of the class.
	accepted bool
	why      string
}

// wyExceptions lists every class of Wycheproof cases whose outcome
// differs from the file's "valid" or "invalid", and every class of
// "acceptable" ones with the side taken. A case outside these classes
// that is not as its file says fails the test.
var wyExceptions = []wyException{
	{"x25519_", "Twist", true, "RFC 7748 computes with any 32 bytes, and a point on the twist is safe by the design of the curve"},
	{"x25519_", "NonCanonicalPublic", true, "RFC 7748 §5 takes a u of p or more and reduces it"},
	{"x25519_", "ZeroSharedSecret", false, "a peer's key of low order gives a secret of zeros, which RFC 7748 §6.1 has a protocol refuse"},
	{"ed25519_", "MixedOrderPublicKey", true, "the equation without the cofactor holds for these, and the key is not of small order"},
	{"ed25519_", "SmallOrderPublicKey", false, "a public key of small order is refused: some signature verifies under it for every message"},
	{"rsa_signature_", "MissingNull", false, "a DigestInfo without the NULL parameters of its hash is not what PKCS #1 writes; libcrypto refuses it"},
	{"rsa_oaep_misc", "SmallIntegerCiphertext", true, "a ciphertext whose number is small still decrypts: libcrypto takes it at the length of the modulus"},
	{"ecdh_", "InvalidAsn", false, "a SubjectPublicKeyInfo that is not DER is refused, by the library or by the comparison with its own encoding"},
	{"ecdh_", "InvalidPem", false, "the same keys in PEM"},
	{"ecdh_", "UnnamedCurve", false, "a key that spells out its curve's parameters instead of naming the curve is refused"},
	{"ecdh_", "CompressedPublic", true, "a compressed point is a point: the library expands it"},
	{"ecdh_", "CompressedPoint", true, "a compressed point is a point: the library expands it"},
}

// wyPublicKeyPatterns are the Wycheproof files TestWycheproofPublicKey
// reads, each followed by "test.json".
var wyPublicKeyPatterns = []string{"x25519_*", "ed25519_*", "rsa_*", "ecdsa_secp256r1_*", "ecdsa_secp384r1_*", "ecdsa_secp521r1_*",
	"ecdh_secp256r1_*", "ecdh_secp384r1_*", "ecdh_secp521r1_*"}

// TestWycheproofPublicKey runs Project Wycheproof's files for the
// public-key packages through testdata/pubkey.dx: x25519 and ed25519,
// which are written in the language, and RSA signatures (PKCS #1 v1.5
// and PSS), RSA-OAEP, ECDSA in both signature encodings and ECDH on
// the three NIST curves, which go through libcrypto and whose cases
// test the glue: the strictness of the encodings, the parameters
// handed over, the mapping of failures to values. Every valid case
// must give the answer of the file and every invalid one be refused;
// the cases the files call acceptable, and the few classes where the
// library is known to differ, are listed in wyExceptions with the
// reason. The files are found as TestWycheproof finds them.
func TestWycheproofPublicKey(t *testing.T) {
	slow(t, "runs the Wycheproof vectors")
	t.Parallel()
	dir := os.Getenv("DEOX_WYCHEPROOF")
	if dir == "" {
		dir = "testdata/wycheproof"
	}
	var files []string
	for _, pattern := range wyPublicKeyPatterns {
		m, _ := filepath.Glob(filepath.Join(dir, pattern+"test.json"))
		files = append(files, m...)
	}
	if len(files) == 0 {
		t.Skipf("no Wycheproof test vectors in %s: set DEOX_WYCHEPROOF to testvectors_v1 of github.com/C2SP/wycheproof", dir)
	}
	bin := buildPubkey(t)
	sort.Strings(files)
	total := map[string]int{}
	classes := map[string]int{}
	for _, path := range files {
		name := filepath.Base(path)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		cases, skip, err := wyCases(raw)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if skip != "" {
			t.Logf("%s: not run: %s", name, skip)
			total["files not run"]++
			continue
		}
		lines := make([]string, len(cases))
		for i, c := range cases {
			lines[i] = c.line
		}
		got, err := answers(lines, bin)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		total["files"]++
		counts := map[string]int{}
		for i, c := range cases {
			g := strings.TrimSpace(got[i])
			accepted := g == c.want
			refused := g == "ok false" || strings.HasPrefix(g, "err ")
			if !accepted && !refused {
				t.Errorf("%s case %s (%s): answered %s, which is neither %s nor a refusal", name, c.id, strings.Join(c.flags, ","), brief(g), brief(c.want))
				continue
			}
			counts[c.result]++
			total[c.result]++
			if (c.result == "valid" && accepted) || (c.result == "invalid" && refused) {
				total[c.result+" as the file says"]++
				continue
			}
			// Acceptable, or not as the file says: it must be of a
			// listed class.
			known := false
			for _, e := range wyExceptions {
				if !strings.HasPrefix(name, e.file) || e.accepted != accepted {
					continue
				}
				for _, flag := range c.flags {
					if flag == e.flag {
						known = true
					}
				}
				if known {
					classes[fmt.Sprintf("%s %s, %s: %s", e.file, e.flag, c.result, map[bool]string{true: "accepted", false: "refused"}[accepted])]++
					break
				}
			}
			if !known {
				t.Errorf("%s case %s (%s) is %s and was %s: %s", name, c.id, strings.Join(c.flags, ","), c.result,
					map[bool]string{true: "accepted", false: "refused"}[accepted], brief(g))
			}
		}
		t.Logf("%s: %d cases: %d valid, %d invalid, %d acceptable", name, len(cases), counts["valid"], counts["invalid"], counts["acceptable"])
	}
	t.Logf("%d files run, %d not run; %d cases: %d valid, of which %d accepted; %d invalid, of which %d refused; %d acceptable",
		total["files"], total["files not run"], total["valid"]+total["invalid"]+total["acceptable"],
		total["valid"], total["valid as the file says"], total["invalid"], total["invalid as the file says"], total["acceptable"])
	var names []string
	for c := range classes {
		names = append(names, c)
	}
	sort.Strings(names)
	for _, c := range names {
		t.Logf("%4d  %s", classes[c], c)
	}
}

// TestLibcryptoLinkedOnlyWhenImported checks the line the public-key
// packages are drawn along: x25519, ed25519 and pem are written in the
// language and link nothing, and only a program that imports rsa,
// ecdsa, ecdh, x509 or pkey links libcrypto.
func TestLibcryptoLinkedOnlyWhenImported(t *testing.T) {
	links := func(imports ...string) []string {
		t.Helper()
		var src strings.Builder
		for _, name := range imports {
			fmt.Fprintf(&src, "import %q\n", name)
		}
		src.WriteString("\nfn main() {\n    println(\"ok\")\n}\n")
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "links.dx", []byte(src.String()))
		// An import nothing uses is an error of its own; the links are
		// known all the same.
		for _, e := range errs {
			if !strings.Contains(e.Error(), "imported and not used") && !strings.Contains(e.Error(), "unused") {
				t.Fatalf("check: %v", e)
			}
		}
		if info == nil {
			t.Fatalf("no information for a program that imports %v", imports)
		}
		return Links(info)
	}
	if libs := links("crypto/x25519", "crypto/ed25519", "crypto/curve25519", "encoding/pem"); slices.Contains(libs, "crypto") || slices.Contains(libs, "ssl") {
		t.Errorf("a program that imports x25519, ed25519 and pem links %v", libs)
	}
	for _, name := range []string{"crypto/rsa", "crypto/ecdsa", "crypto/ecdh", "crypto/x509", "crypto/pkey"} {
		libs := links(name)
		if !slices.Contains(libs, "crypto") {
			t.Errorf("a program that imports %s links %v, without libcrypto", name, libs)
		}
		if slices.Contains(libs, "ssl") {
			t.Errorf("a program that imports %s links libssl", name)
		}
	}
}
