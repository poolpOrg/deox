package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestCryptoBenchAgrees runs the check of bench/crypto: its deoxlang
// program and its C program over OpenSSL's EVP must print the same
// SHA-256 digests and AES-GCM sealed messages, which bench/crypto/run.py
// asks before it times either.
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
		t.Fatalf("deoxlang: %v", err)
	}
	// OpenSSL's headers are beside the library the driver links.
	var flags []string
	for _, l := range target.HostLibraryFlags([]string{"crypto"}) {
		flags = append(flags, "-I"+filepath.Join(filepath.Dir(strings.TrimPrefix(l, "-L")), "include"), l)
	}
	bin := filepath.Join(t.TempDir(), "crypto")
	args := append([]string{"-std=gnu11", "-O1", "-o", bin, "../../bench/crypto/c/crypto.c"}, flags...)
	if out, err := exec.Command(target.HostCC(target.OnPath), append(args, "-lcrypto")...).CombinedOutput(); err != nil {
		t.Fatalf("cc: %v\n%s", err, out)
	}
	want, err := exec.Command(bin, "check").Output()
	if err != nil {
		t.Fatalf("OpenSSL: %v", err)
	}
	// An OpenSSL before 3.2 has no AES-GCM-SIV and prints no lines for
	// it: deoxlang's are compared on the algorithms OpenSSL has.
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
		t.Errorf("deoxlang computes other bytes than OpenSSL:\n%s--- OpenSSL ---\n%s", mine.String(), want)
	}
	if n := strings.Count(string(got), "\n"); n != 20 {
		t.Errorf("deoxlang printed %d lines, want 20:\n%s", n, got)
	}
	if n := strings.Count(string(want), "\n"); n != 12 && n != 20 {
		t.Errorf("OpenSSL printed %d lines, want 12, or 20 with GCM-SIV:\n%s", n, want)
	}
}
