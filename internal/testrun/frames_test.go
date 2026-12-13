package testrun

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestAesGcmFrames holds what AES-GCM's seal and open leave in the stack
// below a call to what each build promises (#1520). std/crypto/aesgcm's
// the_stack_below_a_call_is_scanned prints a row for each size class,
// 64, 255, 511, 1400 and 16384 bytes, a seal and a forged open of each,
// called from a function that holds no secret, so that each call is
// scrubbed on its way back (docs/secrets.md, step 11): how many 16-byte
// pieces of the round keys, of H's powers and of the plaintext it finds
// in the 64 KiB below, and how deep. The test cannot see the backend or
// the build mode it runs in; this runs it in each, on the 512-bit
// kernels and on the 256-bit ones where the machine has them.
//
// Every row must be empty, but in the C backend's fast build on the
// 512-bit kernels: there seal512 and the tail kernel hold no secret, so
// no mark, and their frames lie past the 1 KiB the scrub keeps below
// their caller's (docs/threat-model.md, the known gaps). What that build
// leaves is logged, not asserted.
func TestAesGcmFrames(t *testing.T) {
	if testing.Short() {
		t.Skip("builds std/crypto/aesgcm's tests eight times")
	}
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("the scan reads the stack below a call on linux/amd64 and linux/arm64")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	// Every dispatch path the machine can be made to take. On amd64: the
	// widest kernels it has; the 256-bit ones, which a CPU with VAES and
	// no AVX-512 runs; the four-block kernel on AES-NI alone; and the
	// portable code. On arm64, whose kernels this was not measured on,
	// the default path and the portable code, whose rows are logged,
	// not asserted.
	arm64 := runtime.GOARCH == "arm64"
	avx512 := false
	masks := []string{""}
	if !arm64 {
		flags := cpuFlags()
		avx512 = flags["avx512f"] && flags["avx512bw"] && flags["avx512vl"] && flags["vaes"] && flags["vpclmulqdq"]
		if avx512 {
			masks = append(masks, "-avx512")
		}
		if flags["vaes"] {
			masks = append(masks, "-vaes,-vclmul")
		}
	}
	masks = append(masks, "none")
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", hostCC())
	t.Setenv("DEOX_TCC", "")
	row := regexp.MustCompile(`FRAMES n=(\d+) (seal|open): keys (\d+) powers (\d+) plaintext (\d+) deepest (\d+)`)
	for _, mask := range masks {
		for _, backend := range []string{"c", "llvm"} {
			for _, mode := range []string{"fast", "release"} {
				name := fmt.Sprintf("%s/%s/DEOX_CPU=%s", backend, mode, mask)
				t.Run(name, func(t *testing.T) {
					t.Setenv("DEOX_CPU", mask)
					var out strings.Builder
					res, err := Run(Options{StdRoot: std, Timeout: 5 * time.Minute, Verbose: true, Mode: mode, Backend: backend, Run: regexp.MustCompile(`^the_stack_below_a_call_is_scanned$`)}, filepath.Join(std, "crypto/aesgcm"), &out)
					if err != nil {
						t.Fatalf("%v\n%s", err, out.String())
					}
					// The package's fuzz functions run their corpora too, whatever
					// the run asks for.
					if res.Failed != 0 || res.Passed == 0 {
						t.Fatalf("%d passed, %d failed:\n%s", res.Passed, res.Failed, out.String())
					}
					rows := row.FindAllStringSubmatch(out.String(), -1)
					if len(rows) != 10 {
						t.Fatalf("%d rows, want 10:\n%s", len(rows), out.String())
					}
					// The one build that leaves key material, named as
					// docs/threat-model.md names it (#1520): the C fast build
					// on the 512-bit kernels.
					recorded := backend == "c" && mode == "fast" && mask == "" && avx512
					if arm64 {
						for _, r := range rows {
							t.Logf("arm64, not asserted: %s", r[0])
						}
						return
					}
					left := 0
					for _, r := range rows {
						k, _ := strconv.Atoi(r[3])
						p, _ := strconv.Atoi(r[4])
						x, _ := strconv.Atoi(r[5])
						if k+p+x == 0 {
							continue
						}
						left++
						if recorded {
							t.Logf("left, as the known gap says: %s", r[0])
							continue
						}
						t.Errorf("left below the call: %s", r[0])
					}
					if recorded && left == 0 {
						t.Errorf("the C fast build on the 512-bit kernels leaves nothing now: take its exception out of this test and out of docs/threat-model.md's known gaps (#1520)")
					}
				})
			}
		}
	}
}
