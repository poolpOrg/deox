package cgen

import (
	"encoding/binary"
	"encoding/hex"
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

// TestMLDSAHeap holds ML-DSA's workspace to being wiped before its
// operation returns (#2405). Key generation and reading an expanded key
// keep s1, as sampled or decoded, in a workspace on the heap;
// testdata/mldsa_heap.dx runs them under testdata/heapscan.c, the shim
// TestAesGcmHeap uses, with the marker set to the first four
// coefficients of s1 as the workspace holds them, which the test reads
// from the key's expanded bytes. Against the key's bytes alone (keygen),
// reading the key back (expanded) gives back no block that holds the
// marker; the control, which decodes s1 into a List and drops it, gives
// back one, so the shim sees s1 where it lies. Both backends. A key
// generation that copied s1 and s2 into a List of plain [256]u32, a
// workspace of a type that holds no secret and so is not wiped, gave
// back one block of s1 here on both (#2409's review).
func TestMLDSAHeap(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the shim interposes the C library's allocator with LD_PRELOAD, on linux")
	}
	for _, f := range envCFlags() {
		if strings.HasPrefix(f, "-fsanitize=") {
			t.Skip("a sanitizer's runtime replaces the allocator the shim interposes")
		}
	}
	needCC(t)
	src, err := os.ReadFile("testdata/mldsa_heap.dx")
	if err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(t.TempDir(), "heapscan.so")
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), "-O2", "-shared", "-fPIC", "-o", shim, "testdata/heapscan.c", "-ldl").CombinedOutput(); err != nil {
		t.Fatalf("the shim: %v\n%s", err, out)
	}
	report := regexp.MustCompile(`HEAP given (\d+) held (\d+)`)
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			var bin string
			if backend == "c" {
				bin = compile(t, "mldsa_heap.dx", src)
			} else {
				info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "mldsa_heap.dx", src)
				if len(errs) != 0 {
					t.Fatal(errs)
				}
				c, ll, err := GenerateLLVM(info)
				if err != nil {
					t.Fatal(err)
				}
				bin = compileLLVM(t, c, ll, Links(info)...)
			}
			out, err := exec.Command(bin, "bytes").Output()
			if err != nil {
				t.Fatalf("bytes: %v", err)
			}
			sk, err := hex.DecodeString(strings.TrimSpace(string(out)))
			if err != nil || len(sk) != 4032 {
				t.Fatalf("the expanded key: %v, %d bytes", err, len(sk))
			}
			// ML-DSA-65's s1 from byte 128, η = 4, a half-byte v a
			// coefficient, held as 4 - v modulo q, little-endian u32s.
			const q = 8380417
			marker := make([]byte, 16)
			for i := 0; i < 4; i++ {
				v := uint32(sk[128+i/2] >> (4 * (i % 2)) & 15)
				binary.LittleEndian.PutUint32(marker[4*i:], (q+4-v)%q)
			}
			held := func(t *testing.T, what string) int {
				t.Helper()
				cmd := exec.Command(bin, what)
				cmd.Env = append(os.Environ(), "LD_PRELOAD="+shim, "DEOX_HEAPSCAN_MARKER="+hex.EncodeToString(marker))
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
			base := held(t, "keygen")
			if base != 0 {
				t.Errorf("keygen: %d blocks given back hold s1, want none", base)
			}
			for what, more := range map[string]int{"expanded": 0, "control": 1} {
				if got := held(t, what); got != base+more {
					t.Errorf("%s: %d blocks given back hold s1, %d after key generation alone: want %d more", what, got, base, more)
				}
			}
		})
	}
}
