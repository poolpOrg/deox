package cgen

import (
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

// TestBlake2Heap holds a keyed BLAKE2 hasher's state to being wiped
// where it ends (#1794): a Keyed2b or a Keyed2s kept in a List, the key
// in its block, gives back no heap block that holds the key once the
// List is dropped. testdata/blake2_heap.dx runs under
// testdata/heapscan.c, the shim TestAesGcmHeap uses, which zeroes every
// block malloc hands out and counts, of the blocks given back, those
// that hold the marker the key is made of. Against the key string alone
// (none), keyed_b and keyed_s give back no more; the control, a plain
// BLAKE2b fed the same bytes in a List, gives back one more, its List's
// buffer, so the shim sees a hasher's state where it lies. Both
// backends.
func TestBlake2Heap(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the shim interposes the C library's allocator with LD_PRELOAD, on linux")
	}
	for _, f := range envCFlags() {
		if strings.HasPrefix(f, "-fsanitize=") {
			t.Skip("a sanitizer's runtime replaces the allocator the shim interposes")
		}
	}
	needCC(t)
	src, err := os.ReadFile("testdata/blake2_heap.dx")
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
				bin = compile(t, "blake2_heap.dx", src)
			} else {
				info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "blake2_heap.dx", src)
				if len(errs) != 0 {
					t.Fatal(errs)
				}
				c, ll, err := GenerateLLVM(info)
				if err != nil {
					t.Fatal(err)
				}
				bin = compileLLVM(t, c, ll, Links(info)...)
			}
			held := func(t *testing.T, what string) int {
				t.Helper()
				cmd := exec.Command(bin, what)
				cmd.Env = append(os.Environ(), "LD_PRELOAD="+shim)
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
			base := held(t, "none")
			for what, more := range map[string]int{"keyed_b": 0, "keyed_s": 0, "plain": 1} {
				if got := held(t, what); got != base+more {
					t.Errorf("%s: %d blocks given back hold the key's marker, %d with the key string alone: want %d more", what, got, base, more)
				}
			}
		})
	}
}
