package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestTruncatedConstantsKeepChecks: a wrapping conversion of a constant
// is not the constant (#2490), on both backends. i8.truncate(130) is
// -126, so a[i8.truncate(130) as int] keeps its index check and panics,
// directly and through a let; on main it was proven in range, its check
// dropped, and it read a[-126] (C printed a byte before the array, LLVM
// a word). A divisor truncated to zero keeps its check too. TestPrograms
// runs the same files on the C backend; this runs them on LLVM as well.
func TestTruncatedConstantsKeepChecks(t *testing.T) {
	needCC(t)
	for _, c := range []struct{ file, out, panic string }{
		{"truncindex.dx", "before 7\n", "index out of range"},
		{"truncindexlet.dx", "before 7 -126\n", "index out of range"},
		{"truncdiv.dx", "before\n", "division by zero"},
	} {
		t.Run(c.file, func(t *testing.T) {
			path := filepath.Join("testdata", c.file)
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, path, src)
			if len(errs) > 0 {
				t.Fatalf("check: %v", errs[0])
			}
			bins := map[string]string{}
			cc, err := Generate(info)
			if err != nil {
				t.Fatal(err)
			}
			bins["c"] = compileC(t, cc)
			if _, err := exec.LookPath(clangPath()); err != nil {
				t.Log("no clang: the LLVM backend is not run")
			} else {
				bc, ll, err := GenerateLLVM(info)
				if err != nil {
					t.Fatal(err)
				}
				bins["llvm"] = compileLLVM(t, bc, ll)
			}
			for backend, bin := range bins {
				var stdout, stderr strings.Builder
				cmd := exec.Command(bin)
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				if err == nil || stdout.String() != c.out || !strings.Contains(stderr.String(), "panic: "+c.panic) {
					t.Errorf("%s: %v, printed %q and %q; want %q and the panic %q", backend, err, stdout.String(), stderr.String(), c.out, c.panic)
				}
			}
		})
	}
}
