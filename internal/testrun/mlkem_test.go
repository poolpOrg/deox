package testrun

import (
	"bytes"
	"crypto/mlkem"
	"crypto/mlkem/mlkemtest"
	"crypto/sha3"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// goAccumulated is TestAccumulated of Go's crypto/mlkem over n rounds,
// for the parameter set of rank k (3 or 4): the answer
// std/crypto/mlkem's accumulated[K] must give.
func goAccumulated(t *testing.T, k, n int) string {
	s, o := sha3.NewSHAKE128(), sha3.NewSHAKE128()
	seed, msg := make([]byte, mlkem.SeedSize), make([]byte, 32)
	for i := 0; i < n; i++ {
		s.Read(seed)
		var ekb, ct, key, back, rejected []byte
		var err error
		bad := make([]byte, map[int]int{3: mlkem.CiphertextSize768, 4: mlkem.CiphertextSize1024}[k])
		switch k {
		case 3:
			dk, e := mlkem.NewDecapsulationKey768(seed)
			if e != nil {
				t.Fatal(e)
			}
			ekb = dk.EncapsulationKey().Bytes()
			s.Read(msg)
			if key, ct, err = mlkemtest.Encapsulate768(dk.EncapsulationKey(), msg); err != nil {
				t.Fatal(err)
			}
			back, _ = dk.Decapsulate(ct)
			s.Read(bad)
			rejected, _ = dk.Decapsulate(bad)
		case 4:
			dk, e := mlkem.NewDecapsulationKey1024(seed)
			if e != nil {
				t.Fatal(e)
			}
			ekb = dk.EncapsulationKey().Bytes()
			s.Read(msg)
			if key, ct, err = mlkemtest.Encapsulate1024(dk.EncapsulationKey(), msg); err != nil {
				t.Fatal(err)
			}
			back, _ = dk.Decapsulate(ct)
			s.Read(bad)
			rejected, _ = dk.Decapsulate(bad)
		}
		if !bytes.Equal(back, key) {
			t.Fatalf("Go's crypto/mlkem does not decapsulate its own ciphertext")
		}
		o.Write(ekb)
		o.Write(ct)
		o.Write(key)
		o.Write(rejected)
	}
	out := make([]byte, 32)
	o.Read(out)
	return hex.EncodeToString(out)
}

// TestMLKEMAccumulated runs std/crypto/mlkem's accumulated vectors for
// ten thousand rounds, where its own tests run a hundred, against Go's
// crypto/mlkem over the same inputs: ML-KEM-768 and ML-KEM-1024, the two
// sets Go has. Ten thousand rounds of each are some thirty seconds of a
// release build, too long for the package's tests at the fast level.
func TestMLKEMAccumulated(t *testing.T) {
	if testing.Short() {
		t.Skip("runs ten thousand rounds of ML-KEM against Go's crypto/mlkem")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Parallel()
	const n = 10000
	root, dir := stdWithCopy(t, "crypto/mlkem")
	long := `@test fn long768() { println(f"768 {accumulated[3](10000)}") }
@test fn long1024() { println(f"1024 {accumulated[4](10000)}") }
`
	if err := os.WriteFile(filepath.Join(dir, "long_test.dx"), []byte(long), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	res, err := Run(Options{StdRoot: root, Mode: "release", Verbose: true, Timeout: 10 * time.Minute}, dir, &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if res.Failed != 0 {
		t.Fatalf("%d failed:\n%s", res.Failed, out.String())
	}
	for _, k := range []int{3, 4} {
		name := map[int]string{3: "768", 4: "1024"}[k]
		want := name + " " + goAccumulated(t, k, n)
		if !strings.Contains(out.String(), want) {
			t.Errorf("ML-KEM-%s over %d rounds: Go's crypto/mlkem says %s, and the run printed:\n%s", name, n, want, out.String())
		}
	}
}

// stdWithCopy copies the standard library, without the testdata of
// any package but pkg, to a temporary directory that a test may add
// files to: the package stays the standard library's, so that its
// imports of crypto/internal are allowed. It returns the copy's root
// and pkg's directory in it.
func stdWithCopy(t *testing.T, pkg string) (string, string) {
	t.Helper()
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	err = filepath.WalkDir(std, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(std, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" && filepath.Dir(rel) != filepath.FromSlash(pkg) {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(root, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(root, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return root, filepath.Join(root, filepath.FromSlash(pkg))
}
