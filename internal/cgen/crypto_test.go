package cgen

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pyCrypt answers the lines testdata/crypt.dx takes, in the same form,
// with OpenSSL through Python's cryptography module and, for
// XChaCha20-Poly1305, libsodium through PyNaCl. A line it has no
// library for is answered `skip`.
const pyCrypt = `import sys
from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives import padding, poly1305
from cryptography.hazmat.primitives.ciphers import Cipher, algorithms, modes
from cryptography.hazmat.primitives.ciphers.aead import AESGCM, ChaCha20Poly1305

try:
    from nacl import bindings as sodium
except ImportError:
    sodium = None


def field(s):
    return b"" if s == "-" else bytes.fromhex(s)


def run(alg, op, key, nonce, aad, data):
    if alg in ("chacha20poly1305", "aesgcm"):
        a = ChaCha20Poly1305(key) if alg == "chacha20poly1305" else AESGCM(key)
        if op == "seal":
            return a.encrypt(nonce, data, aad)
        return a.decrypt(nonce, data, aad)
    if alg == "xchacha20poly1305":
        if sodium is None:
            return None
        if op == "seal":
            return sodium.crypto_aead_xchacha20poly1305_ietf_encrypt(data, aad, nonce, key)
        try:
            return sodium.crypto_aead_xchacha20poly1305_ietf_decrypt(data, aad, nonce, key)
        except Exception:
            raise InvalidTag
    if alg == "aesctr":
        e = Cipher(algorithms.AES(key), modes.CTR(nonce)).encryptor()
        return e.update(data) + e.finalize()
    if alg == "aescbc":
        c = Cipher(algorithms.AES(key), modes.CBC(nonce))
        if op == "encrypt":
            p = padding.PKCS7(128).padder()
            e = c.encryptor()
            return e.update(p.update(data) + p.finalize()) + e.finalize()
        d = c.decryptor()
        u = padding.PKCS7(128).unpadder()
        try:
            return u.update(d.update(data) + d.finalize()) + u.finalize()
        except ValueError:
            return "err padding"
    if alg == "chacha20":
        counter = int.from_bytes(aad, "big")
        e = Cipher(algorithms.ChaCha20(key, counter.to_bytes(4, "little") + nonce), None).encryptor()
        return e.update(data)
    if alg == "poly1305":
        return poly1305.Poly1305.generate_tag(key, data)
    raise SystemExit("unknown algorithm " + alg)


for line in sys.stdin:
    f = line.split()
    if len(f) != 6:
        continue
    try:
        out = run(f[0], f[1], *[field(x) for x in f[2:]])
    except InvalidTag:
        out = "err authentication"
    if out is None:
        print("skip")
    elif isinstance(out, str):
        print(out)
    else:
        print("ok " + out.hex())
`

// cryptLine is one line of crypt's input: an operation of an algorithm
// on a key, a nonce, associated data and data.
func cryptLine(alg, op string, key, nonce, aad, data []byte) string {
	f := func(b []byte) string {
		if len(b) == 0 {
			return "-"
		}
		return hex.EncodeToString(b)
	}
	return strings.Join([]string{alg, op, f(key), f(nonce), f(aad), f(data)}, " ")
}

// answers feeds lines to a program that answers each with one line.
func answers(lines []string, name string, args ...string) ([]string, error) {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w\n%s", filepath.Base(name), err, stderr.String())
	}
	got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(got) != len(lines) {
		return nil, fmt.Errorf("%s answered %d lines with %d", filepath.Base(name), len(lines), len(got))
	}
	return got, nil
}

// brief shortens a line of megabytes of hex for an error message.
func brief(s string) string {
	if len(s) > 160 {
		return s[:160] + fmt.Sprintf("... (%d bytes)", len(s))
	}
	return s
}

// buildCrypt compiles testdata/crypt.dx.
func buildCrypt(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile("testdata/crypt.dx")
	if err != nil {
		t.Fatal(err)
	}
	return compile(t, "crypt.dx", src)
}

// TestCryptoInterop checks the ciphers of the standard library against
// OpenSSL, through Python's cryptography module and through the
// openssl command, and against libsodium through PyNaCl, whichever are
// installed: the same keys and messages of awkward sizes, with and
// without associated data, must seal to the same bytes, and what
// either side sealed, tampered with or not, must open the same way on
// the other.
func TestCryptoInterop(t *testing.T) {
	slow(t, "compares the ciphers with OpenSSL and python")
	t.Parallel()
	needCC(t)
	pythonPath, _ := exec.LookPath("python3")
	if pythonPath != "" {
		if err := exec.Command(pythonPath, "-I", "-c", "import cryptography").Run(); err != nil {
			pythonPath = ""
		}
	}
	opensslPath, _ := exec.LookPath("openssl")
	if pythonPath == "" && opensslPath == "" {
		t.Skip("neither python3 with the cryptography module nor openssl is installed")
	}
	bin := buildCrypt(t)
	rng := rand.New(rand.NewSource(2026))
	random := func(n int) []byte {
		b := make([]byte, n)
		rng.Read(b)
		return b
	}

	t.Run("python", func(t *testing.T) {
		if pythonPath == "" {
			t.Skip("python3 with the cryptography module is not installed")
		}
		var lines []string
		sizes := []int{0, 1, 15, 16, 17, 31, 32, 33, 47, 48, 49, 63, 64, 65, 127, 128, 129, 255, 256, 257,
			1000, 4095, 4096, 4097, 65535, 65536, 65537, 1<<20 + 17}
		for i, n := range sizes {
			data := random(n)
			aad := random([]int{0, 1, 12, 16, 17, 40, 1000}[i%7])
			key := random(32)
			lines = append(lines,
				cryptLine("chacha20poly1305", "seal", key, random(12), aad, data),
				cryptLine("xchacha20poly1305", "seal", key, random(24), aad, data),
				cryptLine("chacha20", "xor", key, random(12), [][]byte{{0}, {1}, {0xff, 0xff, 0xf0, 0x00}}[i%3], data),
				cryptLine("poly1305", "sum", key, nil, nil, data))
			for _, keyLen := range []int{16, 24, 32} {
				key := random(keyLen)
				lines = append(lines,
					cryptLine("aesgcm", "seal", key, random(12), aad, data),
					cryptLine("aesctr", "xor", key, random(16), nil, data),
					cryptLine("aescbc", "encrypt", key, random(16), nil, data))
			}
			// A nonce that is not 96 bits, which sends GCM through
			// GHASH for its first counter block. The reference takes
			// 8 to 128 bytes.
			lines = append(lines, cryptLine("aesgcm", "seal", random(16), random([]int{8, 11, 13, 16, 128}[i%5]), aad, data))
		}
		// A counter that carries out of its low 64 bits, and out of
		// all 128.
		for _, iv := range []string{"0000000000000000fffffffffffffffe", "fffffffffffffffffffffffffffffffe", "00000000fffffffffffffffffffffffd"} {
			block, _ := hex.DecodeString(iv)
			lines = append(lines, cryptLine("aesctr", "xor", random(32), block, nil, random(200)))
		}
		// Poly1305 where every limb is at its largest: keys and
		// messages of ones, and messages a block of which is the
		// modulus 2^130 - 5 or next to it.
		ones := bytes.Repeat([]byte{0xff}, 4096)
		for _, n := range []int{0, 1, 15, 16, 17, 32, 33, 48, 64, 255, 256, 1024, 4096} {
			lines = append(lines,
				cryptLine("poly1305", "sum", ones[:32], nil, nil, ones[:n]),
				cryptLine("poly1305", "sum", append(append([]byte{}, ones[:16]...), make([]byte, 16)...), nil, nil, ones[:n]),
				cryptLine("poly1305", "sum", random(32), nil, nil, ones[:n]))
		}
		for _, block := range []string{"fbffffffffffffffffffffffffffffff", "faffffffffffffffffffffffffffffff", "fcffffffffffffffffffffffffffffff", "ffffffffffffffffffffffffffffffff"} {
			b, _ := hex.DecodeString(block)
			for _, r := range []string{"01", "02", "ffffff0f"} {
				key := make([]byte, 32)
				rb, _ := hex.DecodeString(r)
				copy(key, rb)
				lines = append(lines,
					cryptLine("poly1305", "sum", key, nil, nil, b),
					cryptLine("poly1305", "sum", key, nil, nil, bytes.Repeat(b, 5)),
					cryptLine("poly1305", "sum", key, nil, nil, append(bytes.Repeat(b, 3), 0xff, 0xff)))
			}
		}

		// both runs the lines through crypt and through the reference
		// and returns the reference's answers, having reported where
		// the two differ.
		both := func(lines []string) []string {
			ours, err := answers(lines, bin)
			if err != nil {
				t.Fatal(err)
			}
			theirs, err := answers(lines, pythonPath, "-I", "-c", pyCrypt)
			if err != nil {
				t.Fatal(err)
			}
			skipped := 0
			for i := range lines {
				if theirs[i] == "skip" {
					// No library for it: let it stand for itself, so
					// that the second pass still round-trips it.
					theirs[i] = ours[i]
					skipped++
				} else if ours[i] != theirs[i] {
					t.Errorf("%s\n  crypt:     %s\n  reference: %s", brief(lines[i]), brief(ours[i]), brief(theirs[i]))
				}
			}
			if skipped > 0 {
				t.Logf("%d lines had no reference (XChaCha20-Poly1305 needs PyNaCl)", skipped)
			}
			return theirs
		}
		sealed := both(lines)

		// What the reference sealed, opened by both: as it is, and with
		// one bit flipped somewhere, in the data or in the nonce.
		opens := map[string]string{"seal": "open", "encrypt": "decrypt"}
		var second []string
		for i, line := range lines {
			f := strings.Split(line, " ")
			op, ok := opens[f[1]]
			if !ok || !strings.HasPrefix(sealed[i], "ok ") {
				continue
			}
			out := strings.TrimPrefix(sealed[i], "ok ")
			second = append(second, strings.Join([]string{f[0], op, f[2], f[3], f[4], out}, " "))
			raw, err := hex.DecodeString(out)
			if err != nil || len(raw) == 0 {
				t.Fatalf("the reference answered %q", brief(sealed[i]))
			}
			for _, at := range []int{0, len(raw) - 1, rng.Intn(len(raw))} {
				flipped := append([]byte{}, raw...)
				flipped[at] ^= 1 << uint(rng.Intn(8))
				second = append(second, strings.Join([]string{f[0], op, f[2], f[3], f[4], hex.EncodeToString(flipped)}, " "))
			}
			if f[0] != "aescbc" {
				nonce, _ := hex.DecodeString(f[3])
				nonce[rng.Intn(len(nonce))] ^= 1 << uint(rng.Intn(8))
				second = append(second, strings.Join([]string{f[0], op, f[2], hex.EncodeToString(nonce), f[4], out}, " "))
			}
		}
		opened := both(second)
		accepted, refused := 0, 0
		for _, a := range opened {
			if strings.HasPrefix(a, "ok") {
				accepted++
			} else {
				refused++
			}
		}
		t.Logf("%d operations agreed, then %d openings: %d accepted and %d refused by both", len(lines), len(second), accepted, refused)
	})

	t.Run("openssl", func(t *testing.T) {
		if opensslPath == "" {
			t.Skip("openssl is not installed")
		}
		// enc runs openssl enc over data and returns what it wrote.
		enc := func(data []byte, args ...string) ([]byte, error) {
			cmd := exec.Command(opensslPath, append([]string{"enc"}, args...)...)
			cmd.Stdin = bytes.NewReader(data)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				return nil, fmt.Errorf("openssl enc %s: %w\n%s", strings.Join(args, " "), err, stderr.String())
			}
			return out, nil
		}
		ours := func(line string) []byte {
			got, err := answers([]string{line}, bin)
			if err != nil {
				t.Fatal(err)
			}
			if got[0] == "ok " || got[0] == "ok" {
				return nil
			}
			raw, err := hex.DecodeString(strings.TrimPrefix(got[0], "ok "))
			if err != nil {
				t.Fatalf("%s: crypt answered %s", brief(line), brief(got[0]))
			}
			return raw
		}
		checked := 0
		for _, n := range []int{0, 1, 15, 16, 17, 63, 64, 65, 255, 256, 1000, 65537} {
			data := random(n)
			for _, keyLen := range []int{16, 24, 32} {
				key, iv := random(keyLen), random(16)
				k, v := hex.EncodeToString(key), hex.EncodeToString(iv)
				for _, mode := range []struct{ name, alg, op, back string }{
					{"ctr", "aesctr", "xor", "xor"},
					{"cbc", "aescbc", "encrypt", "decrypt"},
				} {
					cipher := fmt.Sprintf("-aes-%d-%s", 8*keyLen, mode.name)
					want, err := enc(data, cipher, "-K", k, "-iv", v)
					if err != nil {
						t.Error(err)
						continue
					}
					got := ours(cryptLine(mode.alg, mode.op, key, iv, nil, data))
					if !bytes.Equal(got, want) {
						t.Errorf("%s of %d bytes: got %x, openssl says %x", cipher, n, got, want)
						continue
					}
					// And each side decrypts what the other made.
					back, err := enc(got, "-d", cipher, "-K", k, "-iv", v)
					if err != nil {
						t.Error(err)
					} else if !bytes.Equal(back, data) {
						t.Errorf("%s of %d bytes: openssl does not decrypt what crypt encrypted", cipher, n)
					}
					if plain := ours(cryptLine(mode.alg, mode.back, key, iv, nil, want)); !bytes.Equal(plain, data) {
						t.Errorf("%s of %d bytes: crypt does not decrypt what openssl encrypted", cipher, n)
					}
					checked++
				}
			}
			// openssl's chacha20 takes the number of the first block,
			// little-endian, in front of the nonce.
			key, nonce := random(32), random(12)
			for _, counter := range []uint32{0, 1, 0x01020304} {
				iv := append([]byte{byte(counter), byte(counter >> 8), byte(counter >> 16), byte(counter >> 24)}, nonce...)
				want, err := enc(data, "-chacha20", "-K", hex.EncodeToString(key), "-iv", hex.EncodeToString(iv))
				if err != nil {
					t.Error(err)
					continue
				}
				be := []byte{byte(counter >> 24), byte(counter >> 16), byte(counter >> 8), byte(counter)}
				if got := ours(cryptLine("chacha20", "xor", key, nonce, be, data)); !bytes.Equal(got, want) {
					t.Errorf("chacha20 of %d bytes from block %d: got %x, openssl says %x", n, counter, got, want)
				}
				checked++
			}
		}
		t.Logf("%d encryptions agreed with openssl enc, in both directions", checked)
	})
}

// wycheproofFile is the part of a Wycheproof test vector file that the
// test reads.
type wycheproofFile struct {
	NumberOfTests int `json:"numberOfTests"`
	TestGroups    []struct {
		Tests []struct {
			TcID   int      `json:"tcId"`
			Flags  []string `json:"flags"`
			Key    string   `json:"key"`
			IV     string   `json:"iv"`
			AAD    string   `json:"aad"`
			Msg    string   `json:"msg"`
			CT     string   `json:"ct"`
			Tag    string   `json:"tag"`
			Result string   `json:"result"`
		} `json:"tests"`
	} `json:"testGroups"`
}

// wyCipherFiles are the Wycheproof files TestWycheproof runs, with the
// algorithm and operations of testdata/crypt.dx they go through.
var wyCipherFiles = []struct {
	name, alg  string
	seal, open string
}{
	{"chacha20_poly1305_test.json", "chacha20poly1305", "seal", "open"},
	{"xchacha20_poly1305_test.json", "xchacha20poly1305", "seal", "open"},
	{"aes_gcm_test.json", "aesgcm", "seal", "open"},
	{"aes_cbc_pkcs5_test.json", "aescbc", "encrypt", "decrypt"},
	{"aes_wrap_test.json", "aeskw", "wrap", "unwrap"},
	{"aes_kwp_test.json", "aeskwp", "wrap", "unwrap"},
	{"aes_gcm_siv_test.json", "aesgcmsiv", "seal", "open"},
}

// TestWycheproof runs the whole of Project Wycheproof's files for the
// ciphers of the standard library through testdata/crypt.dx: every
// valid case must seal to the ciphertext and tag given and open to the
// plaintext, and every invalid one must be refused. The files are not
// in the repository, whose std tests hold the same cases as tables
// (scripts/crypto_vectors.py); the test reads them from the directory
// $DEOX_WYCHEPROOF, or testdata/wycheproof, which is testvectors_v1
// of github.com/C2SP/wycheproof, and is skipped without them.
func TestWycheproof(t *testing.T) {
	slow(t, "runs the Wycheproof vectors")
	t.Parallel()
	needCC(t)
	dir := os.Getenv("DEOX_WYCHEPROOF")
	if dir == "" {
		dir = "testdata/wycheproof"
	}
	files := wyCipherFiles
	if _, err := os.Stat(filepath.Join(dir, files[0].name)); err != nil {
		t.Skipf("no Wycheproof test vectors in %s: set DEOX_WYCHEPROOF to testvectors_v1 of github.com/C2SP/wycheproof", dir)
	}
	bin := buildCrypt(t)
	for _, file := range files {
		t.Run(file.name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(dir, file.name))
			if err != nil {
				t.Skipf("%v", err)
			}
			var w wycheproofFile
			if err := json.Unmarshal(raw, &w); err != nil {
				t.Fatalf("%s: %v", file.name, err)
			}
			// For each case, the answer wanted, or "err" for a refusal
			// of any kind.
			var lines, want, what []string
			field := func(s string) string {
				if s == "" {
					return "-"
				}
				return s
			}
			valid, invalid, acceptable := 0, 0, 0
			for _, g := range w.TestGroups {
				for _, c := range g.Tests {
					id := fmt.Sprintf("case %d (%s)", c.TcID, strings.Join(c.Flags, ","))
					prefix := strings.Join([]string{file.alg, "%s", field(c.Key), field(c.IV), field(c.AAD)}, " ")
					switch c.Result {
					case "valid":
						valid++
						lines = append(lines, fmt.Sprintf(prefix, file.seal)+" "+field(c.Msg), fmt.Sprintf(prefix, file.open)+" "+field(c.CT+c.Tag))
						want = append(want, strings.TrimSpace("ok "+c.CT+c.Tag), strings.TrimSpace("ok "+c.Msg))
						what = append(what, id+" sealing", id+" opening")
					case "invalid":
						invalid++
						lines = append(lines, fmt.Sprintf(prefix, file.open)+" "+field(c.CT+c.Tag))
						want = append(want, "err")
						what = append(what, id+" opening")
					case "acceptable":
						// What a library may refuse or take: key wrap of a
						// single block, which RFC 3394 does not define and
						// aeskw refuses. Either answer is right.
						acceptable++
						lines = append(lines, fmt.Sprintf(prefix, file.open)+" "+field(c.CT+c.Tag))
						want = append(want, "any ok "+c.Msg)
						what = append(what, id+" opening")
					default:
						t.Errorf("%s is %q, neither valid nor invalid", id, c.Result)
					}
				}
			}
			if valid+invalid+acceptable != w.NumberOfTests {
				t.Errorf("%d cases read of %d", valid+invalid+acceptable, w.NumberOfTests)
			}
			got, err := answers(lines, bin)
			if err != nil {
				t.Fatal(err)
			}
			accepted, refused := 0, 0
			for i := range lines {
				g := strings.TrimSpace(got[i])
				switch {
				case strings.HasPrefix(want[i], "any ") && (strings.HasPrefix(g, "err ") || g == strings.TrimSpace(strings.TrimPrefix(want[i], "any "))):
				case want[i] == "err" && strings.HasPrefix(g, "err "):
					refused++
				case want[i] != "err" && g == want[i]:
					if strings.HasSuffix(what[i], "opening") {
						accepted++
					}
				default:
					t.Errorf("%s: crypt answered %s, not %s", what[i], brief(g), brief(want[i]))
				}
			}
			t.Logf("%d cases: %d valid, all %d accepted; %d invalid, all %d refused", valid+invalid, valid, accepted, invalid, refused)
			if accepted != valid || refused != invalid {
				t.Errorf("%d of %d valid cases accepted and %d of %d invalid ones refused", accepted, valid, refused, invalid)
			}
		})
	}
}
