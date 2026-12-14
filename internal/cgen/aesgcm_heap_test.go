package cgen

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// TestAesGcmHeap holds what AES-GCM's open gives back to the heap
// (#1387). A stack scrub reaches no freed block, so a plaintext must
// never lie in one that the caller did not get: open and open_to
// reserve out's room for the whole plaintext before the first block is
// decrypted, so that no append reallocates it with plaintext in it, and
// the portable path zeroes the string it decrypts into before it goes.
//
// testdata/aesgcm_heap.dx runs under testdata/heapscan.c, an LD_PRELOAD
// shim that zeroes every block malloc hands out and counts, of the
// blocks given back, those that hold the plaintext. Against the setup
// alone, a forged open_to (into a string that holds a header) and a
// forged open give back no more, and a genuine open_to one more: out
// itself, which holds the plaintext the caller got and is freed at the
// program's end. Both backends, on every dispatch path the machine can
// be made to take. Without the reserve, a forged open leaves 1 to 5
// blocks of plaintext, or the 512-bit kernels, which need the room,
// stop; without the wipe, the portable path's genuine open leaves 2.
func TestAesGcmHeap(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the shim interposes the C library's allocator with LD_PRELOAD, on linux")
	}
	for _, f := range envCFlags() {
		if strings.HasPrefix(f, "-fsanitize=") {
			t.Skip("a sanitizer's runtime replaces the allocator the shim interposes")
		}
	}
	needCC(t)
	src, err := os.ReadFile("testdata/aesgcm_heap.dx")
	if err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(t.TempDir(), "heapscan.so")
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), "-O2", "-shared", "-fPIC", "-o", shim, "testdata/heapscan.c", "-ldl").CombinedOutput(); err != nil {
		t.Fatalf("the shim: %v\n%s", err, out)
	}
	masks := []string{"", "none"}
	if runtime.GOARCH == "amd64" {
		masks = []string{"", "-avx512", "-vaes,-vclmul", "none"}
	}
	report := regexp.MustCompile(`HEAP given (\d+) held (\d+)`)
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			var bin string
			if backend == "c" {
				bin = compile(t, "aesgcm_heap.dx", src)
			} else {
				info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "aesgcm_heap.dx", src)
				if len(errs) != 0 {
					t.Fatal(errs)
				}
				c, ll, err := GenerateLLVM(info)
				if err != nil {
					t.Fatal(err)
				}
				bin = compileLLVM(t, c, ll, Links(info)...)
			}
			held := func(t *testing.T, mask, what string, extra ...string) int {
				t.Helper()
				cmd := exec.Command(bin, append([]string{"2048", what}, extra...)...)
				cmd.Env = append(os.Environ(), "LD_PRELOAD="+shim, "DEOX_CPU="+mask)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%s: %v\n%s", what, err, out)
				}
				m := report.FindSubmatch(out)
				if m == nil {
					t.Fatalf("%s: the shim did not report:\n%s", what, out)
				}
				if given, _ := strconv.Atoi(string(m[1])); given == 0 {
					t.Fatalf("%s: no block given back, so the shim saw nothing:\n%s", what, out)
				}
				n, _ := strconv.Atoi(string(m[2]))
				return n
			}
			for _, mask := range masks {
				t.Run(fmt.Sprintf("DEOX_CPU=%s", mask), func(t *testing.T) {
					base := held(t, mask, "none")
					for what, more := range map[string]int{"open_to": 0, "open": 0, "genuine": 1, "seal_short": 0} {
						if got := held(t, mask, what); got != base+more {
							t.Errorf("%s: %d blocks given back hold the plaintext, %d with the setup alone: want %d more", what, got, base, more)
						}
					}
					// A nonce that is not 12 bytes, whose count wraps in the
					// message: ctr32's two halves, on the portable path.
					wbase := held(t, mask, "none", "wrap")
					for what, more := range map[string]int{"open_to": 0, "open": 0, "genuine": 1} {
						if got := held(t, mask, what, "wrap"); got != wbase+more {
							t.Errorf("%s, a wrapping nonce: %d blocks given back hold the plaintext, %d with the setup alone: want %d more", what, got, wbase, more)
						}
					}
				})
			}
		})
	}
}
