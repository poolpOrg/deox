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

// TestKernelEnvWiped holds gpu.cpu()'s dispatch of a @kernel(workgroup: N)
// to the promise a closure's environment keeps (#1636): each lane's copy
// of the kernel's arguments, which may hold a secret (the checker takes a
// Secret[T] or a @c struct with @secret fields as a kernel's argument),
// is on the heap, and must not go back to the allocator as it was.
// testdata/kenv_wipe.dx runs under testdata/heapscan.c with a K whose
// @secret words are the shim's marker: a run of the kernel gives back no
// more blocks that hold it than the setup alone. The C is read too: the
// wipe is emitted for that kernel and would not be for one with no
// secret argument.
func TestKernelEnvWiped(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the shim interposes the C library's allocator with LD_PRELOAD, on linux")
	}
	for _, f := range envCFlags() {
		if strings.HasPrefix(f, "-fsanitize=") {
			t.Skip("a sanitizer's runtime replaces the allocator the shim interposes")
		}
	}
	needCC(t)
	src, err := os.ReadFile("testdata/kenv_wipe.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "kenv_wipe.dx", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`dx_rt_wipe\(kenv\w*, 4 \* sizeof \*kenv\w*\);\s*free\(kenv`).MatchString(c) {
		t.Errorf("no wipe of the group's environment before its free in the C")
	}
	shim := filepath.Join(t.TempDir(), "heapscan.so")
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), "-O2", "-shared", "-fPIC", "-o", shim, "testdata/heapscan.c", "-ldl").CombinedOutput(); err != nil {
		t.Fatalf("the shim: %v\n%s", err, out)
	}
	report := regexp.MustCompile(`HEAP given (\d+) held (\d+)`)
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			if _, err := exec.LookPath(clangPath()); backend == "llvm" && err != nil {
				t.Skip("no clang")
			}
			var bin string
			if backend == "c" {
				bin = compileC(t, c, Links(info)...)
			} else {
				cc, ll, err := GenerateLLVM(info)
				if err != nil {
					t.Fatal(err)
				}
				bin = compileLLVM(t, cc, ll, Links(info)...)
			}
			held := func(what string) int {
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
				n, _ := strconv.Atoi(string(m[2]))
				return n
			}
			if base, got := held("none"), held("run"); got != base {
				t.Errorf("a run of the kernel gives back %d blocks that hold its secret argument, the setup alone %d", got, base)
			}
		})
	}
}
