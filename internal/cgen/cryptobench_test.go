package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestCryptoBenchAgrees runs the check of bench/crypto: its deox
// program and its C program over OpenSSL's EVP must print the same
// digests, sealed messages, shared secrets, keys and signatures, which
// bench/crypto/run.py asks before it times either.
func TestCryptoBenchAgrees(t *testing.T) {
	slow(t, "builds bench/crypto against OpenSSL")
	t.Parallel()
	needCC(t)
	src, err := os.ReadFile("../../bench/crypto/deox/crypto.dx")
	if err != nil {
		t.Fatal(err)
	}
	got, err := exec.Command(compile(t, "crypto.dx", src), "check").Output()
	if err != nil {
		t.Fatalf("deox: %v", err)
	}
	// OpenSSL's headers are beside the library the driver links.
	var flags []string
	for _, l := range target.HostLibraryFlags([]string{"crypto"}) {
		flags = append(flags, "-I"+filepath.Join(filepath.Dir(strings.TrimPrefix(l, "-L")), "include"), l)
	}
	bin := filepath.Join(t.TempDir(), "crypto")
	args := append([]string{"-std=gnu11", "-O1", "-o", bin, "../../bench/crypto/c/crypto.c"}, flags...)
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), append(args, "-lcrypto")...).CombinedOutput(); err != nil {
		t.Fatalf("cc: %v\n%s", err, out)
	}
	want, err := exec.Command(bin, "check").Output()
	if err != nil {
		t.Fatalf("OpenSSL: %v", err)
	}
	// An OpenSSL before 3.2 has no AES-GCM-SIV, and one before 3.5 no
	// ML-KEM or ML-DSA, and prints no lines for them: deox's are
	// compared on the algorithms OpenSSL has.
	has := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(string(want)), "\n") {
		has[strings.Fields(l)[0]] = true
	}
	var mine strings.Builder
	for _, l := range strings.Split(strings.TrimSpace(string(got)), "\n") {
		if has[strings.Fields(l)[0]] {
			mine.WriteString(l + "\n")
		}
	}
	if mine.String() != string(want) {
		t.Errorf("deox computes other bytes than OpenSSL:\n%s--- OpenSSL ---\n%s", mine.String(), want)
	}
	// Nine bulk algorithms at six sizes and nine operations; OpenSSL
	// prints 12 fewer lines without GCM-SIV and 6 fewer without ML-KEM
	// and ML-DSA.
	if n := strings.Count(string(got), "\n"); n != 63 {
		t.Errorf("deox printed %d lines, want 63:\n%s", n, got)
	}
	if n := strings.Count(string(want), "\n"); n != 45 && n != 57 && n != 63 {
		t.Errorf("OpenSSL printed %d lines, want 45, 57 with GCM-SIV, or 63 with ML-KEM and ML-DSA too:\n%s", n, want)
	}
}
