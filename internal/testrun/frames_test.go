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
// pieces of the round keys, of H's powers, of the plaintext and of the
// Cipher's own bytes, its AES schedule among them, it finds in the 64
// KiB below, and how deep. The test cannot see the backend or
// the build mode it runs in; this runs it in each, on the 512-bit
// kernels and on the 256-bit ones where the machine has them.
//
// Every row must be empty, in every build: the C backend's fast build
// on the 512-bit kernels was the exception, from the tail kernel, which
// made no mark, until a read of a @secret field through a handle or a
// sync.Frozen's get() counted as holding a secret (#608 step 12, part
// 9; docs/threat-model.md).
//
// Every row must also have read where the call's own calls began: a
// reach from 0 to 32 KiB below the test's frame. Under LLVM the helper
// once inlined clear_below's 64 KiB array, the seal and the open ran
// below the read, and every row was clean for it (#2395). Read again,
// LLVM's seal and forged open on the AES instructions' kernels left 3
// or 4 pieces of H's powers about 600 bytes below the call on amd64,
// and 2 on macOS arm64 (the frames run of #2398): the C bridge to the
// Cipher's methods copied the Cipher into its own frame, above the
// scrub, its powers and its AES schedule in it, on every CPU path,
// until a bridged build passed a large borrowed parameter by address
// (#2395). Each row now counts the Cipher's own bytes too.
func TestAesGcmFrames(t *testing.T) {
	if testing.Short() {
		t.Skip("builds std/crypto/aesgcm's tests four times, each run under each CPU mask")
	}
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin") || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("the scan reads the stack below a call on Linux or macOS on amd64 or arm64")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	// Every dispatch path the machine can be made to take. On amd64: the
	// widest kernels it has; the 256-bit ones, which a CPU with VAES and
	// no AVX-512 runs; the four-block kernel on AES-NI alone; and the
	// portable code. On arm64, test the default and portable paths.
	// Linux arm64's rows were logged and not held until main's run of
	// f9793ff61 (run 52843558830, the arm64 job's third shard) read all
	// eighty clean with a covering read (#2395); they are held there as
	// on macOS since.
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
	row := regexp.MustCompile(`FRAMES n=(\d+) (seal|open): keys (\d+) powers (\d+) plaintext (\d+) cipher (\d+) reach (-?\d+) deepest (\d+)`)
	// Every row that found something, with its subtest (each is held):
	// logged once more as the test's last line, which is the one line
	// the macOS frames job's summary prints of a test
	// (scripts/ci-macos-frames.sh). That line was a row's alone, and
	// whether its backend was C or LLVM could not be told from it
	// (run 52821526163).
	var left []string
	// Each run's mask is runMasks's; this is the build's, which does not
	// read it.
	t.Setenv("DEOX_CPU", "")
	for _, backend := range []string{"c", "llvm"} {
		for _, mode := range []string{"fast", "release"} {
			// Built once and run under each mask, a subtest each, of the
			// name it had when each mask built it again (#2436).
			t.Run(fmt.Sprintf("%s/%s", backend, mode), func(t *testing.T) {
				runs, res, out, err := runMasks(t, Options{StdRoot: std, Timeout: 5 * time.Minute, Mode: mode, Backend: backend, Run: regexp.MustCompile(`^the_stack_below_a_call_is_scanned$`)}, filepath.Join(std, "crypto/aesgcm"), masks)
				if err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				// The package's fuzz functions run their corpora too, whatever
				// the run asks for, under each mask as the tests are.
				if res.Passed+res.Failed == 0 {
					t.Fatalf("no test ran:\n%s", out)
				}
				if n := outsideMasks(runs, res); n != 0 {
					t.Errorf("%d failed outside the masks' runs:\n%s", n, out)
				}
				for _, mask := range masks {
					name := fmt.Sprintf("%s/%s/DEOX_CPU=%s", backend, mode, mask)
					t.Run("DEOX_CPU="+mask, func(t *testing.T) {
						r := runs[mask]
						if r == nil || r.runs == 0 {
							t.Fatalf("did not run:\n%s", out)
						}
						if len(r.failed) != 0 {
							t.Fatalf("%s:\n%s", strings.Join(r.failed, "; "), r.out)
						}
						rows := row.FindAllStringSubmatch(r.out, -1)
						if len(rows) != 10 {
							t.Fatalf("%d rows, want 10:\n%s", len(rows), r.out)
						}
						for _, w := range rows {
							if reach, _ := strconv.Atoi(w[7]); reach < 0 || reach > 32768 {
								t.Errorf("the read does not cover the call's own calls (#2395): %s", w[0])
							}
						}
						for _, w := range rows {
							k, _ := strconv.Atoi(w[3])
							p, _ := strconv.Atoi(w[4])
							x, _ := strconv.Atoi(w[5])
							c, _ := strconv.Atoi(w[6])
							if k+p+x+c == 0 {
								continue
							}
							t.Errorf("left below the call: %s", w[0])
							left = append(left, name+" HELD "+strings.TrimPrefix(w[0], "FRAMES "))
						}
					})
				}
			})
		}
	}
	if len(left) > 0 {
		shown := left
		if len(shown) > 40 {
			shown = shown[:40]
		}
		t.Logf("rows that found something, %d (the first %d): %s", len(left), len(shown), strings.Join(shown, "; "))
	}
}

// TestAesGcmO2 runs std/crypto/aesgcm's and aesgcm_hw's tests whole at
// -O2, on both backends and on each kernel width the machine has: a
// release build, which is -O2 on both since #1697 (optLevel). The LLVM
// backend's test binary was -O1 in either mode until then, and is in a
// fast build still, so a fault that only -O2 shows went unseen. It
// takes no constant-time verdict, which -ct would: a timing read on a
// shared runner is noise (|t| = 10.1 against 10 on CI's arm64 runner,
// failing #1761), and those verdicts stay with the -ct runs made in a
// quiet window. The LLVM backend's bridges once
// passed the 512-bit kernels' Keys and Powers by value, structs of
// 64-byte vectors from a function without AVX-512 into one with it,
// and eighteen of the package's tests crashed (#608 step 12, part 9).
func TestAesGcmO2(t *testing.T) {
	if testing.Short() {
		t.Skip("builds two packages' tests on each backend and width")
	}
	if _, err := exec.LookPath(hostCC()); err != nil {
		t.Skip("no C compiler")
	}
	masks := []string{""}
	if runtime.GOARCH == "amd64" {
		flags := cpuFlags()
		if flags["avx512f"] && flags["vaes"] {
			masks = append(masks, "-avx512")
		}
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", hostCC())
	t.Setenv("DEOX_TCC", "")
	for _, mask := range masks {
		for _, backend := range []string{"c", "llvm"} {
			for _, pkg := range []string{"crypto/aesgcm", "crypto/internal/aesgcm_hw"} {
				t.Run(fmt.Sprintf("%s/%s/DEOX_CPU=%s", backend, pkg, mask), func(t *testing.T) {
					t.Setenv("DEOX_CPU", mask)
					var out strings.Builder
					res, err := Run(Options{StdRoot: std, Timeout: 5 * time.Minute, Mode: "release", Backend: backend}, filepath.Join(std, pkg), &out)
					if err != nil {
						t.Fatalf("%v\n%s", err, out.String())
					}
					if res.Failed != 0 || res.Passed == 0 {
						t.Fatalf("%d passed, %d failed:\n%s", res.Passed, res.Failed, out.String())
					}
				})
			}
		}
	}
}
