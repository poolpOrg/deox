package cgen

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMLDSAOpenSSL checks std/crypto/mldsa against the openssl command
// at each parameter set, both ways: the keys of openssl's seed are
// openssl's keys, we verify what openssl signed, and its deterministic
// signature is ours; openssl reads our seed as the key we made of it,
// and verifies what we signed. Every signature is in a context. It
// needs OpenSSL 3.5 or later, the first with ML-DSA.
func TestMLDSAOpenSSL(t *testing.T) {
	slow(t, "compares ML-DSA with OpenSSL")
	t.Parallel()
	needCC(t)
	openssl := opensslCommand(t)
	if out, err := exec.Command(openssl, "list", "-signature-algorithms").Output(); err != nil || !bytes.Contains(out, []byte("ML-DSA-65")) {
		t.Skip("this openssl has no ML-DSA; it came with OpenSSL 3.5")
	}
	src, err := os.ReadFile("testdata/mldsa.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "mldsa.dx", src)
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
			t.Fatalf("mldsa %s: %s", brief(fmt.Sprintf(format, args...)), got[0])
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
	const ctx = "a context"
	ctxHex := hex.EncodeToString([]byte(ctx))
	for i, set := range []string{"44", "65", "87"} {
		alg := "ML-DSA-" + set
		msg := fmt.Sprintf("a message for %s", alg)
		msgHex := hex.EncodeToString([]byte(msg))
		write(set+".msg", msgHex)
		// openssl's key, ours of its seed, and its signatures.
		run("genpkey", "-algorithm", alg, "-out", set+".pem")
		key := opensslText(string(run("pkey", "-in", set+".pem", "-text", "-noout")))
		if len(key["seed"]) != 64 {
			t.Fatalf("%s: openssl's key has no seed: %v", alg, key)
		}
		keys := ours("keys %s %s", set, key["seed"])
		if keys[0] != key["pub"] || keys[1] != key["priv"] {
			t.Errorf("%s: the keys of openssl's seed are not openssl's", alg)
		}
		run("pkeyutl", "-sign", "-rawin", "-inkey", set+".pem", "-in", set+".msg", "-out", set+".sig", "-pkeyopt", "context-string:"+ctx)
		if got := ours("verify %s %s %s %s %s", set, keys[0], ctxHex, msgHex, file(set+".sig")); got[0] != "1" {
			t.Errorf("%s: openssl's signature does not verify", alg)
		}
		if got := ours("verify %s %s - %s %s", set, keys[0], msgHex, file(set+".sig")); got[0] != "0" {
			t.Errorf("%s: openssl's signature verifies without its context", alg)
		}
		run("pkeyutl", "-sign", "-rawin", "-inkey", set+".pem", "-in", set+".msg", "-out", set+".det", "-pkeyopt", "context-string:"+ctx, "-pkeyopt", "deterministic:1")
		if got := ours("det %s %s %s %s", set, key["seed"], ctxHex, msgHex); got[0] != file(set+".det") {
			t.Errorf("%s: our deterministic signature is not openssl's", alg)
		}
		// Our seed, as PKCS #8 in the seed form of the LAMPS
		// profile, read by openssl; and our signature.
		seed := strings.Repeat(fmt.Sprintf("%02x", 0x30+i), 32)
		mine := ours("keys %s %s", set, seed)
		oid := fmt.Sprintf("060960864801650304031%d", i+1)
		write(set+".der", "3034020100300b"+oid+"0422"+"8020"+seed)
		theirs := opensslText(string(run("pkey", "-inform", "DER", "-in", set+".der", "-text", "-noout")))
		if theirs["pub"] != mine[0] || theirs["priv"] != mine[1] {
			t.Errorf("%s: openssl reads our seed as another key", alg)
		}
		run("pkey", "-inform", "DER", "-in", set+".der", "-pubout", "-out", set+".pub.pem")
		write(set+".ours.sig", ours("sign %s %s %s %s", set, seed, ctxHex, msgHex)[0])
		run("pkeyutl", "-verify", "-rawin", "-pubin", "-inkey", set+".pub.pem", "-in", set+".msg", "-sigfile", set+".ours.sig", "-pkeyopt", "context-string:"+ctx)
	}
}

// wyMLDSAFiles are the Wycheproof files TestWycheproofMLDSA runs, and
// the parameter set of each. Its signing files run from a table in
// std/crypto/mldsa, since some of their cases need the package's
// private forms; these need only verify, and most of their signatures
// are made by hand, so a table would hold them whole.
var wyMLDSAFiles = []struct{ name, set string }{
	{"mldsa_44_verify_test.json", "44"},
	{"mldsa_65_verify_test.json", "65"},
	{"mldsa_87_verify_test.json", "87"},
}

// TestWycheproofMLDSA runs Wycheproof's files of ML-DSA verification
// through testdata/mldsa.dx: every valid signature must verify and
// every invalid one, or one under a malformed key or context, must not.
func TestWycheproofMLDSA(t *testing.T) {
	slow(t, "runs the Wycheproof vectors of ML-DSA")
	t.Parallel()
	dir := wycheproofDir()
	if _, err := os.Stat(filepath.Join(dir, wyMLDSAFiles[0].name)); err != nil {
		t.Skipf("no Wycheproof test vectors in %s: set DEOX_WYCHEPROOF to testvectors_v1 of github.com/C2SP/wycheproof", dir)
	}
	needCC(t)
	src, err := os.ReadFile("testdata/mldsa.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "mldsa.dx", src)
	orDash := func(s string) string {
		if s == "" {
			return "-"
		}
		return strings.ToLower(s)
	}
	for _, f := range wyMLDSAFiles {
		raw, err := os.ReadFile(filepath.Join(dir, f.name))
		if err != nil {
			t.Fatal(err)
		}
		var file struct {
			TestGroups []struct {
				PublicKey string `json:"publicKey"`
				Tests     []struct {
					ID     int    `json:"tcId"`
					Ctx    string `json:"ctx"`
					Msg    string `json:"msg"`
					Sig    string `json:"sig"`
					Result string `json:"result"`
				} `json:"tests"`
			} `json:"testGroups"`
		}
		if err := json.Unmarshal(raw, &file); err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		var lines, want []string
		var ids []int
		for _, g := range file.TestGroups {
			for _, c := range g.Tests {
				lines = append(lines, fmt.Sprintf("verify %s %s %s %s %s", f.set, orDash(g.PublicKey), orDash(c.Ctx), orDash(c.Msg), orDash(c.Sig)))
				switch c.Result {
				case "valid":
					want = append(want, "ok 1")
				case "invalid":
					want = append(want, "ok 0")
				default:
					t.Fatalf("%s case %d: a result of %q", f.name, c.ID, c.Result)
				}
				ids = append(ids, c.ID)
			}
		}
		got, err := answers(lines, bin)
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		for i := range lines {
			if strings.TrimSpace(got[i]) != want[i] {
				t.Errorf("%s case %d: answered %s, not %s", f.name, ids[i], brief(got[i]), want[i])
			}
		}
		t.Logf("%s: %d cases", f.name, len(lines))
	}
}
