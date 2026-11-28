package cgen

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// opensslText reads the labelled hex blocks of `openssl pkey -text`:
// "seed:", "dk:", "ek:", each followed by indented lines of hex bytes
// separated by colons.
func opensslText(text string) map[string]string {
	out := map[string]string{}
	label := ""
	for _, line := range strings.Split(text, "\n") {
		if strings.HasSuffix(line, ":") && !strings.HasPrefix(line, " ") {
			label = strings.TrimSuffix(line, ":")
			continue
		}
		if label != "" && strings.HasPrefix(line, " ") {
			out[label] += strings.ReplaceAll(strings.TrimSpace(line), ":", "")
		}
	}
	return out
}

// TestMLKEMOpenSSL checks std/crypto/mlkem against the openssl command
// at each parameter set, both ways: the keys of openssl's seed are
// openssl's keys, and we decapsulate what openssl encapsulated; openssl
// reads our seed as the key we made of it, and decapsulates what we
// encapsulated. It needs OpenSSL 3.5 or later, the first with ML-KEM.
func TestMLKEMOpenSSL(t *testing.T) {
	slow(t, "compares ML-KEM with OpenSSL")
	t.Parallel()
	needCC(t)
	openssl := opensslCommand(t)
	if out, err := exec.Command(openssl, "list", "-kem-algorithms").Output(); err != nil || !bytes.Contains(out, []byte("ML-KEM-768")) {
		t.Skip("this openssl has no ML-KEM; it came with OpenSSL 3.5")
	}
	src, err := os.ReadFile("testdata/mlkem.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "mlkem.dx", src)
	dir := t.TempDir()
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(openssl, args...)
		cmd.Dir = dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("openssl %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
		}
		return out
	}
	ours := func(format string, args ...any) []string {
		t.Helper()
		got, err := answers([]string{fmt.Sprintf(format, args...)}, bin)
		if err != nil {
			t.Fatal(err)
		}
		f := strings.Fields(got[0])
		if len(f) == 0 || f[0] != "ok" {
			t.Fatalf("mlkem %s: %s", brief(fmt.Sprintf(format, args...)), got[0])
		}
		return f[1:]
	}
	file := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(b)
	}
	write := func(name, hexdata string) {
		t.Helper()
		b, _ := hex.DecodeString(hexdata)
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i, set := range []string{"512", "768", "1024"} {
		alg := "ML-KEM-" + set
		// openssl's key, ours of its seed, and its ciphertext.
		run("genpkey", "-algorithm", alg, "-out", set+".pem")
		key := opensslText(string(run("pkey", "-in", set+".pem", "-text", "-noout")))
		if len(key["seed"]) != 128 {
			t.Fatalf("%s: openssl's key has no seed: %v", alg, key)
		}
		keys := ours("keys %s %s", set, key["seed"])
		if keys[0] != key["ek"] || keys[1] != key["dk"] {
			t.Errorf("%s: the keys of openssl's seed are not openssl's", alg)
		}
		run("pkey", "-in", set+".pem", "-pubout", "-out", set+".pub.pem")
		run("pkeyutl", "-encap", "-pubin", "-inkey", set+".pub.pem", "-out", set+".ct", "-secret", set+".ss")
		if got := ours("decap %s %s %s", set, key["seed"], file(set+".ct")); got[0] != file(set+".ss") {
			t.Errorf("%s: we decapsulate openssl's ciphertext to another secret", alg)
		}
		// Our seed, as PKCS #8 in the seed form of the LAMPS
		// profile, read by openssl; and our ciphertext.
		seed := strings.Repeat(fmt.Sprintf("%02x", 0x30+i), 64)
		mine := ours("keys %s %s", set, seed)
		oid := fmt.Sprintf("060960864801650304040%d", i+1)
		write(set+".der", "3054020100300b"+oid+"0442"+"8040"+seed)
		theirs := opensslText(string(run("pkey", "-inform", "DER", "-in", set+".der", "-text", "-noout")))
		if theirs["ek"] != mine[0] || theirs["dk"] != mine[1] {
			t.Errorf("%s: openssl reads our seed as another key", alg)
		}
		enc := ours("encap %s %s", set, mine[0])
		write(set+".ours.ct", enc[1])
		run("pkeyutl", "-decap", "-inkey", set+".der", "-keyform", "DER", "-in", set+".ours.ct", "-secret", set+".ours.ss")
		if file(set+".ours.ss") != enc[0] {
			t.Errorf("%s: openssl decapsulates our ciphertext to another secret", alg)
		}
	}
}
