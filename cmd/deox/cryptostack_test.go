package main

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
)

// TestCryptoStackDepth holds how deep into a task's stack the
// post-quantum operations go in a fast build, the one deox test and
// deox run make, where nothing shares a stack slot (#2405). Each runs in
// a fresh task of testdata/cryptostack, with gcc and with clang as the
// C compiler, and the deepest byte it touched must lie within its
// bound. A default task has 192 KiB above the stack check's margin.
// Before #2405, ML-DSA-87's key generation went 203,576 bytes deep under
// clang, past it.
//
// The bounds are the deepest figure CI measured for each operation, on
// Linux amd64 with gcc 13 and clang 18 and on macOS arm64 with Apple
// clang (main's CI after #2396 and its Mac run), with 8.4 to 12.7% of
// headroom. ML-DSA, the deepest at any set: key generation 60,432 on
// the Mac against 64 KiB, signing 52,320 against 56 KiB, verification
// 50,048 against 54 KiB. ML-KEM-1024 83,576 with clang 18 against 92
// KiB; SLH-DSA 36,560 on the Mac (SHAKE-256f) against 40 KiB. gcc's
// figures are lower on Linux. A change that goes past one says by how
// much in its review.
func TestCryptoStackDepth(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the program reads its task's stack by its alignment, as the POSIX runtime maps it")
	}
	for _, f := range strings.Fields(os.Getenv("DEOX_CFLAGS")) {
		if strings.HasPrefix(f, "-fsanitize=") {
			t.Skip("a sanitizer's frames carry red zones and its tasks have four times the stack")
		}
	}
	type row struct {
		op    string
		bound int
	}
	var rows []row
	mldsa := map[string]int{"keygen": 64 << 10, "sign": 56 << 10, "verify": 54 << 10}
	for _, set := range []string{"44", "65", "87"} {
		for _, what := range []string{"keygen", "sign", "verify"} {
			rows = append(rows, row{"mldsa_" + what + set, mldsa[what]})
		}
	}
	rows = append(rows, row{"mlkem1024", 92 << 10}, row{"slhdsa_sha2_128s", 40 << 10},
		row{"slhdsa_sha2_256f", 40 << 10}, row{"slhdsa_shake_256f", 40 << 10})
	std, _ := filepath.Abs("../../std")
	src, _ := filepath.Abs("testdata/cryptostack/stack.dx")
	// OP R used N: R is what the operation returned, a length or 1 where
	// a signature verified or a shared secret agreed, 0 where it did not.
	line := regexp.MustCompile(`(?m)^(\S+) (-?\d+) used (\d+)$`)
	for _, cc := range []string{"gcc", "clang"} {
		t.Run(cc, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(cc); err != nil {
				t.Skipf("no %s", cc)
			}
			bin := filepath.Join(t.TempDir(), "stack")
			cmd := exec.Command(driver(t), "build", "-fast", "-o", bin, src)
			cmd.Env = append(os.Environ(), "CC="+cc, "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("deox build -fast: %v\n%s", err, out)
			}
			// A stack of 1 MiB, so that an operation past its bound is
			// measured rather than stopped by the check.
			const size = 1 << 20
			var table []string
			for _, r := range rows {
				run := exec.Command(bin, r.op, strconv.Itoa(size))
				run.Env = append(os.Environ(), fmt.Sprintf("DEOX_STACK=%d", size))
				out, err := run.CombinedOutput()
				m := line.FindSubmatch(out)
				if err != nil || m == nil || string(m[1]) != r.op || string(m[2]) == "0" || m[2][0] == '-' {
					t.Errorf("%s: %v\n%s", r.op, err, out)
					continue
				}
				n, _ := strconv.Atoi(string(m[3]))
				table = append(table, fmt.Sprintf("%s %d", r.op, n))
				if n > r.bound {
					t.Errorf("%s goes %d bytes into its task's stack in a fast build with %s, past its bound of %d", r.op, n, cc, r.bound)
				}
			}
			t.Logf("deepest byte, %s, fast build:\n%s", cc, strings.Join(table, "\n"))
		})
	}
}
