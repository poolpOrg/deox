package cgen

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pyHashes prints what testdata/hashes.dx prints, from Python's hashlib
// and hmac: FILE KEYHEX. HKDF is RFC 5869 written over hmac. The BLAKE3
// lines need the blake3 module and are left out without it.
const pyHashes = `import sys, hashlib, hmac
data = open(sys.argv[1], "rb").read()
key = bytes.fromhex(sys.argv[2])
secret = data[:200]

def hkdf(mod, ikm, salt, info, n):
    prk = hmac.new(salt, ikm, mod).digest()
    out, t, i = b"", b"", 0
    while len(out) < n:
        i += 1
        t = hmac.new(prk, t + info + bytes([i]), mod).digest()
        out += t
    return out[:n]

def pbkdf2(mod, password, salt, count, n):
    out, block = b"", 0
    while len(out) < n:
        block += 1
        u = hmac.new(password, salt + block.to_bytes(4, "big"), mod).digest()
        t = int.from_bytes(u, "big")
        for _ in range(count - 1):
            u = hmac.new(password, u, mod).digest()
            t ^= int.from_bytes(u, "big")
        out += t.to_bytes(len(u), "big")
    return out[:n]

names = ["md5", "sha1", "sha224", "sha256", "sha384", "sha512", "sha512-224", "sha512-256",
         "sha3-224", "sha3-256", "sha3-384", "sha3-512"]
for name in names:
    mod = name.replace("-", "_")
    print(name, hashlib.new(mod, data).hexdigest())
    print("hmac-" + name, hmac.new(key, data, mod).hexdigest())
    print("hkdf-" + name, hkdf(mod, secret, key, b"interop", 100).hex())
    derived = hashlib.pbkdf2_hmac(mod, secret, key, 7, 70)
    assert derived == pbkdf2(mod, secret, key, 7, 70)
    print("pbkdf2-" + name, derived.hex())
try:
    import blake3
    mod = blake3.blake3
    print("blake3", mod(data).hexdigest())
    print("hmac-blake3", hmac.new(key, data, mod).hexdigest())
    print("hkdf-blake3", hkdf(mod, secret, key, b"interop", 100).hex())
    print("pbkdf2-blake3", pbkdf2(mod, secret, key, 7, 70).hex())
except ImportError:
    pass
print("shake128", hashlib.shake_128(data).hexdigest(100))
print("shake256", hashlib.shake_256(data).hexdigest(100))
`

// opensslHashes returns the openssl(1) command that computes one line of
// testdata/hashes.dx over the file, and whether there is one. A digest
// name is passed as openssl spells it, which is how the lines spell it.
func opensslHashes(line, file, keyHex, secretHex string) ([]string, bool) {
	switch {
	case line == "blake3" || strings.HasSuffix(line, "-blake3"):
		return nil, false
	case line == "shake128" || line == "shake256":
		return []string{"dgst", "-" + line, "-xoflen", "100", "-r", file}, true
	case line == "kmac128" || line == "kmac256":
		// openssl refuses a KMAC key under four bytes.
		if len(keyHex) < 8 {
			return nil, false
		}
		return []string{"mac", "-macopt", "hexkey:" + keyHex, "-macopt", "custom:interop", "-macopt", "size:32",
			"-in", file, strings.ToUpper(line)}, true
	case strings.HasPrefix(line, "hmac-"):
		return []string{"dgst", "-" + strings.TrimPrefix(line, "hmac-"), "-mac", "HMAC", "-macopt", "hexkey:" + keyHex, "-r", file}, true
	case strings.HasPrefix(line, "hkdf-"):
		// openssl refuses empty keying material on the command line.
		if secretHex == "" {
			return nil, false
		}
		return []string{"kdf", "-keylen", "100", "-kdfopt", "digest:" + strings.TrimPrefix(line, "hkdf-"),
			"-kdfopt", "hexkey:" + secretHex, "-kdfopt", "hexsalt:" + keyHex, "-kdfopt", "info:interop", "HKDF"}, true
	case strings.HasPrefix(line, "pbkdf2-"):
		if secretHex == "" {
			return nil, false
		}
		return []string{"kdf", "-keylen", "70", "-kdfopt", "digest:" + strings.TrimPrefix(line, "pbkdf2-"),
			"-kdfopt", "hexpass:" + secretHex, "-kdfopt", "hexsalt:" + keyHex, "-kdfopt", "iter:7", "PBKDF2"}, true
	}
	return []string{"dgst", "-" + line, "-r", file}, true
}

// opensslHex is the hex in what an openssl command printed: the first
// field of `dgst -r`, or the colon-separated bytes of `kdf` and `mac`.
func opensslHex(out string) string {
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return ""
	}
	return strings.ToLower(strings.ReplaceAll(fields[0], ":", ""))
}

// TestHashesInterop checks every hash of the standard library, HMAC,
// HKDF and PBKDF2 over each, SHAKE and KMAC against Python's hashlib
// and against openssl(1), whichever is installed, on files of the sizes
// where a block fills or the padding spills, and a few megabytes.
func TestHashesInterop(t *testing.T) {
	slow(t, "compares the hashes with OpenSSL and python")
	t.Parallel()
	needCC(t)
	pythonPath, _ := exec.LookPath("python3")
	opensslPath, _ := exec.LookPath("openssl")
	if pythonPath == "" && opensslPath == "" {
		t.Skip("neither python3 nor openssl is installed")
	}
	if pythonPath == "" {
		t.Log("python3 is not installed: comparing against openssl alone")
	}
	if opensslPath == "" {
		t.Log("openssl is not installed: comparing against Python's hashlib alone")
	}
	src, err := os.ReadFile("testdata/hashes.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "hashes.dx", src)
	dir := t.TempDir()
	rng := rand.New(rand.NewSource(2026))

	output := func(name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("%s %s: %w\n%s", filepath.Base(name), strings.Join(args, " "), err, stderr.String())
		}
		return string(out), nil
	}
	// What this openssl cannot do is said once, not once per file.
	refused := map[string]bool{}
	confirmed := map[string]int{}

	// The sizes: around the 64-byte block (55 and 56 are where the
	// length stops fitting), the 128-byte one (111 and 112), the rates of
	// SHA-3 (72, 104, 136, 144, 168), and three large ones.
	sizes := []int{0, 1, 55, 56, 57, 63, 64, 65, 71, 72, 73, 103, 104, 105, 111, 112, 113, 119, 120, 127, 128, 129,
		135, 136, 137, 143, 144, 145, 167, 168, 169, 199, 200, 201, 1000, 65537, 3<<20 + 17}
	// The key lengths go around the same blocks.
	keys := []int{1, 20, 32, 63, 64, 65, 127, 128, 129, 136, 150, 200}
	for i, size := range sizes {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			data := make([]byte, size)
			rng.Read(data)
			key := make([]byte, keys[i%len(keys)])
			rng.Read(key)
			keyHex := hex.EncodeToString(key)
			secretHex := hex.EncodeToString(data[:min(size, 200)])
			in := filepath.Join(dir, fmt.Sprintf("%d.in", size))
			if err := os.WriteFile(in, data, 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := output(bin, in, keyHex)
			if err != nil {
				t.Fatal(err)
			}
			python := map[string]string{}
			if pythonPath != "" {
				out, err := output(pythonPath, "-I", "-c", pyHashes, in, keyHex)
				if err != nil {
					t.Fatal(err)
				}
				for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
					name, value, _ := strings.Cut(line, " ")
					python[name] = value
				}
			}
			lines := strings.Split(strings.TrimSpace(got), "\n")
			if len(lines) != 13*4+4 {
				t.Fatalf("%d lines of output, want %d:\n%s", len(lines), 13*4+4, got)
			}
			for _, line := range lines {
				name, value, _ := strings.Cut(line, " ")
				if want, ok := python[name]; ok {
					confirmed[name]++
					if value != want {
						t.Errorf("%s with a %d-byte key: got %s, Python says %s", name, len(key), value, want)
					}
				}
				if opensslPath == "" || refused[name] {
					continue
				}
				args, ok := opensslHashes(name, in, keyHex, secretHex)
				if !ok {
					continue
				}
				out, err := output(opensslPath, args...)
				if err != nil {
					// An older openssl lacks some of these; say which.
					refused[name] = true
					t.Logf("openssl cannot check %s: %v", name, err)
					continue
				}
				confirmed[name]++
				if want := opensslHex(out); value != want {
					t.Errorf("%s with a %d-byte key: got %s, openssl says %s", name, len(key), value, want)
				}
			}
		})
	}
	// A line that nothing checked is not a pass.
	for _, name := range []string{"md5", "sha1", "sha256", "sha512", "sha3-256", "shake128", "shake256",
		"hmac-sha256", "hmac-sha512", "hmac-sha3-256", "hkdf-sha256", "pbkdf2-sha256", "pbkdf2-sha512"} {
		if confirmed[name] == 0 {
			t.Errorf("%s was compared with no reference", name)
		}
	}
	if opensslPath != "" && confirmed["kmac128"] == 0 {
		t.Log("KMAC was compared with no reference: this openssl has no KMAC")
	}
	if confirmed["blake3"] == 0 {
		t.Log("the BLAKE3 lines were compared with no reference: Python's blake3 module is not installed; TestBlake3Interop covers the hash")
	}
}
