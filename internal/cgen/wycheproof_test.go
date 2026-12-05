package cgen

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// wycheproofDir is the directory the Wycheproof tests read:
// $DEOX_WYCHEPROOF, or testdata/wycheproof.
func wycheproofDir() string {
	if dir := os.Getenv("DEOX_WYCHEPROOF"); dir != "" {
		return dir
	}
	return "testdata/wycheproof"
}

// wyMacFiles are the Wycheproof files TestWycheproofMacs runs: the
// operation of testdata/macs.dx and the hash it is over.
var wyMacFiles = []struct{ name, op, hash string }{
	{"hmac_sha1_test.json", "hmac", "sha1"},
	{"hmac_sha224_test.json", "hmac", "sha224"},
	{"hmac_sha256_test.json", "hmac", "sha256"},
	{"hmac_sha384_test.json", "hmac", "sha384"},
	{"hmac_sha512_test.json", "hmac", "sha512"},
	{"hmac_sha512_224_test.json", "hmac", "sha512-224"},
	{"hmac_sha512_256_test.json", "hmac", "sha512-256"},
	{"hmac_sha3_224_test.json", "hmac", "sha3-224"},
	{"hmac_sha3_256_test.json", "hmac", "sha3-256"},
	{"hmac_sha3_384_test.json", "hmac", "sha3-384"},
	{"hmac_sha3_512_test.json", "hmac", "sha3-512"},
	{"hkdf_sha1_test.json", "hkdf", "sha1"},
	{"hkdf_sha256_test.json", "hkdf", "sha256"},
	{"hkdf_sha384_test.json", "hkdf", "sha384"},
	{"hkdf_sha512_test.json", "hkdf", "sha512"},
	{"pbkdf2_hmacsha1_test.json", "pbkdf2", "sha1"},
	{"pbkdf2_hmacsha224_test.json", "pbkdf2", "sha224"},
	{"pbkdf2_hmacsha256_test.json", "pbkdf2", "sha256"},
	{"pbkdf2_hmacsha384_test.json", "pbkdf2", "sha384"},
	{"pbkdf2_hmacsha512_test.json", "pbkdf2", "sha512"},
	{"kmac128_no_customization_test.json", "kmac128", ""},
	{"kmac256_no_customization_test.json", "kmac256", ""},
}

// wyCounterFile is the file of ChaCha20 and XChaCha20 at the edges of
// the block counter, which TestWycheproofChaCha20Counter runs.
const wyCounterFile = "chacha20_counter_test.json"

// wyByTable are the Wycheproof files, by the start of their names,
// that a std package's tests run from a table a script wrote from
// them, rather than a test of this package from the directory.
var wyByTable = []struct{ prefix, table string }{
	{"mlkem_", "std/crypto/mlkem/vectors_test.dx, by scripts/crypto_vectors.py pq"},
	{"mldsa_44_sign_", "std/crypto/mldsa/vectors_test.dx, by scripts/crypto_vectors.py mldsa"},
	{"mldsa_65_sign_", "std/crypto/mldsa/vectors_test.dx, by scripts/crypto_vectors.py mldsa"},
	{"mldsa_87_sign_", "std/crypto/mldsa/vectors_test.dx, by scripts/crypto_vectors.py mldsa"},
	{"x448_test.json", "std/crypto/x448/vectors_test.dx, by scripts/crypto_vectors.py c448"},
	{"ed448_test.json", "std/crypto/ed448/vectors_test.dx, by scripts/crypto_vectors.py c448"},
	{"hpke_", "std/crypto/hpke/vectors_test.dx, by scripts/crypto_vectors.py hpke"},
}

// wyNotRun are the Wycheproof files no test runs, by the start of
// their names, and why. A file of testvectors_v1 that no test runs
// and no entry names fails TestWycheproofLedger, and so does an entry
// that names no file: taking a newer Wycheproof is where a new file is
// either run or given its reason here.
var wyNotRun = []struct {
	prefixes []string
	why      string
}{
	{[]string{"a128cbc_hs256_", "a192cbc_hs384_", "a256cbc_hs512_"}, "AES-CBC with HMAC-SHA2 as one AEAD (JWE, RFC 7518): std has the halves, not the construction"},
	{[]string{"aead_aes_siv_cmac_", "aes_siv_cmac_", "aes_cmac_"}, "AES-CMAC and AES-SIV: no package"},
	{[]string{"aegis128L_", "aegis128_", "aegis256_"}, "AEGIS: no package"},
	{[]string{"aes_ccm_", "aes_eax_", "aes_xts_"}, "AES in CCM, EAX and XTS: aes has ECB, CBC and CTR, aesgcm GCM and aesgcmsiv GCM-SIV"},
	{[]string{"aes_gmac_"}, "GMAC: aesgcm has no function for it; the cases would be GCM over an empty plaintext, not yet run"},
	{[]string{"aes_ff1_"}, "FF1 format-preserving encryption: no package"},
	{[]string{"aria_", "camellia_", "seed_", "sm4_", "hmac_sm3_"}, "ARIA, Camellia, SEED, SM4 and SM3: no package"},
	{[]string{"ascon"}, "Ascon: no package"},
	{[]string{"bls_"}, "BLS signatures: no package"},
	{[]string{"c2sp_chunked_encryption_"}, "C2SP chunked encryption: a format std does not implement"},
	{[]string{"dsa_"}, "DSA: no package"},
	{[]string{"ec_prime_order_curves_"}, "curves given by their parameters: ecdsa and ecdh name theirs"},
	{[]string{"ecdh_brainpool", "ecdh_secp224r1", "ecdh_secp256k1", "ecdh_sect", "ecdsa_brainpool", "ecdsa_secp160", "ecdsa_secp192", "ecdsa_secp224", "ecdsa_secp256k1"},
		"curves ecdsa and ecdh do not offer: they have P-256, P-384 and P-521"},
	{[]string{"x448_asn_", "x448_jwk_", "x448_pem_"}, "X448 keys in DER, PEM and JWK: testdata/pubkey.dx reads x25519's, not yet x448's, and std has no JOSE"},
	{[]string{"json_web_"}, "JOSE: no package"},
	{[]string{"morus"}, "MORUS: no package"},
	{[]string{"pbes2_"}, "PBES2 (PKCS #5 encryption): std has PBKDF2 and AES-CBC, not the scheme"},
	{[]string{"primality_"}, "a primality test: math/bigint's is_prime, not yet run"},
	{[]string{"ristretto255_"}, "ristretto255: no package"},
	{[]string{"siphash"}, "SipHash: no package"},
	{[]string{"vmac_"}, "VMAC: no package"},
	{[]string{"xchacha20_poly1305_secretstream_"}, "libsodium's secretstream: a format std does not implement"},
}

// wyLedger sorts the names of a Wycheproof directory into the files a
// test runs and those wyNotRun gives a reason for, and returns what
// does not fit: a file in neither, and a file a test runs by name or
// an entry of wyNotRun that matches nothing in the directory.
func wyLedger(names []string) (run, notRun int, problems []string) {
	byName := map[string]bool{wyCounterFile: true}
	for _, f := range wyCipherFiles {
		byName[f.name] = true
	}
	for _, f := range wyMacFiles {
		byName[f.name] = true
	}
	for _, f := range wyMLDSAFiles {
		byName[f.name] = true
	}
	present := map[string]bool{}
	used := map[string]bool{}
	for _, name := range names {
		if !strings.HasSuffix(name, "_test.json") {
			continue
		}
		present[name] = true
		if byName[name] {
			run++
			continue
		}
		matched := false
		for _, p := range wyPublicKeyPatterns {
			if ok, _ := filepath.Match(p+"test.json", name); ok {
				used[p] = true
				matched = true
				break
			}
		}
		for _, b := range wyByTable {
			if !matched && strings.HasPrefix(name, b.prefix) {
				used[b.prefix] = true
				matched = true
			}
		}
		if matched {
			run++
			continue
		}
		for _, e := range wyNotRun {
			for _, p := range e.prefixes {
				if strings.HasPrefix(name, p) {
					used[p] = true
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if matched {
			notRun++
			continue
		}
		problems = append(problems, fmt.Sprintf("%s: no test runs it and wyNotRun gives no reason", name))
	}
	for name := range byName {
		if !present[name] {
			problems = append(problems, fmt.Sprintf("%s: a test runs it by name and the directory has no such file", name))
		}
	}
	for _, p := range wyPublicKeyPatterns {
		if !used[p] {
			problems = append(problems, fmt.Sprintf("%stest.json: TestWycheproofPublicKey reads it and the directory has no such file", p))
		}
	}
	for _, b := range wyByTable {
		if !used[b.prefix] {
			problems = append(problems, fmt.Sprintf("%s*: %s is written from them and the directory has none", b.prefix, b.table))
		}
	}
	for _, e := range wyNotRun {
		for _, p := range e.prefixes {
			if !used[p] {
				problems = append(problems, fmt.Sprintf("%s*: wyNotRun gives a reason for files the directory does not have", p))
			}
		}
	}
	sort.Strings(problems)
	return run, notRun, problems
}

// TestWycheproofLedger holds every file of Wycheproof's
// testvectors_v1 to a test that runs it or a reason in wyNotRun.
func TestWycheproofLedger(t *testing.T) {
	dir := wycheproofDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("no Wycheproof test vectors in %s: set DEOX_WYCHEPROOF to testvectors_v1 of github.com/C2SP/wycheproof", dir)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	run, notRun, problems := wyLedger(names)
	for _, p := range problems {
		t.Error(p)
	}
	t.Logf("%d files run, %d not run, each with its reason", run, notRun)
}

// TestWycheproofLedgerRefuses shows the ledger failing as it should,
// on lists of names: one more file than the lists know of, one fewer
// than a test runs, and none for an entry of wyNotRun.
func TestWycheproofLedgerRefuses(t *testing.T) {
	var all []string
	for _, f := range wyCipherFiles {
		all = append(all, f.name)
	}
	for _, f := range wyMacFiles {
		all = append(all, f.name)
	}
	for _, f := range wyMLDSAFiles {
		all = append(all, f.name)
	}
	all = append(all, wyCounterFile)
	for _, p := range wyPublicKeyPatterns {
		all = append(all, strings.TrimSuffix(p, "*")+"test.json")
	}
	for _, e := range wyNotRun {
		for _, p := range e.prefixes {
			all = append(all, p+"x_test.json")
		}
	}
	for _, b := range wyByTable {
		all = append(all, b.prefix+"x_test.json")
	}
	if _, _, problems := wyLedger(all); len(problems) != 0 {
		t.Fatalf("a directory of exactly the files the lists name: %q", problems)
	}
	without := func(name string) []string {
		var out []string
		for _, n := range all {
			if n != name {
				out = append(out, n)
			}
		}
		return out
	}
	for _, c := range []struct {
		names []string
		want  string
	}{
		{append(append([]string(nil), all...), "sha256_test.json"), "sha256_test.json: no test runs it"},
		{without("hmac_sha256_test.json"), "hmac_sha256_test.json: a test runs it by name"},
		{without("x25519_test.json"), "x25519_*test.json: TestWycheproofPublicKey reads it"},
		{without("dsa_x_test.json"), "dsa_*: wyNotRun gives a reason for files the directory does not have"},
		{without("mlkem_x_test.json"), "mlkem_*: std/crypto/mlkem/vectors_test.dx"},
		{without("mldsa_65_sign_x_test.json"), "mldsa_65_sign_*: std/crypto/mldsa/vectors_test.dx"},
		{without("mldsa_87_verify_test.json"), "mldsa_87_verify_test.json: a test runs it by name"},
	} {
		_, _, problems := wyLedger(c.names)
		if len(problems) != 1 || !strings.HasPrefix(problems[0], c.want) {
			t.Errorf("want one problem starting %q, got %q", c.want, problems)
		}
	}
}

// wyKeyed is the part of a Wycheproof file of MACs and key derivations
// that TestWycheproofMacs reads.
type wyKeyed struct {
	NumberOfTests int `json:"numberOfTests"`
	TestGroups    []struct {
		TagSize int `json:"tagSize"`
		Tests   []struct {
			TcID           int      `json:"tcId"`
			Flags          []string `json:"flags"`
			Key            string   `json:"key"`
			Msg            string   `json:"msg"`
			Tag            string   `json:"tag"`
			IKM            string   `json:"ikm"`
			Salt           string   `json:"salt"`
			Info           string   `json:"info"`
			Size           int      `json:"size"`
			OKM            string   `json:"okm"`
			Password       string   `json:"password"`
			IterationCount int      `json:"iterationCount"`
			DKLen          int      `json:"dkLen"`
			DK             string   `json:"dk"`
			Result         string   `json:"result"`
		} `json:"tests"`
	} `json:"testGroups"`
}

// TestWycheproofMacs runs Wycheproof's files for HMAC, HKDF, PBKDF2
// and KMAC through testdata/macs.dx. A valid case must give the file's
// answer: HMAC's tag may be the head of the full one, of the group's
// tagSize. An invalid MAC case is a tag with something changed, which
// the right tag must differ from; an invalid key derivation asks for
// more output than the function defines, which must be refused.
func TestWycheproofMacs(t *testing.T) {
	slow(t, "runs the Wycheproof vectors")
	t.Parallel()
	needCC(t)
	dir := wycheproofDir()
	if _, err := os.Stat(filepath.Join(dir, wyMacFiles[0].name)); err != nil {
		t.Skipf("no Wycheproof test vectors in %s: set DEOX_WYCHEPROOF to testvectors_v1 of github.com/C2SP/wycheproof", dir)
	}
	src, err := os.ReadFile("testdata/macs.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "macs.dx", src)
	for _, file := range wyMacFiles {
		t.Run(file.name, func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile(filepath.Join(dir, file.name))
			if err != nil {
				t.Fatal(err)
			}
			var w wyKeyed
			if err := json.Unmarshal(raw, &w); err != nil {
				t.Fatalf("%s: %v", file.name, err)
			}
			type check struct {
				id, result, want string
				tagLen           int
			}
			var lines []string
			var checks []check
			for _, g := range w.TestGroups {
				for _, c := range g.Tests {
					id := fmt.Sprintf("case %d (%s)", c.TcID, strings.Join(c.Flags, ","))
					var line, want string
					tagLen := 0
					switch file.op {
					case "hmac":
						line = strings.Join([]string{"hmac", file.hash, hexField(c.Key), hexField(c.Msg)}, " ")
						want, tagLen = c.Tag, g.TagSize/8
					case "kmac128", "kmac256":
						line = strings.Join([]string{file.op, hexField(c.Key), hexField(c.Msg), fmt.Sprint(g.TagSize / 8)}, " ")
						want = c.Tag
					case "hkdf":
						line = strings.Join([]string{"hkdf", file.hash, hexField(c.IKM), hexField(c.Salt), hexField(c.Info), fmt.Sprint(c.Size)}, " ")
						want = c.OKM
					case "pbkdf2":
						line = strings.Join([]string{"pbkdf2", file.hash, hexField(c.Password), hexField(c.Salt), fmt.Sprint(c.IterationCount), fmt.Sprint(c.DKLen)}, " ")
						want = c.DK
					}
					lines = append(lines, line)
					checks = append(checks, check{id, c.Result, want, tagLen})
				}
			}
			if len(checks) != w.NumberOfTests {
				t.Errorf("%d cases read of %d", len(checks), w.NumberOfTests)
			}
			got, err := answers(lines, bin)
			if err != nil {
				t.Fatal(err)
			}
			counts := map[string]int{}
			for i, c := range checks {
				g := strings.TrimSpace(got[i])
				out, ok := strings.CutPrefix(g, "ok ")
				if ok && c.tagLen > 0 && len(out) >= 2*c.tagLen {
					out = out[:2*c.tagLen]
				}
				mac := file.op != "hkdf" && file.op != "pbkdf2"
				switch {
				case c.result == "valid" && ok && out == c.want:
				case c.result == "invalid" && mac && ok && out != c.want:
				case c.result == "invalid" && !mac && strings.HasPrefix(g, "err "):
				default:
					t.Errorf("%s is %s and macs answered %s for %s", c.id, c.result, brief(g), brief(c.want))
					continue
				}
				counts[c.result]++
			}
			t.Logf("%d cases: %d valid, %d invalid, each as the file says", len(checks), counts["valid"], counts["invalid"])
		})
	}
}

// TestWycheproofChaCha20Counter runs Wycheproof's file of ChaCha20 and
// XChaCha20 at the edges of the block counter through testdata/crypt.dx.
// The counter of chacha20 is 32 bits, as RFC 8439's is, for XChaCha20
// too, where libsodium, which the file is from, has 64: a case that
// starts past 2^32 - 1 is outside the package's API and not run, and one
// whose keystream would carry into bit 32 must be refused, where the
// file wants the carry. Every other case must give the file's answer.
func TestWycheproofChaCha20Counter(t *testing.T) {
	slow(t, "runs the Wycheproof vectors")
	t.Parallel()
	needCC(t)
	raw, err := os.ReadFile(filepath.Join(wycheproofDir(), wyCounterFile))
	if err != nil {
		t.Skipf("no Wycheproof test vectors in %s: set DEOX_WYCHEPROOF to testvectors_v1 of github.com/C2SP/wycheproof", wycheproofDir())
	}
	var w struct {
		NumberOfTests int `json:"numberOfTests"`
		TestGroups    []struct {
			Algorithm string `json:"algorithm"`
			Tests     []struct {
				TcID           int      `json:"tcId"`
				Flags          []string `json:"flags"`
				Key            string   `json:"key"`
				IV             string   `json:"iv"`
				InitialCounter string   `json:"initialCounter"`
				Msg            string   `json:"msg"`
				CT             string   `json:"ct"`
				Result         string   `json:"result"`
			} `json:"tests"`
		} `json:"testGroups"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	type check struct{ id, want string }
	var lines []string
	var checks []check
	read, outside := 0, 0
	for _, g := range w.TestGroups {
		alg := map[string]string{"ChaCha20-IETF": "chacha20", "XChaCha20": "xchacha20"}[g.Algorithm]
		if alg == "" {
			t.Fatalf("a group of %s, which the test does not know", g.Algorithm)
		}
		for _, c := range g.Tests {
			read++
			id := fmt.Sprintf("%s case %d (%s)", g.Algorithm, c.TcID, strings.Join(c.Flags, ","))
			b, err := hex.DecodeString(c.InitialCounter)
			if err != nil || len(b) > 8 {
				t.Fatalf("%s: the counter %q", id, c.InitialCounter)
			}
			var le [8]byte
			copy(le[:], b)
			counter := binary.LittleEndian.Uint64(le[:])
			if counter > 0xFFFF_FFFF {
				outside++
				continue
			}
			blocks := (uint64(len(c.Msg)/2) + 63) / 64
			want := "ok " + c.CT
			if c.Result == "invalid" || counter+blocks > 1<<32 {
				want = "err too-long"
			}
			lines = append(lines, strings.Join([]string{alg, "xor", hexField(c.Key), hexField(c.IV), fmt.Sprintf("%08x", counter), hexField(c.Msg)}, " "))
			checks = append(checks, check{id, want})
		}
	}
	if read != w.NumberOfTests {
		t.Errorf("%d cases read of %d", read, w.NumberOfTests)
	}
	got, err := answers(lines, buildCrypt(t))
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range checks {
		if g := strings.TrimSpace(got[i]); g != strings.TrimSpace(c.want) {
			t.Errorf("%s: crypt answered %s, not %s", c.id, brief(g), brief(c.want))
		}
	}
	t.Logf("%d cases: %d run, %d with a counter past 32 bits not run", read, len(checks), outside)
}
