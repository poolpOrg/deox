package testrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSha512UnderSDE runs std/internal/cpu's and std/crypto/sha512's
// tests on Intel's SHA512 instructions, which few machines have yet,
// under Intel's Software Development Emulator as an Arrow Lake (#456
// step 3; docs/hwcrypto.md, step 10): the intrinsics against their
// models, and the hashes on the kernel against the vectors, the
// portable code and the fuzz corpus. DEOX_SDE names sde64; without it
// the test is skipped. The C compiler must know the instructions, gcc
// 14 or clang 18 (deox_core.h): an older one builds the kernel as its
// panic, and cpu.sha512() answers false, which the test reports.
func TestSha512UnderSDE(t *testing.T) {
	sde := os.Getenv("DEOX_SDE")
	if sde == "" {
		t.Skip("DEOX_SDE names Intel SDE's sde64 to run this")
	}
	if testing.Short() {
		t.Skip("the std packages run in the long tests")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	t.Setenv("CC", hostCC())
	t.Setenv("DEOX_TCC", "")
	// What an Arrow Lake has of the package's features, in its order:
	// SHA512 among them, so that the kernel is the one tested.
	t.Setenv("DEOX_CPU_WANT", "aes clmul sha1 sha2 sha512")
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []string{"internal/cpu", "crypto/sha512"} {
		t.Run(pkg, func(t *testing.T) {
			var out strings.Builder
			res, err := Run(Options{StdRoot: std, Timeout: 20 * time.Minute, Verbose: true, Exec: []string{sde, "-arl", "--"}, ExecFuzz: true}, filepath.Join(std, pkg), &out)
			if err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			if res.Failed != 0 || res.Passed == 0 {
				t.Errorf("%d passed, %d failed:\n%s", res.Passed, res.Failed, out.String())
			}
			t.Logf("%s", out.String())
		})
	}
}
